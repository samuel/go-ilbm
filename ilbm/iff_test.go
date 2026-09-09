package ilbm

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"reflect"
	"testing"
)

// rawChunk builds one chunk, padding an odd-length payload as IFF requires.
func rawChunk(id string, payload []byte) []byte {
	//nolint:gosec // G115: test payloads are tiny.
	return rawChunkSized(id, payload, uint32(len(payload)), len(payload)&1 != 0)
}

// rawChunkSized builds a chunk with an arbitrary declared size and optional pad
// byte, so the walk can be tested against headers no correct writer produces.
func rawChunkSized(id string, payload []byte, size uint32, pad bool) []byte {
	b := make([]byte, 0, len(payload)+9)
	b = append(b, id...)
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], size)
	b = append(b, n[:]...)
	b = append(b, payload...)
	if pad {
		b = append(b, 0)
	}
	return b
}

// rawForm wraps chunks in a FORM whose declared length matches its contents.
func rawForm(formType string, chunks ...[]byte) []byte {
	var body []byte
	for _, c := range chunks {
		body = append(body, c...)
	}
	out := make([]byte, 0, len(body)+12)
	out = append(out, idFORM...)
	var n [4]byte
	//nolint:gosec // G115: test inputs are tiny.
	binary.BigEndian.PutUint32(n[:], uint32(len(body)+4))
	out = append(out, n[:]...)
	out = append(out, formType...)
	return append(out, body...)
}

// formWithTrailingJunk builds a FORM whose declared length covers n extra bytes
// after its last chunk, too few to be another chunk header. Writers leave padding
// there, so it is skipped rather than treated as corruption.
func formWithTrailingJunk(n int) []byte {
	b := rawForm(FormILBM, rawChunk("AAAA", []byte("x")))
	size := binary.BigEndian.Uint32(b[4:8])
	//nolint:gosec // G115: test inputs are tiny.
	binary.BigEndian.PutUint32(b[4:8], size+uint32(n))
	return append(b, make([]byte, n)...)
}

// walk reads every chunk of a FORM and returns the IDs and payloads it found.
func walk(t *testing.T, b []byte) ([]string, [][]byte, error) {
	t.Helper()
	ir, _, err := newIFFReader(bytes.NewReader(b))
	if err != nil {
		return nil, nil, err
	}
	var (
		ids      []string
		payloads [][]byte
	)
	for {
		ok, err := ir.next()
		if err != nil {
			return ids, payloads, err
		}
		if !ok {
			return ids, payloads, nil
		}
		p, err := ir.payload()
		if err != nil {
			return ids, payloads, err
		}
		ids = append(ids, ir.id)
		payloads = append(payloads, p)
	}
}

func TestIFFReaderWalk(t *testing.T) {
	for _, tc := range []struct {
		name     string
		in       []byte
		wantIDs  []string
		wantLast []byte
	}{
		{
			name:     "chunks in order",
			in:       rawForm(FormILBM, rawChunk("AAAA", []byte("one")), rawChunk("BBBB", []byte("two"))),
			wantIDs:  []string{"AAAA", "BBBB"},
			wantLast: []byte("two"),
		},
		{
			name: "an odd-length chunk is followed by a pad byte",
			in: rawForm(FormILBM,
				rawChunk("AAAA", []byte("odd")), rawChunk("BBBB", []byte("even"))),
			wantIDs:  []string{"AAAA", "BBBB"},
			wantLast: []byte("even"),
		},
		{
			name: "a final odd-length chunk may omit its pad byte",
			in: rawForm(FormILBM,
				rawChunk("AAAA", []byte("even")),
				rawChunkSized("BBBB", []byte("odd"), 3, false)),
			wantIDs:  []string{"AAAA", "BBBB"},
			wantLast: []byte("odd"),
		},
		{
			name:     "a zero-length chunk",
			in:       rawForm(FormILBM, rawChunk("AAAA", nil), rawChunk("BBBB", []byte("x"))),
			wantIDs:  []string{"AAAA", "BBBB"},
			wantLast: []byte("x"),
		},
		{
			name:     "junk inside the FORM too short to be a chunk is ignored",
			in:       formWithTrailingJunk(3),
			wantIDs:  []string{"AAAA"},
			wantLast: []byte("x"),
		},
		{
			name: "bytes after the FORM are ignored",
			in: append(rawForm(FormILBM, rawChunk("AAAA", []byte("x"))),
				[]byte("some appended junk")...),
			wantIDs:  []string{"AAAA"},
			wantLast: []byte("x"),
		},
		{
			name:    "an empty FORM",
			in:      rawForm(FormILBM),
			wantIDs: nil,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ids, payloads, err := walk(t, tc.in)
			if err != nil {
				t.Fatalf("walk: %v", err)
			}
			if !reflect.DeepEqual(ids, tc.wantIDs) {
				t.Fatalf("chunk IDs = %v, want %v", ids, tc.wantIDs)
			}
			if tc.wantLast != nil && !bytes.Equal(payloads[len(payloads)-1], tc.wantLast) {
				t.Errorf("last payload = %q, want %q", payloads[len(payloads)-1], tc.wantLast)
			}
		})
	}
}

