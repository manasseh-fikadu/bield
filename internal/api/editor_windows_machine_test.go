package api_test

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/coder/websocket"

	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/editor"
	"github.com/manasseh-fikadu/bield/internal/ssh/sshtest"
)

// scriptArgs finds the arguments in a PowerShell script Bield sends.
var scriptArgs = regexp.MustCompile(`(?m)^\$A=@\(@\((.*?)\)\|`)

// fakePC answers the editor's scripts as a Windows machine with code-server
// installed would, and runs a fake code-server that wants its session cookie.
type fakePC struct {
	sshd *sshtest.Server

	mu    sync.Mutex
	says  string
	token string
}

func (f *fakePC) handle(x *sshtest.Exec) int {
	in, err := io.ReadAll(x.Stdin)
	if err != nil {
		return 1
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(in)))
	if err != nil {
		return 1
	}
	script := string(raw)
	var args []string
	for a := range strings.SplitSeq(scriptArgs.FindStringSubmatch(script)[1], ",") {
		b, _ := base64.StdEncoding.DecodeString(strings.Trim(a, "'"))
		args = append(args, string(b))
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case strings.Contains(script, `Line "system=Windows"`):
		_, _ = io.WriteString(x.Stdout, "system=Windows\nmachine=AMD64\nhome=/C:/Users/alice\nversion=9.9.9\n"+f.says+"free=1\n")
	case strings.Contains(script, `Line "Downloading $url"`):
		_, _ = io.WriteString(x.Stdout, "Installed code-server 9.9.9\n")
	case strings.Contains(script, "$idle,$token"):
		const addr = "127.0.0.1:50123"
		cert, err := tls.X509KeyPair([]byte(args[2]), []byte(args[3]))
		if err != nil {
			_, _ = fmt.Fprintln(x.Stderr, err)
			return 1
		}
		f.token = args[1]
		f.says = "addr=" + addr + "\ntoken=" + args[1] + "\ncert=" + args[4] + "\n"
		f.sshd.HandlePort(addr, func(c net.Conn) {
			serveConn(tls.Server(c, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}), f)
		})
		_, _ = io.WriteString(x.Stdout, f.says)
	}
	return 0
}

// ServeHTTP is codeServer behind a login.
func (f *fakePC) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	token := f.token
	f.mu.Unlock()
	if c, err := r.Cookie(editor.SessionCookie); err != nil || c.Value != token || len(r.Cookies()) != 1 {
		http.Redirect(w, r, "/login", http.StatusFound)
		return
	}
	r.Header.Del("Cookie")
	codeServer{}.ServeHTTP(w, r)
}

func TestEditor_windowsMachine(t *testing.T) {
	t.Parallel()
	e := &editorEnv{sshEnv: newSSHEnv(t, testStore(t), nil)}
	status, err := e.tn.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for i := range status.Peers {
		if status.Peers[i].ID == "laptop" {
			status.Peers[i].OS = "windows"
		}
	}
	e.tn.SetStatus(*status)
	pc := &fakePC{sshd: e.sshd}
	e.sshd.Handle(pc.handle)
	e.setUp(t)
	rel := testRelease
	rel.Assets = []editor.Asset{{OS: "windows", Arch: "amd64", URL: "https://example.com/w.tar.gz", SHA256: strings.Repeat("ab", 32), Size: 1 << 20, Dir: "w"}}
	e.eds = editor.NewManager(editor.Options{
		Remote: e.opts.SSH, Store: e.st, Tailnet: e.opts.Snapshot, Listen: e.tn.ListenPort,
		Ports: editor.Ports{First: 4710, Last: 4711}, Release: rel,
	})
	e.opts.Editors = e.eds
	e.h = api.New(e.opts)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		e.eds.Run(ctx)
		close(done)
	}()
	t.Cleanup(func() { cancel(); <-done })

	if got := e.install(t); !got.OK {
		t.Fatalf("install = %+v", got)
	}
	if got := e.editor(t, laptopIP); got.State != api.EditorStateInstalled || got.Running || got.Home != "/C:/Users/alice" {
		t.Errorf("after the install, editor = %+v", got)
	}
	const url = "http://bield.example.ts.net:4710"
	page := map[string]string{"Sec-Fetch-Site": "none", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}
	if code, body := e.doPort(t, laptopIP, portRequest(t, http.MethodGet, url+"/", page)); code != http.StatusServiceUnavailable || !strings.Contains(body, "Start VS Code") {
		t.Errorf("before the start, the page = %d %s", code, body)
	}
	if rec := send(t, e.h, http.MethodPost, "/api/devices/laptop/editor/start", laptopIP, ""); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), pc.token) {
		t.Fatalf("start = %d %s", rec.Code, rec.Body)
	}

	// The browser's own cookies stay out, and it never gets code-server's.
	page["Cookie"] = editor.SessionCookie + "=mine; other=1"
	res, err := e.tn.Client(laptopIP).Do(portRequest(t, http.MethodGet, url+"/?folder=/C:/Users/alice", page))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.Contains(string(b), "GET /?folder=/C:/Users/alice on bield.example.ts.net:4710") || res.Header.Get("Set-Cookie") != "" {
		t.Errorf("the page = %d %s, with the cookie %q", res.StatusCode, b, res.Header.Get("Set-Cookie"))
	}
	conn, resp, err := websocket.Dial(t.Context(), "ws://bield.example.ts.net:4710/ws", &websocket.DialOptions{
		HTTPClient: e.tn.Client(laptopIP), HTTPHeader: http.Header{"Origin": {url}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Body != nil {
		_ = resp.Body.Close()
	}
	defer func() { _ = conn.CloseNow() }()
	if err := conn.Write(t.Context(), websocket.MessageText, []byte("hi")); err != nil {
		t.Fatal(err)
	}
	if _, got, err := conn.Read(t.Context()); err != nil || string(got) != "hi" {
		t.Errorf("the WebSocket echoed %q, %v", got, err)
	}
}
