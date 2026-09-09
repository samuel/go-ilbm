// Package ilbm decodes IFF interleaved bitmap images, the Amiga-era format usually
// carried in files named .lbm or .iff.
//
// Three IFF form types are recognized, and importing this package registers all
// three with the image package:
//
//   - ILBM, the interleaved form, whose scanlines hold one row of every bitplane
//   - PBM, Deluxe Paint for DOS's chunky form, with one byte per pixel
//   - ACBM, whose bitplanes each cover the whole image
//
// Within those, 1 to 8 bitplanes, Hold-And-Modify at 6 and 8 planes, Extra
// HalfBrite, and 24 and 32 bitplane deep images are supported, uncompressed or
// ByteRun1 compressed. Atari ST vertical run-length compression and the SHAM, CTBL
// and PCHG per-scanline palettes are not; a file using the first is reported as an
// UnsupportedError, and a file using the others decodes with its base palette.
//
// Format references:
//   - https://en.wikipedia.org/wiki/ILBM
//   - http://fileformats.archiveteam.org/wiki/ILBM
//   - http://wiki.amigaos.net/wiki/ILBM_IFF_Interleaved_Bitmap
//   - http://www.textfiles.com/programming/FORMATS/pix_fmt.txt
package ilbm

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"io"
)

// maxPixels bounds the pixel count the decoder will allocate for. ILBM dimensions
// are 16-bit, so a 20-byte BMHD can otherwise ask for 65535x65535 pixels, which is
// 4GB as indices and 17GB as RGBA. The ceiling is well past any real ILBM: it allows
// 4096x4096, where the largest the format was ever used for is a few hundred
// thousand pixels.
const maxPixels = 1 << 24

// A FormatError reports that the input is not a valid ILBM.
type FormatError string

func (e FormatError) Error() string {
	return "ilbm: invalid format: " + string(e)
}

// An UnsupportedError reports that the input uses a valid but unimplemented ILBM
// feature.
type UnsupportedError string

func (e UnsupportedError) Error() string {
	return "ilbm: unsupported variant: " + string(e)
}

// ImageWithHeader is a decoded ILBM image together with the chunk metadata that the
// image and color types have nowhere to keep. DecodeExtended returns one, and it
// embeds the same image Decode would return, so it can be used anywhere an
// image.Image is expected.
type ImageWithHeader struct {
	// Image is the decoded image itself, one of the types Decode documents.
	image.Image

	// FormType is the IFF form type: FormILBM, FormPBM or FormACBM.
	FormType string
	// Header is the BMHD chunk, which every file carries.
	Header BitMapHeader
	// ViewMode is the CAMG chunk, the Amiga viewport mode, and is 0 when the file
	// has no CAMG chunk. It is what identifies a HAM or Extra HalfBrite image.
	ViewMode ViewMode
	// Palette is the palette the image was decoded with: the CMAP chunk after any
	// 4-bit scaling and Extra HalfBrite expansion, or the generated grayscale ramp
	// for a file with no CMAP. It is nil for a deep image, which has no palette.
	Palette color.Palette
	// Thumbnail is the TINY chunk, the small preview Deluxe Paint stores alongside
	// the image. It is nil when the file has none, and also when the one it has
	// could not be decoded, since a broken preview is not worth failing over.
	Thumbnail image.Image
	// ColorRanges are the color-cycling ranges from the CRNG, CCRT and DRNG
	// chunks, in the order they appeared. Nothing here animates them.
	ColorRanges []ColorRange
	// Grab is the GRAB chunk, the image's hotspot, and is nil when absent.
	Grab *image.Point
	// DPI is the DPI chunk, the intended resolution in dots per inch, and is the
	// zero point when absent.
	DPI image.Point
	// Text holds the text chunks that were present, keyed by chunk ID: "NAME",
	// "ANNO", "AUTH", "(c) " and "TEXT". It is nil when the file had none.
	Text map[string]string
}

// pixelMode is how the decoder turns pixel values into colors, decided from the
// plane count and the viewport mode.
type pixelMode int

