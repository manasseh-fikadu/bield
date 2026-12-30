//go:build x264

// Package x264 encodes a screen as H.264 with x264.
//
// It needs x264 and a C compiler, which most builds of Bield don't have, so
// it's empty but for an error without the build tag x264. x264 is under the
// GPL, and so is a program with it.
package x264

/*
#cgo pkg-config: x264
#cgo CFLAGS: -O3
#include "enc.h"
*/
import "C"

import (
	"errors"
	"image"
	"runtime"
	"sync"
	"unsafe"

	"github.com/manasseh-fikadu/bield/internal/screen"
)

// bandPixels is how much of the screen is worth a thread of its own.
const bandPixels = 500_000

type encoder struct {
	c       *C.enc
	size    image.Point
	threads int
}

// New makes an encoder of pictures of a size.
func New(size image.Point, kbps int) (screen.Encoder, error) {
	if size.X <= 0 || size.Y <= 0 || size.X%2 != 0 || size.Y%2 != 0 {
		return nil, errors.New("the video's sides have to be even")
	}
	// Each thread takes a slice of the frame. More than a few make it worse
	// and leave less for what's on the screen.
	threads := min(4, max(1, runtime.NumCPU()/2))
	c := C.enc_open(C.int(size.X), C.int(size.Y), C.int(kbps), C.int(threads))
	if c == nil {
		return nil, errors.New("x264 couldn't start")
	}
	return &encoder{c: c, size: size, threads: threads}, nil
}

func (e *encoder) Convert(from screen.Pixels, size image.Point, to image.Rectangle) {
	to = to.Intersect(image.Rectangle{Max: e.size})
	if to.Empty() || from.Rect.Empty() || len(from.Pix) < from.Stride*(from.Rect.Dy()-1)+from.Rect.Dx()*4 {
		return
	}
	// A big change is split up, so it doesn't hold up the frame.
	bands := min(e.threads, from.Rect.Dx()*from.Rect.Dy()/bandPixels+1)
	var wg sync.WaitGroup
	for i := range bands {
		part := to
		part.Min.Y = to.Min.Y + to.Dy()*i/bands&^1
		if i < bands-1 {
			part.Max.Y = to.Min.Y + to.Dy()*(i+1)/bands&^1
		}
		if i == bands-1 {
			e.convert(from, size, part)
			break
		}
		wg.Go(func() { e.convert(from, size, part) })
	}
	wg.Wait()
}

func (e *encoder) convert(from screen.Pixels, size image.Point, to image.Rectangle) {
	C.enc_convert(e.c, (*C.uint8_t)(unsafe.Pointer(&from.Pix[0])), C.int(from.Stride),
		C.int(from.Rect.Min.X), C.int(from.Rect.Min.Y), C.int(from.Rect.Max.X), C.int(from.Rect.Max.Y),
		C.int(size.X), C.int(size.Y),
		C.int(to.Min.X), C.int(to.Min.Y), C.int(to.Max.X), C.int(to.Max.Y))
}

func (e *encoder) Encode(key bool, kbps, quality int) ([]byte, error) {
	var (
		k   C.int
		out *C.uint8_t
	)
	if key {
		k = 1
	}
	n := C.enc_encode(e.c, k, C.int(kbps), C.int(quality), &out)
	if n < 0 {
		return nil, errors.New("x264 couldn't encode a frame")
	}
	if n == 0 {
		return nil, nil
	}
	return unsafe.Slice((*byte)(unsafe.Pointer(out)), int(n)), nil
}

func (e *encoder) Close() {
	if e.c != nil {
		C.enc_close(e.c)
		e.c = nil
	}
}

// planes returns the next frame's brightness and colors, for tests. cgo can't
// be used in a test file.
func (e *encoder) planes() (y, u, v []byte) {
	plane := func(i, w, h int) []byte {
		img := e.c.pic.img
		stride := int(img.i_stride[i])
		all := unsafe.Slice((*byte)(unsafe.Pointer(img.plane[i])), stride*h)
		out := make([]byte, 0, w*h)
		for r := range h {
			out = append(out, all[r*stride:r*stride+w]...)
		}
		return out
	}
	return plane(0, e.size.X, e.size.Y), plane(1, e.size.X/2, e.size.Y/2), plane(2, e.size.X/2, e.size.Y/2)
}
