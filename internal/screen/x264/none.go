//go:build !x264

// Package x264 encodes a screen as H.264 with x264.
//
// It needs x264 and a C compiler, which most builds of Bield don't have, so
// it's empty but for an error without the build tag x264. x264 is under the
// GPL, and so is a program with it.
package x264

import (
	"errors"
	"image"

	"github.com/manasseh-fikadu/bield/internal/screen"
)

// New says that this build has no encoder.
func New(image.Point, int) (screen.Encoder, error) {
	return nil, errors.New("this bield-desktop was built without x264 (build it with -tags x264)")
}
