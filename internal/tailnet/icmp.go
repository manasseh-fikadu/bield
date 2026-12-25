package tailnet

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

// echoEvery is how often icmpEcho sends another request while it waits.
const echoEvery = time.Second

// icmpEcho pings ip with ICMP through the machine's network until a reply
// comes, and returns that reply's round trip. It uses the kernel's
// unprivileged ping sockets, so it needs no capability.
func icmpEcho(ctx context.Context, ip netip.Addr) (time.Duration, error) {
	network, listen, proto := "udp4", "0.0.0.0", 1
	var request, reply icmp.Type = ipv4.ICMPTypeEcho, ipv4.ICMPTypeEchoReply
	if ip.Is6() {
		network, listen, proto = "udp6", "::", 58
		request, reply = ipv6.ICMPTypeEchoRequest, ipv6.ICMPTypeEchoReply
	}
	conn, err := icmp.ListenPacket(network, listen)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return 0, fmt.Errorf("the kernel doesn't let Bield send pings; allow its group in net.ipv4.ping_group_range: %w", err)
		}
		return 0, err
	}
	defer func() { _ = conn.Close() }()
	defer context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })()

	// The kernel picks the ID, and only gives this socket replies to it. The
	// payload tells them from anything a peer makes up.
	payload := make([]byte, 16)
	_, _ = rand.Read(payload)
	to := &net.UDPAddr{IP: ip.AsSlice()}
	var sent []time.Time
	buf := make([]byte, 1500)
	for {
		msg := icmp.Message{Type: request, Body: &icmp.Echo{Seq: len(sent), Data: payload}}
		b, err := msg.Marshal(nil)
		if err != nil {
			return 0, err
		}
		sent = append(sent, time.Now())
		if _, err := conn.WriteTo(b, to); err != nil {
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
			return 0, fmt.Errorf("ping %s: %w", ip, err)
		}
		next := time.Now().Add(echoEvery)
		for {
			if err := conn.SetReadDeadline(next); err != nil {
				return 0, err
			}
			// ctx may have ended just before the deadline moved.
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
			n, from, err := conn.ReadFrom(buf)
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
			if ne, ok := errors.AsType[net.Error](err); ok && ne.Timeout() {
				break
			}
			if err != nil {
				return 0, fmt.Errorf("ping %s: %w", ip, err)
			}
			got, err := icmp.ParseMessage(proto, buf[:n])
			if err != nil || got.Type != reply {
				continue
			}
			echo, ok := got.Body.(*icmp.Echo)
			addr, isUDP := from.(*net.UDPAddr)
			if ok && isUDP && addr.IP.Equal(to.IP) && bytes.Equal(echo.Data, payload) && echo.Seq < len(sent) {
				return time.Since(sent[echo.Seq]), nil
			}
		}
	}
}
