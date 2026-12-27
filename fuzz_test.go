package ilbm

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// maxSeedLen bounds which fixtures are added as seeds. The engine minimizes every
// input it finds interesting, and minimizing a mutated 85KB file takes so long that
// a run reports 0 execs/sec for most of its budget: filtering the large real-world
// fixtures out raises throughput from a few thousand execs a run to over a million,
// and they are covered exactly rather than statistically by the golden records.
const maxSeedLen = 4096

// FuzzDecode feeds arbitrary bytes to the decoder. Importing this package registers
// it with image.RegisterFormat, so it sees whatever a program hands to image.Decode,
// and a short fuzzing run on every change is the only test that covers headers no
// fixture describes.
//
// Seeds come from the small fixtures plus the entries committed under
// testdata/fuzz/FuzzDecode, which are named for the class they represent.
func FuzzDecode(f *testing.F) {
	for _, pattern := range []string{"testdata/*.lbm", "testdata/*.iff"} {
		matches, err := filepath.Glob(pattern)
		if err != nil {
			f.Fatal(err)
		}
		for _, m := range matches {
			b, err := os.ReadFile(m)
			if err != nil {
				f.Fatal(err)
			}
			if len(b) <= maxSeedLen {
				f.Add(b)
			}
		}
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		cfg, cfgErr := DecodeConfig(bytes.NewReader(data))
		if cfgErr == nil {
			// The header ceiling still permits an image large enough that a
			// worker would spend its whole budget zeroing memory. The ceiling
			// itself is asserted deterministically in invalid_test.go, so the
			// guard here can be much tighter.
			if int64(cfg.Width)*int64(cfg.Height) > 1<<16 {
				return
			}
		}

		img, err := Decode(bytes.NewReader(data))
		if err != nil {
			if img != nil {
				t.Fatal("Decode returned both an image and an error")
			}
			return
		}
		if img == nil {
			t.Fatal("Decode returned no image and no error")
		}
		// Whatever Decode accepts, DecodeConfig has to accept and describe the
		// same way, since it runs the same header walk.
		if cfgErr != nil {
			t.Fatalf("Decode succeeded but DecodeConfig failed: %v", cfgErr)
		}
		b := img.Bounds()
		if b.Dx() != cfg.Width || b.Dy() != cfg.Height {
			t.Fatalf("image is %dx%d, config says %dx%d", b.Dx(), b.Dy(), cfg.Width, cfg.Height)
		}
		if b.Min.X != 0 || b.Min.Y != 0 {
			t.Fatalf("bounds start at %v, want the origin", b.Min)
		}
		if pal, ok := img.(*image.Paletted); ok {
			if _, ok := cfg.ColorModel.(color.Palette); !ok {
				t.Fatalf("paletted image with a %T color model", cfg.ColorModel)
			}
			// Every index has to name a real entry, or At panics for callers.
			for _, ix := range pal.Pix {
				if int(ix) >= len(pal.Palette) {
					t.Fatalf("index %d is outside a palette of %d entries", ix, len(pal.Palette))
				}
			}
		}
		x, err := DecodeFile(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("Decode succeeded but DecodeFile failed: %v", err)
		}
		if !reflect.DeepEqual(x.Image, img) {
			t.Fatal("DecodeFile returned a different image from Decode")
		}
		if pal, ok := x.Thumbnail.(*image.Paletted); ok {
			for _, ix := range pal.Pix {
				if int(ix) >= len(pal.Palette) {
					t.Fatalf("thumbnail index %d is outside a palette of %d entries", ix, len(pal.Palette))
				}
			}
		}
		// At has to work everywhere in bounds.
		_ = img.At(b.Min.X, b.Min.Y)
		_ = img.At(b.Max.X-1, b.Max.Y-1)
	})
}

