package tailnet

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"time"

	"google.golang.org/protobuf/encoding/protowire"
)

// DefaultNetBirdSocket is where NetBird's daemon listens on Linux and macOS.
const DefaultNetBirdSocket = "/var/run/netbird.sock"

// maxDaemonReply is the longest status Bield reads from the daemon. A peer
// takes a few hundred bytes.
const maxDaemonReply = 32 << 20

// netbirdDaemon asks the NetBird daemon on this machine for its status. The
// daemon speaks gRPC, and Bield needs one call of it, so this makes the call
// with net/http: grpc-go and NetBird's own module would add megabytes to the
// binary, and that module pins other versions of what Tailscale uses.
type netbirdDaemon struct {
	socket string
	client *http.Client
}

func newNetBirdDaemon(socket string) *netbirdDaemon {
	var protocols http.Protocols
	protocols.SetUnencryptedHTTP2(true)
	return &netbirdDaemon{socket: socket, client: &http.Client{Transport: &http.Transport{
		Protocols: &protocols,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
	}}}
}

func (d *netbirdDaemon) close() { d.client.CloseIdleConnections() }

// The daemon's states that Bield treats apart, as its Status RPC names them.
const (
	netbirdConnected      = "Connected"
	netbirdConnecting     = "Connecting"
	netbirdNeedsLogin     = "NeedsLogin"
	netbirdLoginFailed    = "LoginFailed"
	netbirdSessionExpired = "SessionExpired"
)

// netbirdStatus is what Bield reads of the daemon's StatusResponse.
type netbirdStatus struct {
	state string
	// full is false if the daemon only gave its state. Since 0.83.0 it leaves
	// out the rest for a user who doesn't own its profile.
	full bool
	// management is the URL of the management server the daemon uses.
	management string
	self       netbirdSelf
	peers      []netbirdPeer
	relays     []netbirdRelay
}

type netbirdSelf struct {
	ips  []netip.Addr
	fqdn string
}

// netbirdPeer is a peer in the daemon's network map, which only has the
// peers that NetBird's policies connect to this machine.
type netbirdPeer struct {
	ips       []netip.Addr
	publicKey string
	fqdn      string
	connected bool
	relayed   bool
	// endpoint is the peer's ip:port on a direct path, and relay the address
	// of the relay server on a relayed one.
	endpoint, relay string
	handshake       time.Time
	rx, tx          int64
}

// netbirdRelay is a STUN, TURN or relay server that the daemon uses.
type netbirdRelay struct {
	uri       string
	available bool
}

func (s *netbirdStatus) peer(ip netip.Addr) (netbirdPeer, bool) {
	for _, p := range s.peers {
		if slices.Contains(p.ips, ip) {
			return p, true
		}
	}
	return netbirdPeer{}, false
}

// status asks for the daemon's full status. With probe, the daemon checks its
// STUN and relay servers first, which takes a few seconds.
func (d *netbirdDaemon) status(ctx context.Context, probe bool) (*netbirdStatus, error) {
	// StatusRequest: getFullPeerStatus = 1, shouldRunProbes = 2.
	msg := protowire.AppendTag(nil, 1, protowire.VarintType)
	msg = protowire.AppendVarint(msg, 1)
	if probe {
		msg = protowire.AppendTag(msg, 2, protowire.VarintType)
		msg = protowire.AppendVarint(msg, 1)
	}
	reply, err := d.call(ctx, "/daemon.DaemonService/Status", msg)
	if err != nil {
		return nil, d.explain(err)
	}
	st, err := parseNetBirdStatus(reply)
	if err != nil {
		return nil, fmt.Errorf("read the status of NetBird on this machine: %w", err)
	}
	return st, nil
}

// explain says what to do about an error from the daemon's socket.
func (d *netbirdDaemon) explain(err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ECONNREFUSED):
		return fmt.Errorf("NetBird isn't running on this machine; start it, or set BIELD_NETBIRD_SOCKET if its socket isn't %s: %w", d.socket, err)
	case errors.Is(err, fs.ErrPermission):
		return fmt.Errorf("the user Bield runs as may not use NetBird's socket; add it to the group that owns %s: %w", d.socket, err)
	}
	return fmt.Errorf("ask NetBird on this machine: %w", err)
}

// call makes a unary gRPC call and returns the reply's message.
func (d *netbirdDaemon) call(ctx context.Context, method string, msg []byte) ([]byte, error) {
	// A message is a byte that says whether it's compressed, its length, and
	// the message.
	frame := binary.BigEndian.AppendUint32([]byte{0}, uint32(len(msg))) //nolint:gosec // G115: Bield's requests are a few bytes.
	frame = append(frame, msg...)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://localhost"+method, bytes.NewReader(frame))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/grpc")
	req.Header.Set("TE", "trailers")
	res, err := d.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the daemon answered %s", res.Status)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxDaemonReply+1))
	if err != nil {
		return nil, err
	}
	// The trailers are only there once the body is read. A call that fails
	// before it has a message puts them in the headers.
	code := cmp.Or(res.Trailer.Get("Grpc-Status"), res.Header.Get("Grpc-Status"))
	if code != "0" {
		text := cmp.Or(res.Trailer.Get("Grpc-Message"), res.Header.Get("Grpc-Message"))
		if plain, err := url.PathUnescape(text); err == nil {
			text = plain
		}
		return nil, fmt.Errorf("the daemon answered with gRPC status %q: %s", code, text)
	}
	if len(body) > maxDaemonReply {
		return nil, errors.New("the daemon's answer is too long")
	}
	if len(body) < 5 || body[0] != 0 || int64(binary.BigEndian.Uint32(body[1:5])) != int64(len(body)-5) {
		return nil, errors.New("the daemon's answer isn't one plain gRPC message")
	}
	return body[5:], nil
}

