package tailnet

import (
	"context"
	"net/netip"
	"time"
)

// SetEcho replaces the ICMP pings of n.
func (n *NetBird) SetEcho(echo func(context.Context, netip.Addr) (time.Duration, error)) {
	n.echo = echo
}

// SetDirectoryAges sets how old the management API's lists may get, and the
// shortest time between two reads.
func (n *NetBird) SetDirectoryAges(age, gap time.Duration) { n.maxAge, n.minGap = age, gap }

// AgeDaemon makes the daemon's last answer older by d.
func (n *NetBird) AgeDaemon(d time.Duration) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.seenAt = n.seenAt.Add(-d)
}

// NetBirdOS is netbirdOS.
var NetBirdOS = netbirdOS
