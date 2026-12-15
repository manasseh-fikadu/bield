package desktop

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/manasseh-fikadu/bield/internal/guac"
)

// RDPPort is where Windows' Remote Desktop listens.
const RDPPort = 3389

// relayWait is how long a relay waits for guacd to connect to it, which it
// does once the handshake is done.
const relayWait = 30 * time.Second

// Guacd opens the desktops of Windows machines through guacd, Apache
// Guacamole's proxy, which speaks RDP to Remote Desktop on the machine and
// the Guacamole protocol to the browser.
//
// Remote Desktop listens on the machine's tailnet address, so it needs no
// SSH. The hub dials it over the tailnet, which guacd can't do when Bield
// runs its own Tailscale node, so the hub hands guacd the connection through
// a relay it listens for on 127.0.0.1, one connection each.
type Guacd struct {
	// Addr is guacd's address, such as 127.0.0.1:4822.
	Addr string
	// Dial dials over the tailnet.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	Log  *slog.Logger
}

// ReasonNoGuacd says why a Windows machine's desktop can't open on a Bield
// that has no guacd.
const ReasonNoGuacd = "Bield opens the desktops of Windows machines through guacd, Apache Guacamole's RDP proxy. " +
	"Run guacd next to Bield and start Bield with --guacd"

// ReasonNoRDP says why a Windows machine's desktop can't open when nothing
// answers on its Remote Desktop port, which is what Windows Home does.
const ReasonNoRDP = "Remote Desktop isn't answering on this machine. " + NoteWindowsEdition + " " +
	"On those, turn it on in Windows' Settings, under System, then Remote Desktop, " +
	"and check that Windows Firewall lets the tailnet reach port 3389"

// NoteWindowsEdition says which editions of Windows can host Remote Desktop.
// Bield can't tell a machine's edition, so the Desktop card says the same
// under Open desktop for every Windows machine whose desktop is ready.
const NoteWindowsEdition = "Windows Home can't host Remote Desktop: it needs Windows Pro, Enterprise, Education or Server."

// DialRDP connects to Remote Desktop at addr over the tailnet. Why it can't
// is an *UnavailableError.
func (g *Guacd) DialRDP(ctx context.Context, addr string) (net.Conn, error) {
	conn, err := g.Dial(ctx, "tcp", addr)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		g.log().Debug("couldn't reach Remote Desktop", "addr", addr, "error", err)
		return nil, &UnavailableError{Reason: ReasonNoRDP}
	}
	return conn, nil
}

// DialGuacd connects to guacd. Why it can't is an *UnavailableError.
func (g *Guacd) DialGuacd(ctx context.Context) (net.Conn, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", g.Addr)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &UnavailableError{Reason: "Bield couldn't reach guacd at " + g.Addr + ": " + err.Error()}
	}
	return conn, nil
}

func (g *Guacd) log() *slog.Logger {
	if g.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return g.Log
}

// A WindowsLogin is the Windows account the browser signs in as, which
// Bield passes to guacd and doesn't keep.
type WindowsLogin struct {
	Username, Password string
}

