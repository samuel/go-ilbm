package ilbm

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"io"
	"reflect"
	"testing"
	"testing/iotest"
)

// smallImage is an 8 by 2 paletted image for tests about the chunks around the pixels.
func smallImage() *testImage {
	return &testImage{
		form: FormILBM, planes: 2, compress: CompressionNone, w: 8, h: 2,
		palette: colorRamp(4), values: rampValues(8, 2, 4),
	}
}

// appendChunks adds chunks to the end of a file and extends its FORM to cover them.
func appendChunks(file []byte, chunks ...[]byte) []byte {
	file = bytes.Clone(file)
	for _, c := range chunks {
		file = append(file, c...)
	}
	//nolint:gosec // G115: test inputs are tiny.
	binary.BigEndian.PutUint32(file[4:8], uint32(len(file)-8))
	return file
}

// TestChunksAfterBodyDoNotRedescribeIt covers BMHD, CAMG and CMAP chunks that follow
// the pixels they would describe. The result has to be the same as without them, and in
// particular a preview must not be decoded with one header's settings and the other's
// dimensions.
func TestChunksAfterBodyDoNotRedescribeIt(t *testing.T) {
	tiny := append([]byte{0, 8, 0, 1}, bytes.Repeat([]byte{0xff}, 16)...)
	masked := smallImage()
	masked.masking, masked.mask = MaskHasMask, maskEvery(8, 2, 3)
	transparent := smallImage()
	transparent.masking, transparent.trans = MaskHasTransparentColor, 1
	halfBrite := smallImage()
	halfBrite.planes, halfBrite.viewMode, halfBrite.palette = 6, ModeExtraHalfBrite, colorRamp(32)
	sixPlanes := smallImage()
	sixPlanes.planes = 6

	for _, tc := range []struct {
		name string
		img  *testImage
		late []byte
	}{
		{"a BMHD without the mask", masked, rawChunk(idBMHD, appendBMHD(smallImage().header()))},
		{"a BMHD with more planes", smallImage(), rawChunk(idBMHD, appendBMHD(BitMapHeader{Width: 8, Height: 2, NPlanes: 8}))},
		{"a malformed BMHD", smallImage(), rawChunk(idBMHD, nil)},
		{"a CAMG", sixPlanes, rawChunk(idCAMG, []byte{0, 0, 0x08, 0})},
		{"a CMAP", smallImage(), rawChunk(idCMAP, appendCMAP(grayRamp(4)))},
		{"a CMAP with a transparent color", transparent, rawChunk(idCMAP, appendCMAP(grayRamp(4)))},
		{"a CMAP with Extra HalfBrite", halfBrite, rawChunk(idCMAP, appendCMAP(grayRamp(32)))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tc.img.extra = []extraChunk{{idTINY, tiny}}
			file := tc.img.build()
			want, err := DecodeFile(bytes.NewReader(file))
			if err != nil {
				t.Fatalf("DecodeFile: %v", err)
			}
			got, err := DecodeFile(bytes.NewReader(appendChunks(file, tc.late)))
			if err != nil {
				t.Fatalf("DecodeFile with the late chunk: %v", err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("the late chunk changed the result to %+v, want %+v", got, want)
			}
		})
	}
}

// TestMetadataAfterBody pins that the chunks with no say over the pixels are still read
// on the far side of them.
func TestMetadataAfterBody(t *testing.T) {
	t.Parallel()
	x, err := DecodeFile(bytes.NewReader(appendChunks(smallImage().build(),
		rawChunk(idANNO, []byte("late")),
		rawChunk(idCRNG, []byte{0, 0, 0x40, 0x00, 0, 1, 0, 3}))))
	if err != nil {
		t.Fatalf("DecodeFile: %v", err)
	}
	if want := []TextChunk{{idANNO, "late"}}; !reflect.DeepEqual(x.Text, want) {
		t.Errorf("Text = %q, want %q", x.Text, want)
	}
	if len(x.ColorRanges) != 1 {
		t.Errorf("len(ColorRanges) = %d, want 1", len(x.ColorRanges))
	}
}

// TestDamageAfterBody covers files that go wrong once the image is complete. The image
// is returned, along with the metadata before the damage.
func TestDamageAfterBody(t *testing.T) {
	file := appendChunks(smallImage().build(), rawChunk(idANNO, []byte("kept")))
	longForm := func(n uint32) []byte {
		b := bytes.Clone(file)
		binary.BigEndian.PutUint32(b[4:8], binary.BigEndian.Uint32(b[4:8])+n)
		return b
	}
	for _, tc := range []struct {
		name string
		in   []byte
	}{
		{"a FORM length that includes its own header", longForm(8)},
		{"a FORM length far past the end", longForm(1000)},
		{"a chunk past the end of the FORM", appendChunks(file, rawChunkSized(idANNO, []byte("xx"), 500, false))},
		{"a truncated chunk", func() []byte {
			b := appendChunks(file, rawChunk(idANNO, []byte("truncated!")))
			return b[:len(b)-4]
		}()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			x, err := DecodeFile(bytes.NewReader(tc.in))
			if err != nil {
				t.Fatalf("DecodeFile: %v", err)
			}
			if want := []TextChunk{{idANNO, "kept"}}; !reflect.DeepEqual(x.Text, want) {
				t.Errorf("Text = %q, want %q", x.Text, want)
			}
		})
	}

	// A failing reader is not a damaged file.
	errRead := errors.New("read failed")
	r := io.MultiReader(bytes.NewReader(longForm(1000)), iotest.ErrReader(errRead))
	if img, err := Decode(r); !errors.Is(err, errRead) || img != nil {
		t.Errorf("Decode = %v, %v, want nil and the reader's own error", img, err)
	}
}