// TestIFFReaderPadInsideForm covers a writer that left out the pad byte of an
// odd-length chunk in the middle of a FORM. The next header then reads misaligned,
// which has to be an error rather than a panic or a silent misparse.
func TestIFFReaderPadInsideForm(t *testing.T) {
	in := rawForm(FormILBM,
		rawChunkSized("AAAA", []byte("odd"), 3, false),
		rawChunk("BBBB", []byte("x")))
	if _, _, err := walk(t, in); err == nil {
		t.Error("walk succeeded, want an error from the misaligned chunk header")
	}
}

func TestIFFReaderErrors(t *testing.T) {
	for _, tc := range []struct {
		name  string
		in    []byte
		check errCheck
	}{
		{"empty input", nil, wraps(io.ErrUnexpectedEOF)},
		{"truncated FORM header", []byte("FORM\x00\x00"), wraps(io.ErrUnexpectedEOF)},
		{"not a FORM", []byte("JUNK\x00\x00\x00\x04ILBM"), isFormatError},
		{"FORM shorter than its form type", []byte("FORM\x00\x00\x00\x02ILBM"), isFormatError},
		{
			"a chunk that runs past the end of the FORM",
			rawForm(FormILBM, rawChunkSized("AAAA", []byte("x"), 0xffff, false)),
			isFormatError,
		},
		{
			"junk inside the FORM too short to be a chunk",
			formWithTrailingJunk(3),
			noError,
		},
		{
			"a chunk header cut short",
			append(rawForm(FormILBM, rawChunk("AAAA", []byte("xxxx")))[:12], []byte("AA")...),
			wraps(io.ErrUnexpectedEOF),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, _, err := walk(t, tc.in)
			tc.check.check(t, "walk", err)
		})
	}
}

// TestIFFReaderTruncatedPayload covers a chunk whose declared length the FORM allows
// but the stream does not reach.
func TestIFFReaderTruncatedPayload(t *testing.T) {
	full := rawForm(FormILBM, rawChunk("AAAA", bytes.Repeat([]byte("x"), 64)))
	_, _, err := walk(t, full[:len(full)-10])
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("err is %v, want io.ErrUnexpectedEOF", err)
	}
	if errors.Is(err, io.EOF) {
		t.Error("a truncated chunk must not report io.EOF")
	}
}

// TestIFFReaderSkipsUnread covers advancing past a chunk whose payload the caller
// never read, which is how every chunk this package has no use for is skipped.
func TestIFFReaderSkipsUnread(t *testing.T) {
	in := rawForm(FormILBM,
		rawChunk("DPPS", bytes.Repeat([]byte("x"), 110)),
		rawChunk("BBBB", []byte("found")))
	ir, formType, err := newIFFReader(bytes.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if formType != FormILBM {
		t.Errorf("form type = %q, want %q", formType, FormILBM)
	}
	// Advance twice without reading the first payload at all.
	for range 2 {
		if ok, err := ir.next(); err != nil || !ok {
			t.Fatalf("next: ok=%v err=%v", ok, err)
		}
	}
	p, err := ir.payload()
	if err != nil {
		t.Fatal(err)
	}
	if string(p) != "found" {
		t.Errorf("payload = %q, want %q", p, "found")
	}
}
