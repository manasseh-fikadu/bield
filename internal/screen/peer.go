package screen

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/interceptor"
	"github.com/pion/interceptor/pkg/cc"
	"github.com/pion/logging"
	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"

	"github.com/manasseh-fikadu/bield/internal/screen/wire"
)

// The names of the data channels the browser opens.
const (
	inputChannel   = "input"
	controlChannel = "control"
)

// maxControl is the biggest message the control channel takes, which bounds
// the text for the clipboard.
const maxControl = 256 << 10

// peer is the WebRTC connection to the browser.
type peer struct {
	pc    *webrtc.PeerConnection
	track *track
	rate  *rate

	// keyWanted says the browser can't show anything until a key frame.
	keyWanted atomic.Bool
	// lost says the browser missed a packet at least once.
	lost      atomic.Bool
	connected chan struct{}
	failed    chan struct{}

	mu      sync.Mutex
	control *webrtc.DataChannel
	// early are the browser's candidates from before its offer.
	early []webrtc.ICECandidateInit
	// unreported are what goes on the control channel once it's open.
	unreported [][]byte
}

// peerEvents are what a peer calls. Each can be called at any time, from any
// goroutine.
type peerEvents struct {
	candidate func(wire.Candidate)
	// input is a packet from the input channel, and answers it.
	input   func([]byte) []byte
	control func([]byte)
}

func newPeer(on peerEvents) (*peer, error) {
	p := &peer{track: newTrack(), rate: newRate(), connected: make(chan struct{}), failed: make(chan struct{})}
	media, reg, err := p.media()
	if err != nil {
		return nil, err
	}
	// pion logs to the standard output by default, which is the hub's.
	se := webrtc.SettingEngine{LoggerFactory: &logging.DefaultLoggerFactory{
		Writer: os.Stderr, DefaultLogLevel: logging.LogLevelError,
	}}
	if err := se.SetEphemeralUDPPortRange(wire.MinPort, wire.MaxPort); err != nil {
		return nil, err
	}
	se.SetICETimeouts(5*time.Second, 15*time.Second, 2*time.Second)
	se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4, webrtc.NetworkTypeUDP6})
	// The default of a second makes a lost packet of the handshake show.
	se.SetDTLSRetransmissionInterval(400 * time.Millisecond)
	se.SetInterfaceFilter(usefulInterface)
	// The browser hides its own addresses behind names only its network can
	// ask for, which would take a multicast socket. It isn't needed: the
	// browser knows this machine's, and writes to them first.
	se.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	api := webrtc.NewAPI(webrtc.WithMediaEngine(media), webrtc.WithInterceptorRegistry(reg), webrtc.WithSettingEngine(se))
	if p.pc, err = api.NewPeerConnection(webrtc.Configuration{}); err != nil {
		return nil, err
	}
	sender, err := p.pc.AddTrack(p.track)
	if err != nil {
		return nil, errors.Join(err, p.close())
	}
	go p.readReports(sender)
	p.pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c != nil {
			i := c.ToJSON()
			on.candidate(wire.Candidate{Candidate: i.Candidate, SDPMid: i.SDPMid, SDPMLineIndex: i.SDPMLineIndex})
		}
	})
	p.pc.OnDataChannel(func(dc *webrtc.DataChannel) { p.channel(dc, on) })
	var connected, failed sync.Once
	p.pc.OnConnectionStateChange(func(s webrtc.PeerConnectionState) {
		switch s {
		case webrtc.PeerConnectionStateConnected:
			p.keyWanted.Store(true)
			connected.Do(func() { close(p.connected) })
		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed:
			failed.Do(func() { close(p.failed) })
		default:
		}
	})
	return p, nil
}

// media says what the video can be, and what goes with it.
func (p *peer) media() (*webrtc.MediaEngine, *interceptor.Registry, error) {
	me := &webrtc.MediaEngine{}
	feedback := []webrtc.RTCPFeedback{{Type: "nack"}, {Type: "nack", Parameter: "pli"}, {Type: "ccm", Parameter: "fir"}}
	// Main, Constrained High and Constrained Baseline. The encoder keeps to
	// what all of them have but CABAC, which every browser's decoder reads.
	for i, profile := range []string{"4d001f", "640c1f", "42e01f"} {
		pt := webrtc.PayloadType(102 + 2*i)
		err := errors.Join(
			me.RegisterCodec(webrtc.RTPCodecParameters{PayloadType: pt,
				MimeType: webrtc.MimeTypeH264, ClockRate: 90000, RTCPFeedback: feedback,
				SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=" + profile,
			}, webrtc.RTPCodecTypeVideo),
			me.RegisterCodec(webrtc.RTPCodecParameters{PayloadType: pt + 1,
				MimeType: webrtc.MimeTypeRTX, ClockRate: 90000, SDPFmtpLine: "apt=" + strconv.Itoa(int(pt)),
			}, webrtc.RTPCodecTypeVideo),
		)
		if err != nil {
			return nil, nil, err
		}
	}
	if err := me.RegisterHeaderExtension(webrtc.RTPHeaderExtensionCapability{URI: playoutDelayURI}, webrtc.RTPCodecTypeVideo); err != nil {
		return nil, nil, err
	}
	reg := &interceptor.Registry{}
	bwe, err := cc.NewInterceptor(func() (cc.BandwidthEstimator, error) { return p.rate, nil })
	if err != nil {
		return nil, nil, err
	}
	// The first is the closest to the network, so it sees each packet as it
	// goes out, with the number the browser reports it by.
	reg.Add(bwe)
	return me, reg, errors.Join(webrtc.ConfigureTWCCHeaderExtensionSender(me, reg), webrtc.ConfigureRTCPReports(reg))
}

