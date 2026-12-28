package nodeexporter_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/manasseh-fikadu/bield/internal/hostmetrics"
	"github.com/manasseh-fikadu/bield/internal/nodeexporter"
	"github.com/manasseh-fikadu/bield/internal/tailnet"
)

// linux is part of what node_exporter 1.10 answers on a Linux server.
const linux = `# HELP go_goroutines Number of goroutines that currently exist.
# TYPE go_goroutines gauge
go_goroutines 8
# HELP node_boot_time_seconds Node boot time, in unixtime.
# TYPE node_boot_time_seconds gauge
node_boot_time_seconds 1.7e+09
node_time_seconds 1.7000864e+09
# TYPE node_cpu_seconds_total counter
node_cpu_seconds_total{cpu="0",mode="idle"} 1000
node_cpu_seconds_total{cpu="0",mode="iowait"} 50
node_cpu_seconds_total{cpu="0",mode="user"} 100
node_cpu_seconds_total{cpu="1",mode="idle"} 1000
node_cpu_seconds_total{cpu="1",mode="system"} 100
node_cpu_guest_seconds_total{cpu="0",mode="user"} 99
node_dmi_info{bios_vendor="SeaBIOS",product_name="vServer",system_vendor="Hetzner"} 1
node_filesystem_size_bytes{device="/dev/sda1",device_error="",fstype="ext4",mountpoint="/"} 1000
node_filesystem_free_bytes{device="/dev/sda1",device_error="",fstype="ext4",mountpoint="/"} 500
node_filesystem_avail_bytes{device="/dev/sda1",device_error="",fstype="ext4",mountpoint="/"} 450
node_filesystem_size_bytes{device="/dev/sda1",device_error="",fstype="ext4",mountpoint="/srv/bind"} 1000
node_filesystem_free_bytes{device="/dev/sda1",device_error="",fstype="ext4",mountpoint="/srv/bind"} 500
node_filesystem_avail_bytes{device="/dev/sda1",device_error="",fstype="ext4",mountpoint="/srv/bind"} 450
node_filesystem_size_bytes{device="/dev/sdb1",fstype="xfs",mountpoint="/data"} 2000
node_filesystem_free_bytes{device="/dev/sdb1",fstype="xfs",mountpoint="/data"} 500
node_filesystem_avail_bytes{device="/dev/sdb1",fstype="xfs",mountpoint="/data"} 500
node_filesystem_size_bytes{device="tank",fstype="zfs",mountpoint="/tank"} 1100
node_filesystem_free_bytes{device="tank",fstype="zfs",mountpoint="/tank"} 1000
node_filesystem_avail_bytes{device="tank",fstype="zfs",mountpoint="/tank"} 1000
node_filesystem_size_bytes{device="tank/media",fstype="zfs",mountpoint="/tank/media"} 1300
node_filesystem_free_bytes{device="tank/media",fstype="zfs",mountpoint="/tank/media"} 1000
node_filesystem_avail_bytes{device="tank/media",fstype="zfs",mountpoint="/tank/media"} 1000
node_filesystem_size_bytes{device="tank/media",fstype="zfs",mountpoint="/srv/media"} 1300
node_filesystem_free_bytes{device="tank/media",fstype="zfs",mountpoint="/srv/media"} 1000
node_filesystem_avail_bytes{device="tank/media",fstype="zfs",mountpoint="/srv/media"} 1000
node_filesystem_size_bytes{device="/dev/sr0",fstype="ext4",mountpoint="/media/full"} 10
node_filesystem_free_bytes{device="/dev/sr0",fstype="ext4",mountpoint="/media/full"} 0
node_filesystem_avail_bytes{device="/dev/sr0",fstype="ext4",mountpoint="/media/full"} 0
node_filesystem_readonly{device="/dev/sr0",fstype="ext4",mountpoint="/media/full"} 1
node_filesystem_size_bytes{device="tmpfs",fstype="tmpfs",mountpoint="/run"} 100
node_filesystem_size_bytes{device="nas:/export",fstype="nfs4",mountpoint="/mnt/nas"} 100
node_load1 0.5
node_load15 0.3
node_load5 0.4
node_memory_MemAvailable_bytes 600
node_memory_MemTotal_bytes 1000
node_memory_SwapFree_bytes 75
node_memory_SwapTotal_bytes 100
node_network_receive_bytes_total{device="eth0"} 1000
node_network_receive_bytes_total{device="docker0"} 5000
node_network_receive_bytes_total{device="lo"} 5000
node_network_receive_bytes_total{device="ip_vti0"} 5000
node_network_receive_bytes_total{device="tailscale0"} 5000
node_network_transmit_bytes_total{device="eth0"} 2000
node_network_transmit_bytes_total{device="docker0"} 5000
node_network_transmit_bytes_total{device="lo"} 5000
node_network_transmit_bytes_total{device="tailscale0"} 5000
node_os_info{id="debian",pretty_name="Debian GNU/Linux 13 (trixie)",version="13 (trixie)"} 1
node_uname_info{domainname="(none)",machine="x86_64",nodename="web-1",release="6.12.43+deb13-amd64",sysname="Linux"} 1
`

