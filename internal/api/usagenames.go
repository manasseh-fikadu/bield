package api

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/manasseh-fikadu/bield/internal/control"
	"github.com/manasseh-fikadu/bield/internal/ssh"
	"github.com/manasseh-fikadu/bield/internal/store"
	"github.com/manasseh-fikadu/bield/internal/usage"
)

const (
	// nameWait is how long an answer about usage waits for a machine to say
	// what its containers are called and what its services are. The lookup goes
	// on after that, for the next answer.
	nameWait = 1500 * time.Millisecond
	// describeTimeout is how long that lookup can take for services.
	describeTimeout = 15 * time.Second
	// describedFor is how long a service's description is kept, and
	// describeRetry how long a lookup that failed isn't tried again.
	describedFor  = 10 * time.Minute
	describeRetry = time.Minute
	// ownerKept is how long Bield remembers whose a service is once samples
	// stop saying it.
	ownerKept = 24 * time.Hour
)

// nameGroups gives the containers in a sample the names Docker has for them,
// and its user services their descriptions, as far as Bield can tell. The
// processes' cgroups, which the sample is from, have neither.
func (h *handler) nameGroups(ctx context.Context, deviceID, historyID string, s *UsageSample) {
	ctx, cancel := context.WithTimeout(ctx, nameWait)
	defer cancel()
	var ids []string
	for _, g := range s.Groups {
		if g.Kind == UsageKindContainer {
			ids = append(ids, g.Name)
		}
	}
	names := h.containerNames(ctx, historyID, ids)
	units := h.describeUnits(ctx, deviceID, historyID, s)
	for i := range s.Groups {
		g := &s.Groups[i]
		g.Name = shownName(usage.Kind(g.Kind), g.Name, names)
		g.Description = units[g.Key]
	}
}

// shownName returns what to call a group, given containers' names by short ID.
func shownName(kind usage.Kind, name string, containers map[string]string) string {
	if kind != usage.KindContainer {
		return name
	}
	return cmp.Or(containers[name], name)
}

// historyContainers returns the short IDs of the containers in a history.
func historyContainers(hist usage.History) []string {
	var ids []string
	for _, c := range hist.Consumers {
		if c.Kind == usage.KindContainer {
			ids = append(ids, c.Name)
		}
	}
	return ids
}

// containerNames returns the names of a machine's containers by short ID, and
// leaves out those it can't tell. It asks Docker only about a container it
// hasn't seen, and waits nameWait at most.
func (h *handler) containerNames(ctx context.Context, historyID string, ids []string) map[string]string {
	if len(ids) == 0 {
		return nil
	}
	a, ok := h.opts.SSH.Access()[historyID]
	if historyID != store.HubID && !ok {
		return nil
	}
	host, err := h.opts.Docker.Host(historyID)
	if err != nil {
		return nil
	}
	names := host.Names(ids)
	reachable := historyID == store.HubID || (a.State == ssh.StateOK && a.Docker != nil && *a.Docker)
	if len(names) < len(ids) && reachable {
		ctx, cancel := context.WithTimeout(ctx, nameWait)
		defer cancel()
		// It keeps the short IDs if this fails, as the Docker page says why.
		_, _ = host.Containers(ctx)
		names = host.Names(ids)
	}
	tellApart(names)
	return names
}

// tellApart adds the short ID to each name that more than one container has.
// Compose gives a new container the name of the one it replaces, and a history
// can have both.
func tellApart(names map[string]string) {
	count := map[string]int{}
	for _, name := range names {
		count[name]++
	}
	for id, name := range names {
		if count[name] > 1 {
			names[id] = name + " (" + id + ")"
		}
	}
}

