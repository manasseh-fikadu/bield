package api

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/manasseh-fikadu/bield/internal/inference"
)

// Bield's /v1 sends chat, completion and embedding requests on to a runner
// that has the model, and the runner's answer back as it comes, streamed or
// not. It does the same for OpenAI's Responses API, which Codex uses, and
// Anthropic's Messages API, which Claude Code uses. It never translates one
// API to another, so the runner needs the one that's asked for. Nothing in a
// request or its answer is logged or kept: only who sent it, to which model
// and machine, and how it ended.

// forwardPaths are the /v1 routes Bield sends on to a runner.
var forwardPaths = []string{
	"/v1/chat/completions", "/v1/completions", "/v1/embeddings", "/v1/responses",
	messagesPath, countTokensPath,
}

// The routes of Anthropic's API.
const (
	messagesPath    = "/v1/messages"
	countTokensPath = messagesPath + "/count_tokens"
)

const (
	// maxForwardBody is the largest request body /v1 sends on.
	maxForwardBody = 16 << 20
	// maxPerRunner and maxOnHub are the most requests in flight to one
	// runner, and to all of them.
	maxPerRunner = 32
	maxOnHub     = 128
	// maxBodies is the most memory that request bodies take on the hub. A
	// body leaves it as soon as the runner has it, not when the runner is
	// done answering, so only bodies on their way count.
	maxBodies = 64 << 20
	// keepBody is the largest body that's kept until the runner answers, so
	// that it can go to another machine if the first one drops it.
	keepBody = 64 << 10
	// firstRead is how much room a body gets to begin with. It gets more as
	// it comes, whatever length the caller says it has.
	firstRead = 32 << 10
	// runnerIdle is how long an unused connection to a runner is kept: less
	// than the 5 seconds after which uvicorn, Node.js and llama.cpp's server
	// close one, which could lose a request sent just then.
	runnerIdle = 4 * time.Second
	// forwardIdle is how long a runner may send nothing before Bield gives up
	// on the request.
	forwardIdle = 10 * time.Minute
	// forwardRead is how long a caller gets to send its body, so that slow
	// uploads can't keep every place on the hub.
	forwardRead = 2 * time.Minute
	// maxLoggedModel is the most bytes the log keeps of a model's name that
	// no runner has.
	maxLoggedModel = 200
)

// errIdle and errStopping are why a request to a runner was canceled.
var (
	errIdle     = errors.New("the runner sent nothing for too long")
	errStopping = errors.New("the server is stopping")
)

// A heldBody is a request body in the hub's memory, which counts towards
// maxBodies until it's released.
type heldBody struct {
	hub *atomic.Int64

	mu   sync.Mutex
	b    []byte
	held int64
}

// errNoRoom means the bodies on the hub take maxBodies already.
var errNoRoom = errors.New("no room for the request's body")

// readBody reads a request body of length bytes, or of any length if it's
// -1, and fails with errNoRoom if the hub has no room for it.
func (m *models) readBody(body io.Reader, length int64) (*heldBody, error) {
	h := &heldBody{hub: &m.bodies}
	// A byte more than the body, to find its end without growing.
	most := int64(maxForwardBody) + 1
	if length >= 0 {
		most = min(most, length+1)
	}
	for size := min(firstRead, most); ; {
		if len(h.b) == cap(h.b) {
			if len(h.b) > 0 {
				size = min(2*size, int64(maxForwardBody)+1)
				if size > most && int64(len(h.b)) < most {
					size = most
				}
			}
			if !h.hold(size) {
				h.release()
				return nil, errNoRoom
			}
			grown := make([]byte, len(h.b), size)
			copy(grown, h.b)
			h.b = grown
		}
		n, err := body.Read(h.b[len(h.b):cap(h.b)])
		h.b = h.b[:len(h.b)+n]
		if errors.Is(err, io.EOF) {
			return h, nil
		}
		if err != nil {
			h.release()
			return nil, err
		}
	}
}

