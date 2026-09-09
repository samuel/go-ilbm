package ilbm

import "io"

// planeRowBytes is the number of bytes one bitplane of a scanline occupies. Planar
// rows are padded to a 16-bit boundary, which is what the Amiga blitter wanted.
func planeRowBytes(width int) int {
	return ((width + 15) / 16) * 2
}

// chunkyRowBytes is the number of bytes one scanline of a PBM form occupies: one
// byte per pixel, padded to an even length.
func chunkyRowBytes(width int) int {
	return width + width&1
}

// bitFlags expands a byte to the eight one-bit values it holds, most significant
// bit first. Scattering a bitplane is the decoder's hottest loop, and a table plus a
// multiply keeps it free of the branch a bit test would need per pixel.
var bitFlags = func() [256][8]uint32 {
	var t [256][8]uint32
	for b := range 256 {
		for i := range 8 {
			if b&(0x80>>i) != 0 {
				t[b][i] = 1
			}
		}
	}
	return t
}()

// scatterPlane sets bit plane of each value in row from the corresponding bit of
// src, whose bits run from the most significant bit of the first byte.
func scatterPlane(row []uint32, src []byte, plane uint) {
	bit := uint32(1) << plane
	for i, b := range src {
		if b == 0 {
			continue
		}
		x := i * 8
		if x+8 > len(row) {
			t := &bitFlags[b]
			for j := range len(row) - x {
				row[x+j] |= t[j] * bit
			}
			return
		}
		t := &bitFlags[b]
		d := row[x : x+8 : x+8]
		d[0] |= t[0] * bit
		d[1] |= t[1] * bit
		d[2] |= t[2] * bit
		d[3] |= t[3] * bit
		d[4] |= t[4] * bit
		d[5] |= t[5] * bit
		d[6] |= t[6] * bit
		d[7] |= t[7] * bit
	}
}

// scatterMask sets each byte of mask to 0xff where the corresponding bit of src is
// set, giving the alpha value for that pixel directly.
func scatterMask(mask, src []byte) {
	for i, b := range src {
		if b == 0 {
			continue
		}
		x := i * 8
		n := min(8, len(mask)-x)
		if n <= 0 {
			return
		}
		t := &bitFlags[b]
		for j := range n {
			//nolint:gosec // G115: the table holds only 0 and 1.
			mask[x+j] |= byte(t[j]) * 0xff
		}
	}
}

// readInterleaved decodes an ILBM body, whose scanlines each hold every bitplane in
// turn, followed by the mask plane when the bitmap has one.
func (d *decoder) readInterleaved(src io.Reader, pix []byte, stride int) error {
	w, h := int(d.hdr.Width), int(d.hdr.Height)
	plane := make([]byte, d.rowBytes)
	row := make([]uint32, w)
	var mask []byte
	if d.hdr.Masking == MaskHasMask {
		mask = make([]byte, w)
	}
	for y := range h {
		clear(row)
		for p := range int(d.hdr.NPlanes) {
			if _, err := io.ReadFull(src, plane); err != nil {
				return unexpectedEOF(err)
			}
			scatterPlane(row, plane, uint(p))
		}
		if mask != nil {
			clear(mask)
			if _, err := io.ReadFull(src, plane); err != nil {
				return unexpectedEOF(err)
			}
			scatterMask(mask, plane)
		}
		d.writeRow(pix, stride, y, row, mask)
	}
	return nil
}

// readChunky decodes a PBM body, which is already one byte per pixel.
func (d *decoder) readChunky(src io.Reader, pix []byte, stride int) error {
	w, h := int(d.hdr.Width), int(d.hdr.Height)
	buf := make([]byte, d.rowBytes)
	row := make([]uint32, w)
	for y := range h {
		if _, err := io.ReadFull(src, buf); err != nil {
			return unexpectedEOF(err)
		}
		for x := range w {
			row[x] = uint32(buf[x])
		}
		d.writeRow(pix, stride, y, row, nil)
	}
	return nil
}

// readContiguous decodes an ACBM body, which holds each bitplane in full for the
// whole image, one plane after another, and is never compressed. The pixel values
// are accumulated for the whole image because the last plane's bits are needed
// before any row is complete.
func (d *decoder) readContiguous(src io.Reader, pix []byte, stride int) error {
	w, h := int(d.hdr.Width), int(d.hdr.Height)
	acc := make([]uint32, w*h)
	plane := make([]byte, d.rowBytes)
	readPlane := func(scatter func(row []uint32, y int)) error {
		for y := range h {
			if _, err := io.ReadFull(src, plane); err != nil {
				return unexpectedEOF(err)
			}
			scatter(acc[y*w:(y+1)*w], y)
		}
		return nil
	}
	for p := range int(d.hdr.NPlanes) {
		if err := readPlane(func(row []uint32, _ int) {
			scatterPlane(row, plane, uint(p))
		}); err != nil {
			return err
		}
	}
	var mask []byte
	if d.hdr.Masking == MaskHasMask {
		mask = make([]byte, w*h)
		if err := readPlane(func(_ []uint32, y int) {
			scatterMask(mask[y*w:(y+1)*w], plane)
		}); err != nil {
			return err
		}
	}
	for y := range h {
		var maskRow []byte
		if mask != nil {
			maskRow = mask[y*w : (y+1)*w]
		}
		d.writeRow(pix, stride, y, acc[y*w:(y+1)*w], maskRow)
	}
	return nil
}
