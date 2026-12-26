// Package sshtest provides a fake SSH server for tests, so they never need
// a real one. Its connections are net.Pipe pairs, which block on channels
// rather than sockets, so it works inside synctest. Plug Server.Dial, or
// Route for several servers, into whatever dials the machines, such as
// tailnettest.Tailnet.SetDialer.
package sshtest

import (
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/pkg/sftp"
	gossh "golang.org/x/crypto/ssh"
)

// Server is a fake sshd whose answers the test sets. It lets in the keys
// given to Authorize, as any user, and runs every command and shell with
// the Handler given to Handle. Create one with New.
type Server struct {
	mu      sync.Mutex
	hostKey gossh.Signer
	// others are more host keys, which the server also offers.
	others     []gossh.Signer
	authorized [][]byte
	// kex are the key exchanges the server takes, or nil for Go's defaults,
	// and kexUsed the one each login used.
	kex     []string
	kexUsed []string
	handler Handler
	sockets map[string]func(net.Conn)
	ports   map[string]func(net.Conn)
	// sftp is the folder SFTP starts in, or "" while the server offers none.
	sftp   string
	refuse bool
	// noLogin is what the server's login shell says while it's one that
	// runs nothing, and whether it is.
	noLogin    string
	hasNoLogin bool
	// tailscale is the policy of a server that answers as Tailscale SSH
	// does, or nil.
	tailscale *Policy
	// holds are the logins that wait for a browser check, which Drop ends.
	holds    []chan struct{}
	dialed   []string
	logins   []string
	conns    map[net.Conn]struct{}
	accepted int
	closed   bool
	wg       sync.WaitGroup
}

// Exec is a command, or a login shell, that a client started.
type Exec struct {
	// User is who the client logged in as.
	User string
	// Command is what the client asked to run, or "" for a login shell.
	Command string
	// Pty is the terminal the client asked for, or nil if it didn't.
	Pty *Pty
	// Stdin reads what the client sends. It ends when the client closes
	// it or goes away.
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	// Resized receives each new size the client gives the terminal. It's
	// closed when the session ends.
	Resized <-chan Size
}

// Pty is a terminal a client asked for.
type Pty struct {
	// Term is its TERM, such as xterm-256color.
	Term string
	Size
}

// Size is a terminal's size in characters.
type Size struct {
	Cols, Rows int
}

// Handler runs a command and returns its exit status.
type Handler func(e *Exec) int

// New returns a server with a new host key, which runs nothing until Handle
// says how.
func New() *Server {
	return &Server{
		hostKey: newSigner(),
		sockets: map[string]func(net.Conn){},
		ports:   map[string]func(net.Conn){},
		conns:   map[net.Conn]struct{}{},
		handler: func(e *Exec) int {
			_, _ = io.WriteString(e.Stderr, "sshtest: no handler\n")
			return 127
		},
	}
}

func newSigner() gossh.Signer {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	signer, err := gossh.NewSignerFromKey(priv)
	if err != nil {
		panic(err)
	}
	return signer
}

// HostKey returns the server's host key.
func (s *Server) HostKey() gossh.PublicKey {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hostKey.PublicKey()
}

// ChangeHostKey gives the server a new host key, as reinstalling a machine
// does, and returns it.
func (s *Server) ChangeHostKey() gossh.PublicKey {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hostKey = newSigner()
	return s.hostKey.PublicKey()
}

// AddHostKey gives the server another host key, of another type, as sshd
// has one of each. A client picks the type it prefers.
func (s *Server) AddHostKey(key crypto.Signer) gossh.PublicKey {
	signer, err := gossh.NewSignerFromSigner(key)
	if err != nil {
		panic(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.others = append(s.others, signer)
	return signer.PublicKey()
}

// SetKeyExchanges makes the server take only these key exchanges from now on,
// as an older sshd does.
func (s *Server) SetKeyExchanges(algos ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.kex = algos
}

// KeyExchanges returns the key exchange that each login used, in order.
func (s *Server) KeyExchanges() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.kexUsed)
}

