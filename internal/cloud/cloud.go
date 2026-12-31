// Package cloud links this Bield to Bield Cloud, which tells its people when
// Bield itself goes quiet. Nothing is sent until an admin links it, and then
// only heartbeats, which hold Bield's version and the time.
package cloud

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/manasseh-fikadu/bield/internal/store"
)

// DefaultURL is where Bield Cloud is.
const DefaultURL = "https://bield-cloud.tinkerloft.app"

const (
	// kvKey is the setting in the store's kv table that holds the link, as
	// JSON, with its token.
	kvKey = "cloud"
	// answerWithin is the longest one request to Bield Cloud takes.
	answerWithin = 15 * time.Second
	// retryAfter is how soon Bield tries again after a heartbeat that didn't
	// get there. It doubles each time, up to the time between heartbeats.
	retryAfter = 20 * time.Second
	// minEvery and maxEvery bound the time between heartbeats that Bield
	// Cloud asks for.
	minEvery, maxEvery = 30 * time.Second, 15 * time.Minute
	maxAnswer          = 64 << 10
)

// The codes of Bield Cloud's errors that Bield acts on.
const (
	codeInvalid  = "code_invalid"
	codeUnlinked = "unlinked"
	codeTooMany  = "too_many_requests"
)

var (
	// ErrLinked means Bield is linked already.
	ErrLinked = errors.New("this Bield is linked to Bield Cloud already; unlink it first")
	// ErrNotLinked means there's nothing to unlink.
	ErrNotLinked = errors.New("this Bield isn't linked to Bield Cloud")
	// ErrCode means Bield Cloud doesn't take the code.
	ErrCode = errors.New("that code is wrong, already used or more than 10 minutes old; make a new one in Bield Cloud")
	// ErrTooMany means Bield Cloud refuses more codes from here for a while.
	ErrTooMany = errors.New("too many wrong codes; wait 10 minutes and make a new one in Bield Cloud")
)

// An UnavailableError means Bield Cloud couldn't be reached, or answered with
// something other than Bield expects.
type UnavailableError struct{ Err error }

func (e *UnavailableError) Error() string {
	return "Bield Cloud didn't answer as it should: " + e.Err.Error()
}

func (e *UnavailableError) Unwrap() error { return e.Err }

// A Store keeps the link and the activity log. *store.Store is one.
type Store interface {
	KV(ctx context.Context, key string) (string, bool, error)
	SetKV(ctx context.Context, key, value string) error
	AddEvents(ctx context.Context, events ...store.Event) error
}

// Options configures New.
type Options struct {
	Store   Store
	URL     string
	Version string
	// Client makes the requests. Nil is one that follows no redirects.
	Client *http.Client
	Logger *slog.Logger
}

type link struct {
	HubID        string `json:"hubId,omitempty"`
	Name         string `json:"name,omitempty"`
	Organization string `json:"organization,omitempty"`
	// Token is the secret that lets Bield send heartbeats. It only leaves
	// this package in requests to Bield Cloud.
	Token        string    `json:"token,omitempty"`
	HeartbeatURL string    `json:"heartbeatUrl,omitempty"`
	EverySeconds int       `json:"everySeconds,omitempty"`
	LinkedAt     time.Time `json:"linkedAt,omitzero"`
	LinkedBy     string    `json:"linkedBy,omitempty"`
	// EndedAt is when Bield learned that someone unlinked it in Bield Cloud.
	EndedAt time.Time `json:"endedAt,omitzero"`
}

func (l link) every() time.Duration {
	return min(max(time.Duration(l.EverySeconds)*time.Second, minEvery), maxEvery)
}

// Status says whether Bield is linked and how its heartbeats go.
type Status struct {
	URL    string
	Linked bool
	// Name is what Bield is called in Bield Cloud, and Organization whose it
	// is there, as of when it was linked.
	Name, Organization string
	LinkedAt           time.Time
	LinkedBy           string
	// SentAt is when the last heartbeat got there since Bield started, zero
	// if none has.
	SentAt time.Time
	// Err is why the last one didn't, nil if it did.
	Err error
	// EndedAt is when Bield learned that someone unlinked it in Bield Cloud,
	// zero if no one did since it was last linked.
	EndedAt time.Time
}

// A Link is this Bield's link to Bield Cloud, if it has one.
type Link struct {
	opts Options
	// changing is held while the link is made or removed.
	changing sync.Mutex
	// wake tells Run that the link changed.
	wake chan struct{}

	mu     sync.Mutex
	cur    link
	sentAt time.Time
	err    error
}

