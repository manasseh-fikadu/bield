// SPDX-License-Identifier: MIT

// Package agent holds the agent scripts and the scripts that install them,
// which the hub serves to the machines that run the agent: agent.sh on Linux
// and macOS, and agent.ps1 on Windows.
package agent

import (
	_ "embed"
	"regexp"
	"strconv"
	"strings"
)

var (
	//go:embed agent.sh
	script string
	//go:embed install.sh
	installer string
	//go:embed rollback.sh
	rollback string
	//go:embed uninstall.sh
	uninstaller string
	//go:embed smart.sh
	smart string
	//go:embed smart-install.sh
	smartInstaller string
	//go:embed layout.sh
	layout string

	//go:embed agent.ps1
	windowsScript string
	//go:embed install.ps1
	windowsInstaller string
	//go:embed rollback.ps1
	windowsRollback string
	//go:embed uninstall.ps1
	windowsUninstaller string
	//go:embed layout.ps1
	windowsLayout string
)

// Version is the version of the agent that the hub serves, such as 1.3.0.
var Version = regexp.MustCompile(`(?m)^AGENT_VERSION="([^"]+)"$`).FindStringSubmatch(script)[1]

// Install returns the script that installs the agent and has it report to
// the hub at serverURL. It trades code, an enrollment code, for the agent's
// own secret.
func Install(serverURL, code string) string {
	return strings.NewReplacer(
		"__SERVER_URL__", shellQuote(serverURL),
		"__CODE__", shellQuote(code),
		"__LAYOUT__", strings.TrimRight(layout, "\n"),
		"__AGENT_SCRIPT__", strings.TrimRight(script, "\n"),
	).Replace(installer)
}

// Rollback returns the script that puts back the version of the agent from
// before its last update.
func Rollback() string {
	return strings.Replace(rollback, "__LAYOUT__", strings.TrimRight(layout, "\n"), 1)
}

// Uninstall returns the script that removes the agent, and asks the agent's
// hub to forget it.
func Uninstall() string {
	return strings.Replace(uninstaller, "__LAYOUT__", strings.TrimRight(layout, "\n"), 1)
}

// InstallSMART returns the script that has root read the health of a Linux
// machine's drives once an hour, for the agent to report.
func InstallSMART() string {
	return strings.Replace(smartInstaller, "__SMART_SCRIPT__", strings.TrimRight(smart, "\n"), 1)
}

// InstallWindows returns the PowerShell script that installs the agent on a
// Windows machine and has it report to the hub at serverURL, as Install does
// on Linux and macOS.
func InstallWindows(serverURL, code string) string {
	return strings.NewReplacer(
		"__SERVER_URL__", PowerShellQuote(serverURL),
		"__CODE__", PowerShellQuote(code),
		"__LAYOUT__", strings.TrimRight(windowsLayout, "\r\n"),
		"__AGENT_SCRIPT__", strings.TrimRight(windowsScript, "\r\n"),
	).Replace(windowsInstaller)
}

// RollbackWindows returns the PowerShell script that does what Rollback does on
// a Windows machine.
func RollbackWindows() string {
	return strings.Replace(windowsRollback, "__LAYOUT__", strings.TrimRight(windowsLayout, "\r\n"), 1)
}

// UninstallWindows returns the PowerShell script that removes the agent from
// a Windows machine, and asks the agent's hub to forget it.
func UninstallWindows() string {
	return strings.Replace(windowsUninstaller, "__LAYOUT__", strings.TrimRight(windowsLayout, "\r\n"), 1)
}

// WindowsCommand returns the command that downloads the PowerShell script at
// url and runs it in Windows PowerShell, which works the same pasted into
// PowerShell or cmd. Windows PowerShell 5.1 offers TLS 1.2 only when asked
// (3072 is its number), and a script it runs in a process of its own can
// exit without closing the window.
func WindowsCommand(url string) string {
	return `powershell -NoProfile -Command "[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor 3072; ` +
		`irm -UseBasicParsing ` + PowerShellQuote(url) + ` | iex"`
}

// Older reports whether version is older than the agent the hub serves. A
// version it can't read counts as older.
func Older(version string) bool {
	have, ok := parse(version)
	if !ok {
		return true
	}
	want, _ := parse(Version)
	for i := range want {
		if have[i] != want[i] {
			return have[i] < want[i]
		}
	}
	return false
}

// parse reads a version such as 1.2.0.
func parse(version string) ([3]int, bool) {
	var v [3]int
	parts := strings.Split(version, ".")
	if len(parts) != len(v) {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

// PowerShellQuote quotes s as a string for PowerShell, which reads curly
// single quotes as quotes too, so each kind is doubled. s can't have a double
// quote, which would end the command WindowsCommand makes: it's a URL or an
// enrollment code, and a URL escapes one.
func PowerShellQuote(s string) string {
	return "'" + strings.NewReplacer("'", "''", "\u2018", "\u2018\u2018", "\u2019", "\u2019\u2019", "\u201a", "\u201a\u201a", "\u201b", "\u201b\u201b").Replace(s) + "'"
}

// shellQuote quotes s as one word for a POSIX shell.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
