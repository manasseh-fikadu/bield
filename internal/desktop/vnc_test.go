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
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/manasseh-fikadu/bield/internal/desktop"
	"github.com/manasseh-fikadu/bield/internal/ssh"
	"github.com/manasseh-fikadu/bield/internal/ssh/sshtest"
	"github.com/manasseh-fikadu/bield/internal/store"
	"github.com/manasseh-fikadu/bield/internal/tailnet"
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
	tests := []struct {
		name string
		// says is what the machine says listens on port 5900, and code
		// the script's exit code.
		says string
		code int
		want string // the reason, or "" for nil
	}{
		{name: "only loopback", says: "127.0.0.1\n"},
		{name: "IPv4 and IPv6 loopback", says: "127.0.0.1\n::1\n"},
		{name: "IPv4 loopback as IPv6", says: "::ffff:127.0.0.1\n"},
		{name: "nothing listens, which OpenVNC reports", says: ""},
		// A firewall or an ACL that stops the hub's connections doesn't
		// hide these.
		{name: "every IPv4 address", says: "0.0.0.0\n", want: desktop.ReasonVNCExposed},
		{name: "every IPv6 address", says: "::\n", want: desktop.ReasonVNCExposed},
		{name: "the tailnet address", says: "100.64.0.7\n", want: desktop.ReasonVNCExposed},
		{name: "loopback and the LAN", says: "127.0.0.1\n192.168.1.20\n", want: desktop.ReasonVNCExposed},
		{name: "a link-local address", says: "fe80::1%12\n", want: desktop.ReasonVNCExposed},
		{name: "not an address", says: "localhost\n", want: desktop.ReasonVNCUnchecked},
		{name: "the script failed", says: "127.0.0.1\n", code: 1, want: desktop.ReasonVNCUnchecked},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var args []string
			r := &fakeRemote{ps: func(ctx context.Context, _ string, a []string) (ssh.Result, error) {
				if _, ok := ctx.Deadline(); !ok {
					t.Error("CheckVNCExposed asked without a deadline")
				}
				args = a
				return ssh.Result{Stdout: []byte(tt.says), Code: tt.code}, nil
			}}
			err := desktop.NewManager(r, nil).CheckVNCExposed(t.Context(), "windows")
			checkReason(t, err, tt.want)
			if !slices.Equal(args, []string{"5900"}) {
				t.Errorf("asked about ports %q, want 5900", args)
			}
		})
	}

	t.Run("no answer in time", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			r := &fakeRemote{ps: func(ctx context.Context, _ string, _ []string) (ssh.Result, error) {
				<-ctx.Done()
				return ssh.Result{}, ctx.Err()
			}}
			start := time.Now()
			err := desktop.NewManager(r, nil).CheckVNCExposed(t.Context(), "windows")
			checkReason(t, err, desktop.ReasonVNCUnchecked)
			if waited := time.Since(start); waited != 30*time.Second {
				t.Errorf("waited %v, want 30s", waited)
			}
		})
	})

	t.Run("SSH fails", func(t *testing.T) {
		t.Parallel()
		r := &fakeRemote{ps: func(context.Context, string, []string) (ssh.Result, error) { return ssh.Result{}, ssh.ErrNotSetUp }}
		if err := desktop.NewManager(r, nil).CheckVNCExposed(t.Context(), "windows"); !errors.Is(err, ssh.ErrNotSetUp) {
			t.Errorf("CheckVNCExposed = %v, want ssh.ErrNotSetUp", err)
		}
	})

	t.Run("ends with ctx", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		r := &fakeRemote{ps: func(ctx context.Context, _ string, _ []string) (ssh.Result, error) { return ssh.Result{}, ctx.Err() }}
		if err := desktop.NewManager(r, nil).CheckVNCExposed(ctx, "windows"); !errors.Is(err, context.Canceled) {
			t.Errorf("CheckVNCExposed = %v, want context.Canceled", err)
		}
	})
}

// checkReason fails t unless err is an *UnavailableError with reason, or
// nil if reason is "".
func checkReason(t *testing.T, err error, reason string) {
	t.Helper()
	if reason == "" {
		if err != nil {
			t.Errorf("CheckVNCExposed = %v, want nil", err)
		}
		return
	}
	if u, ok := errors.AsType[*desktop.UnavailableError](err); !ok || u.Reason != reason {
		t.Errorf("CheckVNCExposed = %v, want %q", err, reason)
	}
}

