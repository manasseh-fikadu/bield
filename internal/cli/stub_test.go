package cli_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/cli"
)

// stub is a Bield whose Docker and files are made up, since those need a
// machine behind them, and that records what it was asked.
type stub struct {
	*httptest.Server
	mu       sync.Mutex
	requests []string
	uploaded []byte
	written  []byte
}

func (s *stub) saw() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.requests...)
}

func newStub(t *testing.T) *stub {
	t.Helper()
	s := &stub{}
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(v); err != nil {
			t.Errorf("encode the stub's answer: %v", err)
		}
	}
	mux.HandleFunc("GET /api/snapshot", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, api.Snapshot{Devices: []api.Device{
			{ID: "nas1", Name: "NAS", HostName: "nas", DNSName: "nas.example.ts.net", Docker: true,
				Metrics: &api.Metrics{Disk: &api.Usage{Used: 20 << 30, Total: 100 << 30}, Disks: []api.MountedDisk{{Mount: "/mnt/backup", Used: 61 << 30, Total: 100 << 30}},
					Drives: []api.DriveIO{{Name: "sda", Read: 2 << 20, Write: 512}},
					Health: []api.DriveHealth{
						{Name: "sda", Model: "WDC WD40EFRX", State: api.DriveStateUnreadable, Detail: "8 unreadable sectors · 34°C", At: time.Now()},
						{Name: "sdb", State: api.DriveStateFailing, Detail: "on for 2 years", At: time.Now().Add(-49 * time.Hour)},
					},
					Arrays: []api.DiskArray{
						{Name: "md0", Level: "raid1", State: api.DiskArrayStateDegraded, Detail: "1 of 2 drives working · sdb1 failed"},
						{Name: "md1", State: api.DiskArrayStateInactive, Detail: "1 drive, but it didn't start"},
						{Name: "md2", Level: "raid5", State: api.DiskArrayStateOK, Detail: "3 of 3 drives working · sdd failed", Failed: []string{"sdd"}},
						{Name: "tank", Level: "zfs", State: api.DiskArrayStateOK},
					},
					Temp:    new(52.5),
					Sensors: []api.SensorTemp{{Name: "nvme0", Temp: 38.5}}, Fans: []api.FanSpeed{{Name: "nct6798 fan2", RPM: 1180}},
					GPUs: []api.GPU{
						{Name: "NVIDIA A2", Usage: new(35.0), Memory: &api.Usage{Used: 4 << 30, Total: 16 << 30}, Power: new(41.25), Temp: new(60.0)},
						{Name: "AMD GPU", Usage: new(0.0), Asleep: true}, {Name: "Intel GPU"},
					}}},
			{ID: "pi1", Name: "Pi", HostName: "pi", DNSName: "pi.example.ts.net",
				Metrics: &api.Metrics{Temp: new(48.0), Sensors: []api.SensorTemp{{Name: "CPU", Temp: 48}}}},
		}})
	})
	mux.HandleFunc("GET /api/devices/nas1/docker/containers", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, api.DockerContainerList{Containers: []api.DockerContainerRow{
			{ID: "aaaabbbbcccc", Name: "web", Image: "nginx", State: api.ContainerStateRunning, Status: "Up 2 hours"},
			{ID: "ddddeeeeffff", Name: "old", Image: "busybox", State: api.ContainerStateExited, Status: "Exited (0)"},
		}})
	})
	mux.HandleFunc("POST /api/devices/nas1/docker/containers/{cid}/{action}", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.requests = append(s.requests, fmt.Sprintf("%s %s ua=%s csrf=%s", r.Method, r.URL.Path, r.UserAgent(), r.Header.Get(api.CSRFHeader)))
		s.mu.Unlock()
		reply(w, api.DockerActionResult{Changed: true})
	})
	record := func(r *http.Request) []byte {
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.requests = append(s.requests, strings.TrimSpace(r.Method+" "+r.URL.Path+" "+string(body)))
		s.mu.Unlock()
		return body
	}
	mux.HandleFunc("GET /api/devices/nas1/history", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, api.DeviceHistory{
			Disk:    []api.Point{{TS: 1, V: new(20.0)}},
			Disks:   []api.DiskHistory{{Mount: "/mnt/backup", Used: []api.Point{{TS: 1, V: new(59.0)}, {TS: 2, V: new(61.0)}}}},
			Drives:  []api.DriveHistory{{Name: "sda", Read: []api.Point{{TS: 1, V: new(1024.0)}}, Write: []api.Point{{TS: 1, V: new(0.0)}}}},
			Sensors: []api.SensorHistory{{Name: "nvme0", Temp: []api.Point{{TS: 1, V: new(38.5)}}}},
			Fans:    []api.FanHistory{{Name: "nct6798 fan2", RPM: []api.Point{{TS: 1, V: new(0.0)}, {TS: 2, V: new(1200.0)}}}},
			GPUs:    []api.GPUHistory{{Name: "NVIDIA A2", Usage: []api.Point{{TS: 1, V: new(35.0)}}, Power: []api.Point{{TS: 1}}}},
		})
	})
	mux.HandleFunc("GET /api/devices/nas1/disk", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, api.DiskOverview{FileSystems: []api.DiskFileSystem{
			{Mount: "/", Type: "ext4", Size: 100 << 30, Used: 95 << 30, Free: 5 << 30, Inodes: 1000, InodesUsed: 100},
			{Mount: "/srv", Type: "btrfs", Size: 1 << 40, Used: 1 << 30, Free: 1<<40 - 1<<30},
		}})
	})
	mux.HandleFunc("GET /api/devices/nas1/disk/usage", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.requests = append(s.requests, "GET disk/usage?"+r.URL.RawQuery)
		s.mu.Unlock()
		reply(w, api.DiskFolder{
			Path: r.URL.Query().Get("path"), Size: 10 << 30, Files: 1 << 30, Unreadable: 3,
			Folders: []api.DiskEntry{{Name: "lib", Size: 8 << 30}, {Name: "log", Size: 1 << 30}},
		})
	})
	mux.HandleFunc("POST /api/devices/nas1/services/{action}", func(w http.ResponseWriter, r *http.Request) {
		var in api.ServiceAction
		_ = json.Unmarshal(record(r), &in)
		reply(w, api.ServiceActionResult{Unit: in.Unit + ".service", User: in.User})
	})
	mux.HandleFunc("POST /api/devices/nas1/processes/{pid}/stop", func(w http.ResponseWriter, r *http.Request) {
		var in api.ProcessStop
		_ = json.Unmarshal(record(r), &in)
		res := api.ProcessStopResult{PID: 4242, Name: "node", Signal: "TERM"}
		if in.Force {
			res.Signal = "KILL"
		}
		reply(w, res)
	})
	mux.HandleFunc("GET /api/devices/nas1/docker/containers/{cid}/logs", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.requests = append(s.requests, "GET logs?"+r.URL.RawQuery)
		s.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: start\ndata: {\"tty\":false,\"running\":true}\n\n")
		fmt.Fprint(w, `event: lines`+"\n"+`data: [{"s":1,"t":"2026-11-07T10:00:00Z","m":"hello"},{"s":2,"t":"2026-11-07T10:00:01Z","m":"oops"}]`+"\n\n")
		fmt.Fprint(w, "event: end\ndata: {\"reason\":\"End of log\"}\n\n")
	})
	mux.HandleFunc("GET /api/devices/nas1/files/list", func(w http.ResponseWriter, r *http.Request) {
		reply(w, api.FileListing{Path: "/srv", Home: "/home/bield", Entries: []api.FileEntry{
			{Name: "b.txt", Type: api.FileTypeFile, Size: 2048, Mode: "-rw-r--r--", Owner: "root", Group: "root"},
			{Name: "data", Type: api.FileTypeDir, Mode: "drwxr-xr-x", Owner: "root", Group: "root"},
			{Name: "link", Type: api.FileTypeSymlink, Target: "b.txt", Mode: "lrwxrwxrwx", Owner: "root", Group: "root"},
		}})
	})
	mux.HandleFunc("GET /api/devices/nas1/files/raw", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "contents of %s\n", r.URL.Query().Get("path")) //nolint:gosec // G705: a test server answering plain text.
	})
	mux.HandleFunc("PUT /api/devices/nas1/files/upload", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.uploaded = body
		s.requests = append(s.requests, "PUT upload?"+r.URL.Query().Encode())
		s.mu.Unlock()
		q := r.URL.Query()
		reply(w, api.FileUpload{Path: q.Get("dir") + "/" + q.Get("name"), Name: q.Get("name"), Size: int64(len(body))})
	})
	mux.HandleFunc("PUT /api/devices/nas1/files/write", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.written = body
		s.requests = append(s.requests, "PUT write?"+r.URL.Query().Encode()+fmt.Sprintf(" length=%d", r.ContentLength))
		s.mu.Unlock()
		reply(w, api.FileEntry{Path: r.URL.Query().Get("path"), Size: int64(len(body))})
	})
	// The NAS's editor installs in two asks, once the install has started.
	installing := 0
	mux.HandleFunc("GET /api/devices/nas1/editor", func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		e := api.DeviceEditor{State: api.EditorStateNotInstalled, Latest: "4.145.2", OpenBy: []string{}}
		switch {
		case installing == 0:
		case installing < 3:
			installing++
			e.Install = &api.EditorInstall{Running: true, Version: "4.145.2", By: "alice@example.com"}
		default:
			e.State, e.Version, e.URL, e.Running = api.EditorStateInstalled, "4.145.2", "https://bield.example.ts.net:4710", true
			e.OpenBy = []string{"alice@example.com"}
			e.Install = &api.EditorInstall{OK: true, Version: "4.145.2", By: "alice@example.com", Output: "Installed code-server 4.145.2"}
		}
		reply(w, e)
	})
	mux.HandleFunc("POST /api/devices/nas1/editor/install", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		installing = 1
		s.requests = append(s.requests, r.Method+" "+r.URL.Path)
		s.mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
		reply(w, api.EditorInstall{Running: true, Version: "4.145.2", By: "alice@example.com"})
	})
	mux.HandleFunc("POST /api/devices/nas1/editor/start", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.requests = append(s.requests, r.Method+" "+r.URL.Path)
		s.mu.Unlock()
		reply(w, api.EditorOpen{URL: "https://bield.example.ts.net:4710"})
	})
	mux.HandleFunc("POST /api/devices/nas1/editor/stop", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.requests = append(s.requests, r.Method+" "+r.URL.Path)
		s.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("DELETE /api/devices/nas1/editor", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.requests = append(s.requests, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		s.mu.Unlock()
		reply(w, api.EditorRun{OK: true, Output: "Removed code-server"})
	})
	s.Server = httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

func (s *stub) run(t *testing.T, stdin string, args ...string) result {
	t.Helper()
	var stdout, stderr syncBuffer
	e := cli.Env{
		Stdin: strings.NewReader(stdin), Stdout: &stdout, Stderr: &stderr, Version: "9.9.9",
		Getenv: func(k string) string { return map[string]string{"BIELD_URL": s.URL}[k] },
	}
	code := cli.Run(t.Context(), e, args)
	return result{stdout.String(), stderr.String(), code}
}

func TestDocker(t *testing.T) {
	t.Parallel()
	s := newStub(t)

	r := s.run(t, "", "docker", "ps")
	r.want(t, 0, "NAS     web", "")
	if strings.Contains(r.stdout, "old") {
		t.Errorf("docker ps = %q, want only running containers", r.stdout)
	}
	s.run(t, "", "docker", "ps", "-a").want(t, 0, "old", "")
	// A device with no Docker is left out when none is named.
	if r := s.run(t, "", "docker", "ps", "--json"); !strings.Contains(r.stdout, `"deviceName": "NAS"`) || strings.Contains(r.stdout, "Pi") {
		t.Errorf("docker ps --json = %q", r.stdout)
	}

	// Stopping and restarting need --yes and do nothing without it. Starting doesn't.
	s.run(t, "", "docker", "restart", "nas", "web").want(t, cli.ExitUsage, "", "add --yes")
	s.run(t, "", "docker", "stop", "nas", "web").want(t, cli.ExitUsage, "", "add --yes")
	if got := s.saw(); len(got) != 0 {
		t.Fatalf("requests before --yes = %q, want none", got)
	}
	s.run(t, "", "docker", "restart", "nas", "web", "--yes").want(t, 0, "Restarted web on NAS", "")
	s.run(t, "", "docker", "start", "nas", "aaaab").want(t, 0, "Started web on NAS", "")
	s.run(t, "", "docker", "start", "nas", "nope").want(t, cli.ExitNotFound, "", `no container is called "nope"`)
	got := s.saw()
	want := []string{
		"POST /api/devices/nas1/docker/containers/aaaabbbbcccc/restart ua=bield-cli/9.9.9 csrf=1",
		"POST /api/devices/nas1/docker/containers/aaaabbbbcccc/start ua=bield-cli/9.9.9 csrf=1",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("requests = %q, want %q", got, want)
	}

	// Output lines go to stdout and error lines to stderr, like docker logs.
	r = s.run(t, "", "docker", "logs", "nas", "web", "-n", "50", "--since", "10m", "-t")
	r.want(t, 0, "2026-11-07T10:00:00Z hello", "2026-11-07T10:00:01Z oops")
	if strings.Contains(r.stdout, "oops") {
		t.Errorf("docker logs put error output on stdout: %q", r.stdout)
	}
	if last := s.saw()[len(s.saw())-1]; last != "GET logs?follow=0&since=10m&tail=50" {
		t.Errorf("logs request = %q", last)
	}
	r = s.run(t, "", "docker", "logs", "nas", "web", "--json", "-f")
	if lines := strings.Split(strings.TrimSpace(r.stdout), "\n"); len(lines) != 2 || !strings.Contains(lines[1], `"m":"oops"`) {
		t.Errorf("docker logs --json = %q, want a line of JSON for each log line", r.stdout)
	}
	if last := s.saw()[len(s.saw())-1]; last != "GET logs?tail=100" {
		t.Errorf("following logs request = %q, want the default tail of 100 and follow on", last)
	}
}

// It changes the working directory, which a parallel test can't.
func TestFiles(t *testing.T) {
	s := newStub(t)
	dir := t.TempDir()
	t.Chdir(dir)

	r := s.run(t, "", "files", "ls", "nas", "/srv")
	r.want(t, 0, "NAS:/srv", "")
	// Folders first, then by name, and a link shows where it goes.
	for _, want := range []string{"data/", "b.txt", "link -> b.txt"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("files ls = %q, want %q", r.stdout, want)
		}
	}
	if strings.Index(r.stdout, "data/") > strings.Index(r.stdout, "b.txt") {
		t.Errorf("files ls = %q, want folders first", r.stdout)
	}
	s.run(t, "", "files", "cat", "nas", "/etc/hosts").want(t, 0, "contents of /etc/hosts\n", "")

	// A download won't replace a file unless told to.
	s.run(t, "", "files", "get", "nas", "/srv/b.txt").want(t, 0, "Saved b.txt", "")
	if b, err := os.ReadFile(filepath.Join(dir, "b.txt")); err != nil || string(b) != "contents of /srv/b.txt\n" { //nolint:gosec // G304: the test's own temporary folder.
		t.Errorf("downloaded file = %q, %v", b, err)
	}
	s.run(t, "", "files", "get", "nas", "/srv/b.txt").want(t, cli.ExitFailed, "", "b.txt is already there; say --overwrite")
	s.run(t, "", "files", "get", "nas", "/srv/b.txt", "--overwrite").want(t, 0, "Saved b.txt", "")

	if err := os.WriteFile("up.txt", []byte("upload me"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.run(t, "", "files", "put", "nas", "up.txt", "/srv").want(t, 0, "Uploaded up.txt (9 B) to NAS:/srv/up.txt", "")
	s.run(t, "from stdin", "files", "put", "nas", "-", "/srv", "--name", "in.txt", "--rename").want(t, 0, "Uploaded in.txt", "")
	s.run(t, "", "files", "put", "nas", "up.txt", "/srv", "--overwrite", "--rename").want(t, cli.ExitUsage, "", "can't both be given")
	s.run(t, "", "files", "put", "nas", dir).want(t, cli.ExitFailed, "", "is a folder")
	if string(s.uploaded) != "from stdin" {
		t.Errorf("uploaded = %q, want the last upload's text", s.uploaded)
	}

	// Writing replaces a file, so it needs --yes, and sends its length.
	s.run(t, "new text\n", "files", "write", "nas", "/etc/motd").want(t, cli.ExitUsage, "", "add --yes")
	s.run(t, "new text\n", "files", "write", "nas", "/etc/motd", "--yes", "--create").want(t, 0, "Wrote /etc/motd (9 B)", "")
	if string(s.written) != "new text\n" {
		t.Errorf("written = %q", s.written)
	}
	saw := strings.Join(s.saw(), "\n")
	for _, want := range []string{
		"PUT upload?conflict=rename&dir=%2Fsrv&name=in.txt",
		"PUT upload?dir=%2Fsrv&name=up.txt",
		"PUT write?create=1&path=%2Fetc%2Fmotd length=9",
	} {
		if !strings.Contains(saw, want) {
			t.Errorf("requests = %q, want %q among them", saw, want)
		}
	}
}

func TestOldBield(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/health" {
			_, _ = io.WriteString(w, `{"status":"ok","version":"v0.1.0"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":"not found"}`)
	}))
	t.Cleanup(srv.Close)
	s := &stub{Server: srv}
	s.run(t, "", "devices").want(t, cli.ExitFailed, "", "this Bield (v0.1.0) is older than this bield command")
}