const (
	// modePaletted uses the pixel value as a palette index.
	modePaletted pixelMode = iota
	// modeHAM holds the previous pixel's color and modifies one component of it.
	modeHAM
	// modeDeep takes the color components from the bitplanes directly.
	modeDeep
)

type decoder struct {
	iff      *iffReader
	formType string

	hdr        BitMapHeader
	viewMode   ViewMode
	bounds     image.Rectangle
	palette    color.Palette
	colorModel color.Model

	mode      pixelMode
	masked    bool // The bitmap has a mask plane, so the result carries alpha
	indexBits uint // HAM index bits: 4 for HAM6, 6 for HAM8
	rowBytes  int

	// nrgba is the palette as concrete colors, for the masked paletted case where
	// the result is an *image.NRGBA rather than an *image.Paletted.
	nrgba []color.NRGBA
	// base is the HAM base palette as RGB triples.
	base [][3]byte

	// Metadata gathered while walking the chunks. cmap and tiny hold raw chunk
	// payloads, since neither can be turned into its final form until the header
	// is complete, and the thumbnail is only decoded if a caller asks for it.
	cmap        []byte
	tiny        []byte
	bodyID      string
	ranges      []ColorRange
	grab        *image.Point
	dpi         image.Point
	text        map[string]string
	haveBitMap  bool
	haveViewMod bool
}

func init() {
	// Bytes 4 to 7 of the signature are the FORM length, so they are wildcards.
	// Registering the form type as well as the FORM magic is what keeps this
	// decoder from being handed every IFF file in existence — AIFF, 8SVX and ANIM
	// all start with FORM too.
	image.RegisterFormat("ilbm", "FORM????ILBM", Decode, DecodeConfig)
	image.RegisterFormat("pbm", "FORM????PBM ", Decode, DecodeConfig)
	image.RegisterFormat("acbm", "FORM????ACBM", Decode, DecodeConfig)
}

// Decode reads an ILBM image from r and returns it as an image.Image. The concrete
// type depends on the variant the file uses, and is always one from the standard
// library's image package:
//
//   - 1 to 8 bitplanes: *image.Paletted, using the CMAP palette, or a generated
//     grayscale ramp for a file with no CMAP
//   - 6 or 8 bitplanes with the HAM viewport mode: *image.RGBA
//   - 6 bitplanes with the Extra HalfBrite viewport mode: *image.Paletted, with the
//     32 CMAP entries expanded to 64
//   - 24 bitplanes: *image.RGBA, always fully opaque
//   - 32 bitplanes: *image.NRGBA, since the top eight planes hold straight rather
//     than premultiplied alpha
//
// A bitmap with a mask plane returns an *image.NRGBA whatever its depth, since a
// palette index cannot carry transparency. A bitmap with a transparent color index
// stays *image.Paletted, with that palette entry made fully transparent, as
// image/gif does.
//
// Anything else is an UnsupportedError. Use DecodeExtended to also get the chunk
// metadata, such as the palette, the color-cycling ranges and the thumbnail.
func Decode(r io.Reader) (image.Image, error) {
	d, err := newDecoder(r)
	if err != nil {
		return nil, err
	}
	img, err := d.decode()
	if err != nil {
		return nil, err
	}
	return img, nil
}

// DecodeConfig returns the color model and dimensions of an ILBM image without
// decoding the entire image.
//
// The reported ColorModel is the color.Palette Decode will use for the paletted
// variants — the same slice, so the two cannot disagree — and color.RGBAModel or
// color.NRGBAModel for the rest.
func DecodeConfig(r io.Reader) (image.Config, error) {
	d, err := newDecoder(r)
	if err != nil {
		return image.Config{}, err
	}
	return image.Config{
		ColorModel: d.colorModel,
		Width:      d.bounds.Dx(),
		Height:     d.bounds.Dy(),
	}, nil
}

