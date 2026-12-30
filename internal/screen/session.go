package screen

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"sync"
	"time"

	"github.com/manasseh-fikadu/bield/internal/screen/wire"
)

const (
	// frameInterval is the least time between two frames, and quickInterval
	// between two just after someone typed or clicked.
	frameInterval = time.Second / 30
	quickInterval = 10 * time.Millisecond
	quickFor      = 150 * time.Millisecond
	// refineAfter is how long the screen has to be still for the picture to
	// get sharper, a step at a time.
	refineAfter = 70 * time.Millisecond
	// maxBacklog is how much can wait to go out before the next frame does.
	// What changes meanwhile goes in that one, so a slow link gets fewer
	// frames rather than old ones.
	maxBacklog = 25 * time.Millisecond
	// sweepEvery is how often the program reads the whole screen while it's
	// still, in case X11 didn't say that something changed.
	sweepEvery = 2 * time.Second
	// inputEvery is how often the hub hears that someone uses the desktop.
	inputEvery = 10 * time.Second
	// offerTimeout is how long the browser has to make its offer, and
	// connectTimeout to connect after that.
	offerTimeout   = 45 * time.Second
	connectTimeout = 30 * time.Second
	// maxRects is how many parts of the screen are read on their own.
	maxRects = 8
	// repeatRTT is how far away the browser is for small frames to be sent
	// twice before any got lost, since asking again takes this long.
	repeatRTT = 60 * time.Millisecond
)

// The quality of frames, as x264's CRF: moving for when much of the screen
// changes, and typing for when little does. refining is what a still picture
// gets better by.
const (
	movingQuality = 27
	typingQuality = 22
)

var refining = []int{22, 19, 17}

// Session sends a screen to one browser.
type Session struct {
	src        Source
	newEncoder NewEncoder

	outMu sync.Mutex
	out   *json.Encoder

	peer   *peer
	inputs *inputs
	wake   chan struct{}
	// reports are the last time the hub heard of input, and the last input.
	inputMu   sync.Mutex
	reported  time.Time
	lastInput time.Time

	viewMu  sync.Mutex
	view    wire.View
	viewNew bool

	// The rest is the loop's own.
	enc     Encoder
	size    image.Point
	encSize image.Point
	kbps    int
	pending []image.Rectangle
	quality int
	refine  int
	sentAt  time.Time
	// readAt is when it last read what X11 said had changed, and sweptAt all
	// of the screen.
	readAt  time.Time
	sweptAt time.Time
	tiles   tiles
}

// Run sends src to the browser that speaks on in and out, until in ends,
// the connection does, or ctx does. It says why on out if it isn't in.
func Run(ctx context.Context, src Source, enc NewEncoder, in io.Reader, out io.Writer) error {
	s := &Session{src: src, newEncoder: enc, out: json.NewEncoder(out), wake: make(chan struct{}, 1), refine: len(refining)}
	s.inputs = newInputs(src, src.Size)
	defer s.inputs.close()
	err := s.run(ctx, in)
	if err != nil && ctx.Err() == nil {
		s.say(wire.Message{Type: wire.MessageError, Message: err.Error()})
	}
	return err
}

func (s *Session) say(m wire.Message) {
	s.outMu.Lock()
	defer s.outMu.Unlock()
	_ = s.out.Encode(m) //nolint:errchkjson // The hub went away, which ends the input too.
}

func (s *Session) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Session) run(ctx context.Context, in io.Reader) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var err error
	s.peer, err = newPeer(peerEvents{
		candidate: func(c wire.Candidate) { s.say(wire.Message{Type: wire.MessageCandidate, Candidate: &c}) },
		input:     s.input,
		control:   s.control,
	})
	if err != nil {
		return err
	}
	defer func() { _ = s.peer.close() }()

	size := s.src.Size()
	s.say(wire.Message{Type: wire.MessageReady, Width: size.X, Height: size.Y})
	offered := make(chan error, 1)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		s.read(in, offered)
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-ended:
		return nil
	case <-time.After(offerTimeout):
		return errors.New("the browser didn't answer in time")
	case err := <-offered:
		if err != nil {
			return err
		}
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-ended:
		return nil
	case <-s.peer.failed:
		return errors.New("the browser and this machine can't reach each other over UDP")
	case <-time.After(connectTimeout):
		return errors.New("the browser and this machine couldn't connect in time")
	case <-s.peer.connected:
	}
	s.say(wire.Message{Type: wire.MessageConnected, Relayed: s.peer.relayed()})
	go func() {
		select {
		case <-ended:
		case <-s.peer.failed:
		}
		cancel()
	}()
	err = s.loop(ctx)
	if s.enc != nil {
		s.enc.Close()
	}
	return err
}