// mac is part of what node_exporter answers on a Mac.
const mac = `node_boot_time_seconds 1.7e+09
node_cpu_seconds_total{cpu="0",mode="idle"} 10
node_filesystem_size_bytes{device="/dev/disk3s1s1",fstype="apfs",mountpoint="/"} 1000
node_filesystem_free_bytes{device="/dev/disk3s1s1",fstype="apfs",mountpoint="/"} 990
node_filesystem_avail_bytes{device="/dev/disk3s1s1",fstype="apfs",mountpoint="/"} 990
node_filesystem_size_bytes{device="/dev/disk3s5",fstype="apfs",mountpoint="/System/Volumes/Data"} 1000
node_filesystem_free_bytes{device="/dev/disk3s5",fstype="apfs",mountpoint="/System/Volumes/Data"} 400
node_filesystem_avail_bytes{device="/dev/disk3s5",fstype="apfs",mountpoint="/System/Volumes/Data"} 400
node_filesystem_size_bytes{device="/dev/disk3s6",fstype="apfs",mountpoint="/System/Volumes/VM"} 1000
node_filesystem_free_bytes{device="/dev/disk3s6",fstype="apfs",mountpoint="/System/Volumes/VM"} 900
node_filesystem_avail_bytes{device="/dev/disk3s6",fstype="apfs",mountpoint="/System/Volumes/VM"} 900
node_filesystem_size_bytes{device="/dev/disk3s3",fstype="apfs",mountpoint="/Volumes/Recovery"} 1000
node_filesystem_free_bytes{device="/dev/disk3s3",fstype="apfs",mountpoint="/Volumes/Recovery"} 400
node_filesystem_avail_bytes{device="/dev/disk3s3",fstype="apfs",mountpoint="/Volumes/Recovery"} 400
node_filesystem_size_bytes{device="/dev/disk5s1",fstype="apfs",mountpoint="/Volumes/Photos"} 1000
node_filesystem_free_bytes{device="/dev/disk5s1",fstype="apfs",mountpoint="/Volumes/Photos"} 300
node_filesystem_avail_bytes{device="/dev/disk5s1",fstype="apfs",mountpoint="/Volumes/Photos"} 300
node_os_info{name="macOS",pretty_name="",version="27.2.1",version_id="27.2.1"} 1
node_memory_active_bytes 100
node_memory_compressed_bytes 20
node_memory_swap_total_bytes 0
node_memory_swap_used_bytes 0
node_memory_total_bytes 1000
node_memory_wired_bytes 30
`

