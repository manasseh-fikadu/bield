package ssh

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestEncodeCommand(t *testing.T) {
	t.Parallel()
	// What [Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes(...))
	// gives in PowerShell.
	for in, want := range map[string]string{"a": "YQA=", "dir": "ZABpAHIA", "é€": "6QCsIA==", "𝄞": "NNge3Q=="} {
		if got := encodeCommand(in); got != want {
			t.Errorf("encodeCommand(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPowerShellInput(t *testing.T) {
	t.Parallel()
	in := powerShellInput(`Say $A[1]`, "C:\\it's", "’$x\n")
	if !bytes.HasSuffix(in, []byte("\n")) || bytes.ContainsAny(in[:len(in)-1], "\r\n'") {
		t.Fatalf("input %q isn't one line of base64", in)
	}
	script, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(in)))
	if err != nil {
		t.Fatal(err)
	}
	want := "$A=@(@('" + base64.StdEncoding.EncodeToString([]byte("C:\\it's")) + "','" +
		base64.StdEncoding.EncodeToString([]byte("’$x\n")) + "')|%"
	if !strings.HasPrefix(string(script), powerShellPrelude) || !strings.Contains(string(script), want) ||
		!strings.HasSuffix(string(script), "\nSay $A[1]") {
		t.Errorf("script = %q, want the prelude, the arguments in base64 and the script", script)
	}
}

func TestWindowsPath(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		in, want string
		ok       bool
	}{
		{in: "/C:/Users/alice", want: `C:\Users\alice`, ok: true},
		{in: "/d:/a b/c", want: `d:\a b\c`, ok: true},
		{in: "/C:", want: `C:\`, ok: true},
		{in: "/C:/", want: `C:\`, ok: true},
		{in: "/home/alice"},
		{in: "C:/Users"},
		{in: "/C:Users"},
		{in: "/1:/x"},
		{in: ""},
	} {
		got, ok := WindowsPath(tt.in)
		if got != tt.want || ok != tt.ok {
			t.Errorf("WindowsPath(%q) = %q, %v; want %q, %v", tt.in, got, ok, tt.want, tt.ok)
		}
	}
}

func TestWindowsTerminalCommand(t *testing.T) {
	t.Parallel()
	if cmd, err := windowsTerminalCommand("", ""); cmd != "" || err != nil {
		t.Errorf("no folder: %q, %v; want the default shell", cmd, err)
	}
	if _, err := windowsTerminalCommand("main", ""); !errors.Is(err, ErrNoTmux) {
		t.Errorf("a tmux session: %v, want ErrNoTmux", err)
	}
	for _, bad := range []string{"/home/alice", `/C:/a\b`, "/C:/a\nb", "relative"} {
		if _, err := windowsTerminalCommand("", bad); !errors.Is(err, ErrBadDir) {
			t.Errorf("folder %q: %v, want ErrBadDir", bad, err)
		}
	}
	cmd, err := windowsTerminalCommand("", "/C:/Users/alice/it’s")
	if err != nil {
		t.Fatal(err)
	}
	want := "powershell.exe -NoLogo -NoExit -EncodedCommand " +
		encodeCommand("Set-Location -LiteralPath "+fromBase64(`C:\Users\alice\it’s`))
	if cmd != want {
		t.Errorf("command = %q, want %q", cmd, want)
	}
}

func TestCleanCLIXML(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, in, want string }{
		{name: "plain", in: "Access is denied.\n", want: "Access is denied.\n"},
		{
			name: "progress",
			in:   "#< CLIXML\r\n<Objs Version=\"1.1.0.1\" xmlns=\"http://schemas.microsoft.com/powershell/2004/04\"><Obj S=\"progress\" RefId=\"0\"><TN RefId=\"0\"><T>System.Management.Automation.PSCustomObject</T></TN><MS><I64 N=\"SourceId\">1</I64><PR N=\"Record\"><AV>Preparing modules for first use.</AV></PR></MS></Obj></Objs>Couldn't read C:\\x\n",
			want: "Couldn't read C:\\x\n",
		},
		{
			name: "error",
			in:   "#< CLIXML\n<Objs Version=\"1.1.0.1\"><S S=\"Error\">it&apos;s _x0027_gone_x0027__x000D__x000A_</S><S S=\"Error\">second_x000A_</S></Objs>",
			want: "it's 'gone'\nsecond\n",
		},
		{
			name: "around the script's own",
			in:   "#< CLIXML\r\ncareful <é>\n<Objs Version=\"1.1.0.1\" xmlns=\"http://schemas.microsoft.com/powershell/2004/04\"><Obj S=\"progress\" RefId=\"0\"></Obj></Objs>",
			want: "careful <é>\n",
		},
	} {
		if got := string(cleanCLIXML([]byte(tt.in))); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestWindowsSetupCommands(t *testing.T) {
	t.Parallel()
	line := `from="100.64.0.1",no-agent-forwarding,no-X11-forwarding ssh-ed25519 AAAA bield@it's`
	quoted := `'from="100.64.0.1",no-agent-forwarding,no-X11-forwarding ssh-ed25519 AAAA bield@it''s'`
	user, admin := WindowsSetupCommand(line), WindowsAdminSetupCommand(line)
	for name, cmd := range map[string]string{"user": user, "admin": admin} {
		if !strings.HasPrefix(cmd, "$k="+quoted+";") || !strings.Contains(cmd, addKeyIfMissing) {
			t.Errorf("%s command %q doesn't add the quoted line", name, cmd)
		}
	}
	if !strings.Contains(user, `$d="$env:USERPROFILE\.ssh"`) || !strings.Contains(user, `$f="$d\authorized_keys"`) {
		t.Errorf("user command %q doesn't write ~/.ssh/authorized_keys", user)
	}
	if !strings.Contains(admin, `$env:ProgramData\ssh\administrators_authorized_keys`) || !strings.Contains(admin, "*S-1-5-32-544:F") {
		t.Errorf("admin command %q doesn't write administrators_authorized_keys for the Administrators group", admin)
	}
	if got := powerShellQuote("‘a’"); got != "'‘‘a’’'" {
		t.Errorf("powerShellQuote doubles curly quotes as %q", got)
	}
}

// TestPowerShell runs the bootstrap and prelude in Windows PowerShell on
// Windows, and elsewhere in PowerShell 7, pwsh, if this machine has it.
func TestPowerShell(t *testing.T) {
	t.Parallel()
	name := "pwsh"
	if runtime.GOOS == "windows" {
		name = "powershell.exe"
	}
	pwsh, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("PowerShell (%s) isn't installed", name)
	}
	run := func(script string, args ...string) (int, string, string) {
		t.Helper()
		c := exec.CommandContext(t.Context(), pwsh, strings.Fields(powerShellCommand)[1:]...) //nolint:gosec // G204: Bield's own command.
		c.Stdin = bytes.NewReader(powerShellInput(script, args...))
		var stdout, stderr bytes.Buffer
		c.Stdout, c.Stderr = &stdout, &stderr
		err := c.Run()
		code := 0
		if exit, ok := errors.AsType[*exec.ExitError](err); ok {
			code = exit.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return code, stdout.String(), string(cleanCLIXML(stderr.Bytes()))
	}
	args := []string{"C:\\it's", "’$x\n`y", "", "日本"}
	code, out, errOut := run(`'left in the pipeline'; foreach($v in $A){Say ("<"+$v+">")}; Say $A.Count`, args...)
	if want := "<C:\\it's><’$x\n`y><><日本>4"; code != 0 || out != want || errOut != "" {
		t.Errorf("arguments: %d, %q, %q; want 0, %q", code, out, errOut, want)
	}
	if code, out, _ := run(`Say $A.Count; Say $A[0]`, "one"); code != 0 || out != "1one" {
		t.Errorf("one argument: %d, %q; want an array of one", code, out)
	}
	if code, out, errOut := run(`Say 'before'; Get-Item -LiteralPath '/no-such-path'; Say 'after'`); code != 1 || out != "before" || !strings.Contains(errOut, "no-such-path") {
		t.Errorf("an error: %d, %q, %q; want 1, before, and the error", code, out, errOut)
	}
	if code, _, errOut := run(`Warn 'careful é'; exit 3`); code != 3 || errOut != "careful é\n" {
		t.Errorf("exit: %d, %q; want 3 and the warning", code, errOut)
	}

	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	keys := filepath.Join(home, ".ssh", "authorized_keys")
	if err := os.WriteFile(keys, []byte("ssh-ed25519 OTHER"), 0o600); err != nil {
		t.Fatal(err)
	}
	line := `from="100.64.0.1",no-agent-forwarding ssh-ed25519 AAAA bield@it's`
	for range 2 {
		//nolint:gosec // G204: Bield's own setup command.
		c := exec.CommandContext(t.Context(), pwsh, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", WindowsSetupCommand(line))
		c.Env = append(os.Environ(), "USERPROFILE="+home)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("setup command: %v: %s", err, out)
		}
	}
	got, err := os.ReadFile(keys) //nolint:gosec // G304: the test's own file.
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(got), line) != 1 || !strings.Contains(string(got), "ssh-ed25519 OTHER\r\n") {
		t.Errorf("authorized_keys = %q, want the other key and Bield's once, on lines of their own", got)
	}

	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	//nolint:gosec // G204: Bield's own terminal command.
	c := exec.CommandContext(t.Context(), pwsh, "-NoLogo", "-NoProfile", "-NonInteractive", "-EncodedCommand",
		encodeCommand("Set-Location -LiteralPath "+fromBase64(dir)+"; (Get-Location).Path"))
	if out, err := c.Output(); err != nil || strings.TrimSpace(string(out)) != dir {
		t.Errorf("the terminal's folder = %q, %v; want %s", out, err, dir)
	}
}
