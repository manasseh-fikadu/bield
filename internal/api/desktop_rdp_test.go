package api_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/asn1"
	"encoding/binary"
	"encoding/json"
	"io"
	"math/big"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/manasseh-fikadu/bield/internal/api"
)

const gnomeStatus = "system=Linux\nuser=alice\ntype=wayland\ndisplay=\nowner=alice\npm=apt-get\nsudo=1\n" +
	"kind=gnome\ndesktop=GNOME\nwayland=1\nhas=grdctl\ngrd=enabled\ngrdport=3389\ngrdcreds=1\n"

// cleanPath mirrors the RDCleanPath PDU, as IronRDP sends and reads it.
type cleanPath struct {
	Version int64 `asn1:"explicit,tag:0"`
	Error   struct {
		Code int `asn1:"explicit,tag:0"`
		HTTP int `asn1:"optional,explicit,tag:1"`
	} `asn1:"optional,explicit,tag:1"`
	Destination string   `asn1:"optional,explicit,tag:2,utf8"`
	ProxyAuth   string   `asn1:"optional,explicit,tag:3,utf8"`
	X224        []byte   `asn1:"optional,explicit,tag:6"`
	Certs       [][]byte `asn1:"optional,explicit,tag:7"`
	ServerAddr  string   `asn1:"optional,explicit,tag:9,utf8"`
}

var (
	x224Request = []byte{3, 0, 0, 19, 14, 0xe0, 0, 0, 0, 0, 0, 1, 0, 8, 0, 3, 0, 0, 0}
	x224Confirm = []byte{3, 0, 0, 19, 14, 0xd0, 0, 0, 0x12, 0x34, 0, 2, 0, 8, 0, 2, 0, 0, 0}
)

// gnomeRDP is a fake GNOME Remote Desktop on port 3389: it answers the
// X.224 request, makes TLS with cert, and echoes.
func gnomeRDP(cert tls.Certificate) func(net.Conn) {
	return func(conn net.Conn) {
		defer func() { _ = conn.Close() }()
		head := make([]byte, 4)
		if _, err := io.ReadFull(conn, head); err != nil {
			return
		}
		if _, err := io.CopyN(io.Discard, conn, int64(binary.BigEndian.Uint16(head[2:]))-4); err != nil {
			return
		}
		if _, err := conn.Write(x224Confirm); err != nil {
			return
		}
		tc := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
		_, _ = io.Copy(tc, tc)
	}
}

