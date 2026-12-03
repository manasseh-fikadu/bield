package desktop

import (
	"context"
	"crypto/tls"
	"encoding/asn1"
	"encoding/binary"
	"errors"
	"io"
	"net"

	"github.com/manasseh-fikadu/bield/internal/ssh"
)

// openRDP connects to the RDP server startScript answered for: GNOME
// Remote Desktop, which listens on every interface, or the krdpserver it
// started on 127.0.0.1. The hub reaches either from the machine itself,
// through SSH.
func (m *Manager) openRDP(ctx context.Context, deviceID string, proc Process, server, port string, rdp RDP) (*Session, error) {
	conn, err := m.remote.DialTCP(ctx, deviceID, net.JoinHostPort("127.0.0.1", port))
	if err != nil {
		if _, refused := errors.AsType[*ssh.SocketError](err); refused {
			reason := "KRdp stopped listening on port " + port + " as Bield connected to it"
			if server == KindGNOME {
				reason = "GNOME Remote Desktop isn't listening on port " + port + ". Check that Desktop Sharing is on in Settings, " +
					"and that sshd_config doesn't turn off AllowTcpForwarding"
			}
			return nil, &UnavailableError{Reason: reason}
		}
		return nil, err
	}
	return &Session{Conn: conn, proc: proc, rdp: &rdp}, nil
}

// waylandStartError says why startWayland stopped with code, or returns nil
// for a code that isn't its own.
func waylandStartError(code int, stderr []byte) error {
	said := func(what string) error {
		if out := trimOutput(string(stderr)); out != "" {
			what += ": " + out
		}
		return &ScriptError{Code: code, Output: what}
	}
	switch code {
	case exitWayland:
		return &UnavailableError{Reason: ReasonNoWaylandSession}
	case exitNoWayVNC:
		return &UnavailableError{Reason: "wayvnc isn't installed on this machine: install it from the device's page"}
	case exitWayVNC:
		return said("wayvnc stopped as it started")
	case exitWayVNCTimeout:
		return &ScriptError{Code: code, Output: "wayvnc didn't start in 30 seconds"}
	case exitNoGRD:
		return &UnavailableError{Reason: ReasonNoGRD}
	case exitGRDOff:
		return &UnavailableError{Reason: ReasonGRDOff}
	case exitGRDViewOnly:
		return &UnavailableError{Reason: ReasonGRDViewOnly}
	case exitNoKRDP, exitNoOpenSSL:
		return &UnavailableError{Reason: "KRdp, which Bield opens KDE's Wayland desktop with, or openssl isn't installed on this machine: install them from the device's page"}
	case exitKRDP:
		return said("KRdp stopped as it started")
	case exitKRDPTimeout:
		return said("KRdp didn't start in 30 seconds")
	}
	return nil
}

// The browser speaks RDP with IronRDP, compiled to WebAssembly, which can't
// open a TCP connection, nor do the TLS that RDP starts partway through. It
// sends its first message wrapped in an RDCleanPath request, a DER sequence
// with explicit context tags. The hub sends it to the RDP server, makes the
// TLS connection with it in the browser's place, and answers the server's
// reply and certificates in an RDCleanPath response. After that it carries
// the RDP inside TLS as it is, and the browser binds its sign-in (CredSSP)
// to the certificate's key, as a client that made the TLS itself would.

// CleanPathVersion is the RDCleanPath version IronRDP speaks.
const CleanPathVersion = 3390

// The RDCleanPath error codes Bield sends.
const (
	CleanPathGeneralError      = 1
	CleanPathNegotiationError  = 2
	CleanPathUnreachable       = 103
	CleanPathTLSHandshakeError = 105
)

// maxCleanPath is the largest RDCleanPath request Bield reads.
const maxCleanPath = 64 << 10

// cleanPathError is an RDCleanPath error.
type cleanPathError struct {
	Code int `asn1:"explicit,tag:0"`
	HTTP int `asn1:"optional,explicit,tag:1"`
}

// cleanPath is an RDCleanPath PDU, request or response.
type cleanPath struct {
	Version     int64          `asn1:"explicit,tag:0"`
	Error       cleanPathError `asn1:"optional,explicit,tag:1"`
	Destination string         `asn1:"optional,explicit,tag:2,utf8"`
	ProxyAuth   string         `asn1:"optional,explicit,tag:3,utf8"`
	ServerAuth  string         `asn1:"optional,explicit,tag:4,utf8"`
	PCB         string         `asn1:"optional,explicit,tag:5,utf8"`
	X224        []byte         `asn1:"optional,explicit,tag:6"`
	Certs       [][]byte       `asn1:"optional,explicit,tag:7"`
	ServerAddr  string         `asn1:"optional,explicit,tag:9,utf8"`
}