// fakeNetTCPIP is a NetTCPIP module whose Get-NetTCPConnection lists the
// sockets listening on port 5900 at the addresses in $env:FAKE_LISTEN. When
// there are none, it writes an ObjectNotFound error, as Windows' does, and
// $env:FAKE_ERROR, if it's set, is a PermissionDenied error it writes
// instead of listing any. Windows' sees the script's
// $ErrorActionPreference, Stop, but a function in a module doesn't, so this
// one takes Stop unless it's told otherwise.
const fakeNetTCPIP = `function Get-NetTCPConnection {
  [CmdletBinding()] param([string]$State, [int]$LocalPort)
  if (-not $PSBoundParameters.ContainsKey('ErrorAction')) { $ErrorActionPreference = 'Stop' }
  if ($State -ne 'Listen') { throw "asked for $State sockets" }
  if ($env:FAKE_ERROR) { Write-Error -Message $env:FAKE_ERROR -Category PermissionDenied; return }
  $found = @($env:FAKE_LISTEN -split ',' | Where-Object { $_ -and $LocalPort -eq 5900 })
  if (-not $found) {
    Write-Error -Message "No MSFT_NetTCPConnection objects found with property 'LocalPort' equal to '$LocalPort'." -Category ObjectNotFound
  }
  $found | ForEach-Object { [pscustomobject]@{ LocalAddress = $_; LocalPort = $LocalPort; State = 'Listen' } }
}
`

// The script runs in PowerShell, through Bield's SSH, on a machine with a
// fake Get-NetTCPConnection: in Windows PowerShell on Windows, and
// elsewhere in PowerShell 7, pwsh, if this machine has it.
func TestCheckVNCExposedPowerShell(t *testing.T) {
	t.Parallel()
	name := "pwsh"
	if runtime.GOOS == "windows" {
		name = "powershell.exe"
	}
	pwsh, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("PowerShell (%s) isn't installed", name)
	}
	modules := t.TempDir()
	if err := os.Mkdir(filepath.Join(modules, "NetTCPIP"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modules, "NetTCPIP", "NetTCPIP.psm1"), []byte(fakeNetTCPIP), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name   string
		listen string
		// fail is an error Get-NetTCPConnection gives instead of an answer.
		fail string
		want string
	}{
		{name: "loopback", listen: "127.0.0.1"},
		{name: "nothing listens", listen: ""},
		{name: "every IPv4 address", listen: "127.0.0.1,0.0.0.0", want: desktop.ReasonVNCExposed},
		{name: "every IPv6 address", listen: "::", want: desktop.ReasonVNCExposed},
		{name: "it couldn't look", fail: "Access denied", want: desktop.ReasonVNCUnchecked},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := append(os.Environ(), "PSModulePath="+modules+string(os.PathListSeparator)+os.Getenv("PSModulePath"),
				"FAKE_LISTEN="+tt.listen, "FAKE_ERROR="+tt.fail)
			mgr := windowsMachine(t, func(x *sshtest.Exec) int {
				//nolint:noctx,gosec // G204: Bield's own command, and the handler ends when it does.
				cmd := exec.Command(pwsh, strings.Fields(x.Command)[1:]...)
				cmd.Stdin, cmd.Stdout, cmd.Stderr, cmd.Env = x.Stdin, x.Stdout, x.Stderr, env
				if exit, ok := errors.AsType[*exec.ExitError](cmd.Run()); ok {
					t.Logf("PowerShell exited with %d", exit.ExitCode())
					return exit.ExitCode()
				}
				return 0
			})
			checkReason(t, desktop.NewManager(desktop.SSH(mgr), nil).CheckVNCExposed(t.Context(), "pc"), tt.want)
		})
	}
}

// windowsMachine returns a Manager with SSH access to a Windows machine,
// pc, whose sshd runs commands with run.
func windowsMachine(t *testing.T, run sshtest.Handler) *ssh.Manager {
	t.Helper()
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "bield.db"), store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	pc := sshtest.New()
	t.Cleanup(pc.Close)
	pc.Handle(run)
	status := tailnet.Status{
		State: tailnet.StateRunning,
		Self:  tailnet.Device{ID: "bield", DNSName: "bield.example.ts.net", OS: "linux", Online: true},
		Peers: []tailnet.Device{{ID: "pc", HostName: "pc", OS: "windows", Online: true, IPs: []netip.Addr{netip.MustParseAddr("100.64.0.6")}}},
	}
	mgr := ssh.NewManager(ssh.Options{
		KeyDir:  t.TempDir(),
		Store:   st,
		Tailnet: func() tailnet.Snapshot { s := status; return tailnet.Snapshot{Status: &s} },
		Dial:    sshtest.Route(map[string]*sshtest.Server{"100.64.0.6": pc}),
	})
	if err := mgr.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	key, err := mgr.Key()
	if err != nil {
		t.Fatal(err)
	}
	pc.Authorize(key.PublicKey())
	if _, err := mgr.SetUp(t.Context(), "pc", "alice", ssh.DefaultPort, "admin@example.com"); err != nil {
		t.Fatal(err)
	}
	return mgr
}
