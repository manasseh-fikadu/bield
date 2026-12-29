package api

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/manasseh-fikadu/bield/internal/alerts"
	"github.com/manasseh-fikadu/bield/internal/docker"
	"github.com/manasseh-fikadu/bield/internal/hostmetrics"
	"github.com/manasseh-fikadu/bield/internal/settings"
)

const (
	// keyExpiryCritical is how soon before a Tailscale key expires its
	// alert is critical.
	keyExpiryCritical = 48 * time.Hour
	// collectorGrace is how long a collector can fail before an alert.
	collectorGrace = 2 * time.Minute
	// relayedAfter is how many replies in a row have to come through a relay
	// before an alert, about a minute apart. A connection that has been idle
	// can start out relayed and go direct a moment later.
	relayedAfter = 5
	// directWithin is how recently a device has to have been direct for a
	// relay to raise an alert. One that never is, such as one behind a strict
	// NAT, doesn't alert forever.
	directWithin = 7 * 24 * time.Hour
)

// keyExpiryDetail says what to do about a node whose key expires, on a
// control server of the user's own, such as Headscale's, or on Tailscale's.
func keyExpiryDetail(ownControlServer bool) string {
	if ownControlServer {
		return "Log it in again, or turn off key expiry for it on the control server (with Headscale, `headscale nodes expire --disable`)."
	}
	return "Log it in to Tailscale again, or turn off key expiry for it in the Tailscale admin console."
}

