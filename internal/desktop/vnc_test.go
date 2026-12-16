package desktop_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/netip"
	"slices"
	"sync"
	"syscall"
	"testing"

	"github.com/manasseh-fikadu/bield/internal/desktop"
	"github.com/manasseh-fikadu/bield/internal/ssh"
)

// VNC Authentication's answers to the challenge 00 01 … 0f, from OpenSSL's
// DES with each password's bytes reversed as the key.
var vncAnswers = map[string]string{ //nolint:gosec // G101: made-up passwords, with what DES makes of them.
	"pass1234":    "347fb697af6577eb59ea23b55c25a3ff",
	"abc":         "9c22b4f2088c3465a1562c4b9d6edb04",
	"longerthan8": "76543820b2c358fe359083c192fa77c9",
}

// A tightVNC is a VNC server that asks for a password, as TightVNC does.
type tightVNC struct {
	// banner is the version it says, and types the security types it
	// offers, or, at 3.3, the one it picks.
	banner string
	types  []byte
	// password is the one it takes, and reason what it says when it turns
	// one down, at 3.8.
	password, reason string

	mu sync.Mutex
	// version is the one the client said, and clientInit the first byte it
	// sent after signing in.
	version    string
	clientInit []byte
	err        error
}

// serve answers a client on conn, then reads the ClientInit and echoes.
func (v *tightVNC) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	fail := func(err error) {
		v.mu.Lock()
		v.err = err
		v.mu.Unlock()
	}
	if _, err := io.WriteString(conn, v.banner); err != nil {
		fail(err)
		return
	}
	var version [12]byte
	if _, err := io.ReadFull(conn, version[:]); err != nil {
		fail(err)
		return
	}
	v.mu.Lock()
	v.version = string(version[:])
	v.mu.Unlock()
	old := string(version[:]) == "RFB 003.003\n"
	if old {
		_, _ = conn.Write(binary.BigEndian.AppendUint32(nil, uint32(v.types[0])))
		if v.types[0] != 2 {
			return
		}
	} else {
		_, _ = conn.Write(append([]byte{byte(len(v.types))}, v.types...)) //nolint:gosec // G115: a test's few types.
		if len(v.types) == 0 {
			_, _ = conn.Write(rfbString(v.reason))
			return
		}
		var picked [1]byte
		if _, err := io.ReadFull(conn, picked[:]); err != nil || picked[0] != 2 {
			fail(errors.New("the client didn't pick VNC Authentication"))
			return
		}
	}
	_, _ = conn.Write(seq(16))
	var answer [16]byte
	if _, err := io.ReadFull(conn, answer[:]); err != nil {
		fail(err)
		return
	}
	if hex.EncodeToString(answer[:]) != vncAnswers[v.password] {
		res := []byte{0, 0, 0, 1}
		if string(version[:]) == desktop.Version {
			res = append(res, rfbString(v.reason)...)
		}
		_, _ = conn.Write(res)
		return
	}
	_, _ = conn.Write([]byte{0, 0, 0, 0})
	var init [1]byte
	if _, err := io.ReadFull(conn, init[:]); err != nil {
		fail(err)
		return
	}
	v.mu.Lock()
	v.clientInit = init[:]
	v.mu.Unlock()
	_, _ = io.Copy(conn, conn)
}

// rfbString is s as RFB sends a string: its length, then it.
func rfbString(s string) []byte {
	return append(binary.BigEndian.AppendUint32(nil, uint32(len(s))), s...) //nolint:gosec // G115: a short test string.
}

func seq(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i)
	}
	return b
}

// openVNC opens v with password, through a remote whose SSH forwards to it,
// and returns the session and the address it dialed.
func openVNC(t *testing.T, v *tightVNC, password string) (*desktop.Session, string, error) {
	t.Helper()
	var dialed string
	r := &fakeRemote{dialTCP: func(addr string) (net.Conn, error) {
		dialed = addr
		server, client := net.Pipe()
		go v.serve(server)
		return client, nil
	}}
	s, err := desktop.NewManager(r, nil).OpenVNC(t.Context(), "windows", password)
	return s, dialed, err
}

