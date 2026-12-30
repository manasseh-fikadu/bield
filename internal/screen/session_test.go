package screen

import (
	"bufio"
	"context"
	"encoding/json"
	"image"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"

	"github.com/manasseh-fikadu/bield/internal/screen/wire"
)

const wait = 10 * time.Second

// fakeScreen is a screen that changes when the test says so.
type fakeScreen struct {
	mu       sync.Mutex
	size     image.Point
	damage   []image.Rectangle
	changed  chan struct{}
	typed    []uint32
	text     string
	cursor   *Cursor
	resized  image.Point
	released bool
	// painted are the parts that have another color than the rest, if they're
	// in it an odd number of times.
	painted []image.Rectangle
}

func (f *fakeScreen) Size() image.Point        { f.mu.Lock(); defer f.mu.Unlock(); return f.size }
func (f *fakeScreen) Changed() <-chan struct{} { return f.changed }
func (f *fakeScreen) Damage() ([]image.Rectangle, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d := f.damage
	f.damage = nil
	return d, nil
}

func (f *fakeScreen) Grab(r image.Rectangle) (Pixels, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := Pixels{Pix: make([]byte, r.Dx()*r.Dy()*4), Stride: r.Dx() * 4, Rect: r}
	for _, c := range f.painted {
		c = c.Intersect(r)
		for y := c.Min.Y; y < c.Max.Y; y++ {
			for i := (c.Min.X - r.Min.X) * 4; i < (c.Max.X-r.Min.X)*4; i++ {
				p.Pix[(y-r.Min.Y)*p.Stride+i] ^= 0xff
			}
		}
	}
	return p, nil
}

func (f *fakeScreen) Cursor() *Cursor {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.cursor
	f.cursor = nil
	return c
}

func (f *fakeScreen) Resize(p image.Point) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.size, f.resized = p, p
	return nil
}

func (f *fakeScreen) SetClipboard(s string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.text = s
	return nil
}

func (f *fakeScreen) Key(sym uint32, down bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if down {
		f.typed = append(f.typed, sym)
	} else {
		f.released = true
	}
	return nil
}
func (f *fakeScreen) Move(image.Point) error  { return nil }
func (f *fakeScreen) Button(byte, bool) error { return nil }
func (f *fakeScreen) Close() error            { return nil }

func (f *fakeScreen) change(r image.Rectangle) {
	f.paint(r)
	f.say(r)
}

// paint changes a part of the screen without saying so.
func (f *fakeScreen) paint(r image.Rectangle) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.painted = append(f.painted, r)
}

// say says that a part of the screen changed.
func (f *fakeScreen) say(r image.Rectangle) {
	f.mu.Lock()
	f.damage = append(f.damage, r)
	f.mu.Unlock()
	f.changed <- struct{}{}
}

type frame struct {
	key     bool
	quality int
	size    image.Point
	drawn   []image.Rectangle
}

// fakeEncoder writes down what it's asked to encode.
type fakeEncoder struct {
	size   image.Point
	drawn  []image.Rectangle
	frames chan frame
}

func (e *fakeEncoder) Convert(_ Pixels, _ image.Point, to image.Rectangle) {
	e.drawn = append(e.drawn, to)
}

func (e *fakeEncoder) Encode(key bool, _, quality int) ([]byte, error) {
	e.frames <- frame{key, quality, e.size, e.drawn}
	e.drawn = nil
	return []byte{0, 0, 0, 1, 0x65, 1, 2, 3}, nil
}
func (e *fakeEncoder) Close() {}

// browser is the other side of a session, as the web app is.
type browser struct {
	t       *testing.T
	pc      *webrtc.PeerConnection
	in      *io.PipeWriter
	said    chan wire.Message
	input   *webrtc.DataChannel
	control *webrtc.DataChannel
	acks    chan string
	told    chan control
	packets chan struct{}
	ended   chan error
}

