package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"

	"github.com/manasseh-fikadu/bield/internal/api"
)

func devicePath(device, rest string) string {
	return "/api/devices/" + url.PathEscape(device) + rest
}

func containerPath(device, cid, rest string) string {
	return devicePath(device, "/docker/containers/"+url.PathEscape(cid)+rest)
}

// Alerts returns the alerts that resolved, the latest opened first, a page at
// a time. before is the ID to list from, or 0, and limit the page size, or 0
// for the default. The ones that are open are in the Snapshot.
func (c *Client) Alerts(ctx context.Context, before int64, limit int) (l api.AlertList, err error) {
	q := url.Values{}
	if before > 0 {
		q.Set("before", strconv.FormatInt(before, 10))
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	return l, c.do(ctx, http.MethodGet, "/api/alerts", q, nil, &l)
}

// Alert returns one alert, open or resolved.
func (c *Client) Alert(ctx context.Context, id int64) (a api.Alert, err error) {
	return a, c.do(ctx, http.MethodGet, "/api/alerts/"+strconv.FormatInt(id, 10), nil, nil, &a)
}

func alertPath(id int64, rest string) string {
	return "/api/alerts/" + strconv.FormatInt(id, 10) + rest
}

// AckAlert acknowledges an open alert.
func (c *Client) AckAlert(ctx context.Context, id int64) (a api.Alert, err error) {
	return a, c.do(ctx, http.MethodPut, alertPath(id, "/ack"), nil, nil, &a)
}

// UnackAlert takes back the acknowledgement of an alert.
func (c *Client) UnackAlert(ctx context.Context, id int64) (a api.Alert, err error) {
	return a, c.do(ctx, http.MethodDelete, alertPath(id, "/ack"), nil, nil, &a)
}

// SnoozeAlert hides an open alert for some minutes.
func (c *Client) SnoozeAlert(ctx context.Context, id int64, minutes int) (a api.Alert, err error) {
	return a, c.do(ctx, http.MethodPut, alertPath(id, "/snooze"), nil, api.SnoozeAlert{Minutes: minutes}, &a)
}

// WakeAlert ends an alert's snooze.
func (c *Client) WakeAlert(ctx context.Context, id int64) (a api.Alert, err error) {
	return a, c.do(ctx, http.MethodDelete, alertPath(id, "/snooze"), nil, nil, &a)
}

// NoteAlert writes a note on an alert.
func (c *Client) NoteAlert(ctx context.Context, id int64, text string) (n api.AlertNote, err error) {
	return n, c.do(ctx, http.MethodPost, alertPath(id, "/notes"), nil, api.AddNote{Text: text}, &n)
}

// EventsQuery picks events from the activity log. Its zero value picks the
// latest page.
type EventsQuery struct {
	// Before and After, if they're above 0, pick the events with an ID below
	// or above them.
	Before, After int64
	// Kind and Device pick the events of a kind, or about a device.
	Kind, Device string
	// Limit is the page size, or 0 for the default.
	Limit int
}

// Events returns a page of the activity log, the newest first.
func (c *Client) Events(ctx context.Context, e EventsQuery) (l api.EventList, err error) {
	q := url.Values{}
	if e.Before > 0 {
		q.Set("before", strconv.FormatInt(e.Before, 10))
	}
	if e.After > 0 {
		q.Set("after", strconv.FormatInt(e.After, 10))
	}
	if e.Kind != "" {
		q.Set("kind", e.Kind)
	}
	if e.Device != "" {
		q.Set("device", e.Device)
	}
	if e.Limit > 0 {
		q.Set("limit", strconv.Itoa(e.Limit))
	}
	return l, c.do(ctx, http.MethodGet, "/api/events", q, nil, &l)
}

// RecentChecks returns the latest results of every check, by check ID.
func (c *Client) RecentChecks(ctx context.Context) (r api.RecentResults, err error) {
	return r, c.do(ctx, http.MethodGet, "/api/checks/recent", nil, nil, &r)
}

// CheckHistory returns what a check measured over a range: 1h, 6h, 24h or 7d.
func (c *Client) CheckHistory(ctx context.Context, id, rng string) (h api.CheckHistory, err error) {
	return h, c.do(ctx, http.MethodGet, "/api/checks/"+url.PathEscape(id)+"/history", rangeQuery(rng), nil, &h)
}

// AddCheck adds a check.
func (c *Client) AddCheck(ctx context.Context, in api.CheckInput) (ch api.Check, err error) {
	return ch, c.do(ctx, http.MethodPost, "/api/checks", nil, in, &ch)
}

// ChangeCheck replaces a check.
func (c *Client) ChangeCheck(ctx context.Context, id string, in api.CheckInput) (ch api.Check, err error) {
	return ch, c.do(ctx, http.MethodPut, "/api/checks/"+url.PathEscape(id), nil, in, &ch)
}

// DeleteCheck deletes a check.
func (c *Client) DeleteCheck(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/api/checks/"+url.PathEscape(id), nil, nil, nil)
}

// RunCheck runs a check now, and returns what happened.
func (c *Client) RunCheck(ctx context.Context, id string) (r api.CheckResult, err error) {
	return r, c.do(ctx, http.MethodPost, "/api/checks/"+url.PathEscape(id)+"/run", nil, nil, &r)
}

func rangeQuery(rng string) url.Values {
	if rng == "" {
		return nil
	}
	return url.Values{"range": {rng}}
}

// DeviceHistory returns a device's metrics over a range: 1h, 6h, 24h or 7d.
func (c *Client) DeviceHistory(ctx context.Context, device, rng string) (h api.DeviceHistory, err error) {
	return h, c.do(ctx, http.MethodGet, devicePath(device, "/history"), rangeQuery(rng), nil, &h)
}

// DeviceUsage returns what uses a device's CPU and memory now.
func (c *Client) DeviceUsage(ctx context.Context, device string) (u api.DeviceUsage, err error) {
	return u, c.do(ctx, http.MethodGet, devicePath(device, "/usage"), nil, nil, &u)
}

// SetDeviceSettings replaces the settings of a device.
func (c *Client) SetDeviceSettings(ctx context.Context, device string, in api.SetDeviceSettings) (s api.DeviceSettings, err error) {
	return s, c.do(ctx, http.MethodPut, devicePath(device, "/settings"), nil, in, &s)
}

// DockerOverview sums up the Docker on a device.
func (c *Client) DockerOverview(ctx context.Context, device string) (o api.DockerOverview, err error) {
	return o, c.do(ctx, http.MethodGet, devicePath(device, "/docker/overview"), nil, nil, &o)
}

// DockerContainers lists the containers on a device.
func (c *Client) DockerContainers(ctx context.Context, device string) (l api.DockerContainerList, err error) {
	return l, c.do(ctx, http.MethodGet, devicePath(device, "/docker/containers"), nil, nil, &l)
}

// DockerImages lists the images on a device.
func (c *Client) DockerImages(ctx context.Context, device string) (l []api.DockerImage, err error) {
	return l, c.do(ctx, http.MethodGet, devicePath(device, "/docker/images"), nil, nil, &l)
}

// DockerVolumes lists the volumes on a device.
func (c *Client) DockerVolumes(ctx context.Context, device string) (l []api.DockerVolume, err error) {
	return l, c.do(ctx, http.MethodGet, devicePath(device, "/docker/volumes"), nil, nil, &l)
}

// DockerNetworks lists the networks on a device.
func (c *Client) DockerNetworks(ctx context.Context, device string) (l []api.DockerNetwork, err error) {
	return l, c.do(ctx, http.MethodGet, devicePath(device, "/docker/networks"), nil, nil, &l)
}

// DockerAction starts, stops or restarts a container. allowProtected
// confirms stopping or restarting one that runs Bield or Tailscale.
func (c *Client) DockerAction(ctx context.Context, device, cid, action string, allowProtected bool) (r api.DockerActionResult, err error) {
	switch action {
	case "start", "stop", "restart":
	default:
		return r, errors.New("a container can be started, stopped or restarted")
	}
	var in any
	if allowProtected {
		in = api.DockerActionOptions{AllowProtected: true}
	}
	return r, c.do(ctx, http.MethodPost, containerPath(device, cid, "/"+action), nil, in, &r)
}

// Disk lists a device's file systems.
func (c *Client) Disk(ctx context.Context, device string) (o api.DiskOverview, err error) {
	return o, c.do(ctx, http.MethodGet, devicePath(device, "/disk"), nil, nil, &o)
}

// DiskUsage sizes the folders in a folder on a device. fresh scans again
// instead of taking a scan Bield kept.
func (c *Client) DiskUsage(ctx context.Context, device, path string, fresh bool) (f api.DiskFolder, err error) {
	q := url.Values{"path": {path}}
	if fresh {
		q.Set("fresh", "1")
	}
	return f, c.do(ctx, http.MethodGet, devicePath(device, "/disk/usage"), q, nil, &f)
}

// ServiceAction stops or restarts a systemd service on a device.
func (c *Client) ServiceAction(ctx context.Context, device, action string, a api.ServiceAction) (r api.ServiceActionResult, err error) {
	switch action {
	case "stop", "restart":
	default:
		return r, errors.New("a service can be stopped or restarted")
	}
	return r, c.do(ctx, http.MethodPost, devicePath(device, "/services/"+action), nil, a, &r)
}

// StopProcess stops a process on a device that Bield saw in its latest
// sample of what runs there.
func (c *Client) StopProcess(ctx context.Context, device string, pid int, s api.ProcessStop) (r api.ProcessStopResult, err error) {
	return r, c.do(ctx, http.MethodPost, devicePath(device, "/processes/"+strconv.Itoa(pid)+"/stop"), nil, s, &r)
}

// LogOptions say which of a container's logs to read.
type LogOptions struct {
	// Follow keeps the stream open for new lines.
	Follow bool
	// Tail is how many of the last lines to start with. 0 is Bield's default,
	// which is all of them unless Follow is set, and -1 is all of them.
	Tail int
	// Since is how far back to read, such as "10m" or an RFC 3339 time.
	Since string
	// Stdout and Stderr pick the streams. Neither set means both.
	Stdout, Stderr bool
}

// DockerLogs calls fn with each batch of a container's log lines, until the
// log ends, fn returns an error or ctx is done. It returns Docker's reason
// for ending, such as "End of log", or an error if the stream broke.
func (c *Client) DockerLogs(ctx context.Context, device, cid string, o LogOptions, fn func([]api.DockerLogLine) error) (string, error) {
	q := url.Values{}
	if !o.Follow {
		q.Set("follow", "0")
	}
	switch {
	case o.Tail > 0:
		q.Set("tail", strconv.Itoa(o.Tail))
	case o.Tail < 0:
		q.Set("tail", "all")
	}
	if o.Since != "" {
		q.Set("since", o.Since)
	}
	if o.Stdout != o.Stderr {
		if !o.Stdout {
			q.Set("stdout", "0")
		} else {
			q.Set("stderr", "0")
		}
	}
	var reason string
	err := c.stream(ctx, containerPath(device, cid, "/logs"), q, func(ev Event) error {
		switch ev.Name {
		case "lines":
			var lines []api.DockerLogLine
			if err := json.Unmarshal(ev.Data, &lines); err != nil {
				return err
			}
			return fn(lines)
		case "end":
			var end api.DockerStreamEnd
			if err := json.Unmarshal(ev.Data, &end); err != nil {
				return err
			}
			reason = end.Reason
		case "failure":
			var f api.DockerStreamFailure
			if err := json.Unmarshal(ev.Data, &f); err != nil {
				return err
			}
			return errors.New(f.Message)
		}
		return nil
	})
	return reason, err
}

// NewEnrollmentCode makes a code that enrolls one machine's agent, and the
// command that installs the agent with it.
func (c *Client) NewEnrollmentCode(ctx context.Context) (code api.AgentCode, err error) {
	return code, c.do(ctx, http.MethodPost, "/api/agent/codes", nil, nil, &code)
}

// Settings returns Bield's settings.
func (c *Client) Settings(ctx context.Context) (s api.SettingsView, err error) {
	return s, c.do(ctx, http.MethodGet, "/api/settings", nil, nil, &s)
}

// Upgrade asks Bield to install the newer release that's out, with the
// bield-upgrade service install.sh sets up. Bield restarts when it's done.
func (c *Client) Upgrade(ctx context.Context) (u api.HubUpdate, err error) {
	return u, c.do(ctx, http.MethodPost, "/api/upgrade", nil, nil, &u)
}

// Rollback asks Bield to go back to the version from before its last upgrade,
// with the bield-rollback service install.sh sets up. Bield restarts.
func (c *Client) Rollback(ctx context.Context) (u api.HubUpgrade, err error) {
	return u, c.do(ctx, http.MethodPost, "/api/rollback", nil, nil, &u)
}

// Cloud returns whether Bield is linked to Bield Cloud.
func (c *Client) Cloud(ctx context.Context) (l api.CloudLink, err error) {
	return l, c.do(ctx, http.MethodGet, "/api/cloud", nil, nil, &l)
}

// LinkCloud links Bield to Bield Cloud with a one-time code made there.
func (c *Client) LinkCloud(ctx context.Context, code string) (l api.CloudLink, err error) {
	return l, c.do(ctx, http.MethodPost, "/api/cloud/link", nil, api.CloudCode{Code: code}, &l)
}

// UnlinkCloud stops the heartbeats to Bield Cloud and deletes its token.
func (c *Client) UnlinkCloud(ctx context.Context) (u api.CloudUnlinked, err error) {
	return u, c.do(ctx, http.MethodDelete, "/api/cloud/link", nil, nil, &u)
}

// WatchAllCoding turns watching the AI tools on for every machine that has an
// agent, or off for every machine that's watched, and says how many machines
// it changed.
func (c *Client) WatchAllCoding(ctx context.Context, on bool) (w api.WatchedCoding, err error) {
	return w, c.do(ctx, http.MethodPost, "/api/coding/watch", nil, api.WatchAllCoding{Enabled: on}, &w)
}

// ThreadsQuery picks threads. Its zero value picks all of them.
type ThreadsQuery struct {
	// State is working, waiting or idle, Tool a coding tool, such as claude,
	// and Device a device's ID. Q picks those whose title or project has it
	// in.
	State, Tool, Device, Q string
}

// Threads returns the live threads of the coding tools on every machine, the
// newest activity first.
func (c *Client) Threads(ctx context.Context, t ThreadsQuery) (l api.ThreadList, err error) {
	q := url.Values{}
	for k, v := range map[string]string{"state": t.State, "tool": t.Tool, "device": t.Device, "q": t.Q} {
		if v != "" {
			q.Set(k, v)
		}
	}
	return l, c.do(ctx, http.MethodGet, "/api/threads", q, nil, &l)
}

// StopThread sends the process of a thread on a device SIGTERM, or SIGKILL
// if a SIGTERM in the last 10 minutes didn't stop it, and says whether it
// was still running 5 seconds later.
func (c *Client) StopThread(ctx context.Context, device, id string) (r api.ThreadStopResult, err error) {
	path := "/api/threads/" + url.PathEscape(device) + "/" + url.PathEscape(id) + "/stop"
	return r, c.do(ctx, http.MethodPost, path, nil, nil, &r)
}

// Inference returns the model runners on every machine, or on the device
// with an ID if it isn't "".
func (c *Client) Inference(ctx context.Context, device string) (l api.InferenceList, err error) {
	q := url.Values{}
	if device != "" {
		q.Set("device", device)
	}
	return l, c.do(ctx, http.MethodGet, "/api/inference", q, nil, &l)
}

// InferenceAction starts or stops the model runner on a port of a device, if
// it's a systemd service or a Docker container. a says which one it is, from
// its InferenceRunner.
func (c *Client) InferenceAction(ctx context.Context, device string, port int, action string, a api.InferenceAction) (r api.InferenceActionResult, err error) {
	switch action {
	case "start", "stop":
	default:
		return r, errors.New("a model runner can be started or stopped")
	}
	return r, c.do(ctx, http.MethodPost, devicePath(device, "/inference/"+strconv.Itoa(port)+"/"+action), nil, a, &r)
}

// ChangeSettings changes the settings it names, and returns all of them.
func (c *Client) ChangeSettings(ctx context.Context, in api.ChangeSettings) (s api.SettingsView, err error) {
	return s, c.do(ctx, http.MethodPatch, "/api/settings", nil, in, &s)
}

// Access returns who has a role in Bield, and who else can view it.
func (c *Client) Access(ctx context.Context) (a api.Access, err error) {
	return a, c.do(ctx, http.MethodGet, "/api/access", nil, nil, &a)
}

// SetRole gives a Tailscale login a role.
func (c *Client) SetRole(ctx context.Context, login string, role api.Role) (a api.Access, err error) {
	return a, c.do(ctx, http.MethodPut, "/api/access/users/"+url.PathEscape(login), nil, api.SetRole{Role: role}, &a)
}

// RemoveRole takes a login's role away.
func (c *Client) RemoveRole(ctx context.Context, login string) (a api.Access, err error) {
	return a, c.do(ctx, http.MethodDelete, "/api/access/users/"+url.PathEscape(login), nil, nil, &a)
}

// SetWhoCanView changes who can view Bield besides the users with a role.
func (c *Client) SetWhoCanView(ctx context.Context, who api.WhoCanView) (a api.Access, err error) {
	return a, c.do(ctx, http.MethodPatch, "/api/access", nil, api.ChangeAccess{WhoCanView: who}, &a)
}

// Tokens returns the API tokens. Only a person can ask, not a token.
func (c *Client) Tokens(ctx context.Context) (ts []api.APIToken, err error) {
	return ts, c.do(ctx, http.MethodGet, "/api/tokens", nil, nil, &ts)
}

// NewToken makes an API token, and returns it with its secret, which Bield
// shows only this once.
func (c *Client) NewToken(ctx context.Context, t api.NewAPIToken) (r api.NewAPITokenResult, err error) {
	return r, c.do(ctx, http.MethodPost, "/api/tokens", nil, t, &r)
}

// RevokeToken revokes the API token with id at once.
func (c *Client) RevokeToken(ctx context.Context, id int64) error {
	return c.do(ctx, http.MethodDelete, "/api/tokens/"+strconv.FormatInt(id, 10), nil, nil, nil)
}

// ListFiles lists a folder on a device. Without a path, it's the home folder
// of the user Bield logs in as.
func (c *Client) ListFiles(ctx context.Context, device, path string) (l api.FileListing, err error) {
	q := url.Values{}
	if path != "" {
		q.Set("path", path)
	}
	return l, c.do(ctx, http.MethodGet, devicePath(device, "/files/list"), q, nil, &l)
}

// StatFile returns what a path on a device is.
func (c *Client) StatFile(ctx context.Context, device, path string) (s api.FileStat, err error) {
	return s, c.do(ctx, http.MethodGet, devicePath(device, "/files/stat"), url.Values{"path": {path}}, nil, &s)
}

// ReadFile opens a file on a device. The caller closes it.
func (c *Client) ReadFile(ctx context.Context, device, path string) (io.ReadCloser, error) {
	req, err := c.request(ctx, http.MethodGet, devicePath(device, "/files/raw"), url.Values{"path": {path}}, nil, "")
	if err != nil {
		return nil, err
	}
	req.Header.Del("Accept")
	resp, err := c.send(req)
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

// UploadFile writes r to a new file called name in the folder dir on a
// device. A conflict is "fail", "overwrite" or "rename", and "" is fail.
func (c *Client) UploadFile(ctx context.Context, device, dir, name, conflict string, r io.Reader) (u api.FileUpload, err error) {
	q := url.Values{"dir": {dir}, "name": {name}}
	if conflict != "" {
		q.Set("conflict", conflict)
	}
	req, err := c.request(ctx, http.MethodPut, devicePath(device, "/files/upload"), q, r, "application/octet-stream")
	if err != nil {
		return u, err
	}
	// A proxy that doesn't take files this big can only refuse one at the
	// start if it knows the size. The limit is for a file that grows.
	if size := fileSize(r); size > 0 {
		req.Body, req.ContentLength = io.NopCloser(io.LimitReader(r, size)), size
	}
	return u, c.finish(req, &u)
}

// fileSize returns how much is left to read of r, or 0 if r isn't a regular
// file.
func fileSize(r io.Reader) int64 {
	f, ok := r.(*os.File)
	if !ok {
		return 0
	}
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return 0
	}
	at, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return 0
	}
	return fi.Size() - at
}

