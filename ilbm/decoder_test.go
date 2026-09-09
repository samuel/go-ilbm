package ilbm

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fixtures lists the sample files in testdata. Names beginning with a dot are
// skipped so that macOS AppleDouble droppings do not fail the suite.
func fixtures(t testing.TB) []string {
	t.Helper()
	var out []string
	for _, pattern := range []string{"*.lbm", "*.iff"} {
		matches, err := filepath.Glob(filepath.Join("testdata", pattern))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range matches {
			if !strings.HasPrefix(filepath.Base(m), ".") {
				out = append(out, m)
			}
		}
	}
	if len(out) == 0 {
		t.Fatal("no fixtures in testdata")
	}
	return out
}

// readFixture returns a fixture's bytes, skipping the test when it is absent. Some
// fixtures are large real-world files kept out of git, so a clean clone has fewer of
// them than a working tree.
func readFixture(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		if os.IsNotExist(err) {
			t.Skipf("fixture %s is not present", name)
		}
		t.Fatal(err)
	}
	return b
}

// savePNG writes an image to testout/ for inspection by eye, which is how a change
// to a decoded image gets judged.
func savePNG(t *testing.T, name string, img image.Image) {
	t.Helper()
	if !*flagSave {
		return
	}
	if err := os.MkdirAll("testout", 0o750); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join("testout", name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestDecode(t *testing.T) {
	for _, path := range fixtures(t) {
		name := filepath.Base(path)
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			x, err := DecodeExtended(bytes.NewReader(readFixture(t, name)))
			if err != nil {
				t.Fatalf("DecodeExtended: %v", err)
			}
			t.Logf("%T %v form=%q planes=%d masking=%d compression=%d palette=%d ranges=%d",
				x.Image, x.Bounds(), x.FormType, x.Header.NPlanes, x.Header.Masking,
				x.Header.Compression, len(x.Palette), len(x.ColorRanges))
			if x.Bounds().Empty() {
				t.Error("decoded image has empty bounds")
			}
			savePNG(t, name, x.Image)
			if x.Thumbnail != nil {
				savePNG(t, name+".tiny", x.Thumbnail)
			}
		})
	}
}

// TestThumbnail pins that the TINY preview is decoded, and that it is decoded to the
// dimensions the chunk declares rather than the image's.
func TestThumbnail(t *testing.T) {
	// Only the Deluxe Paint fixtures carry a preview, and all of them use the
	// same 80x50 size.
	for _, name := range []string{"angel.lbm", "imp9covr.lbm", "ra.lbm", "vic_luci.lbm"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			x, err := DecodeExtended(bytes.NewReader(readFixture(t, name)))
			if err != nil {
				t.Fatalf("DecodeExtended: %v", err)
			}
			if x.Thumbnail == nil {
				t.Fatal("Thumbnail is nil, want the TINY chunk decoded")
			}
			if got, want := x.Thumbnail.Bounds(), image.Rect(0, 0, 80, 50); got != want {
				t.Errorf("Thumbnail.Bounds() = %v, want %v", got, want)
			}
			// The preview uses the same encoding as the image, so it decodes
			// to the same concrete type.
			if got, want := fmt.Sprintf("%T", x.Thumbnail), fmt.Sprintf("%T", x.Image); got != want {
				t.Errorf("Thumbnail is %s, want %s like the image", got, want)
			}
		})
	}
}

