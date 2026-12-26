package hostmetrics

import (
	"cmp"
	"context"
	"os"
	"os/exec"

	"golang.org/x/sys/unix"
)

// Local is the machine whose /proc, /sys and /etc are under root. Root is "/"
// unless Bield runs in a container that has the host's /proc and /sys mounted
// elsewhere. Disk usage is always that of the file systems Bield sees itself:
// in a container, the one under the container's own files, and its volumes.
func Local(root string) System {
	return System{FS: os.DirFS(root), Statfs: statfs, NvidiaSMI: nvidiaSMIOutput}
}

func nvidiaSMIOutput(ctx context.Context) (string, error) {
	bin, err := exec.LookPath("nvidia-smi")
	if err != nil {
		bin = "/usr/lib/wsl/lib/nvidia-smi"
	}
	out, err := exec.CommandContext(ctx, bin, NvidiaQuery...).Output() //nolint:gosec // G204: nvidia-smi, with fixed arguments.
	return string(out), err
}

func statfs(path string) (used, avail uint64, err error) {
	// A container's /etc/hosts is a file mounted from a disk of the host.
	if info, err := os.Stat(path); err != nil {
		return 0, 0, err
	} else if !info.IsDir() {
		return 0, 0, unix.ENOTDIR
	}
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, 0, err
	}
	// As in df, the counts are in fragments, and Bavail leaves out the blocks
	// reserved for root, which Bfree counts as free.
	size := cmp.Or(uint64(st.Frsize), uint64(st.Bsize)) //nolint:gosec // G115: block sizes are positive.
	return (st.Blocks - min(st.Bfree, st.Blocks)) * size, st.Bavail * size, nil
}