// TestOversizedMetadata covers an optional chunk too large to read into memory, which
// is skipped wherever it is.
func TestOversizedMetadata(t *testing.T) {
	t.Parallel()
	big := make([]byte, maxChunkPayload+1)
	ti := smallImage()
	ti.extra = []extraChunk{{idANNO, big}, {idTINY, big}, {idNAME, []byte("kept")}}
	x, err := DecodeFile(bytes.NewReader(appendChunks(ti.build(), rawChunk(idTEXT, big))))
	if err != nil {
		t.Fatalf("DecodeFile: %v", err)
	}
	if want := []TextChunk{{idNAME, "kept"}}; !reflect.DeepEqual(x.Text, want) {
		t.Errorf("Text has %d chunks, want only %q", len(x.Text), want)
	}
	if x.Thumbnail != nil {
		t.Error("Thumbnail is set from an oversized TINY chunk")
	}
}

// TestReaderBehavior decodes every fixture through readers that return short reads, or
// io.EOF along with the last bytes, both of which io.Reader allows. One input ends in a
// metadata chunk, which is read whole and so sees that io.EOF.
func TestReaderBehavior(t *testing.T) {
	inputs := map[string][]byte{
		"ends in metadata": appendChunks(smallImage().build(), rawChunk(idANNO, []byte("note"))),
	}
	for _, path := range fixtures(t) {
		b := readFixture(t, path[len("testdata/"):])
		inputs[path] = b
	}
	for name, b := range inputs {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			want, err := DecodeFile(bytes.NewReader(b))
			if err != nil {
				t.Fatalf("DecodeFile: %v", err)
			}
			for wrapper, wrap := range map[string]func(io.Reader) io.Reader{
				"DataErrReader": iotest.DataErrReader,
				"OneByteReader": iotest.OneByteReader,
				"HalfReader":    iotest.HalfReader,
			} {
				got, err := DecodeFile(wrap(bytes.NewReader(b)))
				if err != nil {
					t.Errorf("%s: %v", wrapper, err)
				} else if !reflect.DeepEqual(got, want) {
					t.Errorf("%s: the decoded file differs", wrapper)
				}
			}
		})
	}
}

// TestIFFReaderDataWithEOF pins the same rule on the chunk reader itself, which
// buffering would otherwise hide.
func TestIFFReaderDataWithEOF(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		left int64
		want errCheck
	}{
		{"complete", 4, noError},
		{"truncated", 5, wraps(io.ErrUnexpectedEOF)},
	} {
		ir := &iffReader{r: iotest.DataErrReader(bytes.NewReader([]byte("data"))), remain: tc.left, left: tc.left}
		_, err := ir.payload()
		tc.want.check(t, tc.name, err)
	}
}

// TestLongPalette covers a CMAP with more entries than a pixel can select.
func TestLongPalette(t *testing.T) {
	for _, tc := range []struct {
		name     string
		planes   int
		viewMode ViewMode
		want     int
	}{
		{"2 planes", 2, 0, 4},
		{"HAM6", 6, ModeHAM, 16},
		{"HAM8", 8, ModeHAM, 64},
		{"Extra HalfBrite", 6, ModeExtraHalfBrite, 64},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ti := smallImage()
			ti.planes, ti.viewMode = tc.planes, tc.viewMode
			ti.palette = colorRamp(256)
			x, err := DecodeFile(bytes.NewReader(ti.build()))
			if err != nil {
				t.Fatalf("DecodeFile: %v", err)
			}
			if len(x.Palette) != tc.want {
				t.Errorf("len(Palette) = %d, want %d", len(x.Palette), tc.want)
			}
			if pal, ok := x.Image.(*image.Paletted); ok && len(pal.Palette) != tc.want {
				t.Errorf("the image palette has %d entries, want %d", len(pal.Palette), tc.want)
			}
		})
	}
}

// TestGeneratedRampSpansBase pins that the grayscale ramp for a file with no CMAP runs
// from black to white over the colors the pixels can select, which for these modes is
// fewer than the bitplanes could index.
func TestGeneratedRampSpansBase(t *testing.T) {
	for _, tc := range []struct {
		name     string
		planes   int
		viewMode ViewMode
		base     int
	}{
		{"HAM6", 6, ModeHAM, 16},
		{"HAM8", 8, ModeHAM, 64},
		{"Extra HalfBrite", 6, ModeExtraHalfBrite, 32},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ti := smallImage()
			ti.planes, ti.viewMode, ti.palette = tc.planes, tc.viewMode, nil
			// The first two pixels are the darkest and lightest base colors.
			ti.values = make([]uint32, 8*2)
			ti.values[1] = uint32(tc.base - 1) //nolint:gosec // G115: at most 63.
			x, err := DecodeFile(bytes.NewReader(ti.build()))
			if err != nil {
				t.Fatalf("DecodeFile: %v", err)
			}
			for i, want := range grayRamp(tc.base) {
				if got := toNRGBA(x.Palette[i]); got != want {
					t.Errorf("palette[%d] = %v, want %v", i, got, want)
				}
			}
			for px, want := range []byte{0, 0xff} {
				if got := toNRGBA(x.Image.At(px, 0)); got.R != want || got.G != want || got.B != want {
					t.Errorf("pixel %d = %v, want gray %d", px, got, want)
				}
			}
		})
	}
}