// read reads what the hub passes on from the browser, until it ends.
func (s *Session) read(in io.Reader, offered chan<- error) {
	sc := bufio.NewScanner(in)
	sc.Buffer(nil, 1<<20)
	done := false
	for sc.Scan() {
		var m wire.Message
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		switch {
		case m.Type == wire.MessageOffer && !done:
			done = true
			if m.View != nil {
				s.setView(*m.View)
			}
			answer, err := s.peer.answer(m.SDP)
			if err == nil {
				s.say(wire.Message{Type: wire.MessageAnswer, SDP: answer})
			}
			offered <- err
		case m.Type == wire.MessageCandidate && m.Candidate != nil:
			s.peer.add(*m.Candidate)
		}
	}
}

func (s *Session) setView(v wire.View) {
	s.viewMu.Lock()
	defer s.viewMu.Unlock()
	s.view, s.viewNew = v, true
}

// input does what a packet from the input channel says.
func (s *Session) input(b []byte) []byte {
	ack, fresh, _ := s.inputs.packet(b)
	if !fresh {
		return ack
	}
	s.used(time.Now())
	return ack
}

// used notes that someone uses the desktop, and tells the hub now and then.
func (s *Session) used(now time.Time) {
	s.inputMu.Lock()
	s.lastInput = now
	report := now.Sub(s.reported) >= inputEvery
	if report {
		s.reported = now
	}
	s.inputMu.Unlock()
	if report {
		s.say(wire.Message{Type: wire.MessageInput})
	}
}

func (s *Session) control(b []byte) {
	var c control
	if json.Unmarshal(b, &c) != nil {
		return
	}
	switch {
	case c.Type == controlView && c.View != nil:
		s.setView(*c.View)
		s.signal()
	case c.Type == controlClipboard:
		_ = s.src.SetClipboard(c.Text)
		s.used(time.Now())
	}
}

func (s *Session) tell(c control) {
	if b, err := json.Marshal(c); err == nil {
		s.peer.say(b)
	}
}

// loop sends a frame whenever the screen changed and there's room for one,
// and does nothing while it's still.
func (s *Session) loop(ctx context.Context) error {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-s.wake:
		case <-s.src.Changed():
		case <-timer.C:
		}
		wait, err := s.step(time.Now())
		if err != nil {
			return err
		}
		timer.Reset(wait)
	}
}

// step does what's due, and returns how long until there's more to do if
// nothing changes.
func (s *Session) step(now time.Time) (time.Duration, error) {
	if err := s.look(now); err != nil {
		return 0, err
	}
	if s.enc == nil {
		return sweepEvery, nil
	}
	key := s.peer.keyWanted.Load()
	if d := s.due(now, key).Sub(now); d > 0 {
		return d, nil
	}
	if b := s.peer.rate.pacer.Backlog(); b > maxBacklog {
		s.peer.rate.wantsMore()
		return max(time.Millisecond, b-maxBacklog), nil
	}
	area, err := s.draw(now)
	if err != nil {
		return 0, err
	}
	if area == 0 && !key && (s.refine == len(refining) || now.Sub(s.sentAt) < refineAfter) {
		// It looks as it did.
		return max(time.Millisecond, s.due(now, false).Sub(now)), nil
	}
	if err := s.send(now, area, key); err != nil {
		return 0, err
	}
	return refineAfter, nil
}