// rdpParams are guacd's parameters for an RDP connection to Remote Desktop
// through the relay at port, signed in as login.
func rdpParams(port int, login WindowsLogin) map[string]string {
	user, domain := login.Username, ""
	if d, u, ok := strings.Cut(user, `\`); ok {
		user, domain = u, d
	}
	return map[string]string{
		"hostname": "127.0.0.1",
		"port":     strconv.Itoa(port),
		"username": user,
		"password": login.Password,
		"domain":   domain,
		"security": "any",
		// The connection runs inside WireGuard to the machine's tailnet
		// address, which authenticated it. Remote Desktop's own certificate
		// is self-signed.
		"ignore-cert":           "true",
		"resize-method":         "display-update",
		"enable-font-smoothing": "true",
		"disable-audio":         "true",
		"client-name":           "Bield",
	}
}

// A WindowsSession is a Windows desktop open through guacd: Conn and Reader
// carry the Guacamole protocol between the browser and guacd.
type WindowsSession struct {
	// ID is guacd's ID for the connection.
	ID     string
	Conn   net.Conn
	Reader *guac.Reader
	rdp    net.Conn
	relay  net.Listener
	once   sync.Once
	done   chan struct{}
}

// WindowsOpen is how a Windows desktop opens: what Open needs, which
// OpenWindows's caller dialed beforehand, so it could say why it couldn't.
type WindowsOpen struct {
	// RDP is the connection to Remote Desktop, and Guacd the one to guacd.
	RDP, Guacd net.Conn
	Login      WindowsLogin
	Size       Size
	DPI        int
	Timezone   string
	// Name is who opens it, which guacd logs.
	Name string
}

// Open asks guacd for the desktop, through a relay to o.RDP, and returns it
// once guacd is ready. It takes o's connections, and closes them if it
// fails. Why guacd turned it down is a *guac.Error. ctx bounds the
// handshake.
func (g *Guacd) Open(ctx context.Context, o WindowsOpen) (*WindowsSession, error) {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		_ = o.RDP.Close()
		_ = o.Guacd.Close()
		return nil, err
	}
	s := &WindowsSession{Conn: o.Guacd, Reader: guac.NewReader(o.Guacd), rdp: o.RDP, relay: ln, done: make(chan struct{})}
	go s.serveRelay(g.log())
	relay, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		_ = ln.Close()
		_ = o.RDP.Close()
		_ = o.Guacd.Close()
		return nil, errors.New("the relay for guacd isn't on TCP")
	}
	port := relay.Port
	err = within(ctx, o.Guacd, func() error {
		var err error
		s.ID, err = guac.Handshake(o.Guacd, s.Reader, guac.Connection{
			Protocol:   "rdp",
			Params:     rdpParams(port, o.Login),
			Width:      o.Size.Width,
			Height:     o.Size.Height,
			DPI:        o.DPI,
			ImageTypes: []string{"image/png", "image/jpeg", "image/webp"},
			Timezone:   o.Timezone,
			Name:       o.Name,
		})
		return err
	})
	if err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

// serveRelay waits for guacd to connect to the relay, and then copies
// between it and Remote Desktop until either closes. It takes only the
// first connection, and only for relayWait, since anyone on the hub's
// machine could connect to 127.0.0.1.
func (s *WindowsSession) serveRelay(log *slog.Logger) {
	if tl, ok := s.relay.(*net.TCPListener); ok {
		_ = tl.SetDeadline(time.Now().Add(relayWait))
	}
	conn, err := s.relay.Accept()
	_ = s.relay.Close()
	if err != nil {
		select {
		case <-s.done:
		default:
			log.Info("guacd didn't connect to Remote Desktop's relay", "error", err)
		}
		_ = s.rdp.Close()
		return
	}
	go func() {
		<-s.done
		_ = conn.Close()
	}()
	ended := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(s.rdp, conn)
		ended <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(conn, s.rdp)
		ended <- struct{}{}
	}()
	<-ended
	_ = conn.Close()
	_ = s.rdp.Close()
}

// Close closes the desktop: the connection to guacd, and the one to
// Remote Desktop.
func (s *WindowsSession) Close() error {
	s.once.Do(func() {
		close(s.done)
		_ = s.relay.Close()
		_ = s.rdp.Close()
	})
	return s.Conn.Close()
}

// WindowsAddr says whether a device is a Windows machine, whose desktop
// Bield opens through guacd, and returns where its Remote Desktop is: on its
// first IPv4 address on the tailnet, or its first address.
func WindowsAddr(os string, ips []netip.Addr) (string, bool) {
	if os != "windows" || len(ips) == 0 {
		return "", false
	}
	ip := ips[0]
	for _, a := range ips {
		if a.Is4() {
			ip = a
			break
		}
	}
	return netip.AddrPortFrom(ip, RDPPort).String(), true
}
