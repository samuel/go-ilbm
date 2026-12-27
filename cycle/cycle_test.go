package cycle

import (
	"errors"
	"image"
	"image/color"
	"math"
	"reflect"
	"testing"
	"time"

	"samuelks.com/ilbm"
)

// ramp is an n entry palette whose red component is the entry's own index, so a
// palette can be compared as the list of entries it came from.
func ramp(n int) color.Palette {
	pal := make(color.Palette, n)
	for i := range n {
		pal[i] = color.NRGBA{R: uint8(i), G: 0x80, B: 0x40, A: 0xff}
	}
	return pal
}

// origins reads a palette built from ramp back as the entries its colors started in,
// which is what a rotation moves around.
func origins(pal color.Palette) []int {
	out := make([]int, len(pal))
	for i, c := range pal {
		n, ok := c.(color.NRGBA)
		if !ok {
			out[i] = -1
			continue
		}
		out[i] = int(n.R)
	}
	return out
}

// testHeader is an image with the given palette and nothing else going on.
func testHeader(pal color.Palette, ranges ...ilbm.ColorRange) *ilbm.File {
	planes := 1
	for 1<<planes < len(pal) {
		planes++
	}
	return &ilbm.File{
		Image:       image.NewPaletted(image.Rect(0, 0, 4, 2), pal),
		Palette:     pal,
		Header:      ilbm.BitMapHeader{Width: 4, Height: 2, NPlanes: uint8(planes)},
		ColorRanges: ranges,
	}
}

func mustNew(t *testing.T, x *ilbm.File, opts *Options) *Animation {
	t.Helper()
	a, err := New(x, opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return a
}

// crng is an active CRNG range over low..high.
func crng(low, high uint8, rate uint16, reverse bool) ilbm.ColorRange {
	return ilbm.ColorRange{Kind: ilbm.RangeCRNG, Low: low, High: high, Rate: rate, Active: true, Reverse: reverse}
}

// TestRotationDirection pins which way the colors move, which is the one thing about
// cycling that a decoder can get exactly backwards and still look plausible. A
// forward range moves each color towards a higher palette entry and wraps the top
// one back to the bottom; reverse is the same shift negated.
func TestRotationDirection(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		reverse bool
		want    [][]int
	}{
		{
			name: "forward",
			want: [][]int{{0, 1, 2, 3}, {3, 0, 1, 2}, {2, 3, 0, 1}, {1, 2, 3, 0}},
		},
		{
			name:    "reverse",
			reverse: true,
			want:    [][]int{{0, 1, 2, 3}, {1, 2, 3, 0}, {2, 3, 0, 1}, {3, 0, 1, 2}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			a := mustNew(t, testHeader(ramp(4), crng(0, 3, rateOneStep, tc.reverse)), nil)
			if a.Len() != len(tc.want) {
				t.Fatalf("Len() = %d, want %d", a.Len(), len(tc.want))
			}
			for i, want := range tc.want {
				if got := origins(a.PaletteAt(i)); !reflect.DeepEqual(got, want) {
					t.Errorf("frame %d = %v, want %v", i, got, want)
				}
			}
		})
	}
}

// TestRotationLeavesTheRestAlone checks that a range covering part of the palette
// moves only its own entries.
func TestRotationLeavesTheRestAlone(t *testing.T) {
	t.Parallel()
	a := mustNew(t, testHeader(ramp(8), crng(2, 4, rateOneStep, false)), nil)
	want := []int{0, 1, 4, 2, 3, 5, 6, 7}
	if got := origins(a.PaletteAt(1)); !reflect.DeepEqual(got, want) {
		t.Errorf("frame 1 = %v, want %v", got, want)
	}
}

