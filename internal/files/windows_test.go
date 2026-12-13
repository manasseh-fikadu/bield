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
	"runtime"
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

func TestSameDrive(t *testing.T) {
	t.Parallel()
	if !sameDrive("/C:/a/b", "/c:/x") || !sameDrive("/C:", "/C:/x") || sameDrive("/C:/a", "/D:/a") {
		t.Error("sameDrive doesn't go by the drive's letter")
	}
}

// pwshMachine returns a Manager with a Windows machine, pc, whose sshd runs
// what Bield sends on this machine: in Windows PowerShell on Windows, and
// elsewhere in PowerShell 7, pwsh, or it skips the test if there's none. The
// scripts get this machine's paths, which have no drive letter off Windows.
func pwshMachine(t *testing.T) *ssh.Manager {
	t.Helper()
	name := "pwsh"
	if runtime.GOOS == "windows" {
		name = "powershell.exe"
	}
	pwsh, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("PowerShell (%s) isn't installed", name)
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
		cmd := exec.Command(pwsh, strings.Fields(x.Command)[1:]...)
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

// linkers are the ways to link a folder, by name: a symbolic link, and on
// Windows a junction too.
func linkers() map[string]func(t *testing.T, target, link string) {
	out := map[string]func(t *testing.T, target, link string){
		"symlink": func(t *testing.T, target, link string) {
			t.Helper()
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
		},
	}
	if runtime.GOOS == "windows" {
		out["junction"] = func(t *testing.T, target, link string) {
			t.Helper()
			//nolint:gosec // G204: the test's own folders.
			if b, err := exec.CommandContext(t.Context(), "cmd.exe", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
				t.Fatalf("mklink: %v: %s", err, b)
			}
		}
	}
	return out
}

// tempDir is t.TempDir, without the short names, such as RUNNER~1, that
// Windows's can have in it.
func tempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// names returns the names of what's in dir.
func names(t *testing.T, dir string) []string {
	t.Helper()
	items, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(items))
	for i, e := range items {
		out[i] = e.Name()
	}
	return out
}

// content returns what's in the file p, or the error as text.
func content(p string) string {
	b, err := os.ReadFile(filepath.Clean(p))
	if err != nil {
		return err.Error()
	}
	return string(b)
}

