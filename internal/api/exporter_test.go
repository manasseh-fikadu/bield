package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/manasseh-fikadu/bield/internal/agents"
	"github.com/manasseh-fikadu/bield/internal/alerts"
	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/nodeexporter"
	"github.com/manasseh-fikadu/bield/internal/store"
	"github.com/manasseh-fikadu/bield/internal/tailnet"
)

// dialExporter returns a dialer to a node_exporter in memory, on a machine
// whose disk is as full as disk says, in percent. It refuses connections while
// disk is negative.
func dialExporter(disk *atomic.Int64) func(context.Context, string, string) (net.Conn, error) {
	return func(context.Context, string, string) (net.Conn, error) {
		used := disk.Load()
		if used < 0 {
			return nil, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
		}
		client, server := net.Pipe()
		go func() {
			defer func() { _ = server.Close() }()
			if _, err := server.Read(make([]byte, 4096)); err != nil {
				return
			}
			labels := `{device="/dev/sda1",fstype="ext4",mountpoint="/"}`
			body := fmt.Sprintf("node_filesystem_size_bytes%[1]s 100\nnode_filesystem_free_bytes%[1]s %[2]d\nnode_filesystem_avail_bytes%[1]s %[2]d\n"+
				"node_uname_info{nodename=\"web\",release=\"6.12\",machine=\"x86_64\"} 1\n", labels, 100-used)
			_, _ = io.WriteString(server, "HTTP/1.1 200 OK\r\nConnection: close\r\n\r\n"+body)
		}()
		return client, nil
	}
}

// A machine with a node_exporter has metrics, history and alerts without an
// agent, and an agent's count for more while it reports.
func TestFeed_nodeExporter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := checksStore(t)
		synctest.Wait()
		status := &tailnet.Status{
			State: tailnet.StateRunning,
			Self:  tailnet.Device{ID: "bield", HostName: "bield", Online: true},
			Peers: []tailnet.Device{{ID: "web", HostName: "web", Online: true, IPs: []netip.Addr{netip.MustParseAddr("100.64.0.2")}}},
		}
		if err := st.SetDeviceSettings(t.Context(), "web", store.DeviceSettings{ExporterPort: 9100}); err != nil {
			t.Fatal(err)
		}
		tn := func() tailnet.Snapshot { return tailnet.Snapshot{Status: status, StatusAt: time.Now()} }
		var disk atomic.Int64
		disk.Store(99)
		reg := agents.NewRegistry(st, nil)
		// Each starts over as Bield does when it restarts.
		start := func(ctx context.Context) *api.Feed {
			engine := alerts.NewEngine(st, nil)
			if err := engine.Load(ctx); err != nil {
				t.Fatal(err)
			}
			exporters := nodeexporter.New(nodeexporter.Options{Dial: dialExporter(&disk), Tailnet: tn, Ports: st.ExporterPorts})
			feed := api.NewFeed(api.FeedOptions{Tailnet: tn, Agents: reg, Exporters: exporters, Alerts: engine, Store: st})
			go exporters.Run(ctx)
			go feed.Run(ctx)
			return feed
		}
		ctx, stop := context.WithCancel(t.Context())
		feed := start(ctx)
		time.Sleep(time.Minute)
		full := "critical: Disk 99% full on web"
		web := findDevice(t, feed.Latest(), "web")
		if web.MeasuredBy != api.MeasuredByExporter || web.Metrics == nil || web.Metrics.Disk.Used != 99 || web.Info.Kernel != "6.12" ||
			web.Exporter == nil || web.Exporter.Stale || web.Exporter.LastSeen == nil || web.Agent != nil {
			t.Fatalf("web = %+v, want it measured by its node_exporter", web)
		}
		if got := alertSummary(feed.Latest().Alerts); !slices.Equal(got, []string{full}) {
			t.Errorf("alerts = %q, want the disk's", got)
		}
		history, err := st.MetricsHistory(t.Context(), "web", time.Now().Add(-time.Hour), time.Minute)
		if err != nil || len(history) == 0 || history[0].Disk == nil || *history[0].Disk != 99 {
			t.Errorf("history = %+v, %v, want the disk at 99%%", history, err)
		}

		// It stops, which gets an alert of its own. The disk's stays, also over a
		// restart, since nothing says it was cleaned up.
		disk.Store(-1)
		stopped := "warning: node_exporter on web doesn't answer"
		time.Sleep(3 * time.Minute)
		if got := alertSummary(feed.Latest().Alerts); !slices.Equal(got, []string{full, stopped}) {
			t.Errorf("alerts after it stopped = %q, want the disk's and its own", got)
		}
		web = findDevice(t, feed.Latest(), "web")
		if web.Status != api.StatusAttention || !web.Exporter.Stale || web.Exporter.Error == "" {
			t.Errorf("web after it stopped is %s, %+v, want it to need attention, with an error", web.Status, web.Exporter)
		}
		stop()
		synctest.Wait()
		feed = start(t.Context())
		time.Sleep(5 * time.Minute)
		if got := alertSummary(feed.Latest().Alerts); !slices.Equal(got, []string{full, stopped}) {
			t.Errorf("alerts after a restart = %q, want both still", got)
		}

		// It's back, with room on the disk.
		disk.Store(10)
		time.Sleep(3 * time.Minute)
		if got := feed.Latest().Alerts; len(got) != 0 {
			t.Errorf("alerts after it's back = %q, want none", alertSummary(got))
		}

		// An agent takes over, until it stops.
		var hb agents.Heartbeat
		if err := json.Unmarshal([]byte(`{"v":1,"agentVersion":"9.9.9","metrics":{"diskUsed":20,"diskTotal":100}}`), &hb); err != nil {
			t.Fatal(err)
		}
		if _, err := reg.Record(t.Context(), "web", hb, time.Now()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(30 * time.Second)
		if web := findDevice(t, feed.Latest(), "web"); web.MeasuredBy != api.MeasuredByAgent || web.Metrics.Disk.Used != 20 {
			t.Errorf("web with an agent is measured by %q, %+v, want the agent", web.MeasuredBy, web.Metrics)
		}
		time.Sleep(2 * time.Minute)
		web = findDevice(t, feed.Latest(), "web")
		if web.MeasuredBy != api.MeasuredByExporter || web.Metrics.Disk.Used != 10 || web.Agent == nil || !web.Agent.Stale {
			t.Errorf("web after its agent stopped is measured by %q, %+v, want its node_exporter", web.MeasuredBy, web.Metrics)
		}
	})
}

