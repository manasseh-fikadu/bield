package guac

import (
	"bytes"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

func TestEncode(t *testing.T) {
	tests := []struct {
		name   string
		opcode string
		args   []string
		want   string
	}{
		{"no arguments", "nop", nil, "3.nop;"},
		{"arguments", "size", []string{"1024", "768"}, "4.size,4.1024,3.768;"},
		{"internal", Internal, []string{"ping", "123"}, "0.,4.ping,3.123;"},
		{"empty argument", "connect", []string{"VERSION_1_5_0", ""}, "7.connect,13.VERSION_1_5_0,0.;"},
		{"code points, not bytes", "name", []string{"Zoë 名前"}, "4.name,6.Zoë 名前;"},
		{"separators in a value", "error", []string{"a,b;c.d", "512"}, "5.error,7.a,b;c.d,3.512;"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Encode(tt.opcode, tt.args...); got != tt.want {
				t.Errorf("Encode = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestReader(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []Instruction
		err  error
	}{
		{"one", "4.size,4.1024,3.768;", []Instruction{{"size", []string{"1024", "768"}}}, io.EOF},
		{"several", "3.nop;4.sync,2.10;", []Instruction{{"nop", nil}, {"sync", []string{"10"}}}, io.EOF},
		{"internal", "0.,4.ping,3.123;", []Instruction{{"", []string{"ping", "123"}}}, io.EOF},
		{"empty argument", "4.args,0.,1.x;", []Instruction{{"args", []string{"", "x"}}}, io.EOF},
		{"code points", "4.name,6.Zoë 名前;", []Instruction{{"name", []string{"Zoë 名前"}}}, io.EOF},
		{"separators in a value", "5.error,7.a,b;c.d,3.512;", []Instruction{{"error", []string{"a,b;c.d", "512"}}}, io.EOF},
		{"empty", "", nil, io.EOF},
		{"cut short", "4.size,4.10", nil, io.ErrUnexpectedEOF},
		{"cut after an element", "4.size,", nil, io.ErrUnexpectedEOF},
		{"no length", ".size;", nil, ErrMalformed},
		{"not a length", "x.size;", nil, ErrMalformed},
		{"a length too long", "99999999.x;", nil, ErrMalformed},
		{"no separator", "4.sizeX", nil, ErrMalformed},
		{"too big", "70000." + strings.Repeat("a", 70000) + ";", nil, ErrMalformed},
		{"too many elements", strings.Repeat("1.a,", MaxElements) + "1.a;", nil, ErrMalformed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// One byte at a time, so code points and elements cut across reads.
			r := NewReader(iotest.OneByteReader(strings.NewReader(tt.in)))
			var got []Instruction
			var err error
			for {
				var in Instruction
				var raw []byte
				in, raw, err = r.Read()
				if err != nil {
					break
				}
				if Encode(in.Opcode, in.Args...) != string(raw) {
					t.Errorf("raw = %q, but it encodes as %q", raw, in.String())
				}
				got = append(got, in)
			}
			if !errors.Is(err, tt.err) {
				t.Errorf("err = %v, want %v", err, tt.err)
			}
			if !slices.EqualFunc(got, tt.want, func(a, b Instruction) bool {
				return a.Opcode == b.Opcode && slices.Equal(a.Args, b.Args)
			}) {
				t.Errorf("read %q, want %q", got, tt.want)
			}
		})
	}
}

func TestErrorOf(t *testing.T) {
	tests := []struct {
		in   Instruction
		want *Error
	}{
		{Instruction{"sync", []string{"1"}}, nil},
		{Instruction{"error", []string{"Login failed.", "769"}}, &Error{"Login failed.", StatusClientUnauthorized}},
		{Instruction{"error", []string{"Odd"}}, &Error{"Odd", StatusServerError}},
		{Instruction{"error", []string{"Odd", "x"}}, &Error{"Odd", StatusServerError}},
	}
	for _, tt := range tests {
		got := ErrorOf(tt.in)
		if (got == nil) != (tt.want == nil) || got != nil && *got != *tt.want {
			t.Errorf("ErrorOf(%v) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

// fakeGuacd answers a handshake the way guacd does, with args, and returns
// what the hub sent it.
func fakeGuacd(t *testing.T, conn net.Conn, args []string, answer string) <-chan []Instruction {
	t.Helper()
	got := make(chan []Instruction, 1)
	go func() {
		defer close(got)
		r := NewReader(conn)
		var sent []Instruction
		for {
			in, _, err := r.Read()
			if err != nil {
				got <- sent
				return
			}
			sent = append(sent, in)
			switch in.Opcode {
			case "select":
				_, _ = io.WriteString(conn, Encode("args", args...))
			case "connect":
				_, _ = io.WriteString(conn, answer)
				got <- sent
				return
			}
		}
	}()
	return got
}

func TestHandshake(t *testing.T) {
	hub, guacd := net.Pipe()
	defer func() { _ = hub.Close() }()
	defer func() { _ = guacd.Close() }()
	_ = hub.SetDeadline(time.Now().Add(5 * time.Second))
	sent := fakeGuacd(t, guacd, []string{"VERSION_1_5_0", "hostname", "port", "password", "color-depth"}, Encode("ready", "$abc"))

	id, err := Handshake(hub, NewReader(hub), Connection{
		Protocol:   "rdp",
		Params:     map[string]string{"hostname": "127.0.0.1", "port": "40000", "password": "pw", "unasked": "x"},
		Width:      1280,
		Height:     720,
		ImageTypes: []string{"image/png", "image/jpeg"},
		Timezone:   "Africa/Addis_Ababa",
	})
	if err != nil || id != "$abc" {
		t.Fatalf("Handshake = %q, %v", id, err)
	}
	var lines []string
	for _, in := range <-sent {
		lines = append(lines, in.String())
	}
	want := []string{
		"6.select,3.rdp;",
		"4.size,4.1280,3.720,2.96;",
		"5.audio;",
		"5.video;",
		"5.image,9.image/png,10.image/jpeg;",
		"8.timezone,18.Africa/Addis_Ababa;",
		"7.connect,13.VERSION_1_5_0,9.127.0.0.1,5.40000,2.pw,0.;",
	}
	if !slices.Equal(lines, want) {
		t.Errorf("sent\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
}

func TestHandshakeRefused(t *testing.T) {
	tests := []struct {
		name   string
		answer string
		want   string
		code   int
	}{
		{"error", Encode("error", "No such protocol", "512"), "No such protocol", StatusServerError},
		{"something else", Encode("sync", "1"), `guacd answered "sync" where it says "ready"`, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hub, guacd := net.Pipe()
			defer func() { _ = hub.Close() }()
			defer func() { _ = guacd.Close() }()
			_ = hub.SetDeadline(time.Now().Add(5 * time.Second))
			fakeGuacd(t, guacd, []string{"VERSION_1_5_0"}, tt.answer)
			_, err := Handshake(hub, NewReader(hub), Connection{Protocol: "rdp"})
			if err == nil || err.Error() != tt.want {
				t.Fatalf("Handshake: %v, want %q", err, tt.want)
			}
			var ge *Error
			if errors.As(err, &ge) != (tt.code != 0) || ge != nil && ge.Code != tt.code {
				t.Errorf("Handshake: %#v, want code %d", err, tt.code)
			}
		})
	}
}

func TestReaderBuffered(t *testing.T) {
	r := NewReader(bytes.NewReader([]byte("3.nop;3.nop;")))
	if _, _, err := r.Read(); err != nil {
		t.Fatal(err)
	}
	if r.Buffered() != len("3.nop;") {
		t.Errorf("Buffered = %d after the first of two", r.Buffered())
	}
}
