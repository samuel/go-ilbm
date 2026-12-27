// Package cycle animates the color-cycling ranges of an ILBM image.
//
// Palette cycling animates without touching a pixel: the bitmap is fixed and only
// the palette rotates, which is why an Amiga could run it for free. An Animation is
// therefore the decoded image plus the sequence of palettes to draw it with, and a
// renderer is whatever turns that pair into output. EncodeGIF in this package is one;
// a video muxer or a browser player that cycles live are others, and Rings exposes
// the state a live player needs so it does not have to walk frames.
//
// The chunks themselves are read by the ilbm package, which reports them as
// ilbm.ColorRange values; this package normalizes those into rings and runs them.
package cycle

import (
	"errors"
	"image"
	"image/color"
	"iter"
	"time"

	"samuelks.com/ilbm"
)

const (
	// DefaultHz is the display frame rate cycling rates are relative to when
	// Options.Hz is zero. NTSC machines ran at 60, PAL ones at 50.
	DefaultHz = 60
	// DefaultMaxFrames caps the precomputed loop when Options.MaxFrames is zero. A
	// cap is load-bearing rather than decorative: a slow range over a long ring has
	// a period of hundreds of thousands of display frames.
	DefaultMaxFrames = 1024

	// rateOneStep is the CRNG and DRNG rate meaning one step per display frame.
	rateOneStep = 16384
	// maxInterval clamps a CCRT delay, past which the file is telling a story about
	// itself that no renderer needs to believe.
	maxInterval = time.Hour
	// maxPalette is the most entries a palette can use, since a pixel is a byte.
	maxPalette = 256
	// halfBriteColors is the number of base colors in an Extra HalfBrite palette.
	// The rest are those colors at half brightness.
	halfBriteColors = 32
	// maxPool bounds the color pool, since a slot is a uint16. Only DRNG literal
	// colors grow it, and only a crafted file could approach this.
	maxPool = 1 << 16
)

// ErrNotPaletted reports that the image has no palette to cycle. HAM and 24 or 32
// bitplane images decode straight to color, and a bitmap with a mask plane decodes
// to NRGBA, so none of them keep the palette indices a rotation would move.
var ErrNotPaletted = errors.New("cycle: image is not paletted")

// Frame is one step of an animation: the palette to draw the image with, and how
// long to hold it before the next one.
type Frame struct {
	Palette color.Palette
	Delay   time.Duration
}

// Options configures New. A nil *Options is the zero value, which is the default
// for every field.
type Options struct {
	// Hz is the display frame rate the cycling rates are relative to: 60 for NTSC,
	// 50 for PAL. Zero means DefaultHz.
	Hz int
	// MaxFrames caps the precomputed loop. A loop that hits the cap is truncated
	// rather than closed, so it will not join back to its first frame seamlessly.
	// Zero means DefaultMaxFrames.
	MaxFrames int
}

// ring is one normalized cycling range: a ring of color pool slots, the palette
// entry each position drives, and the rate the contents move around it.
type ring struct {
	// slots holds the ring contents, in ring order, as indices into the pool.
	slots []uint16
	// targets[i] is the palette entry position i drives, or -1 for a DRNG carrier
	// cell whose color is only visible once it rotates onto a bound position.
	targets []int
	// The ring steps num/den times per display frame.
	num, den int64
	reverse  bool

	acc int64 // Fraction of a step carried into the next display frame, below den
	rot int   // Current rotation, below len(slots)
}

// frame is one precomputed step: which pool slot each palette entry holds, and how
// many display frames it is held for.
type frame struct {
	regs  []uint16
	delay int64
}

// poolColor is one color a palette entry can hold, in each form an entry may need it
// in. They are converted to color.Color once so that building a palette does not
// allocate.
type poolColor struct {
	opaque, clear         color.Color
	halfOpaque, halfClear color.Color // Only set for an Extra HalfBrite image
}

// Animation is a paletted image together with the palettes its color-cycling ranges
// rotate through. The whole loop is precomputed by New, so every accessor is a view
// over a slice and none of them can fail.
type Animation struct {
	img  *image.Paletted
	pool []poolColor

	rings  []ring
	frames []frame

	truncated   bool
	hz          int
	nPal        int
	ehb         bool
	transparent int // Palette entry holding the transparent alpha, or -1
}