func TestParse(t *testing.T) {
	t.Parallel()
	now := time.Unix(1_700_000_060, 0)
	for _, tt := range []struct {
		name, body string
		want       hostmetrics.Sample
		info       hostmetrics.Info
	}{
		{
			name: "Linux", body: linux,
			want: hostmetrics.Sample{
				At: now, Load: &[3]float64{0.5, 0.4, 0.3}, Uptime: 24 * time.Hour,
				Mem: hostmetrics.Usage{Used: 400, Total: 1000}, Swap: &hostmetrics.Usage{Used: 25, Total: 100},
				Disk: &hostmetrics.Usage{Used: 500, Total: 950},
				Disks: []hostmetrics.Disk{
					{Mount: "/data", Used: 1500, Total: 2000},
					{Mount: "/tank", Used: 400, Total: 1400},
				},
			},
			info: hostmetrics.Info{
				Hostname: "web-1", OSVersion: "Debian GNU/Linux 13 (trixie)", Kernel: "6.12.43+deb13-amd64",
				Model: "Hetzner vServer", Arch: "x86_64", Cores: 2,
			},
		},
		{
			name: "macOS", body: mac,
			want: hostmetrics.Sample{
				At: now, Uptime: time.Minute, Mem: hostmetrics.Usage{Used: 150, Total: 1000},
				Disk:  &hostmetrics.Usage{Used: 600, Total: 1000},
				Disks: []hostmetrics.Disk{{Mount: "/Volumes/Photos", Used: 700, Total: 1000}},
			},
			info: hostmetrics.Info{OSVersion: "macOS 27.2.1", Cores: 1},
		},
		{
			name: "ZFS cache",
			body: "node_memory_MemTotal_bytes 1000\nnode_memory_MemAvailable_bytes 200\nnode_zfs_arc_size 500\nnode_zfs_arc_c_min 100\n",
			want: hostmetrics.Sample{At: now, Mem: hostmetrics.Usage{Used: 400, Total: 1000}},
		},
		{
			name: "ZFS cache of a container's host",
			body: "node_memory_MemTotal_bytes 1000\nnode_memory_MemAvailable_bytes 200\nnode_zfs_arc_size 5000\nnode_zfs_arc_c_min 100\n",
			want: hostmetrics.Sample{At: now, Mem: hostmetrics.Usage{Used: 800, Total: 1000}},
		},
		{
			name: "values no machine has",
			body: "node_load1 NaN\nnode_load5 1\nnode_load15 +Inf\nnode_memory_MemTotal_bytes 1e300\nnode_memory_MemAvailable_bytes -5\nnode_boot_time_seconds 9e9\n",
			want: hostmetrics.Sample{At: now},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, info, err := nodeexporter.Parse(strings.NewReader(tt.body), now)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("sample = %+v\nwant %+v", got, tt.want)
			}
			if info != tt.info {
				t.Errorf("info = %+v, want %+v", info, tt.info)
			}
		})
	}
}

func TestParse_rejects(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, body, want string }{
		{"empty", "", "isn't node_exporter"},
		{"a web page", "<!doctype html>\n<title>Grafana</title>\n", "isn't node_exporter"},
		{"another exporter", "windows_cpu_time_total 1\n", "isn't node_exporter"},
		{"broken metrics", "node_load1{ 1\n", "read its metrics"},
		{"endless", strings.Repeat("some_other_metric 1\n", 1<<19), "over 8 MB"},
		{"too many series", strings.Repeat(`node_cpu_seconds_total{cpu="0",mode="idle"} 1`+"\n", 1<<15), "too many"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, _, err := nodeexporter.Parse(strings.NewReader(tt.body), time.Now()); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one with %q", err, tt.want)
			}
		})
	}
}

// fleet is a tailnet whose machines answer in memory, which works in a
// synctest bubble.
type fleet struct {
	mu    sync.Mutex
	ports map[string]int
	peers []tailnet.Device
	// answer is what the machine at an address answers.
	answer func(addr string, w http.ResponseWriter)
	// refuse makes every machine refuse connections.
	refuse atomic.Bool
	dials  atomic.Int32
}

func newFleet(answer func(addr string, w http.ResponseWriter)) *fleet {
	return &fleet{
		answer: answer, ports: map[string]int{"web": 9100},
		peers: []tailnet.Device{
			{ID: "web", IPs: []netip.Addr{netip.MustParseAddr("100.64.0.2")}, Online: true},
			{ID: "other", IPs: []netip.Addr{netip.MustParseAddr("100.64.0.3")}, Online: true},
		},
	}
}

func (f *fleet) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}

func (f *fleet) dial(_ context.Context, _, addr string) (net.Conn, error) {
	f.dials.Add(1)
	if f.refuse.Load() {
		return nil, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
	}
	client, server := net.Pipe()
	go func() {
		defer func() { _ = server.Close() }()
		buf := make([]byte, 4096)
		if _, err := server.Read(buf); err != nil {
			return
		}
		rec := httptest.NewRecorder()
		f.answer(addr, rec)
		res := rec.Result()
		defer func() { _ = res.Body.Close() }()
		res.Close = true
		_ = res.Write(server)
	}()
	return client, nil
}

