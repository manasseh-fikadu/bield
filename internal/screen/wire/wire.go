// Package wire is what the hub, the browser and bield-desktop on a machine
// say to each other to set up a desktop that comes as video (see package
// screen), and the ports it uses. It's apart from package screen, so the hub
// doesn't carry WebRTC.
package wire

// The UDP ports bield-desktop uses on the machine, for a tailnet policy or a
// firewall to let through.
const (
	MinPort = 4720
	MaxPort = 4739
)

// Message is what the program, the hub and the browser say to each other to
// set up a desktop, as a line of JSON.
type Message struct {
	Type MessageType `json:"type"`
	// SDP is an offer or an answer.
	SDP string `json:"sdp,omitempty"`
	// View is how the browser wants the picture, in an offer.
	View *View `json:"view,omitempty"`
	// Candidate is an address to reach a side at, as the browser's
	// RTCIceCandidate has it.
	Candidate *Candidate `json:"candidate,omitempty"`
	// Width and Height are the screen's size, in ready.
	Width  int `json:"width,omitempty"`
	Height int `json:"height,omitempty"`
	// Relayed says the video goes through the hub's relay, in connected.
	Relayed bool `json:"relayed,omitempty"`
	// Message is for people, in error.
	Message string `json:"message,omitempty"`
	// Relay is how to use the hub's relay, which the hub adds to ready.
	Relay *Relay `json:"relay,omitempty"`
}

// MessageType is what a Message is.
type MessageType string

const (
	// MessageReady is the program's first: it has the screen, and waits for
	// an offer.
	MessageReady MessageType = "ready"
	// MessageOffer comes from the browser, and MessageAnswer answers it.
	MessageOffer  MessageType = "offer"
	MessageAnswer MessageType = "answer"
	// MessageCandidate comes from either side.
	MessageCandidate MessageType = "candidate"
	// MessageConnected says the video goes out.
	MessageConnected MessageType = "connected"
	// MessageInput tells the hub that someone uses the desktop, at most
	// every few seconds.
	MessageInput MessageType = "input"
	// MessageError is why the desktop can't open or go on.
	MessageError MessageType = "error"
)

// FromBrowser reports whether the browser may say a message of this type to
// the program.
func (t MessageType) FromBrowser() bool { return t == MessageOffer || t == MessageCandidate }

// Candidate is an address to reach a side of a WebRTC connection at.
type Candidate struct {
	Candidate        string  `json:"candidate"`
	SDPMid           *string `json:"sdpMid,omitempty"`
	SDPMLineIndex    *uint16 `json:"sdpMLineIndex,omitempty"`
	UsernameFragment *string `json:"usernameFragment,omitempty"`
}

// Relay is a TURN server and one session's way in.
type Relay struct {
	URL      string `json:"url"`
	Username string `json:"username"`
	Password string `json:"password"`
}

// View is how the browser wants the picture.
type View struct {
	// Width and Height are the room there is for it, in pixels. The video is
	// scaled down to fit. With neither, it's as big as the screen.
	Width  int `json:"width"`
	Height int `json:"height"`
	// Resize asks a virtual desktop to take that size.
	Resize bool `json:"resize,omitempty"`
}
