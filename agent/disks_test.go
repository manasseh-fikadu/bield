// SPDX-License-Identifier: MIT

//go:build !windows

package agent_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// runAgentFunc runs call with agent.sh's functions and the fake commands in bin, and reads the JSON it
// prints into v.
func runAgentFunc(t *testing.T, bin map[string]string, v any, call string, args ...string) {
	t.Helper()
	requireShell(t)
	raw, err := os.ReadFile("agent.sh")
	if err != nil {
		t.Fatal(err)
	}
	start, _, ok := strings.Cut(string(raw), "\nwhile true; do\n  delay=")
	// The mount points are made up, so there are no folders to find.
	const isDir = `[ -d "$mnt" ]`
	if !ok || strings.Count(start, isDir) != 1 {
		t.Fatal("agent.sh isn't as this test expects")
	}
	start = strings.Replace(start, isDir, `[ "$mnt" != /etc/hosts ]`, 1)
	dir := t.TempDir()
	for name, script := range bin {
		writeExec(t, filepath.Join(dir, name), "#!/bin/sh\n"+script)
	}
	file := filepath.Join(dir, "agent.sh")
	writeFile(t, file, start+"\n"+call+"\n")
	cmd := exec.CommandContext(t.Context(), "bash", append([]string{file}, args...)...) //nolint:gosec // G204: a copy of agent.sh.
	cmd.Env = append(agentEnv(dir, filepath.Join(dir, "state"), "SERVER_URL=http://127.0.0.1:1"), "PATH="+dir+":"+os.Getenv("PATH"))
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s: %v", call, err)
	}
	if err := json.Unmarshal(out, v); err != nil {
		t.Fatalf("%s = %q: %v", call, out, err)
	}
}

// runDisks runs call as runAgentFunc does, and returns the disks it prints as "mount used total"
// lines, in KiB.
func runDisks(t *testing.T, bin map[string]string, call string, args ...string) string {
	t.Helper()
	var disks []struct {
		Mount       string
		Used, Total int64
	}
	runAgentFunc(t, bin, &disks, call, args...)
	var b strings.Builder
	for _, d := range disks {
		fmt.Fprintln(&b, d.Mount, d.Used/1024, d.Total/1024)
	}
	return b.String()
}

// fakeDF prints the lines of the df output in file for the mount points it is given, and fails for one
// that isn't there, as a network share might never answer.
func fakeDF(file string) string {
	return `shift
head -n 1 '` + file + `'
for m; do grep -E "% $m\$" '` + file + `' || echo "$m" >> '` + file + `.asked'; done
`
}

// agent.sh picks the same disks as the hub does on the machine it runs on: it's the same made-up
// machine, and the same answer.
func TestLinuxDisks(t *testing.T) {
	t.Parallel()
	testdata := filepath.Join("..", "internal", "hostmetrics", "testdata")
	files := map[string]string{}
	for _, name := range []string{"mountinfo", "df", "disks"} {
		raw, err := os.ReadFile(filepath.Join(testdata, name)) //nolint:gosec // G304: a file of the test's.
		if err != nil {
			t.Fatal(err)
		}
		files[name] = string(raw)
	}
	const container = "1 0 0:60 / / rw - overlay none rw,lowerdir=/x\n" +
		"2 1 8:2 /volumes/bield /var/lib/bield rw - ext4 /dev/sda2 rw\n" +
		"3 1 8:2 /hosts /etc/hosts rw - ext4 /dev/sda2 rw\n4 1 8:17 / /srv rw - ext4 /dev/sdb1 rw\n"
	noHosts := strings.Replace(container, "3 1 8:2 /hosts /etc/hosts rw - ext4 /dev/sda2 rw\n", "", 1)
	// The disk behind / was written to since df read /.
	const containerDF = "Filesystem 1024-blocks Used Available Capacity Mounted on\noverlay 1050 600 400 60% /\n" +
		"/dev/sda2 1050 601 399 61% /var/lib/bield\n/dev/sdb1 "
	for _, tt := range []struct{ name, mounts, df, want string }{
		{"every kind of mount", files["mountinfo"], files["df"], files["disks"]},
		{"a container", container, containerDF + "30 10 20 34% /srv\n", "/srv 10 30\n"},
		{"a container with a disk of the same size", container, containerDF + "1050 100 900 10% /srv\n", "/srv 100 1000\n"},
		{"a container with a disk of the same size and use", container, containerDF + "1050 600 400 60% /srv\n", "/srv 600 1000\n"},
		{"a container without files of the host", noHosts, containerDF + "1050 100 900 10% /srv\n", "/srv 100 1000\n"},
		{"one disk", "22 1 8:2 / / rw - ext4 /dev/sda2 rw\n", files["df"], ""},
		{"no mountinfo", "", files["df"], ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if tt.mounts != "" {
				writeFile(t, filepath.Join(dir, "self", "mountinfo"), tt.mounts)
			}
			df := filepath.Join(dir, "df")
			writeFile(t, df, tt.df)
			if got := runDisks(t, map[string]string{"df": fakeDF(df)}, `linux_disks "$1"`, dir); got != tt.want {
				t.Errorf("disks (mount, used, total) =\n%swant\n%s", got, tt.want)
			}
			if asked, err := os.ReadFile(df + ".asked"); err == nil { //nolint:gosec // G304: a file the test made.
				t.Errorf("asked df about\n%swhich the machine shouldn't", asked)
			}
		})
	}
}

