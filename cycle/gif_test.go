package cycle

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"image/color"
	"image/gif"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"samuelks.com/ilbm"
)

// flagSave writes the encoded GIFs to testout/ so they can be looked at, which is
// the only way the cycling direction is really settled.
var flagSave = flag.Bool("save", false, "write encoded GIFs to cycle/testout/")

// goldenGIF is the hash of the encoded animation for gen-crng-active.lbm. It pins
// the rotation direction, the frame count and the delays in one value: a change to
// any of them moves it. A diff here means the animation changed and the change has
// to be explained before this constant is.
const goldenGIF = "44c7407b6c111ed1"

func decodeFixture(t *testing.T, name string) *ilbm.File {
	t.Helper()
	f, err := os.Open(filepath.Join("..", "testdata", name))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer f.Close() //nolint:errcheck // Read-only, and the test has the bytes it needs.
	x, err := ilbm.DecodeFile(f)
	if err != nil {
		t.Fatalf("DecodeFile(%s): %v", name, err)
	}
	return x
}

func save(t *testing.T, name string, b []byte) {
	t.Helper()
	if !*flagSave {
		return
	}
	if err := os.MkdirAll("testout", 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("testout", name), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestEncodeGIF is the end-to-end pass: decode a file, animate it, encode it, and
// read the result back with the standard library's own decoder.
func TestEncodeGIF(t *testing.T) {
	a, err := New(decodeFixture(t, "gen-crng-active.lbm"), nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if a.Len() < 2 {
		t.Fatalf("Len() = %d, want an animation with more than one frame", a.Len())
	}

	var buf bytes.Buffer
	if err := EncodeGIF(&buf, a, nil); err != nil {
		t.Fatalf("EncodeGIF: %v", err)
	}
	save(t, "gen-crng-active.gif", buf.Bytes())

	sum := sha256.Sum256(buf.Bytes())
	if got := hex.EncodeToString(sum[:8]); got != goldenGIF {
		t.Errorf("encoded hash = %s, want %s; the animation changed", got, goldenGIF)
	}

	g, err := gif.DecodeAll(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("gif.DecodeAll: %v", err)
	}
	if g.LoopCount != 0 {
		t.Errorf("LoopCount = %d, want 0 for an endless loop", g.LoopCount)
	}
	// Rounding does not accumulate, so the loop is within half a hundredth of a second
	// of the length the animation says it is.
	if d := gifLength(g) - a.Period(); d.Abs() > 5*time.Millisecond+time.Microsecond {
		t.Errorf("encoded loop lasts %v, want %v", gifLength(g), a.Period())
	}
	bounds := a.Bounds()
	for i, img := range g.Image {
		if img.Bounds() != bounds {
			t.Fatalf("frame %d bounds = %v, want %v", i, img.Bounds(), bounds)
		}
	}
	// The palettes are what carry the animation, so at least two of them differ.
	if len(g.Image) < 2 || samePalette(g.Image[0].Palette, g.Image[1].Palette) {
		t.Error("the first two frames have the same palette, so nothing is animating")
	}
	// The pixels never change, and every frame shares the one buffer.
	for i, img := range g.Image {
		if !bytes.Equal(img.Pix, g.Image[0].Pix) {
			t.Fatalf("frame %d has different pixels from frame 0", i)
		}
	}
}

// gifLength is how long one loop of an encoded animation lasts.
func gifLength(g *gif.GIF) time.Duration {
	var n int
	for _, d := range g.Delay {
		n += d
	}
	return time.Duration(n) * 10 * time.Millisecond
}

func samePalette(a, b color.Palette) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestEncodeGIFStill covers an image with nothing to animate: it still encodes, as a
// single frame.
func TestEncodeGIFStill(t *testing.T) {
	t.Parallel()
	a := mustNew(t, testHeader(ramp(4)), nil)
	if g := a.GIF(nil); len(g.Image) != 1 {
		t.Errorf("len(Image) = %d, want 1", len(g.Image))
	}
	if err := EncodeGIF(io.Discard, a, nil); err != nil {
		t.Errorf("EncodeGIF: %v", err)
	}
}

// TestGIFSampling pins which frames are rendered and for how long: a loop faster than
// the sampling rate is thinned out, and a slower one costs its own steps rather than one
// frame per sample.
func TestGIFSampling(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		rate uint16
		opts GIFOptions
		want []int
	}{
		// A four entry ring at one step per display frame lasts 4/60s, which is
		// two samples at 20 a second.
		{"faster than the sampling rate", rateOneStep, GIFOptions{}, []int{3, 4}},
		// The same ring at a sixteenth of the rate lasts 64/60s, and all four of
		// its steps are longer than a sample.
		{"slower than the sampling rate", rateOneStep / 16, GIFOptions{}, []int{29, 24, 29, 25}},
		{"at the cap", rateOneStep / 16, GIFOptions{MaxFrames: 4}, []int{29, 24, 29, 25}},
		{"over the cap", rateOneStep / 16, GIFOptions{MaxFrames: 2}, []int{53, 54}},
		{"one step a second", 273, GIFOptions{}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			a := mustNew(t, testHeader(ramp(4), crng(0, 3, tc.rate, false)), nil)
			g := a.GIF(&tc.opts)
			if len(g.Image) != len(g.Delay) || len(g.Image) > a.Len() {
				t.Fatalf("%d images and %d delays for %d animation frames", len(g.Image), len(g.Delay), a.Len())
			}
			if tc.want != nil && !slices.Equal(g.Delay, tc.want) {
				t.Errorf("Delay = %v, want %v", g.Delay, tc.want)
			}
		})
	}
}

// TestGIFSlowRanges covers the ranges that a frame per sample would turn into thousands
// of identical frames.
func TestGIFSlowRanges(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		high uint8
		rate uint16
	}{{15, 273}, {63, 16}, {63, 1}} {
		a := mustNew(t, testHeader(ramp(64), crng(0, tc.high, tc.rate, false)), nil)
		g := a.GIF(nil)
		if len(g.Image) != a.Len() {
			t.Errorf("rate %d: %d GIF frames, want one for each of the %d animation frames",
				tc.rate, len(g.Image), a.Len())
		}
		if d := gifLength(g) - a.Period(); d.Abs() > 6*time.Millisecond {
			t.Errorf("rate %d: the GIF lasts %v, want %v", tc.rate, gifLength(g), a.Period())
		}
	}
}

