package screen

import (
	"hash/maphash"
	"image"
)

// sweeper knows whether a screen looks as it did the last time, unless it was
// told to forget that.
type sweeper struct {
	seed maphash.Seed
	sum  uint64
	size image.Point
}

func (s *sweeper) changed(p Pixels) bool {
	if s.size == (image.Point{}) {
		s.seed = maphash.MakeSeed()
	}
	var h maphash.Hash
	h.SetSeed(s.seed)
	size := p.Rect.Size()
	for y := range size.Y {
		row := p.Pix[y*p.Stride:]
		_, _ = h.Write(row[:size.X*4])
	}
	sum := h.Sum64()
	was, first := s.sum, s.size != size
	s.sum, s.size = sum, size
	return !first && sum != was
}

func (s *sweeper) forget() { s.size = image.Point{} }
