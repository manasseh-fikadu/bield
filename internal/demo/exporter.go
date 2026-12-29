package demo

import (
	"fmt"
	"net/http"
	"time"
)

// exporterPort is where the demo's machines have their node_exporter.
const exporterPort = 9100

// nodeExporter answers as the node_exporter on machine m does, with the metrics
// that Bield reads. Its counters go up by what the machine does since it was
// last asked, as those in its heartbeats would.
func (d *Demo) nodeExporter(m *machine) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		now := time.Now()
		r := m.at(now, d.start)
		s := d.sample(m, r, now)
		up := s.Uptime.Seconds()

		d.mu.Lock()
		c := d.counters[m.id]
		if c == nil {
			// The counters have counted since the machine booted.
			c = &counters{at: now, rx: m.rx * 0.35 * up, tx: m.tx * 0.35 * up, busy: up * m.cpu / 100, idle: up * (1 - m.cpu/100)}
			d.counters[m.id] = c
		}
		dt := max(0, now.Sub(c.at).Seconds())
		c.at = now
		c.rx, c.tx = c.rx+r.rx*dt, c.tx+r.tx*dt
		c.busy, c.idle = c.busy+dt*r.cpu/100, c.idle+dt*(1-r.cpu/100)
		rx, tx, busy, idle := c.rx, c.tx, c.busy, c.idle
		d.mu.Unlock()

		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		for cpu := range m.cores {
			_, _ = fmt.Fprintf(w, "node_cpu_seconds_total{cpu=\"%d\",mode=\"user\"} %f\nnode_cpu_seconds_total{cpu=\"%d\",mode=\"idle\"} %f\n", cpu, busy, cpu, idle)
		}
		var swapTotal, swapUsed uint64
		if s.Swap != nil {
			swapTotal, swapUsed = s.Swap.Total, s.Swap.Used
		}
		for _, v := range []struct {
			name  string
			value float64
		}{
			{"node_load1", r.load[0]},
			{"node_load5", r.load[1]},
			{"node_load15", r.load[2]},
			{"node_time_seconds", float64(now.Unix())},
			{"node_boot_time_seconds", float64(now.Add(-s.Uptime).Unix())},
			{"node_memory_MemTotal_bytes", float64(s.Mem.Total)},
			{"node_memory_MemAvailable_bytes", float64(s.Mem.Total - s.Mem.Used)},
			{"node_memory_SwapTotal_bytes", float64(swapTotal)},
			{"node_memory_SwapFree_bytes", float64(swapTotal - swapUsed)},
			{`node_filesystem_size_bytes{device="/dev/sda1",fstype="ext4",mountpoint="/"}`, float64(s.Disk.Total)},
			{`node_filesystem_free_bytes{device="/dev/sda1",fstype="ext4",mountpoint="/"}`, float64(s.Disk.Total - s.Disk.Used)},
			{`node_filesystem_avail_bytes{device="/dev/sda1",fstype="ext4",mountpoint="/"}`, float64(s.Disk.Total - s.Disk.Used)},
			{`node_network_receive_bytes_total{device="eth0"}`, rx},
			{`node_network_transmit_bytes_total{device="eth0"}`, tx},
			{fmt.Sprintf("node_uname_info{machine=%q,nodename=%q,release=%q,sysname=\"Linux\"}", m.arch, m.host, m.kernel), 1},
			{fmt.Sprintf("node_os_info{pretty_name=%q}", m.osVersion), 1},
			{fmt.Sprintf("node_dmi_info{product_name=%q}", m.model), 1},
		} {
			_, _ = fmt.Fprintf(w, "%s %f\n", v.name, v.value)
		}
	})
}
