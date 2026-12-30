package screen

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"sync"
)

// Input comes over an unreliable data channel, since a reliable one holds
// everything back for a round trip or more when a packet is lost. Each packet
// has every event the program hasn't confirmed, in order, and the browser
// sends it again until it's confirmed. So a lost packet costs nothing once
// the next one arrives, and events still happen once each, in order.

// inputPacket is what the browser sends: events, of which the first has the
// number First. Numbers start at 1.
type inputPacket struct {
	First  uint32       `json:"n"`
	Events []inputEvent `json:"e"`
}

// inputAck answers each packet with the number of the last event that was
// done.
type inputAck struct {
	Done uint32 `json:"n"`
}

// inputEvent is a key, a move or a button, as a JSON array: ["k", keysym,
// down], ["m", x, y] or ["b", button, down]. x and y go from 0 to 1 over the
// screen. It's 0 for a move that a later one made pointless before it was
// confirmed, which keeps the packets short.
type inputEvent struct {
	kind   string
	keysym uint32
	button byte
	down   bool
	x, y   float64
}

func (e *inputEvent) UnmarshalJSON(b []byte) error {
	if string(b) == "0" {
		return nil
	}
	var parts []json.RawMessage
	if err := json.Unmarshal(b, &parts); err != nil {
		return err
	}
	if len(parts) != 3 {
		return fmt.Errorf("an input event has %d parts, not 3", len(parts))
	}
	if err := json.Unmarshal(parts[0], &e.kind); err != nil {
		return err
	}
	switch e.kind {
	case "k":
		return errors.Join(json.Unmarshal(parts[1], &e.keysym), json.Unmarshal(parts[2], &e.down))
	case "b":
		if err := errors.Join(json.Unmarshal(parts[1], &e.button), json.Unmarshal(parts[2], &e.down)); err != nil {
			return err
		}
		if e.button < 1 || e.button > 7 {
			return fmt.Errorf("no mouse button %d", e.button)
		}
		return nil
	case "m":
		return errors.Join(json.Unmarshal(parts[1], &e.x), json.Unmarshal(parts[2], &e.y))
	}
	return fmt.Errorf("no input event %q", e.kind)
}

// inputs does what the browser's packets say, once each and in order, and
// knows which keys and buttons are down, to let go of them at the end.
type inputs struct {
	to   Input
	size func() image.Point

	mu      sync.Mutex
	done    uint32
	keys    map[uint32]bool
	buttons map[byte]bool
	closed  bool
}

func newInputs(to Input, size func() image.Point) *inputs {
	return &inputs{to: to, size: size, keys: map[uint32]bool{}, buttons: map[byte]bool{}}
}

// packet does the events of a packet that weren't done yet. It returns the
// answer to it, and whether there were any.
func (in *inputs) packet(b []byte) (ack []byte, fresh bool, err error) {
	var p inputPacket
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, false, err
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.closed {
		return nil, false, nil
	}
	if p.First > in.done+1 {
		// The browser sends all that isn't confirmed, so this can't happen
		// unless it's another browser's.
		return nil, false, fmt.Errorf("input starts at %d, after %d", p.First, in.done)
	}
	var errs []error
	for i, e := range p.Events {
		n := p.First + uint32(i)
		if n <= in.done {
			continue
		}
		in.done, fresh = n, true
		errs = append(errs, in.do(e))
	}
	ack, err = json.Marshal(inputAck{Done: in.done})
	return ack, fresh, errors.Join(append(errs, err)...)
}

func (in *inputs) do(e inputEvent) error {
	switch e.kind {
	case "":
		return nil
	case "k":
		if e.down {
			in.keys[e.keysym] = true
		} else {
			delete(in.keys, e.keysym)
		}
		return in.to.Key(e.keysym, e.down)
	case "b":
		if e.down {
			in.buttons[e.button] = true
		} else {
			delete(in.buttons, e.button)
		}
		return in.to.Button(e.button, e.down)
	}
	size := in.size()
	at := func(f float64, n int) int {
		return min(n-1, max(0, int(math.Floor(f*float64(n)))))
	}
	return in.to.Move(image.Pt(at(e.x, size.X), at(e.y, size.Y)))
}

// close lets go of what's down, and takes no more.
func (in *inputs) close() {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.closed = true
	for k := range in.keys {
		_ = in.to.Key(k, false)
	}
	for b := range in.buttons {
		_ = in.to.Button(b, false)
	}
}
