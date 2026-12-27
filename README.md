ILBM Decoder Package for Go
===========================

[![CI](https://github.com/samuel/go-ilbm/actions/workflows/ci.yml/badge.svg)](https://github.com/samuel/go-ilbm/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/samuelks.com/ilbm.svg)](https://pkg.go.dev/samuelks.com/ilbm)

This package decodes IFF interleaved bitmap images, the Amiga-era format usually
carried in files named `.lbm` or `.iff`, and animates their color-cycling ranges.

Documentation: [ilbm](https://pkg.go.dev/samuelks.com/ilbm) (the decoder),
[cycle](https://pkg.go.dev/samuelks.com/ilbm/cycle) (color cycling)

Installation
------------

```sh
go get samuelks.com/ilbm
```

Usage
-----

Importing the package registers ILBM with `image.Decode`, so a program that just
needs to read these files alongside other formats can import it for its side effects
alone:

```go
import (
	"image"

	_ "samuelks.com/ilbm"
)

func load(r io.Reader) (image.Image, error) {
	img, _, err := image.Decode(r)
	return img, err
}
```

Decoding directly:

```go
package main

import (
	"log"
	"os"

	"samuelks.com/ilbm"
)

func main() {
	f, err := os.Open("in.lbm")
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()

	// The concrete type depends on the variant the file uses: *image.Paletted,
	// *image.RGBA or *image.NRGBA. Use ilbm.DecodeFile instead to also read
	// the palette, the color-cycling ranges and the thumbnail.
	img, err := ilbm.Decode(f)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("%T %v", img, img.Bounds())
}
```

`ilbm.DecodeFile` returns the image together with the chunks no image type can carry:

```go
f, err := ilbm.DecodeFile(r)
if err != nil {
	return err
}
fmt.Println(f.FormType, f.Header.NPlanes, f.ViewMode, len(f.ColorRanges))
for _, t := range f.Text {
	fmt.Println(t.ID, t.Text)
}
if f.Thumbnail != nil {
	fmt.Println("preview", f.Thumbnail.Bounds())
}
```

`ilbm.Decode` reports a malformed file as an `ilbm.FormatError` and a valid but
unimplemented variant as an `ilbm.UnsupportedError`; a file that ends early is
reported as `io.ErrUnexpectedEOF`, never as `io.EOF`. Damage after the pixel data is not
an error, since the image is complete by then. Reads are buffered, so the reader may be
left positioned past the end of the image.

Color cycling
-------------

Art programs of the era animated an image by rotating a range of its palette rather
than by redrawing it, and recorded the ranges in the `CRNG`, `CCRT` and `DRNG` chunks.
The `cycle` package runs them. Since the pixels never change, an animation is the
decoded image plus the sequence of palettes to draw it with:

```go
f, err := ilbm.DecodeFile(r)
if err != nil {
	return err
}
a, err := cycle.New(f, nil)
if err != nil {
	return err // ErrNotPaletted for a HAM, deep or masked image
}
for _, frame := range a.Frames() {
	render(a.Image(), frame.Palette, frame.Delay)
}
```

`cycle.EncodeGIF` is one such renderer:

```go
if err := cycle.EncodeGIF(w, a, nil); err != nil {
	return err
}
```

Everything a renderer needs is index-addressed and precomputed, so nothing after
`cycle.New` can fail: `Len`, `PaletteAt`, `DelayAt`, `Period` and `Image`. A loop longer
than `Options.MaxFrames` is cut short, which `Truncated` reports. A player
that would rather run the cycling itself — in a browser, say — can take the
normalized ranges from `Rings` instead of walking frames.

The rates are relative to the display frame rate, 60Hz by default and settable to a
PAL machine's 50 through `cycle.Options`. An image with nothing to cycle is not an
error; it animates to a single frame with no period, which is what every real file in
`testdata` does, since all of them were saved with cycling switched off.

Supported variants
------------------

Three IFF form types are recognized, each registered separately so that sniffing
cannot mistake another IFF file — AIFF, 8SVX, ANIM — for an image:

| Form type | Body chunk | Pixel layout | Written by |
|---|---|---|---|
| `ILBM` | `BODY` | Interleaved: each scanline holds one row of every bitplane | Amiga, Deluxe Paint |
| `PBM ` | `BODY` | Chunky: one byte per pixel | Deluxe Paint II and IIe for DOS |
| `ACBM` | `ABIT` | Contiguous: each bitplane covers the whole image | Amiga Basic and some AmigaOS tools |

Within those:

| Bitplanes | Viewport mode | Decodes to |
|---|---|---|
| 1 to 8 | — | `*image.Paletted`, using the `CMAP` palette, or a generated grayscale ramp when the file has no `CMAP` |
| 6 | HAM | `*image.RGBA` (HAM6: a 16-color base palette and two control bits) |
| 8 | HAM | `*image.RGBA` (HAM8: a 64-color base palette, two control bits and a 6-bit modify value) |
| 6 | Extra HalfBrite | `*image.Paletted`, with the 32 `CMAP` entries expanded to 64 |
| 24 | — | `*image.RGBA`, always fully opaque |
| 32 | — | `*image.NRGBA`, since the top eight bitplanes hold straight alpha |

Bodies are read uncompressed or ByteRun1 compressed. A bitmap with a mask plane
returns an `*image.NRGBA` whatever its depth, since a palette index cannot carry
transparency; a bitmap with a transparent color index stays `*image.Paletted`, with
that entry's alpha set to zero, as `image/gif` does. The index is ignored for HAM and deep
images.

The palette, the Amiga viewport mode, the hotspot, the resolution, the color-cycling
ranges, the text chunks and the `TINY` thumbnail are all available through
`DecodeFile`.

Not supported
-------------

- Atari ST vertical run-length compression (`BMHD` compression 2), reported as an
  `ilbm.UnsupportedError`.
- The `SHAM`, `CTBL` and `PCHG` per-scanline palettes. A file using them decodes with
  its base palette, which is right for most of the image and wrong for the scanlines
  that changed the palette.
- Cycling a HAM, deep or mask-plane image. Those decode straight to color and keep no
  palette indices for a rotation to move, so `cycle.New` reports `ErrNotPaletted`.
- Bitplane counts other than 1 to 8, 24 and 32.
- `RGB8` and `RGBN` (Turbo Silver) and `DEEP` (TVPaint). Those are different formats
  that merely share the IFF container.

Notes
-----

- The pixel aspect ratio is reported in `Header.XAspect` and `Header.YAspect` but is
  not corrected for, so a 320x200 image drawn for a 5:6 pixel mode decodes as 320x200
  square pixels. Scale it yourself if that matters.
- `Header.X` and `Header.Y` are the bitmap's position on the page and do not move the
  decoded image's bounds, which always start at the origin.
- The format name `image.Decode` reports for a chunky file is `"pbm"`, which is the
  form type the file itself carries. It is unrelated to netpbm's PBM.
- Which way a range cycles is documented in
  [`ilbm-format.md`](ilbm-format.md#color-cycling). Forward moves each color towards a higher palette entry.
- Files from the original Amiga chip set store 4-bit palette components in the high
  nibble of each byte. When every component in a `CMAP` has an empty low nibble, the
  nibble is repeated into the low one, so that an all-ones component reaches 255
  rather than 240. Other decoders read those bytes literally and render such files
  slightly dark.

License
-------

BSD 3-clause. See [LICENSE](LICENSE).
