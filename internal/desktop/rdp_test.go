package desktop

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/asn1"
	"errors"
	"io"
	"math/big"
	"net"
	"testing"
	"time"
)

// x224Request is the start of an X.224 connection request, in TPKT, as a
// browser sends it.
var x224Request = []byte{3, 0, 0, 19, 14, 0xe0, 0, 0, 0, 0, 0, 1, 0, 8, 0, 3, 0, 0, 0}

// x224Confirm is an RDP server's reply, with a negotiation response of
// type neg: 2 for the protocol it chose, 3 for a failure.
func x224Confirm(neg byte) []byte {
	return []byte{3, 0, 0, 19, 14, 0xd0, 0, 0, 0x12, 0x34, 0, neg, 0, 8, 0, 2, 0, 0, 0}
}

func selfSigned(t *testing.T) tls.Certificate {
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

// rdpServer plays an RDP server on conn: it reads the X.224 request,
// answers reply, and unless reply is a failure, makes TLS with cert and
// echoes what comes in it. It sends what it read first on got.
func rdpServer(t *testing.T, conn net.Conn, reply []byte, cert tls.Certificate, got chan<- []byte) {
	t.Helper()
	go func() {
		defer func() { _ = conn.Close() }()
		req, err := readTPKT(conn)
		got <- req
		if err != nil {
			return
		}
		if _, err := conn.Write(reply); err != nil || reply[11] == 3 {
			return
		}
		tc := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
		_, _ = io.Copy(tc, tc)
	}()
}

type noProcess struct{ io.ReadWriter }

func (noProcess) Wait() (int, bool) { return 0, false }
func (noProcess) Stderr() []byte    { return nil }
func (noProcess) Close() error      { return nil }

func cleanPathRequest(t *testing.T, p cleanPath) []byte {
	t.Helper()
	b, err := asn1.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestReadCleanPath(t *testing.T) {
	t.Parallel()
	good := cleanPath{Version: CleanPathVersion, Destination: "desktop:3389", ProxyAuth: "a-token", X224: x224Request}
	req, err := ReadCleanPath(bytes.NewReader(cleanPathRequest(t, good)))
	if err != nil || req.Token != "a-token" || !bytes.Equal(req.X224, x224Request) {
		t.Errorf("ReadCleanPath = %+v, %v", req, err)
	}

	big := cleanPath{Version: CleanPathVersion, ProxyAuth: "a-token", X224: bytes.Repeat([]byte{1}, maxCleanPath)}
	for name, b := range map[string][]byte{
		"another version":   cleanPathRequest(t, cleanPath{Version: 3389, ProxyAuth: "a-token", X224: x224Request}),
		"no X.224":          cleanPathRequest(t, cleanPath{Version: CleanPathVersion, ProxyAuth: "a-token"}),
		"Hyper-V's":         cleanPathRequest(t, cleanPath{Version: CleanPathVersion, ProxyAuth: "a-token", X224: x224Request, PCB: "vm"}),
		"too long":          cleanPathRequest(t, big),
		"not DER":           []byte("GET / HTTP/1.1\r\n\r\n"),
		"cut short":         cleanPathRequest(t, good)[:20],
		"a huge length":     {0x30, 0x84, 0xff, 0xff, 0xff, 0xff},
		"bytes in the DER ": append(cleanPathRequest(t, good)[:2:2], 0xff),
	} {
		if _, err := ReadCleanPath(bytes.NewReader(b)); err == nil {
			t.Errorf("%s: ReadCleanPath took it", name)
		}
	}
}

func TestStartRDP(t *testing.T) {
	t.Parallel()
	cert := selfSigned(t)

	t.Run("makes TLS with the server in the browser's place", func(t *testing.T) {
		t.Parallel()
		hub, server := net.Pipe()
		got := make(chan []byte, 1)
		rdpServer(t, server, x224Confirm(2), cert, got)
		s := &Session{Conn: hub, proc: noProcess{}, rdp: &RDP{Username: "bield", Password: "x"}}
		defer func() { _ = s.Close() }()
		browser := &bytes.Buffer{}
		if err := s.StartRDP(t.Context(), browser, CleanPathRequest{Token: "t", X224: x224Request}); err != nil {
			t.Fatal(err)
		}
		if sent := <-got; !bytes.Equal(sent, x224Request) {
			t.Errorf("the server got %x, want the browser's X.224", sent)
		}
		var resp cleanPath
		if rest, err := asn1.Unmarshal(browser.Bytes(), &resp); err != nil || len(rest) > 0 {
			t.Fatalf("the response: %v, %d bytes after it", err, len(rest))
		}
		if resp.Version != CleanPathVersion || resp.Error.Code != 0 || !bytes.Equal(resp.X224, x224Confirm(2)) {
			t.Errorf("the response is %+v", resp)
		}
		if len(resp.Certs) != 1 || !bytes.Equal(resp.Certs[0], cert.Certificate[0]) {
			t.Errorf("the response has %d certificates, want the server's", len(resp.Certs))
		}
		if _, err := io.WriteString(s, "ping"); err != nil {
			t.Fatal(err)
		}
		echo := make([]byte, 4)
		if _, err := io.ReadFull(s, echo); err != nil || string(echo) != "ping" {
			t.Errorf("through TLS, the server echoed %q, %v", echo, err)
		}
	})

	t.Run("passes a negotiation failure on", func(t *testing.T) {
		t.Parallel()
		hub, server := net.Pipe()
		rdpServer(t, server, x224Confirm(3), cert, make(chan []byte, 1))
		s := &Session{Conn: hub, proc: noProcess{}, rdp: &RDP{}}
		defer func() { _ = s.Close() }()
		browser := &bytes.Buffer{}
		err := s.StartRDP(t.Context(), browser, CleanPathRequest{X224: x224Request})
		if cp, ok := errors.AsType[*CleanPathError](err); !ok || cp.Code != CleanPathNegotiationError {
			t.Errorf("StartRDP = %v, want a negotiation error", err)
		}
		var resp cleanPath
		if _, err := asn1.Unmarshal(browser.Bytes(), &resp); err != nil || resp.Error.Code != CleanPathNegotiationError || !bytes.Equal(resp.X224, x224Confirm(3)) {
			t.Errorf("the browser got %+v, %v", resp, err)
		}
	})

	t.Run("tells the browser a server that doesn't speak RDP", func(t *testing.T) {
		t.Parallel()
		hub, server := net.Pipe()
		go func() {
			_, _ = server.Read(make([]byte, 64))
			_, _ = io.WriteString(server, "RFB 003.008\n")
			_ = server.Close()
		}()
		s := &Session{Conn: hub, proc: noProcess{}, rdp: &RDP{}}
		defer func() { _ = s.Close() }()
		browser := &bytes.Buffer{}
		err := s.StartRDP(t.Context(), browser, CleanPathRequest{X224: x224Request})
		if cp, ok := errors.AsType[*CleanPathError](err); !ok || cp.Code != CleanPathNegotiationError {
			t.Errorf("StartRDP = %v", err)
		}
		var resp cleanPath
		if _, err := asn1.Unmarshal(browser.Bytes(), &resp); err != nil || resp.Error.Code != CleanPathNegotiationError {
			t.Errorf("the browser got %+v, %v", resp, err)
		}
	})
}

func TestRDPInputWatcher(t *testing.T) {
	t.Parallel()
	fastPathInput := []byte{0x04, 0x06, 0x00, 0x1e, 0x00, 0x00}
	tpkt := append([]byte{3, 0, 0, 12}, make([]byte, 8)...)
	long := append([]byte{0x04, 0x81, 0x03}, make([]byte, 0x103-3)...)
	tests := []struct {
		name   string
		writes [][]byte
		inputs int
		lost   bool
	}{
		{name: "a key", writes: [][]byte{fastPathInput}, inputs: 1},
		{name: "a frame acknowledged", writes: [][]byte{tpkt}},
		{name: "both, split anywhere", writes: [][]byte{tpkt[:3], append(tpkt[3:], fastPathInput[:1]...), fastPathInput[1:], fastPathInput}, inputs: 2},
		{name: "a long input PDU", writes: [][]byte{long[:2], long[2:], fastPathInput}, inputs: 2},
		{name: "something else", writes: [][]byte{{0x05, 0x01}}, lost: true},
		{name: "a length shorter than its header", writes: [][]byte{{3, 0, 0, 2}}, lost: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			n := 0
			w := NewRDPInputWatcher(func() { n++ })
			for _, b := range tt.writes {
				if k, err := w.Write(b); k != len(b) || err != nil {
					t.Fatalf("Write = %d, %v", k, err)
				}
			}
			if n != tt.inputs || w.Lost() != tt.lost {
				t.Errorf("%d inputs, lost %v; want %d, %v", n, w.Lost(), tt.inputs, tt.lost)
			}
		})
	}
}