// WriteFile saves r as the text of a file on a device, which Bield limits to
// a size an editor can open. With create, a file that isn't there is made.
func (c *Client) WriteFile(ctx context.Context, device, path string, create bool, r io.Reader) (e api.FileEntry, err error) {
	q := url.Values{"path": {path}}
	if create {
		q.Set("create", "1")
	}
	req, err := c.request(ctx, http.MethodPut, devicePath(device, "/files/write"), q, r, "application/octet-stream")
	if err != nil {
		return e, err
	}
	return e, c.finish(req, &e)
}

// finish sends req and decodes the JSON answer into out.
func (c *Client) finish(req *http.Request, out any) error {
	resp, err := c.send(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	return json.NewDecoder(resp.Body).Decode(out)
}

func editorPath(device, rest string) string { return devicePath(device, "/editor"+rest) }

// Editor returns what a device has of VS Code. Bield asks the device over
// SSH.
func (c *Client) Editor(ctx context.Context, device string) (e api.DeviceEditor, err error) {
	return e, c.do(ctx, http.MethodGet, editorPath(device, ""), nil, nil, &e)
}

// InstallEditor starts installing code-server on a device, or updating it.
// The install goes on in the background, and Editor says when it's over.
func (c *Client) InstallEditor(ctx context.Context, device string) (j api.EditorInstall, err error) {
	return j, c.do(ctx, http.MethodPost, editorPath(device, "/install"), nil, nil, &j)
}

// StartEditor starts code-server on a device, unless it runs, and returns
// where to open the editor.
func (c *Client) StartEditor(ctx context.Context, device string) (o api.EditorOpen, err error) {
	return o, c.do(ctx, http.MethodPost, editorPath(device, "/start"), nil, nil, &o)
}

// StopEditor stops code-server on a device, which closes it for everyone
// who has it open.
func (c *Client) StopEditor(ctx context.Context, device string) error {
	return c.do(ctx, http.MethodPost, editorPath(device, "/stop"), nil, nil, nil)
}

// RemoveEditor deletes code-server from a device, with its settings and
// extensions unless keepData.
func (c *Client) RemoveEditor(ctx context.Context, device string, keepData bool) (r api.EditorRun, err error) {
	var q url.Values
	if keepData {
		q = url.Values{"keep": {"data"}}
	}
	return r, c.do(ctx, http.MethodDelete, editorPath(device, ""), q, nil, &r)
}

func desktopPath(device, rest string) string { return devicePath(device, "/desktop"+rest) }

// Desktop returns whether a device's desktop can open, and who has it open.
// Bield asks the device over SSH.
func (c *Client) Desktop(ctx context.Context, device string) (d api.DeviceDesktop, err error) {
	return d, c.do(ctx, http.MethodGet, desktopPath(device, ""), nil, nil, &d)
}

// SetDesktop turns a device's desktop on or off. Turning it off closes the
// desktops open on it.
func (c *Client) SetDesktop(ctx context.Context, device string, on bool) (s api.SetDesktop, err error) {
	return s, c.do(ctx, http.MethodPut, desktopPath(device, ""), nil, api.SetDesktop{Enabled: on}, &s)
}

// SetDesktopVNC saves the password of a Windows machine's VNC server, so its
// desktop opens through it rather than Remote Desktop.
func (c *Client) SetDesktopVNC(ctx context.Context, device, password string) (v api.DesktopVNC, err error) {
	return v, c.do(ctx, http.MethodPut, desktopPath(device, "/vnc"), nil, api.SetDesktopVNC{Password: password}, &v)
}

// RemoveDesktopVNC forgets a Windows machine's VNC password, so its desktop
// opens through Remote Desktop again.
func (c *Client) RemoveDesktopVNC(ctx context.Context, device string) (r api.DesktopVNCRemove, err error) {
	return r, c.do(ctx, http.MethodDelete, desktopPath(device, "/vnc"), nil, nil, &r)
}

// InstallDesktop installs x11vnc on a device, or a virtual desktop if no
// one is logged in to a desktop there, or returns the command for an admin
// to run there if Bield can't.
func (c *Client) InstallDesktop(ctx context.Context, device string) (i api.DesktopInstall, err error) {
	return i, c.do(ctx, http.MethodPost, desktopPath(device, "/install"), nil, nil, &i)
}

// InstallDesktopVideo has a device download bield-desktop, so its desktop
// comes as video.
func (c *Client) InstallDesktopVideo(ctx context.Context, device string) (i api.DesktopVideoInstall, err error) {
	return i, c.do(ctx, http.MethodPost, desktopPath(device, "/video"), nil, nil, &i)
}

// RemoveDesktopVideo deletes bield-desktop from a device, so its desktop comes
// through VNC again.
func (c *Client) RemoveDesktopVideo(ctx context.Context, device string) (r api.DesktopVideoRemove, err error) {
	return r, c.do(ctx, http.MethodDelete, desktopPath(device, "/video"), nil, nil, &r)
}

// StopDesktop stops a device's virtual desktop, with every program open on
// it.
func (c *Client) StopDesktop(ctx context.Context, device string) (s api.DesktopStop, err error) {
	return s, c.do(ctx, http.MethodPost, desktopPath(device, "/stop"), nil, nil, &s)
}

// RemoveVirtualDesktop stops a device's virtual desktop, uninstalls the
// packages Bield installed for it, and removes its files.
func (c *Client) RemoveVirtualDesktop(ctx context.Context, device string) (r api.DesktopRemove, err error) {
	return r, c.do(ctx, http.MethodDelete, desktopPath(device, "/virtual"), nil, nil, &r)
}

// AgentRollout returns the latest update of the agents of many machines, or
// taking them back, or nil if there's none.
func (c *Client) AgentRollout(ctx context.Context) (r *api.AgentRollout, err error) {
	return r, c.do(ctx, http.MethodGet, "/api/agents/rollout", nil, nil, &r)
}

// StartAgentRollout updates the agents of many machines, or takes them back.
func (c *Client) StartAgentRollout(ctx context.Context, set api.SetAgentRollout) (r *api.AgentRollout, err error) {
	return r, c.do(ctx, http.MethodPost, "/api/agents/rollout", nil, set, &r)
}
