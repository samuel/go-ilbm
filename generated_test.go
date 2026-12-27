package ilbm

import (
	"bytes"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"
)

// generatedFixture is a synthetic file committed to testdata/. Each one reaches a
// variant no real fixture does. The bytes on disk are built by testImage.build, and
// TestGeneratedFixtures keeps the two in step, so a fixture cannot silently drift
// away from the values the pixel assertions expect.
type generatedFixture struct {
	name string
	img  *testImage
}

// maskEvery returns a w by h mask that is transparent every nth pixel.
func maskEvery(w, h, n int) []byte {
	m := make([]byte, w*h)
	for i := range m {
		if i%n != 0 {
			m[i] = 1
		}
	}
	return m
}

// nibblePalette is a 16 entry palette whose components all have an empty low
// nibble, which is how the original Amiga chip set stored its 4-bit palette.
func nibblePalette() []color.NRGBA {
	p := make([]color.NRGBA, 16)
	for i := range p {
		p[i] = color.NRGBA{
			R: byte(i << 4),
			G: byte((15 - i) << 4),
			B: byte((i * 5 % 16) << 4),
			A: 0xff,
		}
	}
	return p
}

// deep32Values packs a distinct color and alpha into every pixel of an 8 by 4 image.
func deep32Values() []uint32 {
	v := make([]uint32, 8*4)
	for i := range v {
		//nolint:gosec // G115: every term is masked to a byte before shifting.
		v[i] = uint32(byte(i*11))<<24 | uint32(byte(i*29))<<16 |
			uint32(byte(i*53))<<8 | uint32(byte(i*97))
	}
	return v
}

// generated lists the synthetic fixtures. Adding one means naming the decode path it
// is the only file to reach.
func generated() []generatedFixture {
	return []generatedFixture{
		// Hold-And-Modify at both depths: the only files with a CAMG HAM bit.
		{"gen-ham6-byterun1.iff", &testImage{
			form: FormILBM, planes: 6, compress: CompressionByteRun1, viewMode: ModeHAM,
			w: 32, h: 16, palette: colorRamp(16), values: rampValues(32, 16, 64)}},
		{"gen-ham8-byterun1.iff", &testImage{
			form: FormILBM, planes: 8, compress: CompressionByteRun1, viewMode: ModeHAM,
			w: 32, h: 16, palette: colorRamp(64), values: rampValues(32, 16, 256)}},
		// Extra HalfBrite: the only file whose palette is expanded to 64 entries.
		{"gen-ehb-none.iff", &testImage{
			form: FormILBM, planes: 6, compress: CompressionNone, viewMode: ModeExtraHalfBrite,
			w: 32, h: 16, palette: colorRamp(32), values: rampValues(32, 16, 64)}},
		// The only ACBM form, so the only contiguous-bitplane body.
		{"gen-acbm-4plane.iff", &testImage{
			form: FormACBM, planes: 4, compress: CompressionNone,
			w: 24, h: 8, palette: colorRamp(16), values: rampValues(24, 8, 16)}},
		// The only mask plane, so the only paletted file returning an NRGBA.
		{"gen-mask-4plane.iff", &testImage{
			form: FormILBM, planes: 4, masking: MaskHasMask, compress: CompressionByteRun1,
			w: 24, h: 8, palette: colorRamp(16), values: rampValues(24, 8, 16),
			mask: maskEvery(24, 8, 3)}},
		// The only synthetic transparent color index; the real one is 1x1.
		{"gen-transparent-8plane.iff", &testImage{
			form: FormILBM, planes: 8, masking: MaskHasTransparentColor, trans: 5,
			compress: CompressionByteRun1, w: 24, h: 8, palette: colorRamp(256),
			values: rampValues(24, 8, 256)}},
		// The only CMAP with empty low nibbles, so the only 4-bit scaling.
		{"gen-cmap4bit-none.iff", &testImage{
			form: FormILBM, planes: 4, compress: CompressionNone, w: 17, h: 5,
			palette: nibblePalette(), values: rampValues(17, 5, 16)}},
		// The only file with no CMAP at a paletted depth, so the only generated ramp.
		{"gen-1plane-byterun1.iff", &testImage{
			form: FormILBM, planes: 1, compress: CompressionByteRun1, w: 17, h: 5,
			values: rampValues(17, 5, 2)}},
		// The only plane count that is not a power of two, at a width whose
		// scanline padding is not a whole byte.
		{"gen-planar3-oddwidth.iff", &testImage{
			form: FormILBM, planes: 3, compress: CompressionByteRun1, w: 17, h: 5,
			palette: colorRamp(8), values: rampValues(17, 5, 8)}},
		// The only uncompressed PBM, and the only PBM whose width is not even.
		{"gen-pbm8-none.lbm", &testImage{
			form: FormPBM, planes: 8, compress: CompressionNone, w: 21, h: 6,
			palette: colorRamp(256), values: rampValues(21, 6, 256)}},
		// The only file whose cycle ranges actually cycle: every CRNG chunk in the
		// real fixtures is stopped. Two ranges at different rates, one reversed.
		{"gen-crng-active.lbm", &testImage{
			form: FormILBM, planes: 8, compress: CompressionByteRun1, w: 24, h: 8,
			palette: colorRamp(256), values: rampValues(24, 8, 256),
			extra: []extraChunk{
				// Rate 16384 is one step per display frame; flags 1 is active.
				{idCRNG, []byte{0, 0, 0x40, 0x00, 0, 1, 16, 31}},
				// A quarter of that rate, cycling towards lower indices. The two
				// rates and ring lengths are chosen so the loop closes: 16 entries
				// a frame against 8 entries every fourth frame is 32 frames.
				{idCRNG, []byte{0, 0, 0x10, 0x00, 0, 3, 64, 71}},
			}}},
		// The only DRNG chunk anywhere, so the only cell records: a literal color
		// riding the ring, and bound cells that are not contiguous registers.
		{"gen-drng-cells.iff", &testImage{
			form: FormILBM, planes: 8, compress: CompressionNone, w: 16, h: 4,
			palette: colorRamp(256), values: rampValues(16, 4, 256),
			extra: []extraChunk{
				{idDRNG, []byte{
					0, 3, 0x40, 0x00, 0, 1, 1, 3,
					1, 0xff, 0x00, 0x80, // cell 1 holds a literal color
					0, 10, // cell 0 drives palette entry 10
					2, 40, // cell 2 drives palette entry 40
					3, 11, // cell 3 drives palette entry 11
				}},
			}}},
		// The only 32 bitplane file, so the only alpha from a bitplane.
		{"gen-deep32-byterun1.iff", &testImage{
			form: FormILBM, planes: 32, compress: CompressionByteRun1, w: 8, h: 4,
			values: deep32Values()}},
	}
}