// hold counts size bytes as held, or returns false if the hub has no room.
func (h *heldBody) hold(size int64) bool {
	more := size - h.held
	if h.hub.Add(more) > maxBodies {
		h.hub.Add(-more)
		return false
	}
	h.held = size
	return true
}

// bytes returns the body, or nil if it was released.
func (h *heldBody) bytes() []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.b
}

// release drops the body, once.
func (h *heldBody) release() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.hub.Add(-h.held)
	h.b, h.held = nil, 0
}

// A modelRequest is a request body /v1 sends on: a JSON object that names a
// model, with where the name is so it can be swapped for the runner's own.
type modelRequest struct {
	body       *heldBody
	model      string
	start, end int
	stream     bool
}

// readModelRequest reads a request body for /v1, in place. It returns why it
// can't be sent on if it isn't a JSON object with one string model.
func readModelRequest(held *heldBody) (modelRequest, error) {
	req := modelRequest{body: held}
	// Runners decide about repeated names and broken text, except for model.
	dec := jsontext.NewDecoder(bytes.NewBuffer(held.bytes()), jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))
	if tok, err := dec.ReadToken(); err != nil || tok.Kind() != jsontext.KindBeginObject {
		return req, errors.New("the request body must be a JSON object")
	}
	found := false
	for dec.PeekKind() == jsontext.KindString {
		tok, err := dec.ReadToken()
		if err != nil {
			return req, errors.New("the request body isn't valid JSON")
		}
		key := tok.String()
		raw, err := dec.ReadValue()
		if err != nil {
			return req, errors.New("the request body isn't valid JSON")
		}
		switch {
		case key != "model" && strings.EqualFold(key, "model"):
			// Some runners read keys in any case, and would run this model
			// instead of the one Bield picked the runner for.
			return req, errors.New("the request body must name one model, as \"model\"")
		case key == "model":
			if found {
				return req, errors.New("the request body must name one model")
			}
			if err := json.Unmarshal(raw, &req.model); err != nil {
				return req, errors.New("model must be a string")
			}
			end := int(dec.InputOffset())
			found, req.start, req.end = true, end-len(raw), end
		case key == "stream":
			_ = json.Unmarshal(raw, &req.stream)
		}
	}
	if tok, err := dec.ReadToken(); err != nil || tok.Kind() != jsontext.KindEndObject {
		return req, errors.New("the request body isn't valid JSON")
	}
	if _, err := dec.ReadToken(); !errors.Is(err, io.EOF) {
		return req, errors.New("the request body must be one JSON object")
	}
	if !found || req.model == "" {
		return req, errors.New("the request body names no model")
	}
	return req, nil
}

// errBodySent means a body was released, since a runner had all of it.
var errBodySent = errors.New("the request's body was sent already")

// withModel returns a reader of the body with the model called model
// instead, and the rest as it came, and its length. The body is released
// when all of it was read, unless it's small enough to keep.
func (req modelRequest) withModel(model string) (io.ReadCloser, int64, error) {
	b := req.body.bytes()
	if b == nil {
		return nil, 0, errBodySent
	}
	name, err := json.Marshal(model)
	if err != nil {
		return nil, 0, err
	}
	n := int64(len(b) - (req.end - req.start) + len(name))
	return &sentBody{
		held: req.body, keep: len(b) <= keepBody, left: n,
		r: io.MultiReader(bytes.NewReader(b[:req.start]), bytes.NewReader(name), bytes.NewReader(b[req.end:])),
	}, n, nil
}

// A sentBody is a body on its way to a runner. The transport closes it when
// it's done with it.
type sentBody struct {
	held *heldBody
	keep bool

	mu   sync.Mutex
	r    io.Reader
	left int64
}

func (s *sentBody) Read(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.r == nil {
		return 0, http.ErrBodyReadAfterClose
	}
	n, err := s.r.Read(p)
	s.left -= int64(n)
	return n, err
}

