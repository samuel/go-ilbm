package cycle

import (
	"image/color"
	"testing"
	"time"

	"samuelks.com/ilbm"
)

// FuzzNew animates arbitrary ranges. They come straight from a file, so none of their
// fields can be trusted, and the work and output have to stay bounded whatever they say.
func FuzzNew(f *testing.F) {
	f.Add(uint8(16), uint8(1), uint8(0), uint8(15), uint16(16384), int64(0), []byte(nil), false)
	f.Add(uint8(255), uint8(1), uint8(0), uint8(63), uint16(1), int64(0), []byte(nil), true)
	f.Add(uint8(4), uint8(2), uint8(0), uint8(3), uint16(0), int64(1<<62), []byte(nil), true)
	f.Add(uint8(4), uint8(3), uint8(9), uint8(2), uint16(9000), int64(0), []byte{6, 0xff, 0, 1, 0, 1, 2, 3}, false)

	f.Fuzz(func(t *testing.T, colors, kind, low, high uint8, rate uint16, interval int64, cells []byte, reverse bool) {
		cr := ilbm.ColorRange{
			Kind: ilbm.RangeKind(kind % 4), Low: low, High: high, Rate: rate,
			Interval: time.Duration(interval), Active: true, Reverse: reverse,
		}
		for ; len(cells) >= 4; cells = cells[4:] {
			cr.TrueColors = append(cr.TrueColors, ilbm.DRNGColor{Cell: cells[0], R: cells[1]})
			cr.Registers = append(cr.Registers, ilbm.DRNGIndex{Cell: cells[2], Index: cells[3]})
		}
		// A second range at a fixed rate makes the loops interact.
		pal := ramp(max(int(colors), 2))
		x := testHeader(pal, cr, crng(0, 2, 5000, false))
		x.Header.Masking = ilbm.MaskHasTransparentColor
		x.Header.TransparentColor = uint16(low)

		// The default cap makes each input slow enough that the engine spends the run
		// minimizing them.
		const maxFrames = 64
		a, err := New(x, &Options{MaxFrames: maxFrames})
		if err != nil {
			t.Fatal(err)
		}
		if a.Len() < 1 || a.Len() > maxFrames {
			t.Fatalf("Len() = %d, want 1 to %d", a.Len(), maxFrames)
		}
		if a.Truncated() && a.Len() != maxFrames {
			t.Fatalf("truncated at %d frames", a.Len())
		}
		var buf color.Palette
		for i := range a.Len() {
			if buf = a.AppendPaletteAt(buf[:0], i); len(buf) != len(pal) {
				t.Fatalf("frame %d has %d colors, want %d", i, len(buf), len(pal))
			}
			if a.Len() > 1 && a.DelayAt(i) <= 0 {
				t.Fatalf("frame %d has a delay of %v", i, a.DelayAt(i))
			}
		}
		g := a.GIF(nil)
		if len(g.Image) < 1 || len(g.Image) > a.Len() {
			t.Fatalf("%d GIF frames for %d animation frames", len(g.Image), a.Len())
		}
		for i, d := range g.Delay {
			if d < 0 || d > maxGIFDelay {
				t.Fatalf("GIF frame %d has a delay of %d", i, d)
			}
		}
	})
}
