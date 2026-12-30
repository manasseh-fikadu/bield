package screen

import (
	"hash/maphash"
	"image"
	"math/bits"
)

// tileWidth and tileHeight are the size of a tile in the screen's pixels.
const (
	tileWidth  = 256
	tileHeight = 64
)

// tiles knows what each part of the screen looked like, to tell what really
// changed. A desktop with a compositor, such as GNOME, says that all of the
// screen changed when a cursor blinks, and scaling all of a big screen takes
// longer than anything else.
type tiles struct {
	seed maphash.Seed
	size image.Point
	// sums has a hash of each tile, row by row, or 0 if it isn't known.
	sums []uint64
}

// reset forgets every tile, for a screen of a size.
func (t *tiles) reset(size image.Point) {
	if t.size == (image.Point{}) {
		t.seed = maphash.MakeSeed()
	}
	t.size = size
	t.sums = make([]uint64, ceilDiv(size.X, tileWidth)*ceilDiv(size.Y, tileHeight))
}

// changed returns the parts of p that differ from what the tiles know, and
// remembers p. A tile that isn't known counts as changed if fresh says so. One
// that p has only a part of always does, and isn't known afterward.
func (t *tiles) changed(p Pixels, fresh bool) []image.Rectangle {
	if p.Rect.Empty() {
		return nil
	}
	screen := image.Rectangle{Max: t.size}
	across := ceilDiv(t.size.X, tileWidth)
	var out []image.Rectangle
	for ty := p.Rect.Min.Y / tileHeight; ty*tileHeight < p.Rect.Max.Y; ty++ {
		var row image.Rectangle
		for tx := p.Rect.Min.X / tileWidth; tx*tileWidth < p.Rect.Max.X; tx++ {
			tile := image.Rect(tx*tileWidth, ty*tileHeight, (tx+1)*tileWidth, (ty+1)*tileHeight).Intersect(screen)
			sum := &t.sums[ty*across+tx]
			was, now := *sum, uint64(0)
			if tile.In(p.Rect) {
				now = t.sum(p, tile)
			}
			*sum = now
			if now == 0 || was != now && (was != 0 || fresh) {
				row = row.Union(tile.Intersect(p.Rect))
			}
		}
		if row.Empty() {
			continue
		}
		if n := len(out) - 1; n >= 0 && out[n].Max.Y == row.Min.Y && out[n].Min.X == row.Min.X && out[n].Max.X == row.Max.X {
			out[n].Max.Y = row.Max.Y
			continue
		}
		out = append(out, row)
	}
	return out
}

// sum returns a hash of a tile that's in p, which is never 0.
func (t *tiles) sum(p Pixels, tile image.Rectangle) uint64 {
	var sum uint64
	left, n := (tile.Min.X-p.Rect.Min.X)*4, tile.Dx()*4
	for y := tile.Min.Y - p.Rect.Min.Y; y < tile.Max.Y-p.Rect.Min.Y; y++ {
		at := y*p.Stride + left
		// The multiplier is odd, so that the order of the rows counts.
		sum = bits.RotateLeft64(sum, 7)*0x9e3779b97f4a7c15 + maphash.Bytes(t.seed, p.Pix[at:at+n])
	}
	return max(1, sum)
}

// forget makes the tiles that r touches unknown.
func (t *tiles) forget(r image.Rectangle) {
	across := ceilDiv(t.size.X, tileWidth)
	for ty := r.Min.Y / tileHeight; ty*tileHeight < r.Max.Y; ty++ {
		for tx := r.Min.X / tileWidth; tx*tileWidth < r.Max.X; tx++ {
			t.sums[ty*across+tx] = 0
		}
	}
}
