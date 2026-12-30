package screen

import (
	"errors"
	"fmt"
	"image"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestVideoSize(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name               string
		screen, view, want image.Point
	}{
		{"no view", image.Pt(1920, 1080), image.Point{}, image.Pt(1920, 1080)},
		{"fits the width", image.Pt(3000, 2000), image.Pt(1350, 2000), image.Pt(1350, 900)},
		{"fits the height", image.Pt(3000, 2000), image.Pt(3000, 1000), image.Pt(1500, 1000)},
		{"never bigger", image.Pt(1280, 800), image.Pt(3840, 2160), image.Pt(1280, 800)},
		{"even sides", image.Pt(1367, 769), image.Point{}, image.Pt(1366, 768)},
		{"a huge screen", image.Pt(7680, 4320), image.Point{}, image.Pt(4096, 2304)},
		{"a tiny view", image.Pt(1920, 1080), image.Pt(1, 1), image.Pt(16, 16)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := videoSize(tt.screen, tt.view); got != tt.want {
				t.Errorf("videoSize(%v, %v) = %v, want %v", tt.screen, tt.view, got, tt.want)
			}
		})
	}
}

func TestFrameRect(t *testing.T) {
	t.Parallel()
	screen, frame := image.Pt(3000, 2000), image.Pt(1350, 900)
	for _, r := range []image.Rectangle{
		image.Rect(0, 0, 1, 1), image.Rect(2999, 1999, 3000, 2000), image.Rect(101, 203, 157, 219), {Max: screen},
	} {
		to := frameRect(r, screen, frame)
		if to.Empty() || !to.In(image.Rectangle{Max: frame}) || to.Min.X%2+to.Min.Y%2+to.Max.X%2+to.Max.Y%2 != 0 {
			t.Errorf("frameRect(%v) = %v, want even pixels of the frame", r, to)
		}
		if from := screenRect(to, screen, frame); !r.In(from) || !from.In(image.Rectangle{Max: screen}) {
			t.Errorf("screenRect(%v) = %v, want it to have %v in it", to, from, r)
		}
	}
}