// alertConditions returns the conditions that need an alert in snap, built
// at now from src, with the machines Bield measures, and says whose data was
// fresh. started is when Bield started.
func alertConditions(snap Snapshot, machines []machine, src sources, started, now time.Time) ([]alerts.Condition, alerts.FreshFunc) {
	rules := src.global.Rules
	var out []alerts.Condition
	add := func(c alerts.Condition) { out = append(out, c) }
	byID := make(map[string]Device, len(snap.Devices))
	for _, d := range snap.Devices {
		byID[d.ID] = d
	}

	for _, d := range snap.Devices {
		t := src.thresholdsFor(d.ID)
		if rules.Offline && !d.Self && !d.Online && d.Settings.AlertOffline && d.LastSeen != nil {
			if gone := now.Sub(*d.LastSeen); gone >= t.OfflineAfter() {
				add(alerts.Condition{
					Key: "offline:" + d.ID, Source: string(AlertSourceDevice), DeviceID: d.ID, Severity: alerts.Warning,
					Title:  d.Name + " is offline",
					Detail: "It left " + snap.Hub.Network.place() + " " + ago(gone) + ".",
				})
			}
		}
		if d.KeyExpiry != nil && rules.KeyExpiry {
			if left := d.KeyExpiry.Sub(now); left < t.KeyExpiryWarn() {
				c := alerts.Condition{
					Key: "key-expiry:" + d.ID, Source: string(AlertSourceDevice), DeviceID: d.ID, Severity: alerts.Warning,
					Title:  fmt.Sprintf("Tailscale key of %s expires in %s", d.Name, days(left)),
					Detail: keyExpiryDetail(snap.Hub.ControlURL != ""),
				}
				if left <= 0 {
					c.Title = "Tailscale key of " + d.Name + " expired"
				}
				if left <= keyExpiryCritical {
					c.Severity = alerts.Critical
				}
				add(c)
			}
		}
		if rules.Relayed && d.Settings.AlertRelayed && !d.Self {
			key := "relayed:" + d.ID
			if c, ok := relayedCondition(d, src.tailnet.Pings[d.ID].Relayed, src.open[key], now); ok {
				c.Key = key
				add(c)
			}
		}
		if a := d.Agent; a != nil && a.Stale && a.LastSeen != nil && rules.AgentStopped {
			add(alerts.Condition{
				Key: "agent:" + d.ID, Source: string(AlertSourceAgent), DeviceID: d.ID, Severity: alerts.Warning,
				Title:  "Agent on " + d.Name + " stopped reporting",
				Detail: "It's on the tailnet, but its last heartbeat came " + ago(now.Sub(*a.LastSeen)) + ".",
			})
		}
		if exporterStopped(d) && rules.AgentStopped {
			detail := "It's online, but its node_exporter hasn't answered yet."
			if at := d.Exporter.LastSeen; at != nil {
				detail = "It's online, but its node_exporter last answered " + ago(now.Sub(*at)) + "."
			}
			add(alerts.Condition{
				Key: "exporter:" + d.ID, Source: string(AlertSourceAgent), DeviceID: d.ID, Severity: alerts.Warning,
				Title: "node_exporter on " + d.Name + " doesn't answer", Detail: detail,
			})
		}
	}

	current := map[string]machine{}
	for _, m := range machines {
		d, ok := byID[m.deviceID]
		if !ok || !m.current || d.Metrics == nil {
			continue
		}
		current[m.deviceID] = m
		t := src.thresholdsFor(d.ID)
		metrics := func(kind string, sev alerts.Severity, title, detail string) {
			add(alerts.Condition{
				Key: kind + ":" + d.ID, Source: string(AlertSourceMetrics), DeviceID: d.ID, Severity: sev,
				Title: title, Detail: detail,
			})
		}
		// The disk that holds / has no mount in its key or title. A Windows
		// machine's is the system drive.
		disk := func(u *Usage, key, name, mount string) {
			pct, ok := percent(u)
			if !ok || !rules.Disk || pct < t.DiskWarn {
				return
			}
			sev := alerts.Warning
			if pct >= t.DiskCritical {
				sev = alerts.Critical
			}
			add(alerts.Condition{
				Key: key, Source: string(AlertSourceMetrics), DeviceID: d.ID, Severity: sev,
				Title:  fmt.Sprintf("%s %.0f%% full on %s", name, pct, d.Name),
				Detail: fmt.Sprintf("%s of %s left on %s.", sizeText(u.Total-u.Used), sizeText(u.Total), mount),
			})
		}
		disk(d.Metrics.Disk, "disk:"+d.ID, "Disk", "/")
		for _, o := range d.Metrics.Disks {
			disk(o.usage(), "disk:"+d.ID+":"+o.Mount, "Disk "+o.Mount, o.Mount)
		}
		for _, a := range d.Metrics.Arrays {
			problem, sev := arrayProblem(a)
			if problem == "" || !rules.RAID {
				continue
			}
			key := "raid:" + d.ID + ":" + a.Name
			if a.Level == hostmetrics.LevelZFS {
				key = "raid:" + d.ID + ":zfs:" + a.Name
			}
			add(alerts.Condition{
				Key: key, Source: string(AlertSourceMetrics), DeviceID: d.ID, Severity: sev,
				Title: arrayLabel(a) + " " + problem + " on " + d.Name, Detail: a.Detail + ".",
			})
		}
		for _, v := range d.Metrics.Health {
			if problem, sev := driveProblem(v.State); problem != "" && rules.SMART {
				add(alerts.Condition{
					Key: "smart:" + d.ID + ":" + v.Name, Source: string(AlertSourceMetrics), DeviceID: d.ID, Severity: sev,
					Title: "Drive " + v.Name + " " + problem + " on " + d.Name, Detail: v.Detail + ".",
				})
			}
		}
		if u := d.Metrics.Memory; u != nil && rules.Memory {
			if pct, ok := percent(u); ok && pct >= t.MemoryWarn {
				metrics("memory", alerts.Warning, fmt.Sprintf("Memory %.0f%% used on %s", pct, d.Name),
					fmt.Sprintf("%s of %s free.", sizeText(u.Total-u.Used), sizeText(u.Total)))
			}
		}
		if cpu := m.sustained; cpu != nil && rules.CPU && *cpu >= t.CPUWarn {
			metrics("cpu", alerts.Warning, fmt.Sprintf("CPU %.0f%% busy on %s", *cpu, d.Name),
				"On average over the last "+shortDuration(t.CPUWindow())+".")
		}
	}

	for _, c := range snap.Checks {
		if !rules.Checks || c.State != CheckStateFailing || c.Failures < src.global.Thresholds.CheckFailures {
			continue
		}
		cond := alerts.Condition{
			Key: "check:" + c.ID, Source: string(AlertSourceCheck), DeviceID: c.DeviceID, CheckID: c.ID,
			Severity: alerts.Critical, Title: c.Name + " is failing",
			Detail: fmt.Sprintf("%s · %d failures in a row · %s", c.StateReason, c.Failures, c.Endpoint),
		}
		if c.Kind == CheckKindPing {
			d, ok := byID[c.DeviceID]
			if ok && !d.Settings.AlertPings {
				continue
			}
			cond.Severity = alerts.Warning
			if ok {
				cond.Title = d.Name + " doesn't answer pings"
			}
			cond.Detail = fmt.Sprintf("It's online, but missed the last %d pings from the hub.", c.Failures)
		}
		add(cond)
	}

	for _, c := range snap.Containers {
		if !rules.Containers {
			break
		}
		r := findContainer(src, c.Name)
		problem, sev := containerProblem(r)
		if problem == "" {
			continue
		}
		add(alerts.Condition{
			Key: "container:" + c.Name, Source: string(AlertSourceContainer), DeviceID: c.DeviceID, Severity: sev,
			Title: "Container " + c.Name + " " + problem, Detail: c.Status + " · " + c.Image,
		})
	}

	for _, u := range snap.Units {
		if !rules.Units {
			break
		}
		problem := unitProblem(u)
		if problem == "" {
			continue
		}
		cond := alerts.Condition{
			Key: "unit:" + unitKey(u), Source: string(AlertSourceUnit), DeviceID: u.DeviceID, Severity: alerts.Warning,
			Title: u.Name + " " + problem, Detail: u.Description,
		}
		if u.Scope == UnitScopeUser {
			cond.Title = "User unit " + cond.Title
		}
		add(cond)
	}

	for _, c := range snap.Collectors {
		if !rules.Collectors || c.State != CollectorStateFailing {
			continue
		}
		since := started
		if c.LastOK != nil {
			since = *c.LastOK
		}
		if now.Sub(since) < collectorGrace {
			continue
		}
		detail := "It hasn't worked since Bield started " + ago(now.Sub(started)) + "."
		if c.LastOK != nil {
			detail = "It last worked " + ago(now.Sub(*c.LastOK)) + "."
		}
		// The collector's error can name paths on the hub, so only admins
		// see it, on Overview.
		add(alerts.Condition{
			Key: "collector:" + c.Name, Source: string(AlertSourceCollector), Severity: alerts.Warning,
			Title: c.Name + " keeps failing", Detail: detail,
		})
	}

	// The devices by the key their history is kept under, which AI usage and
	// threads are kept by.
	keys := map[string]Device{}
	for key, id := range historyKeys(src.tailnet.Status) {
		if d, ok := byID[id]; ok {
			keys[key] = d
		}
	}
	if rules.AIBudget && src.budget != nil {
		for _, c := range budgetConditions(src.global.AIBudget, src.budget, keys) {
			add(c)
		}
	}
	if rules.ThreadWaiting && src.threads != nil {
		for _, c := range threadConditions(src.threads, keys, now) {
			add(c)
		}
	}

	tailnetFresh := fresh(src.tailnet.StatusAt, src.tailnet.StatusErr, now)
	var dockerFresh, unitsFresh bool
	if r := src.docker; r != nil {
		dockerFresh = fresh(r.At, r.Err, now)
	}
	if r := src.systemd; r != nil {
		unitsFresh = fresh(r.At, r.Err, now)
	}
	isFresh := func(key, source, deviceID string) bool {
		// An alert of a rule that's turned off has nothing to wait for.
		if !ruleOn(rules, key) {
			return true
		}
		// A device that left the tailnet takes its alerts with it.
		d, ok := byID[deviceID]
		if deviceID != "" && !ok && tailnetFresh {
			return true
		}
		// Only a ping that got a reply says which path a device is on, so
		// a relayed device that goes offline stays relayed until it's back.
		if strings.HasPrefix(key, "relayed:") {
			return tailnetFresh && (!d.Settings.AlertRelayed || replied(d))
		}
		switch AlertSource(source) {
		case AlertSourceDevice, AlertSourceAgent:
			return tailnetFresh
		case AlertSourceMetrics:
			// A device nothing measures, such as one whose agent was revoked,
			// has no metrics left to wait for. One with an agent that stopped,
			// or hasn't reported since it enrolled, waits for its next report, and
			// so does one with a node_exporter that hasn't answered yet.
			if m, ok := current[deviceID]; ok {
				return d.MeasuredBy != MeasuredByExporter || exporterCovers(d, m, key)
			}
			return d.MeasuredBy == "" && d.Agent == nil && d.Settings.ExporterPort == 0
		case AlertSourceContainer:
			return dockerFresh
		case AlertSourceUnit:
			return unitsFresh
		case AlertSourceCheck, AlertSourceCollector:
			return true
		case AlertSourceThread:
			// The threads come with the heartbeats, and a device whose
			// agent went stale has none that wait.
			return true
		case AlertSourceBudget:
			// A budget that was removed has nothing to wait for either.
			return src.budgetFresh
		}
		return false
	}
	return out, isFresh
}

