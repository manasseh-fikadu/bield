package screen

import (
	"math"
	"sync"
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/interceptor/pkg/cc"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
)

// How much video to send, in bits a second.
const (
	minBitrate   = 200_000
	startBitrate = 1_500_000
	maxBitrate   = 8_000_000
)

const (
	twccURI = "http://www.ietf.org/id/draft-holmer-rmcat-transport-wide-cc-extensions-01"
	// rateWindow is how often the rate changes.
	rateWindow = 200 * time.Millisecond
	// maxStanding is how long packets may wait in the network's queues, at
	// the least over a rateWindow, before the rate goes down.
	maxStanding = 35 * time.Millisecond
	// lowestFor is how long the lowest delay seen counts as the network's
	// own, before a longer one can, as after a change of route.
	lowestFor = 20 * time.Second
	// maxLoss is the share of packets that can get lost before the rate goes
	// down. Wi-Fi loses a few with no queue anywhere.
	maxLoss = 0.1
	// lossSample is how many packets it takes to tell. With fewer, two lost by
	// chance are a tenth.
	lossSample = 80
	// maxDrain is the longest wait for a queue to empty after the rate went
	// down for it.
	maxDrain = 2 * time.Second
)

// rate decides how much video to send, from the time each packet arrived at
// the browser, which it says a few times a second.
//
// pion's own estimator (package gcc) takes what arrived as what the link can
// carry. A screen sends next to nothing while it's still, so its estimate
// falls to the least there is, and the next big change crawls. This one
// keeps the rate while the screen doesn't use it, raises it while it does
// and packets don't queue, and lowers it once they do.
type rate struct {
	pacer *pacer

	mu       sync.Mutex
	bitrate  int
	sent     map[uint16]sentPacket
	newest   uint16
	onChange func(int)
	extID    uint8

	// The rest is about the feedback since windowStart.
	windowStart time.Time
	standing    time.Duration
	arrived     int
	lost        int
	arrivedSize int
	// seenLost of seen packets got lost since the last time that was enough
	// to tell.
	seen, seenLost int
	// lossShare is about how much gets lost.
	lossShare float64
	// firstAt is when the window's first packet arrived, by the browser's
	// clock, and firstSize its size.
	firstAt   time.Duration
	firstSize int
	// limited says the screen had more to send than the rate let it.
	limited bool

	// slowStart says the link never got full yet.
	slowStart bool
	// capacity is what the link carried when it last was full.
	capacity int
	// The rate stays until heldUntil after it went down at loweredAt, for a
	// queue of loweredFor.
	loweredAt, heldUntil time.Time
	loweredFor           time.Duration

	lowest   time.Duration
	lowestAt time.Time
	// base is when the browser's clock, which starts anywhere, was at 0.
	base     time.Time
	lastTime time.Duration
	rtt      time.Duration
}

type sentPacket struct {
	at   time.Time
	size int
}

var _ cc.BandwidthEstimator = (*rate)(nil)

func newRate() *rate {
	r := &rate{
		pacer: newPacer(), bitrate: startBitrate, sent: map[uint16]sentPacket{},
		slowStart: true, standing: math.MaxInt64, lowest: math.MaxInt64,
	}
	r.pacer.SetTargetBitrate(startBitrate)
	return r
}

// AddStream is part of cc.BandwidthEstimator: it returns the writer that
// paces a stream.
func (r *rate) AddStream(info *interceptor.StreamInfo, w interceptor.RTPWriter) interceptor.RTPWriter {
	r.mu.Lock()
	for _, e := range info.RTPHeaderExtensions {
		if e.URI == twccURI {
			r.extID = uint8(e.ID) //nolint:gosec // G115: an extension's ID is 1 to 14.
		}
	}
	r.mu.Unlock()
	r.pacer.AddStream(info.SSRC, interceptor.RTPWriterFunc(func(h *rtp.Header, b []byte, a interceptor.Attributes) (int, error) {
		r.sending(h, len(b)+packetOverhead, time.Now())
		return w.Write(h, b, a)
	}))
	return r.pacer
}

func (r *rate) sending(h *rtp.Header, size int, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var ext rtp.TransportCCExtension
	if r.extID == 0 || ext.Unmarshal(h.GetExtension(r.extID)) != nil {
		return
	}
	r.newest = ext.TransportSequence
	r.sent[r.newest] = sentPacket{now, size}
	delete(r.sent, r.newest-8192)
}

// WriteRTCP is part of cc.BandwidthEstimator: it reads the browser's reports.
func (r *rate) WriteRTCP(pkts []rtcp.Packet, _ interceptor.Attributes) error {
	now := time.Now()
	for _, p := range pkts {
		if fb, ok := p.(*rtcp.TransportLayerCC); ok {
			r.feedback(fb, now)
		}
	}
	return nil
}