// New builds the animation for a decoded image. It returns ErrNotPaletted for an
// image with no palette to rotate.
//
// An image whose ranges are all stopped, empty or out of the palette is not an
// error: the result is a single frame with no period, which is what every
// color-cycling file in the wild that was saved with cycling switched off produces.
func New(f *ilbm.File, opts *Options) (*Animation, error) {
	img, ok := f.Image.(*image.Paletted)
	if !ok {
		return nil, ErrNotPaletted
	}
	var o Options
	if opts != nil {
		o = *opts
	}
	if o.Hz <= 0 {
		o.Hz = DefaultHz
	}
	if o.MaxFrames <= 0 {
		o.MaxFrames = DefaultMaxFrames
	}
	a := &Animation{
		img:         img,
		hz:          o.Hz,
		nPal:        min(len(img.Palette), maxPalette),
		ehb:         f.ExtraHalfBrite() && len(img.Palette) == 2*halfBriteColors,
		transparent: -1,
	}
	if f.Header.Masking == ilbm.MaskHasTransparentColor && int(f.Header.TransparentColor) < a.nPal {
		a.transparent = int(f.Header.TransparentColor)
	}
	// The pool starts with the palette, in order, then black. DRNG literal colors
	// follow.
	for _, c := range img.Palette[:a.nPal] {
		a.addColor(c)
	}
	a.addColor(color.Black)
	for _, cr := range f.ColorRanges {
		if r, ok := a.newRing(cr); ok {
			a.rings = append(a.rings, r)
		}
	}
	a.simulate(o.MaxFrames)
	return a, nil
}

// addColor appends a color to the pool and returns its slot.
func (a *Animation) addColor(c color.Color) uint16 {
	n := toNRGBA(c)
	opaque, transparent := n, n
	opaque.A, transparent.A = 0xff, 0
	pc := poolColor{opaque: opaque, clear: transparent}
	if a.ehb {
		half := toNRGBA(ilbm.HalfBritePalette(color.Palette{opaque})[halfBriteColors])
		pc.halfOpaque = half
		half.A = 0
		pc.halfClear = half
	}
	a.pool = append(a.pool, pc)
	//nolint:gosec // G115: the pool is bounded by maxPool, which is 1<<16.
	return uint16(len(a.pool) - 1)
}

// newRing normalizes one range, reporting false for the ones that cannot animate:
// stopped, empty, entirely outside the palette, or driving no palette entry.
func (a *Animation) newRing(cr ilbm.ColorRange) (ring, bool) {
	if !cr.Active {
		return ring{}, false
	}
	var num, den int64
	switch cr.Kind {
	case ilbm.RangeCRNG, ilbm.RangeDRNG:
		if cr.Rate == 0 {
			return ring{}, false
		}
		num, den = int64(cr.Rate), rateOneStep
	case ilbm.RangeCCRT:
		if cr.Interval <= 0 {
			return ring{}, false
		}
		// One clock rather than two: the delay is quantized onto the display grid
		// Graphicraft was already ticking on.
		interval := int64(min(cr.Interval, maxInterval))
		frames := (interval*int64(a.hz) + int64(time.Second)/2) / int64(time.Second)
		num, den = 1, max(frames, 1)
	default:
		return ring{}, false
	}

	low, high := int(cr.Low), int(cr.High)
	if low > high {
		// Some writers emit an inverted range rather than an empty one.
		low, high = high, low
	}
	// The positions of a DRNG with cell records are cells rather than palette
	// entries, so the size of the palette does not bound them.
	cells := cr.Kind == ilbm.RangeDRNG && (len(cr.TrueColors) > 0 || len(cr.Registers) > 0)
	if !cells {
		high = min(high, a.nPal-1)
	}
	if high-low < 1 {
		// A ring of one entry rotates onto itself. Deluxe Paint writes sixteen CRNG
		// slots whatever the depth, so most of these are padding.
		return ring{}, false
	}

	n := high - low + 1
	r := ring{num: num, den: den, reverse: cr.Reverse, slots: make([]uint16, n), targets: make([]int, n)}
	for i := range n {
		// A cell past the palette has no entry to take a color from, so it holds
		// the black that follows the palette in the pool.
		//nolint:gosec // G115: the value is at most nPal, so at most 256.
		r.slots[i] = uint16(min(low+i, a.nPal))
		r.targets[i] = low + i
	}
	if cells {
		a.applyCells(&r, cr)
		if !r.drivesAnything() {
			return ring{}, false
		}
	}
	return r, true
}

