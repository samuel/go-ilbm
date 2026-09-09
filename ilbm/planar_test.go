package ilbm

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"reflect"
	"testing"
)

func TestPlaneRowBytes(t *testing.T) {
	// Planar scanlines are padded to a 16-bit boundary, so the row size only
	// changes every 16 pixels.
	for _, tc := range []struct{ width, want int }{
		{1, 2}, {7, 2}, {8, 2}, {15, 2}, {16, 2},
		{17, 4}, {31, 4}, {32, 4}, {33, 6}, {320, 40}, {640, 80},
	} {
		if got := planeRowBytes(tc.width); got != tc.want {
			t.Errorf("planeRowBytes(%d) = %d, want %d", tc.width, got, tc.want)
		}
	}
}

func TestChunkyRowBytes(t *testing.T) {
	// Chunky scanlines are one byte per pixel padded to an even length.
	for _, tc := range []struct{ width, want int }{
		{1, 2}, {2, 2}, {3, 4}, {20, 20}, {21, 22}, {320, 320},
	} {
		if got := chunkyRowBytes(tc.width); got != tc.want {
			t.Errorf("chunkyRowBytes(%d) = %d, want %d", tc.width, got, tc.want)
		}
	}
}

// TestScatterPlane covers the bit order within a plane row: the leftmost pixel is
// the most significant bit of the first byte.
func TestScatterPlane(t *testing.T) {
	for _, tc := range []struct {
		name  string
		src   []byte
		plane uint
		width int
		want  []uint32
	}{
		{"leftmost bit", []byte{0x80, 0x00}, 0, 4, []uint32{1, 0, 0, 0}},
		{"rightmost bit of a byte", []byte{0x01, 0x00}, 0, 9, []uint32{0, 0, 0, 0, 0, 0, 0, 1, 0}},
		{"first bit of the second byte", []byte{0x00, 0x80}, 0, 9, []uint32{0, 0, 0, 0, 0, 0, 0, 0, 1}},
		{"a higher plane", []byte{0xa0, 0x00}, 3, 4, []uint32{8, 0, 8, 0}},
		{"all set", []byte{0xff, 0x00}, 1, 8, []uint32{2, 2, 2, 2, 2, 2, 2, 2}},
		{"row shorter than the padding", []byte{0xff, 0xff}, 0, 3, []uint32{1, 1, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			row := make([]uint32, tc.width)
			scatterPlane(row, tc.src, tc.plane)
			if !reflect.DeepEqual(row, tc.want) {
				t.Errorf("row = %v, want %v", row, tc.want)
			}
		})
	}
}

// TestScatterPlaneAccumulates covers several planes combining into one value, which
// is what makes a pixel's index.
func TestScatterPlaneAccumulates(t *testing.T) {
	row := make([]uint32, 8)
	// Plane 0 set on even pixels, plane 2 set on the first four.
	scatterPlane(row, []byte{0xaa, 0x00}, 0)
	scatterPlane(row, []byte{0xf0, 0x00}, 2)
	want := []uint32{5, 4, 5, 4, 1, 0, 1, 0}
	if !reflect.DeepEqual(row, want) {
		t.Errorf("row = %v, want %v", row, want)
	}
}

func TestScatterMask(t *testing.T) {
	mask := make([]byte, 9)
	scatterMask(mask, []byte{0x81, 0x80})
	want := []byte{0xff, 0, 0, 0, 0, 0, 0, 0xff, 0xff}
	if !bytes.Equal(mask, want) {
		t.Errorf("mask = %v, want %v", mask, want)
	}
}

// TestFormLayoutsAgree builds the same logical image as an ILBM, an ACBM and a PBM
// and checks all three decode identically. The three layouts store the same bits in
// three different orders, so a mistake in any one of them shows up here.
func TestFormLayoutsAgree(t *testing.T) {
	const w, h = 21, 7
	values := rampValues(w, h, 256)
	pal := colorRamp(256)

	var want *image.Paletted
	for _, tc := range []struct {
		name     string
		form     string
		compress Compression
	}{
		{"ILBM uncompressed", FormILBM, CompressionNone},
		{"ILBM ByteRun1", FormILBM, CompressionByteRun1},
		{"ACBM", FormACBM, CompressionNone},
		{"PBM uncompressed", FormPBM, CompressionNone},
		{"PBM ByteRun1", FormPBM, CompressionByteRun1},
	} {
		ti := &testImage{
			form: tc.form, planes: 8, compress: tc.compress,
			w: w, h: h, palette: pal, values: values,
		}
		img, err := Decode(bytes.NewReader(ti.build()))
		if err != nil {
			t.Fatalf("%s: Decode: %v", tc.name, err)
		}
		got, ok := img.(*image.Paletted)
		if !ok {
			t.Fatalf("%s: Decode returned %T, want *image.Paletted", tc.name, img)
		}
		if want == nil {
			want = got
			continue
		}
		if !bytes.Equal(got.Pix, want.Pix) {
			t.Errorf("%s: pixels differ from the ILBM uncompressed layout", tc.name)
		}
	}
}

// TestPlaneCounts covers every paletted depth at a width whose scanline padding is
// not a whole byte, so a row-stride mistake cannot hide behind an aligned width.
func TestPlaneCounts(t *testing.T) {
	for planes := 1; planes <= 8; planes++ {
		t.Run(fmt.Sprintf("%d planes", planes), func(t *testing.T) {
			t.Parallel()
			const w, h = 19, 3
			limit := 1 << planes
			ti := &testImage{
				form: FormILBM, planes: planes, compress: CompressionByteRun1,
				w: w, h: h, palette: colorRamp(limit), values: rampValues(w, h, limit),
			}
			img, err := Decode(bytes.NewReader(ti.build()))
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			pal, ok := img.(*image.Paletted)
			if !ok {
				t.Fatalf("Decode returned %T, want *image.Paletted", img)
			}
			if len(pal.Palette) != limit {
				t.Errorf("palette has %d entries, want %d", len(pal.Palette), limit)
			}
			for y := range h {
				for x := range w {
					//nolint:gosec // G115: the fixture keeps values inside a byte.
					if got, want := pal.Pix[y*pal.Stride+x], byte(ti.values[y*w+x]); got != want {
						t.Fatalf("index at (%d,%d) = %d, want %d", x, y, got, want)
					}
				}
			}
		})
	}
}

// TestShortPaletteIsPadded covers a CMAP with fewer entries than the bitplanes can
// index. A pixel value can name any of them, so the palette has to cover them all.
func TestShortPaletteIsPadded(t *testing.T) {
	ti := &testImage{
		form: FormILBM, planes: 4, compress: CompressionNone, w: 8, h: 2,
		palette: colorRamp(3), values: rampValues(8, 2, 3),
	}
	img, err := Decode(bytes.NewReader(ti.build()))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	pal, ok := img.(*image.Paletted)
	if !ok {
		t.Fatalf("Decode returned %T, want *image.Paletted", img)
	}
	if len(pal.Palette) != 16 {
		t.Fatalf("palette has %d entries, want 16 for 4 bitplanes", len(pal.Palette))
	}
	for i := 3; i < 16; i++ {
		if got, want := toNRGBA(pal.Palette[i]), (color.NRGBA{A: 0xff}); got != want {
			t.Errorf("padded palette[%d] = %v, want %v", i, got, want)
		}
	}
}