// A CleanPathRequest is what the browser asks for before RDP starts: Token
// says which open desktop it is (the request's proxy_auth), and X224 is
// RDP's first message, which goes to the server.
type CleanPathRequest struct {
	Token string
	X224  []byte
}

// ReadCleanPath reads the browser's RDCleanPath request.
func ReadCleanPath(r io.Reader) (CleanPathRequest, error) {
	raw, err := readDER(r)
	if err != nil {
		return CleanPathRequest{}, err
	}
	var p cleanPath
	rest, err := asn1.Unmarshal(raw, &p)
	switch {
	case err != nil:
		return CleanPathRequest{}, errors.New("the browser's RDCleanPath request isn't one: " + err.Error())
	case len(rest) > 0:
		return CleanPathRequest{}, errors.New("the browser's RDCleanPath request has bytes after it")
	case p.Version != CleanPathVersion:
		return CleanPathRequest{}, errors.New("the browser speaks another version of RDCleanPath")
	case len(p.X224) == 0 || p.PCB != "":
		return CleanPathRequest{}, errors.New("the browser asked for an RDP connection Bield doesn't make")
	}
	return CleanPathRequest{Token: p.ProxyAuth, X224: p.X224}, nil
}

// WriteCleanPathError answers the browser with an RDCleanPath error, and
// an HTTP status, which IronRDP shows, if it isn't 0.
func WriteCleanPathError(w io.Writer, code, httpStatus int) error {
	b, err := asn1.Marshal(cleanPath{Version: CleanPathVersion, Error: cleanPathError{Code: code, HTTP: httpStatus}})
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

// readDER reads one DER value, of at most maxCleanPath bytes.
func readDER(r io.Reader) ([]byte, error) {
	b := make([]byte, 2, 8)
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, err
	}
	n := int(b[1])
	if b[1]&0x80 != 0 {
		k := int(b[1] & 0x7f)
		if k == 0 || k > 3 {
			return nil, errors.New("the browser's RDCleanPath request has a length Bield doesn't read")
		}
		b = b[:2+k]
		if _, err := io.ReadFull(r, b[2:]); err != nil {
			return nil, err
		}
		n = 0
		for _, c := range b[2:] {
			n = n<<8 | int(c)
		}
	}
	if n > maxCleanPath {
		return nil, errors.New("the browser's RDCleanPath request is too long")
	}
	out := make([]byte, len(b)+n)
	copy(out, b)
	if _, err := io.ReadFull(r, out[len(b):]); err != nil {
		return nil, err
	}
	return out, nil
}

// A CleanPathError is why StartRDP couldn't connect the browser, with the
// RDCleanPath code it answered the browser with.
type CleanPathError struct {
	Code int
	Err  error
}

func (e *CleanPathError) Error() string { return e.Err.Error() }
func (e *CleanPathError) Unwrap() error { return e.Err }

// maxTPKT is the longest X.224 reply Bield reads from an RDP server.
const maxTPKT = 16 << 10

