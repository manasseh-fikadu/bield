package files_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/editor"
	"github.com/manasseh-fikadu/bield/internal/ssh"
	"github.com/manasseh-fikadu/bield/internal/store"
)

// testWindowsEditor installs the code-server Bield pins on the machine that
// opts logs in to, opens it as a browser does, and removes it. It's here for
// TestWindowsSSHD, which sets up the SSH it needs.
func testWindowsEditor(t *testing.T, opts ssh.Options, home string, update bool) {
	t.Helper()
	ctx := t.Context()
	manager := func() *ssh.Manager {
		t.Helper()
		mgr := ssh.NewManager(opts)
		if err := mgr.Load(ctx); err != nil {
			t.Fatal(err)
		}
		return mgr
	}
	editors := func(mgr *ssh.Manager, rel editor.Release) *editor.Manager {
		t.Helper()
		eds := editor.NewManager(editor.Options{
			Remote: mgr, Store: opts.Store, Tailnet: opts.Tailnet, Release: rel,
			Listen: func(ctx context.Context, _ int) (net.Listener, string, error) {
				ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
				return ln, "http://127.0.0.1", err
			},
		})
		if err := eds.Load(ctx); err != nil {
			t.Fatal(err)
		}
		eds.Handle(func(string) http.Handler { return http.NotFoundHandler() })
		return eds
	}
	mgr := manager()
	powershell := func(script string) string {
		t.Helper()
		res, err := mgr.ExecPowerShell(ctx, "pc", script)
		if err != nil || res.Code != 0 {
			t.Fatalf("%s = %d, %v: %s%s", script, res.Code, err, res.Stdout, res.Stderr)
		}
		return strings.TrimSpace(string(res.Stdout))
	}
	// root starts a script that needs the folder Bield uses.
	const root = `$base=[Environment]::GetFolderPath('LocalApplicationData');$root="$base\Bield\code-server";`

	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "something else")
	}))
	defer other.Close()
	wrong := editor.Pinned()
	wrong.Assets = append([]editor.Asset(nil), wrong.Assets...)
	for i := range wrong.Assets {
		wrong.Assets[i].URL = other.URL
	}
	if _, err := editors(mgr, wrong).Install(ctx, "pc", "admin@example.com"); err == nil || !strings.Contains(err.Error(), "so Bield didn't install it") {
		t.Errorf("installing another file = %v, want it refused", err)
	}

	eds := editors(mgr, editor.Release{})
	if err := opts.Store.DeleteEditor(ctx, "pc"); err != nil && !errors.Is(err, store.ErrNoEditor) {
		t.Fatal(err)
	}
	began := time.Now()
	done, err := eds.Install(ctx, "pc", "admin@example.com")
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	t.Logf("installed in %v: %s", time.Since(began).Round(time.Second), done.Output)
	removed := false
	defer func() {
		if !removed {
			_, _ = eds.Remove(context.WithoutCancel(ctx), "pc", false)
		}
	}()
	version := editor.Pinned().Version
	st, err := eds.Status(ctx, "pc")
	if err != nil || st.System != "Windows" || st.Home != home || st.Version != version || st.Running || st.Free <= 0 {
		t.Fatalf("after the install, status = %+v, %v; want the home %s", st, err, home)
	}
	// The user, administrators and Windows.
	if got := powershell(root + `Say ((Get-Acl -LiteralPath $root).Access|ForEach-Object{$_.IdentityReference.Translate([Security.Principal.SecurityIdentifier]).Value}|Sort-Object -Unique|Measure-Object).Count`); got != "3" {
		t.Errorf("%s may open Bield's folder, want 3: %s", got, powershell(root+`Say ((Get-Acl -LiteralPath $root).Access|Out-String)`))
	}
	// The extensions with a version for the browser that isn't there.
	if got := strings.Fields(powershell(root + `$v=[IO.File]::ReadAllText("$root\current").Trim();
@'
const fs=require("fs"),path=require("path"),dir=process.argv[2];
for(const name of fs.readdirSync(dir).sort()){
	const file=path.join(dir,name,"package.json");
	if(!fs.existsSync(file))continue;
	const p=JSON.parse(fs.readFileSync(file,"utf8"));
	if(p.browser&&!["",".js"].some((end)=>fs.existsSync(path.join(dir,name,p.browser+end))))console.log(p.publisher+"."+p.name);
}
'@|& "$root\$v\lib\node.exe" - "$root\$v\lib\vscode\extensions"|ForEach-Object{Say "$_ "}`)); !slices.Equal(got, editor.NodeExtensions) {
		t.Errorf("the extensions without their version for the browser are %q, and NodeExtensions has %q", got, editor.NodeExtensions)
	}
	if _, err := eds.Dial(ctx, "pc"); !notRunning(err) {
		t.Errorf("Dial before the start = %v", err)
	}

	// The user's own settings can't put it on the network.
	powershell(`[Environment]::SetEnvironmentVariable('CODE_SERVER_HOST','0.0.0.0','User');[Environment]::SetEnvironmentVariable('PORT','8080','User')`)
	defer powershell(`[Environment]::SetEnvironmentVariable('CODE_SERVER_HOST',$null,'User');[Environment]::SetEnvironmentVariable('PORT',$null,'User')`)

	// It outlives the SSH connection that started it.
	starter := manager()
	began = time.Now()
	if err := editors(starter, editor.Release{}).Start(ctx, "pc"); err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Logf("started in %v", time.Since(began).Round(time.Millisecond))
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	starter.Run(stopped)
	time.Sleep(5 * time.Second)
	if st, err := eds.Status(ctx, "pc"); err != nil || !st.Running {
		t.Fatalf("after the start, status = %+v, %v", st, err)
	}
	if got := powershell(root + `Say ([IO.Directory]::GetFiles("$root\run")|ForEach-Object{[IO.Path]::GetFileName($_)}|Sort-Object|Out-String)`); strings.Contains(got, "key") {
		t.Errorf("the certificate's key is still there: %s", got)
	}

	token, err := eds.Token(ctx, "pc")
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{
		Timeout:   time.Minute,
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return eds.Dial(ctx, "pc") }},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	defer client.CloseIdleConnections()
	// ask returns the answer's status, and its body or where it redirects to.
	ask := func(path, token string, header http.Header) (int, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://bield.example.ts.net:4710"+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if header != nil {
			req.Header = header
		}
		if token != "" {
			req.AddCookie(&http.Cookie{Name: editor.SessionCookie, Value: token}) //nolint:gosec // G124: a request's cookie has no flags.
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		defer func() { _ = res.Body.Close() }()
		switch res.StatusCode {
		case http.StatusSwitchingProtocols:
			return res.StatusCode, ""
		case http.StatusFound:
			return res.StatusCode, res.Header.Get("Location")
		}
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	if code, body := ask("/?folder="+home, token, nil); code != http.StatusOK || !strings.Contains(body, "vscode-workbench-web-configuration") {
		t.Errorf("the page = %d %.200s", code, body)
	}
	if code, to := ask("/", "", nil); code != http.StatusFound || !strings.HasSuffix(to, "login") {
		t.Errorf("the page without the token = %d to %.200s, want the login", code, to)
	}
	upgrade := func() http.Header {
		return http.Header{
			"Connection": {"Upgrade"}, "Upgrade": {"websocket"}, "Origin": {"https://bield.example.ts.net:4710"},
			"Sec-Websocket-Version": {"13"}, "Sec-Websocket-Key": {"dGhlIHNhbXBsZSBub25jZQ=="},
		}
	}
	const ws = "/stable-x?reconnectionToken=aaaa&reconnection=false&skipWebSocketFrames=false"
	if code, body := ask(ws, token, upgrade()); code != http.StatusSwitchingProtocols {
		t.Errorf("the WebSocket = %d %.200s, want 101", code, body)
	}
	if code, _ := ask(ws, "", upgrade()); code != http.StatusUnauthorized {
		t.Errorf("the WebSocket without the token = %d, want 401", code)
	}

	if update {
		if _, err := eds.Install(ctx, "pc", "admin@example.com"); err != nil {
			t.Errorf("installing it again, while it runs: %v", err)
		}
		if st, err := eds.Status(ctx, "pc"); err != nil || st.Running || st.Version != version {
			t.Errorf("after installing it again, status = %+v, %v", st, err)
		}
		if err := eds.Start(ctx, "pc"); err != nil {
			t.Errorf("start: %v", err)
		}
		if again, err := eds.Token(ctx, "pc"); err != nil || again == token {
			t.Errorf("the next start has the same token, or none: %v", err)
		}
	}
	if err := eds.Stop(ctx, "pc"); err != nil {
		t.Errorf("stop: %v", err)
	}
	if _, err := eds.Dial(ctx, "pc"); !notRunning(err) {
		t.Errorf("Dial after the stop = %v", err)
	}

	// git marks its objects read-only.
	powershell(root + `$f="$root\data\read-only.txt";[IO.File]::WriteAllText($f,'kept');[IO.File]::SetAttributes($f,'ReadOnly')`)
	if out, err := eds.Remove(ctx, "pc", true); err != nil {
		t.Errorf("remove, keeping the data: %v: %s", err, out)
	}
	if got := powershell(root + `Say ([IO.Directory]::GetFileSystemEntries($root)|ForEach-Object{[IO.Path]::GetFileName($_)}|Sort-Object|Out-String);Say ([IO.File]::ReadAllText("$root\data\read-only.txt"))`); strings.Join(strings.Fields(got), " ") != "data extensions kept" {
		t.Errorf("removing it, but keeping its data, left %q", got)
	}
	if err := opts.Store.SetEditor(ctx, store.Editor{DeviceID: "pc", Port: 4710, Version: version, CreatedAt: time.Now(), CreatedBy: "admin@example.com"}); err != nil {
		t.Fatal(err)
	}
	if out, err := editors(mgr, editor.Release{}).Remove(ctx, "pc", false); err != nil {
		t.Errorf("remove: %v: %s", err, out)
	}
	removed = true
	if got := powershell(root + `foreach($d in "$base\Bield","$base\code-server"){if([IO.Directory]::Exists($d)){Say "$d "}}`); got != "" {
		t.Errorf("removing it left %s", got)
	}
}

// notRunning reports whether err says nothing listens where code-server
// would.
func notRunning(err error) bool {
	_, ok := errors.AsType[*ssh.SocketError](err)
	return ok
}