func (s *sentBody) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.r != nil && s.left == 0 && !s.keep {
		s.held.release()
	}
	s.r = nil
	return nil
}

// runnerPath returns the path on a runner of kind for path on Bield's /v1.
// Docker Model Runner keeps its OpenAI routes under /engines, and Anthropic's
// under /anthropic.
func runnerPath(kind, path string) string {
	switch {
	case kind != "docker-model-runner":
		return path
	case isAnthropicPath(path):
		return "/anthropic" + path
	}
	return "/engines" + path
}

// runnerLabel names a place's runner and machine for people, such as
// "Ollama on laptop".
func runnerLabel(p modelRoute) string {
	return inference.Labels[p.Kind] + " on " + p.Machine
}

// A forwarded is how a request to a runner ended.
type forwarded struct {
	status int
	// sent says Bield answered the caller, if only with the status, so
	// it can't send the request to another runner.
	sent bool
	// failed says the runner didn't answer as it should have: with an
	// error, or not at all, or it stopped midway.
	failed bool
	// unreachable says Bield couldn't send the request to the runner.
	unreachable bool
}

// forward answers a POST to one of forwardPaths, by sending the request on to
// a runner that has the model.
func (h *handler) forward(w http.ResponseWriter, r *http.Request) {
	start, status, model, machine := time.Now(), 0, "", ""
	defer func() {
		c := callerOf(r)
		h.log.Info("forwarded a model request", "caller", c.login(), "token", c.tokenName(), "model", model,
			"machine", machine, "status", status, "duration", time.Since(start).Round(time.Millisecond))
	}()
	fail := func(s int, code, msg string) {
		status = s
		gatewayError(w, r, s, code, msg)
	}
	// Before the body is read, so that no more than maxOnHub are in memory.
	leave, ok := h.models.enter()
	if !ok {
		w.Header().Set("Retry-After", "5")
		fail(http.StatusTooManyRequests, "", fmt.Sprintf("Bield is sending models %d requests already; try again in a few seconds", maxOnHub))
		return
	}
	defer leave()
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(h.forwardRead))
	body, err := h.models.readBody(http.MaxBytesReader(w, r.Body, maxForwardBody), r.ContentLength)
	if err != nil {
		if errors.Is(err, errNoRoom) {
			w.Header().Set("Retry-After", "5")
			fail(http.StatusTooManyRequests, "", "Bield is taking too many large requests; try again in a few seconds")
			return
		}
		if errors.Is(err, os.ErrDeadlineExceeded) {
			fail(http.StatusRequestTimeout, "", "the request took too long to arrive")
			return
		}
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			fail(http.StatusRequestEntityTooLarge, "", "a request to Bield's /v1 can have at most 16 MiB")
			return
		}
		fail(http.StatusBadRequest, "", "Bield couldn't read the request")
		return
	}
	defer body.release()
	_ = rc.SetReadDeadline(time.Time{})
	req, err := readModelRequest(body)
	model = strings.ToValidUTF8(req.model[:min(len(req.model), maxLoggedModel)], "")
	if err != nil {
		fail(http.StatusBadRequest, "", err.Error())
		return
	}
	t := h.modelTable(r)
	places := t.places(req.model, start)
	if len(places) == 0 {
		if off := t.unservedPlaces(req.model, start); len(off) > 0 {
			p := off[0]
			machine = p.Machine
			fail(http.StatusServiceUnavailable, "", fmt.Sprintf("%s has %s, but it's not served: %s",
				runnerLabel(p), req.model, strings.ReplaceAll(p.reason, "this machine", p.Machine)))
			return
		}
		fail(http.StatusNotFound, "model_not_found", modelNotFound(model))
		return
	}
	if h.opts.Demo {
		p := h.models.pick(places)
		model, machine = p.Model, p.Machine
		status = h.demoReply(w, r, req, p)
		return
	}
	for retried := false; ; retried = true {
		p, done, why := h.models.claim(places)
		if why != "" {
			w.Header().Set("Retry-After", "5")
			fail(http.StatusTooManyRequests, "", why)
			return
		}
		model, machine = p.Model, p.Machine
		out := h.sendTo(w, r, p, req)
		done()
		failed := 0
		if out.failed {
			failed = 1
		}
		// Counting tokens runs no model, and many runners can't, which would
		// show as a failure for every message Claude Code sends.
		if r.URL.Path != countTokensPath {
			h.opts.Inference.Count(p.Key, p.Port, p.Model, 1, failed, time.Now())
		}
		if out.sent {
			status = out.status
			return
		}
		if out.unreachable {
			// Once, only to another machine, and only with the body still here.
			var others []modelRoute
			for _, o := range places {
				if o.Key != p.Key {
					others = append(others, o)
				}
			}
			if !retried && len(others) > 0 && body.bytes() != nil {
				places = others
				continue
			}
			fail(http.StatusBadGateway, "", "Bield couldn't reach "+runnerLabel(p))
			return
		}
		switch out.status {
		case http.StatusGatewayTimeout:
			fail(out.status, "", runnerLabel(p)+" sent nothing for 10 minutes")
		case http.StatusServiceUnavailable:
			fail(out.status, "", "Bield is stopping")
		default:
			// The caller went away.
			status = out.status
		}
		return
	}
}