// applyCells turns a DRNG chunk's cell records into ring contents. A DRNG range is a
// ring of cells rather than of palette entries: a DColor seeds a cell with a literal
// color, a DIndex binds a cell to the palette entry it drives, and a cell with a
// color but no binding is a carrier riding the ring invisibly. A cell the chunk says
// nothing about is also a carrier, holding the color of the palette entry it sits over.
//
// The cell numbers are read as offsets within the range rather than as absolute
// palette entries; see ilbm-format.md, which records that reading as unverified.
func (a *Animation) applyCells(r *ring, cr ilbm.ColorRange) {
	n := len(r.slots)
	for i := range r.targets {
		r.targets[i] = -1
	}
	for _, c := range cr.TrueColors {
		if int(c.Cell) >= n || len(a.pool) >= maxPool {
			continue
		}
		r.slots[c.Cell] = a.addColor(color.NRGBA{R: c.R, G: c.G, B: c.B, A: 0xff})
	}
	for _, g := range cr.Registers {
		if int(g.Cell) < n && int(g.Index) < a.nPal {
			r.targets[g.Cell] = int(g.Index)
		}
	}
}

// drivesAnything reports whether any position of the ring reaches a palette entry. A
// ring of nothing but carriers has no visible effect.
func (r *ring) drivesAnything() bool {
	for _, t := range r.targets {
		if t >= 0 {
			return true
		}
	}
	return false
}

// simulate runs the rings until the whole state returns to where it started, which
// is the exact loop point, or until maxFrames is reached. It jumps to the next
// display frame on which some ring steps rather than ticking one at a time, so a
// slow range costs its own steps and not its whole period.
func (a *Animation) simulate(maxFrames int) {
	a.frames = append(a.frames, frame{regs: a.registers()})
	if len(a.rings) == 0 {
		return
	}
	for {
		k := a.nextEvent()
		a.advance(k)
		a.frames[len(a.frames)-1].delay = k
		if a.atStart() {
			return
		}
		if len(a.frames) >= maxFrames {
			a.truncated = true
			return
		}
		a.frames = append(a.frames, frame{regs: a.registers()})
	}
}

// nextEvent is the number of display frames until the soonest ring steps.
func (a *Animation) nextEvent() int64 {
	var k int64
	for i := range a.rings {
		r := &a.rings[i]
		// Frames until the accumulator reaches a whole step, rounded up.
		n := (r.den - r.acc + r.num - 1) / r.num
		if k == 0 || n < k {
			k = n
		}
	}
	return k
}

// advance moves every ring on by k display frames.
func (a *Animation) advance(k int64) {
	for i := range a.rings {
		r := &a.rings[i]
		r.acc += k * r.num
		steps := int(r.acc / r.den)
		r.acc %= r.den
		if steps == 0 {
			continue
		}
		if r.reverse {
			steps = -steps
		}
		n := len(r.slots)
		r.rot = ((r.rot+steps)%n + n) % n
	}
}

// atStart reports whether every ring is back at the state New started it in, which
// is where the animation loops.
func (a *Animation) atStart() bool {
	for i := range a.rings {
		if a.rings[i].acc != 0 || a.rings[i].rot != 0 {
			return false
		}
	}
	return true
}

// registers snapshots which pool slot each palette entry currently holds. The rings
// are applied in the order the chunks appeared in the file, so where two ranges
// share a palette entry the later chunk wins. Each ring rotates its own contents
// rather than the live entries, which keeps the whole animation exactly periodic.
func (a *Animation) registers() []uint16 {
	regs := make([]uint16, a.nPal)
	for i := range regs {
		regs[i] = uint16(i)
	}
	for i := range a.rings {
		r := &a.rings[i]
		n := len(r.slots)
		for pos, target := range r.targets {
			if target >= 0 {
				regs[target] = r.slots[(pos-r.rot+n)%n]
			}
		}
	}
	return regs
}

// Bounds is the bounds of the image, which no frame changes.
func (a *Animation) Bounds() image.Rectangle { return a.img.Bounds() }

// Image is the decoded image. Every frame draws these same pixels, so it is shared
// rather than copied and must not be modified.
func (a *Animation) Image() *image.Paletted { return a.img }

// Len is the number of frames in one loop, and is 1 when nothing cycles.
func (a *Animation) Len() int { return len(a.frames) }