// DecodeExtended is Decode plus the chunk metadata that no image type can carry. The
// returned *ImageWithHeader embeds the same image Decode would return.
func DecodeExtended(r io.Reader) (*ImageWithHeader, error) {
	d, err := newDecoder(r)
	if err != nil {
		return nil, err
	}
	img, err := d.decode()
	if err != nil {
		return nil, err
	}
	return &ImageWithHeader{
		Image:       img,
		FormType:    d.formType,
		Header:      d.hdr,
		ViewMode:    d.viewMode,
		Palette:     d.palette,
		Thumbnail:   d.decodeThumbnail(),
		ColorRanges: d.ranges,
		Grab:        d.grab,
		DPI:         d.dpi,
		Text:        d.text,
	}, nil
}

// newDecoder reads the chunks up to the body chunk, which is everything that
// describes the image, and stops there without touching pixel data. Everything a
// malformed file could get wrong about its dimensions or depth is rejected here, so
// DecodeConfig never describes a file Decode would refuse and no untrusted value
// ever reaches an allocation.
func newDecoder(r io.Reader) (*decoder, error) {
	ir, formType, err := newIFFReader(r)
	if err != nil {
		return nil, err
	}
	switch formType {
	case FormILBM, FormPBM, FormACBM:
	default:
		return nil, FormatError("not an ILBM, PBM or ACBM FORM")
	}
	d := &decoder{iff: ir, formType: formType}
	if err := d.readHeader(); err != nil {
		return nil, err
	}
	return d, nil
}

func (d *decoder) readHeader() error {
	for {
		ok, err := d.iff.next()
		if err != nil {
			return err
		}
		if !ok {
			return FormatError("no body chunk")
		}
		if d.iff.id == idBODY || d.iff.id == idABIT {
			d.bodyID = d.iff.id
			break
		}
		if err := d.readMetadataChunk(); err != nil {
			return err
		}
	}
	if !d.haveBitMap {
		return FormatError("body chunk before BMHD")
	}
	return d.configure()
}

// readMetadataChunk reads whichever chunk the reader is positioned on, ignoring the
// ones this package has no use for.
func (d *decoder) readMetadataChunk() error {
	switch d.iff.id {
	case idBMHD:
		b, err := d.iff.payload()
		if err != nil {
			return err
		}
		if d.hdr, err = parseBitMapHeader(b); err != nil {
			return err
		}
		d.haveBitMap = true
	case idCMAP:
		b, err := d.iff.payload()
		if err != nil {
			return err
		}
		d.cmap = b
	case idCAMG:
		b, err := d.iff.payload()
		if err != nil {
			return err
		}
		if len(b) >= 4 {
			d.viewMode = ViewMode(binary.BigEndian.Uint32(b[0:4]))
			d.haveViewMod = true
		}
	case idTINY:
		b, err := d.iff.payload()
		if err != nil {
			return err
		}
		d.tiny = b
	case idGRAB:
		b, err := d.iff.payload()
		if err != nil {
			return err
		}
		if len(b) >= 4 {
			d.grab = &image.Point{X: int(signed16(b[0:2])), Y: int(signed16(b[2:4]))}
		}
	case idDPI:
		b, err := d.iff.payload()
		if err != nil {
			return err
		}
		if len(b) >= 4 {
			d.dpi = image.Point{
				X: int(binary.BigEndian.Uint16(b[0:2])),
				Y: int(binary.BigEndian.Uint16(b[2:4])),
			}
		}
	case idCRNG, idCCRT, idDRNG:
		return d.readColorRange()
	case idNAME, idANNO, idAUTH, idCOPY, idTEXT:
		b, err := d.iff.payload()
		if err != nil {
			return err
		}
		if d.text == nil {
			d.text = make(map[string]string)
		}
		// Some writers terminate these; the trailing NUL is not part of the text.
		d.text[d.iff.id] = string(bytes.TrimRight(b, "\x00"))
	}
	// Anything else, DPPS included, is skipped by the next call to iff.next.
	return nil
}

func (d *decoder) readColorRange() error {
	b, err := d.iff.payload()
	if err != nil {
		return err
	}
	var (
		cr ColorRange
		ok bool
	)
	switch d.iff.id {
	case idCRNG:
		cr, ok = parseCRNG(b)
	case idCCRT:
		cr, ok = parseCCRT(b)
	case idDRNG:
		cr, ok = parseDRNG(b)
	}
	if ok {
		d.ranges = append(d.ranges, cr)
	}
	return nil
}