// fuzzSeeds are the corpus entries committed under testdata/fuzz/FuzzDecode. Each
// one is the smallest input reaching a decode path or a rejection no fixture reaches,
// and they run on every plain go test, so they are permanent regression cases.
// Add one the same way: name the class, or do not add the file.
func fuzzSeeds() map[string][]byte {
	bmhd := func(h BitMapHeader) []byte { return rawChunk(idBMHD, appendBMHD(h)) }
	return map[string][]byte{
		"empty":                   {},
		"form-header-only":        []byte("FORM\x00\x00\x00\x04ILBM"),
		"bmhd-without-body":       rawForm(FormILBM, bmhd(BitMapHeader{Width: 4, Height: 2, NPlanes: 1})),
		"body-before-bmhd":        rawForm(FormILBM, rawChunk(idBODY, nil), bmhd(BitMapHeader{Width: 4, Height: 2, NPlanes: 1})),
		"unsupported-plane-count": rawForm(FormILBM, bmhd(BitMapHeader{Width: 4, Height: 2, NPlanes: 9}), rawChunk(idBODY, nil)),
		"vertical-compression": rawForm(FormILBM,
			bmhd(BitMapHeader{Width: 4, Height: 2, NPlanes: 1, Compression: CompressionVerticalRLE}),
			rawChunk(idBODY, nil)),
		"huge-dimensions": rawForm(FormILBM,
			bmhd(BitMapHeader{Width: 0xffff, Height: 0xffff, NPlanes: 8}), rawChunk(idBODY, nil)),
		"chunk-length-overflow": append(
			[]byte("FORM\x7f\xff\xff\xffILBMCMAP\x7f\xff\xff\xf0"), 1, 2, 3),
		"chunk-past-form-end": rawForm(FormILBM,
			rawChunkSized(idBMHD, appendBMHD(BitMapHeader{Width: 4, Height: 2, NPlanes: 1}), 0xffff, false)),
		"pbm-with-mask": rawForm(FormPBM,
			bmhd(BitMapHeader{Width: 4, Height: 2, NPlanes: 8, Masking: MaskHasMask}),
			rawChunk(idBODY, nil)),
		"acbm-truncated-body": rawForm(FormACBM,
			bmhd(BitMapHeader{Width: 16, Height: 16, NPlanes: 4}), rawChunk(idABIT, []byte{1, 2, 3})),
		"ham-without-camg": (&testImage{
			form: FormILBM, planes: 6, compress: CompressionNone, w: 4, h: 2,
			palette: colorRamp(16), values: rampValues(4, 2, 64)}).build(),
		// A DRNG whose record counts describe more bytes than the chunk holds, which
		// is the one place a count in a payload sizes a slice.
		"drng-lying-counts": rawForm(FormILBM,
			bmhd(BitMapHeader{Width: 4, Height: 2, NPlanes: 1}),
			rawChunk(idDRNG, []byte{0, 31, 0x40, 0x00, 0, 1, 0xff, 0xff}),
			rawChunk(idBODY, []byte{0, 0})),
		// A second BMHD after the body, disagreeing with the first about the mask
		// plane and about the depth the preview would be decoded at.
		"late-bmhd-mask": rawForm(FormILBM,
			bmhd(BitMapHeader{Width: 8, Height: 2, NPlanes: 1, Masking: MaskHasMask}),
			rawChunk(idTINY, make([]byte, 12)),
			rawChunk(idBODY, make([]byte, 8)),
			bmhd(BitMapHeader{Width: 8, Height: 2, NPlanes: 1})),
		"late-bmhd-planes": rawForm(FormILBM,
			bmhd(BitMapHeader{Width: 8, Height: 2, NPlanes: 1}),
			rawChunk(idTINY, append([]byte{0, 8, 0, 1}, bytes.Repeat([]byte{0xff}, 16)...)),
			rawChunk(idBODY, make([]byte, 4)),
			bmhd(BitMapHeader{Width: 8, Height: 2, NPlanes: 8})),
		"odd-chunk-without-pad": rawForm(FormILBM,
			rawChunkSized(idNAME, []byte("odd"), 3, false),
			bmhd(BitMapHeader{Width: 4, Height: 2, NPlanes: 1}),
			rawChunk(idBODY, []byte{0, 0, 0, 0})),
	}
}

// TestFuzzSeeds keeps the committed corpus in step with the table above, so every
// seed has a stated reason to exist. Rewrite them with -update.
func TestFuzzSeeds(t *testing.T) {
	dir := filepath.Join("testdata", "fuzz", "FuzzDecode")
	seeds := fuzzSeeds()
	if *flagUpdate {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		for name, data := range seeds {
			body := fmt.Sprintf("go test fuzz v1\n[]byte(%q)\n", data)
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("%v (regenerate with -update)", err)
	}
	found := make(map[string]bool)
	for _, e := range entries {
		found[e.Name()] = true
	}
	for name := range seeds {
		if !found[name] {
			t.Errorf("fuzz seed %s is missing; regenerate with -update", name)
		}
	}
	for name := range found {
		if _, ok := seeds[name]; !ok {
			t.Errorf("fuzz seed %s has no entry in fuzzSeeds(); delete it or add one", name)
		}
	}
}
