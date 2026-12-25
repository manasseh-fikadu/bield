// SPDX-License-Identifier: MIT

//go:build !windows

package agent_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// runDrives runs call as runAgentFunc does, and returns the drives it prints as "name read written"
// lines, by name, in units of size bytes.
func runDrives(t *testing.T, bin map[string]string, size int64, call string, args ...string) string {
	t.Helper()
	var drives []struct {
		Name        string
		Read, Write int64
	}
	runAgentFunc(t, bin, &drives, call, args...)
	var out []string
	for _, d := range drives {
		out = append(out, fmt.Sprintln(d.Name, d.Read/size, d.Write/size))
	}
	slices.Sort(out)
	return strings.Join(out, "")
}

// agent.sh picks the same drives as the hub does on the machine it runs on: it's the same made-up
// machine, and the same answer.
func TestLinuxDrives(t *testing.T) {
	t.Parallel()
	testdata := filepath.Join("..", "internal", "hostmetrics", "testdata")
	want, err := os.ReadFile(filepath.Join(testdata, "drives")) //nolint:gosec // G304: a file of the test's.
	if err != nil {
		t.Fatal(err)
	}
	sys := t.TempDir()
	for _, name := range []string{"nvme0n1", "sda", "sdb", "sr0", "mmcblk0", "mmcblk0boot0", "cciss!c0d0", "sdc"} {
		writeFile(t, filepath.Join(sys, "block", name, "device", "type"), "0\n")
	}
	if got := runDrives(t, nil, 512, `linux_drives "$1" "$2"`, testdata, sys); got != string(want) {
		t.Errorf("drives (name, sectors read and written) =\n%swant\n%s", got, want)
	}
	if got := runDrives(t, nil, 512, `linux_drives "$1" "$2"`, t.TempDir(), sys); got != "" {
		t.Errorf("drives without diskstats =\n%swant none", got)
	}
}

func TestMacDrives(t *testing.T) {
	t.Parallel()
	ioreg := map[string]string{"ioreg": `cat <<'EOF'
+-o NS_01@1  <class IOEmbeddedNVMeBlockDevice, id 0x100000475, registered, matched, active, busy 0 (62 ms), retain 10>
  | {
  |   "Protocol Characteristics" = {"Physical Interconnect"="Apple Fabric","Physical Interconnect Location"="Internal"}
  | }
  |
  +-o IOBlockStorageDriver  <class IOBlockStorageDriver, id 0x100000478, registered, matched, active, busy 0 (62 ms), retain 8>
    | {
    |   "IOClass" = "IOBlockStorageDriver"
    |   "Statistics" = {"Operations (Write)"=81,"Latency Time (Write)"=0,"Bytes (Read)"=5120000000000,"Errors (Write)"=0,"Total Time (Read)"=9,"Bytes (Write)"=3072000000000,"Operations (Read)"=19}
    | }
    |
    +-o APPLE SSD AP0512Z Media  <class IOMedia, id 0x10000047a, registered, matched, active, busy 0 (62 ms), retain 14>
        {
          "BSD Name" = "disk0"
          "Whole" = Yes
        }

+-o AppleDiskImageDevice@0  <class AppleDiskImageDevice, id 0x100000b26, registered, matched, active, busy 0 (3 ms), retain 9>
  | {
  |   "Physical Interconnect Location" = "File"
  |   "Protocol Characteristics" = {"Physical Interconnect"="Virtual Interface","Physical Interconnect Location"="File"}
  | }
  |
  +-o IOBlockStorageDriver  <class IOBlockStorageDriver, id 0x100000b29, registered, matched, active, busy 0 (2 ms), retain 8>
    | {
    |   "Statistics" = {"Bytes (Read)"=700,"Bytes (Write)"=0}
    | }
    |
    +-o Disk Image Media  <class IOMedia, id 0x100000b2b, registered, matched, active, busy 0 (2 ms), retain 12>
        {
          "BSD Name" = "disk6"
        }

+-o IOSCSIPeripheralDeviceType00  <class IOSCSIPeripheralDeviceType00, id 0x100000c01, registered, matched, active, busy 0 (1 ms), retain 9>
  | {
  |   "Protocol Characteristics" = {"Physical Interconnect"="USB","Physical Interconnect Location"="External"}
  | }
  |
  +-o IOBlockStorageDriver  <class IOBlockStorageDriver, id 0x100000c04, registered, matched, active, busy 0 (1 ms), retain 8>
    | {
    |   "Statistics" = {"Bytes (Write)"=2048000,"Bytes (Read)"=1024000}
    | }
    |
    +-o Samsung T7 Media  <class IOMedia, id 0x100000c06, registered, matched, active, busy 0 (1 ms), retain 12>
        {
          "BSD Name" = "disk4"
        }

+-o AppleSDXCBlockStorageDevice  <class AppleSDXCBlockStorageDevice, id 0x100000d01, registered, matched, active, busy 0 (1 ms), retain 9>
  | {
  |   "Protocol Characteristics" = {"Physical Interconnect"="Secure Digital","Physical Interconnect Location"="Internal"}
  | }
  |
  +-o IOBlockStorageDriver  <class IOBlockStorageDriver, id 0x100000d04, registered, matched, active, busy 0 (1 ms), retain 8>
      {
        "Statistics" = {"Bytes (Write)"=0,"Bytes (Read)"=0}
      }

EOF
`}
	if got, want := runDrives(t, ioreg, 1000, "macos_drives"), "disk0 5120000000 3072000000\ndisk4 1024 2048\n"; got != want {
		t.Errorf("drives (name, KB read and written) =\n%swant\n%s", got, want)
	}
	if got := runDrives(t, map[string]string{"ioreg": "exit 1\n"}, 1000, "macos_drives"); got != "" {
		t.Errorf("drives without ioreg =\n%swant none", got)
	}
}
