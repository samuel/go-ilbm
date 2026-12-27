package ilbm

import (
	"encoding/binary"
	"image/color"
)

// This file builds ILBM files in memory. Every variant no real fixture covers — HAM,
// Extra HalfBrite, ACBM, the masking modes, a 4-bit CMAP, the odd widths that
// exercise scanline padding — is described here as pixel values plus a header, and
// the expected image is derived from the same values, so the tests can assert exact
// pixels rather than just that decoding did not fail.

// iffBuilder assembles an IFF FORM one chunk at a time.
type iffBuilder struct {
	form   string
	chunks []byte
}

func newIFFBuilder(form string) *iffBuilder {
	return &iffBuilder{form: form}
}

// chunk appends a chunk, padding an odd-length payload as IFF requires.
func (b *iffBuilder) chunk(id string, payload []byte) *iffBuilder {
	var hdr [8]byte
	copy(hdr[:4], id)
	//nolint:gosec // G115: test payloads are far below 4GB.
	binary.BigEndian.PutUint32(hdr[4:], uint32(len(payload)))
	b.chunks = append(b.chunks, hdr[:]...)
	b.chunks = append(b.chunks, payload...)
	if len(payload)&1 != 0 {
		b.chunks = append(b.chunks, 0)
	}
	return b
}

func (b *iffBuilder) bytes() []byte {
	out := make([]byte, 0, len(b.chunks)+12)
	out = append(out, idFORM...)
	var size [4]byte
	//nolint:gosec // G115: test files are far below 4GB.
	binary.BigEndian.PutUint32(size[:], uint32(len(b.chunks)+4))
	out = append(out, size[:]...)
	out = append(out, b.form...)
	return append(out, b.chunks...)
}

// appendBMHD encodes a BitMapHeader as a BMHD chunk payload.
func appendBMHD(h BitMapHeader) []byte {
	b := make([]byte, bmhdLen)
	binary.BigEndian.PutUint16(b[0:2], h.Width)
	binary.BigEndian.PutUint16(b[2:4], h.Height)
	//nolint:gosec // G115: reinterpreting a signed field as its bit pattern.
	binary.BigEndian.PutUint16(b[4:6], uint16(h.X))
	//nolint:gosec // G115: reinterpreting a signed field as its bit pattern.
	binary.BigEndian.PutUint16(b[6:8], uint16(h.Y))
	b[8] = h.NPlanes
	b[9] = byte(h.Masking)
	b[10] = byte(h.Compression)
	binary.BigEndian.PutUint16(b[12:14], h.TransparentColor)
	b[14] = h.XAspect
	b[15] = h.YAspect
	//nolint:gosec // G115: reinterpreting a signed field as its bit pattern.
	binary.BigEndian.PutUint16(b[16:18], uint16(h.PageWidth))
	//nolint:gosec // G115: reinterpreting a signed field as its bit pattern.
	binary.BigEndian.PutUint16(b[18:20], uint16(h.PageHeight))
	return b
}

// appendCMAP encodes a palette as a CMAP chunk payload.
func appendCMAP(pal []color.NRGBA) []byte {
	b := make([]byte, 0, len(pal)*3)
	for _, c := range pal {
		b = append(b, c.R, c.G, c.B)
	}
	return b
}

// testImage is a synthetic bitmap: the pixel values, the mask, and the header that
// describes how they are stored.
type testImage struct {
	form     string
	planes   int
	masking  Masking
	compress Compression
	viewMode ViewMode
	trans    uint16
	w, h     int
	// values holds w*h pixel values: a palette index for the paletted and HAM
	// variants, or the packed color for a deep one.
	values []uint32
	// mask holds w*h bytes, non-zero where the pixel is opaque. It is only used
	// when masking is MaskHasMask.
	mask []byte
	// palette is written as a CMAP chunk, or omitted when nil.
	palette []color.NRGBA
	// extra chunks are appended after CMAP and CAMG, before the body.
	extra []extraChunk
}

// extraChunk is one chunk a test wants in the file beyond the ones build always
// writes, as a raw payload so a test can hand the parser bytes of its own choosing.
type extraChunk struct {
	id      string
	payload []byte
}

// header is the BMHD the test image describes itself with.
func (ti *testImage) header() BitMapHeader {
	return BitMapHeader{
		//nolint:gosec // G115: test dimensions are small.
		Width: uint16(ti.w),
		//nolint:gosec // G115: test dimensions are small.
		Height: uint16(ti.h),
		//nolint:gosec // G115: test plane counts are small.
		NPlanes:          uint8(ti.planes),
		Masking:          ti.masking,
		Compression:      ti.compress,
		TransparentColor: ti.trans,
		XAspect:          1,
		YAspect:          1,
		//nolint:gosec // G115: test dimensions are small.
		PageWidth: int16(ti.w),
		//nolint:gosec // G115: test dimensions are small.
		PageHeight: int16(ti.h),
	}
}

