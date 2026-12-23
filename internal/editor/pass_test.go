package editor

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// nodeServer is what code-server does with its certificate and key.
const nodeServer = `const fs=require("fs");
const s=require("https").createServer({cert:fs.readFileSync(process.argv[1]),key:fs.readFileSync(process.argv[2])});
s.listen(0,"127.0.0.1",()=>console.log("127.0.0.1:"+s.address().port));`

// Node.js serves the certificate, and Bield takes it and no other, over a
// post-quantum key exchange. TestWindowsSSHD in internal/files does the same
// with code-server itself, on Windows.
func TestSecure_node(t *testing.T) {
	t.Parallel()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js isn't installed")
	}
	out, err := exec.CommandContext(t.Context(), node, "-p", "process.versions.node").Output() //nolint:gosec // G204: Node.js itself.
	if err != nil {
		t.Fatal(err)
	}
	major, _, _ := strings.Cut(string(out), ".")
	if v, err := strconv.Atoi(major); err != nil || v < 24 {
		t.Skipf("Node.js %s is older than the one in code-server", strings.TrimSpace(string(out)))
	}

	p, err := newPass(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	for file, data := range map[string]string{certFile: p.cert, keyFile: p.key} {
		if err := os.WriteFile(file, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// The timeout also ends the read of the address, if Node.js never says it.
	serving, stop := context.WithTimeout(t.Context(), 30*time.Second)
	defer stop()
	cmd := exec.CommandContext(serving, node, "-e", nodeServer, certFile, keyFile) //nolint:gosec // G204: see above.
	cmd.Stderr = t.Output()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	addr, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("Node.js didn't start with the certificate: %v", err)
	}

	dial := func(hash string) (net.Conn, error) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", strings.TrimSpace(addr))
		if err != nil {
			t.Fatal(err)
		}
		return secure(ctx, conn, hash)
	}
	conn, err := dial(p.hash)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	c, ok := conn.(*tls.Conn)
	if !ok {
		t.Fatalf("secure returned a %T, want a *tls.Conn", conn)
	}
	st := c.ConnectionState()
	if got := st.PeerCertificates[0].PublicKeyAlgorithm; got != x509.MLDSA || st.CurveID != tls.X25519MLKEM768 {
		t.Errorf("connected with a key of type %v over %v, want %v over %v", got, st.CurveID, x509.MLDSA, tls.X25519MLKEM768)
	}
	other, err := newPass(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dial(other.hash); !errors.Is(err, errNotCodeServer) {
		t.Errorf("secure with another certificate's hash = %v, want errNotCodeServer", err)
	}
}