// TestRate covers the accumulator: a CRNG rate is sixteen-thousandths of a step per
// display frame, so it can be slower or faster than one step a frame.
func TestRate(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		rate      uint16
		wantLen   int
		wantDelay time.Duration
		wantFirst []int
	}{
		{"one step per frame", rateOneStep, 4, time.Second / 60, []int{3, 0, 1, 2}},
		{"one step every second frame", rateOneStep / 2, 4, time.Second / 30, []int{3, 0, 1, 2}},
		{"one step every eighth frame", rateOneStep / 8, 4, 8 * time.Second / 60, []int{3, 0, 1, 2}},
		// Above the one-step rate the ring moves more than once per frame, so the
		// loop is shorter than the ring.
		{"two steps per frame", 2 * rateOneStep, 2, time.Second / 60, []int{2, 3, 0, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			a := mustNew(t, testHeader(ramp(4), crng(0, 3, tc.rate, false)), nil)
			if a.Len() != tc.wantLen {
				t.Fatalf("Len() = %d, want %d", a.Len(), tc.wantLen)
			}
			if got := a.DelayAt(0); got != tc.wantDelay {
				t.Errorf("DelayAt(0) = %v, want %v", got, tc.wantDelay)
			}
			if got := origins(a.PaletteAt(1)); !reflect.DeepEqual(got, tc.wantFirst) {
				t.Errorf("frame 1 = %v, want %v", got, tc.wantFirst)
			}
		})
	}
}

// TestSlowestRateDoesNotOverflowTheLoop pins that a rate of 1, which is one step
// every 16384 display frames, produces a ring-length loop rather than a cap-length
// one: the simulation jumps to the next step instead of ticking every frame.
func TestSlowestRateDoesNotOverflowTheLoop(t *testing.T) {
	t.Parallel()
	a := mustNew(t, testHeader(ramp(4), crng(0, 3, 1, false)), nil)
	if a.Len() != 4 {
		t.Fatalf("Len() = %d, want 4", a.Len())
	}
	if got, want := a.DelayAt(0), rateOneStep*time.Second/60; got != want {
		t.Errorf("DelayAt(0) = %v, want %v", got, want)
	}
}

// TestCCRTInterval covers the other clock: a CCRT delay is quantized onto the same
// display grid rather than run against a clock of its own.
func TestCCRTInterval(t *testing.T) {
	t.Parallel()
	ccrt := ilbm.ColorRange{
		Kind: ilbm.RangeCCRT, Low: 0, High: 3, Interval: 100 * time.Millisecond, Active: true,
	}
	a := mustNew(t, testHeader(ramp(4), ccrt), nil)
	if a.Len() != 4 {
		t.Fatalf("Len() = %d, want 4", a.Len())
	}
	// 100ms is six display frames at 60Hz.
	if got, want := a.DelayAt(0), 6*time.Second/60; got != want {
		t.Errorf("DelayAt(0) = %v, want %v", got, want)
	}
}

// TestCCRTIntervalClamp covers a delay long enough to overflow the arithmetic that
// converts it to display frames.
func TestCCRTIntervalClamp(t *testing.T) {
	t.Parallel()
	for _, d := range []time.Duration{2 * time.Hour, 200_000_000 * time.Second, math.MaxInt64} {
		ccrt := ilbm.ColorRange{Kind: ilbm.RangeCCRT, Low: 0, High: 3, Interval: d, Active: true}
		a := mustNew(t, testHeader(ramp(4), ccrt), nil)
		if got := a.DelayAt(0); got != time.Hour {
			t.Errorf("interval %v: DelayAt(0) = %v, want an hour", d, got)
		}
	}
}

// TestHz pins that the display rate the rates are relative to is selectable, since
// the same file ran at 60Hz on an NTSC machine and 50Hz on a PAL one.
func TestHz(t *testing.T) {
	t.Parallel()
	a := mustNew(t, testHeader(ramp(4), crng(0, 3, rateOneStep, false)), &Options{Hz: 50})
	if got, want := a.DelayAt(0), time.Second/50; got != want {
		t.Errorf("DelayAt(0) = %v, want %v", got, want)
	}
	if got, want := a.Period(), 4*time.Second/50; got != want {
		t.Errorf("Period() = %v, want %v", got, want)
	}
}

// TestLoopLength covers the period of several ranges at once, which is where a
// closed form over one range would go wrong.
func TestLoopLength(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		ranges  []ilbm.ColorRange
		wantLen int
	}{
		{"one ring", []ilbm.ColorRange{crng(0, 3, rateOneStep, false)}, 4},
		{
			// Rings of 3 and 4 stepping together close after twelve.
			name: "coprime ring lengths",
			ranges: []ilbm.ColorRange{
				crng(0, 2, rateOneStep, false),
				crng(4, 7, rateOneStep, false),
			},
			wantLen: 12,
		},
		{
			// Both rings are 4 long, but one steps half as often, so the fast one
			// goes round twice while the slow one goes round once.
			name: "same length at different rates",
			ranges: []ilbm.ColorRange{
				crng(0, 3, rateOneStep, false),
				crng(4, 7, rateOneStep/2, false),
			},
			wantLen: 8,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			a := mustNew(t, testHeader(ramp(8), tc.ranges...), nil)
			if a.Len() != tc.wantLen {
				t.Errorf("Len() = %d, want %d", a.Len(), tc.wantLen)
			}
			if got := origins(a.PaletteAt(a.Len())); !reflect.DeepEqual(got, origins(a.PaletteAt(0))) {
				t.Error("the loop does not close: frame Len() is not frame 0")
			}
		})
	}
}