func testCert(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func newGNOMEEnv(t *testing.T) (*desktopEnv, tls.Certificate) {
	t.Helper()
	e := newDesktopEnv(t)
	cert := testCert(t)
	e.laptop.status, e.laptop.rdp = gnomeStatus, true
	e.sshd.HandlePort("127.0.0.1:3389", gnomeRDP(cert))
	e.setUp(t)
	e.turn(t, true)
	return e, cert
}

func openRDP(t *testing.T, e *desktopEnv) api.DesktopRDP {
	t.Helper()
	rec := send(t, e.h, http.MethodPost, "/api/devices/laptop/desktop/rdp", laptopIP, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("POST desktop/rdp = %d %s", rec.Code, rec.Body)
	}
	var out api.DesktopRDP
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// dialRDP opens the RDP WebSocket as alice, as IronRDP does, and sends its
// RDCleanPath request with token. It returns the response.
func dialRDP(t *testing.T, e *desktopEnv, token string) (cleanPath, *websocket.Conn) {
	t.Helper()
	if !e.served {
		ln, _, err := e.tn.Listen(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		srv := &http.Server{Handler: e.h, ReadHeaderTimeout: time.Second}
		go func() { _ = srv.Serve(ln) }()
		t.Cleanup(func() { _ = srv.Close() })
		e.served = true
	}
	client := e.tn.Client(laptopIP)
	t.Cleanup(client.CloseIdleConnections)
	//nolint:bodyclose // The WebSocket owns the response's body.
	conn, _, err := websocket.Dial(t.Context(), "ws://"+bieldHost+"/api/devices/laptop/desktop/rdp", &websocket.DialOptions{
		HTTPClient: client, HTTPHeader: http.Header{"Origin": {bieldOrigin}}, Subprotocols: []string{"binary"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	req, err := asn1.Marshal(cleanPath{Version: 3390, Destination: "laptop", ProxyAuth: token, X224: x224Request})
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Write(t.Context(), websocket.MessageBinary, req); err != nil {
		t.Fatal(err)
	}
	_, msg, err := conn.Read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var resp cleanPath
	if rest, err := asn1.Unmarshal(msg, &resp); err != nil || len(rest) > 0 {
		t.Fatalf("the response: %v, %d bytes after it", err, len(rest))
	}
	return resp, conn
}

func TestDesktop_rdp(t *testing.T) {
	t.Parallel()
	e, cert := newGNOMEEnv(t)
	creds := openRDP(t, e)
	if creds.Username != "alice" || creds.Password != "a password" || len(creds.Token) < 16 {
		t.Errorf("POST desktop/rdp = %+v", creds)
	}
	resp, conn := dialRDP(t, e, creds.Token)
	if resp.Error.Code != 0 || !bytes.Equal(resp.X224, x224Confirm) {
		t.Fatalf("the response is %+v", resp)
	}
	if len(resp.Certs) != 1 || !bytes.Equal(resp.Certs[0], cert.Certificate[0]) {
		t.Errorf("the response has %d certificates, want GNOME's", len(resp.Certs))
	}
	nc := websocket.NetConn(context.Background(), conn, websocket.MessageBinary)
	if _, err := io.WriteString(nc, "ping"); err != nil {
		t.Fatal(err)
	}
	echo := make([]byte, 4)
	if _, err := io.ReadFull(nc, echo); err != nil || string(echo) != "ping" {
		t.Errorf("through TLS, GNOME echoed %q, %v", echo, err)
	}
	if got := e.desktop(t).OpenBy; !slices.Equal(got, []string{alice}) {
		t.Errorf("OpenBy = %q", got)
	}

	t.Run("a token only opens it once", func(t *testing.T) {
		if resp, _ := dialRDP(t, e, creds.Token); resp.Error.Code != 1 || resp.Error.HTTP != http.StatusForbidden {
			t.Errorf("the response is %+v", resp)
		}
	})
	t.Run("nor does a made-up one", func(t *testing.T) {
		if resp, _ := dialRDP(t, e, "made-up"); resp.Error.Code != 1 || resp.Error.HTTP != http.StatusForbidden {
			t.Errorf("the response is %+v", resp)
		}
	})

	_ = conn.Close(websocket.StatusNormalClosure, "")
	waitFor(t, "the start script to end", func() bool { return e.laptop.runningNow() == 0 })
	waitFor(t, "the close in the activity log", func() bool { return len(e.messages(t)) == 3 })
	got := e.messages(t)
	if len(got) != 3 || got[1] != alice+": Opened the desktop of laptop" || !strings.HasPrefix(got[2], alice+": Closed the desktop of laptop after ") {
		t.Errorf("activity = %q", got)
	}
}

func TestDesktop_rdpRefused(t *testing.T) {
	t.Parallel()
	t.Run("a VNC desktop", func(t *testing.T) {
		t.Parallel()
		e := newDesktopEnv(t)
		e.setUp(t)
		e.turn(t, true)
		rec := send(t, e.h, http.MethodPost, "/api/devices/laptop/desktop/rdp", laptopIP, "")
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "speaks VNC") {
			t.Errorf("POST desktop/rdp = %d %s", rec.Code, rec.Body)
		}
		waitFor(t, "the start script to end", func() bool { return e.laptop.runningNow() == 0 })
	})
	t.Run("turned off", func(t *testing.T) {
		t.Parallel()
		e, _ := newGNOMEEnv(t)
		e.turn(t, false)
		if rec := send(t, e.h, http.MethodPost, "/api/devices/laptop/desktop/rdp", laptopIP, ""); rec.Code != http.StatusConflict {
			t.Errorf("POST desktop/rdp = %d %s", rec.Code, rec.Body)
		}
	})
	t.Run("the VNC WebSocket", func(t *testing.T) {
		t.Parallel()
		e, _ := newGNOMEEnv(t)
		nc, _ := dialDesktop(t, e)
		if got := refusal(t, nc); !strings.Contains(got, "speaks RDP") {
			t.Errorf("reason = %q", got)
		}
	})
}