// Authorize lets clients log in with the key in an authorized_keys line,
// which may have options. It panics if the line has no key.
func (s *Server) Authorize(line string) {
	key, _, _, _, err := gossh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		panic("sshtest: authorize " + line + ": " + err.Error())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.authorized = append(s.authorized, key.Marshal())
}

// Handle makes h run the commands and shells that clients start from now
// on, in place of NoLogin.
func (s *Server) Handle(h Handler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handler, s.hasNoLogin = h, false
}

// HandleSocket makes h serve each connection a client opens to the Unix
// socket at path, as OpenSSH's direct-streamlocal does. A client can't
// open a socket that has no handler, and a nil h takes it away, as a
// program that stops listening does.
func (s *Server) HandleSocket(path string, h func(net.Conn)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if h == nil {
		delete(s.sockets, path)
		return
	}
	s.sockets[path] = h
}

// HandlePort makes h serve each connection a client opens to addr, a host
// and port as the client names them, such as 127.0.0.1:5900, as OpenSSH's
// direct-tcpip does. A client can't open an address that has no handler, and
// a nil h takes it away.
func (s *Server) HandlePort(addr string, h func(net.Conn)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if h == nil {
		delete(s.ports, addr)
		return
	}
	s.ports[addr] = h
}

// ServeSFTP makes the server offer SFTP, on the real file system, starting in
// the folder home. The paths a client sends are the test machine's.
func (s *Server) ServeSFTP(home string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sftp = home
}

// NoLogin makes the server answer as sshd does for an account with no login
// shell, such as /usr/sbin/nologin: it lets clients in, but every command,
// shell and subsystem, SFTP included, prints say on stdout and exits 1, as
// nologin does. An empty say is /bin/false, which says nothing. Handle
// gives it a shell again.
func (s *Server) NoLogin(say string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.noLogin, s.hasNoLogin = say, true
}

// noLoginHandler prints say and exits 1.
func noLoginHandler(say string) Handler {
	return func(e *Exec) int {
		_, _ = io.WriteString(e.Stdout, say)
		return 1
	}
}

// Policy is what the tailnet policy says of the client that logs in to a
// server that answers as Tailscale SSH does.
type Policy int

// The policies a server can follow.
const (
	// PolicyAccept lets the client in, whatever key it has, as an "accept"
	// rule does.
	PolicyAccept Policy = iota
	// PolicyCheck holds the login while it asks the client to visit a URL, as
	// a "check" rule does.
	PolicyCheck
	// PolicyDenyNode turns the client away: no rule lets it SSH to this
	// machine.
	PolicyDenyNode
	// PolicyDenyUser turns the client away: no rule lets it log in as the
	// user it asked for.
	PolicyDenyUser
)

// The banners that Tailscale SSH sends before it turns a client away or
// holds it. CheckBanner is what the control server's check action says.
const (
	CheckBanner    = "# Tailscale SSH requires an additional check.\n# To authenticate, visit: https://login.tailscale.com/a/abc123\n"
	DenyNodeBanner = "tailscale: tailnet policy does not permit you to SSH to this node\n"
	DenyUserBanner = "tailscale: tailnet policy does not permit you to SSH as user %q\n"
)

// TailscaleSSH makes the server answer as Tailscale SSH does: it says so in
// its version, takes a client in without a key if p lets it, and otherwise
// sends a banner that says why not. It forwards only the sockets that
// Tailscale SSH does, which leaves out /var/run/docker.sock. Authorize makes no difference.
func (s *Server) TailscaleSSH(p Policy) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tailscale = &p
}

// tailscaleForwards reports whether Tailscale SSH forwards the socket at path
// for user: it only does in the user's own home and /run/user folder, and in
// /tmp. Everyone but root has the UID 1000 here.
func tailscaleForwards(user, path string) bool {
	home, uid := "/home/"+user+"/", "1000"
	if user == "root" {
		home, uid = "/root/", "0"
	}
	return slices.ContainsFunc([]string{home, "/tmp/", "/run/user/" + uid + "/"}, func(dir string) bool {
		return strings.HasPrefix(path, dir)
	})
}

