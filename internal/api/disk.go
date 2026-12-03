package api

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/manasseh-fikadu/bield/internal/disk"
)

const (
	// diskTimeout is how long Bield waits for df.
	diskTimeout = 20 * time.Second
	// scanTimeout is how long Bield waits for du, which stops itself
	// sooner, at disk.ScanLimit.
	scanTimeout = (disk.ScanLimit + 15) * time.Second
	// scanKept is how long Bield answers with a scan it has, unless asked
	// for a new one.
	scanKept = 5 * time.Minute
)

// diskScans are the scans of folders that Bield keeps, by device and path,
// and the ones under way, so that two people asking at once start one du.
type diskScans struct {
	group singleflight.Group
	mu    sync.Mutex
	kept  map[string]disk.Folder
}

func (s *diskScans) get(key string, now time.Time) (disk.Folder, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.kept[key]
	return f, ok && now.Sub(f.At) < scanKept
}

func (s *diskScans) put(key string, f disk.Folder) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.kept == nil {
		s.kept = map[string]disk.Folder{}
	}
	for k, old := range s.kept {
		if time.Since(old.At) > scanKept {
			delete(s.kept, k)
		}
	}
	s.kept[key] = f
}

// deviceDisk answers GET /api/devices/{id}/disk with the device's file
// systems, from df over SSH.
func (h *handler) deviceDisk(w http.ResponseWriter, r *http.Request) {
	d, _, ok := h.device(r)
	if !ok {
		h.notFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), diskTimeout)
	defer cancel()
	fss, err := disk.FileSystems(ctx, h.opts.SSH, d.ID)
	if err != nil {
		if callerOf(r).level < admins && r.Context().Err() == nil {
			// How Bield reaches the machine is for admins, as Device.SSH is.
			h.writeJSON(w, r, http.StatusConflict, ErrorBody{Error: "Bield can't read this machine's disks"})
			return
		}
		if errors.Is(err, disk.ErrNoDF) {
			h.writeJSON(w, r, http.StatusBadGateway, ErrorBody{Error: err.Error()})
			return
		}
		h.sshError(w, r, err)
		return
	}
	out := DiskOverview{FileSystems: make([]DiskFileSystem, len(fss)), FetchedAt: time.Now()}
	for i, f := range fss {
		out.FileSystems[i] = DiskFileSystem{
			Mount: f.Mount, Device: f.Device, Type: f.Type, Size: f.Size, Used: f.Used, Free: f.Free,
			Inodes: f.Inodes, InodesUsed: f.InodesUsed,
		}
	}
	h.writeJSON(w, r, http.StatusOK, out)
}

// diskUsage answers GET /api/devices/{id}/disk/usage?path= with the
// folders in a folder by size, from du over SSH. ?fresh=1 scans again
// instead of answering with a scan Bield kept.
func (h *handler) diskUsage(w http.ResponseWriter, r *http.Request) {
	d, _, ok := h.device(r)
	if !ok {
		h.notFound(w, r)
		return
	}
	dir := r.URL.Query().Get("path")
	if dir == "" {
		dir = "/"
	}
	if strings.HasPrefix(dir, "/") {
		dir = path.Clean(dir)
	}
	key := d.ID + "\x00" + dir
	f, ok := h.diskScans.get(key, time.Now())
	if !ok || r.URL.Query().Get("fresh") == "1" {
		// The scan goes on if the admin leaves, so the next look has it.
		v, err, _ := h.diskScans.group.Do(key, func() (any, error) {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), scanTimeout)
			defer cancel()
			f, err := disk.Scan(ctx, h.opts.SSH, d.ID, dir)
			if err == nil {
				h.diskScans.put(key, f)
			}
			return f, err
		})
		switch {
		case errors.Is(err, disk.ErrNotFolder):
			h.writeJSON(w, r, http.StatusNotFound, ErrorBody{Error: dir + ": " + err.Error()})
			return
		case h.sshError(w, r, err):
			return
		}
		f, _ = v.(disk.Folder)
	}
	out := DiskFolder{
		Path: f.Path, Size: f.Size, Files: f.Files, Folders: make([]DiskEntry, len(f.Folders)),
		Unreadable: f.Unreadable, Partial: f.Partial, Sudo: f.Sudo, ScannedAt: f.At, Took: f.Took.Milliseconds(),
	}
	for i, e := range f.Folders {
		out.Folders[i] = DiskEntry{Name: e.Name, Size: e.Size}
	}
	h.writeJSON(w, r, http.StatusOK, out)
}