func TestOpenVNC(t *testing.T) {
	t.Parallel()
	t.Run("signs in, then lets the browser in without a password", func(t *testing.T) {
		t.Parallel()
		v := &tightVNC{banner: "RFB 003.008\n", types: []byte{16, 2}, password: "pass1234"}
		s, dialed, err := openVNC(t, v, "pass1234")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()
		if dialed != desktop.VNCAddr || s.Mac() || s.RDP() != nil {
			t.Errorf("dialed %q, Mac %v, RDP %v; want %s over VNC", dialed, s.Mac(), s.RDP(), desktop.VNCAddr)
		}
		browser, hub := net.Pipe()
		defer func() { _ = browser.Close() }()
		greeted := make(chan error, 1)
		go func() { greeted <- s.Greet(t.Context(), hub) }()
		got := make([]byte, 12+2+4)
		if _, err := io.ReadFull(browser, got[:12]); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(browser, desktop.Version); err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadFull(browser, got[12:14]); err != nil {
			t.Fatal(err)
		}
		if _, err := browser.Write([]byte{1}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadFull(browser, got[14:]); err != nil {
			t.Fatal(err)
		}
		if err := <-greeted; err != nil {
			t.Fatal(err)
		}
		if want := append([]byte(desktop.Version), 1, 1, 0, 0, 0, 0); !bytes.Equal(got, want) {
			t.Errorf("the browser read %q, want %q: RFB 3.8, no security and OK", got, want)
		}
		// What the browser sends next is the ClientInit, which goes to the server.
		if _, err := s.Write([]byte{1}); err != nil {
			t.Fatal(err)
		}
		echo := make([]byte, 3)
		if _, err := s.Write([]byte("abc")); err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadFull(s, echo); err != nil || string(echo) != "abc" {
			t.Fatalf("read %q, %v from the server, want its echo", echo, err)
		}
		v.mu.Lock()
		defer v.mu.Unlock()
		if v.err != nil || v.version != desktop.Version || !bytes.Equal(v.clientInit, []byte{1}) {
			t.Errorf("the server heard %q and ClientInit %v, and failed with %v", v.version, v.clientInit, v.err)
		}
	})

	t.Run("watches input from the ClientInit on", func(t *testing.T) {
		t.Parallel()
		s, _, err := openVNC(t, &tightVNC{banner: "RFB 003.008\n", types: []byte{2}, password: "abc"}, "abc")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()
		inputs := 0
		w := s.Watch(func() { inputs++ })
		for _, b := range [][]byte{{1}, updateRequest, key, pointer} {
			_, _ = w.Write(b)
		}
		if inputs != 2 || w.Lost() {
			t.Errorf("inputs = %d, lost %v; want the key and the pointer", inputs, w.Lost())
		}
	})

	tests := []struct {
		name     string
		server   *tightVNC
		password string
		// version is what the hub says, and reason why it fails, if it does.
		version     string
		unavailable string
		denied      *desktop.VNCPasswordError
		fails       bool
	}{
		{name: "RFB 3.3, where the server picks", server: &tightVNC{banner: "RFB 003.003\n", types: []byte{2}, password: "pass1234"}, password: "pass1234", version: "RFB 003.003\n"},
		{name: "RFB 3.7", server: &tightVNC{banner: "RFB 003.007\n", types: []byte{2}, password: "pass1234"}, password: "pass1234", version: "RFB 003.007\n"},
		{name: "a newer version gets 3.8", server: &tightVNC{banner: "RFB 003.889\n", types: []byte{2}, password: "abc"}, password: "abc", version: desktop.Version},
		{name: "only the first 8 bytes count", server: &tightVNC{banner: "RFB 003.008\n", types: []byte{2}, password: "longerthan8"}, password: "longerthan8", version: desktop.Version},
		{
			name: "a wrong password, with why", server: &tightVNC{banner: "RFB 003.008\n", types: []byte{2}, password: "pass1234", reason: "Authentication failed"},
			password: "abc", version: desktop.Version, denied: &desktop.VNCPasswordError{Reason: "Authentication failed"},
		},
		{
			name: "a wrong password at 3.3 says nothing", server: &tightVNC{banner: "RFB 003.003\n", types: []byte{2}, password: "pass1234"},
			password: "abc", version: "RFB 003.003\n", denied: &desktop.VNCPasswordError{},
		},
		{name: "no password", server: &tightVNC{banner: "RFB 003.008\n", types: []byte{1}}, password: "abc", version: desktop.Version, unavailable: desktop.ReasonVNCNoPassword},
		{name: "no password at 3.3", server: &tightVNC{banner: "RFB 003.003\n", types: []byte{1}}, password: "abc", version: "RFB 003.003\n", unavailable: desktop.ReasonVNCNoPassword},
		{
			name: "turned away", server: &tightVNC{banner: "RFB 003.008\n", reason: "Too many security failures"},
			password: "abc", version: desktop.Version, unavailable: "the VNC server turned the connection away: Too many security failures",
		},
		{
			name: "no VNC Authentication", server: &tightVNC{banner: "RFB 003.008\n", types: []byte{16, 18}},
			password: "abc", version: desktop.Version, unavailable: "the VNC server doesn't offer VNC Authentication, which is how Bield signs in to it",
		},
		{name: "not a VNC server", server: &tightVNC{banner: "SSH-2.0-Open"}, password: "abc", fails: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			v := tt.server
			s, _, err := openVNC(t, v, tt.password)
			if s != nil {
				_ = s.Close()
			}
			v.mu.Lock()
			version := v.version
			v.mu.Unlock()
			if version != tt.version {
				t.Errorf("the hub said %q, want %q", version, tt.version)
			}
			u, unavailable := errors.AsType[*desktop.UnavailableError](err)
			denied, _ := errors.AsType[*desktop.VNCPasswordError](err)
			switch {
			case tt.unavailable != "":
				if !unavailable || u.Reason != tt.unavailable {
					t.Errorf("OpenVNC = %v, want %q", err, tt.unavailable)
				}
			case tt.denied != nil:
				if denied == nil || *denied != *tt.denied {
					t.Errorf("OpenVNC = %v, want %v", err, tt.denied)
				}
			case tt.fails:
				if err == nil || unavailable || denied != nil {
					t.Errorf("OpenVNC = %v, want it to fail", err)
				}
			case err != nil:
				t.Errorf("OpenVNC = %v", err)
			}
		})
	}

	t.Run("an sshd that doesn't forward the port", func(t *testing.T) {
		t.Parallel()
		r := &fakeRemote{dialTCP: func(addr string) (net.Conn, error) {
			return nil, &ssh.SocketError{Path: addr, Err: errors.New("administratively prohibited")}
		}}
		_, err := desktop.NewManager(r, nil).OpenVNC(t.Context(), "windows", "abc")
		if u, ok := errors.AsType[*desktop.UnavailableError](err); !ok || u.Reason != desktop.ReasonVNCNoForward {
			t.Fatalf("OpenVNC = %v, want ReasonVNCNoForward", err)
		}
	})

	t.Run("a browser that wants a password", func(t *testing.T) {
		t.Parallel()
		s, _, err := openVNC(t, &tightVNC{banner: "RFB 003.008\n", types: []byte{2}, password: "abc"}, "abc")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()
		browser, hub := net.Pipe()
		defer func() { _ = browser.Close() }()
		go func() {
			_, _ = io.CopyN(io.Discard, browser, 12)
			_, _ = io.WriteString(browser, desktop.Version)
			_, _ = io.CopyN(io.Discard, browser, 2)
			_, _ = browser.Write([]byte{2})
		}()
		if err := s.Greet(t.Context(), hub); err == nil {
			t.Error("Greet let in a browser that picked VNC Authentication, which Bield didn't offer")
		}
	})
}

