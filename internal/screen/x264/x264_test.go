//go:build x264

package x264

import (
	"bytes"
	"image"
	"math/rand/v2"
	"testing"

	"github.com/manasseh-fikadu/bield/internal/screen"
)

func paint(size image.Point, at func(x, y int) [3]byte) screen.Pixels {
	p := screen.Pixels{Pix: make([]byte, size.X*size.Y*4), Stride: size.X * 4, Rect: image.Rectangle{Max: size}}
	for y := range size.Y {
		for x := range size.X {
			c := at(x, y)
			copy(p.Pix[y*p.Stride+x*4:], c[:])
		}
	}
	return p
}

func part(p screen.Pixels, r image.Rectangle) screen.Pixels {
	return screen.Pixels{Pix: p.Pix[r.Min.Y*p.Stride+r.Min.X*4:], Stride: p.Stride, Rect: r}
}

func TestEncoder(t *testing.T) {
	size, video := image.Pt(1500, 1000), image.Pt(676, 450)
	white := paint(size, func(int, int) [3]byte { return [3]byte{255, 255, 255} })
	e, err := New(video, 2000)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	e.Convert(white, size, image.Rectangle{Max: video})
	frame, err := e.Encode(true, 2000, 22)
	if err != nil {
		t.Fatal(err)
	}
	// It starts with the SPS, which the browser needs with each key frame.
	if !bytes.HasPrefix(frame, []byte{0, 0, 0, 1, 0x67}) {
		t.Errorf("a key frame starts with % x, want an SPS", frame[:min(8, len(frame))])
	}
	if frame, err = e.Encode(false, 2000, 22); err != nil || len(frame) > 200 {
		t.Errorf("the same picture again took %d bytes, %v", len(frame), err)
	}
	if frame, err = e.Encode(false, 500, 17); err != nil || len(frame) > 200 {
		t.Errorf("at another rate and quality it took %d bytes, %v", len(frame), err)
	}
}

func TestNew_odd(t *testing.T) {
	if _, err := New(image.Pt(101, 100), 1000); err == nil {
		t.Error("New took an odd side")
	}
}

func TestConvert_colors(t *testing.T) {
	size := image.Pt(64, 64)
	tests := []struct {
		name    string
		bgr     [3]byte
		y, u, v int
	}{
		{"white", [3]byte{255, 255, 255}, 235, 128, 128},
		{"black", [3]byte{0, 0, 0}, 16, 128, 128},
		{"red", [3]byte{0, 0, 255}, 82, 90, 240},
		{"green", [3]byte{0, 255, 0}, 145, 54, 34},
		{"blue", [3]byte{255, 0, 0}, 41, 240, 110},
	}
	for _, tt := range tests {
		for _, video := range []image.Point{size, image.Pt(48, 48)} {
			c, err := New(video, 1000)
			if err != nil {
				t.Fatal(err)
			}
			c.Convert(paint(size, func(int, int) [3]byte { return tt.bgr }), size, image.Rectangle{Max: video})
			y, u, v := c.(*encoder).planes()
			near := func(a byte, b int) bool { return int(a)-b <= 1 && b-int(a) <= 1 }
			if !near(y[100], tt.y) || !near(u[50], tt.u) || !near(v[50], tt.v) {
				t.Errorf("%s at %v is %d %d %d, want %d %d %d", tt.name, video, y[100], u[50], v[50], tt.y, tt.u, tt.v)
			}
			c.Close()
		}
	}
}

// Drawing only what changed has to give the same frame as drawing it all.
func TestConvert_parts(t *testing.T) {
	size, video := image.Pt(1111, 777), image.Pt(500, 350)
	rnd := rand.New(rand.NewPCG(1, 2))
	noise := paint(size, func(int, int) [3]byte { return [3]byte{byte(rnd.Uint32()), byte(rnd.Uint32()), byte(rnd.Uint32())} })
	all, err := New(video, 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer all.Close()
	some, err := New(video, 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer some.Close()
	all.Convert(noise, size, image.Rectangle{Max: video})
	for y := 0; y < video.Y; y += 70 {
		for x := 0; x < video.X; x += 50 {
			to := image.Rect(x, y, x+50, y+70)
			from := image.Rect(to.Min.X*size.X/video.X, to.Min.Y*size.Y/video.Y,
				(to.Max.X*size.X+video.X-1)/video.X, (to.Max.Y*size.Y+video.Y-1)/video.Y)
			some.Convert(part(noise, from), size, to)
		}
	}
	a, b, c := all.(*encoder).planes()
	d, e, f := some.(*encoder).planes()
	if !bytes.Equal(a, d) || !bytes.Equal(b, e) || !bytes.Equal(c, f) {
		t.Error("the parts don't add up to the whole")
	}
}

func BenchmarkFrame(b *testing.B) {
	size, video := image.Pt(3000, 2000), image.Pt(1350, 900)
	text := paint(size, func(x, y int) [3]byte {
		if (x*7+y*13)%23 < 6 && y%24 < 16 {
			return [3]byte{220, 220, 220}
		}
		return [3]byte{30, 30, 30}
	})
	b.Run("convert", func(b *testing.B) {
		e, _ := New(video, 4000)
		defer e.Close()
		for b.Loop() {
			e.Convert(text, size, image.Rectangle{Max: video})
		}
	})
	b.Run("convert-line", func(b *testing.B) {
		e, _ := New(video, 4000)
		defer e.Close()
		for b.Loop() {
			e.Convert(part(text, image.Rect(0, 1000, 600, 1040)), size, image.Rect(0, 450, 270, 468))
		}
	})
	b.Run("encode-still", func(b *testing.B) {
		e, _ := New(video, 4000)
		defer e.Close()
		e.Convert(text, size, image.Rectangle{Max: video})
		for b.Loop() {
			_, _ = e.Encode(false, 4000, 27)
		}
	})
	b.Run("scroll", func(b *testing.B) {
		e, _ := New(video, 4000)
		defer e.Close()
		n := 0
		for b.Loop() {
			n++
			shift := n * 8 % 900
			e.Convert(screen.Pixels{Pix: text.Pix[shift*text.Stride:], Stride: text.Stride, Rect: image.Rect(0, 0, 3000, 1100)}, image.Pt(3000, 1100), image.Rectangle{Max: video})
			_, _ = e.Encode(false, 4000, 27)
		}
	})
}