// StartRDP sends the browser's first RDP message to the server, reads its
// reply, makes the TLS connection with it, and answers the browser with
// both and the server's certificates. From then on the session's stream is
// the RDP inside TLS. It doesn't check the certificate: the connection to
// the server is inside SSH, which authenticated the machine, and the
// browser checks it signs in to the key the certificate has. Why it fails
// is a *CleanPathError, which the browser was told. ctx bounds it.
func (s *Session) StartRDP(ctx context.Context, browser io.Writer, req CleanPathRequest) error {
	if s.rdp == nil {
		return errors.New("the desktop isn't an RDP one")
	}
	var reply []byte
	fail := func(code int, err error) error {
		_ = WriteCleanPathError(browser, code, 0)
		return &CleanPathError{Code: code, Err: err}
	}
	err := within(ctx, s.Conn, func() error {
		if _, err := s.Write(req.X224); err != nil {
			return fail(CleanPathUnreachable, err)
		}
		var err error
		reply, err = readTPKT(s.Conn)
		if err != nil {
			return fail(CleanPathNegotiationError, errors.New("the RDP server didn't answer the browser's first message: "+err.Error()))
		}
		return nil
	})
	if err != nil {
		return err
	}
	// After TPKT's 4 bytes and X.224's 7 comes RDP's negotiation reply, whose
	// type 3 is a failure. IronRDP explains it from the reply itself.
	if len(reply) > 11 && reply[11] == 3 {
		b, err := asn1.Marshal(cleanPath{Version: CleanPathVersion, Error: cleanPathError{Code: CleanPathNegotiationError}, X224: reply})
		if err == nil {
			_, _ = browser.Write(b)
		}
		return &CleanPathError{Code: CleanPathNegotiationError, Err: errors.New("the RDP server turned down the security the browser offered")}
	}
	tc := tls.Client(s.Conn, &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}) //nolint:gosec // See StartRDP.
	if err := tc.HandshakeContext(ctx); err != nil {
		return fail(CleanPathTLSHandshakeError, errors.New("TLS with the RDP server failed: "+err.Error()))
	}
	var certs [][]byte
	for _, c := range tc.ConnectionState().PeerCertificates {
		certs = append(certs, c.Raw)
	}
	addr := "127.0.0.1"
	if a := s.RemoteAddr(); a != nil {
		addr = a.String()
	}
	resp, err := asn1.Marshal(cleanPath{Version: CleanPathVersion, X224: reply, Certs: certs, ServerAddr: addr})
	if err != nil {
		return fail(CleanPathGeneralError, err)
	}
	if _, err := browser.Write(resp); err != nil {
		return err
	}
	s.Conn = tc
	return nil
}

// readTPKT reads one TPKT packet, which carries X.224.
func readTPKT(r io.Reader) ([]byte, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	n := int(binary.BigEndian.Uint16(hdr[2:]))
	if hdr[0] != 3 || n < len(hdr) || n > maxTPKT {
		return nil, errors.New("it isn't TPKT")
	}
	out := make([]byte, n)
	copy(out, hdr[:])
	if _, err := io.ReadFull(r, out[len(hdr):]); err != nil {
		return nil, err
	}
	return out, nil
}

// An RDPInputWatcher reads the RDP the browser sends once TLS is up, and
// calls onInput for each key or pointer message: the fast-path input PDUs
// IronRDP sends them in. The rest, such as the acknowledgements of each
// frame it draws, are slow-path PDUs in TPKT, which say nothing of a person
// at the keyboard. If it reads something it can't frame, it stops
// watching, and Lost says so.
type RDPInputWatcher struct {
	onInput func()
	buf     []byte
	// skip is how much of the PDU it's in that it hasn't read yet.
	skip int
	lost bool
}

// NewRDPInputWatcher returns an RDPInputWatcher that calls onInput.
func NewRDPInputWatcher(onInput func()) *RDPInputWatcher {
	return &RDPInputWatcher{onInput: onInput}
}

// Lost says it stopped watching.
func (w *RDPInputWatcher) Lost() bool { return w.lost }

func (w *RDPInputWatcher) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 && !w.lost {
		if w.skip > 0 {
			k := min(w.skip, len(p))
			w.skip -= k
			p = p[k:]
			continue
		}
		w.buf = append(w.buf, p[0])
		p = p[1:]
		size, ok := w.header()
		if !ok {
			continue
		}
		if size < len(w.buf) {
			w.lost = true
			break
		}
		if w.buf[0]&3 == 0 {
			w.onInput()
		}
		w.skip = size - len(w.buf)
		w.buf = w.buf[:0]
	}
	return n, nil
}

// header returns the size of the PDU whose start is in buf, once buf holds
// its header.
func (w *RDPInputWatcher) header() (int, bool) {
	b := w.buf
	if b[0] == 3 {
		// TPKT: version 3, a reserved byte, and the length.
		if len(b) < 4 {
			return 0, false
		}
		return int(binary.BigEndian.Uint16(b[2:4])), true
	}
	if b[0]&3 != 0 {
		w.lost = true
		return 0, false
	}
	// Fast-path: the header byte, then a length of one byte, or of two if
	// the first has its top bit set.
	if len(b) < 2 {
		return 0, false
	}
	if b[1]&0x80 == 0 {
		return int(b[1]), true
	}
	if len(b) < 3 {
		return 0, false
	}
	return int(b[1]&0x7f)<<8 | int(b[2]), true
}