// TestGIFTiming pins that the loop keeps its length at every sampling rate, and that no
// delay is short enough for a browser to replace it.
func TestGIFTiming(t *testing.T) {
	t.Parallel()
	a := mustNew(t, testHeader(ramp(16), crng(0, 15, rateOneStep/2, false)), nil)
	for _, fps := range []int{1, 20, 24, 30, 40, 50, 60, 200, math.MaxInt} {
		g := a.GIF(&GIFOptions{FPS: fps})
		if d := gifLength(g) - a.Period(); d.Abs() > 5*time.Millisecond+time.Microsecond {
			t.Errorf("%d fps: the GIF lasts %v, want %v", fps, gifLength(g), a.Period())
		}
		if d := slices.Min(g.Delay); d < minGIFDelay {
			t.Errorf("%d fps: shortest delay = %d, want at least %d", fps, d, minGIFDelay)
		}
	}
}

// TestGIFLongDelay pins the clamp. image/gif writes the delay as a uint16
// without checking it, so an unclamped one would wrap and animate at speed.
func TestGIFLongDelay(t *testing.T) {
	t.Parallel()
	ccrt := ilbm.ColorRange{
		Kind: ilbm.RangeCCRT, Low: 0, High: 3, Interval: 30 * time.Minute, Active: true,
	}
	g := mustNew(t, testHeader(ramp(4), ccrt), nil).GIF(nil)
	if g.Delay[0] != maxGIFDelay {
		t.Errorf("Delay[0] = %d, want the clamp of %d", g.Delay[0], maxGIFDelay)
	}
}

func BenchmarkGIF(b *testing.B) {
	x := testHeader(ramp(256), crng(16, 31, rateOneStep/4, false), crng(32, 47, 273, true))
	a, err := New(x, nil)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		a.GIF(nil)
	}
}

// TestRealFixturesDoNotCycle records the state of the corpus: every CRNG chunk in
// the real files was saved with cycling switched off, so they animate to a single
// frame. If a fixture that does cycle is ever added, this is where to notice.
func TestRealFixturesDoNotCycle(t *testing.T) {
	for _, name := range []string{"ra.lbm", "vic_luci.lbm"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			x := decodeFixture(t, name)
			if len(x.ColorRanges) == 0 {
				t.Fatal("no color ranges, so this fixture is not the one this test is about")
			}
			a, err := New(x, nil)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			if a.Len() != 1 || a.Period() != 0 {
				t.Errorf("Len() = %d, Period() = %v, want 1 and 0", a.Len(), a.Period())
			}
		})
	}
}
