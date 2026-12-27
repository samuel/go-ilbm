package ilbm

import "image/color"

// Hold-And-Modify control codes, in the two bitplanes above the palette index.
const (
	hamSetIndex     = 0 // Take the whole color from the palette
	hamModifyBlue   = 1
	hamModifyRed    = 2
	hamModifyGreen  = 3
	hamControlBits  = 2
	ham6IndexBits   = 4 // HAM6: 4 index bits, so a 16 color base palette
	ham8IndexBits   = 6 // HAM8: 6 index bits, so a 64 color base palette
	halfBriteColors = 32
)

// scaleComponent widens a color component of bits bits to eight bits by repeating
// its high bits into the low ones, so that an all-ones value reaches 0xff.
func scaleComponent(v uint32, bits uint) byte {
	//nolint:gosec // G115: v is masked to bits bits by the caller, so the shift
	// leaves at most eight significant bits.
	return byte(v<<(8-bits) | v>>(2*bits-8))
}

// hamRow expands one row of Hold-And-Modify pixel values into dst, which holds four
// bytes per pixel in R, G, B, A order. Each value either names a palette entry or
// replaces one component of the color held from the pixel to its left.
//
// The row starts from palette entry 0. On real hardware it started from the border
// color, which the file does not record, and entry 0 is what art programs used for
// the border; decoders differ here, and only the leftmost pixels of a row whose
// first value is a modify code are affected.
func hamRow(dst []byte, row []uint32, base [][3]byte, indexBits uint, mask []byte) {
	indexMask := uint32(1)<<indexBits - 1
	var r, g, b byte
	if len(base) > 0 {
		r, g, b = base[0][0], base[0][1], base[0][2]
	}
	for x, v := range row {
		val := v & indexMask
		switch (v >> indexBits) & (1<<hamControlBits - 1) {
		case hamSetIndex:
			if int(val) < len(base) {
				r, g, b = base[val][0], base[val][1], base[val][2]
			}
		case hamModifyBlue:
			b = scaleComponent(val, indexBits)
		case hamModifyRed:
			r = scaleComponent(val, indexBits)
		case hamModifyGreen:
			g = scaleComponent(val, indexBits)
		}
		o := x * 4
		dst[o], dst[o+1], dst[o+2] = r, g, b
		dst[o+3] = 0xff
		if mask != nil {
			dst[o+3] = mask[x]
		}
	}
}

// HalfBritePalette expands an Extra HalfBrite palette to its full 64 entries. The
// top bitplane of an EHB image halves the brightness of the color the lower five
// select, so index 32+i is index i at half intensity. Only the first 32 entries of
// pal are read; a shorter palette is padded with opaque black.
//
// It is exported because the half-brite entries track the live color registers on
// hardware, so anything that changes the base 32 — palette cycling, for one — has to
// derive the other 32 again, and one definition of the derivation is enough.
func HalfBritePalette(pal color.Palette) color.Palette {
	out := make(color.Palette, 2*halfBriteColors)
	base, half := out[:halfBriteColors], out[halfBriteColors:]
	for i := range base {
		c := color.NRGBA{A: 0xff}
		if i < len(pal) {
			c = toNRGBA(pal[i])
		}
		base[i] = c
		half[i] = color.NRGBA{R: c.R / 2, G: c.G / 2, B: c.B / 2, A: c.A}
	}
	return out
}

// toNRGBA converts a palette entry to the concrete type this package builds
// palettes from.
func toNRGBA(c color.Color) color.NRGBA {
	if n, ok := c.(color.NRGBA); ok {
		return n
	}
	n, _ := color.NRGBAModel.Convert(c).(color.NRGBA)
	return n
}