func (f *fleet) poller() *nodeexporter.Poller {
	return nodeexporter.New(nodeexporter.Options{
		Dial: f.dial,
		Tailnet: func() tailnet.Snapshot {
			f.mu.Lock()
			defer f.mu.Unlock()
			return tailnet.Snapshot{Status: &tailnet.Status{Self: tailnet.Device{ID: "bield"}, Peers: append([]tailnet.Device(nil), f.peers...)}}
		},
		Ports: func(context.Context) (map[string]int, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			out := map[string]int{}
			maps.Copy(out, f.ports)
			return out, nil
		},
		Window: func() time.Duration { return time.Minute },
	})
}

// counting answers with counters that go up as a machine's do that is 25% busy
// and receives 100 bytes a second.
func counting(start time.Time) func(string, http.ResponseWriter) {
	return func(_ string, w http.ResponseWriter) {
		up := time.Since(start).Seconds()
		_, _ = fmt.Fprintf(w, "node_cpu_seconds_total{cpu=\"0\",mode=\"idle\"} %f\nnode_cpu_seconds_total{cpu=\"0\",mode=\"user\"} %f\n"+
			"node_network_receive_bytes_total{device=\"eth0\"} %f\nnode_network_transmit_bytes_total{device=\"eth0\"} 5\n", 100+0.75*up, 100+0.25*up, 100*up)
	}
}

func TestPoller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFleet(counting(time.Now()))
		p := f.poller()
		go p.Run(t.Context())
		synctest.Wait()

		// The first answer has no rates, and the second comes soon after.
		got := p.Readings()
		if len(got) != 1 || got["web"].Sample == nil || got["web"].Sample.CPU != nil || got["web"].Err != nil {
			t.Fatalf("readings after the first answer = %+v, want only web's, without a CPU", got)
		}
		time.Sleep(4 * time.Second)
		s := p.Readings()["web"].Sample
		if s.CPU == nil || math.Abs(*s.CPU-25) > 0.1 || s.NetRx == nil || math.Abs(*s.NetRx-100) > 0.1 || *s.NetTx != 0 {
			t.Fatalf("sample = %+v, want 25%% CPU and 100 B/s in", s)
		}
		time.Sleep(2 * time.Minute)
		if s := p.Readings()["web"].Sample; s.CPUSustained == nil || math.Abs(*s.CPUSustained-25) > 0.1 {
			t.Errorf("sustained CPU = %v, want 25%%", s.CPUSustained)
		}

		// It stops, and what it said last stays.
		f.refuse.Store(true)
		time.Sleep(time.Minute)
		r := p.Readings()["web"]
		if r.Sample == nil || r.Err == nil || !strings.Contains(r.Err.Error(), "nothing listens on port 9100") || r.Stale(time.Now()) {
			t.Errorf("reading a minute after it stopped = %+v, want the last sample, an error and not stale yet", r)
		}
		time.Sleep(time.Minute)
		if r := p.Readings()["web"]; !r.Stale(time.Now()) || r.Fresh(time.Now()) {
			t.Errorf("reading two minutes after it stopped isn't stale: %+v", r)
		}

		// An offline machine isn't asked, and isn't stale the moment it's back.
		f.refuse.Store(false)
		f.set(func() { f.peers[0].Online = false })
		time.Sleep(20 * time.Second)
		dials := f.dials.Load()
		time.Sleep(time.Hour)
		if n := f.dials.Load(); n != dials {
			t.Errorf("Bield asked an offline machine %d times", n-dials)
		}
		if r := p.Readings()["web"]; r.Stale(time.Now()) || r.Fresh(time.Now()) {
			t.Errorf("reading of an offline machine = %+v, want neither stale nor fresh", r)
		}
		f.set(func() { f.peers[0].Online = true })
		time.Sleep(20 * time.Second)
		// The counters are from an hour ago, too long for rates.
		if r := p.Readings()["web"]; r.Err != nil || !r.Fresh(time.Now()) {
			t.Errorf("reading after it's back = %+v, want a fresh one", r)
		}

		// Another port starts over, and none forgets the machine.
		f.set(func() { f.ports["web"] = 9200 })
		p.Poke()
		synctest.Wait()
		if r := p.Readings()["web"]; r.Port != 9200 || r.Sample == nil || r.Sample.CPU != nil {
			t.Errorf("reading after the port changed = %+v, want a first one from port 9200", r)
		}
		f.set(func() { f.ports = nil })
		p.Poke()
		synctest.Wait()
		if got := p.Readings(); len(got) != 0 {
			t.Errorf("readings without a port = %+v, want none", got)
		}
	})
}

