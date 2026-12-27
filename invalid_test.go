package ilbm

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

// errCheck is what a malformed input is required to produce. It matches by kind
// rather than by message, since the message text is not part of the contract, and it
// is a predicate rather than a sentinel so that neither the table nor this helper has
// to switch on an error's dynamic type — a test that did would itself be wrong about
// wrapped errors, which is exactly what it is here to police.
type errCheck struct {
	desc  string
	match func(error) bool
}

func (c errCheck) check(t *testing.T, what string, err error) {
	t.Helper()
	if !c.match(err) {
		t.Errorf("%s: err is %v (%T), expected %s", what, err, err, c.desc)
	}
}

var (
	noError = errCheck{"no error", func(err error) bool { return err == nil }}
	// The typed errors describe an input file, and are matched by type.
	isFormatError = errCheck{"a FormatError", func(err error) bool {
		var e FormatError
		return errors.As(err, &e)
	}}
	isUnsupportedError = errCheck{"an UnsupportedError", func(err error) bool {
		var e UnsupportedError
		return errors.As(err, &e)
	}}
)

func wraps(target error) errCheck {
	return errCheck{
		desc:  target.Error(),
		match: func(err error) bool { return errors.Is(err, target) },
	}
}

// The BMHD chunk is the first one in every fixture, so its payload starts at a fixed
// offset: twelve bytes of FORM header plus eight of chunk header.
const bmhdOffset = 12 + chunkHeaderLen

// mutable returns a fixture's bytes as a copy the caller can scribble on.
func mutable(t testing.TB, name string) []byte {
	t.Helper()
	return bytes.Clone(readFixture(t, name))
}

func put16(b []byte, off int, v uint16) {
	//nolint:gosec // G115: each conversion takes one byte out of the value.
	b[off], b[off+1] = byte(v>>8), byte(v)
}

