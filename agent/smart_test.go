// SPDX-License-Identifier: MIT

//go:build !windows

package agent_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/agent"
	"github.com/manasseh-fikadu/bield/internal/hostmetrics"
)

func TestInstallSMART(t *testing.T) {
	t.Parallel()
	script := agent.InstallSMART()
	checkSyntax(t, script)
	job, err := os.ReadFile("smart.sh")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(script, "__SMART_SCRIPT__") || strings.Count(script, "\nBIELD_SMART_EOF\n") != 1 || !strings.Contains(script, string(job)+"BIELD_SMART_EOF\n") {
		t.Error("the installer doesn't have smart.sh in it")
	}
}

// What smartctl --json=g prints, without the lines that say nothing about the
// drive's health.
const (
	hardDisk = `json = {};
json.model_name = "WDC WD40EFRX-68N32N0";
json.serial_number = "MADE-UP";
json.smart_status = {};
json.smart_status.passed = true;
json.ata_smart_attributes.table[0].id = 5;
json.ata_smart_attributes.table[0].name = "Reallocated_Sector_Ct";
json.ata_smart_attributes.table[0].value = 200;
json.ata_smart_attributes.table[0].raw.value = 3;
json.ata_smart_attributes.table[0].raw.string = "3";
json.ata_smart_attributes.table[1].id = 194;
json.ata_smart_attributes.table[1].name = "Temperature_Celsius";
json.ata_smart_attributes.table[1].raw.string = "34 (Min/Max 14/43)";
json.ata_smart_attributes.table[2].id = 197;
json.ata_smart_attributes.table[2].name = "Current_Pending_Sector";
json.ata_smart_attributes.table[2].raw.string = "8 (0 1)";
json.ata_smart_attributes.table[3].id = 198;
json.ata_smart_attributes.table[3].name = "Offline_Uncorrectable";
json.ata_smart_attributes.table[3].raw.string = "0";
json.power_on_time.hours = 65830;
json.temperature.current = 34;
`
	// Its 197 isn't a count of sectors, and it says how worn it is in 202 only.
	sataSSD = `json.model_name = "CT500MX500SSD1 {A} \"B\"";
json.smart_status.passed = true;
json.ata_smart_attributes.table[0].id = 197;
json.ata_smart_attributes.table[0].name = "Current_Pending_ECC_Cnt";
json.ata_smart_attributes.table[0].value = 100;
json.ata_smart_attributes.table[0].raw.string = "1";
json.ata_smart_attributes.table[1].id = 202;
json.ata_smart_attributes.table[1].name = "Percent_Lifetime_Remain";
json.ata_smart_attributes.table[1].value = 88;
json.ata_smart_attributes.table[1].raw.string = "12";
`
	nvme = `json.model_name = "Samsung SSD 980 500GB";
json.smart_status.passed = false;
json.nvme_smart_health_information_log.critical_warning = 1;
json.nvme_smart_health_information_log.temperature = 39;
json.nvme_smart_health_information_log.available_spare = 4;
json.nvme_smart_health_information_log.available_spare_threshold = 10;
json.nvme_smart_health_information_log.percentage_used = 103;
json.nvme_smart_health_information_log.media_errors = 2;
json.temperature.current = 39;
json.power_on_time.hours = 7920;
`
	sasDisk = `json.scsi_model_name = "SEAGATE ST4000NM0023";
json.smart_status.passed = true;
json.scsi_grown_defect_list = 56;
json.temperature.current = 34;
json.power_on_time.hours = 43549;
json.power_on_time.minutes = 33;
`
	virtual = `json.model_name = "QEMU HARDDISK";
json.smart_support.available = false;
`
)

// smartJob is a machine for smart.sh to run on.
type smartJob struct {
	t              *testing.T
	sys, says, out string
}