// A node_exporter that stands in for an agent that stopped only resolves the
// alerts about what it reports.
func TestFeed_nodeExporterKeepsAgentAlerts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := checksStore(t)
		synctest.Wait()
		status := &tailnet.Status{
			State: tailnet.StateRunning,
			Self:  tailnet.Device{ID: "bield", HostName: "bield", Online: true},
			Peers: []tailnet.Device{{ID: "nas", HostName: "nas", Online: true, IPs: []netip.Addr{netip.MustParseAddr("100.64.0.2")}}},
		}
		if err := st.SetDeviceSettings(t.Context(), "nas", store.DeviceSettings{ExporterPort: 9100}); err != nil {
			t.Fatal(err)
		}
		tn := func() tailnet.Snapshot { return tailnet.Snapshot{Status: status, StatusAt: time.Now()} }
		var disk atomic.Int64
		disk.Store(10)
		reg := agents.NewRegistry(st, nil)
		engine := alerts.NewEngine(st, nil)
		if err := engine.Load(t.Context()); err != nil {
			t.Fatal(err)
		}
		exporters := nodeexporter.New(nodeexporter.Options{Dial: dialExporter(&disk), Tailnet: tn, Ports: st.ExporterPorts})
		feed := api.NewFeed(api.FeedOptions{Tailnet: tn, Agents: reg, Exporters: exporters, Alerts: engine, Store: st})
		go exporters.Run(t.Context())
		go feed.Run(t.Context())
		beat := func(metrics string) {
			t.Helper()
			var hb agents.Heartbeat
			if err := json.Unmarshal([]byte(`{"v":1,"agentVersion":"9.9.9","metrics":{`+metrics+`}}`), &hb); err != nil {
				t.Fatal(err)
			}
			if _, err := reg.Record(t.Context(), "nas", hb, time.Now()); err != nil {
				t.Fatal(err)
			}
		}
		titles := func() []string {
			var out []string
			for _, a := range feed.Latest().Alerts {
				out = append(out, a.Title)
			}
			slices.Sort(out)
			return out
		}

		broken := `"diskUsed":99,"diskTotal":100,"memUsed":99,"memTotal":100,"disks":[{"mount":"/data","used":99,"total":100}],` +
			`"zfs":[{"name":"tank","state":"FAULTED"}],` +
			`"smart":{"v":1,"at":` + strconv.FormatInt(time.Now().Unix(), 10) + `,"drives":[{"name":"sda","at":` + strconv.FormatInt(time.Now().Unix(), 10) + `,"passed":false}]}`
		beat(broken)
		time.Sleep(5 * time.Second)
		before := titles()
		if len(before) != 5 {
			t.Fatalf("alerts while the agent reports = %q, want those of 2 disks, the memory, the pool and the drive", before)
		}

		// The node_exporter reports / with room on it, and neither /data, the
		// memory, the pool nor the drive.
		time.Sleep(5 * time.Minute)
		if d := findDevice(t, feed.Latest(), "nas"); d.MeasuredBy != api.MeasuredByExporter {
			t.Fatalf("nas is measured by %q, want its node_exporter", d.MeasuredBy)
		}
		want := slices.DeleteFunc(slices.Clone(before), func(s string) bool { return s == "Disk 99% full on nas" })
		want = append(want, "Agent on nas stopped reporting")
		slices.Sort(want)
		if got := titles(); !slices.Equal(got, want) {
			t.Errorf("alerts after the agent stopped = %q, want %q", got, want)
		}

		// The agent is back, and says that all is well.
		for range 8 {
			beat(`"diskUsed":10,"diskTotal":100,"memUsed":10,"memTotal":100,"disks":[{"mount":"/data","used":10,"total":100}],"zfs":[{"name":"tank","state":"ONLINE"}]`)
			time.Sleep(15 * time.Second)
		}
		if got := titles(); len(got) != 0 {
			t.Errorf("alerts after the agent is back = %q, want none", got)
		}

		// Without its agent, nothing is left to wait for.
		beat(broken)
		time.Sleep(5 * time.Minute)
		if got := titles(); !slices.Equal(got, want) {
			t.Errorf("alerts after the agent stopped again = %q, want %q", got, want)
		}
		if err := reg.Forget(t.Context(), "nas"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(alerts.ResolveAfter + 30*time.Second)
		if got := titles(); len(got) != 0 {
			t.Errorf("alerts after the agent was removed = %q, want none", got)
		}
	})
}