func TestEditor(t *testing.T) {
	t.Parallel()
	s := newStub(t)
	s.run(t, "", "editor", "nas").want(t, 0, "not installed", "")
	s.run(t, "", "editor", "install", "nas").want(t, 0, "Installed VS Code (code-server 4.145.2) on NAS", "downloads about 230 MB")
	r := s.run(t, "", "editor", "nas")
	r.want(t, 0, "https://bield.example.ts.net:4710", "")
	r.want(t, 0, "Open by", "")
	s.run(t, "", "editor", "open", "nas", "/srv/my app").want(t, 0, "https://bield.example.ts.net:4710?folder=%2Fsrv%2Fmy+app", "")

	// Stopping and removing need --yes.
	s.run(t, "", "editor", "stop", "nas").want(t, cli.ExitUsage, "", "add --yes")
	s.run(t, "", "editor", "remove", "nas").want(t, cli.ExitUsage, "", "add --yes")
	s.run(t, "", "editor", "stop", "nas", "--yes").want(t, 0, "Stopped VS Code on NAS", "")
	s.run(t, "", "editor", "remove", "nas", "--keep-data", "--yes").want(t, 0, "Removed code-server", "")
	want := []string{
		"POST /api/devices/nas1/editor/install",
		"POST /api/devices/nas1/editor/start",
		"POST /api/devices/nas1/editor/stop",
		"DELETE /api/devices/nas1/editor?keep=data",
	}
	if got := s.saw(); !slices.Equal(got, want) {
		t.Errorf("requests = %q, want %q", got, want)
	}
}