// newSMARTJob makes one with the drives that are named, and those that smartctl
// says something about.
func newSMARTJob(t *testing.T, names ...string) *smartJob {
	t.Helper()
	requireShell(t)
	if _, err := exec.LookPath("timeout"); err != nil {
		t.Skip("smart.sh is for Linux, and needs timeout")
	}
	dir := t.TempDir()
	j := &smartJob{t: t, sys: filepath.Join(dir, "sys"), says: filepath.Join(dir, "says"), out: filepath.Join(dir, "report.json")}
	for _, name := range names {
		name, vendor, _ := strings.Cut(name, " ")
		writeFile(t, filepath.Join(j.sys, "block", name, "device", "vendor"), vendor+"\n")
	}
	// It ends with 4 when the drive doesn't answer every question, and the rest still counts.
	writeExec(t, filepath.Join(dir, "smartctl"), `#!/bin/bash
f=`+j.says+`/${!#}; echo "$*" >> "`+j.says+`/args"
[ -e "$f.asleep" ] && exit 255
[ -e "$f" ] || exit 2
cat "$f"; exit 4
`)
	writeFile(t, filepath.Join(j.says, "args"), "")
	return j
}

func (j *smartJob) say(name, text string) {
	j.t.Helper()
	writeFile(j.t, filepath.Join(j.says, "dev", name), text)
}

// run runs smart.sh, and returns the drives in its report.
func (j *smartJob) run() []map[string]any {
	j.t.Helper()
	cmd := exec.CommandContext(j.t.Context(), "bash", "smart.sh", j.out, j.sys) //nolint:gosec // G204: a file of this package.
	cmd.Env = append(os.Environ(), "PATH="+filepath.Dir(j.says)+":"+os.Getenv("PATH"))
	if out, err := cmd.CombinedOutput(); err != nil || len(out) != 0 {
		j.t.Fatalf("smart.sh: %v, %s", err, out)
	}
	raw, err := os.ReadFile(j.out)
	if err != nil {
		j.t.Fatal(err)
	}
	var report struct {
		V      int
		At     int64
		Drives []map[string]any
	}
	if err := json.Unmarshal(raw, &report); err != nil || report.V != 1 || time.Since(time.Unix(report.At, 0)).Abs() > time.Minute {
		j.t.Fatalf("report = %s, %v", raw, err)
	}
	if strings.Contains(string(raw), "MADE-UP") {
		j.t.Errorf("report = %s, want it without serial numbers", raw)
	}
	for _, d := range report.Drives {
		if at, ok := d["at"].(float64); !ok || time.Since(time.Unix(int64(at), 0)).Abs() > time.Minute {
			j.t.Errorf("%v isn't from now", d)
		}
	}
	return report.Drives
}

func TestSMART(t *testing.T) {
	t.Parallel()
	j := newSMARTJob(t, "sda ATA", "sdb ATA", "sdc SEAGATE", "sdd QEMU", "sde", "nvme0n1", "nvme1c1n1", "sr0", "loop0", "dm-0")
	for name, says := range map[string]string{
		"sda": hardDisk, "sdb": sataSSD, "sdc": sasDisk, "sdd": virtual, "nvme0n1": nvme, "nvme1c1n1": nvme, "sr0": hardDisk, "loop0": hardDisk,
	} {
		j.say(name, says)
	}
	got := j.run()
	for _, d := range got {
		delete(d, "at")
	}
	want := []map[string]any{
		{
			"name": "nvme0n1", "model": "Samsung SSD 980 500GB", "passed": false, "temp": 39., "hours": 7920., "used": 103.,
			"spare": 4., "spareMin": 10., "warning": 1., "mediaErrors": 2.,
		},
		{"name": "sda", "model": "WDC WD40EFRX-68N32N0", "passed": true, "temp": 34., "hours": 65830., "reallocated": 3., "pending": 8., "uncorrectable": 0.},
		{"name": "sdb", "model": `CT500MX500SSD1 A "B"`, "passed": true, "used": 12.},
		{"name": "sdc", "model": "SEAGATE ST4000NM0023", "passed": true, "temp": 34., "hours": 43549., "reallocated": 56.},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("drives = %v,\nwant %v", got, want)
	}

	args, err := os.ReadFile(filepath.Join(j.says, "args"))
	if err != nil {
		t.Fatal(err)
	}
	// To find out what kind a SATA drive is, smartctl would ask it, and wake it.
	for line := range strings.SplitSeq(strings.TrimSpace(string(args)), "\n") {
		if sata := strings.HasSuffix(line, "/sda") || strings.HasSuffix(line, "/sdb"); strings.HasPrefix(line, "-d sat ") != sata || !strings.Contains(line, " -n standby,255 ") && !strings.HasPrefix(line, "--json=g -n standby,255 ") {
			t.Errorf("smartctl %s: want it not to wake the drive", line)
		}
	}
}

