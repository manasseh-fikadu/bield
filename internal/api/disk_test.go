package api_test

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/ssh/sshtest"
)

const laptopDF = `@df
Filesystem     1024-blocks     Used Available Capacity Mounted on
/dev/vda1         1000        600       400      60% /
tmpfs              100          1        99       1% /run
@inodes
Filesystem      Inodes  IUsed   IFree IUse% Mounted on
/dev/vda1           50     10      40   20% /
@mounts
/dev/vda1 / ext4 rw 0 0
tmpfs /run tmpfs rw 0 0
`

func TestDisk(t *testing.T) {
	t.Parallel()
	e := newSSHEnv(t, testStore(t), nil)
	e.setUp(t)
	var scans atomic.Int32
	e.sshd.Handle(func(x *sshtest.Exec) int {
		switch {
		case strings.Contains(x.Command, "@inodes"):
			_, _ = fmt.Fprint(x.Stdout, laptopDF)
		case strings.Contains(x.Command, "du -x"):
			if strings.Contains(x.Command, "'/nope'") {
				return 90
			}
			scans.Add(1)
			_, _ = fmt.Fprint(x.Stdout, "2\t/var/log\n8\t/var/lib\n12\t/var\n")
			_, _ = fmt.Fprint(x.Stderr, "du: cannot read directory '/var/lib/x': Permission denied\n")
		}
		return 0
	})

	var o api.DiskOverview
	get(t, e.h, "/api/devices/laptop/disk", phoneIP, &o)
	if len(o.FileSystems) != 1 || o.FileSystems[0] != (api.DiskFileSystem{
		Mount: "/", Device: "/dev/vda1", Type: "ext4", Size: 1000 << 10, Used: 600 << 10, Free: 400 << 10, Inodes: 50, InodesUsed: 10,
	}) {
		t.Errorf("file systems = %+v, want / only", o.FileSystems)
	}

	if rec := serve(e.h, newRequest(t, http.MethodGet, "/api/devices/laptop/disk/usage?path=/var", phoneIP)); rec.Code != http.StatusForbidden {
		t.Errorf("folders as a viewer = %d, want 403", rec.Code)
	}
	var f api.DiskFolder
	get(t, e.h, "/api/devices/laptop/disk/usage?path=/var/", laptopIP, &f)
	if f.Path != "/var" || f.Size != 12<<10 || f.Files != 2<<10 || len(f.Folders) != 2 || f.Folders[0].Name != "lib" || f.Unreadable != 1 {
		t.Errorf("folders = %+v", f)
	}
	get(t, e.h, "/api/devices/laptop/disk/usage?path=/var", laptopIP, &f)
	if n := scans.Load(); n != 1 {
		t.Errorf("du ran %d times, want once, and the kept scan after", n)
	}
	get(t, e.h, "/api/devices/laptop/disk/usage?path=/var&fresh=1", laptopIP, &f)
	if n := scans.Load(); n != 2 {
		t.Errorf("du ran %d times, want again for fresh=1", n)
	}

	for _, tt := range []struct {
		name, target string
		want         int
	}{
		{"no folder", "/api/devices/laptop/disk/usage?path=/nope", http.StatusNotFound},
		{"relative", "/api/devices/laptop/disk/usage?path=var", http.StatusBadRequest},
		{"no SSH", "/api/devices/bield/disk", http.StatusConflict},
		{"no such device", "/api/devices/nope/disk", http.StatusNotFound},
	} {
		if rec := serve(e.h, newRequest(t, http.MethodGet, tt.target, laptopIP)); rec.Code != tt.want {
			t.Errorf("%s: GET = %d %s, want %d", tt.name, rec.Code, rec.Body, tt.want)
		}
	}
	rec := serve(e.h, newRequest(t, http.MethodGet, "/api/devices/bield/disk", phoneIP))
	if rec.Code != http.StatusConflict || strings.Contains(rec.Body.String(), "SSH") {
		t.Errorf("no SSH as a viewer = %d %s, want 409 without how Bield logs in", rec.Code, rec.Body)
	}
}