// TestDecodeMalformed covers every input the decoder has to reject. Each case says
// whether the rejection belongs to the header walk, which DecodeConfig also runs, so
// that DecodeConfig can never describe a file Decode would refuse.
func TestDecodeMalformed(t *testing.T) {
	for _, tc := range []struct {
		name string
		// mutate builds the input from a copy of a valid fixture.
		mutate func(t *testing.T) []byte
		check  errCheck
		// header is true when the failure happens before any pixel data is read,
		// which means DecodeConfig has to fail on it too.
		header bool
	}{
		{
			name:   "empty input",
			mutate: func(*testing.T) []byte { return nil },
			check:  wraps(io.ErrUnexpectedEOF),
			header: true,
		},
		{
			name:   "not an IFF file",
			mutate: func(*testing.T) []byte { return []byte("this is not an IFF file at all") },
			check:  isFormatError,
			header: true,
		},
		{
			name: "an IFF FORM of another type",
			mutate: func(t *testing.T) []byte {
				b := mutable(t, "angel.lbm")
				copy(b[8:12], "AIFF")
				return b
			},
			check:  isFormatError,
			header: true,
		},
		{
			name: "no BMHD chunk",
			mutate: func(t *testing.T) []byte {
				b := mutable(t, "angel.lbm")
				copy(b[12:16], "XXXX")
				return b
			},
			check:  isFormatError,
			header: true,
		},
		{
			name: "no body chunk",
			mutate: func(t *testing.T) []byte {
				b := mutable(t, "angel.lbm")
				i := bytes.Index(b, []byte(idBODY))
				copy(b[i:i+4], "XXXX")
				return b
			},
			check:  isFormatError,
			header: true,
		},
		{
			name: "a chunk that runs past the end of the FORM",
			mutate: func(t *testing.T) []byte {
				b := mutable(t, "angel.lbm")
				copy(b[16:20], []byte{0x7f, 0xff, 0xff, 0xff})
				return b
			},
			check:  isFormatError,
			header: true,
		},
		{
			name: "a short BMHD chunk",
			mutate: func(*testing.T) []byte {
				return rawForm(FormILBM,
					rawChunk(idBMHD, make([]byte, bmhdLen-1)),
					rawChunk(idBODY, nil))
			},
			check:  isFormatError,
			header: true,
		},
		{
			name: "zero width",
			mutate: func(t *testing.T) []byte {
				b := mutable(t, "angel.lbm")
				put16(b, bmhdOffset, 0)
				return b
			},
			check:  isFormatError,
			header: true,
		},
		{
			name: "zero height",
			mutate: func(t *testing.T) []byte {
				b := mutable(t, "angel.lbm")
				put16(b, bmhdOffset+2, 0)
				return b
			},
			check:  isFormatError,
			header: true,
		},
		{
			name: "more pixels than the decoder will allocate for",
			mutate: func(t *testing.T) []byte {
				b := mutable(t, "angel.lbm")
				put16(b, bmhdOffset, 0xffff)
				put16(b, bmhdOffset+2, 0xffff)
				return b
			},
			check:  isFormatError,
			header: true,
		},
		{
			name: "no bitplanes",
			mutate: func(t *testing.T) []byte {
				b := mutable(t, "angel.lbm")
				b[bmhdOffset+8] = 0
				return b
			},
			check:  isFormatError,
			header: true,
		},
		{
			name: "an unimplemented bitplane count",
			mutate: func(t *testing.T) []byte {
				b := mutable(t, "angel.lbm")
				b[bmhdOffset+8] = 9
				return b
			},
			check:  isUnsupportedError,
			header: true,
		},
		{
			name: "sixteen bitplanes",
			mutate: func(t *testing.T) []byte {
				b := mutable(t, "angel.lbm")
				b[bmhdOffset+8] = 16
				return b
			},
			check:  isUnsupportedError,
			header: true,
		},
		{
			name: "an unknown masking mode",
			mutate: func(t *testing.T) []byte {
				b := mutable(t, "angel.lbm")
				b[bmhdOffset+9] = 4
				return b
			},
			check:  isFormatError,
			header: true,
		},
		{
			name: "Atari ST vertical compression",
			mutate: func(t *testing.T) []byte {
				b := mutable(t, "angel.lbm")
				b[bmhdOffset+10] = byte(CompressionVerticalRLE)
				return b
			},
			check:  isUnsupportedError,
			header: true,
		},
		{
			name: "an unknown compression scheme",
			mutate: func(t *testing.T) []byte {
				b := mutable(t, "angel.lbm")
				b[bmhdOffset+10] = 9
				return b
			},
			check:  isFormatError,
			header: true,
		},
		{
			name: "a chunky bitmap that is not eight bits per pixel",
			mutate: func(t *testing.T) []byte {
				b := mutable(t, "ra.lbm")
				b[bmhdOffset+8] = 4
				return b
			},
			check:  isFormatError,
			header: true,
		},
		{
			name: "a chunky bitmap with a mask plane",
			mutate: func(t *testing.T) []byte {
				b := mutable(t, "ra.lbm")
				b[bmhdOffset+9] = byte(MaskHasMask)
				return b
			},
			check:  isUnsupportedError,
			header: true,
		},
		{
			name: "a chunk claiming a length no buffer should be sized from",
			mutate: func(*testing.T) []byte {
				// Thirty bytes that ask for a two gigabyte palette. The
				// declared length is untrusted, so it must never reach an
				// allocation.
				return append([]byte("FORM\x7f\xff\xff\xffILBMCMAP\x7f\xff\xff\xf0"),
					1, 2, 3)
			},
			check:  isFormatError,
			header: true,
		},
		{
			name: "a truncated body",
			mutate: func(t *testing.T) []byte {
				b := mutable(t, "angel.lbm")
				return b[:len(b)/2]
			},
			check: wraps(io.ErrUnexpectedEOF),
		},
		{
			name: "an empty body",
			mutate: func(t *testing.T) []byte {
				b := mutable(t, "angel.lbm")
				i := bytes.Index(b, []byte(idBODY))
				return b[:i+chunkHeaderLen]
			},
			check: wraps(io.ErrUnexpectedEOF),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			in := tc.mutate(t)
			img, err := Decode(bytes.NewReader(in))
			tc.check.check(t, "Decode", err)
			if err != nil && img != nil {
				t.Error("Decode returned both an image and an error")
			}
			if errors.Is(err, io.EOF) {
				t.Error("a malformed file must not be reported as a clean end of input")
			}
			if !tc.header {
				return
			}
			cfg, err := DecodeConfig(bytes.NewReader(in))
			tc.check.check(t, "DecodeConfig", err)
			if err != nil && (cfg.Width != 0 || cfg.Height != 0) {
				t.Errorf("DecodeConfig returned %dx%d alongside an error", cfg.Width, cfg.Height)
			}
		})
	}
}