// A machine that doesn't answer doesn't hold up the others.
func TestPoller_slowMachine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		answer := counting(time.Now())
		f := newFleet(func(addr string, w http.ResponseWriter) {
			if strings.HasPrefix(addr, "100.64.0.3:") {
				time.Sleep(time.Minute)
				return
			}
			answer(addr, w)
		})
		f.ports["other"] = 9100
		p := f.poller()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go p.Run(ctx)
		time.Sleep(4 * time.Second)
		if s := p.Readings()["web"].Sample; s == nil || s.CPU == nil {
			t.Fatalf("web's sample after 4 seconds = %+v, want one with its CPU", s)
		}
		for range 8 {
			time.Sleep(nodeexporter.Interval)
			if r := p.Readings(); time.Since(r["web"].Sample.At) > nodeexporter.Interval || r["other"].Err == nil {
				t.Fatalf("web's sample is %v old, and other's error is %v", time.Since(r["web"].Sample.At), r["other"].Err)
			}
		}
		cancel()
		time.Sleep(time.Hour) // The answers that are still coming.
	})
}

// A counter that goes back means the machine booted, which is no traffic.
func TestPoller_reboot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		var answers atomic.Pointer[func(string, http.ResponseWriter)]
		answers.Store(new(counting(start.Add(-time.Hour))))
		f := newFleet(func(a string, w http.ResponseWriter) { (*answers.Load())(a, w) })
		p := f.poller()
		go p.Run(t.Context())
		time.Sleep(20 * time.Second)
		answers.Store(new(counting(time.Now())))
		time.Sleep(14 * time.Second)
		if s := p.Readings()["web"].Sample; s.CPU != nil || s.NetRx != nil {
			t.Errorf("sample after a reboot has CPU %v and traffic %v, want neither", s.CPU, s.NetRx)
		}
		time.Sleep(15 * time.Second)
		if s := p.Readings()["web"].Sample; s.CPU == nil || s.NetRx == nil {
			t.Error("the next sample has no CPU or traffic")
		}
	})
}

func TestPoller_errors(t *testing.T) {
	for _, tt := range []struct {
		name   string
		answer func(string, http.ResponseWriter)
		want   string
	}{
		{"password", func(_ string, w http.ResponseWriter) { w.WriteHeader(http.StatusUnauthorized) }, "wants a password"},
		{"HTTPS only", func(_ string, w http.ResponseWriter) { w.WriteHeader(http.StatusBadRequest) }, "only takes HTTPS"},
		{"redirect", func(_ string, w http.ResponseWriter) {
			w.Header().Set("Location", "http://169.254.169.254/")
			w.WriteHeader(http.StatusFound)
		}, "HTTP 302"},
		{"another service", func(_ string, w http.ResponseWriter) { _, _ = io.WriteString(w, "hello") }, "isn't node_exporter"},
		{"no answer", func(string, http.ResponseWriter) { time.Sleep(time.Minute) }, "didn't answer within 10s"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFleet(tt.answer)
				p := f.poller()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				go p.Run(ctx)
				time.Sleep(11 * time.Second)
				r := p.Readings()["web"]
				if r.Err == nil || !strings.Contains(r.Err.Error(), tt.want) || r.Sample != nil {
					t.Errorf("reading = %+v, want an error with %q", r, tt.want)
				}
				if n := f.dials.Load(); n != 1 {
					t.Errorf("Bield connected %d times, want once", n)
				}
				cancel()
				time.Sleep(time.Hour) // The answers that are still coming.
			})
		})
	}
}

// If the ports can't be read, the machines stay.
func TestPoller_portsFail(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var fail atomic.Bool
		f := newFleet(counting(time.Now()))
		p := nodeexporter.New(nodeexporter.Options{
			Dial:    f.dial,
			Tailnet: func() tailnet.Snapshot { return tailnet.Snapshot{Status: &tailnet.Status{Peers: f.peers}} },
			Ports: func(context.Context) (map[string]int, error) {
				if fail.Load() {
					return nil, errors.New("database is locked")
				}
				return f.ports, nil
			},
		})
		go p.Run(t.Context())
		synctest.Wait()
		fail.Store(true)
		time.Sleep(time.Minute)
		if got := p.Readings(); len(got) != 1 {
			t.Errorf("readings = %+v, want web's still", got)
		}
	})
}