// The disk that holds / leaves out what is kept for root, as linux_disks does for the others.
func TestLinuxRootDisk(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("collect_linux reads /proc")
	}
	df := filepath.Join(t.TempDir(), "df")
	writeFile(t, df, "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/sda2 1000 600 350 64% /\n")
	var got struct{ Used, Total int64 }
	runAgentFunc(t, map[string]string{"df": fakeDF(df)}, &got,
		`collect_linux >/dev/null; printf '{"used":%s,"total":%s}' "$disk_used" "$disk_total"`)
	if got.Used != 600*1024 || got.Total != 950*1024 {
		t.Errorf("used %d of %d KiB, want 600 of 950", got.Used/1024, got.Total/1024)
	}
}

func TestMacDisks(t *testing.T) {
	t.Parallel()
	bin := map[string]string{
		"mount": `cat <<'EOF'
/dev/disk3s1s1 on / (apfs, sealed, local, read-only, journaled)
/dev/disk3s5 on /System/Volumes/Data (apfs, local, journaled, nobrowse, protect)
/dev/disk3s7 on /Volumes/Same Container (apfs, local, nodev, nosuid, journaled)
/dev/disk5s1 on /Volumes/Work (old) (apfs, local, nodev, nosuid, journaled, noowners)
/dev/disk5s2 on /Volumes/Work two (apfs, local, nodev, nosuid, journaled, noowners)
/dev/disk6s2 on /Volumes/Photos (hfs, local, nodev, nosuid, journaled, noowners)
/dev/disk7s1 on /Volumes/Installer (hfs, local, nodev, nosuid, read-only, noowners)
/dev/disk8s1 on /Volumes/Backups (apfs, local, nodev, nosuid, journaled)
//alex@nas/media on /Volumes/media (smbfs, nodev, nosuid, mounted by alex)
EOF
`,
		"tmutil": `[ "$1" = destinationinfo ] && printf 'Name          : Backups\nKind          : Local\nMount Point   : /Volumes/Backups\nID            : 1\n'
`,
		"df": `cat <<'EOF'
Filesystem     1024-blocks Used Available Capacity  Mounted on
/dev/disk3s1s1        1000  100       300    25%    /
/dev/disk3s5          1000  500       300    63%    /System/Volumes/Data
/dev/disk3s7          1000   50       300    15%    /Volumes/Same Container
/dev/disk5s1          2000  700       900    44%    /Volumes/Work (old)
/dev/disk5s2          2000  400       900    31%    /Volumes/Work two
/dev/disk6s2          4000 1000      3000    25%    /Volumes/Photos
/dev/disk7s1            10   10         0   100%    /Volumes/Installer
/dev/disk8s1          8000 7900       100    99%    /Volumes/Backups
EOF
`,
	}
	want := "/Volumes/Photos 1000 4000\n/Volumes/Work (old) 1100 2000\n"
	if got := runDisks(t, bin, `macos_disks "$1"`, "/dev/disk3s5"); got != want {
		t.Errorf("disks (mount, used, total) =\n%swant\n%s", got, want)
	}
}
