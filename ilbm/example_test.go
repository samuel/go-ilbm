package ilbm_test

import (
	"bytes"
	"fmt"
	"image"
	"log"
	"os"
	"path/filepath"

	"github.com/samuel/go-ilbm/ilbm"
)

// fixture reads one of the package's own sample files.
func fixture(name string) []byte {
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		log.Fatal(err)
	}
	return b
}

// Decoding an image. The concrete type depends on the variant the file uses.
func ExampleDecode() {
	img, err := ilbm.Decode(bytes.NewReader(fixture("angel.lbm")))
	if err != nil {
		log.Fatal(err)
	}
	pal, ok := img.(*image.Paletted)
	if !ok {
		log.Fatalf("expected a paletted image, got %T", img)
	}
	fmt.Printf("%v with %d colors\n", pal.Bounds(), len(pal.Palette))
	// Output: (0,0)-(640,480) with 16 colors
}

// Reading the metadata alongside the image. ImageWithHeader embeds the image, so it
// can be used anywhere an image.Image is expected.
func ExampleDecodeExtended() {
	x, err := ilbm.DecodeExtended(bytes.NewReader(fixture("ra.lbm")))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("form %q, %d bitplanes, aspect %d:%d\n",
		x.FormType, x.Header.NPlanes, x.Header.XAspect, x.Header.YAspect)
	fmt.Printf("%d color cycling ranges, thumbnail %v\n",
		len(x.ColorRanges), x.Thumbnail.Bounds())
	// Output:
	// form "PBM ", 8 bitplanes, aspect 1:1
	// 16 color cycling ranges, thumbnail (0,0)-(80,50)
}

// Reading only the dimensions, without decoding the pixels.
func ExampleDecodeConfig() {
	cfg, err := ilbm.DecodeConfig(bytes.NewReader(fixture("deep24-byterun1.iff")))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%dx%d\n", cfg.Width, cfg.Height)
	// Output: 80x80
}