func TestControl(t *testing.T) {
	t.Parallel()
	s := newStub(t)

	s.run(t, "", "services", "stop", "nas", "nginx").want(t, cli.ExitUsage, "", "services stop interrupts a running service; add --yes")
	s.run(t, "", "processes", "stop", "nas", "4242").want(t, cli.ExitUsage, "", "add --yes")
	if got := s.saw(); len(got) != 0 {
		t.Fatalf("requests before --yes = %q, want none", got)
	}
	s.run(t, "", "services", "stop", "nas", "nginx", "--yes").want(t, 0, "Stopped nginx.service on NAS", "")
	s.run(t, "", "services", "restart", "nas", "syncthing", "--user", "bob", "--yes").want(t, 0, "Restarted syncthing.service on NAS", "")
	s.run(t, "", "services", "restart", "nas", "tailscaled", "--allow-protected", "--yes").want(t, 0, "Restarted tailscaled.service on NAS", "")
	s.run(t, "", "processes", "stop", "nas", "4242", "--yes").want(t, 0, "Sent SIGTERM to node (PID 4242) on NAS", "")
	s.run(t, "", "processes", "stop", "nas", "4242", "--force", "--yes").want(t, 0, "Sent SIGKILL to node (PID 4242) on NAS", "")
	s.run(t, "", "processes", "stop", "nas", "x", "--yes").want(t, cli.ExitUsage, "", "a PID is a number")
	s.run(t, "", "docker", "stop", "nas", "web", "--allow-protected", "--yes").want(t, 0, "Stopped web on NAS", "")
	want := []string{
		`POST /api/devices/nas1/services/stop {"unit":"nginx"}`,
		`POST /api/devices/nas1/services/restart {"unit":"syncthing","user":"bob"}`,
		`POST /api/devices/nas1/services/restart {"unit":"tailscaled","allowProtected":true}`,
		`POST /api/devices/nas1/processes/4242/stop {}`,
		`POST /api/devices/nas1/processes/4242/stop {"force":true}`,
		"POST /api/devices/nas1/docker/containers/aaaabbbbcccc/stop ua=bield-cli/9.9.9 csrf=1",
	}
	if got := s.saw(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("requests = %q, want %q", got, want)
	}
}

