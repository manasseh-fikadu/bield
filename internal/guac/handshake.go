package guac

import (
	"errors"
	"io"
	"strconv"
	"strings"
)

// A Connection is what the hub asks guacd to connect to, for the browser.
type Connection struct {
	// Protocol is guacd's name for the protocol, such as rdp.
	Protocol string
	// Params are the connection's parameters, by guacd's names for them,
	// such as hostname. guacd gets "" for the ones it asks for and Params
	// doesn't have.
	Params map[string]string
	// Width and Height are the browser's screen, in pixels, at DPI.
	Width, Height, DPI int
	// ImageTypes are the image types the browser draws.
	ImageTypes []string
	// Timezone is the browser's time zone, such as Europe/Berlin, or "".
	Timezone string
	// Name is who connects, which guacd logs.
	Name string
}

// Handshake asks guacd, at rw, for a new connection, and returns its ID once
// guacd is ready, which starts connecting then. Instructions guacd sends
// after that are the browser's. Why guacd turned it down is an *Error.
func Handshake(rw io.ReadWriter, r *Reader, c Connection) (string, error) {
	if _, err := io.WriteString(rw, Encode("select", c.Protocol)); err != nil {
		return "", err
	}
	in, err := expect(r, "args")
	if err != nil {
		return "", err
	}
	names := in.Args
	values := make([]string, len(names))
	for i, name := range names {
		if i == 0 && strings.HasPrefix(name, "VERSION_") {
			values[i] = Version
			continue
		}
		values[i] = c.Params[name]
	}
	dpi := c.DPI
	if dpi <= 0 {
		dpi = 96
	}
	var b strings.Builder
	b.WriteString(Encode("size", strconv.Itoa(c.Width), strconv.Itoa(c.Height), strconv.Itoa(dpi)))
	b.WriteString(Encode("audio"))
	b.WriteString(Encode("video"))
	b.WriteString(Encode("image", c.ImageTypes...))
	if c.Timezone != "" {
		b.WriteString(Encode("timezone", c.Timezone))
	}
	if c.Name != "" {
		b.WriteString(Encode("name", c.Name))
	}
	b.WriteString(Encode("connect", values...))
	if _, err := io.WriteString(rw, b.String()); err != nil {
		return "", err
	}
	in, err = expect(r, "ready")
	if err != nil {
		return "", err
	}
	if len(in.Args) == 0 {
		return "", errors.New("guacd said it's ready, but not with which connection")
	}
	return in.Args[0], nil
}

// expect reads the next instruction, which should have opcode.
func expect(r *Reader, opcode string) (Instruction, error) {
	in, _, err := r.Read()
	switch {
	case err != nil:
		return in, err
	case ErrorOf(in) != nil:
		return in, ErrorOf(in)
	case in.Opcode != opcode:
		return in, errors.New("guacd answered " + strconv.Quote(in.Opcode) + " where it says " + strconv.Quote(opcode))
	}
	return in, nil
}
