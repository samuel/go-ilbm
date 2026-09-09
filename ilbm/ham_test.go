package ilbm

import (
	"bytes"
	"image"
	"image/color"
	"reflect"
	"testing"
)

func TestScaleComponent(t *testing.T) {
	// Widening repeats the high bits into the low ones, so an all-ones value has
	// to reach 0xff rather than stopping short of it.
	for _, tc := range []struct {
		v    uint32
		bits uint
		want byte
	}{
		{0x0, 4, 0x00}, {0x1, 4, 0x11}, {0x8, 4, 0x88}, {0xf, 4, 0xff},
		{0x00, 6, 0x00}, {0x01, 6, 0x04}, {0x20, 6, 0x82}, {0x3f, 6, 0xff},
	} {
		if got := scaleComponent(tc.v, tc.bits); got != tc.want {
			t.Errorf("scaleComponent(%#x, %d) = %#x, want %#x", tc.v, tc.bits, got, tc.want)
		}
	}
}

// TestHAMRow covers each control code at both depths, including the hold that makes
// the mode what it is: a modify code changes one component and keeps the other two
// from the pixel to its left.
func TestHAMRow(t *testing.T) {
	base := [][3]byte{
		{0x11, 0x22, 0x33},
		{0x44, 0x55, 0x66},
	}
	for _, tc := range []struct {
		name      string
		indexBits uint
		row       []uint32
		want      [][3]byte
	}{
		{
			name: "palette entries", indexBits: ham6IndexBits,
			row:  []uint32{0, 1, 0},
			want: [][3]byte{{0x11, 0x22, 0x33}, {0x44, 0x55, 0x66}, {0x11, 0x22, 0x33}},
		},
		{
			name: "modify blue holds red and green", indexBits: ham6IndexBits,
			row:  []uint32{1, 1<<ham6IndexBits | 0xf},
			want: [][3]byte{{0x44, 0x55, 0x66}, {0x44, 0x55, 0xff}},
		},
		{
			name: "modify red holds green and blue", indexBits: ham6IndexBits,
			row:  []uint32{1, 2<<ham6IndexBits | 0x8},
			want: [][3]byte{{0x44, 0x55, 0x66}, {0x88, 0x55, 0x66}},
		},
		{
			name: "modify green holds red and blue", indexBits: ham6IndexBits,
			row:  []uint32{1, 3 << ham6IndexBits},
			want: [][3]byte{{0x44, 0x55, 0x66}, {0x44, 0x00, 0x66}},
		},
		{
			name: "modifies accumulate along the row", indexBits: ham6IndexBits,
			row:  []uint32{0, 2<<ham6IndexBits | 0xf, 3<<ham6IndexBits | 0xf, 1<<ham6IndexBits | 0xf},
			want: [][3]byte{{0x11, 0x22, 0x33}, {0xff, 0x22, 0x33}, {0xff, 0xff, 0x33}, {0xff, 0xff, 0xff}},
		},
		{
			name: "a row starts from palette entry zero", indexBits: ham6IndexBits,
			row:  []uint32{1 << ham6IndexBits},
			want: [][3]byte{{0x11, 0x22, 0x00}},
		},
		{
			name: "HAM8 uses six index bits", indexBits: ham8IndexBits,
			row:  []uint32{1, 2<<ham8IndexBits | 0x3f, 1<<ham8IndexBits | 0x20},
			want: [][3]byte{{0x44, 0x55, 0x66}, {0xff, 0x55, 0x66}, {0xff, 0x55, 0x82}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dst := make([]byte, 4*len(tc.row))
			hamRow(dst, tc.row, base, tc.indexBits, nil)
			got := make([][3]byte, len(tc.row))
			for i := range tc.row {
				got[i] = [3]byte{dst[i*4], dst[i*4+1], dst[i*4+2]}
				if dst[i*4+3] != 0xff {
					t.Errorf("alpha at %d = %d, want 255", i, dst[i*4+3])
				}
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("row = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestHAMRowMask covers a mask plane reaching the alpha channel without disturbing
// the held color, which has to keep advancing through transparent pixels.
func TestHAMRowMask(t *testing.T) {
	base := [][3]byte{{0x11, 0x22, 0x33}}
	row := []uint32{0, 2<<ham6IndexBits | 0xf, 0}
	dst := make([]byte, 4*len(row))
	hamRow(dst, row, base, ham6IndexBits, []byte{0xff, 0x00, 0xff})
	for i, want := range []byte{0xff, 0x00, 0xff} {
		if got := dst[i*4+3]; got != want {
			t.Errorf("alpha at %d = %d, want %d", i, got, want)
		}
	}
	if got := [3]byte{dst[4], dst[5], dst[6]}; got != [3]byte{0xff, 0x22, 0x33} {
		t.Errorf("a masked pixel's color is %v, want the modify applied anyway", got)
	}
}

// TestHalfBritePalette covers the Extra HalfBrite expansion: the top bitplane halves
// the brightness of the color the lower five select.
func TestHalfBritePalette(t *testing.T) {
	in := color.Palette{
		color.NRGBA{R: 0xff, G: 0x80, B: 0x01, A: 0xff},
		color.NRGBA{R: 0x00, G: 0x00, B: 0x00, A: 0xff},
	}
	pal := halfBritePalette(in)
	if len(pal) != 64 {
		t.Fatalf("palette has %d entries, want 64", len(pal))
	}
	if got, want := toNRGBA(pal[0]), toNRGBA(in[0]); got != want {
		t.Errorf("pal[0] = %v, want %v", got, want)
	}
	if got, want := toNRGBA(pal[32]), (color.NRGBA{R: 0x7f, G: 0x40, B: 0x00, A: 0xff}); got != want {
		t.Errorf("pal[32] = %v, want %v", got, want)
	}
	// Entries past the end of the input palette are opaque black, and their
	// half-bright twins are too.
	if got, want := toNRGBA(pal[31]), (color.NRGBA{A: 0xff}); got != want {
		t.Errorf("pal[31] = %v, want %v", got, want)
	}
	if got, want := toNRGBA(pal[63]), (color.NRGBA{A: 0xff}); got != want {
		t.Errorf("pal[63] = %v, want %v", got, want)
	}
}

// TestViewModeIgnoredAtOtherDepths covers a bogus CAMG chunk. The Amiga hardware
// only offered HAM at 6 and 8 bitplanes and Extra HalfBrite at 6, so a file carrying
// those bits at another depth is read as an ordinary bitmap rather than trusted.
func TestViewModeIgnoredAtOtherDepths(t *testing.T) {
	for _, tc := range []struct {
		name     string
		planes   int
		viewMode ViewMode
		want     string
	}{
		{"HAM at 4 planes", 4, ModeHAM, "*image.Paletted"},
		{"HAM at 6 planes", 6, ModeHAM, "*image.RGBA"},
		{"HAM at 8 planes", 8, ModeHAM, "*image.RGBA"},
		{"Extra HalfBrite at 4 planes", 4, ModeExtraHalfBrite, "*image.Paletted"},
		{"Extra HalfBrite at 6 planes", 6, ModeExtraHalfBrite, "*image.Paletted"},
		{"HAM wins over Extra HalfBrite", 6, ModeHAM | ModeExtraHalfBrite, "*image.RGBA"},
		{"hires alone changes nothing", 6, ModeHires, "*image.Paletted"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			limit := 1 << tc.planes
			ti := &testImage{
				form: FormILBM, planes: tc.planes, compress: CompressionNone,
				viewMode: tc.viewMode, w: 8, h: 2,
				palette: colorRamp(min(limit, 32)), values: rampValues(8, 2, limit),
			}
			img, err := Decode(bytes.NewReader(ti.build()))
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			if got := imageTypeName(img); got != tc.want {
				t.Errorf("Decode returned %s, want %s", got, tc.want)
			}
			if pal, ok := img.(*image.Paletted); ok && tc.viewMode.ExtraHalfBrite() && tc.planes == 6 {
				if len(pal.Palette) != 64 {
					t.Errorf("Extra HalfBrite palette has %d entries, want 64", len(pal.Palette))
				}
			}
		})
	}
}

func imageTypeName(img image.Image) string {
	switch img.(type) {
	case *image.Paletted:
		return "*image.Paletted"
	case *image.RGBA:
		return "*image.RGBA"
	case *image.NRGBA:
		return "*image.NRGBA"
	}
	return "unknown"
}