// enter takes one of the hub's maxOnHub places for a request until leave is
// called, or returns false if they're all taken.
func (m *models) enter() (leave func(), ok bool) {
	if m.total.Add(1) > maxOnHub {
		m.total.Add(-1)
		return nil, false
	}
	return func() { m.total.Add(-1) }, true
}

// claim picks the place to send a request to, from those with room, and
// counts the request as in flight until done is called. It returns why
// there's no room, if there isn't.
func (m *models) claim(places []modelRoute) (p modelRoute, done func(), why string) {
	var room []modelRoute
	for _, p := range places {
		if m.inFlight(p) < maxPerRunner {
			room = append(room, p)
		}
	}
	full := fmt.Sprintf("every runner with %s has %d requests under way; try again in a few seconds", places[0].Model, maxPerRunner)
	if len(room) == 0 {
		return p, nil, full
	}
	p = m.pick(room)
	done = m.begin(p)
	// Another request may have taken the last room since.
	if m.inFlight(p) > maxPerRunner {
		done()
		return p, nil, full
	}
	return p, done, ""
}

// runnerKeyCtx is the context key of the place a request to a runner goes,
// which dialRunner connects to.
type runnerKeyCtx struct{}

// newRunnerTransport returns the transport that sends requests to runners.
// It never uses a proxy from the environment, and leaves answers as the
// runner sent them, so a stream isn't held up by a decompressor.
func (h *handler) newRunnerTransport() *http.Transport {
	return &http.Transport{
		DialContext:         h.dialRunner,
		DisableCompression:  true,
		MaxIdleConnsPerHost: maxPerRunner,
		IdleConnTimeout:     runnerIdle,
	}
}

// runnerHost is the host in the URL of a request to a place, which the
// transport keeps connections by: one for each way to each runner.
func runnerHost(p modelRoute) string {
	return fmt.Sprintf("%s-%x.invalid:%d", p.Served, p.Device, p.Port)
}

