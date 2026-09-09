package ilbm

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

// TestByteRunReader covers the ByteRun1 packet types and the boundaries between
// them. The encoder the fixtures are built with is a separate implementation, so a
// round trip through both is not two views of one mistake.
func TestByteRunReader(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   []byte
		want []byte
	}{
		{"literal one", []byte{0x00, 'a'}, []byte("a")},
		{"literal three", []byte{0x02, 'a', 'b', 'c'}, []byte("abc")},
		{"literal 128", append([]byte{0x7f}, bytes.Repeat([]byte("x"), 128)...), bytes.Repeat([]byte("x"), 128)},
		{"run two", []byte{0xff, 'a'}, []byte("aa")},
		{"run three", []byte{0xfe, 'a'}, []byte("aaa")},
		{"run 128", []byte{0x81, 'a'}, bytes.Repeat([]byte("a"), 128)},
		{"no-op alone", []byte{0x80, 0x00, 'a'}, []byte("a")},
		{"no-op between packets", []byte{0x00, 'a', 0x80, 0xff, 'b'}, []byte("abb")},
		{"literal then run", []byte{0x01, 'a', 'b', 0xfd, 'c'}, []byte("abcccc")},
		{"run then literal", []byte{0xfd, 'c', 0x01, 'a', 'b'}, []byte("ccccab")},
		{"empty input", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := io.ReadAll(newByteRunReader(bytes.NewReader(tc.in)))
			if err != nil {
				t.Fatalf("ReadAll: %v", err)
			}
			if !bytes.Equal(got, tc.want) {
				t.Errorf("decoded %q, want %q", got, tc.want)
			}
		})
	}
}

// TestByteRunReaderTruncated covers a stream that stops inside a packet, in both the
// value and the literal position. Running out between packets is not an error here:
// only the caller knows how many pixels it still needs, so it is io.ReadFull that
// turns a short read into io.ErrUnexpectedEOF.
func TestByteRunReaderTruncated(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   []byte
	}{
		{"run without its value", []byte{0xfe}},
		{"literal cut short", []byte{0x03, 'a', 'b'}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			buf := make([]byte, 64)
			_, err := io.ReadFull(newByteRunReader(bytes.NewReader(tc.in)), buf)
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Errorf("err is %v, want io.ErrUnexpectedEOF", err)
			}
			if errors.Is(err, io.EOF) {
				t.Error("a truncated stream must not report io.EOF")
			}
		})
	}
}

// TestByteRunReaderEndsBetweenPackets covers a stream that runs out cleanly, which
// is not the decompressor's error to report: the body simply holds fewer pixels than
// the header promised, and it is the scanline reader's io.ReadFull that turns that
// into io.ErrUnexpectedEOF.
func TestByteRunReaderEndsBetweenPackets(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   []byte
	}{
		{"nothing at all", nil},
		{"a no-op and nothing more", []byte{0x80}},
		{"a complete packet and nothing more", []byte{0x00, 'a'}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newByteRunReader(bytes.NewReader(tc.in))
			if _, err := io.ReadAll(r); err != nil {
				t.Fatalf("ReadAll: %v", err)
			}
			var buf [1]byte
			if _, err := r.Read(buf[:]); !errors.Is(err, io.EOF) {
				t.Errorf("err is %v, want io.EOF", err)
			}
		})
	}
}

// TestByteRunReaderSpansReads covers a run and a literal being split across several
// Read calls, which is what happens when a run is longer than the scanline the
// caller is filling.
func TestByteRunReaderSpansReads(t *testing.T) {
	src := []byte{0x81, 'a', 0x7f}
	src = append(src, bytes.Repeat([]byte("b"), 128)...)
	r := newByteRunReader(bytes.NewReader(src))
	for i := range 32 {
		buf := make([]byte, 8)
		if _, err := io.ReadFull(r, buf); err != nil {
			t.Fatalf("read %d: %v", i, err)
		}
		want := bytes.Repeat([]byte("a"), 8)
		if i >= 16 {
			want = bytes.Repeat([]byte("b"), 8)
		}
		if !bytes.Equal(buf, want) {
			t.Fatalf("read %d = %q, want %q", i, buf, want)
		}
	}
}

// TestPackBitsRoundTrip checks the test-local encoder against the decoder over
// inputs that exercise every packet-boundary decision, and that the encoding never
// comes out longer than a literal-only one would.
func TestPackBitsRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   []byte
	}{
		{"empty", nil},
		{"single", []byte{1}},
		{"pair same", []byte{1, 1}},
		{"run of two mid", []byte{1, 2, 2, 3}},
		{"run of three mid", []byte{1, 2, 2, 2, 3}},
		{"exactly 128 same", bytes.Repeat([]byte{7}, 128)},
		{"129 same", bytes.Repeat([]byte{7}, 129)},
		{"exactly 128 distinct", incrementing(128)},
		{"129 distinct", incrementing(129)},
		{"alternating", alternating(200)},
		{"all zero", make([]byte, 300)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			enc := packBits(nil, tc.in)
			if maxLen := len(tc.in) + (len(tc.in)+maxRun-1)/maxRun; len(enc) > maxLen {
				t.Errorf("encoded to %d bytes, more than the %d a literal-only encoding needs",
					len(enc), maxLen)
			}
			got := make([]byte, len(tc.in))
			if _, err := io.ReadFull(newByteRunReader(bytes.NewReader(enc)), got); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if !bytes.Equal(got, tc.in) {
				t.Errorf("round trip gave %v, want %v", got, tc.in)
			}
		})
	}
}

func incrementing(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i)
	}
	return b
}

func alternating(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		if i&1 != 0 {
			b[i] = 0xff
		}
	}
	return b
}
