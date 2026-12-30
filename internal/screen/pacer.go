package screen

import (
	"sync"
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/rtp"
)

// pacer spreads the packets of a frame over time, at burst times the target
// bitrate, since a slow link's queue drops what comes all at once. It sends
// any stream it's given, so retransmissions go out as well.
type pacer struct {
	mu      sync.Mutex
	to      interceptor.RTPWriter
	bitrate int
	queue   []pacedPacket
	queued  int
	closed  bool
	wake    chan struct{}
}

type pacedPacket struct {
	header     rtp.Header
	payload    []byte
	attributes interceptor.Attributes
}

const (
	burst = 2.5
	// packetOverhead is about what IP, UDP, RTP and SRTP add to a packet.
	packetOverhead = 60
	// maxQueued is when the pacer drops packets rather than keep them, which
	// a sender that asks Backlog first never gets to.
	maxQueued = 8 << 20
)

func newPacer() *pacer {
	p := &pacer{bitrate: 1_000_000, wake: make(chan struct{}, 1)}
	go p.run()
	return p
}

func (p *pacer) run() {
	next := time.Now()
	for range p.wake {
		for {
			p.mu.Lock()
			if p.closed {
				p.mu.Unlock()
				return
			}
			if len(p.queue) == 0 {
				p.queue = nil
				p.mu.Unlock()
				break
			}
			pkt, to, rate := p.queue[0], p.to, p.bitrate
			p.queue = p.queue[1:]
			size := len(pkt.payload) + packetOverhead
			p.queued -= size
			p.mu.Unlock()

			if now := time.Now(); next.Before(now.Add(-5 * time.Millisecond)) {
				next = now.Add(-5 * time.Millisecond)
			}
			// Sleeping takes a millisecond at least, so it's for more than that.
			if d := time.Until(next); d > time.Millisecond {
				time.Sleep(d)
			}
			if to != nil {
				_, _ = to.Write(&pkt.header, pkt.payload, pkt.attributes)
			}
			next = next.Add(time.Duration(float64(size*8) / (burst * float64(rate)) * float64(time.Second)))
		}
	}
}

// Backlog is how long what waits takes to go out.
func (p *pacer) Backlog() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return time.Duration(float64(p.queued*8) / (burst * float64(p.bitrate)) * float64(time.Second))
}

// SetTargetBitrate is part of gcc.Pacer.
func (p *pacer) SetTargetBitrate(bps int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.bitrate = max(bps, 50_000)
}

// AddStream is part of gcc.Pacer. There's one video stream, and what repeats
// its packets goes the same way.
func (p *pacer) AddStream(_ uint32, w interceptor.RTPWriter) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.to = w
}

func (p *pacer) Write(h *rtp.Header, payload []byte, a interceptor.Attributes) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.queued > maxQueued {
		return len(payload), nil
	}
	p.queue = append(p.queue, pacedPacket{h.Clone(), append([]byte(nil), payload...), a})
	p.queued += len(payload) + packetOverhead
	select {
	case p.wake <- struct{}{}:
	default:
	}
	return len(payload), nil
}

func (p *pacer) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		p.closed = true
		close(p.wake)
	}
	return nil
}