// TestDecodeExtendedMetadata pins the chunks the real fixtures carry, so a change to
// the chunk walk that quietly stops collecting one is caught.
func TestDecodeExtendedMetadata(t *testing.T) {
	for _, tc := range []struct {
		file       string
		formType   string
		planes     uint8
		palette    int
		ranges     int
		thumbnail  bool
		pageWidth  int16
		pageHeight int16
	}{
		{"angel.lbm", FormILBM, 4, 16, 0, true, 640, 480},
		{"imp9covr.lbm", FormILBM, 4, 16, 0, true, 640, 480},
		{"ra.lbm", FormPBM, 8, 256, 16, true, 640, 480},
		{"vic_luci.lbm", FormPBM, 8, 256, 16, true, 640, 480},
		{"deep24-none.iff", FormILBM, 24, 0, 0, false, 80, 80},
		{"deep24-byterun1.iff", FormILBM, 24, 0, 0, false, 80, 80},
	} {
		t.Run(tc.file, func(t *testing.T) {
			t.Parallel()
			x, err := DecodeExtended(bytes.NewReader(readFixture(t, tc.file)))
			if err != nil {
				t.Fatalf("DecodeExtended: %v", err)
			}
			if x.FormType != tc.formType {
				t.Errorf("FormType = %q, want %q", x.FormType, tc.formType)
			}
			if x.Header.NPlanes != tc.planes {
				t.Errorf("Header.NPlanes = %d, want %d", x.Header.NPlanes, tc.planes)
			}
			if len(x.Palette) != tc.palette {
				t.Errorf("len(Palette) = %d, want %d", len(x.Palette), tc.palette)
			}
			if len(x.ColorRanges) != tc.ranges {
				t.Errorf("len(ColorRanges) = %d, want %d", len(x.ColorRanges), tc.ranges)
			}
			if got := x.Thumbnail != nil; got != tc.thumbnail {
				t.Errorf("Thumbnail present = %v, want %v", got, tc.thumbnail)
			}
			if x.Header.PageWidth != tc.pageWidth || x.Header.PageHeight != tc.pageHeight {
				t.Errorf("page size = %dx%d, want %dx%d",
					x.Header.PageWidth, x.Header.PageHeight, tc.pageWidth, tc.pageHeight)
			}
		})
	}
}

// TestImageDecodeSniffing pins the registered signatures. The three form types this
// package handles must be recognized through image.Decode, and every other IFF form
// must not be: the FORM magic alone, which is what an earlier version registered,
// matches AIFF, 8SVX, ANIM and everything else the container ever carried.
func TestImageDecodeSniffing(t *testing.T) {
	for _, tc := range []struct {
		name     string
		fixture  string
		wantName string
	}{
		{"ILBM", "angel.lbm", "ilbm"},
		{"PBM", "ra.lbm", "pbm"},
		{"ACBM", "gen-acbm-4plane.iff", "acbm"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			b := readFixture(t, tc.fixture)
			_, format, err := image.Decode(bytes.NewReader(b))
			if err != nil {
				t.Fatalf("image.Decode: %v", err)
			}
			if format != tc.wantName {
				t.Errorf("format = %q, want %q", format, tc.wantName)
			}
			cfg, format, err := image.DecodeConfig(bytes.NewReader(b))
			if err != nil {
				t.Fatalf("image.DecodeConfig: %v", err)
			}
			if format != tc.wantName {
				t.Errorf("config format = %q, want %q", format, tc.wantName)
			}
			if cfg.Width == 0 || cfg.Height == 0 {
				t.Errorf("config dimensions are %dx%d", cfg.Width, cfg.Height)
			}
		})
	}

	// An AIFF file: a FORM whose form type is not one this package decodes.
	aiff := []byte("FORM\x00\x00\x00\x04AIFF")
	if _, _, err := image.Decode(bytes.NewReader(aiff)); !errors.Is(err, image.ErrFormat) {
		t.Errorf("image.Decode of an AIFF FORM: err is %v, want image.ErrFormat", err)
	}
	// Called directly, the same input is a FormatError rather than a sniffing miss.
	var fe FormatError
	if _, err := Decode(bytes.NewReader(aiff)); !errors.As(err, &fe) {
		t.Errorf("Decode of an AIFF FORM: err is %v (%T), want a FormatError", err, err)
	}
}

func benchmarkDecode(b *testing.B, name string) {
	data := readFixture(b, name)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Decode(bytes.NewReader(data)); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDecodePlanar4(b *testing.B)      { benchmarkDecode(b, "angel.lbm") }
func BenchmarkDecodeChunky8(b *testing.B)      { benchmarkDecode(b, "ra.lbm") }
func BenchmarkDecodeDeep24(b *testing.B)       { benchmarkDecode(b, "deep24-byterun1.iff") }
func BenchmarkDecodeHAM8(b *testing.B)         { benchmarkDecode(b, "gen-ham8-byterun1.iff") }
func BenchmarkDecodeUncompressed(b *testing.B) { benchmarkDecode(b, "deep24-none.iff") }