// usefulInterface leaves out the interfaces of containers and virtual
// machines, which no browser is behind, and each of which would be one more
// address to try.
func usefulInterface(name string) bool {
	for _, p := range []string{"docker", "br-", "veth", "virbr", "vnet", "cni", "flannel", "cali", "podman", "lxc"} {
		if strings.HasPrefix(name, p) {
			return false
		}
	}
	return true
}

// answer takes the browser's offer and returns the answer.
func (p *peer) answer(offer string) (string, error) {
	if err := p.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}); err != nil {
		return "", fmt.Errorf("read the browser's offer: %w", err)
	}
	p.mu.Lock()
	early := p.early
	p.early = nil
	p.mu.Unlock()
	for _, c := range early {
		_ = p.pc.AddICECandidate(c)
	}
	answer, err := p.pc.CreateAnswer(nil)
	if err != nil {
		return "", err
	}
	if err := p.pc.SetLocalDescription(answer); err != nil {
		return "", err
	}
	if !strings.Contains(p.pc.LocalDescription().SDP, "H264") {
		return "", errors.New("this browser can't play H.264 video")
	}
	return p.pc.LocalDescription().SDP, nil
}

// add takes one of the browser's candidates. One that's no use, such as a
// name only the browser's network knows, is left out.
func (p *peer) add(c wire.Candidate) {
	i := webrtc.ICECandidateInit{
		Candidate: c.Candidate, SDPMid: c.SDPMid, SDPMLineIndex: c.SDPMLineIndex, UsernameFragment: c.UsernameFragment,
	}
	p.mu.Lock()
	if p.pc.RemoteDescription() == nil {
		p.early = append(p.early, i)
		p.mu.Unlock()
		return
	}
	p.mu.Unlock()
	_ = p.pc.AddICECandidate(i)
}

func (p *peer) channel(dc *webrtc.DataChannel, on peerEvents) {
	switch dc.Label() {
	case inputChannel:
		dc.OnMessage(func(m webrtc.DataChannelMessage) {
			if ack := on.input(m.Data); ack != nil {
				_ = dc.SendText(string(ack))
			}
		})
	case controlChannel:
		dc.OnOpen(func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			p.control = dc
			for _, b := range p.unreported {
				_ = dc.SendText(string(b))
			}
			p.unreported = nil
		})
		dc.OnMessage(func(m webrtc.DataChannelMessage) {
			if len(m.Data) <= maxControl {
				on.control(m.Data)
			}
		})
	}
}

// say sends a message on the control channel, once it's open.
func (p *peer) say(b []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.control == nil {
		p.unreported = append(p.unreported, b)
		return
	}
	_ = p.control.SendText(string(b))
}

// readReports reads what the browser says about the video: packets it
// misses, and that it needs a key frame.
func (p *peer) readReports(s *webrtc.RTPSender) {
	for {
		pkts, _, err := s.ReadRTCP()
		if err != nil {
			return
		}
		for _, pkt := range pkts {
			switch pkt := pkt.(type) {
			case *rtcp.TransportLayerNack:
				for _, n := range pkt.Nacks {
					p.track.resend(n.PacketList())
				}
				p.lost.Store(true)
			case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
				p.keyWanted.Store(true)
			}
		}
	}
}

// relayed says whether what connects the two sides goes through a relay.
func (p *peer) relayed() bool {
	pair, err := p.pc.SCTP().Transport().ICETransport().GetSelectedCandidatePair()
	if err != nil || pair == nil {
		return false
	}
	if pair.Remote.Typ == webrtc.ICECandidateTypeRelay {
		return true
	}
	// The relay's address can show up in a packet before the browser says
	// it's one. Then it's one the browser named later.
	return p.offeredRelay(net.JoinHostPort(pair.Remote.Address, strconv.Itoa(int(pair.Remote.Port))))
}

func (p *peer) offeredRelay(addr string) bool {
	for _, s := range p.pc.GetStats() {
		if c, ok := s.(webrtc.ICECandidateStats); ok && c.CandidateType == webrtc.ICECandidateTypeRelay &&
			net.JoinHostPort(c.IP, strconv.Itoa(int(c.Port))) == addr {
			return true
		}
	}
	return false
}

func (p *peer) close() error { return p.pc.Close() }