// Refuse makes Dial refuse connections while refuse is true, as if nothing
// listened.
func (s *Server) Refuse(refuse bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refuse = refuse
}

// Dialed returns the addresses Dial was called with, in order.
func (s *Server) Dialed() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.dialed)
}

// Logins returns the users that clients logged in as, in order.
func (s *Server) Logins() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.logins)
}

// Conns returns how many connections are open.
func (s *Server) Conns() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.conns)
}

// Accepted returns how many connections Dial has made.
func (s *Server) Accepted() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.accepted
}

// Dial connects to the server, whatever addr is, unless Refuse says not to.
func (s *Server) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dialed = append(s.dialed, addr)
	if s.refuse || s.closed {
		return nil, &net.OpError{Op: "dial", Net: network, Err: syscall.ECONNREFUSED}
	}
	client, server := s.pipe()
	s.accepted++
	s.conns[server] = struct{}{}
	s.wg.Go(func() { s.serve(server) })
	return client, nil
}

// pipe returns the two ends of an in-memory connection. Both ends of an SSH
// connection write their version first, so a write can't wait for the other
// end to read, as it does on a net.Pipe: two pipes with a goroutine copying
// between them in each direction let each end write a little before the
// other reads.
func (s *Server) pipe() (client, server net.Conn) {
	client, clientEnd := net.Pipe()
	serverEnd, server := net.Pipe()
	copyTo := func(dst, src net.Conn) {
		_, _ = io.Copy(dst, src)
		_ = dst.Close()
		_ = src.Close()
	}
	s.wg.Go(func() { copyTo(serverEnd, clientEnd) })
	s.wg.Go(func() { copyTo(clientEnd, serverEnd) })
	return client, server
}

// Route returns a dial function that connects to the server for the host
// in each address, such as "100.64.0.2", and refuses hosts it doesn't know.
func Route(servers map[string]*Server) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		s, ok := servers[host]
		if !ok {
			return nil, &net.OpError{Op: "dial", Net: network, Err: syscall.ECONNREFUSED}
		}
		return s.Dial(ctx, network, addr)
	}
}

// Drop closes every open connection, as a machine that goes away does.
func (s *Server) Drop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.conns {
		_ = c.Close()
	}
	for _, h := range s.holds {
		close(h)
	}
	s.holds = nil
}

// Close closes every connection, refuses new ones, and waits for the
// handlers to return.
func (s *Server) Close() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.Drop()
	s.wg.Wait()
}

func (s *Server) serve(conn net.Conn) {
	defer func() {
		_ = conn.Close()
		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
	}()
	s.mu.Lock()
	config := &gossh.ServerConfig{
		KeyExchanges: s.kex,
		PublicKeyCallback: func(_ gossh.ConnMetadata, key gossh.PublicKey) (*gossh.Permissions, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			for _, k := range s.authorized {
				if slices.Equal(k, key.Marshal()) {
					return &gossh.Permissions{}, nil
				}
			}
			return nil, errors.New("sshtest: key not authorized")
		},
	}
	config.AddHostKey(s.hostKey)
	for _, k := range s.others {
		config.AddHostKey(k)
	}
	if s.tailscale != nil {
		s.tailscaleConfig(config)
	}
	s.mu.Unlock()
	sconn, chans, reqs, err := gossh.NewServerConn(conn, config)
	if err != nil {
		return
	}
	s.mu.Lock()
	s.logins = append(s.logins, sconn.User())
	if c, ok := sconn.Conn.(gossh.AlgorithmsConnMetadata); ok {
		s.kexUsed = append(s.kexUsed, c.Algorithms().KeyExchange)
	}
	s.mu.Unlock()
	defer func() { _ = sconn.Close() }()
	go gossh.DiscardRequests(reqs)
	var wg sync.WaitGroup
	defer wg.Wait()
	for nc := range chans {
		switch nc.ChannelType() {
		case "session":
			ch, reqs, err := nc.Accept()
			if err != nil {
				continue
			}
			wg.Go(func() { s.session(sconn.User(), ch, reqs) })
		case "direct-streamlocal@openssh.com":
			var msg struct {
				SocketPath string
				Reserved0  string
				Reserved1  uint32
			}
			if err := gossh.Unmarshal(nc.ExtraData(), &msg); err != nil {
				_ = nc.Reject(gossh.ConnectionFailed, "bad request")
				continue
			}
			s.mu.Lock()
			h := s.sockets[msg.SocketPath]
			prohibited := s.tailscale != nil && !tailscaleForwards(sconn.User(), msg.SocketPath)
			s.mu.Unlock()
			if prohibited {
				_ = nc.Reject(gossh.Prohibited, fmt.Sprintf("socket path %q is not in an allowed directory: ssh: rejected", msg.SocketPath))
				continue
			}
			s.forward(&wg, nc, h)
		case "direct-tcpip":
			var msg struct {
				Host       string
				Port       uint32
				OriginHost string
				OriginPort uint32
			}
			if err := gossh.Unmarshal(nc.ExtraData(), &msg); err != nil {
				_ = nc.Reject(gossh.ConnectionFailed, "bad request")
				continue
			}
			s.mu.Lock()
			h := s.ports[net.JoinHostPort(msg.Host, strconv.FormatUint(uint64(msg.Port), 10))]
			s.mu.Unlock()
			s.forward(&wg, nc, h)
		default:
			_ = nc.Reject(gossh.UnknownChannelType, "unknown channel type")
		}
	}
}

