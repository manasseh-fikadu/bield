package tailnet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

// DefaultNetBirdURL is the management API of NetBird Cloud.
const DefaultNetBirdURL = "https://api.netbird.io"

const (
	apiTimeout = 10 * time.Second
	// maxAPIReply is the longest list Bield reads from the management API.
	maxAPIReply = 64 << 20
)

// errTokenRefused means the management API doesn't take Bield's token.
var errTokenRefused = errors.New("NetBird's management API refused the token in BIELD_NETBIRD_TOKEN: " +
	"it's wrong, or it expired or was deleted; make a new one for the service user in NetBird, and restart Bield with it")

// netbirdAPI reads NetBird's management API.
type netbirdAPI struct {
	base   string
	token  string
	client *http.Client
}

func newNetBirdAPI(base, token string) *netbirdAPI {
	return &netbirdAPI{
		base: strings.TrimSuffix(base, "/"), token: token,
		client: &http.Client{
			Timeout: apiTimeout,
			// The token only goes to the address it was set up for.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// apiPeer is what Bield reads of a peer in GET /api/peers.
type apiPeer struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	Hostname     string     `json:"hostname"`
	IP           string     `json:"ip"`
	IPv6         string     `json:"ipv6"`
	ConnectionIP string     `json:"connection_ip"`
	DNSLabel     string     `json:"dns_label"`
	OS           string     `json:"os"`
	UserID       string     `json:"user_id"`
	Groups       []apiGroup `json:"groups"`
	Connected    bool       `json:"connected"`
	LoginExpired bool       `json:"login_expired"`
	LastSeen     time.Time  `json:"last_seen"`
	CreatedAt    time.Time  `json:"created_at"`
}

type apiGroup struct {
	Name string `json:"name"`
}

// apiUser is what Bield reads of a user in GET /api/users.
type apiUser struct {
	ID              string `json:"id"`
	Email           string `json:"email"`
	Name            string `json:"name"`
	IsServiceUser   bool   `json:"is_service_user"`
	IsBlocked       bool   `json:"is_blocked"`
	PendingApproval bool   `json:"pending_approval"`
}

func (p apiPeer) ips() []netip.Addr {
	return appendAddr(appendAddr(nil, []byte(p.IP)), []byte(p.IPv6))
}

func (a *netbirdAPI) peers(ctx context.Context) ([]apiPeer, error) {
	var out []apiPeer
	if err := a.get(ctx, "/api/peers", &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (a *netbirdAPI) users(ctx context.Context) ([]apiUser, error) {
	var out []apiUser
	if err := a.get(ctx, "/api/users", &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (a *netbirdAPI) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Token "+a.token)
	req.Header.Set("Accept", "application/json")
	res, err := a.client.Do(req)
	if err != nil {
		return fmt.Errorf("reach NetBird's management API: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	switch {
	case res.StatusCode == http.StatusUnauthorized:
		return errTokenRefused
	case res.StatusCode == http.StatusForbidden:
		return fmt.Errorf("NetBird doesn't let Bield's token read %s; make the token for a service user with the auditor role", path)
	case res.StatusCode >= 300 && res.StatusCode < 400:
		return fmt.Errorf("%s%s redirects somewhere else; set BIELD_NETBIRD_URL to the address of NetBird's management API", a.base, path)
	case res.StatusCode != http.StatusOK:
		return fmt.Errorf("NetBird's management API answered %s for %s", res.Status, path)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxAPIReply+1))
	if err != nil {
		return fmt.Errorf("read NetBird's management API: %w", err)
	}
	if len(body) > maxAPIReply {
		return fmt.Errorf("NetBird's answer for %s is too long", path)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("%s%s isn't NetBird's management API, so check BIELD_NETBIRD_URL: %w", a.base, path, err)
	}
	return nil
}
