package desktop

import (
	"context"
	"crypto/des" //nolint:gosec // G502: VNC Authentication is DES, as RFB defines it.
	"encoding/binary"
	"errors"
	"io"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/manasseh-fikadu/bield/internal/ssh"
)

// A Windows machine that can't host Remote Desktop, such as one with Windows
// Home, can run a VNC server, such as TightVNC, as a service instead. It
// takes connections only from the machine itself, so the hub reaches it by
// forwarding the port over SSH from the machine, as with a Mac's Screen
// Sharing, and signs in with the VNC password an admin gave Bield for it.

// VNCPort is where a Windows machine's VNC server listens, and VNCAddr
// where the machine itself reaches it.
const (
	VNCPort = 5900
	VNCAddr = "127.0.0.1:5900"
)

// MaxVNCPassword is the longest VNC password: VNC Authentication uses only
// the first 8 bytes of it.
const MaxVNCPassword = 8

// Security types the hub picks from a VNC server, and offers the browser.
const (
	securityNone = 1
	securityVNC  = 2
)

// vncCheckTimeout is how long CheckVNCExposed waits for the machine to
// say what listens on the VNC port: Windows PowerShell can take seconds to
// start.
const vncCheckTimeout = 30 * time.Second

// Reasons a Windows machine's VNC desktop can't open.
const (
	// ReasonVNCExposed is a VNC server that listens on an address other
	// than the machine's loopback one.
	ReasonVNCExposed = "The VNC server on this machine listens on more than the machine itself, so other machines on its networks can reach it. " +
		"Bield only connects to one that listens on 127.0.0.1: in TightVNC's configuration, on the Access Control tab, " +
		"turn on Allow loopback connections, then Allow only loopback connections, and check again"
	// ReasonVNCUnchecked is a machine that didn't say what listens on the
	// VNC port, so Bield can't tell whether its VNC server is exposed.
	ReasonVNCUnchecked = "Bield couldn't ask this machine what listens on port 5900, so it doesn't know whether the VNC server takes connections from other machines. " +
		"Check that Bield's SSH access to it works, then check again"
	// ReasonVNCNoForward is a VNC server Bield couldn't reach through SSH.
	ReasonVNCNoForward = "Bield couldn't reach the VNC server on this machine: its SSH server didn't forward port 5900. " +
		"Check that the VNC server runs as a service, and that sshd_config doesn't turn off AllowTcpForwarding"
	// ReasonVNCNoPassword is a VNC server that asks for no password.
	ReasonVNCNoPassword = "The VNC server on this machine asks for no password, so anyone on the machine could open its screen. " +
		"Set a primary password in its configuration, give Bield the same one, then check again"
)

// A VNCPasswordError is a VNC server that turned down the password Bield
// has for it, with what it said.
type VNCPasswordError struct{ Reason string }

func (e *VNCPasswordError) Error() string {
	if e.Reason == "" {
		return "the VNC server turned down the password"
	}
	return "the VNC server turned down the password: " + e.Reason
}

// vncListenScript writes the local address of each socket that listens on
// port $A[0], one a line. Get-NetTCPConnection finding no socket is an
// ObjectNotFound error, which means nothing listens. Any other error stops
// the script, so a check that couldn't look doesn't pass.
const vncListenScript = `try {
  $c = @(Get-NetTCPConnection -State Listen -LocalPort ([int]$A[0]) -ErrorAction Stop)
} catch {
  if ($_.CategoryInfo.Category -ne 'ObjectNotFound') { throw }
  $c = @()
}
$c | ForEach-Object { Say ($_.LocalAddress + "` + "`" + `n") }
`

// CheckVNCExposed asks a Windows machine, over SSH, which addresses listen
// on the VNC port, and returns an *UnavailableError with ReasonVNCExposed
// if one isn't a loopback address. Asking the machine rather than
// connecting from outside finds a VNC server that listens on every
// address even when a firewall or a tailnet ACL stops the hub's own
// connections, since the machine's other networks may still reach it. An
// answer Bield can't read, or none in time, is ReasonVNCUnchecked, so
// Bield doesn't connect when it can't tell. Nothing listening is fine
// here: OpenVNC reports that.
func (m *Manager) CheckVNCExposed(ctx context.Context, deviceID string) error {
	cctx, cancel := context.WithTimeout(ctx, vncCheckTimeout)
	defer cancel()
	res, err := m.remote.ExecPowerShell(cctx, deviceID, vncListenScript, strconv.Itoa(VNCPort))
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case cctx.Err() != nil:
		m.log.Warn("the machine didn't say what listens on its VNC port in time", "device", deviceID)
		return &UnavailableError{Reason: ReasonVNCUnchecked}
	case err != nil:
		return err
	case res.Code != 0:
		m.log.Warn("the machine didn't say what listens on its VNC port", "device", deviceID, "code", res.Code, "stderr", string(res.Stderr))
		return &UnavailableError{Reason: ReasonVNCUnchecked}
	}
	for f := range strings.FieldsSeq(string(res.Stdout)) {
		addr, err := netip.ParseAddr(f)
		if err != nil {
			m.log.Warn("the machine said something about its VNC port that isn't an address", "device", deviceID, "answer", f)
			return &UnavailableError{Reason: ReasonVNCUnchecked}
		}
		if !addr.Unmap().IsLoopback() {
			return &UnavailableError{Reason: ReasonVNCExposed}
		}
	}
	return nil
}