// exporterCovers reports whether the metrics of d, which come from its
// node_exporter, can say that the metrics alert with a key is over. A
// node_exporter knows less than an agent, so while it stands in for one that
// stopped, an alert about something it doesn't report waits for the agent.
func exporterCovers(d Device, m machine, key string) bool {
	if d.Agent == nil {
		return true
	}
	kind, rest, _ := strings.Cut(key, ":")
	switch kind {
	case "cpu":
		return m.sustained != nil
	case "memory":
		return d.Metrics.Memory != nil
	case "disk":
		// The disk that holds / has no mount in its key.
		mount := strings.TrimPrefix(strings.TrimPrefix(rest, d.ID), ":")
		if mount == "" {
			return d.Metrics.Disk != nil
		}
		return slices.ContainsFunc(d.Metrics.Disks, func(o MountedDisk) bool { return o.Mount == mount })
	}
	return false
}

// relayedCondition returns the alert for d if Bield's pings to it go through
// a relay after it was direct. relayed is how many replies in a row came
// through one. An alert that's open stays open for as long as the replies
// do, even after Bield restarts and starts counting again.
func relayedCondition(d Device, relayed int, open bool, now time.Time) (alerts.Condition, bool) {
	p := d.Path
	if !replied(d) || (p.Kind != PathKindDERP && p.Kind != PathKindPeerRelay && p.Kind != PathKindRelay) {
		return alerts.Condition{}, false
	}
	if !open && (relayed < relayedAfter || p.DirectAt == nil || now.Sub(*p.DirectAt) > directWithin) {
		return alerts.Condition{}, false
	}
	c := alerts.Condition{
		Source: string(AlertSourceDevice), DeviceID: d.ID, Severity: alerts.Warning,
		Title:  d.Name + " is relayed through a peer relay",
		Detail: "A relay is slower than a direct connection. It often means a firewall or the network changed on either side.",
	}
	if p.Kind == PathKindDERP {
		c.Title = d.Name + " is relayed through DERP"
		if p.DERP != "" {
			c.Title += " (" + p.DERP + ")"
		}
	}
	if p.Kind == PathKindRelay {
		c.Title = d.Name + " is relayed through a NetBird relay"
	}
	if p.DirectAt != nil {
		c.Detail = "Bield last reached it directly " + ago(now.Sub(*p.DirectAt)) + ". " + c.Detail
	}
	return c, true
}