// configure validates the header and works out the pixel mode, palette, color model
// and scanline size the body will be read with.
func (d *decoder) configure() error {
	w, h := int(d.hdr.Width), int(d.hdr.Height)
	if w == 0 || h == 0 {
		return FormatError(fmt.Sprintf("invalid image dimensions %dx%d", w, h))
	}
	// Computed in 64-bit so the product cannot wrap on a 32-bit build.
	if int64(w)*int64(h) > maxPixels {
		return FormatError(fmt.Sprintf("image too large %dx%d", w, h))
	}
	switch d.hdr.Compression {
	case CompressionNone, CompressionByteRun1:
	case CompressionVerticalRLE:
		return UnsupportedError("vertical run-length compression")
	default:
		return FormatError(fmt.Sprintf("unknown compression %d", d.hdr.Compression))
	}
	if d.hdr.Masking > MaskLasso {
		return FormatError(fmt.Sprintf("unknown masking %d", d.hdr.Masking))
	}
	d.masked = d.hdr.Masking == MaskHasMask

	planes := int(d.hdr.NPlanes)
	switch {
	case planes == 0:
		return FormatError("no bitplanes")
	case planes <= 8:
	case planes == 24 || planes == 32:
		d.mode = modeDeep
	default:
		return UnsupportedError(fmt.Sprintf("%d bitplanes", planes))
	}

	if d.formType == FormPBM {
		// A chunky bitmap is one byte per pixel by definition, and no writer
		// produced a chunky mask plane to guess the layout of.
		if planes != 8 {
			return FormatError(fmt.Sprintf("PBM with %d bitplanes", planes))
		}
		if d.masked {
			return UnsupportedError("PBM with a mask plane")
		}
		d.rowBytes = chunkyRowBytes(w)
	} else {
		d.rowBytes = planeRowBytes(w)
	}

	// The viewport mode only reinterprets pixel values at the depths the Amiga
	// hardware supported it at. Files carrying a HAM or Extra HalfBrite bit at any
	// other depth have a bogus CAMG chunk, and are read as ordinary bitmaps.
	switch {
	case d.viewMode.HAM() && (planes == 6 || planes == 8):
		d.mode = modeHAM
		d.indexBits = ham6IndexBits
		if planes == 8 {
			d.indexBits = ham8IndexBits
		}
	case d.viewMode.ExtraHalfBrite() && planes == 6:
		d.palette = halfBritePalette(d.cmapPalette())
	}

	d.bounds = image.Rect(0, 0, w, h)
	if d.palette == nil {
		d.palette = d.cmapPalette()
	}
	d.finishPalette()
	d.colorModel = d.model()
	return nil
}

// cmapPalette builds the palette from the CMAP chunk, or generates one when the file
// has none.
func (d *decoder) cmapPalette() color.Palette {
	if len(d.cmap) < 3 {
		return d.generatedPalette()
	}
	n := len(d.cmap) / 3
	b := d.cmap[:n*3]
	// Files from the original chip set store 4-bit components in the high nibble
	// of each byte. Repeating the nibble into the low one is what makes an
	// all-ones component reach 0xff instead of 0xf0. A palette whose components
	// genuinely are all multiples of 16 is unchanged in appearance either way,
	// bar the topmost step.
	scale := isFourBitCMAP(b)
	pal := make(color.Palette, n)
	for i := range n {
		r, g, bl := b[i*3], b[i*3+1], b[i*3+2]
		if scale {
			r, g, bl = r|r>>4, g|g>>4, bl|bl>>4
		}
		pal[i] = color.NRGBA{R: r, G: g, B: bl, A: 0xff}
	}
	return pal
}

// isFourBitCMAP reports whether every component in a CMAP chunk has an empty low
// nibble, which is how the original chip set's 4-bit palette was stored.
func isFourBitCMAP(b []byte) bool {
	var nonZero bool
	for _, v := range b {
		if v&0x0f != 0 {
			return false
		}
		if v != 0 {
			nonZero = true
		}
	}
	return nonZero
}

