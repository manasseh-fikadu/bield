package screen

import "github.com/manasseh-fikadu/bield/internal/screen/wire"

// control is what goes over the data channel of that name: a view from the
// browser when its size changes, text for the clipboard, and the pointer's
// picture and the screen's size to the browser.
type control struct {
	Type string     `json:"type"`
	View *wire.View `json:"view,omitempty"`
	Text string     `json:"text,omitempty"`
	// PNG is the pointer, and X and Y the pixel of it that points.
	PNG []byte `json:"png,omitempty"`
	X   int    `json:"x,omitempty"`
	Y   int    `json:"y,omitempty"`
	// Width and Height are the screen's.
	Width  int `json:"width,omitempty"`
	Height int `json:"height,omitempty"`
}

const (
	controlView      = "view"
	controlClipboard = "clipboard"
	controlCursor    = "cursor"
	controlScreen    = "screen"
)
