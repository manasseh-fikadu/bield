package files_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/user"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/files"
	"github.com/manasseh-fikadu/bield/internal/ssh"
	"github.com/manasseh-fikadu/bield/internal/store"
	"github.com/manasseh-fikadu/bield/internal/tailnet"
)

// sshdDrive names the environment variable that turns on TestWindowsSSHD,
// with a drive to move files to that isn't the one Windows is on, as D:.
const sshdDrive = "BIELD_TEST_SSHD_DRIVE"

// powershell runs a script on this machine, which is Windows, and returns
// what it printed.
func powershell(t *testing.T, script string, env ...string) string {
	t.Helper()
	//nolint:gosec // G204: the test's own script.
	c := exec.CommandContext(t.Context(), "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", "$ErrorActionPreference='Stop'; "+script)
	c.Env = append(os.Environ(), env...)
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v: %s", script, err, out)
	}
	return string(out)
}

// TestWindowsSSHD logs in to this machine through Windows's own OpenSSH
// Server, as an administrator and as an account that isn't one. It runs the
// commands Bield shows for that, makes an account and changes sshd's default
// shell, so it only runs where sshdDrive is set, as an administrator: in CI.
func TestWindowsSSHD(t *testing.T) {
	drive := os.Getenv(sshdDrive)
	if drive == "" {
		t.Skipf("%s isn't set", sshdDrive)
	}
	powershell(t, ssh.WindowsOpenSSHCommand)

	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "bield.db"), store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	status := tailnet.Status{
		State: tailnet.StateRunning,
		Self:  tailnet.Device{ID: "bield", DNSName: "bield.example.ts.net", OS: "linux", Online: true, IPs: addrs("127.0.0.1")},
		Peers: []tailnet.Device{{ID: "pc", HostName: "pc", OS: "windows", Online: true, IPs: addrs("127.0.0.1")}},
	}
	mgr := ssh.NewManager(ssh.Options{
		KeyDir:  t.TempDir(),
		Store:   st,
		Tailnet: func() tailnet.Snapshot { s := status; return tailnet.Snapshot{Status: &s} },
		Dial:    (&net.Dialer{}).DialContext,
	})
	if err := mgr.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	setup, err := mgr.Setup("pc")
	if err != nil {
		t.Fatal(err)
	}

	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	admin := me.Username[strings.LastIndexByte(me.Username, '\\')+1:]
	powershell(t, setup.AdminCommand)
	names := []string{admin}
	const standard = "bieldtest"
	if t.Run("add the key as another account", func(t *testing.T) {
		// Start-Process takes 1024 characters at most for another account,
		// and that account can read this folder.
		script := filepath.Join(os.Getenv("PUBLIC"), standard+".ps1")
		//nolint:gosec // G306, G703: another account reads it, and it has no secrets.
		if err := os.WriteFile(script, []byte("$ErrorActionPreference='Stop'; "+setup.Command), 0o644); err != nil {
			t.Fatal(err)
		}
		powershell(t, `$s=ConvertTo-SecureString ([Guid]::NewGuid().ToString()) -AsPlainText -Force
New-LocalUser $env:WHO -Password $s | Out-Null
Add-LocalGroupMember -SID S-1-5-32-545 -Member $env:WHO
$p=Start-Process powershell.exe -Credential ([pscredential]::new($env:WHO,$s)) -WorkingDirectory C:\ -Wait -PassThru -ArgumentList '-NoProfile','-ExecutionPolicy','Bypass','-File',$env:SCRIPT
if($p.ExitCode){throw "exit $($p.ExitCode)"}
if(-not (Test-Path "C:\Users\$env:WHO\.ssh\authorized_keys")){throw 'no authorized_keys'}`, "WHO="+standard, "SCRIPT="+script)
		// Windows Server 2025's sshd only lets in this group and administrators.
		t.Log(powershell(t, `Select-String -Path $env:ProgramData\ssh\sshd_config -Pattern '^\s*AllowGroups' | ForEach-Object Line
$g=Get-LocalGroup | Where-Object Name -eq 'OpenSSH Users'
if($g){"$($g.Name) $($g.SID)"; Add-LocalGroupMember -Group $g -Member $env:WHO}`, "WHO="+standard))
	}) {
		names = append(names, standard)
	}

	other, err := os.MkdirTemp(drive+`\`, "bield") //nolint:usetesting // t.TempDir is on Windows's own drive.
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(other) }) //nolint:gosec // G703: the folder made above.
	powershell(t, `icacls.exe $env:DIR /grant '*S-1-1-0:(OI)(CI)F' | Out-Null`, "DIR="+other)

	for _, shell := range []string{"cmd.exe", "powershell.exe"} {
		powershell(t, `$p=(Get-Command $env:SH).Source
New-ItemProperty HKLM:\SOFTWARE\OpenSSH -Name DefaultShell -Value $p -PropertyType String -Force | Out-Null`, "SH="+shell)
		for _, name := range names {
			t.Run(shell+" "+name, func(t *testing.T) {
				if _, err := mgr.SetUp(t.Context(), "pc", name, ssh.DefaultPort, "admin@example.com"); err != nil {
					t.Fatal(err)
				}
				a, err := mgr.Check(t.Context(), "pc")
				if err != nil || a.State != ssh.StateOK {
					t.Fatalf("check = %+v, %v", a, err)
				}
				r, err := files.Open(t.Context(), mgr, "pc")
				if err != nil {
					t.Fatal(err)
				}
				defer r.Close()
				testWindowsFiles(t, mgr, r, "/"+filepath.ToSlash(other))
				testWindowsTerminal(t, mgr, r.Home(), shell)
			})
		}
	}
}

// testWindowsFiles tries what the file manager does in the home folder of r,
// and moves to the folder other, on another drive.
func testWindowsFiles(t *testing.T, mgr *ssh.Manager, r *files.Remote, other string) {
	t.Helper()
	ctx := t.Context()
	l, err := r.List("")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("home %s, parent %s, space %+v, %d entries", l.Path, l.Parent, l.Space, len(l.Entries))
	if !strings.HasPrefix(l.Home, "/C:/Users/") || l.Path != l.Home {
		t.Errorf("home = %q, listed as %q", l.Home, l.Path)
	}
	t.Run("up to the drives", func(t *testing.T) {
		var paths []string
		at := l
		for at.Parent != "" && len(paths) < 5 {
			up, err := r.List(at.Parent)
			if err != nil {
				t.Fatalf("up from %s: %v", at.Path, err)
			}
			at = up
			paths = append(paths, at.Path)
		}
		if !slices.Equal(paths, []string{"/C:/Users", "/C:", "/"}) {
			t.Errorf("up from home is %q", paths)
		}
		var drives []string
		for _, e := range at.Entries {
			drives = append(drives, e.Path)
			if e.Type != files.TypeDir {
				t.Errorf("a drive is %+v", e)
			}
		}
		if !slices.Contains(drives, "/C:") || !slices.Contains(drives, path.Dir(other)) {
			t.Errorf("the drives are %q, without C: or %s", drives, path.Dir(other))
		}
		c, err := r.List("/C:")
		if err != nil || !slices.ContainsFunc(c.Entries, func(e files.Entry) bool { return e.Path == "/C:/Windows" }) {
			t.Errorf("C: has %d entries, %v, and no Windows", len(c.Entries), err)
		}
	})

	dir, err := r.Mkdir(l.Home, "bield é’s [1] "+time.Now().Format("150405.000"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := r.Delete(ctx, []string{dir.Path}); err != nil {
			t.Errorf("delete: %v", err)
		}
		if _, err := r.Stat(dir.Path); err == nil {
			t.Error("the deleted folder is still there")
		}
	}()
	data := make([]byte, 1<<20)
	_, _ = rand.Read(data)
	write := func(dir, name string, b []byte) string {
		t.Helper()
		up, err := r.Upload(bytes.NewReader(b), dir, name, files.ConflictOverwrite)
		if err != nil {
			t.Fatalf("upload %s: %v", name, err)
		}
		return up.Path
	}
	read := func(p string) []byte {
		t.Helper()
		w := httptest.NewRecorder()
		if err := r.ServeRaw(w, httptest.NewRequestWithContext(ctx, "GET", "/", nil), p, true); err != nil {
			t.Errorf("read %s: %v", p, err)
		}
		return w.Body.Bytes()
	}
	src := path.Join(dir.Path, "src")
	write(dir.Path, "src/日本/data.bin", data)
	note := write(dir.Path, "src/note.txt", []byte("old"))
	write(dir.Path, "src/note.txt", []byte("new"))
	if got := read(note); string(got) != "new" {
		t.Errorf("an overwritten upload has %q", got)
	}
	to, err := r.Mkdir(dir.Path, "to")
	if err != nil {
		t.Fatal(err)
	}

	t.Run("archive", func(t *testing.T) {
		st, name, err := r.Archive(ctx, dir.Path, []string{"src"})
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(st)
		if err != nil {
			t.Fatal(err)
		}
		if code, said := st.Wait(); code != 0 || said != "" || name != "src.zip" {
			t.Errorf("archive = %d, %q, called %q", code, said, name)
		}
		_ = st.Close()
		zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			t.Fatalf("the zip, of %d bytes, starting %q: %v", len(b), b[:min(len(b), 16)], err)
		}
		f, err := zr.Open("src/日本/data.bin")
		if err != nil {
			t.Fatal(err)
		}
		if got, err := io.ReadAll(f); err != nil || !bytes.Equal(got, data) {
			t.Errorf("a file in the zip has %d bytes, %v; want the %d it was made with", len(got), err, len(data))
		}
	})

	t.Run("search", func(t *testing.T) {
		found, err := r.Search(ctx, files.Search{Root: dir.Path, Query: "DATA"})
		if err != nil || len(found.Entries) != 1 || found.Entries[0].Path != path.Join(src, "日本/data.bin") {
			t.Errorf("search = %+v, %v", found, err)
		}
	})

	t.Run("copy", func(t *testing.T) {
		b, err := r.Copy(ctx, []string{src}, to.Path, files.ConflictFail)
		if err != nil || len(b.Warnings) > 0 {
			t.Fatalf("copy = %+v, %v", b, err)
		}
		if !bytes.Equal(read(path.Join(to.Path, "src/日本/data.bin")), data) {
			t.Error("the copy isn't the same")
		}
		write(dir.Path, "to/note.txt", []byte("older"))
		if _, err := r.Copy(ctx, []string{note}, to.Path, files.ConflictOverwrite); err != nil {
			t.Error(err)
		}
		if got := read(path.Join(to.Path, "note.txt")); string(got) != "new" {
			t.Errorf("a copy over a file left %q", got)
		}
	})

	t.Run("junctions Windows made", func(t *testing.T) {
		b, err := r.Copy(ctx, []string{path.Join(l.Home, "Documents")}, to.Path, files.ConflictFail)
		t.Logf("copied Documents: %+v, %v", b, err)
		if err != nil || !slices.ContainsFunc(b.Warnings, func(w string) bool { return strings.Contains(w, "My Music") }) {
			t.Errorf("copying Documents = %+v, %v; want a warning about My Music", b, err)
		}
	})

	t.Run("move to another drive", func(t *testing.T) {
		write(dir.Path, "across/sub/data.bin", data)
		across := path.Join(dir.Path, "across")
		keep := write(dir.Path, "keep/kept.txt", []byte("kept"))
		win, _ := ssh.WindowsPath(across)
		target, _ := ssh.WindowsPath(path.Dir(keep))
		res, err := mgr.ExecPowerShell(ctx, "pc", `$null=New-Item -ItemType Junction -Path ([IO.Path]::Combine($A[0],'link')) -Value $A[1]`, win, strings.NewReplacer("[", "`[", "]", "`]").Replace(target))
		if err != nil || res.Code != 0 {
			t.Fatalf("junction = %+v, %v", res, err)
		}
		e, err := r.Stat(path.Join(across, "link"))
		t.Logf("a junction: %+v, %v", e, err)
		dest, err := r.Mkdir(other, "to "+time.Now().Format("150405.000"))
		if err != nil {
			t.Fatal(err)
		}
		if b, err := r.Move(ctx, []string{across}, dest.Path, files.ConflictFail); err == nil || !strings.Contains(err.Error(), "Nothing was moved") {
			t.Errorf("moving a folder with a junction = %+v, %v", b, err)
		}
		if !bytes.Equal(read(path.Join(across, "sub/data.bin")), data) {
			t.Error("a move that failed lost a file")
		}
		if l, err := r.List(dest.Path); err != nil || len(l.Entries) > 0 {
			t.Errorf("a move that failed left %+v, %v", l.Entries, err)
		}
		if _, err := r.Delete(ctx, []string{path.Join(across, "link")}); err != nil {
			t.Errorf("deleting a junction: %v", err)
		}
		if got := read(keep); string(got) != "kept" {
			t.Error("deleting a junction deleted what it points to")
		}
		if _, err := r.Move(ctx, []string{across}, dest.Path, files.ConflictFail); err != nil {
			t.Errorf("move: %v", err)
		}
		if !bytes.Equal(read(path.Join(dest.Path, "across/sub/data.bin")), data) {
			t.Error("the moved file isn't the same")
		}
		if _, err := r.Stat(across); err == nil {
			t.Error("the folder is still where it was moved from")
		}
		write(dest.Path, "note.txt", []byte("older"))
		if _, err := r.Move(ctx, []string{note}, dest.Path, files.ConflictOverwrite); err != nil {
			t.Errorf("move over a file: %v", err)
		}
		if got := read(path.Join(dest.Path, "note.txt")); string(got) != "new" {
			t.Errorf("a move over a file left %q", got)
		}
	})

	if _, err := r.Delete(ctx, []string{"/C:/Windows"}); err == nil || !strings.Contains(err.Error(), "Refusing") {
		t.Errorf("deleting Windows: %v", err)
	}
}

// testWindowsTerminal opens the default shell, which is shell, and a
// terminal in the folder home.
func testWindowsTerminal(t *testing.T, mgr *ssh.Manager, home, shell string) {
	t.Helper()
	win, _ := ssh.WindowsPath(home)
	osName := "echo %OS%"
	if shell == "powershell.exe" {
		osName = "$env:OS"
	}
	for _, tt := range []struct{ name, dir, send, want string }{
		{"terminal", "", osName, "Windows_NT"},
		{"terminal in a folder", home, "'<'+(Get-Location).Path+'>'", "<" + win + ">"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			term, err := mgr.OpenTerminal(ctx, "pc", ssh.TerminalOptions{Dir: tt.dir, Cols: 120, Rows: 30})
			if err != nil {
				t.Fatal(err)
			}
			stop := context.AfterFunc(ctx, func() { _ = term.Close() })
			defer stop()
			defer func() { _ = term.Close() }()
			if _, err := io.WriteString(term, tt.send+"\r"); err != nil {
				t.Fatal(err)
			}
			var out []byte
			buf := make([]byte, 4096)
			for !bytes.Contains(out, []byte(tt.want)) {
				n, err := term.Read(buf)
				out = append(out, buf[:n]...)
				if err != nil {
					t.Fatalf("the terminal ended with %v, without %q: %q", err, tt.want, out)
				}
			}
			if _, err := io.WriteString(term, "exit\r"); err != nil {
				t.Fatal(err)
			}
			_, _ = io.Copy(io.Discard, term)
			if code, ok := term.Wait(); !ok || code != 0 || ctx.Err() != nil {
				t.Errorf("after exit: status %d, %v, %v", code, ok, ctx.Err())
			}
		})
	}
}