// describeUnits returns the descriptions of the user services in a sample, by
// the group's key.
func (h *handler) describeUnits(ctx context.Context, deviceID, historyID string, s *UsageSample) map[string]string {
	units := map[string]unitID{}
	users := map[string]string{}
	for _, p := range s.Procs {
		if p.User != "" && users[p.Group] == "" {
			users[p.Group] = p.User
		}
	}
	a := h.opts.SSH.Access()[historyID]
	for _, g := range s.Groups {
		if g.Kind == UsageKindUserService {
			// The sample only lists the biggest processes. Without one that says
			// whose service it is, it's whose it was before, or else it's taken
			// for the SSH user's, as when an admin stops it.
			user := cmp.Or(h.units.owner(historyID, g.Name, users[g.Key]), a.User)
			units[g.Key] = unitID{device: historyID, login: a.User, user: user, name: g.Name}
		}
	}
	if len(units) == 0 || a.State != ssh.StateOK {
		return nil
	}
	return h.units.get(ctx, units, func(ctx context.Context, user string, names []string) (map[string]string, error) {
		return control.Descriptions(ctx, h.opts.SSH, deviceID, user, names)
	})
}

// unitID is a user's service on a device. What Bield can find out about it
// depends on login, the SSH user.
type unitID struct{ device, login, user, name string }

// unitNotes keeps what systemd says of user services, so that a page that asks
// every few seconds costs the machine one lookup every describedFor. The zero
// value is ready to use, and it's safe for concurrent use.
type unitNotes struct {
	mu    sync.Mutex
	notes map[unitID]unitNote
	// looking has the lookups that are under way, which close their channel.
	looking map[unitID]chan struct{}
	// owners has the users that samples said services belong to, by device and
	// name.
	owners map[[2]string]unitOwner
}

type unitOwner struct {
	user  string
	until time.Time
}

type unitNote struct {
	text  string
	until time.Time
}

// owner returns whose service name is on a device: said, if the sample said it,
// or else what an earlier one said. It's empty if none has.
func (n *unitNotes) owner(device, name, said string) string {
	now := time.Now()
	key := [2]string{device, name}
	n.mu.Lock()
	defer n.mu.Unlock()
	if said == "" {
		if o := n.owners[key]; now.Before(o.until) {
			return o.user
		}
		return ""
	}
	if n.owners == nil {
		n.owners = map[[2]string]unitOwner{}
	}
	maps.DeleteFunc(n.owners, func(_ [2]string, o unitOwner) bool { return !now.Before(o.until) })
	n.owners[key] = unitOwner{user: said, until: now.Add(ownerKept)}
	return said
}

// get returns the descriptions of units, by the same keys. look finds the ones
// of a user that aren't known, and goes on if ctx ends before it's done.
func (n *unitNotes) get(ctx context.Context, units map[string]unitID,
	look func(ctx context.Context, user string, names []string) (map[string]string, error),
) map[string]string {
	now := time.Now()
	n.mu.Lock()
	if n.notes == nil {
		n.notes, n.looking = map[unitID]unitNote{}, map[unitID]chan struct{}{}
	}
	maps.DeleteFunc(n.notes, func(_ unitID, note unitNote) bool { return !now.Before(note.until) })
	waits := map[chan struct{}]bool{}
	ask := map[string][]unitID{}
	for _, u := range units {
		if _, ok := n.notes[u]; ok {
			continue
		}
		if done, ok := n.looking[u]; ok {
			waits[done] = true
			continue
		}
		ask[u.user] = append(ask[u.user], u)
	}
	for user, us := range ask {
		done := make(chan struct{})
		waits[done] = true
		names := make([]string, len(us))
		for i, u := range us {
			n.looking[u], names[i] = done, u.name
		}
		slices.Sort(names)
		go func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), describeTimeout)
			defer cancel()
			texts, err := look(ctx, user, names)
			keep := describedFor
			if err != nil {
				keep = describeRetry
			}
			n.mu.Lock()
			for _, u := range us {
				delete(n.looking, u)
				n.notes[u] = unitNote{text: texts[u.name], until: time.Now().Add(keep)}
			}
			n.mu.Unlock()
			close(done)
		}()
	}
	n.mu.Unlock()
	for done := range waits {
		select {
		case <-done:
		case <-ctx.Done():
		}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	out := map[string]string{}
	for key, u := range units {
		if note := n.notes[u]; note.text != "" {
			out[key] = note.text
		}
	}
	return out
}