func TestWindowsScripts(t *testing.T) {
	mgr := pwshMachine(t)
	ctx := t.Context()
	moveAcross := windowsWalk + "$s=Get-Item -LiteralPath $A[0] -Force\n" + windowsMoveAcross
	run := func(script string, args ...string) ssh.Result {
		t.Helper()
		res, err := mgr.ExecPowerShell(ctx, "pc", script, args...)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	for kind, link := range linkers() {
		t.Run("copy leaves out a "+kind, func(t *testing.T) {
			dir, outside := tempDir(t), tempDir(t)
			tree(t, dir, map[string]string{"src/a.txt": "a", "src/sub/b.txt": "b", "src/it’s $x.txt": "c"})
			tree(t, outside, map[string]string{"secret": "s"})
			link(t, outside, filepath.Join(dir, "src", "link"))
			res := run(windowsCopyScript, filepath.Join(dir, "src"), filepath.Join(dir, "dst"), "")
			if want := "Left out " + filepath.Join(dir, "src", "link") + ", a link\n"; res.Code != 0 || string(res.Stderr) != want {
				t.Fatalf("copy = %d, %q; want 0, %q", res.Code, res.Stderr, want)
			}
			for _, rel := range []string{"dst/a.txt", "dst/sub/b.txt", "dst/it’s $x.txt"} {
				if !exists(filepath.Join(dir, rel)) {
					t.Errorf("%s wasn't copied", rel)
				}
			}
			if exists(filepath.Join(dir, "dst", "link")) {
				t.Error("the link was copied")
			}
			res = run(windowsCopyScript, filepath.Join(dir, "src", "link"), filepath.Join(dir, "copy"), "")
			if res.Code != 1 || exists(filepath.Join(dir, "copy")) {
				t.Errorf("copying the link itself = %d, %q; want 1 and no copy", res.Code, res.Stderr)
			}
			if got := names(t, dir); !slices.Equal(got, []string{"dst", "src"}) {
				t.Errorf("the folder has %q, want only dst and src", got)
			}
		})

		t.Run("delete leaves what a "+kind+" points to", func(t *testing.T) {
			dir, outside := tempDir(t), tempDir(t)
			tree(t, dir, map[string]string{"gone/a.txt": "a", "gone/sub/b.txt": "b"})
			tree(t, outside, map[string]string{"keep": "k"})
			link(t, outside, filepath.Join(dir, "gone", "sub", "link"))
			if res := run(windowsDeleteScript, filepath.Join(dir, "gone")); res.Code != 0 {
				t.Fatalf("delete = %d, %q", res.Code, res.Stderr)
			}
			if exists(filepath.Join(dir, "gone")) || !exists(filepath.Join(outside, "keep")) {
				t.Error("delete didn't delete the folder, or followed the link")
			}
		})

		t.Run("move to another drive refuses a "+kind, func(t *testing.T) {
			dir, outside := tempDir(t), tempDir(t)
			tree(t, dir, map[string]string{"src/a.txt": "a", "src/z.txt": "z", "to/src": "old"})
			tree(t, outside, map[string]string{"keep": "k"})
			link(t, outside, filepath.Join(dir, "src", "link"))
			res := run(moveAcross, filepath.Join(dir, "src"), filepath.Join(dir, "to", "src"), "replace")
			if res.Code != 1 || !strings.Contains(string(res.Stderr), "Nothing was moved") {
				t.Errorf("move = %d, %q; want 1 and why", res.Code, res.Stderr)
			}
			if got := names(t, filepath.Join(dir, "src")); !slices.Equal(got, []string{"a.txt", "link", "z.txt"}) {
				t.Errorf("the source has %q after a move that failed", got)
			}
			if got := content(filepath.Join(dir, "to", "src")); got != "old" || len(names(t, filepath.Join(dir, "to"))) != 1 {
				t.Errorf("the destination has %q in %q after a move that failed", got, names(t, filepath.Join(dir, "to")))
			}
		})
	}

	t.Run("delete what isn't there", func(t *testing.T) {
		res := run(windowsDeleteScript, filepath.Join(tempDir(t), "missing"))
		if res.Code != 1 || len(res.Stderr) == 0 {
			t.Errorf("delete = %d, %q; want 1 and why", res.Code, res.Stderr)
		}
	})

	for name, script := range map[string]string{"copy": windowsCopyScript, "move": windowsMoveScript, "move to another drive": moveAcross} {
		t.Run(name, func(t *testing.T) {
			dir := tempDir(t)
			tree(t, dir, map[string]string{"a/x.txt": "new", "a/dir/y.txt": "y", "b/x.txt": "old"})
			from, to := filepath.Join(dir, "a", "x.txt"), filepath.Join(dir, "b", "x.txt")
			if res := run(script, from, to, ""); res.Code != 1 || content(to) != "old" || content(from) != "new" {
				t.Errorf("onto a file = %d, %q; want 1 and both files as they were", res.Code, res.Stderr)
			}
			if res := run(script, from, to, "replace"); res.Code != 0 || len(res.Stderr) > 0 || content(to) != "new" {
				t.Errorf("replacing a file = %d, %q; b/x.txt is %q", res.Code, res.Stderr, content(to))
			}
			if res := run(script, filepath.Join(dir, "a", "dir"), filepath.Join(dir, "b", "dir"), ""); res.Code != 0 || content(filepath.Join(dir, "b", "dir", "y.txt")) != "y" {
				t.Errorf("a folder = %d, %q", res.Code, res.Stderr)
			}
			if got := names(t, filepath.Join(dir, "b")); !slices.Equal(got, []string{"dir", "x.txt"}) {
				t.Errorf("the destination has %q", got)
			}
			left := []string{}
			if name == "copy" {
				left = []string{"dir", "x.txt"}
			}
			if got := names(t, filepath.Join(dir, "a")); !slices.Equal(got, left) {
				t.Errorf("the source has %q, want %q", got, left)
			}
		})
	}

	t.Run("search", func(t *testing.T) {
		dir := tempDir(t)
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
			_, rel, _ := strings.Cut(p, strings.TrimPrefix(filepath.ToSlash(dir), "/"))
			got = append(got, rel)
		}
		slices.Sort(got)
		if want := []string{"/Report.TXT", "/a/report-2.txt"}; !slices.Equal(got, want) {
			t.Errorf("found %q, want %q", got, want)
		}
	})

	t.Run("archive", func(t *testing.T) {
		dir := tempDir(t)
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
