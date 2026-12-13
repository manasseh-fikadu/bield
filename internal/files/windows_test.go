package files

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/manasseh-fikadu/bield/internal/ssh"
	"github.com/manasseh-fikadu/bield/internal/ssh/sshtest"
	"github.com/manasseh-fikadu/bield/internal/store"
	"github.com/manasseh-fikadu/bield/internal/tailnet"
)

func TestIsWindowsProtected(t *testing.T) {
	t.Parallel()
	for p, want := range map[string]bool{
		"/c:": true, "/c:/": true, "/d:": true, "/c:/windows": true, "/c:/program files (x86)/": true, "/c:/users": true,
		"/c:/users/alice": false, "/c:/windows/temp/x": false, "/home": false, "/": false,
	} {
		if got := isWindowsProtected(p); got != want {
			t.Errorf("isWindowsProtected(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestWindowsPaths(t *testing.T) {
	t.Parallel()
	got, err := windowsPaths("/C:/a/b", "/D:")
	if err != nil || !slices.Equal(got, []string{`C:\a\b`, `D:\`}) {
		t.Errorf("windowsPaths = %q, %v", got, err)
	}
	if _, err := windowsPaths("/home/alice"); err == nil {
		t.Error("windowsPaths took a Unix path")
	}
}

// pwshMachine returns a Manager with a Windows machine, pc, whose sshd runs
// what Bield sends in PowerShell on this machine, as pwsh, or skips the
// test if this machine has no pwsh. The scripts get this machine's paths,
// since there's no drive letter here.
func pwshMachine(t *testing.T) *ssh.Manager {
	t.Helper()
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("PowerShell (pwsh) isn't installed")
	}
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "bield.db"), store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	pc := sshtest.New()
	t.Cleanup(pc.Close)
	pc.Handle(func(x *sshtest.Exec) int {
		//nolint:noctx,gosec // G204: Bield's own command, and the handler ends when it does.
		cmd := exec.Command("sh", "-c", strings.Replace(x.Command, "powershell.exe", pwsh, 1))
		cmd.Stdin, cmd.Stdout, cmd.Stderr = x.Stdin, x.Stdout, x.Stderr
		if exit, ok := errors.AsType[*exec.ExitError](cmd.Run()); ok {
			return exit.ExitCode()
		}
		return 0
	})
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

// tree makes files under dir, by their paths relative to it.
func tree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func TestWindowsScripts(t *testing.T) {
	mgr := pwshMachine(t)
	ctx := t.Context()
	run := func(script string, args ...string) ssh.Result {
		t.Helper()
		res, err := mgr.ExecPowerShell(ctx, "pc", script, args...)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	t.Run("copy skips links", func(t *testing.T) {
		dir, outside := t.TempDir(), t.TempDir()
		tree(t, dir, map[string]string{"src/a.txt": "a", "src/sub/b.txt": "b", "src/it’s $x.txt": "c"})
		tree(t, outside, map[string]string{"secret": "s"})
		if err := os.Symlink(outside, filepath.Join(dir, "src", "link")); err != nil {
			t.Fatal(err)
		}
		res := run(windowsCopyScript, filepath.Join(dir, "src"), filepath.Join(dir, "dst"))
		if res.Code != 0 || !strings.Contains(string(res.Stderr), "a link") {
			t.Fatalf("copy = %d, %q; want 0 and a warning about the link", res.Code, res.Stderr)
		}
		for _, rel := range []string{"dst/a.txt", "dst/sub/b.txt", "dst/it’s $x.txt"} {
			if !exists(filepath.Join(dir, rel)) {
				t.Errorf("%s wasn't copied", rel)
			}
		}
		if exists(filepath.Join(dir, "dst", "link")) {
			t.Error("the link was copied")
		}
	})

	t.Run("delete leaves what links point to", func(t *testing.T) {
		dir, outside := t.TempDir(), t.TempDir()
		tree(t, dir, map[string]string{"gone/a.txt": "a", "gone/sub/b.txt": "b"})
		tree(t, outside, map[string]string{"keep": "k"})
		if err := os.Symlink(outside, filepath.Join(dir, "gone", "sub", "link")); err != nil {
			t.Fatal(err)
		}
		if res := run(windowsDeleteScript, filepath.Join(dir, "gone")); res.Code != 0 {
			t.Fatalf("delete = %d, %q", res.Code, res.Stderr)
		}
		if exists(filepath.Join(dir, "gone")) || !exists(filepath.Join(outside, "keep")) {
			t.Error("delete didn't delete the folder, or followed the link")
		}
		res := run(windowsDeleteScript, filepath.Join(dir, "missing"))
		if res.Code != 1 || len(res.Stderr) == 0 {
			t.Errorf("deleting what isn't there = %d, %q; want 1 and why", res.Code, res.Stderr)
		}
	})

	t.Run("move", func(t *testing.T) {
		dir := t.TempDir()
		tree(t, dir, map[string]string{"a/x.txt": "new", "b/x.txt": "old"})
		if res := run(windowsMoveScript, filepath.Join(dir, "a", "x.txt"), filepath.Join(dir, "b", "x.txt"), "replace"); res.Code != 0 {
			t.Fatalf("move = %d, %q", res.Code, res.Stderr)
		}
		b, err := os.ReadFile(filepath.Join(dir, "b", "x.txt")) //nolint:gosec // G304: the test's own folder.
		if err != nil || string(b) != "new" || exists(filepath.Join(dir, "a", "x.txt")) {
			t.Errorf("after the move, b/x.txt = %q, %v, and a/x.txt is there: %v", b, err, exists(filepath.Join(dir, "a", "x.txt")))
		}
	})

	t.Run("search", func(t *testing.T) {
		dir := t.TempDir()
		tree(t, dir, map[string]string{
			"Report.TXT": "", "a/report-2.txt": "", "a/b/c/deep-report": "", "node_modules/report.js": "", ".git/report": "", "other": "",
		})
		st, err := mgr.StreamPowerShell(ctx, "pc", windowsSearchScript, dir, "2", "*report*")
		if err != nil {
			t.Fatal(err)
		}
		found, _ := readPaths(st, 100)
		if code, stderr := st.Wait(); code != 0 {
			t.Fatalf("search = %d, %q", code, stderr)
		}
		_ = st.Close()
		var got []string
		for _, p := range found {
			got = append(got, strings.TrimPrefix(strings.TrimPrefix(p, "/"), dir))
		}
		slices.Sort(got)
		if want := []string{"/Report.TXT", "/a/report-2.txt"}; !slices.Equal(got, want) {
			t.Errorf("found %q, want %q", got, want)
		}
	})

	t.Run("archive", func(t *testing.T) {
		dir := t.TempDir()
		tree(t, dir, map[string]string{"one.txt": "1", "folder/two.txt": "22", "folder/é/three.txt": "333"})
		st, err := mgr.StreamPowerShell(ctx, "pc", windowsArchiveScript, dir, "one.txt", "folder")
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(st)
		if err != nil {
			t.Fatal(err)
		}
		if code, stderr := st.Wait(); code != 0 {
			t.Fatalf("archive = %d, %q", code, stderr)
		}
		_ = st.Close()
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		for _, f := range zr.File {
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(rc)
			_ = rc.Close()
			got[f.Name] = strconv.Itoa(len(b))
		}
		want := map[string]string{"one.txt": "1", "folder/": "0", "folder/two.txt": "2", "folder/é/": "0", "folder/é/three.txt": "3"}
		if len(got) != len(want) {
			t.Errorf("zip has %v, want %v", got, want)
		}
		for name, size := range want {
			if got[name] != size {
				t.Errorf("zip has %v, want %v", got, want)
				break
			}
		}
	})
}