// The field numbers below are from client/proto/daemon.proto in NetBird, whose
// messages only ever gain fields.

func parseNetBirdStatus(b []byte) (*netbirdStatus, error) {
	st := &netbirdStatus{}
	err := eachField(b, func(num protowire.Number, v wireValue) error {
		switch num {
		case 1:
			st.state = string(v.bytes)
		case 2:
			st.full = true
			return eachField(v.bytes, st.fullStatusField)
		default:
		}
		return nil
	})
	return st, err
}

func (st *netbirdStatus) fullStatusField(num protowire.Number, v wireValue) error {
	switch num {
	case 1: // ManagementState
		return eachField(v.bytes, func(num protowire.Number, v wireValue) error {
			if num == 1 {
				st.management = string(v.bytes)
			}
			return nil
		})
	case 3: // LocalPeerState
		return eachField(v.bytes, func(num protowire.Number, v wireValue) error {
			switch num {
			case 1, 8:
				st.self.ips = appendAddr(st.self.ips, v.bytes)
			case 4:
				st.self.fqdn = cleanFQDN(v.bytes)
			default:
			}
			return nil
		})
	case 4: // PeerState
		p, err := parseNetBirdPeer(v.bytes)
		if err != nil {
			return err
		}
		st.peers = append(st.peers, p)
	case 5: // RelayState
		var r netbirdRelay
		err := eachField(v.bytes, func(num protowire.Number, v wireValue) error {
			switch num {
			case 1:
				r.uri = string(v.bytes)
			case 2:
				r.available = v.num != 0
			default:
			}
			return nil
		})
		if err != nil {
			return err
		}
		st.relays = append(st.relays, r)
	default:
	}
	return nil
}

func parseNetBirdPeer(b []byte) (netbirdPeer, error) {
	var p netbirdPeer
	err := eachField(b, func(num protowire.Number, v wireValue) error {
		switch num {
		case 1, 20:
			p.ips = appendAddr(p.ips, v.bytes)
		case 2:
			p.publicKey = string(v.bytes)
		case 3:
			p.connected = string(v.bytes) == netbirdConnected
		case 5:
			p.relayed = v.num != 0
		case 9:
			p.fqdn = cleanFQDN(v.bytes)
		case 11:
			p.endpoint = string(v.bytes)
		case 12: // google.protobuf.Timestamp
			var sec, nsec int64
			if err := eachField(v.bytes, func(num protowire.Number, v wireValue) error {
				switch num {
				case 1:
					sec = int64(v.num) //nolint:gosec // G115: protobuf sends an int64 as these bits.
				case 2:
					nsec = int64(v.num) //nolint:gosec // G115: as above.
				default:
				}
				return nil
			}); err != nil {
				return err
			}
			// The daemon sends Go's zero time for a peer it never reached.
			if sec > 0 {
				p.handshake = time.Unix(sec, nsec)
			}
		case 13:
			p.rx = int64(v.num) //nolint:gosec // G115: as above.
		case 14:
			p.tx = int64(v.num) //nolint:gosec // G115: as above.
		case 18:
			p.relay = string(v.bytes)
		default:
		}
		return nil
	})
	return p, err
}

// wireValue is a field's value: num for a varint, and bytes for a string, a
// message or bytes.
type wireValue struct {
	num   uint64
	bytes []byte
}

// eachField calls f with each field of the protobuf message in b.
func eachField(b []byte, f func(protowire.Number, wireValue) error) error {
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return protowire.ParseError(n)
		}
		b = b[n:]
		var v wireValue
		switch typ {
		case protowire.VarintType:
			v.num, n = protowire.ConsumeVarint(b)
		case protowire.BytesType:
			v.bytes, n = protowire.ConsumeBytes(b)
		default:
			n = protowire.ConsumeFieldValue(num, typ, b)
		}
		if n < 0 {
			return protowire.ParseError(n)
		}
		b = b[n:]
		if err := f(num, v); err != nil {
			return err
		}
	}
	return nil
}

// appendAddr adds the address in b, which can have a prefix length, as the
// daemon writes its own.
func appendAddr(ips []netip.Addr, b []byte) []netip.Addr {
	s, _, _ := strings.Cut(string(b), "/")
	ip, err := netip.ParseAddr(s)
	if err != nil {
		return ips
	}
	return append(ips, ip.Unmap())
}

func cleanFQDN(b []byte) string { return strings.TrimSuffix(string(b), ".") }