// generatedPalette is the palette for a file with no CMAP chunk: an even grayscale
// ramp, which for a single bitplane is black and white.
func (d *decoder) generatedPalette() color.Palette {
	if d.mode == modeDeep {
		return nil
	}
	n := 1 << d.hdr.NPlanes
	pal := make(color.Palette, n)
	for i := range n {
		//nolint:gosec // G115: i is below n, which is at most 256 here.
		v := byte(i * 0xff / (n - 1))
		pal[i] = color.NRGBA{R: v, G: v, B: v, A: 0xff}
	}
	return pal
}

// finishPalette pads the palette out to every value the bitplanes can hold, applies
// the transparent color index, and precomputes the lookup tables the row writers
// need.
func (d *decoder) finishPalette() {
	if d.mode == modeDeep {
		d.palette = nil
		return
	}
	if n := 1 << d.hdr.NPlanes; len(d.palette) < n {
		// A pixel value can index any entry the planes can encode, so the
		// palette has to cover all of them.
		pal := make(color.Palette, n)
		copy(pal, d.palette)
		for i := len(d.palette); i < n; i++ {
			pal[i] = color.NRGBA{A: 0xff}
		}
		d.palette = pal
	}
	if d.mode == modePaletted && d.hdr.Masking == MaskHasTransparentColor {
		// The entry keeps its color and loses only its alpha, so a caller that
		// wants the index's nominal color can still see it.
		if i := int(d.hdr.TransparentColor); i < len(d.palette) {
			c := toNRGBA(d.palette[i])
			c.A = 0
			d.palette[i] = c
		}
	}
	switch {
	case d.mode == modeHAM:
		d.base = make([][3]byte, 1<<d.indexBits)
		for i := range d.base {
			c := toNRGBA(d.palette[i])
			d.base[i] = [3]byte{c.R, c.G, c.B}
		}
	case d.masked:
		d.nrgba = make([]color.NRGBA, len(d.palette))
		for i, c := range d.palette {
			d.nrgba[i] = toNRGBA(c)
		}
	}
}

// model is the color model for the image the decoder will build.
func (d *decoder) model() color.Model {
	switch {
	case d.masked || (d.mode == modeDeep && d.hdr.NPlanes == 32):
		return color.NRGBAModel
	case d.mode == modePaletted:
		return d.palette
	default:
		return color.RGBAModel
	}
}

// newImage allocates the destination image, and returns the pixel buffer and stride
// the row writers fill.
func (d *decoder) newImage() (image.Image, []byte, int) {
	if d.mode == modePaletted && !d.masked {
		img := image.NewPaletted(d.bounds, d.palette)
		return img, img.Pix, img.Stride
	}
	w, h := d.bounds.Dx(), d.bounds.Dy()
	stride := 4 * w
	pix := make([]byte, stride*h)
	if d.colorModel == color.NRGBAModel {
		// A mask plane and a 32nd bitplane both hold straight alpha, which is
		// what image.NRGBA stores. Putting those bytes in an image.RGBA would
		// break that type's premultiplied invariant, since a component above
		// the alpha is not representable there.
		return &image.NRGBA{Pix: pix, Stride: stride, Rect: d.bounds}, pix, stride
	}
	// Everything else is fully opaque, where premultiplied and straight alpha
	// coincide, so the more widely handled image.RGBA is used.
	return &image.RGBA{Pix: pix, Stride: stride, Rect: d.bounds}, pix, stride
}

