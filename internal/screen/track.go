package screen

import (
	"encoding/binary"
	"strconv"
	"sync"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4"
)

const (
	playoutDelayURI = "http://www.webrtc.org/experiments/rtp-hdrext/playout-delay"
	// maxPayload keeps a packet under the 1280 bytes that a tailnet carries.
	maxPayload = 1120
	// historySize is how many packets are kept to send again.
	historySize = 2048
	// repeatMax is the most packets a frame can have to be a small one.
	repeatMax   = 6
	repeatAfter = 12 * time.Millisecond
)

// track is the video, in RTP. It makes the packets itself, rather than leave
// them to pion, so that it can send a small frame twice when a link loses
// packets: the last frame before the screen goes still has none after it
// that would show the browser one is missing.
type track struct {
	mu         sync.Mutex
	out        webrtc.TrackLocalWriter
	packetizer rtp.Packetizer
	clock      time.Time
	delayExt   uint8

	// The retransmission stream, or rtxType 0 if the browser takes none.
	rtxSSRC uint32
	rtxType uint8
	rtxSeq  uint16

	history map[uint16]*rtp.Packet
	repeat  repeat
}

// repeat is which frames go out twice, or 0 for none.
type repeat int

const (
	// repeatSmall is for frames of at most repeatMax packets.
	repeatSmall repeat = iota + 1
	repeatAll
)

func newTrack() *track { return &track{history: map[uint16]*rtp.Packet{}} }

// Bind is part of webrtc.TrackLocal: the two sides agreed on a codec.
func (t *track) Bind(c webrtc.TrackLocalContext) (webrtc.RTPCodecParameters, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	var codec webrtc.RTPCodecParameters
	for _, p := range c.CodecParameters() {
		if p.MimeType == webrtc.MimeTypeH264 {
			codec = p
			break
		}
	}
	if codec.MimeType == "" {
		return codec, webrtc.ErrUnsupportedCodec
	}
	for _, p := range c.CodecParameters() {
		if p.MimeType == webrtc.MimeTypeRTX && p.SDPFmtpLine == "apt="+strconv.Itoa(int(codec.PayloadType)) {
			t.rtxType, t.rtxSSRC = uint8(p.PayloadType), uint32(c.SSRCRetransmission())
		}
	}
	for _, e := range c.HeaderExtensions() {
		if e.URI == playoutDelayURI {
			t.delayExt = uint8(e.ID) //nolint:gosec // G115: an extension's ID is 1 to 14.
		}
	}
	t.packetizer = rtp.NewPacketizer(maxPayload, uint8(codec.PayloadType), uint32(c.SSRC()),
		&codecs.H264Payloader{}, rtp.NewRandomSequencer(), codec.ClockRate)
	t.out, t.clock = c.WriteStream(), time.Now()
	return codec, nil
}

// Unbind is part of webrtc.TrackLocal.
func (t *track) Unbind(webrtc.TrackLocalContext) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.out = nil
	return nil
}

// ID is part of webrtc.TrackLocal, as are RID, StreamID and Kind.
func (t *track) ID() string { return "screen" }

// RID is "", since there's one version of the video.
func (t *track) RID() string { return "" }

// StreamID is the MediaStream the browser gets the track in.
func (t *track) StreamID() string { return "desktop" }

// Kind is video.
func (t *track) Kind() webrtc.RTPCodecType { return webrtc.RTPCodecTypeVideo }

// setRepeat says which frames go out twice from now on.
func (t *track) setRepeat(r repeat) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.repeat = r
}

// write sends a frame.
func (t *track) write(frame []byte, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.out == nil {
		return
	}
	// The packetizer keeps parts of the frame, which the encoder reuses.
	frame = append([]byte(nil), frame...)
	samples := uint32(now.Sub(t.clock).Seconds() * 90000)
	t.clock = now
	// Packetize advances the time after the frame, so skip ahead first.
	t.packetizer.SkipSamples(samples)
	packets := t.packetizer.Packetize(frame, 0)
	for _, p := range packets {
		if t.delayExt != 0 {
			// Show each frame at once: a delay of 0 to 0.
			_ = p.SetExtension(t.delayExt, []byte{0, 0, 0})
		}
		h := p.Header.Clone()
		_, _ = t.out.WriteRTP(&h, p.Payload)
		t.history[p.SequenceNumber] = p
		delete(t.history, p.SequenceNumber-historySize)
	}
	if t.repeat == repeatAll || t.repeat == repeatSmall && len(packets) <= repeatMax {
		time.AfterFunc(repeatAfter, func() {
			t.mu.Lock()
			defer t.mu.Unlock()
			for _, p := range packets {
				t.again(p)
			}
		})
	}
}

// resend sends packets the browser says it misses.
func (t *track) resend(seqs []uint16) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, s := range seqs {
		t.again(t.history[s])
	}
}

// again sends a packet on the retransmission stream (RFC 4588), which has
// numbers of its own, with the packet's in front of it. The caller holds mu.
func (t *track) again(p *rtp.Packet) {
	if p == nil || t.rtxType == 0 || t.out == nil {
		return
	}
	h := p.Header.Clone()
	h.SSRC, h.PayloadType, h.SequenceNumber = t.rtxSSRC, t.rtxType, t.rtxSeq
	t.rtxSeq++
	b := binary.BigEndian.AppendUint16(make([]byte, 0, len(p.Payload)+2), p.SequenceNumber)
	_, _ = t.out.WriteRTP(&h, append(b, p.Payload...))
}