func TestCheckVNCExposed(t *testing.T) {
	t.Parallel()
	v4, v6 := netip.MustParseAddr("100.64.0.7"), netip.MustParseAddr("fd7a:115c:a1e0::7")
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	tests := []struct {
		name string
		// answers are the addresses where something listens.
		answers []string
		exposed bool
	}{
		{name: "only loopback, so nothing answers"},
		{name: "on the tailnet's IPv4 address", answers: []string{"100.64.0.7:5900"}, exposed: true},
		{name: "on the tailnet's IPv6 address only", answers: []string{"[fd7a:115c:a1e0::7]:5900"}, exposed: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var dialed []string
			dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
				dialed = append(dialed, network+" "+addr)
				if _, ok := ctx.Deadline(); !ok {
					t.Error("CheckVNCExposed dialed without a deadline")
				}
				if slices.Contains(tt.answers, addr) {
					_, c := net.Pipe()
					return c, nil
				}
				return nil, refused
			}
			err := desktop.CheckVNCExposed(t.Context(), dial, []netip.Addr{v4, v6})
			u, ok := errors.AsType[*desktop.UnavailableError](err)
			switch {
			case tt.exposed && (!ok || u.Reason != desktop.ReasonVNCExposed):
				t.Errorf("CheckVNCExposed = %v, want ReasonVNCExposed", err)
			case !tt.exposed && err != nil:
				t.Errorf("CheckVNCExposed = %v, want nil", err)
			}
			if !tt.exposed && !slices.Equal(dialed, []string{"tcp 100.64.0.7:5900", "tcp [fd7a:115c:a1e0::7]:5900"}) {
				t.Errorf("dialed %q, want port 5900 on both addresses", dialed)
			}
		})
	}

	t.Run("ends with ctx", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		dial := func(ctx context.Context, _, _ string) (net.Conn, error) { return nil, ctx.Err() }
		if err := desktop.CheckVNCExposed(ctx, dial, []netip.Addr{v4, v6}); !errors.Is(err, context.Canceled) {
			t.Errorf("CheckVNCExposed = %v, want context.Canceled", err)
		}
	})

	t.Run("a real listener answers", func(t *testing.T) {
		t.Parallel()
		var lc net.ListenConfig
		ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ln.Close() }()
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				_ = c.Close()
			}
		}()
		// Port 5900 on the machine's address is the listener here.
		var d net.Dialer
		dial := func(ctx context.Context, network, _ string) (net.Conn, error) {
			return d.DialContext(ctx, network, ln.Addr().String())
		}
		if err := desktop.CheckVNCExposed(t.Context(), dial, []netip.Addr{v4}); err == nil {
			t.Error("CheckVNCExposed = nil for a server that answers")
		}
	})
}
