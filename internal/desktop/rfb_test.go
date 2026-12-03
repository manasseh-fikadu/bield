package desktop_test

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"testing"

	"github.com/manasseh-fikadu/bield/internal/desktop"
)

// Client messages, as noVNC sends them.
var (
	hello38       = []byte("RFB 003.008\n\x01\x01")
	hello33       = []byte("RFB 003.003\n\x01")
	setPixel      = append([]byte{0}, make([]byte, 19)...)
	setEncodings  = []byte{2, 0, 0, 3, 0, 0, 0, 7, 0, 0, 0, 0, 0xff, 0xff, 0xff, 0x21}
	updateRequest = []byte{3, 1, 0, 0, 0, 0, 5, 0, 3, 32}
	key           = []byte{4, 1, 0, 0, 0, 0, 0xff, 0x0d}
	pointer       = []byte{5, 1, 0, 10, 0, 20}
	contUpdates   = []byte{150, 1, 0, 0, 0, 0, 5, 0, 3, 32}
	fence         = []byte{248, 0, 0, 0, 0x80, 0, 0, 3, 2, 'h', 'i'}
	xvp           = []byte{250, 0, 1, 2}
	desktopSize   = append([]byte{251, 0, 5, 0, 3, 32, 1, 0}, make([]byte, 16)...)
	qemuKey       = []byte{255, 0, 0, 1, 0, 0, 0, 0x61, 0, 0, 0, 0x1e}
	qemuAudio     = []byte{255, 1, 0, 0}
	unknown       = []byte{99, 1, 2, 3}
)

func cutText(text string) []byte {
	b := []byte{6, 0, 0, 0}
	b = binary.BigEndian.AppendUint32(b, uint32(len(text))) //nolint:gosec // G115: a short test string.
	return append(b, text...)
}

// extendedCutText is a ClientCutText with a negative length, as the extended
// clipboard sends.
func extendedCutText(payload []byte) []byte {
	b := []byte{6, 0, 0, 0}
	b = binary.BigEndian.AppendUint32(b, uint32(-int32(len(payload)))) //nolint:gosec // G115: a small test payload.
	return append(b, payload...)
}

func TestInputWatcher(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		stream [][]byte
		inputs int
		lost   bool
	}{
		{name: "the handshake alone", stream: [][]byte{hello38}},
		{name: "3.8, then setup and updates", stream: [][]byte{hello38, setPixel, setEncodings, updateRequest, contUpdates, fence, xvp, desktopSize}},
		{name: "keys and the pointer", stream: [][]byte{hello38, updateRequest, key, pointer, pointer, key}, inputs: 4},
		{name: "3.3 has no security type from the client", stream: [][]byte{hello33, key, pointer}, inputs: 2},
		{name: "a paste", stream: [][]byte{hello38, cutText("hello, world"), updateRequest}, inputs: 1},
		{name: "a paste with a 4 in it is still one message", stream: [][]byte{hello38, cutText("\x04\x05\x06"), key}, inputs: 2},
		{name: "the extended clipboard", stream: [][]byte{hello38, extendedCutText([]byte{0, 0, 0, 1, 0, 0, 0, 0}), key}, inputs: 2},
		{name: "QEMU's key event", stream: [][]byte{hello38, qemuKey, pointer}, inputs: 2},
		{name: "QEMU's audio isn't known", stream: [][]byte{hello38, key, qemuAudio, key}, inputs: 1, lost: true},
		{name: "an unknown type stops it", stream: [][]byte{hello38, pointer, unknown, key, pointer}, inputs: 1, lost: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			stream := bytes.Join(tt.stream, nil)
			// Whole, a byte at a time, and cut at every point.
			cuts := [][]int{{}, {}}
			for i := 1; i < len(stream); i++ {
				cuts[1] = append(cuts[1], i)
				cuts = append(cuts, []int{i})
			}
			for _, at := range cuts {
				inputs := 0
				w := desktop.NewInputWatcher(func() { inputs++ })
				prev := 0
				for _, i := range append(at, len(stream)) {
					if n, err := w.Write(stream[prev:i]); n != i-prev || err != nil {
						t.Fatalf("Write = %d, %v", n, err)
					}
					prev = i
				}
				if inputs != tt.inputs || w.Lost() != tt.lost {
					t.Fatalf("cut at %v: %d inputs, lost %v; want %d, %v", at, inputs, w.Lost(), tt.inputs, tt.lost)
				}
			}
		})
	}
}

func TestRefuse(t *testing.T) {
	t.Parallel()
	const reason = "Turn on the desktop for this device first"
	tests := []struct {
		name, client string
		// typeBytes is how the server says it offers no types.
		typeBytes []byte
	}{
		{"3.8", "RFB 003.008\n", []byte{0}},
		{"3.7", "RFB 003.007\n", []byte{0}},
		{"3.3", "RFB 003.003\n", []byte{0, 0, 0, 0}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			server, client := net.Pipe()
			done := make(chan error, 1)
			go func() {
				done <- desktop.Refuse(server, reason)
				_ = server.Close()
			}()
			version := make([]byte, 12)
			if _, err := io.ReadFull(client, version); err != nil || string(version) != desktop.Version {
				t.Fatalf("the server said %q, %v", version, err)
			}
			if _, err := io.WriteString(client, tt.client); err != nil {
				t.Fatal(err)
			}
			rest, err := io.ReadAll(client)
			if err != nil {
				t.Fatal(err)
			}
			want := binary.BigEndian.AppendUint32(append([]byte{}, tt.typeBytes...), uint32(len(reason)))
			want = append(want, reason...)
			if !bytes.Equal(rest, want) {
				t.Errorf("the server sent %q, want %q", rest, want)
			}
			if err := <-done; err != nil {
				t.Errorf("Refuse = %v", err)
			}
		})
	}
}