// TestMaxFrames pins that a loop too long to precompute is truncated rather than
// allowed to exhaust memory.
func TestMaxFrames(t *testing.T) {
	t.Parallel()
	a := mustNew(t, testHeader(ramp(64), crng(0, 63, rateOneStep, false)), &Options{MaxFrames: 10})
	if a.Len() != 10 {
		t.Errorf("Len() = %d, want the cap of 10", a.Len())
	}
	if !a.Truncated() {
		t.Error("Truncated() = false for a loop that hit the cap")
	}
	// A loop that closes on exactly the last frame allowed is complete.
	a = mustNew(t, testHeader(ramp(64), crng(0, 9, rateOneStep, false)), &Options{MaxFrames: 10})
	if a.Len() != 10 || a.Truncated() {
		t.Errorf("Len() = %d, Truncated() = %v, want 10 and false", a.Len(), a.Truncated())
	}
}

// TestNormalization covers the ranges that cannot animate. Deluxe Paint writes
// sixteen CRNG slots into every file whatever the depth, so most of the ranges a
// real file carries are one of these.
func TestNormalization(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		pal     int
		r       ilbm.ColorRange
		wantLen int
	}{
		{"stopped", 16, ilbm.ColorRange{Kind: ilbm.RangeCRNG, Low: 0, High: 3, Rate: rateOneStep}, 1},
		{"active but at rate zero", 16, ilbm.ColorRange{Kind: ilbm.RangeCRNG, Low: 0, High: 3, Active: true}, 1},
		{"a single entry", 16, crng(4, 4, rateOneStep, false), 1},
		{"an empty padding slot", 16, crng(0, 0, rateOneStep, false), 1},
		{
			name: "a CCRT with no interval",
			pal:  16,
			r:    ilbm.ColorRange{Kind: ilbm.RangeCCRT, Low: 0, High: 3, Active: true},
		},
		{"a chunk this package does not know", 16, ilbm.ColorRange{Kind: 99, Low: 0, High: 3, Rate: rateOneStep, Active: true}, 1},
		{"entirely past the palette", 16, crng(200, 255, rateOneStep, false), 1},
		// The range still animates in both of these.
		{"inverted, so swapped", 16, crng(3, 0, rateOneStep, false), 4},
		{"clamped to the palette", 16, crng(12, 200, rateOneStep, false), 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			want := max(tc.wantLen, 1)
			a := mustNew(t, testHeader(ramp(tc.pal), tc.r), nil)
			if a.Len() != want {
				t.Errorf("Len() = %d, want %d", a.Len(), want)
			}
			if want == 1 && a.Period() != 0 {
				t.Errorf("Period() = %v, want 0 for an animation that does not cycle", a.Period())
			}
		})
	}
}

// TestOverlappingRanges pins the composition order. Two ranges may share palette
// entries, and each rotates its own contents rather than the live entries, so the
// later chunk in the file wins where they meet.
func TestOverlappingRanges(t *testing.T) {
	t.Parallel()
	a := mustNew(t, testHeader(ramp(8),
		crng(0, 3, rateOneStep, false),
		crng(2, 5, rateOneStep, false),
	), nil)
	// Entries 0 and 1 come from the first ring, 2 to 5 from the second, and the
	// rest are untouched.
	want := []int{3, 0, 5, 2, 3, 4, 6, 7}
	if got := origins(a.PaletteAt(1)); !reflect.DeepEqual(got, want) {
		t.Errorf("frame 1 = %v, want %v", got, want)
	}
}