// TestDecodeHugeHeaderAllocatesNothing asserts the pixel ceiling is enforced while
// reading the header, before anything is sized from it. Checking where the rejection
// happens is a stronger and less flaky statement than watching the heap while the
// rest of the suite runs in parallel.
func TestDecodeHugeHeaderAllocatesNothing(t *testing.T) {
	t.Parallel()
	hdr := appendBMHD(BitMapHeader{Width: 0xffff, Height: 0xffff, NPlanes: 8})
	in := rawForm(FormILBM, rawChunk(idBMHD, hdr), rawChunk(idBODY, nil))
	if _, err := newDecoder(bytes.NewReader(in)); !isFormatError.match(err) {
		t.Errorf("newDecoder: err is %v (%T), want a FormatError", err, err)
	}
}

// TestDecodeShortMetadataChunks covers metadata chunks too short to parse. They are
// ignored rather than fatal: a writer that truncated a CRNG has still produced a
// perfectly good image.
func TestDecodeShortMetadataChunks(t *testing.T) {
	t.Parallel()
	ti := &testImage{
		form: FormILBM, planes: 4, compress: CompressionNone, w: 8, h: 2,
		palette: colorRamp(16), values: rampValues(8, 2, 16),
	}
	ti.extra = []extraChunk{
		{idCAMG, []byte{0x08}},
		{idGRAB, []byte{0x00}},
		{idDPI, []byte{0x00}},
		{idCRNG, []byte{0x00}},
		{idCCRT, []byte{0x00}},
		{idDRNG, []byte{0x00}},
		// A DRNG whose prefix parses but whose record counts overrun the payload.
		{idDRNG, []byte{8, 24, 0x40, 0x00, 0, 1, 4, 4}},
		{idTINY, []byte{0x00}},
	}
	x, err := DecodeFile(bytes.NewReader(ti.build()))
	if err != nil {
		t.Fatalf("DecodeFile: %v", err)
	}
	if x.ViewMode != 0 {
		t.Errorf("ViewMode = %#x, want 0 from a short CAMG", uint32(x.ViewMode))
	}
	if x.Grab != nil {
		t.Error("Grab is set from a short GRAB chunk")
	}
	if len(x.ColorRanges) != 0 {
		t.Errorf("len(ColorRanges) = %d, want 0 from short chunks", len(x.ColorRanges))
	}
	if x.Thumbnail != nil {
		t.Error("Thumbnail is set from a short TINY chunk")
	}
}

// TestDecodeBrokenThumbnail covers TINY chunks the decoder has to drop. The image
// itself decoded, so the file is not rejected; only the preview is.
func TestDecodeBrokenThumbnail(t *testing.T) {
	for _, tc := range []struct {
		name string
		tiny []byte
	}{
		// A preview whose pixel data stops short of its own dimensions.
		{"truncated body", []byte{0, 4, 0, 2, 1}},
		// A preview claiming to be bigger than the image it previews, which is
		// where a four byte header would otherwise size an allocation.
		{"larger than the image", []byte{0xff, 0xff, 0xff, 0xff}},
		{"zero width", []byte{0, 0, 0, 2, 1, 2, 3, 4}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ti := &testImage{
				form: FormILBM, planes: 4, compress: CompressionNone, w: 8, h: 2,
				palette: colorRamp(16), values: rampValues(8, 2, 16),
			}
			ti.extra = []extraChunk{{idTINY, tc.tiny}}
			x, err := DecodeFile(bytes.NewReader(ti.build()))
			if err != nil {
				t.Fatalf("DecodeFile: %v", err)
			}
			if x.Thumbnail != nil {
				t.Errorf("Thumbnail is %v, want it dropped", x.Thumbnail.Bounds())
			}
			if x.Image.Bounds().Dx() != 8 || x.Image.Bounds().Dy() != 2 {
				t.Errorf("bounds are %v, want the image's own", x.Image.Bounds())
			}
		})
	}
}