// OpenVNC connects to the VNC server on a Windows machine, at VNCAddr
// through SSH from the machine, and signs in to it with password, so the
// session's Greet lets the browser in without one. ctx bounds it. A server
// the hub can't reach, or that asks for no password, is an
// *UnavailableError, and one that turns the password down a
// *VNCPasswordError.
func (m *Manager) OpenVNC(ctx context.Context, deviceID, password string) (*Session, error) {
	conn, err := m.remote.DialTCP(ctx, deviceID, VNCAddr)
	if _, refused := errors.AsType[*ssh.SocketError](err); refused {
		err = &UnavailableError{Reason: ReasonVNCNoForward}
	}
	if err != nil {
		return nil, err
	}
	s := &Session{Conn: conn, vnc: true}
	copy(s.Banner[:], Version)
	if err := within(ctx, conn, func() error { return signInVNC(conn, password) }); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return s, nil
}

// signInVNC does the RFB handshake with a VNC server, from its first byte,
// as a client signing in with password, up to its SecurityResult. It speaks
// the server's version, up to 3.8, and picks VNC Authentication.
func signInVNC(server io.ReadWriter, password string) error {
	var banner [12]byte
	if _, err := io.ReadFull(server, banner[:]); err != nil {
		return errors.New("the VNC server closed the connection before it said hello")
	}
	if !isBanner(banner[:]) {
		return errors.New("the VNC server didn't answer as a VNC server does")
	}
	minor, _ := strconv.Atoi(string(banner[8:11]))
	major, _ := strconv.Atoi(string(banner[4:7]))
	version := Version
	switch {
	case major == 3 && minor < 7:
		version = "RFB 003.003\n"
	case major == 3 && minor == 7:
		version = "RFB 003.007\n"
	}
	if _, err := io.WriteString(server, version); err != nil {
		return err
	}
	if version == "RFB 003.003\n" {
		// The server picks the type.
		var t [4]byte
		if _, err := io.ReadFull(server, t[:]); err != nil {
			return err
		}
		switch typ := binary.BigEndian.Uint32(t[:]); typ {
		case 0:
			return refusedVNC(server)
		case securityVNC:
		case securityNone:
			return &UnavailableError{Reason: ReasonVNCNoPassword}
		default:
			return &UnavailableError{Reason: "the VNC server asks for security type " + strconv.FormatUint(uint64(typ), 10) + ", which Bield doesn't speak"}
		}
	} else {
		var n [1]byte
		if _, err := io.ReadFull(server, n[:]); err != nil {
			return err
		}
		if n[0] == 0 {
			return refusedVNC(server)
		}
		types := make([]byte, n[0])
		if _, err := io.ReadFull(server, types); err != nil {
			return err
		}
		if !slices.Contains(types, securityVNC) {
			if slices.Contains(types, securityNone) {
				return &UnavailableError{Reason: ReasonVNCNoPassword}
			}
			return &UnavailableError{Reason: "the VNC server doesn't offer VNC Authentication, which is how Bield signs in to it"}
		}
		if _, err := server.Write([]byte{securityVNC}); err != nil {
			return err
		}
	}
	var challenge [16]byte
	if _, err := io.ReadFull(server, challenge[:]); err != nil {
		return err
	}
	if _, err := server.Write(vncResponse(challenge, password)); err != nil {
		return err
	}
	var result [4]byte
	if _, err := io.ReadFull(server, result[:]); err != nil {
		return err
	}
	if binary.BigEndian.Uint32(result[:]) == 0 {
		return nil
	}
	if version != Version {
		// Only 3.8 says why.
		return &VNCPasswordError{}
	}
	reason, err := readReason(server)
	if err != nil {
		return &VNCPasswordError{}
	}
	return &VNCPasswordError{Reason: reason}
}

// refusedVNC returns why a VNC server turned the connection away, which it
// says after offering no security types.
func refusedVNC(server io.Reader) error {
	reason, err := readReason(server)
	if err != nil {
		return err
	}
	return &UnavailableError{Reason: "the VNC server turned the connection away: " + reason}
}

// vncResponse returns VNC Authentication's answer to a challenge: the
// challenge encrypted with DES, with the first 8 bytes of the password,
// each byte's bits reversed, as the key.
func vncResponse(challenge [16]byte, password string) []byte {
	var key [8]byte
	copy(key[:], password)
	for i, b := range key {
		var r byte
		for j := range 8 {
			r |= (b >> j & 1) << (7 - j)
		}
		key[i] = r
	}
	block, err := des.NewCipher(key[:]) //nolint:gosec // G405: VNC Authentication is DES, as RFB defines it.
	if err != nil {
		// des.NewCipher fails only for a key that isn't 8 bytes.
		panic(err)
	}
	out := make([]byte, 16)
	block.Encrypt(out[:8], challenge[:8])
	block.Encrypt(out[8:], challenge[8:])
	return out
}

// greetVNC lets a client, from its first byte, in to a VNC server the hub
// signed in to: it says Version, offers no security, and says the client is
// in. The client's ClientInit is next, which the server waits for.
func greetVNC(client io.ReadWriter) error {
	if _, err := io.WriteString(client, Version); err != nil {
		return err
	}
	var version [12]byte
	if _, err := io.ReadFull(client, version[:]); err != nil {
		return err
	}
	if string(version[:]) != Version {
		return errors.New("the browser answered with " + strconv.Quote(string(version[:])) + ", not RFB 3.8")
	}
	if _, err := client.Write([]byte{1, securityNone}); err != nil {
		return err
	}
	var picked [1]byte
	if _, err := io.ReadFull(client, picked[:]); err != nil {
		return err
	}
	if picked[0] != securityNone {
		return errors.New("the browser picked security type " + strconv.Itoa(int(picked[0])) + ", which Bield didn't offer")
	}
	_, err := client.Write([]byte{0, 0, 0, 0})
	return err
}
