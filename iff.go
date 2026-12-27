package ilbm

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
)

// chunkHeaderLen is the size of a chunk header: a four byte ID and a big-endian
// 32-bit payload length.
const chunkHeaderLen = 8

// unexpectedEOF maps a clean end of stream onto io.ErrUnexpectedEOF, so a truncated
// file cannot be mistaken for one that simply ended. Every read in this package goes
// through it.
func unexpectedEOF(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// iffReader walks the chunks of an IFF FORM. Chunk payloads are padded to an even
// length with a byte that is not counted in the payload length, and every chunk must
// fit inside the FORM, so a chunk that claims more bytes than the FORM has left is
// rejected rather than allowed to run off the end.
type iffReader struct {
	r io.Reader

	// remain is the number of unread bytes in the FORM payload, counting whatever
	// is left of the current chunk.
	remain int64
	// left is the number of unread bytes in the current chunk's payload, and pad
	// is the padding byte that follows it, if any.
	left int64
	pad  int64
	// id is the current chunk's four byte ID, empty before the first next call.
	id string
}

// newIFFReader reads the FORM header from r and returns a reader positioned before
// the first chunk, along with the form type. Reads are buffered, since a chunk header
// is only eight bytes, so r may be left positioned past the end of the FORM.
func newIFFReader(r io.Reader) (*iffReader, string, error) {
	br := bufio.NewReader(r)
	var hdr [12]byte
	if _, err := io.ReadFull(br, hdr[:]); err != nil {
		return nil, "", unexpectedEOF(err)
	}
	if string(hdr[0:4]) != idFORM {
		return nil, "", FormatError("not an IFF FORM")
	}
	size := int64(binary.BigEndian.Uint32(hdr[4:8]))
	if size < 4 {
		return nil, "", FormatError("FORM shorter than its form type")
	}
	return &iffReader{r: br, remain: size - 4}, string(hdr[8:12]), nil
}

// next advances to the chunk after the current one, skipping any of its payload the
// caller did not read. It reports false at the end of the FORM.
func (ir *iffReader) next() (bool, error) {
	if err := ir.discard(ir.left + ir.pad); err != nil {
		return false, err
	}
	ir.left, ir.pad, ir.id = 0, 0, ""

	if ir.remain < chunkHeaderLen {
		// Fewer than eight bytes cannot be another chunk. A non-zero remainder
		// is padding or junk the writer left inside the FORM, which is common
		// enough that it is not worth rejecting the file over.
		return false, ir.discard(ir.remain)
	}
	var hdr [chunkHeaderLen]byte
	if _, err := io.ReadFull(ir.r, hdr[:]); err != nil {
		return false, unexpectedEOF(err)
	}
	ir.remain -= chunkHeaderLen

	size := int64(binary.BigEndian.Uint32(hdr[4:8]))
	if size > ir.remain {
		return false, FormatError("chunk extends past the end of the FORM")
	}
	ir.id = string(hdr[0:4])
	ir.left = size
	// An odd-length chunk is followed by a pad byte, except at the very end of a
	// FORM whose writer left it off.
	if size&1 != 0 && ir.remain > size {
		ir.pad = 1
	}
	return true, nil
}

// maxChunkPayload bounds a chunk read whole into memory. The declared length is
// untrusted and 32 bits wide, and the FORM length that bounds it is no better, so a
// 30-byte input could otherwise ask for a two gigabyte buffer. Only the descriptive
// chunks are read this way, and the largest of those in the wild is a thumbnail of a
// few tens of kilobytes.
const maxChunkPayload = 1 << 20

// payload reads and returns the whole of the current chunk's payload. The buffer
// grows with the data actually read rather than being sized from the header, so a
// chunk that lies about its length costs no more than the bytes it really has.
func (ir *iffReader) payload() ([]byte, error) {
	if ir.left > maxChunkPayload {
		return nil, FormatError("chunk payload too large")
	}
	want := ir.left
	b, err := io.ReadAll(ir)
	if err != nil {
		return nil, err
	}
	if int64(len(b)) != want {
		return nil, io.ErrUnexpectedEOF
	}
	return b, nil
}

// Read reads from the current chunk's payload, reporting io.EOF at its end. A reader
// may return io.EOF along with the last bytes it has, which is a truncated file only
// when the payload needed more.
func (ir *iffReader) Read(p []byte) (int, error) {
	if ir.left == 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > ir.left {
		p = p[:ir.left]
	}
	n, err := ir.r.Read(p)
	ir.left -= int64(n)
	ir.remain -= int64(n)
	if ir.left == 0 && errors.Is(err, io.EOF) {
		err = nil
	}
	return n, unexpectedEOF(err)
}

// discard drops the next n bytes of the FORM.
func (ir *iffReader) discard(n int64) error {
	if n <= 0 {
		return nil
	}
	if _, err := io.CopyN(io.Discard, ir.r, n); err != nil {
		return unexpectedEOF(err)
	}
	ir.remain -= n
	return nil
}