// Truncated reports whether the loop hit Options.MaxFrames before it closed, in which
// case the last frame does not join back to the first.
func (a *Animation) Truncated() bool { return a.truncated }

// Period is how long one loop lasts, and is 0 when nothing cycles.
func (a *Animation) Period() time.Duration {
	var d time.Duration
	for i := range a.frames {
		d += a.DelayAt(i)
	}
	return d
}

// Base is the palette the image decoded with, which is frame 0. It is a copy: the
// decoder hands out the same palette slice the image itself holds, and animating it
// in place would rewrite the caller's image.
func (a *Animation) Base() color.Palette { return a.PaletteAt(0) }

// PaletteAt is the palette for frame i, which wraps: frame Len() is frame 0 again.
func (a *Animation) PaletteAt(i int) color.Palette {
	return a.AppendPaletteAt(make(color.Palette, 0, a.nPal), i)
}

// AppendPaletteAt appends the palette for frame i to dst and returns it, for a
// caller rendering a whole loop that would rather not allocate one palette per
// frame. It does not allocate when dst has room. Frame indices wrap.
func (a *Animation) AppendPaletteAt(dst color.Palette, i int) color.Palette {
	regs := a.frames[a.index(i)].regs
	for j, s := range regs {
		// The Extra HalfBrite entries are half the brightness of the live registers
		// on hardware, so they follow the base entries rather than any range that
		// reaches them.
		half := a.ehb && j >= halfBriteColors
		if half {
			s = regs[j-halfBriteColors]
		}
		// Transparency belongs to the palette entry, not to the color sitting in
		// it, so it stays put rather than traveling around whatever ring contains
		// it.
		transparent := j == a.transparent
		pc := &a.pool[s]
		var c color.Color
		switch {
		case half && transparent:
			c = pc.halfClear
		case half:
			c = pc.halfOpaque
		case transparent:
			c = pc.clear
		default:
			c = pc.opaque
		}
		dst = append(dst, c)
	}
	return dst
}

// DelayAt is how long frame i is held before the next one. Frame indices wrap.
func (a *Animation) DelayAt(i int) time.Duration {
	d := a.frames[a.index(i)].delay
	return time.Duration(d * int64(time.Second) / int64(a.hz))
}

// Frames iterates one loop, yielding each frame with its index. Each Frame carries a freshly allocated palette that the
// caller may keep; AppendPaletteAt is the path that does not allocate.
func (a *Animation) Frames() iter.Seq2[int, Frame] {
	return func(yield func(int, Frame) bool) {
		for i := range a.frames {
			if !yield(i, Frame{Palette: a.PaletteAt(i), Delay: a.DelayAt(i)}) {
				return
			}
		}
	}
}

// Ring is one normalized cycling range, for a renderer that would rather run the
// cycling itself — a browser player, say — than draw a list of frames.
type Ring struct {
	// Colors is the ring contents in ring order.
	Colors []color.Color
	// Registers[i] is the palette entry ring position i drives, or -1 for a carrier
	// that drives none.
	Registers []int
	// The ring advances Num/Den steps per display frame.
	Num, Den int64
	// Reverse reports whether the contents move towards lower palette entries.
	Reverse bool
}

// Rings is the ranges that survived normalization, in file order.
func (a *Animation) Rings() []Ring {
	out := make([]Ring, len(a.rings))
	for i := range a.rings {
		r := &a.rings[i]
		colors := make([]color.Color, len(r.slots))
		for j, s := range r.slots {
			colors[j] = a.pool[s].opaque
		}
		out[i] = Ring{
			Colors:    colors,
			Registers: append([]int(nil), r.targets...),
			Num:       r.num,
			Den:       r.den,
			Reverse:   r.reverse,
		}
	}
	return out
}

// Hz is the display frame rate the rates were resolved against.
func (a *Animation) Hz() int { return a.hz }

// index wraps a frame index into the loop.
func (a *Animation) index(i int) int {
	n := len(a.frames)
	return ((i % n) + n) % n
}

// toNRGBA converts a palette entry to the concrete type the ilbm decoder builds
// palettes from, so that setting an alpha does not change the entry's type.
func toNRGBA(c color.Color) color.NRGBA {
	if n, ok := c.(color.NRGBA); ok {
		return n
	}
	n, _ := color.NRGBAModel.Convert(c).(color.NRGBA)
	return n
}
