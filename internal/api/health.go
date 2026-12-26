package api

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/manasseh-fikadu/bield/internal/alerts"
	"github.com/manasseh-fikadu/bield/internal/hostmetrics"
)

// driveFresh is how old a drive's answer can be and still say how warm it is.
// Bield asks once an hour.
const driveFresh = 2 * time.Hour

// driveProblem returns what's wrong with a drive in a state, to put after its
// name, and how bad it is, or "" if nothing is.
func driveProblem(s DriveState) (string, alerts.Severity) {
	switch s {
	case DriveStateFailing:
		return "is failing", alerts.Critical
	case DriveStateUnreadable:
		return "has unreadable sectors", alerts.Warning
	case DriveStateWorn:
		return "is worn out", alerts.Warning
	case DriveStateHot:
		return "is too hot or cold", alerts.Warning
	case DriveStateOK, DriveStateUnknown:
	}
	return "", ""
}

// driveDetail says how a drive is in a few words, for DriveHealth.Detail: what's
// wrong first.
func driveDetail(d hostmetrics.DriveHealth, now time.Time) string {
	var is []string
	count := func(v *float64, one, many string) {
		if v == nil || *v < 1 {
			return
		}
		if *v == 1 {
			is = append(is, "1 "+one)
			return
		}
		is = append(is, fmt.Sprintf("%.0f %s", *v, many))
	}
	if d.State() == hostmetrics.DriveFailing {
		if d.Spare != nil && d.SpareMin != nil && *d.Spare < *d.SpareMin {
			is = append(is, fmt.Sprintf("only %.0f%% of its spare space left", *d.Spare))
		} else {
			is = append(is, "fails its own check, so copy what's on it")
		}
	}
	// A sector that can't be read is often in both counts.
	unreadable := d.Pending
	if u := d.Uncorrectable; u != nil && (unreadable == nil || *u > *unreadable) {
		unreadable = u
	}
	count(unreadable, "unreadable sector", "unreadable sectors")
	count(d.Reallocated, "replaced sector", "replaced sectors")
	count(d.MediaErrors, "read error", "read errors")
	if d.Used != nil {
		is = append(is, fmt.Sprintf("%.0f%% of its wear used", *d.Used))
	}
	if d.Temp != nil && !d.Asleep && now.Sub(d.At) < driveFresh {
		is = append(is, fmt.Sprintf("%.0f°C", *d.Temp))
	}
	if d.Hours != nil {
		is = append(is, "on for "+onFor(*d.Hours))
	}
	if d.Asleep {
		is = append(is, "asleep")
	}
	return strings.Join(is, " · ")
}

// onFor words how long a drive has been on, such as "7.5 years".
func onFor(hours float64) string {
	const day, year = 24, 365 * 24
	n, unit := hours, "hour"
	switch {
	case hours >= year:
		n, unit = math.Round(hours/year*10)/10, "year"
	case hours >= 2*day:
		n, unit = math.Round(hours/day), "day"
	}
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%g %ss", n, unit)
}
