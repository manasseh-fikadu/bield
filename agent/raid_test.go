// SPDX-License-Identifier: MIT

//go:build !windows

package agent_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/manasseh-fikadu/bield/internal/hostmetrics"
)

type raidReport struct {
	MDStat []string
	ZFS    []struct{ Name, State string }
}

const printRAID = `linux_raid "$1"; printf '{"mdstat":%s,"zfs":%s}' "$mdstat" "$zfs"`

// The hub finds the same arrays in what agent.sh sends as in the kernel's own list.
func TestLinuxRAID(t *testing.T) {
	t.Parallel()
	mdstat, err := os.ReadFile(filepath.Join("..", "internal", "hostmetrics", "testdata", "mdstat"))
	if err != nil {
		t.Fatal(err)
	}
	proc := t.TempDir()
	writeFile(t, filepath.Join(proc, "mdstat"), string(mdstat))
	for name, state := range map[string]string{"tank": "ONLINE", "old pool": "DEGRADED"} {
		writeFile(t, filepath.Join(proc, "spl", "kstat", "zfs", name, "state"), state+"\n")
	}
	var got raidReport
	runAgentFunc(t, nil, &got, printRAID, proc)
	want := hostmetrics.MDArrays(strings.Split(string(mdstat), "\n"))
	if arrays := hostmetrics.MDArrays(got.MDStat); len(want) == 0 || !reflect.DeepEqual(arrays, want) {
		t.Errorf("arrays = %+v, want %+v", arrays, want)
	}
	if want := []struct{ Name, State string }{{"old pool", "DEGRADED"}, {"tank", "ONLINE"}}; !reflect.DeepEqual(got.ZFS, want) {
		t.Errorf("pools = %v, want %v", got.ZFS, want)
	}

	got = raidReport{}
	runAgentFunc(t, nil, &got, printRAID, t.TempDir())
	if got.MDStat == nil || len(got.MDStat) != 0 || got.ZFS == nil || len(got.ZFS) != 0 {
		t.Errorf("without RAID and ZFS = %#v, want empty lists", got)
	}
}