// forward accepts nc, a channel to a socket or port, if h serves it, and
// rejects it if not.
func (s *Server) forward(wg *sync.WaitGroup, nc gossh.NewChannel, h func(net.Conn)) {
	if h == nil {
		_ = nc.Reject(gossh.ConnectionFailed, "open failed")
		return
	}
	ch, reqs, err := nc.Accept()
	if err != nil {
		return
	}
	go gossh.DiscardRequests(reqs)
	wg.Go(func() {
		c := &chanConn{Channel: ch}
		defer func() { _ = c.Close() }()
		h(c)
	})
}

// tailscaleConfig makes config follow the server's Tailscale SSH policy, the
// way tailscaled does: it lets in "none" authentication and any key
// alike, and the policy decides.
func (s *Server) tailscaleConfig(config *gossh.ServerConfig) {
	var pre gossh.ServerPreAuthConn
	hold := make(chan struct{})
	s.holds = append(s.holds, hold)
	auth := func(c gossh.ConnMetadata) (*gossh.Permissions, error) {
		s.mu.Lock()
		policy := *s.tailscale
		s.mu.Unlock()
		banner := ""
		switch policy {
		case PolicyAccept:
			return &gossh.Permissions{}, nil
		case PolicyCheck:
			_ = pre.SendAuthBanner(CheckBanner)
			<-hold
		case PolicyDenyNode:
			banner = DenyNodeBanner
		case PolicyDenyUser:
			banner = fmt.Sprintf(DenyUserBanner, c.User())
		}
		if banner != "" {
			_ = pre.SendAuthBanner(banner)
		}
		// An empty partial success ends the login, as tailscaled's does.
		return nil, &gossh.PartialSuccessError{}
	}
	config.ServerVersion = "SSH-2.0-Tailscale"
	config.PreAuthConnCallback = func(c gossh.ServerPreAuthConn) { pre = c }
	config.NoClientAuth = true
	config.NoClientAuthCallback = auth
	config.PublicKeyCallback = func(c gossh.ConnMetadata, _ gossh.PublicKey) (*gossh.Permissions, error) {
		return auth(c)
	}
}