// TestGeneratedFixtures checks that every committed synthetic fixture is exactly
// what the builder produces, in both directions, so the files and the pixel
// assertions cannot drift apart. Rewrite them with -update.
func TestGeneratedFixtures(t *testing.T) {
	want := make(map[string]bool)
	for _, g := range generated() {
		want[g.name] = true
		path := filepath.Join("testdata", g.name)
		built := g.img.build()
		if *flagUpdate {
			if err := os.WriteFile(path, built, 0o600); err != nil {
				t.Fatal(err)
			}
			continue
		}
		onDisk, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("%s: %v (regenerate with -update)", g.name, err)
			continue
		}
		if !bytes.Equal(onDisk, built) {
			t.Errorf("%s: on disk (%d bytes) is not what the builder produces (%d bytes); "+
				"if the change is intended, regenerate with -update", g.name, len(onDisk), len(built))
		}
	}
	// A gen- file with no entry in the table has nothing keeping it correct.
	matches, err := filepath.Glob(filepath.Join("testdata", "gen-*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range matches {
		if base := filepath.Base(m); !want[base] {
			t.Errorf("%s has no entry in generated(); delete it or add one", base)
		}
	}
}

// TestGeneratedPixels decodes each synthetic fixture from memory and checks the
// pixels against the values it was built from. The expectations are derived from
// those values here rather than from the decoder, so a deinterleaving, padding or
// palette mistake shows up as a pixel mismatch.
func TestGeneratedPixels(t *testing.T) {
	for _, g := range generated() {
		t.Run(g.name, func(t *testing.T) {
			t.Parallel()
			img, err := Decode(bytes.NewReader(g.img.build()))
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			ti := g.img
			if got, want := img.Bounds(), image.Rect(0, 0, ti.w, ti.h); got != want {
				t.Fatalf("Bounds() = %v, want %v", got, want)
			}
			switch {
			case ti.viewMode.HAM():
				checkHAMPixels(t, img, ti)
			case ti.planes > 8:
				checkDeepPixels(t, img, ti)
			case ti.masking == MaskHasMask:
				checkMaskedPixels(t, img, ti)
			default:
				checkPalettedPixels(t, img, ti)
			}
		})
	}
}

// checkPalettedPixels asserts the decoded indices are the values the file was built
// from, and that the palette holds the colors the CMAP described.
func checkPalettedPixels(t *testing.T, img image.Image, ti *testImage) {
	t.Helper()
	pal, ok := img.(*image.Paletted)
	if !ok {
		t.Fatalf("Decode returned %T, want *image.Paletted", img)
	}
	for y := range ti.h {
		for x := range ti.w {
			got := pal.Pix[y*pal.Stride+x]
			//nolint:gosec // G115: the fixtures keep every value inside a byte.
			if want := byte(ti.values[y*ti.w+x]); got != want {
				t.Fatalf("index at (%d,%d) = %d, want %d", x, y, got, want)
			}
		}
	}
	checkPalette(t, pal.Palette, ti)
}