// rowUnits returns the body's scanline units in the order the form type stores them.
// Each unit is compressed independently, which is what the format's writers do and
// what other decoders assume.
func (ti *testImage) rowUnits() [][]byte {
	if ti.form == FormPBM {
		n := chunkyRowBytes(ti.w)
		units := make([][]byte, 0, ti.h)
		for y := range ti.h {
			row := make([]byte, n)
			for x := range ti.w {
				//nolint:gosec // G115: chunky fixtures keep values inside a byte.
				row[x] = byte(ti.values[y*ti.w+x])
			}
			units = append(units, row)
		}
		return units
	}

	gather := func(y, plane int) []byte {
		row := make([]byte, planeRowBytes(ti.w))
		for x := range ti.w {
			if ti.values[y*ti.w+x]&(1<<uint(plane)) != 0 {
				row[x/8] |= 0x80 >> (x % 8)
			}
		}
		return row
	}
	gatherMask := func(y int) []byte {
		row := make([]byte, planeRowBytes(ti.w))
		for x := range ti.w {
			if ti.mask[y*ti.w+x] != 0 {
				row[x/8] |= 0x80 >> (x % 8)
			}
		}
		return row
	}

	var units [][]byte
	if ti.form == FormACBM {
		// ACBM stores each plane in full before the next.
		for p := range ti.planes {
			for y := range ti.h {
				units = append(units, gather(y, p))
			}
		}
		if ti.masking == MaskHasMask {
			for y := range ti.h {
				units = append(units, gatherMask(y))
			}
		}
		return units
	}
	for y := range ti.h {
		for p := range ti.planes {
			units = append(units, gather(y, p))
		}
		if ti.masking == MaskHasMask {
			units = append(units, gatherMask(y))
		}
	}
	return units
}

// build assembles the whole file.
func (ti *testImage) build() []byte {
	b := newIFFBuilder(ti.form)
	b.chunk(idBMHD, appendBMHD(ti.header()))
	if ti.palette != nil {
		b.chunk(idCMAP, appendCMAP(ti.palette))
	}
	if ti.viewMode != 0 {
		var camg [4]byte
		binary.BigEndian.PutUint32(camg[:], uint32(ti.viewMode))
		b.chunk(idCAMG, camg[:])
	}
	for _, c := range ti.extra {
		b.chunk(c.id, c.payload)
	}
	var body []byte
	for _, unit := range ti.rowUnits() {
		if ti.compress == CompressionByteRun1 {
			body = packBits(body, unit)
		} else {
			body = append(body, unit...)
		}
	}
	id := idBODY
	if ti.form == FormACBM {
		id = idABIT
	}
	return b.chunk(id, body).bytes()
}

// maxRun is the longest run or literal one ByteRun1 control byte can encode.
const maxRun = 128

// packBits appends src to dst in the ByteRun1 encoding. It is deliberately a
// separate implementation from the decoder's, so a round trip through both is not
// two views of the same mistake.
func packBits(dst, src []byte) []byte {
	for i := 0; i < len(src); {
		runLen := 1
		for runLen < maxRun && i+runLen < len(src) && src[i+runLen] == src[i] {
			runLen++
		}
		// A run of two costs the same as two literal bytes, so it only pays off
		// when it would start a new packet anyway.
		if runLen >= 3 || (runLen == 2 && i+runLen == len(src)) {
			//nolint:gosec // G115: runLen is in [2, 128], so 257-runLen is a byte.
			dst = append(dst, byte(257-runLen), src[i])
			i += runLen
			continue
		}
		litLen := 1
		for litLen < maxRun && i+litLen < len(src) {
			if i+litLen+2 < len(src) &&
				src[i+litLen] == src[i+litLen+1] && src[i+litLen] == src[i+litLen+2] {
				break
			}
			litLen++
		}
		dst = append(dst, byte(litLen-1))
		dst = append(dst, src[i:i+litLen]...)
		i += litLen
	}
	return dst
}

// grayRamp is an n entry grayscale palette, the same one the decoder generates for a
// file with no CMAP chunk.
func grayRamp(n int) []color.NRGBA {
	pal := make([]color.NRGBA, n)
	for i := range n {
		//nolint:gosec // G115: i is below n, which callers keep at or below 256.
		v := byte(i * 0xff / (n - 1))
		pal[i] = color.NRGBA{R: v, G: v, B: v, A: 0xff}
	}
	return pal
}

// colorRamp is an n entry palette whose components differ from each other, so a
// decoder that mixes up the color components is caught.
func colorRamp(n int) []color.NRGBA {
	pal := make([]color.NRGBA, n)
	for i := range n {
		pal[i] = color.NRGBA{
			R: byte(i * 7 % 251),
			G: byte(i * 13 % 241),
			B: byte(i * 29 % 239),
			A: 0xff,
		}
	}
	return pal
}

// rampValues fills a w by h image with values that cover 0 to limit-1 and vary along
// both axes, so a decoder that transposes or shifts a row is caught.
func rampValues(w, h, limit int) []uint32 {
	v := make([]uint32, w*h)
	for y := range h {
		for x := range w {
			//nolint:gosec // G115: the modulo keeps this below limit.
			v[y*w+x] = uint32((x*3 + y*5) % limit)
		}
	}
	return v
}