func (r *rate) feedback(fb *rtcp.TransportLayerCC, now time.Time) {
	r.mu.Lock()
	seq, delta := fb.BaseSequenceNumber, 0
	at := time.Duration(fb.ReferenceTime) * 64 * time.Millisecond
	left := int(fb.PacketStatusCount)
	one := func(symbol uint16) {
		if left == 0 {
			return
		}
		left--
		p, known := r.sent[seq]
		delete(r.sent, seq)
		seq++
		if symbol == rtcp.TypeTCCPacketNotReceived {
			if known {
				r.lost++
			}
			return
		}
		if symbol == rtcp.TypeTCCPacketReceivedWithoutDelta || delta >= len(fb.RecvDeltas) {
			return
		}
		at += time.Duration(fb.RecvDeltas[delta].Delta) * time.Microsecond
		delta++
		if known {
			r.packetArrived(p, at, now)
		}
	}
	for _, c := range fb.PacketChunks {
		switch c := c.(type) {
		case *rtcp.RunLengthChunk:
			for range c.RunLength {
				one(c.PacketStatusSymbol)
			}
		case *rtcp.StatusVectorChunk:
			for _, s := range c.SymbolList {
				one(s)
			}
		}
	}
	changed, bitrate, onChange := r.update(now), r.bitrate, r.onChange
	r.mu.Unlock()
	if changed {
		r.pacer.SetTargetBitrate(bitrate)
		if onChange != nil {
			onChange(bitrate)
		}
	}
}

// packetArrived counts a packet that arrived at a time of the browser's
// clock. How long it waited in queues is how much longer it took than the
// quickest packet, so the two clocks don't have to agree.
func (r *rate) packetArrived(p sentPacket, at time.Duration, now time.Time) {
	// The browser's clock wraps after 12 days, or starts over.
	if r.base.IsZero() || at < r.lastTime-time.Minute {
		r.base, r.lowest = p.at.Add(-at), math.MaxInt64
	}
	r.lastTime = at
	took := r.base.Add(at).Sub(p.at)
	if took <= r.lowest || now.Sub(r.lowestAt) > lowestFor {
		r.lowest, r.lowestAt = took, now
	}
	r.standing = min(r.standing, took-r.lowest)
	if r.arrived == 0 {
		r.firstAt, r.firstSize = at, p.size
	}
	r.arrived++
	r.arrivedSize += p.size
	if d := now.Sub(p.at); r.rtt == 0 || d < r.rtt {
		r.rtt = d
	} else {
		r.rtt += (d - r.rtt) / 64
	}
}

// update changes the rate once a window is over, and says whether it did.
func (r *rate) update(now time.Time) bool {
	if r.windowStart.IsZero() {
		r.windowStart = now
	}
	took := now.Sub(r.windowStart)
	if took < rateWindow || r.arrived+r.lost < 5 {
		return false
	}
	r.seen, r.seenLost = r.seen+r.arrived+r.lost, r.seenLost+r.lost
	lossy := false
	if r.seen >= lossSample {
		share := float64(r.seenLost) / float64(r.seen)
		lossy = share > maxLoss
		r.lossShare += (share - r.lossShare) / 3
		r.seen, r.seenLost = 0, 0
	}
	losing := r.seenLost > 4 && float64(r.seenLost) > maxLoss*float64(r.seen)
	standing := r.standing
	if r.arrived == 0 {
		standing = 0
	}
	// Using most of the rate says as much as wantsMore.
	limited := r.limited || float64(r.arrivedSize*8) > 0.6*float64(r.bitrate)*took.Seconds()
	carried := 0
	if span := r.lastTime - r.firstAt; span > rateWindow/4 {
		carried = int(float64((r.arrivedSize-r.firstSize)*8) / span.Seconds())
	}
	r.windowStart, r.standing, r.arrived, r.lost, r.arrivedSize, r.limited = now, math.MaxInt64, 0, 0, 0, false

	old := r.bitrate
	full := standing > maxStanding
	switch {
	case full || lossy:
		r.slowStart = false
		// The browser sees the effect of the last change after a round trip,
		// and then the queue takes a while to empty.
		growing := now.Sub(r.loweredAt) > r.rtt+rateWindow && standing > r.loweredFor+maxStanding
		if now.Before(r.heldUntil) && !growing {
			return false
		}
		r.bitrate = old * 7 / 10
		if full && carried > 0 {
			// Every packet found a queue, so what arrived is all the link
			// carries. Less than that empties the queue.
			r.capacity = carried
			r.bitrate = min(old*9/10, carried*8/10)
		}
		r.loweredAt, r.loweredFor = now, standing
		r.heldUntil = now.Add(r.rtt + rateWindow + min(standing*4, maxDrain))
	case !limited || losing || standing > maxStanding/2 || now.Before(r.heldUntil):
		return false
	case r.slowStart:
		r.bitrate = old * 3 / 2
	case old > r.capacity*85/100 && old < r.capacity*115/100:
		// Close to what filled the link last time, it takes care.
		r.bitrate = old * 101 / 100
	default:
		r.bitrate = old * 106 / 100
	}
	r.bitrate = min(maxBitrate, max(minBitrate, r.bitrate))
	return r.bitrate != old
}

// wantsMore says that the screen had to wait to send, or sent a frame worse
// than it could be, so the rate is worth raising.
func (r *rate) wantsMore() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.limited = true
}

// roundTrip is about the shortest time a packet's report takes to come back.
func (r *rate) roundTrip() time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.rtt
}

// losesFar says that enough packets get lost, on a way so long that asking for
// them again would hold up the picture, to send everything twice.
func (r *rate) losesFar() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lossShare > 0.01 && r.rtt > 100*time.Millisecond
}

// GetTargetBitrate is part of cc.BandwidthEstimator.
func (r *rate) GetTargetBitrate() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.bitrate
}

// OnTargetBitrateChange is part of cc.BandwidthEstimator.
func (r *rate) OnTargetBitrateChange(f func(int)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.onChange = f
}

// GetStats is part of cc.BandwidthEstimator.
func (r *rate) GetStats() map[string]any { return nil }

// Close is part of cc.BandwidthEstimator.
func (r *rate) Close() error { return r.pacer.Close() }