// TestTransparentEntryStaysPut checks that transparency belongs to the palette entry
// rather than to the color in it. A rotation that carried the alpha around the ring
// would punch a moving hole in the image, and image/gif would encode it.
func TestTransparentEntryStaysPut(t *testing.T) {
	t.Parallel()
	pal := ramp(4)
	pal[1] = color.NRGBA{R: 1, G: 0x80, B: 0x40}
	x := testHeader(pal, crng(0, 3, rateOneStep, false))
	x.Header.Masking = ilbm.MaskHasTransparentColor
	x.Header.TransparentColor = 1
	a := mustNew(t, x, nil)
	for i := range a.Len() {
		for j, c := range a.PaletteAt(i) {
			n, _ := c.(color.NRGBA)
			want := uint8(0xff)
			if j == 1 {
				want = 0
			}
			if n.A != want {
				t.Errorf("frame %d entry %d alpha = %d, want %d", i, j, n.A, want)
			}
		}
	}
}

// TestExtraHalfBrite checks that the half-brite half of the palette follows the
// entries it halves. The decoder derives it once; on hardware it tracked the live
// color registers, so a rotation has to derive it again.
func TestExtraHalfBrite(t *testing.T) {
	t.Parallel()
	pal := ilbm.HalfBritePalette(ramp(32))
	x := &ilbm.File{
		Image:       image.NewPaletted(image.Rect(0, 0, 4, 2), pal),
		Palette:     pal,
		Header:      ilbm.BitMapHeader{Width: 4, Height: 2, NPlanes: 6},
		ViewMode:    ilbm.ModeExtraHalfBrite,
		ColorRanges: []ilbm.ColorRange{crng(0, 31, rateOneStep, false)},
	}
	a := mustNew(t, x, nil)
	if a.Len() != 32 {
		t.Fatalf("Len() = %d, want 32", a.Len())
	}
	for i := range a.Len() {
		got := a.PaletteAt(i)
		for j := range 32 {
			lo, _ := got[j].(color.NRGBA)
			hi, _ := got[32+j].(color.NRGBA)
			want := color.NRGBA{R: lo.R / 2, G: lo.G / 2, B: lo.B / 2, A: 0xff}
			if hi != want {
				t.Fatalf("frame %d entry %d = %v, want half of entry %d, %v", i, 32+j, hi, j, want)
			}
		}
	}
}

// TestDRNGCells covers the Deluxe Paint IV range: a ring of cells rather than of
// palette entries, where a literal color rides the ring and the entries it drives
// need not be contiguous.
func TestDRNGCells(t *testing.T) {
	t.Parallel()
	// Four cells over entries 0 to 3. Cell 1 holds a literal color; cells 0, 1 and
	// 2 drive entries 9, 5 and 0, and cell 3 drives nothing.
	drng := ilbm.ColorRange{
		Kind: ilbm.RangeDRNG, Low: 0, High: 3, Rate: rateOneStep, Active: true,
		TrueColors: []ilbm.DRNGColor{{Cell: 1, R: 0xfe, G: 0x80, B: 0x40}},
		Registers: []ilbm.DRNGIndex{
			{Cell: 0, Index: 9}, {Cell: 1, Index: 5}, {Cell: 2, Index: 0},
		},
	}
	a := mustNew(t, testHeader(ramp(16), drng), nil)
	if a.Len() != 4 {
		t.Fatalf("Len() = %d, want 4", a.Len())
	}
	// Cell contents start as the literal in cell 1 and entries 0, 2 and 3
	// elsewhere, and move one position towards the high cell each step.
	cells := []int{0, 0xfe, 2, 3}
	for i := range a.Len() {
		got := origins(a.PaletteAt(i))
		for cell, driven := range map[int]int{0: 9, 1: 5, 2: 0} {
			want := cells[((cell-i)%4+4)%4]
			if got[driven] != want {
				t.Errorf("frame %d entry %d = %d, want %d from cell %d", i, driven, got[driven], want, cell)
			}
		}
		// Entry 3 is driven by nothing, so it keeps its own color throughout.
		if got[3] != 3 {
			t.Errorf("frame %d entry 3 = %d, want 3", i, got[3])
		}
	}
}

