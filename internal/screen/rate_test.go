package screen

import (
	"math/rand/v2"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
)

// link is a network with a rate, a delay and a queue, which reports what
// arrived every 50 ms as a browser does.
type link struct {
	r       *rate
	bps     int
	delay   time.Duration
	loseOne int // One in how many packets gets lost, or 0.
	rnd     *rand.Rand
	seq     uint16
	free    time.Time
	// queued is how long each packet of late waited in the queue.
	queued []time.Duration
	report []arrival
	start  time.Time
}

type arrival struct {
	seq  uint16
	at   time.Time
	lost bool
}

// send sends a frame of n packets, spread as the pacer spreads them.
func (l *link) send(n int) {
	const size = 1200
	for range n {
		h := rtp.Header{Version: 2}
		ext, _ := (&rtp.TransportCCExtension{TransportSequence: l.seq}).Marshal()
		_ = h.SetExtension(1, ext)
		now := time.Now()
		l.r.sending(&h, size, now)
		if l.free.Before(now) {
			l.free = now
		}
		l.queued = append(l.queued, l.free.Sub(now))
		l.free = l.free.Add(time.Duration(size * 8 * int(time.Second) / l.bps))
		l.report = append(l.report, arrival{l.seq, l.free.Add(l.delay), l.loseOne > 0 && l.rnd.IntN(l.loseOne) == 0})
		l.seq++
		time.Sleep(time.Duration(float64(size*8) / (burst * float64(l.r.GetTargetBitrate())) * float64(time.Second)))
	}
}

// deliver reports what arrived by now.
func (l *link) deliver() {
	n := 0
	for n < len(l.report) && time.Since(l.report[n].at) >= l.delay {
		n++
	}
	if n == 0 {
		return
	}
	got := l.report[:n]
	l.report = l.report[n:]
	base := got[0].at.Sub(l.start).Truncate(64 * time.Millisecond)
	fb := &rtcp.TransportLayerCC{
		BaseSequenceNumber: got[0].seq, PacketStatusCount: uint16(n), ReferenceTime: uint32(base / (64 * time.Millisecond)), //nolint:gosec // G115: a few seconds.
	}
	last := l.start.Add(base)
	for _, a := range got {
		s := rtcp.TypeTCCPacketReceivedLargeDelta
		if a.lost {
			s = rtcp.TypeTCCPacketNotReceived
		} else {
			fb.RecvDeltas = append(fb.RecvDeltas, &rtcp.RecvDelta{Type: s, Delta: a.at.Sub(last).Microseconds()})
			last = a.at
		}
		fb.PacketChunks = append(fb.PacketChunks, &rtcp.RunLengthChunk{PacketStatusSymbol: s, RunLength: 1})
	}
	l.r.feedback(fb, time.Now())
}

// run sends 30 frames a second for a while, each of what the rate allows, or
// of idle packets.
func (l *link) run(d time.Duration, idle int) {
	for end := time.Now().Add(d); time.Now().Before(end); {
		next := time.Now().Add(frameInterval)
		n := idle
		if n == 0 {
			n = max(1, l.r.GetTargetBitrate()/30/8/1200)
			l.r.wantsMore()
		}
		l.send(n)
		l.deliver()
		time.Sleep(time.Until(next))
	}
}

func newLink(bps int, delay time.Duration) *link {
	r := newRate()
	r.AddStream(&interceptor.StreamInfo{RTPHeaderExtensions: []interceptor.RTPHeaderExtension{{URI: twccURI, ID: 1}}},
		interceptor.RTPWriterFunc(func(*rtp.Header, []byte, interceptor.Attributes) (int, error) { return 0, nil }))
	return &link{r: r, bps: bps, delay: delay, start: time.Now(), rnd: rand.New(rand.NewPCG(1, 2))} //nolint:gosec // G404: the same losses each time.
}

func TestRate(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		bps      int
		delay    time.Duration
		loseOne  int
		idle     int
		min, max int
	}{
		{name: "a fast network", bps: 100_000_000, delay: 2 * time.Millisecond, min: maxBitrate, max: maxBitrate},
		{name: "a link of 3 Mbit/s", bps: 3_000_000, delay: 80 * time.Millisecond, min: 2_000_000, max: 3_300_000},
		{name: "a link of 1 Mbit/s", bps: 1_000_000, delay: 80 * time.Millisecond, min: 700_000, max: 1_150_000},
		{name: "a slower link than the least", bps: 100_000, delay: 40 * time.Millisecond, min: minBitrate, max: minBitrate},
		{name: "2% of packets lost", bps: 100_000_000, delay: 20 * time.Millisecond, loseOne: 50, min: 6_000_000, max: maxBitrate},
		{name: "4% lost on a slow link", bps: 1_500_000, delay: 160 * time.Millisecond, loseOne: 25, min: 900_000, max: 1_700_000},
		{name: "a quarter of packets lost", bps: 100_000_000, delay: 20 * time.Millisecond, loseOne: 4, min: minBitrate, max: 500_000},
		{name: "a still screen keeps its rate", bps: 100_000_000, delay: 20 * time.Millisecond, idle: 1, min: startBitrate, max: startBitrate},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				l := newLink(tt.bps, tt.delay)
				defer func() { _ = l.r.Close() }()
				l.loseOne = tt.loseOne
				l.run(10*time.Second, tt.idle)
				l.queued = nil
				l.run(10*time.Second, tt.idle)
				slices.Sort(l.queued)
				if q := l.queued[len(l.queued)*9/10]; tt.bps > minBitrate && q > 90*time.Millisecond {
					t.Errorf("a tenth of the packets wait %v or longer", q)
				}
				if got := l.r.GetTargetBitrate(); got < tt.min || got > tt.max {
					t.Errorf("after 20 seconds the rate is %d, want %d to %d", got, tt.min, tt.max)
				}
			})
		})
	}
}

func TestPacer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		p := newPacer()
		defer func() { _ = p.Close() }()
		var last time.Time
		sent := 0
		p.AddStream(0, interceptor.RTPWriterFunc(func(*rtp.Header, []byte, interceptor.Attributes) (int, error) {
			sent++
			last = time.Now()
			return 0, nil
		}))
		p.SetTargetBitrate(1_000_000)
		start := time.Now()
		for range 100 {
			_, _ = p.Write(&rtp.Header{}, make([]byte, 1250-packetOverhead), nil)
		}
		// A million bits at 2.5 million a second take 400 ms, 4 for each packet. By now the first
		// is out and the second is next, so neither is in the backlog.
		synctest.Wait()
		if got := p.Backlog(); got != 392*time.Millisecond {
			t.Errorf("Backlog() = %v, want 392ms", got)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if took := last.Sub(start); sent != 100 || took < 380*time.Millisecond || took > 410*time.Millisecond {
			t.Errorf("sent %d packets in %v, want 100 in 0.4 seconds", sent, took)
		}
		if got := p.Backlog(); got != 0 {
			t.Errorf("Backlog() = %v at the end, want 0", got)
		}
	})
}