// writeRow turns one row of deinterleaved pixel values into destination pixels.
func (d *decoder) writeRow(pix []byte, stride, y int, row []uint32, mask []byte) {
	o := y * stride
	switch {
	case d.mode == modeHAM:
		hamRow(pix[o:o+stride], row, d.base, d.indexBits, mask)
	case d.mode == modeDeep:
		for x, v := range row {
			p := o + x*4
			//nolint:gosec // G115: each conversion takes one byte out of the value.
			pix[p], pix[p+1], pix[p+2], pix[p+3] = byte(v), byte(v>>8), byte(v>>16), 0xff
			if d.hdr.NPlanes == 32 {
				pix[p+3] = byte(v >> 24)
			}
			if mask != nil && mask[x] == 0 {
				pix[p+3] = 0
			}
		}
	case d.masked:
		for x, v := range row {
			// The palette covers every value the bitplanes can hold, so this
			// only guards against a CMAP longer than that being indexed past.
			var c color.NRGBA
			if int(v) < len(d.nrgba) {
				c = d.nrgba[v]
			}
			p := o + x*4
			pix[p], pix[p+1], pix[p+2] = c.R, c.G, c.B
			pix[p+3] = mask[x]
		}
	default:
		for x, v := range row {
			// The palette covers every value the bitplanes can hold, so the
			// value always fits the index byte.
			//nolint:gosec // G115: at most eight bitplanes reach this path.
			pix[o+x] = byte(v)
		}
	}
}

// pixelReader returns the reader the pixel data comes from, wrapping r in the
// decompressor when the header says the body is compressed.
func (d *decoder) pixelReader(r io.Reader) io.Reader {
	br := bufio.NewReader(r)
	if d.hdr.Compression == CompressionByteRun1 {
		return newByteRunReader(br)
	}
	return br
}

// readBody fills the destination from the body chunk the reader is positioned on.
func (d *decoder) readBody(src io.Reader, pix []byte, stride int) error {
	switch d.formType {
	case FormPBM:
		return d.readChunky(src, pix, stride)
	case FormACBM:
		return d.readContiguous(src, pix, stride)
	default:
		return d.readInterleaved(src, pix, stride)
	}
}

func (d *decoder) decode() (image.Image, error) {
	img, pix, stride := d.newImage()
	if err := d.readBody(d.pixelReader(d.iff), pix, stride); err != nil {
		return nil, err
	}
	// Chunks after the body carry no pixel data of their own but do carry the
	// thumbnail in some writers' output, so the walk continues to the end.
	for {
		ok, err := d.iff.next()
		if err != nil {
			return nil, err
		}
		if !ok {
			return img, nil
		}
		if d.iff.id == idCMAP {
			// A palette after the pixels is not something any writer produces,
			// but patching it in place keeps the image and the color model
			// DecodeConfig already reported in agreement.
			if err := d.repalette(); err != nil {
				return nil, err
			}
			continue
		}
		if err := d.readMetadataChunk(); err != nil {
			return nil, err
		}
	}
}

// repalette applies a CMAP chunk that followed the body, overwriting the entries of
// the palette slice the image already shares.
func (d *decoder) repalette() error {
	b, err := d.iff.payload()
	if err != nil {
		return err
	}
	d.cmap = b
	copy(d.palette, d.cmapPalette())
	return nil
}

// decodeThumbnail decodes the TINY chunk, the preview Deluxe Paint stores with the
// image in the same encoding as the body. It returns nil when there is none, and
// also when the one there is cannot be decoded: a broken preview is not a reason to
// fail a file whose image decoded cleanly.
func (d *decoder) decodeThumbnail() image.Image {
	if len(d.tiny) < 4 {
		return nil
	}
	w := binary.BigEndian.Uint16(d.tiny[0:2])
	h := binary.BigEndian.Uint16(d.tiny[2:4])
	// A preview larger than the image it previews is nonsense, and bounding it
	// that way keeps a four byte chunk header from sizing an allocation.
	if w == 0 || h == 0 || int64(w)*int64(h) > int64(d.hdr.Width)*int64(d.hdr.Height) {
		return nil
	}
	td := *d
	td.hdr.Width, td.hdr.Height = w, h
	td.bounds = image.Rect(0, 0, int(w), int(h))
	if d.formType == FormPBM {
		td.rowBytes = chunkyRowBytes(int(w))
	} else {
		td.rowBytes = planeRowBytes(int(w))
	}
	img, pix, stride := td.newImage()
	if err := td.readBody(td.pixelReader(bytes.NewReader(d.tiny[4:])), pix, stride); err != nil {
		return nil
	}
	return img
}