// TestDRNGSpecExample runs the example from the DRNG specification, a range of
// [1] [orange] [blue] [2] [green] [yellow], through its whole loop. It pins the
// direction, the carriers, and that the ring is as long as its cells even though the
// palette is shorter.
func TestDRNGSpecExample(t *testing.T) {
	t.Parallel()
	const orange, blue, green, yellow = 0xa0, 0xa1, 0xa2, 0xa3
	drng := ilbm.ColorRange{
		Kind: ilbm.RangeDRNG, Low: 0, High: 5, Rate: rateOneStep, Active: true,
		TrueColors: []ilbm.DRNGColor{
			{Cell: 1, R: orange}, {Cell: 2, R: blue}, {Cell: 4, R: green}, {Cell: 5, R: yellow},
		},
		Registers: []ilbm.DRNGIndex{{Cell: 0, Index: 1}, {Cell: 3, Index: 2}},
	}
	x := testHeader(ramp(4), drng)
	a := mustNew(t, x, nil)
	// Cells 0 and 3 start as the colors of the palette entries they sit over.
	want := [][2]int{
		{0, 3}, {yellow, blue}, {green, orange}, {3, 0}, {blue, yellow}, {orange, green},
	}
	if a.Len() != len(want) {
		t.Fatalf("Len() = %d, want %d", a.Len(), len(want))
	}
	for i, w := range want {
		got := origins(a.PaletteAt(i))
		if got[1] != w[0] || got[2] != w[1] {
			t.Errorf("frame %d entries 1 and 2 = %d and %d, want %d and %d", i, got[1], got[2], w[0], w[1])
		}
	}
}

// TestDRNGWithNoRecords pins that the degenerate DRNG, which real files are most
// likely to carry, behaves exactly like a CRNG over the same entries.
func TestDRNGWithNoRecords(t *testing.T) {
	t.Parallel()
	drng := ilbm.ColorRange{Kind: ilbm.RangeDRNG, Low: 0, High: 3, Rate: rateOneStep, Active: true}
	a := mustNew(t, testHeader(ramp(4), drng), nil)
	want := []int{3, 0, 1, 2}
	if got := origins(a.PaletteAt(1)); !reflect.DeepEqual(got, want) {
		t.Errorf("frame 1 = %v, want %v", got, want)
	}
}

// TestDRNGCarriersOnly checks that a range whose cells drive no palette entry at all
// is dropped rather than animated invisibly.
func TestDRNGCarriersOnly(t *testing.T) {
	t.Parallel()
	drng := ilbm.ColorRange{
		Kind: ilbm.RangeDRNG, Low: 0, High: 3, Rate: rateOneStep, Active: true,
		TrueColors: []ilbm.DRNGColor{{Cell: 1, R: 0xfe}},
	}
	a := mustNew(t, testHeader(ramp(4), drng), nil)
	if a.Len() != 1 {
		t.Errorf("Len() = %d, want 1", a.Len())
	}
}

// TestPaletteIsNotShared pins that the animation copies. The decoder hands out the
// same palette slice the image itself holds, so animating it in place would rewrite
// the caller's image.
func TestPaletteIsNotShared(t *testing.T) {
	t.Parallel()
	pal := ramp(4)
	x := testHeader(pal, crng(0, 3, rateOneStep, false))
	got := x.Image.(*image.Paletted) //nolint:forcetypeassert // testHeader built it.
	a := mustNew(t, x, nil)
	for i := range a.Len() {
		a.PaletteAt(i)[0] = color.NRGBA{R: 0xaa}
	}
	if !reflect.DeepEqual(origins(got.Palette), []int{0, 1, 2, 3}) {
		t.Errorf("the image palette changed to %v", origins(got.Palette))
	}
	if !reflect.DeepEqual(origins(a.Base()), []int{0, 1, 2, 3}) {
		t.Errorf("Base() changed to %v", origins(a.Base()))
	}
}

// TestFrameIndicesWrap pins that an index outside the loop is taken modulo it, so a
// renderer can walk past the end without arithmetic of its own.
func TestFrameIndicesWrap(t *testing.T) {
	t.Parallel()
	a := mustNew(t, testHeader(ramp(4), crng(0, 3, rateOneStep, false)), nil)
	for _, tc := range [][2]int{{4, 0}, {5, 1}, {-1, 3}, {-4, 0}} {
		if got, want := origins(a.PaletteAt(tc[0])), origins(a.PaletteAt(tc[1])); !reflect.DeepEqual(got, want) {
			t.Errorf("PaletteAt(%d) = %v, want PaletteAt(%d) = %v", tc[0], got, tc[1], want)
		}
	}
}

