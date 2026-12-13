package ssh

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// Windows OpenSSH runs each command with the account's default shell, which
// is cmd.exe unless the DefaultShell registry value names another, and
// cmd.exe takes a command of 8191 characters at most and reads it in the
// machine's code page. So Bield sends a Windows machine one fixed command,
// powerShellCommand, which starts Windows PowerShell 5.1, which every
// Windows 10 and 11 has, and has it run what comes on standard input: the
// script and its arguments, in base64, which no code page changes and no
// length limit cuts.

// ErrWindows is why Bield won't run a sh script on a Windows machine.
var ErrWindows = errors.New("this doesn't work on Windows machines yet")

// errNotWindows is why Bield won't run a PowerShell script on a machine
// that isn't Windows.
var errNotWindows = errors.New("only Windows machines run Bield's PowerShell scripts")

// powerShellBootstrap reads the base64 of a script from standard input and
// runs it. Out-Null drops what the script leaves in the pipeline, which
// PowerShell would print in the console's code page: scripts write with Say
// and Warn.
const powerShellBootstrap = `$s=($input|Out-String) -replace '\s','';` +
	`& ([scriptblock]::Create([Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($s))))|Out-Null`

// powerShellCommand runs the script that powerShellInput makes.
var powerShellCommand = "powershell.exe -NoLogo -NoProfile -NonInteractive -EncodedCommand " + encodeCommand(powerShellBootstrap)

// powerShellPrelude starts every script. A script stops at its first
// error, which it writes to stderr, and exits with 1. Say writes to stdout
// and Warn to stderr, as UTF-8 whatever the console's code page.
const powerShellPrelude = `$ErrorActionPreference='Stop'
$ProgressPreference='SilentlyContinue'
$O=[Console]::OpenStandardOutput()
$E=[Console]::OpenStandardError()
function Say([string]$s){$b=[Text.Encoding]::UTF8.GetBytes($s);$O.Write($b,0,$b.Length)}
function Warn([string]$s){$b=[Text.Encoding]::UTF8.GetBytes($s+"` + "`" + `n");$E.Write($b,0,$b.Length)}
trap{Warn $_.Exception.Message;exit 1}
`