// replied reports whether d answered its latest ping, and that ping is
// recent, so its path is what the ping took.
func replied(d Device) bool {
	return d.Online && d.Path.RTTMs != nil
}

// ruleOn reports whether the rule that opens the alert with a key is on.
func ruleOn(r settings.Rules, key string) bool {
	kind, _, _ := strings.Cut(key, ":")
	switch kind {
	case "offline":
		return r.Offline
	case "relayed":
		return r.Relayed
	case "key-expiry":
		return r.KeyExpiry
	case "agent", "exporter":
		return r.AgentStopped
	case "raid":
		return r.RAID
	case "smart":
		return r.SMART
	case "disk":
		return r.Disk
	case "memory":
		return r.Memory
	case "cpu":
		return r.CPU
	case "check":
		return r.Checks
	case "container":
		return r.Containers
	case "unit":
		return r.Units
	case "collector":
		return r.Collectors
	case "budget":
		return r.AIBudget
	case "thread":
		return r.ThreadWaiting
	}
	return true
}

// findContainer returns the container of src's Docker reading with a name.
func findContainer(src sources, name string) (c docker.Container) {
	if src.docker == nil {
		return c
	}
	for _, c := range src.docker.Containers {
		if c.Name == name {
			return c
		}
	}
	return c
}

// ago writes a span of time back, such as "5m ago" or "3d ago".
func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d/time.Minute))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d/time.Hour))
	}
	return fmt.Sprintf("%dd ago", int(d/(24*time.Hour)))
}

// days writes a span of time to come in whole days, rounded up, or hours
// under a day.
func days(d time.Duration) string {
	if d < 24*time.Hour {
		return fmt.Sprintf("%dh", max(1, int(math.Ceil(d.Hours()))))
	}
	n := int(math.Ceil(d.Hours() / 24))
	if n == 1 {
		return "1 day"
	}
	return fmt.Sprintf("%d days", n)
}

// sizeText writes a number of bytes, such as 512 MB or 12.3 GB.
func sizeText(n uint64) string {
	const unit = 1024
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	v, i := float64(n), 0
	for v >= unit && i < len(units)-1 {
		v /= unit
		i++
	}
	if i == 0 || v >= 100 {
		return fmt.Sprintf("%.0f %s", v, units[i])
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}
