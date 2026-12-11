// Package guac speaks the Guacamole protocol, which guacd, Apache
// Guacamole's proxy, and its JavaScript client speak: guacd connects to a
// desktop over RDP, and the browser draws what guacd sends.
//
// An instruction is elements separated by commas and ended by a semicolon,
// each element its length, a dot and its value, such as "4.size,4.1024,3.768;".
// The first element is the opcode. A length counts Unicode code points, not
// bytes.
package guac

import (
	"bufio"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Limits on what a Reader reads. guacd's own are lower: it sends images in
// blobs of a few kilobytes, and has an RDP connection's 100 or so arguments
// in one instruction.
const (
	MaxInstruction = 64 << 10
	MaxElements    = 256
)

// Internal is the opcode of the instructions between the browser and the hub
// that never reach guacd, such as its pings.
const Internal = ""

// Version is the protocol version the hub says the browser speaks:
// guacamole-common-js 1.5 and 1.6 speak it.
const Version = "VERSION_1_5_0"

// Status codes guacd and the browser use, from Guacamole.Status.Code.
const (
	StatusSuccess             = 0x0000
	StatusServerError         = 0x0200
	StatusUpstreamTimeout     = 0x0202
	StatusUpstreamError       = 0x0203
	StatusUpstreamNotFound    = 0x0207
	StatusUpstreamUnavailable = 0x0208
	StatusSessionTimeout      = 0x020A
	StatusSessionClosed       = 0x020B
	StatusClientBadRequest    = 0x0300
	StatusClientUnauthorized  = 0x0301
	StatusClientForbidden     = 0x0303
)

// An Instruction is an opcode and its arguments.
type Instruction struct {
	Opcode string
	Args   []string
}

// String encodes the instruction.
func (in Instruction) String() string {
	return Encode(in.Opcode, in.Args...)
}

// Encode encodes an instruction.
func Encode(opcode string, args ...string) string {
	var b strings.Builder
	element := func(s string) {
		b.WriteString(strconv.Itoa(utf8.RuneCountInString(s)))
		b.WriteByte('.')
		b.WriteString(s)
	}
	element(opcode)
	for _, a := range args {
		b.WriteByte(',')
		element(a)
	}
	b.WriteByte(';')
	return b.String()
}

// ErrMalformed is an instruction that isn't one, or is too big.
var ErrMalformed = errors.New("guac: malformed instruction")

// A Reader reads instructions.
type Reader struct {
	br  *bufio.Reader
	raw []byte
}

// NewReader returns a Reader that reads from r.
func NewReader(r io.Reader) *Reader {
	return &Reader{br: bufio.NewReaderSize(r, 32<<10)}
}

// Buffered says how many bytes it has read from its reader and not returned
// yet, so whoever passes instructions on can tell whether more are ready.
func (r *Reader) Buffered() int { return r.br.Buffered() }

// Read reads the next instruction, and returns it with its encoding, which
// is valid until the next Read. It returns io.EOF at the end of the stream
// between instructions, and io.ErrUnexpectedEOF in the middle of one.
func (r *Reader) Read() (Instruction, []byte, error) {
	r.raw = r.raw[:0]
	var in Instruction
	for n := 0; ; n++ {
		if n == MaxElements {
			return in, nil, ErrMalformed
		}
		start, end, err := r.element()
		if err != nil {
			if errors.Is(err, io.EOF) && (n > 0 || len(r.raw) > 0) {
				err = io.ErrUnexpectedEOF
			}
			return in, nil, err
		}
		value := string(r.raw[start : len(r.raw)-1])
		if n == 0 {
			in.Opcode = value
		} else {
			in.Args = append(in.Args, value)
		}
		if end == ';' {
			return in, r.raw, nil
		}
	}
}

// element reads one element, with the comma or semicolon after it, onto
// r.raw, and returns where its value starts and that last byte.
func (r *Reader) element() (int, byte, error) {
	n := 0
	for digits := 0; ; digits++ {
		c, err := r.br.ReadByte()
		if err != nil {
			return 0, 0, err
		}
		r.raw = append(r.raw, c)
		if c == '.' && digits > 0 {
			break
		}
		if c < '0' || c > '9' || digits >= 7 {
			return 0, 0, ErrMalformed
		}
		n = n*10 + int(c-'0')
	}
	value := len(r.raw)
	// Each code point is a byte or more, so it reads n bytes, finishes the
	// code point that cuts in two, and reads what's left of n the same way.
	for got := 0; got < n; {
		if len(r.raw)+n-got > MaxInstruction {
			return 0, 0, ErrMalformed
		}
		start := len(r.raw)
		r.raw = append(r.raw, make([]byte, n-got)...)
		if _, err := io.ReadFull(r.br, r.raw[start:]); err != nil {
			return 0, 0, unexpected(err)
		}
		for !utf8.FullRune(r.raw[lastRune(r.raw, start):]) {
			c, err := r.br.ReadByte()
			if err != nil {
				return 0, 0, unexpected(err)
			}
			r.raw = append(r.raw, c)
		}
		got += utf8.RuneCount(r.raw[start:])
	}
	c, err := r.br.ReadByte()
	if err != nil {
		return 0, 0, unexpected(err)
	}
	r.raw = append(r.raw, c)
	if c != ',' && c != ';' {
		return 0, 0, ErrMalformed
	}
	return value, c, nil
}

// lastRune returns where the last code point in b[from:] starts.
func lastRune(b []byte, from int) int {
	for i := len(b) - 1; i >= from && i >= len(b)-utf8.UTFMax; i-- {
		if utf8.RuneStart(b[i]) {
			return i
		}
	}
	return len(b) - 1
}

func unexpected(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// An Error is an error instruction: why guacd, or the hub, ended the
// connection, with its status code.
type Error struct {
	Message string
	Code    int
}

func (e *Error) Error() string { return e.Message }

// ErrorOf returns the error an "error" instruction says, or nil for another
// instruction.
func ErrorOf(in Instruction) *Error {
	if in.Opcode != "error" {
		return nil
	}
	e := &Error{Code: StatusServerError}
	if len(in.Args) > 0 {
		e.Message = in.Args[0]
	}
	if len(in.Args) > 1 {
		if code, err := strconv.Atoi(in.Args[1]); err == nil {
			e.Code = code
		}
	}
	return e
}

// EncodeError encodes an error instruction, which the browser shows and then
// disconnects.
func EncodeError(message string, code int) string {
	return Encode("error", message, strconv.Itoa(code))
}
