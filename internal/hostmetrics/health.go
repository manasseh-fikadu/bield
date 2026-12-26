package hostmetrics

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
)

const (
	// smartReport is where agent/smart.sh, which root runs once an hour, writes
	// the health of the machine's drives.
	smartReport = "var/lib/bield-smart/report.json"
	// smartKeep is how old that report can be and still say something about
	// now. The agent goes by the same.
	smartKeep = 24 * time.Hour
	maxHealth = 32

	// nvmeHot is the flag of an NVMe drive's critical warnings that says it's
	// too hot, or too cold. The others say it's failing.
	nvmeHot = 1 << 1
)

// A DriveHealth is what a drive says about its own health (S.M.A.R.T.). A
// field is nil if the drive doesn't say.
type DriveHealth struct {
	// Name is the system's name for the drive, such as sda or nvme0n1.
	Name string
	// Model is its maker and model, such as "Samsung SSD 860 EVO 500GB".
	Model string
	// At is when it said so. Bield doesn't wake a drive that sleeps, and
	// Asleep is whether it did the last time Bield wanted to ask.
	At     time.Time
	Asleep bool
	// Passed is whether the drive passes its own check.
	Passed *bool
	// Temp is in degrees Celsius.
	Temp *float64
	// Hours is how long it has been on.
	Hours *float64
	// Used is how much of the wear it's made for an SSD has had, in percent,
	// which can be over 100. Spare is how much of the spare space an NVMe drive
	// has left, in percent, and SpareMin how much it should have.
	Used, Spare, SpareMin *float64
	// Warning is an NVMe drive's critical warnings, as flags.
	Warning *float64
	// MediaErrors is how often an NVMe drive couldn't read what it had stored.
	MediaErrors *float64
	// Reallocated is how many bad sectors it replaced with spare ones, Pending
	// how many it couldn't read and may replace, and Uncorrectable how many it
	// couldn't read in its own scan.
	Reallocated, Pending, Uncorrectable *float64
}

// DriveState is how healthy a drive is.
type DriveState string

// The states of a drive.
const (
	DriveOK DriveState = "ok"
	// DriveFailing says of itself that it's about to fail.
	DriveFailing DriveState = "failing"
	// DriveUnreadable has sectors it can't read.
	DriveUnreadable DriveState = "unreadable"
	// DriveWorn has had all the wear it's made for.
	DriveWorn DriveState = "worn"
	// DriveHot is hotter, or colder, than it can take.
	DriveHot DriveState = "hot"
	// DriveUnknown didn't say, such as one that has slept since Bield wanted to
	// ask for the first time.
	DriveUnknown DriveState = "unknown"
)

// State returns the worst that's known about the drive.
func (d DriveHealth) State() DriveState {
	over := func(v *float64, least float64) bool { return v != nil && *v >= least }
	warning := 0
	if d.Warning != nil {
		warning = int(*d.Warning)
	}
	switch {
	case warning&^nvmeHot != 0, d.Passed != nil && !*d.Passed && warning == 0:
		return DriveFailing
	case over(d.Pending, 1), over(d.Uncorrectable, 1):
		return DriveUnreadable
	case warning != 0:
		return DriveHot
	case over(d.Used, 100):
		return DriveWorn
	case d.Passed == nil:
		return DriveUnknown
	}
	return DriveOK
}

// health reads the report about the drives of this machine, if there is one.
func (r *reader) health(now time.Time) []DriveHealth {
	text, err := r.read(smartReport)
	if err != nil {
		return nil
	}
	var report struct {
		At int64 `json:"at"`
	}
	if json.Unmarshal([]byte(text), &report) != nil || now.Sub(time.Unix(report.At, 0)) >= smartKeep {
		return nil
	}
	return ParseHealth([]byte(text), now)
}

// ParseHealth returns the drives in a report of agent/smart.sh, by name. The
// machine's clock can be wrong, so the times are as long before now as they are
// before the report.
func ParseHealth(report []byte, now time.Time) []DriveHealth {
	var got struct {
		V      int   `json:"v"`
		At     int64 `json:"at"`
		Drives []struct {
			Name          string   `json:"name"`
			At            int64    `json:"at"`
			Asleep        bool     `json:"asleep"`
			Model         string   `json:"model"`
			Passed        *bool    `json:"passed"`
			Temp          *float64 `json:"temp"`
			Hours         *float64 `json:"hours"`
			Used          *float64 `json:"used"`
			Spare         *float64 `json:"spare"`
			SpareMin      *float64 `json:"spareMin"`
			Warning       *float64 `json:"warning"`
			MediaErrors   *float64 `json:"mediaErrors"`
			Reallocated   *float64 `json:"reallocated"`
			Pending       *float64 `json:"pending"`
			Uncorrectable *float64 `json:"uncorrectable"`
		} `json:"drives"`
	}
	if json.Unmarshal(report, &got) != nil || got.V != 1 {
		return nil
	}
	// upTo keeps a number that a drive can say, and leaves out any other.
	upTo := func(v *float64, most float64) *float64 {
		if v == nil || *v < 0 || *v > most {
			return nil
		}
		return v
	}
	var out []DriveHealth
	for _, d := range got.Drives {
		if d.Name == "" || slices.ContainsFunc(out, func(o DriveHealth) bool { return o.Name == d.Name }) {
			continue
		}
		const count, year = 1 << 48, 365 * 24 * 60 * 60
		age := time.Duration(min(max(0, got.At-d.At), year)) * time.Second
		out = append(out, DriveHealth{
			Name: d.Name, Model: d.Model, At: now.Add(-age), Asleep: d.Asleep, Passed: d.Passed,
			Temp: upTo(d.Temp, 200), Hours: upTo(d.Hours, 1_000_000), Used: upTo(d.Used, 1000),
			Spare: upTo(d.Spare, 100), SpareMin: upTo(d.SpareMin, 100), Warning: upTo(d.Warning, 255),
			MediaErrors: upTo(d.MediaErrors, count), Reallocated: upTo(d.Reallocated, count),
			Pending: upTo(d.Pending, count), Uncorrectable: upTo(d.Uncorrectable, count),
		})
	}
	slices.SortFunc(out, func(a, b DriveHealth) int { return strings.Compare(a.Name, b.Name) })
	return out[:min(len(out), maxHealth)]
}