func TestMerge(t *testing.T) {
	t.Parallel()
	screen := image.Rect(0, 0, 100, 100)
	apart := make([]image.Rectangle, 0, 10)
	for i := range 10 {
		apart = append(apart, image.Rect(i*10, 0, i*10+5, 5))
	}
	tests := []struct {
		name     string
		in, want []image.Rectangle
	}{
		{"apart", apart[:2], apart[:2]},
		{"overlapping", []image.Rectangle{image.Rect(0, 0, 10, 10), image.Rect(20, 0, 30, 10), image.Rect(5, 5, 25, 8)}, []image.Rectangle{image.Rect(0, 0, 30, 10)}},
		{"off the screen", []image.Rectangle{image.Rect(200, 0, 210, 10), image.Rect(90, 90, 200, 200)}, []image.Rectangle{image.Rect(90, 90, 100, 100)}},
		{"too many", apart, []image.Rectangle{image.Rect(0, 0, 95, 5)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := merge(tt.in, screen); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("merge(%v) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestTiles(t *testing.T) {
	t.Parallel()
	size := image.Pt(700, 200)
	all := Pixels{Pix: make([]byte, size.X*size.Y*4), Stride: size.X * 4, Rect: image.Rectangle{Max: size}}
	part := func(r image.Rectangle) Pixels {
		return Pixels{Pix: all.Pix[r.Min.Y*all.Stride+r.Min.X*4:], Stride: all.Stride, Rect: r}
	}
	change := func(x, y int) { all.Pix[y*all.Stride+x*4]++ }
	var s tiles
	s.reset(size)
	if got := s.changed(all, false); got != nil {
		t.Errorf("a sweep of a screen it doesn't know = %v", got)
	}
	steps := []struct {
		name   string
		change []image.Point
		look   image.Rectangle
		want   []image.Rectangle
	}{
		{"nothing", nil, all.Rect, nil},
		{"one tile", []image.Point{{300, 70}}, all.Rect, []image.Rectangle{image.Rect(256, 64, 512, 128)}},
		{"the corner, which isn't a whole tile", []image.Point{{699, 199}}, all.Rect, []image.Rectangle{image.Rect(512, 192, 700, 200)}},
		{"tiles of a row", []image.Point{{0, 0}, {699, 0}}, all.Rect, []image.Rectangle{image.Rect(0, 0, 700, 64)}},
		{"tiles of a column", []image.Point{{0, 0}, {0, 64}, {600, 128}}, all.Rect, []image.Rectangle{image.Rect(0, 0, 256, 128), image.Rect(512, 128, 700, 192)}},
		{"part of a tile", nil, image.Rect(10, 10, 20, 20), []image.Rectangle{image.Rect(10, 10, 20, 20)}},
		{"all after a part", nil, all.Rect, []image.Rectangle{image.Rect(0, 0, 256, 64)}},
		{"all again", nil, all.Rect, nil},
	}
	for _, st := range steps {
		for _, p := range st.change {
			change(p.X, p.Y)
		}
		if got := s.changed(part(st.look), true); !slices.Equal(got, st.want) {
			t.Errorf("%s: changed = %v, want %v", st.name, got, st.want)
		}
	}
	s.reset(size)
	if got := s.changed(all, true); !slices.Equal(got, []image.Rectangle{all.Rect}) {
		t.Errorf("after a reset, changed = %v, want all of it", got)
	}
}

// hands writes down what's typed and clicked.
type hands struct{ did []string }

func (h *hands) Key(sym uint32, down bool) error {
	h.did = append(h.did, fmt.Sprintf("key %#x %v", sym, down))
	if sym == 0xbad {
		return errors.New("no such key")
	}
	return nil
}
func (h *hands) Move(p image.Point) error {
	h.did = append(h.did, fmt.Sprintf("move %v", p))
	return nil
}
func (h *hands) Button(b byte, down bool) error {
	h.did = append(h.did, fmt.Sprintf("button %d %v", b, down))
	return nil
}

func TestInputs(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		packets []string
		did     []string
		ack     string
		err     string
	}{
		{
			name:    "one of each",
			packets: []string{`{"n":1,"e":[["m",0.5,0.25],["b",1,true],["b",1,false],["k",97,true],["k",97,false]]}`},
			did:     []string{"move (50,20)", "button 1 true", "button 1 false", "key 0x61 true", "key 0x61 false"},
			ack:     `{"n":5}`,
		},
		{
			name:    "sent again",
			packets: []string{`{"n":1,"e":[["k",97,true]]}`, `{"n":1,"e":[["k",97,true],["k",97,false]]}`, `{"n":1,"e":[["k",97,true]]}`},
			did:     []string{"key 0x61 true", "key 0x61 false"},
			ack:     `{"n":2}`,
		},
		{
			name:    "moves that others made pointless",
			packets: []string{`{"n":1,"e":[0,0,["m",0,0]]}`},
			did:     []string{"move (0,0)"},
			ack:     `{"n":3}`,
		},
		{
			name:    "a packet that skips some",
			packets: []string{`{"n":3,"e":[["k",97,true]]}`},
			err:     "input starts at 3, after 0",
		},
		{
			name:    "off the screen",
			packets: []string{`{"n":1,"e":[["m",-4,7]]}`},
			did:     []string{"move (0,79)"},
			ack:     `{"n":1}`,
		},
		{
			name:    "a key that fails doesn't stop the rest",
			packets: []string{`{"n":1,"e":[["k",2989,true],["k",97,true]]}`},
			did:     []string{"key 0xbad true", "key 0x61 true", "key 0xbad false", "key 0x61 false"},
			ack:     `{"n":2}`,
			err:     "no such key",
		},
		{name: "no such button", packets: []string{`{"n":1,"e":[["b",9,true]]}`}, err: "no mouse button 9"},
		{name: "no such event", packets: []string{`{"n":1,"e":[["z",1,true]]}`}, err: `no input event "z"`},
		{name: "too short", packets: []string{`{"n":1,"e":[["k",1]]}`}, err: "2 parts"},
		{name: "lets go at the end", packets: []string{`{"n":1,"e":[["b",3,true]]}`}, did: []string{"button 3 true", "button 3 false"}, ack: `{"n":1}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := &hands{}
			in := newInputs(h, func() image.Point { return image.Pt(100, 80) })
			var (
				ack []byte
				err error
			)
			for _, p := range tt.packets {
				ack, _, err = in.packet([]byte(p))
			}
			if tt.err == "" && err != nil || tt.err != "" && (err == nil || !strings.Contains(err.Error(), tt.err)) {
				t.Errorf("error = %v, want %q", err, tt.err)
			}
			if string(ack) != tt.ack {
				t.Errorf("answer = %s, want %s", ack, tt.ack)
			}
			in.close()
			if tt.name == "a key that fails doesn't stop the rest" {
				// It lets go of them in any order.
				if len(h.did) != len(tt.did) {
					t.Errorf("did %q, want %q", h.did, tt.did)
				}
				return
			}
			if !reflect.DeepEqual(h.did, tt.did) {
				t.Errorf("did %q, want %q", h.did, tt.did)
			}
		})
	}
}