func TestDevices_whatAMachineReports(t *testing.T) {
	t.Parallel()
	s := newStub(t)
	r := s.run(t, "", "devices", "show", "nas")
	r.want(t, 0, "Disk /mnt/backup", "")
	r.want(t, 0, "(61%)", "")
	r.want(t, 0, "Disk I/O sda", "")
	r.want(t, 0, "2.0 MiB/s read, 512 B/s written", "")
	for name, want := range map[string]string{"RAID md0": "degraded, raid1, 1 of 2 drives working · sdb1 failed", "RAID md1": "inactive, 1 drive, but it didn't start", "RAID md2": "failed drive, raid5, 3 of 3 drives working · sdd failed", "ZFS pool tank": "ok",
		"Drive sda": "unreadable, WDC WD40EFRX, 8 unreadable sectors · 34°C", "Drive sdb": "failing, on for 2 years, as of 2d ago"} {
		if !regexp.MustCompile(`(?m)^` + name + ` +` + want + `$`).MatchString(r.stdout) {
			t.Errorf("devices show = %q, want %s: %s", r.stdout, name, want)
		}
	}
	r = s.run(t, "", "devices", "history", "nas")
	if !regexp.MustCompile(`(?m)^Disk /mnt/backup +61% +59% +60% +61%`).MatchString(r.stdout) {
		t.Errorf("devices history = %q, want a row for /mnt/backup", r.stdout)
	}
	if !regexp.MustCompile(`(?m)^Read sda +1.0 KiB/s .*\nWritten sda +0 B/s `).MatchString(r.stdout) {
		t.Errorf("devices history = %q, want what sda read and wrote", r.stdout)
	}
	if !regexp.MustCompile(`(?m)^Temperature nvme0 +38.5 °C .*\nFan nct6798 fan2 +1200 rpm +0 rpm +600 rpm +1200 rpm`).MatchString(r.stdout) {
		t.Errorf("devices history = %q, want nvme0 and the fan", r.stdout)
	}
	if !regexp.MustCompile(`(?m)^Usage NVIDIA A2 +35% `).MatchString(r.stdout) || strings.Contains(r.stdout, "Power NVIDIA A2") {
		t.Errorf("devices history = %q, want the GPU's usage, without its power", r.stdout)
	}
	r = s.run(t, "", "devices", "show", "nas")
	for name, want := range map[string]string{"NVIDIA A2": `35% busy, 4.0 GiB of 16.0? GiB \(25%\), 41.2 W, 60.0 °C`, "AMD GPU": "asleep", "Intel GPU": "-"} {
		if !regexp.MustCompile(`(?m)^GPU ` + name + ` +` + want + `$`).MatchString(r.stdout) {
			t.Errorf("devices show = %q, want %s: %s", r.stdout, name, want)
		}
	}
	r.want(t, 0, "Temperature nvme0  38.5 °C", "")
	// No sensor there says how hot the CPU is, but the kernel does.
	mainTemp := regexp.MustCompile(`(?m)^Temperature +[0-9.]+ °C`)
	if got := mainTemp.FindString(r.stdout); !strings.HasSuffix(got, " 52.5 °C") {
		t.Errorf("devices show = %q, want the main temperature too", r.stdout)
	}
	if pi := s.run(t, "", "devices", "show", "pi"); mainTemp.MatchString(pi.stdout) || !strings.Contains(pi.stdout, "Temperature CPU  48.0 °C") {
		t.Errorf("devices show = %q, want the CPU's temperature once", pi.stdout)
	}
	r.want(t, 0, "Fan nct6798 fan2  1180 rpm", "")
}

func TestDisk(t *testing.T) {
	t.Parallel()
	s := newStub(t)
	r := s.run(t, "", "disk", "nas")
	r.want(t, 0, "95%", "")
	if !strings.Contains(r.stdout, "/srv") || !strings.Contains(r.stdout, "btrfs") {
		t.Errorf("disk = %q, want / and /srv", r.stdout)
	}
	r = s.run(t, "", "disk", "usage", "nas", "/var", "--fresh")
	r.want(t, 0, "lib", "couldn't read 3 folders")
	if !strings.Contains(r.stdout, "(files in /var)") {
		t.Errorf("disk usage = %q, want the files in /var too", r.stdout)
	}
	s.run(t, "", "disk", "usage", "nas").want(t, 0, "lib", "")
	want := []string{"GET disk/usage?fresh=1&path=%2Fvar", "GET disk/usage?path=%2F"}
	if got := s.saw(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("requests = %q, want %q", got, want)
	}
}