func connect(t *testing.T, src Source, view wire.View) (*browser, chan frame) {
	t.Helper()
	frames := make(chan frame, 1000)
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	b := &browser{
		t: t, in: inW, said: make(chan wire.Message, 100), acks: make(chan string, 100),
		told: make(chan control, 100), packets: make(chan struct{}, 1000), ended: make(chan error, 1),
	}
	go func() {
		b.ended <- Run(context.Background(), src, func(size image.Point, _ int) (Encoder, error) {
			return &fakeEncoder{size: size, frames: frames}, nil
		}, inR, outW)
		_ = outW.Close()
	}()
	var err error
	if b.pc, err = webrtc.NewPeerConnection(webrtc.Configuration{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = inW.Close()
		_ = b.pc.Close()
	})
	if _, err := b.pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
		t.Fatal(err)
	}
	unordered, none := false, uint16(0)
	b.input, _ = b.pc.CreateDataChannel(inputChannel, &webrtc.DataChannelInit{Ordered: &unordered, MaxRetransmits: &none})
	b.control, _ = b.pc.CreateDataChannel(controlChannel, nil)
	b.input.OnMessage(func(m webrtc.DataChannelMessage) { b.acks <- string(m.Data) })
	b.control.OnMessage(func(m webrtc.DataChannelMessage) {
		var c control
		if json.Unmarshal(m.Data, &c) == nil {
			b.told <- c
		}
	})
	b.pc.OnTrack(func(tr *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		for {
			if _, _, err := tr.ReadRTP(); err != nil {
				return
			}
			b.packets <- struct{}{}
		}
	})
	b.pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c != nil {
			i := c.ToJSON()
			b.say(wire.Message{Type: wire.MessageCandidate, Candidate: &wire.Candidate{Candidate: i.Candidate, SDPMid: i.SDPMid, SDPMLineIndex: i.SDPMLineIndex}})
		}
	})
	go func() {
		sc := bufio.NewScanner(outR)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			var m wire.Message
			if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
				t.Errorf("the program said %q", sc.Text())
			}
			if m.Type == wire.MessageCandidate {
				_ = b.pc.AddICECandidate(webrtc.ICECandidateInit{Candidate: m.Candidate.Candidate, SDPMid: m.Candidate.SDPMid, SDPMLineIndex: m.Candidate.SDPMLineIndex})
				continue
			}
			b.said <- m
		}
		close(b.said)
	}()
	offer, err := b.pc.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.pc.SetLocalDescription(offer); err != nil {
		t.Fatal(err)
	}
	size := src.Size()
	if m := b.hear(wire.MessageReady); m.Width != size.X || m.Height != size.Y {
		t.Errorf("the screen is %dx%d in ready, want %v", m.Width, m.Height, size)
	}
	b.say(wire.Message{Type: wire.MessageOffer, SDP: offer.SDP, View: &view})
	if err := b.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: b.hear(wire.MessageAnswer).SDP}); err != nil {
		t.Fatal(err)
	}
	return b, frames
}

func (b *browser) say(m wire.Message) {
	line, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	_, _ = b.in.Write(append(line, '\n'))
}

func get[T any](t *testing.T, what string, c <-chan T) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(wait):
		t.Fatalf("no %s", what)
		panic("not reached")
	}
}

func (b *browser) hear(kind wire.MessageType) wire.Message {
	b.t.Helper()
	for {
		if m := get(b.t, string(kind), b.said); m.Type == kind {
			return m
		} else if m.Type == wire.MessageError || m.Type == "" {
			b.t.Fatalf("instead of %s the program said %+v", kind, m)
		}
	}
}

// still waits until the picture is as good as it gets.
func still(t *testing.T, frames chan frame) (all []frame) {
	t.Helper()
	for {
		f := get(t, "frame", frames)
		all = append(all, f)
		if f.quality == refining[len(refining)-1] {
			return all
		}
	}
}

