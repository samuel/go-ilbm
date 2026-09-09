package ilbm

import "io"

// byteRunReader decompresses the ByteRun1 scheme, which the PackBits algorithm also
// uses: a control byte of 0 to 127 introduces that many plus one literal bytes, a
// control byte of 129 to 255 repeats the byte after it 257 minus the control byte
// times, and 128 is a no-op.
//
// The spec compresses each scanline independently, so a run never crosses one. This
// reader does not rely on that: it hands out decompressed bytes on demand and lets a
// run span whatever the caller asks for, which decodes files whose writer ignored the
// rule and is byte-for-byte identical for every file whose writer did not.
type byteRunReader struct {
	r io.Reader
	// buf holds one control byte or one literal read.
	buf [128]byte
	// run is the byte the current repeat run emits, and runLeft is how many
	// copies of it are still owed. lit is what is left of the current literal.
	run     byte
	runLeft int
	lit     []byte
}

func newByteRunReader(r io.Reader) *byteRunReader {
	return &byteRunReader{r: r}
}

func (d *byteRunReader) Read(p []byte) (int, error) {
	var n int
	for n < len(p) {
		switch {
		case d.runLeft > 0:
			c := min(d.runLeft, len(p)-n)
			for i := range c {
				p[n+i] = d.run
			}
			d.runLeft -= c
			n += c
		case len(d.lit) > 0:
			c := copy(p[n:], d.lit)
			d.lit = d.lit[c:]
			n += c
		default:
			if err := d.nextPacket(); err != nil {
				if n > 0 {
					return n, nil
				}
				return 0, err
			}
		}
	}
	return n, nil
}

// nextPacket reads one control byte and whatever follows it.
func (d *byteRunReader) nextPacket() error {
	if _, err := io.ReadFull(d.r, d.buf[:1]); err != nil {
		// A clean end of stream between packets is a genuine end of input
		// here: the caller is asking for more pixels than the body holds, and
		// only the caller knows how many it needed.
		return err
	}
	switch c := d.buf[0]; {
	case c == 0x80:
		// No operation, per the specification.
		return nil
	case c > 0x80:
		if _, err := io.ReadFull(d.r, d.buf[:1]); err != nil {
			return unexpectedEOF(err)
		}
		d.run = d.buf[0]
		d.runLeft = 257 - int(c)
	default:
		n := int(c) + 1
		if _, err := io.ReadFull(d.r, d.buf[:n]); err != nil {
			return unexpectedEOF(err)
		}
		d.lit = d.buf[:n]
	}
	return nil
}