// A drive that sleeps keeps what it said last.
func TestSMART_asleep(t *testing.T) {
	t.Parallel()
	j := newSMARTJob(t, "sda ATA", "sdb ATA")
	j.say("sda", hardDisk)
	j.say("sdb.asleep", "")
	unknown := func(d map[string]any) bool { return len(d) == 3 && d["name"] == "sdb" && d["asleep"] == true }
	first := j.run()
	if len(first) != 2 || first[0]["asleep"] != nil || !unknown(first[1]) {
		t.Fatalf("drives = %v, want sda, and sdb asleep", first)
	}
	j.say("sda.asleep", "")
	first[0]["asleep"] = true
	for range 2 {
		if got := j.run(); len(got) != 2 || !reflect.DeepEqual(got[0], first[0]) || !unknown(got[1]) {
			t.Fatalf("drives = %v, want what sda said before, and that it's asleep", got)
		}
	}
	if err := os.Remove(filepath.Join(j.says, "dev", "sda.asleep")); err != nil {
		t.Fatal(err)
	}
	if got := j.run(); len(got) != 2 || got[0]["asleep"] != nil {
		t.Errorf("drives = %v, want sda awake", got)
	}
}

// The agent sends the report as it is, and the hub reads it.
func TestLinuxSMART(t *testing.T) {
	t.Parallel()
	const send = `linux_smart "$1"; printf '%s' "$smart"`
	j := newSMARTJob(t, "sda ATA")
	j.say("sda", hardDisk)
	j.run()
	raw, err := os.ReadFile(j.out)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	report := filepath.Join(root, "var", "lib", "bield-smart", "report.json")
	writeFile(t, report, string(raw))
	var got json.RawMessage
	runAgentFunc(t, nil, &got, send, root)
	now := time.Now()
	if d := hostmetrics.ParseHealth(got, now); len(d) != 1 || d[0].Name != "sda" || d[0].State() != hostmetrics.DriveUnreadable || now.Sub(d[0].At) > time.Minute {
		t.Errorf("the hub reads %+v in %s", d, got)
	}

	at := func(ago time.Duration, drives string) string {
		return fmt.Sprintf(`{"v":1,"at":%d,"drives":[%s]}`, now.Add(-ago).Unix(), drives) + "\n"
	}
	const drive = `{"name":"sda","at":1,"passed":false}`
	for _, tt := range []struct {
		name, report string
		sent         bool
		age          time.Duration
	}{
		{"without drives", at(0, ""), true, 0},
		{"from this morning", at(5*time.Hour, drive), true, 5 * time.Hour},
		{"from last month", at(30*24*time.Hour, drive), true, 30 * 24 * time.Hour},
		{"from tomorrow, by a clock that was wrong", at(-24*time.Hour, drive), true, 0},
		{"cut short", strings.TrimSuffix(at(0, `{"name":"sda"`), "]}\n"), false, 0},
		{"too long", at(0, strings.Repeat(" ", 20_000)), false, 0},
		{"empty", "", false, 0},
		{"of something else", "[]\n", false, 0},
	} {
		writeFile(t, report, tt.report)
		got = nil
		runAgentFunc(t, nil, &got, send, root)
		if !tt.sent {
			if string(got) != "null" {
				t.Errorf("a report %s: sent %.80s, want null", tt.name, got)
			}
			continue
		}
		var sent struct {
			Age    int64
			Drives json.RawMessage
		}
		if err := json.Unmarshal(got, &sent); err != nil || (time.Duration(sent.Age)*time.Second-tt.age).Abs() > time.Minute || !strings.Contains(tt.report, string(sent.Drives)) {
			t.Errorf("a report %s: sent %s, want it with its age", tt.name, got)
		}
	}
	runAgentFunc(t, nil, &got, send, t.TempDir())
	if string(got) != "null" {
		t.Errorf("without a report: sent %s, want null", got)
	}
}