func TestSession(t *testing.T) {
	t.Parallel()
	src := &fakeScreen{
		size: image.Pt(1600, 1000), changed: make(chan struct{}, 1),
		cursor: &Cursor{Image: image.NewNRGBA(image.Rect(0, 0, 90, 10)), Hot: image.Pt(3, 4)},
	}
	b, frames := connect(t, src, wire.View{Width: 800, Height: 800})
	if m := b.hear(wire.MessageConnected); m.Relayed {
		t.Error("it says it's relayed")
	}
	all := still(t, frames)
	first := all[0]
	if !first.key || first.size != image.Pt(800, 500) || len(first.drawn) != 1 || first.drawn[0] != image.Rect(0, 0, 800, 500) {
		t.Errorf("the first frame is %+v, want all of it at 800x500 as a key frame", first)
	}
	get(t, "video", b.packets)
	for _, want := range []control{{Type: controlCursor, X: 3, Y: 4}, {Type: controlScreen, Width: 1600, Height: 1000}} {
		got := get(t, want.Type, b.told)
		if want.Type == controlCursor && len(got.PNG) == 0 {
			t.Error("the pointer has no picture")
		}
		got.PNG = nil
		if got.Type != want.Type || got.X != want.X || got.Width != want.Width || got.Height != want.Height {
			t.Errorf("the control channel said %+v, want %+v", got, want)
		}
	}

	// A small change draws only its part, better than a big one, and then
	// gets sharper without drawing again.
	src.change(image.Rect(100, 100, 120, 110))
	small := still(t, frames)
	if f := small[0]; f.key || f.quality != typingQuality || len(f.drawn) != 1 || f.drawn[0] != image.Rect(50, 50, 60, 56) {
		t.Errorf("a small change made %+v", f)
	}
	if len(small) != 1+len(refining) || small[1].drawn != nil {
		t.Errorf("after a small change came %+v", small)
	}
	src.change(image.Rect(0, 0, 1600, 14*tileHeight))
	if f := still(t, frames)[0]; f.quality != movingQuality {
		t.Errorf("a big change made %+v", f)
	}
	select {
	case f := <-frames:
		t.Errorf("a still screen made %+v", f)
	case <-time.After(300 * time.Millisecond):
	}

	// A compositor says that all of the screen changed, whatever did.
	all1600 := image.Rect(0, 0, 1600, 1000)
	src.say(all1600)
	select {
	case f := <-frames:
		t.Errorf("a screen that looks as it did made %+v", f)
	case <-time.After(300 * time.Millisecond):
	}
	src.paint(image.Rect(600, 200, 610, 210))
	src.say(all1600)
	if f := still(t, frames)[0]; f.quality != typingQuality || len(f.drawn) != 1 || f.drawn[0] != image.Rect(256, 96, 384, 128) {
		t.Errorf("a small change in a screen that all changed made %+v", f)
	}
	// It finds what X11 didn't say.
	src.paint(image.Rect(600, 200, 610, 210))
	if f := still(t, frames)[0]; len(f.drawn) != 1 || !image.Rect(300, 100, 305, 105).In(f.drawn[0]) {
		t.Errorf("a change that X11 didn't tell made %+v", f)
	}

	if err := b.input.SendText(`{"n":1,"e":[["k",97,true]]}`); err != nil {
		t.Fatal(err)
	}
	if got := get(t, "answer to input", b.acks); got != `{"n":1}` {
		t.Errorf("input was answered with %s", got)
	}
	b.hear(wire.MessageInput)

	_ = b.control.SendText(`{"type":"clipboard","text":"hi"}`)
	_ = b.control.SendText(`{"type":"view","view":{"width":1000,"height":700,"resize":true}}`)
	if got := get(t, "the new size", b.told); got.Type != controlScreen || got.Width != 1000 || got.Height != 700 {
		t.Errorf("after a resize the control channel said %+v", got)
	}
	if f := get(t, "frame", frames); !f.key || f.size != image.Pt(1000, 700) {
		t.Errorf("after a resize came %+v", f)
	}

	// It ends with the hub's side, and lets go of the key.
	_ = b.in.Close()
	if err := get(t, "end", b.ended); err != nil {
		t.Errorf("Run = %v at the end", err)
	}
	src.mu.Lock()
	defer src.mu.Unlock()
	if src.text != "hi" || len(src.typed) != 1 || !src.released {
		t.Errorf("the screen got text %q, keys %v, released %v", src.text, src.typed, src.released)
	}
}

func TestSession_browserLeaves(t *testing.T) {
	t.Parallel()
	b, frames := connect(t, &fakeScreen{size: image.Pt(640, 480), changed: make(chan struct{}, 1)}, wire.View{})
	b.hear(wire.MessageConnected)
	if f := get(t, "frame", frames); f.size != image.Pt(640, 480) {
		t.Errorf("the video is %v, want the screen's size", f.size)
	}
	_ = b.pc.Close()
	select {
	case <-b.ended: //nolint:errcheck // It ends either way.
	case <-time.After(25 * time.Second):
		t.Error("the program goes on after the browser left")
	}
}

func TestRun_badOffer(t *testing.T) {
	t.Parallel()
	var out strings.Builder
	in := strings.NewReader("not json\n" + `{"type":"offer","sdp":"nonsense"}` + "\n")
	r, w := io.Pipe()
	go func() { _, _ = io.Copy(w, in) }()
	err := Run(t.Context(), &fakeScreen{size: image.Pt(640, 480)}, nil, r, &out)
	if err == nil || !strings.Contains(out.String(), `"type":"error"`) {
		t.Errorf("Run = %v, and said %s", err, out.String())
	}
}