// session runs the requests on one session channel.
func (s *Server) session(user string, ch gossh.Channel, reqs <-chan *gossh.Request) {
	defer func() { _ = ch.Close() }()
	resized := make(chan Size, 64)
	defer close(resized)
	var (
		pty     *Pty
		started bool
		exited  = make(chan int, 1)
	)
	for {
		var req *gossh.Request
		select {
		case r, ok := <-reqs:
			if !ok {
				return
			}
			req = r
		case code := <-exited:
			status := struct{ Status uint32 }{uint32(code)} //nolint:gosec // G115: exit statuses are small.
			_, _ = ch.SendRequest("exit-status", false, gossh.Marshal(&status))
			return
		}
		ok := false
		switch req.Type {
		case "pty-req":
			var msg struct {
				Term                      string
				Cols, Rows, Width, Height uint32
				Modes                     string
			}
			if gossh.Unmarshal(req.Payload, &msg) == nil && !started {
				pty, ok = &Pty{Term: msg.Term, Size: Size{int(msg.Cols), int(msg.Rows)}}, true
			}
		case "window-change":
			var msg struct{ Cols, Rows, Width, Height uint32 }
			if gossh.Unmarshal(req.Payload, &msg) == nil {
				select {
				case resized <- Size{int(msg.Cols), int(msg.Rows)}:
				default:
				}
			}
		case "env":
			ok = true
		case "subsystem":
			var msg struct{ Name string }
			s.mu.Lock()
			home, say, noLogin := s.sftp, s.noLogin, s.hasNoLogin
			s.mu.Unlock()
			if gossh.Unmarshal(req.Payload, &msg) != nil || msg.Name != "sftp" || home == "" || started {
				break
			}
			if noLogin {
				// sshd runs the subsystem with the login shell too.
				started, ok = true, true
				s.wg.Go(func() { exited <- noLoginHandler(say)(&Exec{User: user, Stdout: ch}) })
				break
			}
			started, ok = true, true
			s.wg.Go(func() {
				srv, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(home))
				if err != nil {
					exited <- 1
					return
				}
				_ = srv.Serve()
				_ = srv.Close()
				exited <- 0
			})
		case "exec", "shell":
			var msg struct{ Command string }
			if req.Type == "exec" && gossh.Unmarshal(req.Payload, &msg) != nil || started {
				break
			}
			started, ok = true, true
			s.mu.Lock()
			h := s.handler
			if s.hasNoLogin {
				h = noLoginHandler(s.noLogin)
			}
			s.mu.Unlock()
			e := &Exec{User: user, Command: msg.Command, Pty: pty, Stdin: ch, Stdout: ch, Stderr: ch.Stderr(), Resized: resized}
			if pty != nil {
				// A terminal has one output, as with a real pty.
				e.Stderr = ch
			}
			s.wg.Go(func() { exited <- h(e) })
		}
		if req.WantReply {
			_ = req.Reply(ok, nil)
		}
	}
}

// chanConn is an SSH channel as a net.Conn.
type chanConn struct {
	gossh.Channel
}

func (c *chanConn) LocalAddr() net.Addr              { return &net.UnixAddr{Net: "unix"} }
func (c *chanConn) RemoteAddr() net.Addr             { return &net.UnixAddr{Net: "unix"} }
func (c *chanConn) SetDeadline(time.Time) error      { return nil }
func (c *chanConn) SetReadDeadline(time.Time) error  { return nil }
func (c *chanConn) SetWriteDeadline(time.Time) error { return nil }

// Shell returns a Handler that runs each command with shell -c, as sshd
// does for a user whose login shell that is, with env added to the
// environment. A login shell runs shell -l. It's for tests of what a real
// shell makes of a command, so it ignores the pty.
func Shell(shell string, env ...string) Handler {
	return func(e *Exec) int {
		args := []string{"-l"}
		if e.Command != "" {
			args = []string{"-c", e.Command}
		}
		cmd := exec.Command(shell, args...) //nolint:noctx // The handler ends when the command does.
		cmd.Env = append(cmd.Environ(), env...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = e.Stdin, e.Stdout, e.Stderr
		// A client may keep stdin open after the command exits.
		cmd.WaitDelay = time.Second
		err := cmd.Run()
		var exit *exec.ExitError
		switch {
		case err == nil || errors.Is(err, exec.ErrWaitDelay):
			return 0
		case errors.As(err, &exit):
			return exit.ExitCode()
		default:
			_, _ = io.WriteString(e.Stderr, err.Error()+"\n")
			return 127
		}
	}
}