// New returns a Link. Load reads what the store has, and Run sends the
// heartbeats.
func New(opts Options) *Link {
	if opts.URL == "" {
		opts.URL = DefaultURL
	}
	opts.URL = strings.TrimSuffix(opts.URL, "/")
	if opts.Client == nil {
		opts.Client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	return &Link{opts: opts, wake: make(chan struct{}, 1)}
}

// Load reads the link from the store.
func (l *Link) Load(ctx context.Context) error {
	raw, ok, err := l.opts.Store.KV(ctx, kvKey)
	if err != nil || !ok {
		return err
	}
	var cur link
	if err := json.Unmarshal([]byte(raw), &cur); err != nil {
		return fmt.Errorf("read the link to Bield Cloud: %w", err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cur = cur
	return nil
}

// Status returns how the link is.
func (l *Link) Status() Status {
	l.mu.Lock()
	defer l.mu.Unlock()
	return Status{
		URL: l.opts.URL, Linked: l.cur.Token != "", Name: l.cur.Name, Organization: l.cur.Organization,
		LinkedAt: l.cur.LinkedAt, LinkedBy: l.cur.LinkedBy, SentAt: l.sentAt, Err: l.err, EndedAt: l.cur.EndedAt,
	}
}

// Link trades a one-time code from Bield Cloud for a token, for the admin
// called by, and starts the heartbeats.
func (l *Link) Link(ctx context.Context, code, by string) (Status, error) {
	l.changing.Lock()
	defer l.changing.Unlock()
	if l.current().Token != "" {
		return Status{}, ErrLinked
	}
	// The code works once, so an admin who leaves meanwhile doesn't lose it.
	ctx = context.WithoutCancel(ctx)
	var answer struct {
		HubID        string `json:"hub_id"`
		Name         string `json:"name"`
		Organization string `json:"organization"`
		Token        string `json:"token"`
		HeartbeatURL string `json:"heartbeat_url"`
		EverySeconds int    `json:"heartbeat_seconds"`
	}
	// Bield Cloud shows the code in a command, and people paste all of it.
	if _, after, ok := strings.Cut(code, "cloud link "); ok {
		code = after
	}
	in := map[string]string{"code": strings.TrimSpace(code), "version": l.opts.Version}
	if err := l.post(ctx, l.opts.URL+"/api/hub/v1/link", "", in, &answer); err != nil {
		if e, ok := errors.AsType[*answerError](err); ok {
			switch e.code {
			case codeInvalid:
				return Status{}, ErrCode
			case codeTooMany:
				return Status{}, ErrTooMany
			}
		}
		return Status{}, &UnavailableError{err}
	}
	next := link{
		HubID: answer.HubID, Name: answer.Name, Organization: answer.Organization, Token: answer.Token,
		HeartbeatURL: answer.HeartbeatURL, EverySeconds: answer.EverySeconds, LinkedAt: time.Now(), LinkedBy: by,
	}
	if next.Token == "" || !l.trusted(next.HeartbeatURL) {
		return Status{}, &UnavailableError{errors.New("its answer has no token, or no safe address for the heartbeats")}
	}
	if err := l.save(ctx, next); err != nil {
		_ = l.leave(ctx, next.Token)
		return Status{}, err
	}
	l.poke()
	return l.Status(), nil
}

// Unlink deletes the token, which stops the heartbeats, and then tells Bield
// Cloud. If that fails, Bield is unlinked all the same, and Unlink returns an
// UnavailableError: Bield Cloud still expects heartbeats, and will say this
// Bield went quiet until someone unlinks it there.
func (l *Link) Unlink(ctx context.Context) error {
	l.changing.Lock()
	defer l.changing.Unlock()
	token := l.current().Token
	if token == "" {
		return ErrNotLinked
	}
	ctx = context.WithoutCancel(ctx)
	if err := l.save(ctx, link{}); err != nil {
		return err
	}
	l.poke()
	if err := l.leave(ctx, token); err != nil {
		l.opts.Logger.Warn("couldn't tell Bield Cloud that this Bield is unlinked", "error", err)
		return &UnavailableError{err}
	}
	return nil
}

func (l *Link) leave(ctx context.Context, token string) error {
	err := l.post(ctx, l.opts.URL+"/api/hub/v1/unlink", token, struct{}{}, nil)
	if e, ok := errors.AsType[*answerError](err); ok && e.code == codeUnlinked {
		return nil
	}
	return err
}

// Run sends the heartbeats while Bield is linked, until ctx is done.
func (l *Link) Run(ctx context.Context) {
	retry := retryAfter
	for {
		var next <-chan time.Time
		if cur := l.current(); cur.Token != "" {
			wait := cur.every()
			if l.beat(ctx, cur) {
				retry = retryAfter
			} else {
				wait = min(retry, wait)
				retry = wait * 2
			}
			next = time.After(wait)
		}
		select {
		case <-ctx.Done():
			return
		case <-l.wake:
			retry = retryAfter
		case <-next:
		}
	}
}

func (l *Link) beat(ctx context.Context, cur link) bool {
	err := l.post(ctx, cur.HeartbeatURL, cur.Token, map[string]string{
		"version": l.opts.Version, "sent_at": time.Now().UTC().Format(time.RFC3339),
	}, nil)
	if ctx.Err() != nil {
		return false
	}
	if e, ok := errors.AsType[*answerError](err); ok && e.code == codeUnlinked {
		l.end(ctx, cur.Token)
		return false
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cur.Token != cur.Token {
		return err == nil
	}
	// One line when they stop getting there and one when they do again.
	switch {
	case err != nil && l.err == nil:
		l.opts.Logger.Warn("couldn't send a heartbeat to Bield Cloud, and trying again", "error", err)
	case err == nil && l.err != nil:
		l.opts.Logger.Info("sending heartbeats to Bield Cloud again")
	}
	l.err = err
	if err == nil {
		l.sentAt = time.Now()
	}
	return err == nil
}

// end forgets the token, since someone unlinked this Bield in Bield Cloud.
func (l *Link) end(ctx context.Context, token string) {
	l.changing.Lock()
	defer l.changing.Unlock()
	cur := l.current()
	if cur.Token != token {
		return
	}
	now := time.Now()
	if err := l.save(ctx, link{Name: cur.Name, Organization: cur.Organization, EndedAt: now}); err != nil {
		l.opts.Logger.Error("forget the link to Bield Cloud", "error", err)
		return
	}
	l.opts.Logger.Info("someone unlinked this Bield in Bield Cloud, so it stopped sending heartbeats")
	if err := l.opts.Store.AddEvents(ctx, store.Event{
		At: now, Kind: "settings", Level: "warning",
		Message: "Someone unlinked this Bield in Bield Cloud, so it stopped sending heartbeats",
	}); err != nil {
		l.opts.Logger.Warn("add to the activity log", "error", err)
	}
}

func (l *Link) current() link {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cur
}

// save makes next the link, in the store first.
func (l *Link) save(ctx context.Context, next link) error {
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err := l.opts.Store.SetKV(ctx, kvKey, string(raw)); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cur, l.sentAt, l.err = next, time.Time{}, nil
	return nil
}

func (l *Link) poke() {
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// trusted reports whether Bield may send its token to raw: only over HTTPS,
// unless Bield Cloud itself is at an http:// address, as in development.
func (l *Link) trusted(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Host != "" && u.User == nil &&
		(u.Scheme == "https" || (u.Scheme == "http" && strings.HasPrefix(l.opts.URL, "http://")))
}

// An answerError is an answer of Bield Cloud's that isn't a success.
type answerError struct {
	status  int
	code    string
	message string
}

func (e *answerError) Error() string {
	if e.message == "" {
		return fmt.Sprintf("it answered %d %s", e.status, http.StatusText(e.status))
	}
	return fmt.Sprintf("it answered %d: %s", e.status, e.message)
}

// post sends in as JSON, with the token if there's one, and decodes the
// answer into out, if it isn't nil.
func (l *Link) post(ctx context.Context, to, token string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, answerWithin)
	defer cancel()
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, to, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "bield/"+l.opts.Version)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := l.opts.Client.Do(req)
	if err != nil {
		if e, ok := errors.AsType[*url.Error](err); ok {
			err = e.Err
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("no answer from %s in %v", req.URL.Host, answerWithin)
		}
		return fmt.Errorf("can't reach %s: %w", req.URL.Host, err)
	}
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return fmt.Errorf("read the answer: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		// What isn't Bield Cloud's JSON, such as a proxy's page, says nothing
		// worth showing.
		_ = json.Unmarshal(answer, &e)
		if len(e.Error) > 300 {
			e.Error = ""
		}
		return &answerError{status: resp.StatusCode, code: e.Code, message: e.Error}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(answer, out); err != nil {
		return fmt.Errorf("read the answer: %w", err)
	}
	return nil
}
