package hostmetrics_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/hostmetrics"
)

func TestParseHealth(t *testing.T) {
	t.Parallel()
	now := time.Now()
	drives := func(list string) []hostmetrics.DriveHealth {
		return hostmetrics.ParseHealth([]byte(`{"v":1,"at":10000,"drives":[`+list+`]}`), now)
	}
	got := drives(`{"name":"sdb","at":6400,"passed":true},{"name":"sda","at":99999,"passed":true},{"name":"sda","at":1},{"at":10000},{"name":"sdc","at":-9223372036854775808}`)
	if len(got) != 3 || got[0].Name != "sda" || !got[0].At.Equal(now) || got[1].Name != "sdb" || !got[1].At.Equal(now.Add(-time.Hour)) || got[2].At.After(now) {
		t.Errorf("drives = %+v, want each once, by name, and none from the future", got)
	}
	got = drives(`{"name":"sda","temp":900,"hours":-1,"used":1e9,"spare":101,"spareMin":-3,"warning":256,"mediaErrors":1e300,"reallocated":-1,"pending":1e20,"uncorrectable":1e20}`)
	if d := got[0]; d.Temp != nil || d.Hours != nil || d.Used != nil || d.Spare != nil || d.SpareMin != nil || d.Warning != nil || d.MediaErrors != nil || d.Reallocated != nil || d.Pending != nil || d.Uncorrectable != nil {
		t.Errorf("a drive with numbers out of range = %+v, want none of them", d)
	}
	// An hour and a half has passed since the report, and the drive slept for an hour of it before.
	if got := hostmetrics.ParseHealth([]byte(`{"v":1,"age":5400,"at":10000,"drives":[{"name":"sda","at":6400,"asleep":true}]}`), now); len(got) != 1 || !got[0].At.Equal(now.Add(-150*time.Minute)) {
		t.Errorf("a drive in an old report = %+v, want its answer 2.5 hours old", got)
	}
	if got := hostmetrics.ParseHealth([]byte(`{"v":1,"age":-9,"at":1,"drives":[{"name":"sda","at":1}]}`), now); len(got) != 1 || !got[0].At.Equal(now) {
		t.Errorf("a drive in a report from the future = %+v, want it from now", got)
	}
	var many []string
	for i := range 40 {
		many = append(many, fmt.Sprintf(`{"name":"sd%d"}`, i))
	}
	if got := drives(strings.Join(many, ",")); len(got) != 32 {
		t.Errorf("a report with 40 drives has %d, want 32", len(got))
	}
	for _, report := range []string{"", "null", "{}", "[]", `{"v":2,"drives":[{"name":"sda"}]}`, `{"v":1,"drives":{"name":"sda"}}`, `{"v":1,"drives":[{"name":"sda","temp":"hot"}]}`} {
		if got := hostmetrics.ParseHealth([]byte(report), now); len(got) != 0 {
			t.Errorf("ParseHealth(%q) = %+v, want none", report, got)
		}
	}
}

func TestDriveHealth_State(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		drive string
		want  hostmetrics.DriveState
	}{
		{`"passed":true,"used":99,"reallocated":8,"pending":0,"uncorrectable":0,"warning":0,"mediaErrors":3`, hostmetrics.DriveOK},
		{`"asleep":true`, hostmetrics.DriveUnknown},
		{`"hours":5`, hostmetrics.DriveUnknown},
		{`"asleep":true,"passed":true`, hostmetrics.DriveOK},
		{`"passed":false`, hostmetrics.DriveFailing},
		{`"passed":false,"pending":9`, hostmetrics.DriveFailing},
		{`"passed":true,"pending":1`, hostmetrics.DriveUnreadable},
		{`"uncorrectable":1,"used":100`, hostmetrics.DriveUnreadable},
		{`"passed":true,"used":100`, hostmetrics.DriveWorn},
		// The flags of an NVMe drive: 1 for little spare space, 2 for its
		// temperature, 4 for its reliability.
		{`"passed":false,"warning":2,"used":100`, hostmetrics.DriveHot},
		{`"passed":false,"warning":3`, hostmetrics.DriveFailing},
		{`"passed":false,"warning":4`, hostmetrics.DriveFailing},
	} {
		got := hostmetrics.ParseHealth([]byte(`{"v":1,"drives":[{"name":"sda",`+tt.drive+`}]}`), time.Now())
		if len(got) != 1 || got[0].State() != tt.want {
			t.Errorf("a drive with %s = %+v, want it %s", tt.drive, got, tt.want)
		}
	}
}

func TestCollector_health(t *testing.T) {
	t.Parallel()
	for _, age := range []time.Duration{0, 20 * time.Hour, 30 * 24 * time.Hour, -time.Hour} {
		sys := newFake()
		// collect starts there, on the clock of a synctest bubble.
		at := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC).Add(-age).Unix()
		report, err := json.Marshal(map[string]any{"v": 1, "at": at, "drives": []any{map[string]any{"name": "sda", "at": at, "passed": true}}})
		if err != nil {
			t.Fatal(err)
		}
		sys.change(map[string]string{"var/lib/bield-smart/report.json": string(report)})
		s := collect(t, sys, 1, nil)[0].Sample
		if len(s.Health) != 1 || (s.At.Sub(s.Health[0].At)-max(0, age)).Abs() > time.Minute {
			t.Errorf("drives of a report that's %s old = %+v at %s", age, s.Health, s.At)
		}
	}
	if got := collect(t, newFake(), 1, nil)[0].Sample.Health; len(got) != 0 {
		t.Errorf("drives of a machine without a report = %+v", got)
	}
}