// dialRunner connects to the runner of the place in ctx: on Bield's own
// machine directly, over the machine's Bield SSH connection, or at its
// tailnet address.
func (h *handler) dialRunner(ctx context.Context, _, _ string) (net.Conn, error) {
	p, ok := ctx.Value(runnerKeyCtx{}).(modelRoute)
	if !ok {
		return nil, errors.New("no runner to connect to")
	}
	local := net.JoinHostPort("127.0.0.1", strconv.Itoa(p.Port))
	switch p.Served {
	case InferenceServedLocal:
		var d net.Dialer
		return d.DialContext(ctx, "tcp", local)
	case InferenceServedSSH:
		return h.opts.SSH.DialTCP(ctx, p.Device, local)
	case InferenceServedTailnet:
		if h.opts.Dial == nil {
			return nil, errors.New("no way to connect to tailnet addresses")
		}
		d, _, ok := h.deviceByID(p.Device)
		if !ok {
			return nil, errors.New("the machine isn't on the tailnet")
		}
		for _, ip := range d.IPs {
			if ip.Is4() {
				return h.opts.Dial(ctx, "tcp", net.JoinHostPort(ip.String(), strconv.Itoa(p.Port)))
			}
		}
		return nil, errors.New("the machine has no tailnet address")
	case InferenceServedNo:
	}
	return nil, errors.New("this runner isn't served")
}

// runnerHostHeader is the Host header a runner gets: its address as the
// machine sees it, which runners that check the header accept.
func (h *handler) runnerHostHeader(p modelRoute) string {
	if p.Served == InferenceServedTailnet {
		if d, _, ok := h.deviceByID(p.Device); ok {
			for _, ip := range d.IPs {
				if ip.Is4() {
					return net.JoinHostPort(ip.String(), strconv.Itoa(p.Port))
				}
			}
		}
	}
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(p.Port))
}

// answerHeaders are the headers of a runner's answer that the caller gets.
var answerHeaders = []string{"Content-Type", "Cache-Control", "Retry-After"}

// anthropicHeaders are the headers of a request to Anthropic's API that the
// runner gets: the API's version, and the beta features the body uses.
var anthropicHeaders = []string{"Anthropic-Version", "Anthropic-Beta"}

// sendTo sends a request to the runner of p, and the answer to the caller
// as it comes, each part as soon as it does.
func (h *handler) sendTo(w http.ResponseWriter, r *http.Request, p modelRoute, req modelRequest) forwarded {
	ctx, cancel := context.WithCancelCause(context.WithValue(r.Context(), runnerKeyCtx{}, p))
	defer cancel(nil)
	idle := time.AfterFunc(h.forwardIdle, func() { cancel(errIdle) })
	defer idle.Stop()
	if h.opts.Stopping != nil {
		go func() {
			select {
			case <-h.opts.Stopping:
				cancel(errStopping)
			case <-ctx.Done():
			}
		}()
	}
	body, length, err := req.withModel(p.Model)
	if err != nil {
		return forwarded{failed: true, unreachable: true}
	}
	//nolint:gosec // G704: the address is the runner's place in the model table, which dialRunner connects to.
	out, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+runnerHost(p)+runnerPath(p.Kind, r.URL.Path), body)
	if err != nil {
		return forwarded{failed: true, unreachable: true}
	}
	out.ContentLength = length
	// For the transport to send it again if a kept connection turns out closed.
	out.GetBody = func() (io.ReadCloser, error) {
		b, _, err := req.withModel(p.Model)
		return b, err
	}
	// Only what the runner needs: never the caller's token or cookies.
	out.Host = h.runnerHostHeader(p)
	out.Header.Set("Content-Type", "application/json")
	if accept := r.Header.Get("Accept"); accept != "" {
		out.Header.Set("Accept", accept)
	}
	if isAnthropicPath(r.URL.Path) {
		for _, name := range anthropicHeaders {
			if v := r.Header.Values(name); len(v) > 0 {
				out.Header[name] = v
			}
		}
	}
	resp, err := h.runners.RoundTrip(out)
	if err != nil {
		switch cause := context.Cause(ctx); {
		case errors.Is(cause, errIdle):
			return forwarded{status: http.StatusGatewayTimeout, failed: true}
		case errors.Is(cause, errStopping):
			return forwarded{status: http.StatusServiceUnavailable}
		case r.Context().Err() != nil:
			return forwarded{status: statusClientClosed}
		}
		h.log.Warn("send a model request", "runner", runnerLabel(p), "error", err)
		return forwarded{failed: true, unreachable: true}
	}
	defer func() { _ = resp.Body.Close() }()
	for _, name := range answerHeaders {
		if v := resp.Header.Values(name); len(v) > 0 {
			w.Header()[name] = v
		}
	}
	w.WriteHeader(resp.StatusCode)
	res := forwarded{status: resp.StatusCode, sent: true, failed: resp.StatusCode >= 400}
	rc := http.NewResponseController(w)
	_ = rc.Flush()
	buf := make([]byte, 32<<10)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			idle.Reset(h.forwardIdle)
			if setWriteDeadline(rc, time.Now().Add(streamWriteTimeout)) != nil {
				return res
			}
			if _, werr := w.Write(buf[:n]); werr != nil {
				return res
			}
			if rc.Flush() != nil {
				return res
			}
		}
		switch {
		case errors.Is(err, io.EOF):
			return res
		case err != nil:
			// A runner that stops midway, or sends nothing for too long, fails
			// the request. A caller who went away doesn't.
			if cause := context.Cause(ctx); !errors.Is(cause, errStopping) && (r.Context().Err() == nil || errors.Is(cause, errIdle)) {
				res.failed = true
			}
			return res
		}
	}
}

