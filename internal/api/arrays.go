package api

import (
	"fmt"
	"strings"

	"github.com/manasseh-fikadu/bield/internal/alerts"
	"github.com/manasseh-fikadu/bield/internal/hostmetrics"
)

// arrayLabel names a RAID array or a ZFS pool, such as "RAID md0".
func arrayLabel(a DiskArray) string {
	if a.Level == hostmetrics.LevelZFS {
		return "ZFS pool " + a.Name
	}
	return "RAID " + a.Name
}

// arrayProblem returns what's wrong with a, to put after its name, and how bad
// it is, or "" if nothing is. A drive that failed is a problem even if a spare
// took over, since the next one that fails may find no spare.
func arrayProblem(a DiskArray) (string, alerts.Severity) {
	switch {
	case a.State == DiskArrayStateFailed:
		return "failed", alerts.Critical
	case a.State == DiskArrayStateInactive:
		return "isn't running", alerts.Critical
	case a.State == DiskArrayStateDegraded:
		return "degraded", alerts.Warning
	case len(a.Failed) > 0:
		return "has a failed drive", alerts.Warning
	}
	return "", ""
}

// arrayDetail says how a is in a few words, for DiskArray.Detail.
func arrayDetail(a hostmetrics.Array) string {
	if a.Level == hostmetrics.LevelZFS {
		see := ": zpool status " + a.Name + " says which"
		switch {
		case a.State == hostmetrics.ArrayOK:
			return ""
		case a.State == hostmetrics.ArrayDegraded:
			return "A drive is missing or failing" + see
		case a.ZFS == "SUSPENDED":
			return "ZFS stopped using it after errors, which often means it lost its drives"
		}
		return "ZFS can't use it (" + a.ZFS + ")"
	}
	var is []string
	drives := fmt.Sprintf("%d drives", a.Drives)
	if a.Drives == 1 {
		drives = "1 drive"
	}
	if a.Missing > 0 || len(a.Failed) > 0 {
		drives = fmt.Sprintf("%d of %s working", a.Drives-a.Missing, drives)
	}
	is = append(is, drives)
	if n := len(a.Failed); n > 0 {
		is = append(is, strings.Join(a.Failed, ", ")+" failed")
	}
	switch {
	case a.State == hostmetrics.ArrayInactive:
		return strings.Join(is, " · ") + ", but it didn't start"
	case a.Progress != nil:
		is = append(is, fmt.Sprintf("%s, %.0f%% done", a.Action, *a.Progress))
	case a.Action == hostmetrics.ArrayWaiting:
		is = append(is, "waiting to sync")
	}
	return strings.Join(is, " · ")
}