// encodeCommand returns s as powershell.exe's -EncodedCommand takes it: the
// base64 of its UTF-16LE.
func encodeCommand(s string) string {
	units := utf16.Encode([]rune(s))
	b := make([]byte, 0, 2*len(units))
	for _, u := range units {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	return base64.StdEncoding.EncodeToString(b)
}

// powerShellInput returns what powerShellCommand reads to run script, with
// args in the array $A, as $A[0], $A[1] and so on. PowerShell's names don't
// care about case, so the script can't have a variable $a of its own.
func powerShellInput(script string, args ...string) []byte {
	var b strings.Builder
	b.WriteString(powerShellPrelude)
	b.WriteString("$A=@(@(")
	for i, a := range args {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString("'" + base64.StdEncoding.EncodeToString([]byte(a)) + "'")
	}
	b.WriteString(")|%{[Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($_))})\n")
	b.WriteString(script)
	return []byte(base64.StdEncoding.EncodeToString([]byte(b.String())) + "\n")
}

// fromBase64 is a PowerShell expression for s, which may hold any
// character: PowerShell reads curly quotes as quotes too, so s goes in as
// base64.
func fromBase64(s string) string {
	return "([Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('" + base64.StdEncoding.EncodeToString([]byte(s)) + "')))"
}

// ExecPowerShell runs a PowerShell script on a Windows device, with args as
// $A[0], $A[1] and so on, over its shared connection, and waits for it to
// finish or ctx to end. The script can write with Say and Warn (see
// powerShellPrelude), and stops at its first error.
func (m *Manager) ExecPowerShell(ctx context.Context, deviceID, script string, args ...string) (Result, error) {
	if err := checkArgs(args); err != nil {
		return Result{}, err
	}
	t, err := m.target(deviceID)
	if err != nil {
		return Result{}, err
	}
	return m.execPowerShell(ctx, t, script, args...)
}

func (m *Manager) execPowerShell(ctx context.Context, t target, script string, args ...string) (Result, error) {
	if !t.windows {
		return Result{}, errNotWindows
	}
	client, release, err := m.sharedTo(ctx, t)
	if err != nil {
		return Result{}, err
	}
	defer release()
	res, err := run(ctx, client, powerShellCommand, powerShellInput(script, args...))
	res.Stderr = cleanCLIXML(res.Stderr)
	return res, err
}

// StreamPowerShell runs a PowerShell script on a Windows device as
// ExecPowerShell does, but returns its output as it comes.
func (m *Manager) StreamPowerShell(ctx context.Context, deviceID, script string, args ...string) (*Stream, error) {
	if err := checkArgs(args); err != nil {
		return nil, err
	}
	t, err := m.target(deviceID)
	if err != nil {
		return nil, err
	}
	if !t.windows {
		return nil, errNotWindows
	}
	st, err := m.stream(ctx, t, powerShellCommand, powerShellInput(script, args...))
	if err != nil {
		return nil, err
	}
	st.clixml = true
	return st, nil
}

// WindowsPath turns a path as Windows OpenSSH's SFTP server writes it, such
// as /C:/Users/alice, into Windows's own, C:\Users\alice. It reports false
// for a path that isn't on a drive.
func WindowsPath(p string) (string, bool) {
	if len(p) < 3 || p[0] != '/' || p[2] != ':' || !isDriveLetter(p[1]) || len(p) > 3 && p[3] != '/' {
		return "", false
	}
	rest := p[3:]
	if rest == "" {
		rest = "/"
	}
	return p[1:3] + strings.ReplaceAll(rest, "/", `\`), true
}

func isDriveLetter(c byte) bool { return 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' }

// checkWindowsDir returns ErrBadDir unless dir is a folder as Windows
// OpenSSH's SFTP server writes it, such as /C:/Users/alice, and returns it
// as Windows writes it.
func checkWindowsDir(dir string) (string, error) {
	win, ok := WindowsPath(dir)
	if !ok || len(dir) > maxDir || !utf8.ValidString(dir) ||
		strings.ContainsRune(dir, '\\') || strings.ContainsFunc(dir, unicode.IsControl) {
		return "", ErrBadDir
	}
	return win, nil
}

// windowsTerminalCommand is terminalCommand on Windows, which has no tmux:
// a terminal is the account's default shell, or PowerShell in dir.
func windowsTerminalCommand(session, dir string) (string, error) {
	if session != "" {
		return "", ErrNoTmux
	}
	if dir == "" {
		return "", nil
	}
	win, err := checkWindowsDir(dir)
	if err != nil {
		return "", err
	}
	return "powershell.exe -NoLogo -NoExit -EncodedCommand " + encodeCommand("Set-Location -LiteralPath "+fromBase64(win)), nil
}

// windowsCheckScript is checkScript on Windows, where Bield finds neither
// tmux nor a Docker socket it can reach: Docker's is a named pipe, which
// Windows OpenSSH doesn't forward.
const windowsCheckScript = `Say "windows"`

// windowsShellError is shellError on Windows, for a command that exited
// with code and printed out.
func windowsShellError(code int, out []byte) error {
	said := printable(out)
	if said == "" {
		return fmt.Errorf("%w: powershell.exe exited with status %d and said nothing. Bield runs Windows PowerShell there, so the account's default shell has to be able to start powershell.exe", ErrShell, code)
	}
	return fmt.Errorf("%w: powershell.exe exited with status %d and said %q. Bield runs Windows PowerShell there, so the account's default shell has to be able to start powershell.exe", ErrShell, code, said)
}

// clixml is the parts of CLI XML, which Windows PowerShell writes to stderr
// for its progress and errors when stderr isn't a console: a header, and a
// block that may come after what the script wrote itself.
var (
	clixml      = regexp.MustCompile(`(?s)#< CLIXML\r?\n?|<Objs Version="[^"]*"[^>]*>.*?</Objs>`)
	clixmlError = regexp.MustCompile(`<S S="Error">([^<]*)</S>`)
	clixmlChar  = regexp.MustCompile(`_x([0-9A-Fa-f]{4})_`)
)

// cleanCLIXML returns stderr with its CLI XML blocks replaced by the errors
// in them, as text, and their progress records left out.
func cleanCLIXML(stderr []byte) []byte {
	if !bytes.Contains(stderr, []byte("#< CLIXML")) {
		return stderr
	}
	return clixml.ReplaceAllFunc(stderr, func(block []byte) []byte {
		var out []byte
		for _, m := range clixmlError.FindAllSubmatch(block, -1) {
			text := html.UnescapeString(string(m[1]))
			text = clixmlChar.ReplaceAllStringFunc(text, func(s string) string {
				n, _ := strconv.ParseUint(s[2:6], 16, 16)
				return string(rune(n))
			})
			out = append(out, strings.ReplaceAll(text, "\r\n", "\n")...)
		}
		return out
	})
}
