package ilbm

import (
	"bufio"
	"io"
)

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
	r *bufio.Reader
	// run is the byte the current repeat run emits, and runLeft is how many
	// copies of it are still owed. litLeft is how many bytes of the current
	// literal are still unread.
	run     byte
	runLeft int
	litLeft int
}

func newByteRunReader(r io.Reader) *byteRunReader {
	return &byteRunReader{r: bufio.NewReader(r)}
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
		case d.litLeft > 0:
			c, err := io.ReadFull(d.r, p[n:n+min(d.litLeft, len(p)-n)])
			d.litLeft -= c
			n += c
			if err != nil {
				return n, unexpectedEOF(err)
			}
		default:
			if err := d.nextPacket(); err != nil {
				return n, err
			}
		}
	}
	return n, nil
}

// nextPacket reads one control byte, and the byte a repeat run repeats.
func (d *byteRunReader) nextPacket() error {
	c, err := d.r.ReadByte()
	if err != nil {
		// A clean end of stream between packets is a genuine end of input
		// here: the caller is asking for more pixels than the body holds, and
		// only the caller knows how many it needed.
		return err
	}
	switch {
	case c == 0x80:
		// No operation, per the specification.
	case c > 0x80:
		if d.run, err = d.r.ReadByte(); err != nil {
			return unexpectedEOF(err)
		}
		d.runLeft = 257 - int(c)
	default:
		d.litLeft = int(c) + 1
	}
	return nil
}