// due returns when there's something to do next if nothing changes.
func (s *Session) due(now time.Time, key bool) time.Time {
	switch {
	case key:
		return s.sentAt.Add(s.interval(now))
	case len(s.pending) > 0:
		return later(s.sentAt, s.readAt).Add(s.interval(now))
	case s.refine < len(refining):
		return s.sentAt.Add(refineAfter)
	default:
		return later(s.sentAt, s.sweptAt).Add(sweepEvery)
	}
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func (s *Session) interval(now time.Time) time.Duration {
	s.inputMu.Lock()
	defer s.inputMu.Unlock()
	if now.Sub(s.lastInput) < quickFor {
		return quickInterval
	}
	return frameInterval
}

// look finds out what changed, and makes a new encoder if the video's size
// did.
func (s *Session) look(now time.Time) error {
	s.viewMu.Lock()
	view, viewNew := s.view, s.viewNew
	s.viewNew = false
	s.viewMu.Unlock()
	if viewNew && view.Resize && view.Width > 0 && view.Height > 0 {
		// A desktop that keeps its size is shown scaled.
		_ = s.src.Resize(image.Pt(view.Width, view.Height))
	}
	rects, err := s.src.Damage()
	if err != nil {
		return err
	}
	if c := s.src.Cursor(); c != nil {
		s.tellCursor(c)
	}
	size := s.src.Size()
	resized := size != s.size
	if resized {
		s.size = size
		s.tell(control{Type: controlScreen, Width: size.X, Height: size.Y})
	}
	if to := videoSize(size, image.Pt(view.Width, view.Height)); to != s.encSize || s.enc == nil {
		if s.enc != nil {
			s.enc.Close()
		}
		s.kbps = s.peer.rate.GetTargetBitrate() / 1000
		if s.enc, err = s.newEncoder(to, s.kbps); err != nil {
			return err
		}
		s.encSize, resized = to, true
		s.peer.keyWanted.Store(true)
	}
	switch {
	case resized:
		s.pending = []image.Rectangle{{Max: size}}
		s.tiles.reset(size)
	case len(rects) > 0:
		s.pending = merge(append(s.pending, rects...), image.Rectangle{Max: size})
	case now.Sub(s.sweptAt) >= sweepEvery && len(s.pending) == 0 && now.Sub(s.sentAt) >= sweepEvery:
		return s.sweep(now)
	}
	return nil
}

// sweep reads the whole screen, in case X11 didn't say that something
// changed.
func (s *Session) sweep(now time.Time) error {
	s.sweptAt = now
	px, err := s.src.Grab(image.Rectangle{Max: s.size})
	if err != nil {
		return err
	}
	s.pending = merge(s.tiles.changed(px, false), px.Rect)
	// The tiles know these now, and draw has to find that they changed.
	for _, r := range s.pending {
		s.tiles.forget(r)
	}
	return nil
}

// draw puts what changed into the frame, and returns how much of the frame
// that was.
func (s *Session) draw(now time.Time) (int, error) {
	area := 0
	if len(s.pending) > 0 {
		s.readAt = now
	}
	for _, r := range s.pending {
		to := frameRect(r, s.size, s.encSize)
		if to.Empty() {
			continue
		}
		px, err := s.src.Grab(screenRect(to, s.size, s.encSize))
		if err != nil {
			// The screen can get smaller at any time. The next look says so.
			if s.src.Size() != s.size {
				return 0, nil
			}
			return 0, err
		}
		for _, c := range s.tiles.changed(px, true) {
			part := frameRect(c, s.size, s.encSize).Intersect(to)
			s.enc.Convert(px, s.size, part)
			area += part.Dx() * part.Dy()
		}
	}
	s.pending = nil
	return area, nil
}

// send sends the frame, of which an area changed.
func (s *Session) send(now time.Time, area int, key bool) error {
	switch {
	case area > 0:
		s.refine, s.quality = 0, typingQuality
		if area*10 > s.encSize.X*s.encSize.Y {
			s.quality = movingQuality
		}
	case s.refine < len(refining):
		s.quality = refining[s.refine]
		s.refine++
	}
	s.kbps = s.peer.rate.GetTargetBitrate() / 1000
	switch {
	case s.peer.rate.losesFar():
		// Sending all of it twice leaves less than half for each.
		s.kbps = s.kbps * 9 / 20
		s.peer.track.setRepeat(repeatAll)
	case s.peer.lost.Load() || s.peer.rate.roundTrip() > repeatRTT:
		s.peer.track.setRepeat(repeatSmall)
	}
	frame, err := s.enc.Encode(key, s.kbps, s.quality)
	if err != nil {
		return err
	}
	// A frame that took a tenth of a second's worth of the rate could have
	// been better with more.
	if len(frame)*8 > s.kbps*1000/10 {
		s.peer.rate.wantsMore()
	}
	if key {
		s.peer.keyWanted.Store(false)
	}
	s.sentAt = now
	s.peer.track.write(frame, now)
	return nil
}

// maxCursor is the most pixels a side a browser takes for a pointer.
const maxCursor = 64

func (s *Session) tellCursor(c *Cursor) {
	var b bytes.Buffer
	img := c.Image
	if d := img.Bounds().Size(); d.X > maxCursor || d.Y > maxCursor {
		img, _ = img.SubImage(image.Rect(0, 0, maxCursor, maxCursor)).(*image.NRGBA)
	}
	if img == nil || png.Encode(&b, img) != nil {
		return
	}
	s.tell(control{Type: controlCursor, PNG: b.Bytes(), X: min(c.Hot.X, maxCursor-1), Y: min(c.Hot.Y, maxCursor-1)})
}

// merge cuts rects to the screen, and joins them until there are few: two
// that overlap, or, with too many of them, all.
func merge(rects []image.Rectangle, screen image.Rectangle) []image.Rectangle {
	var out []image.Rectangle
	for _, r := range rects {
		if r = r.Intersect(screen); r.Empty() {
			continue
		}
		for i := 0; i < len(out); i++ {
			if out[i].Overlaps(r) {
				r = r.Union(out[i])
				out = append(out[:i], out[i+1:]...)
				i = -1
			}
		}
		out = append(out, r)
	}
	if len(out) > maxRects {
		all := out[0]
		for _, r := range out {
			all = all.Union(r)
		}
		return []image.Rectangle{all}
	}
	return out
}
