// Package screen sends a machine's screen to a browser as H.264 video over
// WebRTC, and types and clicks for it. It's what cmd/bield-desktop runs on
// the machine.
//
// Bield starts that program over SSH for each desktop it opens. The program
// speaks to the hub in JSON lines on its standard input and output (see
// package wire), which the hub passes on to the browser and back, and stops when
// its input ends. The video and the input don't go that way: they go straight
// between the browser and the machine, or through the hub's relay (see
// package relay).
package screen

import (
	"image"
)

// Source is a screen: what's on it, and its keyboard and mouse. Package x11
// has one for X11.
type Source interface {
	// Size is the screen's size in pixels.
	Size() image.Point
	// Changed has a signal once something on the screen, its size or its
	// cursor changed.
	Changed() <-chan struct{}
	// Damage returns what changed since it was last called, and forgets it.
	Damage() ([]image.Rectangle, error)
	// Grab reads part of the screen. It's valid until the next Grab.
	Grab(r image.Rectangle) (Pixels, error)
	// Cursor returns the pointer's picture if it changed since it was last
	// called, or nil.
	Cursor() *Cursor
	// Resize asks for a screen of another size, which only a virtual
	// desktop's can take.
	Resize(size image.Point) error
	// SetClipboard puts text on the clipboard.
	SetClipboard(text string) error
	Input
	Close() error
}

// Input is a screen's keyboard and mouse.
type Input interface {
	// Key presses or releases a key, by its X keysym.
	Key(keysym uint32, down bool) error
	// Move moves the pointer to a pixel.
	Move(p image.Point) error
	// Button presses or releases a mouse button, as X numbers them: 1 is
	// left, 2 middle, 3 right, and 4 to 7 scroll up, down, left and right.
	Button(button byte, down bool) error
}

// Pixels are part of a screen, in 32 bits a pixel: blue, green, red and a
// byte that says nothing.
type Pixels struct {
	Pix    []byte
	Stride int
	// Rect is where on the screen they are. Pix starts at its top left.
	Rect image.Rectangle
}

// Cursor is a mouse pointer's picture.
type Cursor struct {
	Image *image.NRGBA
	// Hot is the pixel of it that points.
	Hot image.Point
}

// Encoder turns pictures of one size into H.264. Package x264 has one.
type Encoder interface {
	// Convert takes part of a screen of the given size into the next frame,
	// scaled to the encoder's size. to is the part of the frame to draw, and
	// from has at least the pixels under it.
	Convert(from Pixels, screen image.Point, to image.Rectangle)
	// Encode encodes the frame as it is now, in Annex B. The result is valid
	// until the next Encode. A key frame needs no frame before it. Quality is
	// how close it is to the original, as x264's CRF: lower is closer.
	Encode(key bool, kbps, quality int) ([]byte, error)
	Close()
}

// NewEncoder makes an Encoder of pictures of a size, whose sides are even.
type NewEncoder func(size image.Point, kbps int) (Encoder, error)

// maxSide is the longest side of the video.
const maxSide = 4096

// videoSize returns how big the video of a screen is, to fit in a view, or
// at the screen's own size if view is empty. It keeps the screen's shape,
// never makes it bigger, and both sides are even, as H.264 has them here.
func videoSize(screen, view image.Point) image.Point {
	if view.X <= 0 || view.Y <= 0 {
		view = screen
	}
	f := min(1, float64(view.X)/float64(screen.X), float64(view.Y)/float64(screen.Y),
		maxSide/float64(max(screen.X, screen.Y)))
	even := func(n int) int { return max(16, int(float64(n)*f+0.5)&^1) }
	return image.Pt(even(screen.X), even(screen.Y))
}

// frameRect returns the part of a frame that a changed part of the screen
// shows in, on even pixels, since four pixels share a color.
func frameRect(changed image.Rectangle, screen, frame image.Point) image.Rectangle {
	r := image.Rect(
		changed.Min.X*frame.X/screen.X, changed.Min.Y*frame.Y/screen.Y,
		ceilDiv(changed.Max.X*frame.X, screen.X), ceilDiv(changed.Max.Y*frame.Y, screen.Y))
	r.Min.X, r.Min.Y = r.Min.X&^1, r.Min.Y&^1
	r.Max.X, r.Max.Y = (r.Max.X+1)&^1, (r.Max.Y+1)&^1
	return r.Intersect(image.Rectangle{Max: frame})
}

// screenRect returns the part of the screen under a part of a frame.
func screenRect(r image.Rectangle, screen, frame image.Point) image.Rectangle {
	return image.Rect(
		r.Min.X*screen.X/frame.X, r.Min.Y*screen.Y/frame.Y,
		ceilDiv(r.Max.X*screen.X, frame.X), ceilDiv(r.Max.Y*screen.Y, frame.Y),
	).Intersect(image.Rectangle{Max: screen})
}

func ceilDiv(a, b int) int { return (a + b - 1) / b }