// checkPalette asserts the decoded palette against the colors the fixture's CMAP
// holds, including the two cases where the decoder transforms them.
func checkPalette(t *testing.T, pal color.Palette, ti *testImage) {
	t.Helper()
	want := ti.palette
	switch {
	case want == nil:
		// No CMAP chunk, so the decoder generates a grayscale ramp.
		want = grayRamp(1 << ti.planes)
	case ti.viewMode.ExtraHalfBrite():
		full := make([]color.NRGBA, 2*halfBriteColors)
		for i := range halfBriteColors {
			c := want[i]
			full[i] = c
			full[halfBriteColors+i] = color.NRGBA{R: c.R / 2, G: c.G / 2, B: c.B / 2, A: c.A}
		}
		want = full
	case isFourBitCMAP(appendCMAP(want)):
		scaled := make([]color.NRGBA, len(want))
		for i, c := range want {
			scaled[i] = color.NRGBA{R: c.R | c.R>>4, G: c.G | c.G>>4, B: c.B | c.B>>4, A: c.A}
		}
		want = scaled
	}
	if ti.masking == MaskHasTransparentColor && int(ti.trans) < len(want) {
		want[ti.trans].A = 0
	}
	if len(pal) < len(want) {
		t.Fatalf("palette has %d entries, want at least %d", len(pal), len(want))
	}
	for i, c := range want {
		if got := toNRGBA(pal[i]); got != c {
			t.Fatalf("palette[%d] = %v, want %v", i, got, c)
		}
	}
	// Every value the bitplanes can hold must be indexable.
	if n := 1 << ti.planes; len(pal) < n {
		t.Errorf("palette has %d entries, want at least %d for %d bitplanes", len(pal), n, ti.planes)
	}
}

// checkMaskedPixels asserts that a mask plane became the alpha channel and that the
// colors still come from the palette.
func checkMaskedPixels(t *testing.T, img image.Image, ti *testImage) {
	t.Helper()
	nrgba, ok := img.(*image.NRGBA)
	if !ok {
		t.Fatalf("Decode returned %T, want *image.NRGBA", img)
	}
	for y := range ti.h {
		for x := range ti.w {
			i := y*ti.w + x
			c := ti.palette[ti.values[i]]
			c.A = 0
			if ti.mask[i] != 0 {
				c.A = 0xff
			}
			o := nrgba.PixOffset(x, y)
			got := color.NRGBA{R: nrgba.Pix[o], G: nrgba.Pix[o+1], B: nrgba.Pix[o+2], A: nrgba.Pix[o+3]}
			if got != c {
				t.Fatalf("pixel at (%d,%d) = %v, want %v", x, y, got, c)
			}
		}
	}
}

// checkDeepPixels asserts the bitplane-to-component mapping of a deep image: planes
// 0 to 7 are red, 8 to 15 green, 16 to 23 blue and 24 to 31 alpha.
func checkDeepPixels(t *testing.T, img image.Image, ti *testImage) {
	t.Helper()
	nrgba, ok := img.(*image.NRGBA)
	if !ok {
		t.Fatalf("Decode returned %T, want *image.NRGBA", img)
	}
	for y := range ti.h {
		for x := range ti.w {
			v := ti.values[y*ti.w+x]
			//nolint:gosec // G115: each conversion takes one byte out of the value.
			want := color.NRGBA{R: byte(v), G: byte(v >> 8), B: byte(v >> 16), A: byte(v >> 24)}
			o := nrgba.PixOffset(x, y)
			got := color.NRGBA{R: nrgba.Pix[o], G: nrgba.Pix[o+1], B: nrgba.Pix[o+2], A: nrgba.Pix[o+3]}
			if got != want {
				t.Fatalf("pixel at (%d,%d) = %v, want %v", x, y, got, want)
			}
		}
	}
}

// checkHAMPixels asserts a HAM image against a reference expansion written from the
// format description rather than shared with the decoder.
func checkHAMPixels(t *testing.T, img image.Image, ti *testImage) {
	t.Helper()
	rgba, ok := img.(*image.RGBA)
	if !ok {
		t.Fatalf("Decode returned %T, want *image.RGBA", img)
	}
	indexBits := 4
	if ti.planes == 8 {
		indexBits = 6
	}
	for y := range ti.h {
		r, g, b := ti.palette[0].R, ti.palette[0].G, ti.palette[0].B
		for x := range ti.w {
			v := ti.values[y*ti.w+x]
			val := v & (1<<uint(indexBits) - 1)
			// Widen the modify value the way the hardware did, by repeating its
			// high bits into the low ones.
			//nolint:gosec // G115: val is masked to indexBits bits above.
			wide := byte(val<<(8-uint(indexBits)) | val>>uint(2*indexBits-8))
			switch v >> uint(indexBits) {
			case 0:
				c := ti.palette[val]
				r, g, b = c.R, c.G, c.B
			case 1:
				b = wide
			case 2:
				r = wide
			case 3:
				g = wide
			}
			o := rgba.PixOffset(x, y)
			got := [4]byte{rgba.Pix[o], rgba.Pix[o+1], rgba.Pix[o+2], rgba.Pix[o+3]}
			if want := [4]byte{r, g, b, 0xff}; got != want {
				t.Fatalf("pixel at (%d,%d) = %v, want %v", x, y, got, want)
			}
		}
	}
}
