package editor

import (
	"context"
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"time"
)

// An endpoint is where code-server listens on a machine: a socket that only
// the user it runs as can open, or on Windows a port of 127.0.0.1, with what
// Bield and code-server know each other by there.
type endpoint struct {
	socket string

	addr string
	// token is what code-server wants in its session cookie. Other users of
	// the machine reach the port too, and don't have it.
	token string
	// cert is the SHA-256 of code-server's certificate, in hex. Bield talks
	// to nothing else on the port, which another user's program can take
	// once code-server stops. Such a program would get the token, and what
	// it answered would run in the editor's origin in the admin's browser.
	cert string
}

func (e endpoint) ok() bool {
	return e.socket != "" || e.addr != "" && e.token != "" && e.cert != ""
}

// SessionCookie is the name of code-server's session cookie.
const SessionCookie = "code-server-session"

// A pass is what a code-server on Windows starts with: a token, and a
// certificate with its key, in PEM, and its hash. Each start gets its own,
// so what an earlier one had is worth nothing.
type pass struct{ token, cert, key, hash string }

func newPass(now time.Time) (pass, error) {
	token := make([]byte, 32)
	_, _ = rand.Read(token)
	// The Node.js in code-server takes an ML-DSA key since it has OpenSSL 3.5,
	// which is from Node.js 24 on.
	key, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		return pass{}, err
	}
	// OpenSSL doesn't use a certificate signed with ML-DSA, since Go's client
	// says it takes none (go.dev/issue/82536), so a key that's thrown away
	// signs it.
	_, signer, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return pass{}, err
	}
	// Bield goes by the hash, so the signature, the dates and the name don't
	// matter.
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(now.UnixNano()),
		Subject:      pkix.Name{CommonName: "code-server"},
		NotBefore:    now.AddDate(-1, 0, 0),
		NotAfter:     now.AddDate(10, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), signer)
	if err != nil {
		return pass{}, err
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return pass{}, err
	}
	return pass{
		token: hex.EncodeToString(token),
		cert:  string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		key:   string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})),
		hash:  certHash(der),
	}, nil
}

func certHash(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

// errNotCodeServer is the error for a port that something other than the
// code-server Bield started listens on.
var errNotCodeServer = errors.New("what listens there isn't the code-server that Bield started")

// secure starts TLS on conn, and fails unless the other side has the
// certificate whose hash is cert. It closes conn if it fails.
func secure(ctx context.Context, conn net.Conn, cert string) (net.Conn, error) {
	c := tls.Client(conn, &tls.Config{
		MinVersion: tls.VersionTLS13,
		// No authority signed the certificate: VerifyConnection checks that
		// it's the one Bield made.
		InsecureSkipVerify: true, //nolint:gosec // G402: see above.
		VerifyConnection: func(st tls.ConnectionState) error {
			if len(st.PeerCertificates) == 0 ||
				subtle.ConstantTimeCompare([]byte(certHash(st.PeerCertificates[0].Raw)), []byte(cert)) != 1 {
				return errNotCodeServer
			}
			return nil
		},
	})
	if err := c.HandshakeContext(ctx); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return c, nil
}
