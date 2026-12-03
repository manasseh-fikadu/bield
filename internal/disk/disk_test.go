package disk

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/manasseh-fikadu/bield/internal/ssh"
)

const linux = `@df
Filesystem     1024-blocks     Used Available Capacity Mounted on
udev               4004352        0   4004352       0% /dev
tmpfs               806160     1124    805036       1% /run
/dev/vda1         82045596 40205212  38464960      52% /
/dev/vda1         82045596 40205212  38464960      52% /var/lib/docker/bind
/dev/vdb1        104805380  1048576 103756804       2% /srv/my data
overlay           82045596 40205212  38464960      52% /var/lib/docker/overlay2/abc/merged
/dev/loop3           65536    65536         0     100% /snap/core22/1380
//nas/share     1000000000 50000000 950000000       5% /mnt/nas
@inodes
Filesystem      Inodes  IUsed   IFree IUse% Mounted on
udev           1001088    452 1000636    1% /dev
/dev/vda1      5242880 812345 4430535   16% /
/dev/vdb1            0      0       0     - /srv/my data
@mounts
udev /dev devtmpfs rw 0 0
tmpfs /run tmpfs rw 0 0
/dev/vda1 / ext4 rw 0 0
/dev/vda1 /var/lib/docker/bind ext4 rw 0 0
/dev/vdb1 /srv/my\040data btrfs rw 0 0
overlay /var/lib/docker/overlay2/abc/merged overlay rw 0 0
/dev/loop3 /snap/core22/1380 squashfs ro 0 0
//nas/share /mnt/nas cifs rw 0 0
`

const macOS = `@df
Filesystem     1024-blocks      Used Available Capacity  Mounted on
/dev/disk3s1s1   482797652  10284416 150632176     7%    /
devfs                  220       220         0   100%    /dev
/dev/disk3s6     482797652   2097172 150632176     2%    /System/Volumes/VM
/dev/disk3s5     482797652 315921076 150632176    68%    /System/Volumes/Data
map auto_home            0         0         0   100%    /System/Volumes/Data/home
/dev/disk5s1      62498688  20000000  42498688    33%    /Volumes/Backup Disk
@inodes
Filesystem     512-blocks      Used Available Capacity iused      ifree %iused  Mounted on
/dev/disk3s1s1  965595304  20568832 301264352     7%  404167 1506321760    0%   /
@mounts
/dev/disk3s1s1 on / (apfs, sealed, local, read-only, journaled)
devfs on /dev (devfs, local, nobrowse)
/dev/disk3s6 on /System/Volumes/VM (apfs, local, noexec, journaled, noatime, nobrowse)
/dev/disk3s5 on /System/Volumes/Data (apfs, local, journaled, nobrowse, protect)
map auto_home on /System/Volumes/Data/home (autofs, automounted, nobrowse)
/dev/disk5s1 on /Volumes/Backup Disk (apfs, local, nodev, nosuid, journaled, noowners)
`

func mounts(fss []FileSystem) []string {
	var out []string
	for _, f := range fss {
		out = append(out, f.Mount+" "+f.Type)
	}
	return out
}

func TestParseFileSystems(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, out string
		want      []string
	}{
		{"linux", linux, []string{"/ ext4", "/mnt/nas cifs", "/srv/my data btrfs"}},
		{"macOS", macOS, []string{"/ apfs", "/System/Volumes/Data apfs", "/Volumes/Backup Disk apfs"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fss, err := parseFileSystems(tt.out)
			if err != nil {
				t.Fatal(err)
			}
			if got := mounts(fss); !slices.Equal(got, tt.want) {
				t.Errorf("file systems = %q, want %q", got, tt.want)
			}
		})
	}

	fss, _ := parseFileSystems(linux)
	root := fss[0]
	want := FileSystem{
		Mount: "/", Device: "/dev/vda1", Type: "ext4", Used: 40205212 * 1024, Free: 38464960 * 1024,
		Size: (40205212 + 38464960) * 1024, Inodes: 5242880, InodesUsed: 812345,
	}
	if root != want {
		t.Errorf("/ = %+v, want %+v", root, want)
	}
	if fss[2].Inodes != 0 {
		t.Errorf("btrfs inodes = %d, want none", fss[2].Inodes)
	}
	fss, _ = parseFileSystems(macOS)
	if fss[0].Inodes != 404167+1506321760 {
		t.Errorf("macOS / inodes = %d", fss[0].Inodes)
	}

	if _, err := parseFileSystems("@df\nsh: df: not found\n"); !errors.Is(err, ErrNoDF) {
		t.Errorf("no df = %v, want ErrNoDF", err)
	}
}

func TestParseDu(t *testing.T) {
	t.Parallel()
	f := parseDu("/var", "@sudo\n4\t/var/tmp\n2048\t/var/lib\n1024\t/var/log\n3100\t/var\n",
		"du: cannot read directory '/var/x': Permission denied\ndu: fts_read: Operation not permitted\n")
	want := []Entry{{"lib", 2048 * 1024}, {"log", 1024 * 1024}, {"tmp", 4 * 1024}}
	if !slices.Equal(f.Folders, want) || f.Size != 3100*1024 || f.Files != 24*1024 || !f.Sudo || f.Partial || f.Unreadable != 2 {
		t.Errorf("parseDu = %+v", f)
	}
	f = parseDu("/", "8\t/etc\n@partial\n", "")
	if !f.Partial || f.Size != 0 || len(f.Folders) != 1 || f.Folders[0].Name != "etc" {
		t.Errorf("parseDu of a partial scan = %+v", f)
	}
}

// local runs the scripts with sh on this machine.
type local struct{}

func (local) Exec(ctx context.Context, _ string, script string, args ...string) (ssh.Result, error) {
	cmd := exec.CommandContext(ctx, "sh", append([]string{"-c", script, "sh"}, args...)...) //nolint:gosec // G204: the scripts under test.
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	if ee, ok := errors.AsType[*exec.ExitError](err); ok {
		code, err = ee.ExitCode(), nil
	}
	return ssh.Result{Code: code, Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}, err
}

func TestScripts(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("the tests run the scripts on Linux")
	}
	fss, err := FileSystems(t.Context(), local{}, "box")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(fss, func(f FileSystem) bool { return f.Mount == "/" && f.Size > 0 }) {
		t.Errorf("file systems = %+v, want / among them", fss)
	}

	dir := t.TempDir()
	for name, size := range map[string]int{"big": 300 << 10, "small": 10 << 10, "a b": 1 << 10} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name, "f"), bytes.Repeat([]byte{1}, size), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f, err := Scan(t.Context(), local{}, "box", dir+"/")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range f.Folders {
		names = append(names, e.Name)
	}
	if f.Path != dir || strings.Join(names, "|") != "big|small|a b" || f.Size < 300<<10 || f.Partial {
		t.Errorf("Scan = %+v, want big, small and a b", f)
	}
	if _, err := Scan(t.Context(), local{}, "box", filepath.Join(dir, "nope")); !errors.Is(err, ErrNotFolder) {
		t.Errorf("Scan of a missing folder = %v, want ErrNotFolder", err)
	}
	if _, err := Scan(t.Context(), local{}, "box", "relative"); !errors.Is(err, ssh.ErrBadDir) {
		t.Errorf("Scan of a relative path = %v, want ErrBadDir", err)
	}
}
