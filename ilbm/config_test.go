package ilbm

import (
	"bytes"
	"image"
	"image/color"
	"path/filepath"
	"testing"
)

// TestDecodeConfigAgrees asserts DecodeConfig and Decode describe the same image for
// every fixture, so the cheap header-only path cannot drift away from the real one.
// The paletted variants report the palette itself as their color model, and it is
// the same slice Decode hands to image.NewPaletted, so the two cannot disagree about
// its contents either.
func TestDecodeConfigAgrees(t *testing.T) {
	for _, path := range fixtures(t) {
		name := filepath.Base(path)
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := readFixture(t, name)
			cfg, err := DecodeConfig(bytes.NewReader(b))
			if err != nil {
				t.Fatalf("DecodeConfig: %v", err)
			}
			img, err := Decode(bytes.NewReader(b))
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			bounds := img.Bounds()
			if cfg.Width != bounds.Dx() || cfg.Height != bounds.Dy() {
				t.Errorf("config is %dx%d, image is %dx%d",
					cfg.Width, cfg.Height, bounds.Dx(), bounds.Dy())
			}
			switch m := img.(type) {
			case *image.Paletted:
				pal, ok := cfg.ColorModel.(color.Palette)
				if !ok {
					t.Fatalf("ColorModel is %T, want color.Palette for a paletted image", cfg.ColorModel)
				}
				if len(pal) != len(m.Palette) {
					t.Fatalf("config palette has %d entries, image palette has %d",
						len(pal), len(m.Palette))
				}
				for i := range pal {
					if toNRGBA(pal[i]) != toNRGBA(m.Palette[i]) {
						t.Errorf("palette entry %d differs: config %v, image %v",
							i, pal[i], m.Palette[i])
					}
				}
			case *image.RGBA:
				if cfg.ColorModel != color.RGBAModel {
					t.Errorf("ColorModel is %v, want color.RGBAModel", cfg.ColorModel)
				}
			case *image.NRGBA:
				if cfg.ColorModel != color.NRGBAModel {
					t.Errorf("ColorModel is %v, want color.NRGBAModel", cfg.ColorModel)
				}
			default:
				t.Fatalf("unhandled image type %T", img)
			}
		})
	}
}

// TestDecodeConfigReadsNoPixels asserts that DecodeConfig stops at the body chunk.
// A file truncated immediately after the body's chunk header still describes itself
// completely, so the config has to come back even though no pixel data is there.
func TestDecodeConfigReadsNoPixels(t *testing.T) {
	full := readFixture(t, "angel.lbm")
	// The body is the last chunk, so cutting to its header plus nothing leaves
	// every descriptive chunk intact.
	cut := bytes.Index(full, []byte(idBODY))
	if cut < 0 {
		t.Fatal("no BODY chunk in angel.lbm")
	}
	truncated := full[:cut+chunkHeaderLen]
	cfg, err := DecodeConfig(bytes.NewReader(truncated))
	if err != nil {
		t.Fatalf("DecodeConfig on a body-less file: %v", err)
	}
	if cfg.Width != 640 || cfg.Height != 480 {
		t.Errorf("config is %dx%d, want 640x480", cfg.Width, cfg.Height)
	}
	if _, err := Decode(bytes.NewReader(truncated)); err == nil {
		t.Error("Decode of a body-less file succeeded, want an error")
	}
}