// statusClientClosed is the status the log has for a request whose caller
// went away before the answer, as nginx's logs do.
const statusClientClosed = 499

// demoReply answers a request in a demo, which has no models to run, with a
// short reply that says so, streamed if the request asks for a stream. It
// returns the status it answered with.
func (h *handler) demoReply(w http.ResponseWriter, r *http.Request, req modelRequest, p modelRoute) int {
	switch r.URL.Path {
	case "/v1/chat/completions", "/v1/completions":
	default:
		gatewayError(w, r, http.StatusBadRequest, "demo", "this is Bield's demo, which has no models to run, so "+r.URL.Path+" has no answer")
		return http.StatusBadRequest
	}
	parts := []string{"This is Bield's demo, ", "so no model ran. ", "On your own tailnet, " + p.Model + " on " + p.Machine + " would answer here."}
	chat := r.URL.Path == "/v1/chat/completions"
	id, object, created := "cmpl-bield-demo", "text_completion", time.Now().Unix()
	if chat {
		id, object = "chatcmpl-bield-demo", "chat.completion"
	}
	choice := func(text string, done bool) map[string]any {
		c := map[string]any{"index": 0, "finish_reason": nil}
		if done {
			c["finish_reason"] = "stop"
		}
		switch {
		case chat && req.stream:
			c["delta"] = map[string]any{"role": "assistant", "content": text}
		case chat:
			c["message"] = map[string]any{"role": "assistant", "content": text}
		default:
			c["text"] = text
		}
		return c
	}
	if !req.stream {
		h.writeJSON(w, r, http.StatusOK, map[string]any{
			"id": id, "object": object, "created": created, "model": p.Model,
			"choices": []any{choice(strings.Join(parts, ""), true)},
			"usage":   map[string]int{"prompt_tokens": 0, "completion_tokens": 0, "total_tokens": 0},
		})
		return http.StatusOK
	}
	if chat {
		object = "chat.completion.chunk"
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	rc := http.NewResponseController(w)
	for i, text := range append(parts, "") {
		event, err := json.Marshal(map[string]any{
			"id": id, "object": object, "created": created, "model": p.Model,
			"choices": []any{choice(text, i == len(parts))},
		})
		if err != nil {
			break
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", event); err != nil {
			return http.StatusOK
		}
		_ = rc.Flush()
	}
	_, _ = io.WriteString(w, "data: [DONE]\n\n")
	_ = rc.Flush()
	return http.StatusOK
}
