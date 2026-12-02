package desktop_test

import (
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"testing"

	"github.com/manasseh-fikadu/bield/internal/desktop"
	"github.com/manasseh-fikadu/bield/internal/ssh"
)

func TestStatus_VirtualPackages(t *testing.T) {
	t.Parallel()
	all := desktop.Virtual{Xvnc: true, Xauth: true, IceWM: true, XTerm: true, Browser: "firefox"}
	tests := []struct {
		name string
		st   desktop.Status
		want string
	}{
		{"Debian", desktop.Status{System: "Linux", PackageManager: "apt-get", OS: "debian"},
			"sudo env DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends tigervnc-standalone-server xauth icewm xterm firefox-esr fonts-dejavu-core"},
		{"Ubuntu", desktop.Status{System: "Linux", PackageManager: "apt-get", OS: "ubuntu", Root: true},
			"env DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends tigervnc-standalone-server xauth icewm xterm firefox fonts-dejavu-core"},
		{"Linux Mint", desktop.Status{System: "Linux", PackageManager: "apt-get", OS: "linuxmint", OSLike: "ubuntu debian"},
			"sudo env DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends tigervnc-standalone-server xauth icewm xterm firefox fonts-dejavu-core"},
		{"Fedora", desktop.Status{System: "Linux", PackageManager: "dnf"},
			"sudo dnf install -y tigervnc-server-minimal xorg-x11-xauth icewm xterm firefox dejavu-sans-mono-fonts"},
		{"Arch", desktop.Status{System: "Linux", PackageManager: "pacman"},
			"sudo pacman -S --noconfirm --needed tigervnc xorg-xauth icewm xterm firefox ttf-dejavu"},
		{"openSUSE", desktop.Status{System: "Linux", PackageManager: "zypper"},
			"sudo zypper --non-interactive install xorg-x11-Xvnc xauth icewm xterm MozillaFirefox dejavu-fonts"},
		{"Alpine", desktop.Status{System: "Linux", PackageManager: "apk", Root: true},
			"apk add tigervnc xauth icewm xterm firefox font-dejavu"},
		{"only what's missing", desktop.Status{System: "Linux", PackageManager: "dnf", Virtual: desktop.Virtual{Xvnc: true, XTerm: true, Browser: "firefox"}},
			"sudo dnf install -y xorg-x11-xauth icewm"},
		{"a browser brings fonts", desktop.Status{System: "Linux", PackageManager: "dnf", Virtual: desktop.Virtual{Xvnc: true, Xauth: true, IceWM: true, XTerm: true}},
			"sudo dnf install -y firefox dejavu-sans-mono-fonts"},
		{"an unknown package manager", desktop.Status{System: "Linux", PackageManager: "nix-env"}, ""},
		{"someone's logged in, so it's x11vnc", desktop.Status{System: "Linux", Type: "x11", PackageManager: "dnf", Virtual: all}, "sudo dnf install -y x11vnc"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.st.Command(); got != tt.want {
				t.Errorf("Command() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestUninstallCommand(t *testing.T) {
	t.Parallel()
	pkgs := []string{"icewm", "xterm"}
	tests := map[string]string{
		"apt-get": "env DEBIAN_FRONTEND=noninteractive apt-get purge -y --autoremove icewm xterm",
		"dnf":     "dnf remove -y icewm xterm",
		"pacman":  "pacman -Rns --noconfirm icewm xterm",
		"zypper":  "zypper --non-interactive remove --clean-deps icewm xterm",
		"apk":     "apk del icewm xterm",
		"brew":    "",
	}
	for pm, want := range tests {
		if got := strings.Join(desktop.UninstallCommand(pm, pkgs), " "); got != want {
			t.Errorf("UninstallCommand(%q) = %q, want %q", pm, got, want)
		}
	}
}

func TestOpen_virtual(t *testing.T) {
	t.Parallel()
	for _, started := range []bool{true, false} {
		name := "a running one"
		if started {
			name = "one it starts"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			proc := newFakeProcess()
			r := &fakeRemote{proc: proc, dial: func(path string) (net.Conn, error) {
				if path != "/tmp/bield-vdesk.abc/rfb.sock" {
					t.Errorf("dialed %q", path)
				}
				return vncServer("RFB 003.008\n"), nil
			}}
			say := "virtual=:10\nsocket=/tmp/bield-vdesk.abc/rfb.sock\n"
			if started {
				say = "started=1\n" + say
			}
			go func() {
				_, _ = io.WriteString(proc.say, say)
				_ = proc.say.Close()
			}()
			s, err := desktop.NewManager(r, nil).Open(t.Context(), "vps", desktop.Size{Width: 1280, Height: 800})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Close() }()
			if display, didStart := s.Virtual(); display != ":10" || didStart != started {
				t.Errorf("Virtual() = %q, %v; want :10, %v", display, didStart, started)
			}
			// Xvnc's socket stays: the desktop goes on running.
			select {
			case got := <-proc.input:
				t.Errorf("the hub told the script %q", got)
			default:
			}
		})
	}
}

func TestManager_Stop(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		out  string
		want bool
	}{{"stopped=1\npackages=icewm xterm \n", true}, {"", false}} {
		r := &fakeRemote{exec: func(string, []string) ssh.Result { return ssh.Result{Stdout: []byte(tt.out)} }}
		got, err := desktop.NewManager(r, nil).Stop(t.Context(), "vps")
		if err != nil || got != tt.want {
			t.Errorf("Stop = %v, %v; want %v", got, err, tt.want)
		}
	}
}

func TestManager_Remove(t *testing.T) {
	t.Parallel()
	sudo := desktop.Status{System: "Linux", User: "alice", PackageManager: "apt-get", Sudo: true}
	tests := []struct {
		name      string
		st        desktop.Status
		packages  string
		uninstall int
		want      desktop.Removal
		wantErr   string
		// purged says it removed the files.
		purged bool
	}{
		{
			name: "with sudo", st: sudo, packages: "icewm xterm icewm",
			want: desktop.Removal{
				Stopped: true, Packages: []string{"icewm", "xterm"},
				Uninstall: "sudo env DEBIAN_FRONTEND=noninteractive apt-get purge -y --autoremove icewm xterm", Output: "Removing icewm",
			},
			purged: true,
		},
		{
			name: "sudo asks for a password", st: desktop.Status{System: "Linux", PackageManager: "dnf"}, packages: "icewm",
			want:   desktop.Removal{Stopped: true, Packages: []string{"icewm"}, Uninstall: "sudo dnf remove -y icewm", Manual: true},
			purged: true,
		},
		{
			name: "nothing Bield installed", st: sudo,
			want:   desktop.Removal{Stopped: true},
			purged: true,
		},
		{
			name: "the package manager fails", st: sudo, packages: "icewm", uninstall: 100,
			wantErr: "Removing icewm",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var purged bool
			r := &fakeRemote{exec: func(script string, args []string) ssh.Result {
				switch {
				case strings.Contains(script, "stopped=1"):
					out := "stopped=1\n"
					if tt.packages != "" {
						out += "packages=" + tt.packages + " \n"
					}
					return ssh.Result{Stdout: []byte(out)}
				case strings.HasPrefix(script, "rm -rf"):
					purged = true
					return ssh.Result{}
				case len(args) > 0:
					return ssh.Result{Code: tt.uninstall, Stdout: []byte("Removing icewm\n")}
				}
				t.Errorf("ran %q", script)
				return ssh.Result{Code: 1}
			}}
			got, err := desktop.NewManager(r, nil).Remove(t.Context(), "vps", tt.st)
			if tt.wantErr != "" {
				if _, ok := errors.AsType[*desktop.ScriptError](err); !ok || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Remove = %v, want a ScriptError with %q", err, tt.wantErr)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if tt.wantErr == "" && (got.Stopped != tt.want.Stopped || !slices.Equal(got.Packages, tt.want.Packages) ||
				got.Uninstall != tt.want.Uninstall || got.Manual != tt.want.Manual || got.Output != tt.want.Output) {
				t.Errorf("Remove = %+v, want %+v", got, tt.want)
			}
			if purged != tt.purged {
				t.Errorf("removed the files: %v, want %v", purged, tt.purged)
			}
		})
	}
}

func TestManager_InstallVirtual(t *testing.T) {
	t.Parallel()
	st := desktop.Status{System: "Linux", User: "alice", PackageManager: "dnf", Sudo: true, Virtual: desktop.Virtual{Xvnc: true, Xauth: true, Browser: "firefox"}}
	var ran []string
	r := &fakeRemote{exec: func(_ string, args []string) ssh.Result {
		ran = args
		return ssh.Result{Stdout: []byte("Complete!\n")}
	}}
	out, err := desktop.NewManager(r, nil).Install(t.Context(), "vps", st)
	if err != nil || out != "Complete!" {
		t.Fatalf("Install = %q, %v", out, err)
	}
	// The script's first argument is how many packages end the command.
	if want := []string{"3", "dnf", "install", "-y", "icewm", "xterm", "dejavu-sans-mono-fonts"}; !slices.Equal(ran, want) {
		t.Errorf("ran %q, want %q", ran, want)
	}

	st.Virtual.IceWM, st.Virtual.XTerm = true, true
	if _, err := desktop.NewManager(r, nil).Install(t.Context(), "vps", st); !errors.Is(err, desktop.ErrInstalled) {
		t.Errorf("Install with it all installed = %v", err)
	}
}