// TestAppendPaletteAt covers the allocation-free path, which has to produce exactly
// what PaletteAt does.
func TestAppendPaletteAt(t *testing.T) {
	t.Parallel()
	a := mustNew(t, testHeader(ramp(4), crng(0, 3, rateOneStep, false)), nil)
	buf := make(color.Palette, 0, 4)
	for i := range a.Len() {
		got := a.AppendPaletteAt(buf[:0], i)
		if !reflect.DeepEqual(origins(got), origins(a.PaletteAt(i))) {
			t.Errorf("frame %d: %v, want %v", i, origins(got), origins(a.PaletteAt(i)))
		}
	}
}

// TestNotPaletted covers the images with no palette to rotate.
func TestNotPaletted(t *testing.T) {
	t.Parallel()
	x := &ilbm.File{
		Image:  image.NewRGBA(image.Rect(0, 0, 4, 2)),
		Header: ilbm.BitMapHeader{Width: 4, Height: 2, NPlanes: 24},
	}
	if _, err := New(x, nil); err == nil {
		t.Fatal("New accepted a deep image")
	} else if !errors.Is(err, ErrNotPaletted) {
		t.Errorf("err = %v, want ErrNotPaletted", err)
	}
}

// TestAppendPaletteAtDoesNotAllocate covers a renderer reusing one palette, including
// for an Extra HalfBrite image, whose upper half is derived from the lower one.
func TestAppendPaletteAtDoesNotAllocate(t *testing.T) {
	halfBrite := testHeader(ilbm.HalfBritePalette(ramp(32)), crng(0, 31, rateOneStep, false))
	halfBrite.ViewMode = ilbm.ModeExtraHalfBrite
	for name, x := range map[string]*ilbm.File{
		"paletted":        testHeader(ramp(256), crng(0, 31, rateOneStep, false)),
		"Extra HalfBrite": halfBrite,
	} {
		a := mustNew(t, x, nil)
		buf := make(color.Palette, 0, 256)
		var i int
		if n := testing.AllocsPerRun(100, func() {
			buf = a.AppendPaletteAt(buf[:0], i)
			i++
		}); n != 0 {
			t.Errorf("%s: %v allocations per call, want 0", name, n)
		}
	}
}

// TestTransparentHalfBriteEntry covers a transparent index in the derived half of an
// Extra HalfBrite palette.
func TestTransparentHalfBriteEntry(t *testing.T) {
	t.Parallel()
	x := testHeader(ilbm.HalfBritePalette(ramp(32)), crng(0, 3, rateOneStep, false))
	x.ViewMode = ilbm.ModeExtraHalfBrite
	x.Header.Masking = ilbm.MaskHasTransparentColor
	x.Header.TransparentColor = 33
	a := mustNew(t, x, nil)
	pal := a.PaletteAt(1)
	// Entry 1 holds entry 0's color after one step.
	if got, want := pal[33], (color.NRGBA{G: 0x40, B: 0x20}); got != want {
		t.Errorf("entry 33 = %v, want %v", got, want)
	}
	if got, want := pal[1], (color.NRGBA{G: 0x80, B: 0x40, A: 0xff}); got != want {
		t.Errorf("entry 1 = %v, want %v", got, want)
	}
}

// TestRings covers the view a renderer that cycles live works from.
func TestRings(t *testing.T) {
	t.Parallel()
	a := mustNew(t, testHeader(ramp(8),
		crng(0, 3, rateOneStep, false),
		crng(4, 7, rateOneStep/4, true),
	), nil)
	rings := a.Rings()
	if len(rings) != 2 {
		t.Fatalf("len(Rings()) = %d, want 2", len(rings))
	}
	if got, want := rings[0].Registers, []int{0, 1, 2, 3}; !reflect.DeepEqual(got, want) {
		t.Errorf("Rings()[0].Registers = %v, want %v", got, want)
	}
	if got := origins(rings[1].Colors); !reflect.DeepEqual(got, []int{4, 5, 6, 7}) {
		t.Errorf("Rings()[1].Colors = %v, want entries 4 to 7", got)
	}
	if rings[1].Num != rateOneStep/4 || rings[1].Den != rateOneStep || !rings[1].Reverse {
		t.Errorf("Rings()[1] rate = %d/%d reverse=%v, want %d/%d reverse=true",
			rings[1].Num, rings[1].Den, rings[1].Reverse, rateOneStep/4, rateOneStep)
	}
}
