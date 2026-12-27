package cycle_test

import (
	"fmt"
	"log"
	"os"
	"path/filepath"

	"samuelks.com/ilbm"
	"samuelks.com/ilbm/cycle"
)

// fixture decodes one of the ilbm package's sample files.
func fixture(name string) *ilbm.File {
	f, err := os.Open(filepath.Join("..", "testdata", name))
	if err != nil {
		log.Fatal(err)
	}
	x, err := ilbm.DecodeFile(f)
	_ = f.Close() // Read-only, so nothing was lost if it failed.
	if err != nil {
		log.Fatal(err)
	}
	return x
}

// Walking the palettes of a cycling image. The pixels never change, so a frame is
// just a palette and how long to hold it.
func ExampleNew() {
	a, err := cycle.New(fixture("gen-crng-active.lbm"), nil)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%d frames over %v\n", a.Len(), a.Period())
	for i, f := range a.Frames() {
		if i > 1 {
			break
		}
		fmt.Printf("frame %d holds for %v\n", i, f.Delay)
	}
	// Output:
	// 32 frames over 533.333312ms
	// frame 0 holds for 16.666666ms
	// frame 1 holds for 16.666666ms
}

// Rendering the animation as a GIF.
func ExampleEncodeGIF() {
	a, err := cycle.New(fixture("gen-crng-active.lbm"), nil)
	if err != nil {
		log.Fatal(err)
	}
	f, err := os.CreateTemp("", "*.gif")
	if err != nil {
		log.Fatal(err)
	}
	err = cycle.EncodeGIF(f, a, nil)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	_ = os.Remove(f.Name()) // The example only needed somewhere to write.
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("wrote", a.Bounds())
	// Output: wrote (0,0)-(24,8)
}