// Only admins see the port of a machine's node_exporter and why it fails.
func TestSnapshot_nodeExporterSecrets(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := testStore(t)
		synctest.Wait()
		if err := st.SetDeviceSettings(t.Context(), "laptop", store.DeviceSettings{ExporterPort: 9100}); err != nil {
			t.Fatal(err)
		}
		opts := withStore(t, testTailnet(), st, api.Options{})
		var down atomic.Int64
		down.Store(-1)
		exporters := nodeexporter.New(nodeexporter.Options{Dial: dialExporter(&down), Tailnet: opts.Snapshot, Ports: st.ExporterPorts})
		opts.Feed = api.NewFeed(api.FeedOptions{Tailnet: opts.Snapshot, Store: st, Agents: opts.Agents, Exporters: exporters})
		go exporters.Run(t.Context())
		synctest.Wait()
		h := api.New(opts)
		for _, tt := range []struct {
			name string
			from netip.Addr
			want bool
		}{{"admin", laptopIP, true}, {"viewer", phoneIP, false}} {
			var snap api.Snapshot
			get(t, h, "/api/snapshot", tt.from, &snap)
			d := findDevice(t, snap, "laptop")
			if d.Exporter == nil || (d.Exporter.Error != "") != tt.want || (d.Settings.ExporterPort != 0) != tt.want {
				t.Errorf("%s gets %+v and port %d, want the error and port: %v", tt.name, d.Exporter, d.Settings.ExporterPort, tt.want)
			}
		}
		if rec := serve(h, newRequest(t, http.MethodGet, "/api/snapshot", laptopIP)); rec.Code != http.StatusOK {
			t.Errorf("GET /api/snapshot = %d", rec.Code)
		}
	})
}
