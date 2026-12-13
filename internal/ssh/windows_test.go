package ssh_test

import (
	"encoding/base64"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/manasseh-fikadu/bield/internal/ssh"
	"github.com/manasseh-fikadu/bield/internal/ssh/sshtest"
)

// powerShell makes s act as Windows OpenSSH starting Windows PowerShell:
// it hands h each script Bield sends, read from stdin, and fails anything
// else.
func powerShell(t *testing.T, s *sshtest.Server, h func(x *sshtest.Exec, script string) int) {
	t.Helper()
	s.Handle(func(x *sshtest.Exec) int {
		if !strings.HasPrefix(x.Command, "powershell.exe -NoLogo -NoProfile -NonInteractive -EncodedCommand ") {
			t.Errorf("command = %q, want powershell.exe", x.Command)
			return 1
		}
		in, err := io.ReadAll(x.Stdin)
		if err != nil {
			t.Error(err)
			return 1
		}
		script, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(in)))
		if err != nil {
			t.Errorf("stdin %q isn't base64: %v", in, err)
			return 1
		}
		return h(x, string(script))
	})
}

func TestManager_windows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, envOptions{noRun: true, windows: true})
		ctx := t.Context()

		s, err := e.m.Setup("pc")
		if err != nil {
			t.Fatal(err)
		}
		if !s.Windows || s.Command != ssh.WindowsSetupCommand(s.AuthorizedKey) || s.AdminCommand != ssh.WindowsAdminSetupCommand(s.AuthorizedKey) {
			t.Errorf("Setup = %+v, want the PowerShell commands", s)
		}

		for _, user := range []string{"John Smith", `CORP\alice`, "José", "a"} {
			if _, err := e.m.SetUp(ctx, "pc", user, ssh.DefaultPort, admin); err != nil {
				t.Errorf("SetUp as %q = %v, want it to work on Windows", user, err)
			}
		}
		for _, user := range []string{"trailing ", "dot.", "a/b", `a\b\c`, "", "twenty-one-characters"} {
			if _, err := e.m.SetUp(ctx, "pc", user, ssh.DefaultPort, admin); !errors.Is(err, ssh.ErrBadUser) {
				t.Errorf("SetUp as %q = %v, want ErrBadUser", user, err)
			}
		}
		if _, err := e.m.SetUp(ctx, "laptop", "John Smith", ssh.DefaultPort, admin); !errors.Is(err, ssh.ErrBadUser) {
			t.Errorf("SetUp on Linux as John Smith = %v, want ErrBadUser", err)
		}
		e.setUp(t, "pc", "alice")

		powerShell(t, e.pc, func(x *sshtest.Exec, script string) int {
			if strings.HasSuffix(script, `Say "windows"`) {
				_, _ = io.WriteString(x.Stdout, "windows")
				return 0
			}
			_, _ = io.WriteString(x.Stdout, script)
			_, _ = io.WriteString(x.Stderr, "#< CLIXML\r\n<Objs Version=\"1.1.0.1\"><S S=\"Error\">oops_x000D__x000A_</S></Objs>")
			return 2
		})
		a, err := e.m.Check(ctx, "pc")
		if err != nil {
			t.Fatal(err)
		}
		if a.State != ssh.StateOK || a.Tmux == nil || *a.Tmux || a.Docker == nil || *a.Docker {
			t.Errorf("Check = %+v, want OK, without tmux or Docker", a)
		}

		res, err := e.m.ExecPowerShell(ctx, "pc", `Say $A[0]`, "it's")
		if err != nil {
			t.Fatal(err)
		}
		if res.Code != 2 || !strings.HasSuffix(string(res.Stdout), "\nSay $A[0]") || string(res.Stderr) != "oops\n" {
			t.Errorf("ExecPowerShell = %d, %q, %q; want 2, the script, and the error out of the CLI XML", res.Code, res.Stdout, res.Stderr)
		}
		if _, err := e.m.ExecPowerShell(ctx, "laptop", `Say 1`); err == nil {
			t.Error("ExecPowerShell on Linux worked, want an error")
		}

		if _, err := e.m.Exec(ctx, "pc", "true"); !errors.Is(err, ssh.ErrWindows) {
			t.Errorf("Exec = %v, want ErrWindows", err)
		}
		if _, err := e.m.Stream(ctx, "pc", "true"); !errors.Is(err, ssh.ErrWindows) {
			t.Errorf("Stream = %v, want ErrWindows", err)
		}
		if _, err := e.m.Start(ctx, "pc", "true"); !errors.Is(err, ssh.ErrWindows) {
			t.Errorf("Start = %v, want ErrWindows", err)
		}
		if _, err := e.m.DialUnix(ctx, "pc", "/var/run/docker.sock"); !errors.Is(err, ssh.ErrWindows) {
			t.Errorf("DialUnix = %v, want ErrWindows", err)
		}
		if _, err := e.m.Sessions(ctx, "pc"); !errors.Is(err, ssh.ErrNoTmux) {
			t.Errorf("Sessions = %v, want ErrNoTmux", err)
		}
		if _, err := e.m.OpenTerminal(ctx, "pc", ssh.TerminalOptions{Session: "main"}); !errors.Is(err, ssh.ErrNoTmux) {
			t.Errorf("OpenTerminal in tmux = %v, want ErrNoTmux", err)
		}
	})
}

func TestManager_windowsTerminal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, envOptions{noRun: true, windows: true})
		e.setUp(t, "pc", "alice")
		commands := make(chan string, 1)
		e.pc.Handle(func(x *sshtest.Exec) int {
			commands <- x.Command
			return 0
		})
		term, err := e.m.OpenTerminal(t.Context(), "pc", ssh.TerminalOptions{Dir: "/C:/Users/alice", Cols: 80, Rows: 24})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = term.Close() }()
		if cmd := <-commands; !strings.HasPrefix(cmd, "powershell.exe -NoLogo -NoExit -EncodedCommand ") {
			t.Errorf("command = %q, want PowerShell in the folder", cmd)
		}
		if _, err := e.m.OpenTerminal(t.Context(), "pc", ssh.TerminalOptions{Dir: "/home/alice"}); !errors.Is(err, ssh.ErrBadDir) {
			t.Errorf("OpenTerminal in a Unix folder = %v, want ErrBadDir", err)
		}
	})
}

func TestManager_windowsShellFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, envOptions{noRun: true, windows: true})
		e.setUp(t, "pc", "alice")
		e.pc.Handle(func(x *sshtest.Exec) int {
			_, _ = io.WriteString(x.Stderr, "'powershell.exe' is not recognized as an internal or external command")
			return 1
		})
		a, err := e.m.Check(t.Context(), "pc")
		if err != nil {
			t.Fatal(err)
		}
		if a.State != ssh.StateFailing || !strings.Contains(a.Error, "powershell.exe exited with status 1") || !strings.Contains(a.Error, "is not recognized") {
			t.Errorf("Check = %+v, want it failing with what the shell said", a)
		}
	})
}

func TestManager_windowsKeyRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, envOptions{noRun: true, windows: true, unauthorized: true})
		e.setUp(t, "pc", "alice")
		a, err := e.m.Check(t.Context(), "pc")
		if err != nil {
			t.Fatal(err)
		}
		if a.State != ssh.StateFailing || !strings.Contains(a.Error, "OpenSSH Users group") {
			t.Errorf("Check = %+v, want it failing, with the group Windows Server 2025 needs", a)
		}
	})
}
