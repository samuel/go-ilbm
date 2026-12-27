package cycle

import (
	"image"
	"image/gif"
	"io"
	"math"
)

const (
	// DefaultGIFFPS is the sampling rate used when GIFOptions.FPS is zero. GIF
	// delays are whole hundredths of a second, so the 1.67 of a range stepping once
	// per display frame is not expressible.
	DefaultGIFFPS = 20
	// minGIFDelay is the shortest delay written, in hundredths of a second. Browsers
	// replace anything shorter with a tenth of a second.
	minGIFDelay = 2
	// maxGIFDelay is the largest delay the format can carry. image/gif writes the
	// field as a uint16 without checking, so a longer one would wrap silently.
	maxGIFDelay = 0xffff
)

// GIFOptions configures the GIF encoder. A nil *GIFOptions is the zero value,
// which is the default for every field.
type GIFOptions struct {
	// FPS is the rate the animation is sampled at. Zero means DefaultGIFFPS. The
	// shortest delay browsers honor limits it to 50.
	FPS int
	// MaxFrames caps the output. An animation needing more is sampled more coarsely.
	// Zero means as many as one loop needs, which is never more than Animation.Len.
	MaxFrames int
	// LoopCount is passed through to gif.GIF: 0 loops forever, -1 plays once.
	LoopCount int
}

// EncodeGIF writes one loop of the animation to w as an animated GIF. See
// Animation.GIF for how it is sampled.
func EncodeGIF(w io.Writer, a *Animation, opts *GIFOptions) error {
	return gif.EncodeAll(w, a.GIF(opts))
}

// GIF renders one loop of the animation as an animated GIF.
//
// The animation is sampled on a uniform grid that divides the loop, so the last frame
// joins back to the first. Consecutive samples of the same animation frame become one
// GIF frame with a longer delay, so a slow range costs its own steps rather than its
// whole period. Each frame starts at its time in the loop rounded to a hundredth of a
// second, so rounding does not accumulate. The exception is a frame held for longer
// than the 655 seconds a GIF delay can carry, which is cut to that.
//
// Every frame shares the animation's single pixel buffer and differs only in its
// color table, so the result must not be modified.
func (a *Animation) GIF(opts *GIFOptions) *gif.GIF {
	var o GIFOptions
	if opts != nil {
		o = *opts
	}
	if o.FPS <= 0 {
		o.FPS = DefaultGIFFPS
	}
	g := &gif.GIF{LoopCount: o.LoopCount}
	for _, s := range a.sample(o.FPS, o.MaxFrames) {
		g.Image = append(g.Image, &image.Paletted{
			Pix:     a.img.Pix,
			Stride:  a.img.Stride,
			Rect:    a.img.Rect,
			Palette: a.PaletteAt(s.frame),
		})
		g.Delay = append(g.Delay, min(s.delay, maxGIFDelay))
	}
	return g
}

// gifFrame is an animation frame to render and its delay in hundredths of a second.
type gifFrame struct {
	frame, delay int
}

// sample picks the frames to render. A still animation samples once.
func (a *Animation) sample(fps, maxFrames int) []gifFrame {
	// Times are in display frames, which are exact.
	var total int64
	for i := range a.frames {
		total += a.frames[i].delay
	}
	if total == 0 {
		return []gifFrame{{}}
	}
	hz := int64(a.hz)
	centis := float64(total) * 100 / float64(hz)

	// Round the grid size up, so it is at least as fine as the request, unless that
	// would put the samples closer together than the shortest delay.
	n := (total*int64(min(fps, 100/minGIFDelay)) + hz - 1) / hz
	n = max(min(n, int64(centis/minGIFDelay)), 1)
	if maxFrames > 0 && min(n, int64(len(a.frames))) > int64(maxFrames) {
		n = int64(maxFrames)
	}

	// Sample i is at total*i/n, so the first one at or after a time t is t*n/total
	// rounded up. A frame is rendered when at least one sample falls inside it.
	centisAt := func(i int64) int {
		return int(math.Round(centis * float64(i) / float64(n)))
	}
	var out []gifFrame
	var first, end int64
	for f := range a.frames {
		end += a.frames[f].delay
		next := (end*n + total - 1) / total
		if next > first {
			out = append(out, gifFrame{frame: f, delay: centisAt(next) - centisAt(first)})
		}
		first = next
	}
	return out
}
