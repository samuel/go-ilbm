package ilbm

import (
	"encoding/binary"
	"fmt"
	"strings"
	"time"
)

// Form types this package decodes. The form type is the four bytes following the
// FORM length, and it selects the pixel layout: ILBM interleaves the bitplanes
// scanline by scanline, PBM stores one chunky byte per pixel, and ACBM stores each
// bitplane contiguously for the whole image.
const (
	FormILBM = "ILBM"
	FormPBM  = "PBM "
	FormACBM = "ACBM"
)

// Chunk IDs.
const (
	idFORM = "FORM"
	idBMHD = "BMHD"
	idBODY = "BODY"
	idABIT = "ABIT"
	idCMAP = "CMAP"
	idCAMG = "CAMG"
	idGRAB = "GRAB"
	idDPI  = "DPI "
	idCRNG = "CRNG"
	idCCRT = "CCRT"
	idDRNG = "DRNG"
	idTINY = "TINY"

	idNAME = "NAME"
	idANNO = "ANNO"
	idAUTH = "AUTH"
	idCOPY = "(c) "
	idTEXT = "TEXT"
)

// bmhdLen is the size of a BMHD chunk. The chunk is fixed length, so a shorter one
// is malformed and a longer one has trailing bytes no writer is known to produce.
const bmhdLen = 20

// Masking is how a bitmap marks the pixels that are not part of the image, from the
// masking byte of the BMHD chunk.
type Masking uint8

// Masking modes.
const (
	// MaskNone means every pixel is opaque.
	MaskNone Masking = 0
	// MaskHasMask means one extra bitplane per scanline holds a transparency bit
	// per pixel. Decode returns an *image.NRGBA for these.
	MaskHasMask Masking = 1
	// MaskHasTransparentColor means pixels equal to BitMapHeader.TransparentColor
	// are transparent.
	MaskHasTransparentColor Masking = 2
	// MaskLasso means the mask is a lasso outline the reader is expected to
	// compute. The spec tells readers with nothing better to do to treat it as
	// MaskNone, which is what this package does.
	MaskLasso Masking = 3
)

func (m Masking) String() string {
	switch m {
	case MaskNone:
		return "none"
	case MaskHasMask:
		return "mask plane"
	case MaskHasTransparentColor:
		return "transparent color"
	case MaskLasso:
		return "lasso"
	}
	return fmt.Sprintf("Masking(%d)", uint8(m))
}

// Compression is how the body chunk is compressed, from the compression byte of the
// BMHD chunk.
type Compression uint8

// Compression schemes.
const (
	// CompressionNone means the body holds raw scanlines.
	CompressionNone Compression = 0
	// CompressionByteRun1 is the run-length scheme also known as PackBits.
	CompressionByteRun1 Compression = 1
	// CompressionVerticalRLE is an Atari ST extension this package does not
	// implement; it is reported as an UnsupportedError.
	CompressionVerticalRLE Compression = 2
)

func (c Compression) String() string {
	switch c {
	case CompressionNone:
		return "none"
	case CompressionByteRun1:
		return "ByteRun1"
	case CompressionVerticalRLE:
		return "vertical RLE"
	}
	return fmt.Sprintf("Compression(%d)", uint8(c))
}

// BitMapHeader is the BMHD chunk: the dimensions, depth and encoding of the bitmap.
// Every file must carry one, and it must precede the body chunk.
type BitMapHeader struct {
	Width, Height uint16 // Bitmap dimensions in pixels
	X, Y          int16  // Position of the bitmap on the page
	NPlanes       uint8  // Number of bitplanes, so the depth in bits per pixel
	Masking       Masking
	Compression   Compression
	// TransparentColor is the palette index that is transparent when Masking is
	// MaskHasTransparentColor. It is meaningless otherwise, though writers still
	// fill it in, and it is not applied to HAM or deep images.
	TransparentColor uint16
	// XAspect and YAspect are the pixel aspect ratio, 5:6 for a 320x200 DOS mode
	// and 1:1 for a square-pixel one. Nothing in this package corrects for it.
	XAspect, YAspect uint8
	// PageWidth and PageHeight are the dimensions of the screen the image was
	// drawn for, which may be larger than the image itself.
	PageWidth, PageHeight int16
}

// signed16 reads a big-endian 16-bit IFF field that holds a signed value.
func signed16(b []byte) int16 {
	//nolint:gosec // G115: reinterpreting the field's bit pattern is the point.
	return int16(binary.BigEndian.Uint16(b))
}

// signed32 reads a big-endian 32-bit IFF field that holds a signed value.
func signed32(b []byte) int32 {
	//nolint:gosec // G115: reinterpreting the field's bit pattern is the point.
	return int32(binary.BigEndian.Uint32(b))
}

// parseBitMapHeader decodes a BMHD chunk payload.
func parseBitMapHeader(b []byte) (BitMapHeader, error) {
	if len(b) < bmhdLen {
		return BitMapHeader{}, FormatError("short BMHD chunk")
	}
	return BitMapHeader{
		Width:            binary.BigEndian.Uint16(b[0:2]),
		Height:           binary.BigEndian.Uint16(b[2:4]),
		X:                signed16(b[4:6]),
		Y:                signed16(b[6:8]),
		NPlanes:          b[8],
		Masking:          Masking(b[9]),
		Compression:      Compression(b[10]),
		TransparentColor: binary.BigEndian.Uint16(b[12:14]),
		XAspect:          b[14],
		YAspect:          b[15],
		PageWidth:        signed16(b[16:18]),
		PageHeight:       signed16(b[18:20]),
	}, nil
}

// ViewMode is the Amiga viewport mode from the CAMG chunk. It is the only thing that
// distinguishes a HAM or Extra-HalfBrite image from an ordinary paletted one of the
// same depth, so a file without a CAMG chunk is always read as ordinary.
type ViewMode uint32

// Viewport mode bits. Only the two that change how pixels are interpreted are acted
// on; the rest describe the display the image was drawn for.
const (
	ModeLace           ViewMode = 0x0004 // Interlaced
	ModeSuperHires     ViewMode = 0x0020 // Super-hires, 1280 pixels wide
	ModeExtraHalfBrite ViewMode = 0x0080 // Extra HalfBrite: the top plane halves brightness
	ModeHAM            ViewMode = 0x0800 // Hold-And-Modify
	ModeHires          ViewMode = 0x8000 // Hires, 640 pixels wide
)

// String lists the named bits joined by "|", followed by any others in hexadecimal.
func (m ViewMode) String() string {
	if m == 0 {
		return "0"
	}
	var parts []string
	for _, b := range []struct {
		bit  ViewMode
		name string
	}{
		{ModeLace, "Lace"},
		{ModeSuperHires, "SuperHires"},
		{ModeExtraHalfBrite, "ExtraHalfBrite"},
		{ModeHAM, "HAM"},
		{ModeHires, "Hires"},
	} {
		if m&b.bit != 0 {
			parts = append(parts, b.name)
			m &^= b.bit
		}
	}
	if m != 0 {
		parts = append(parts, fmt.Sprintf("%#x", uint32(m)))
	}
	return strings.Join(parts, "|")
}

// HAM reports whether the mode selects Hold-And-Modify.
func (m ViewMode) HAM() bool {
	return m&ModeHAM != 0
}

// ExtraHalfBrite reports whether the mode selects Extra HalfBrite.
func (m ViewMode) ExtraHalfBrite() bool {
	return m&ModeExtraHalfBrite != 0
}

// RangeKind is the chunk type a ColorRange came from.
type RangeKind uint8

// Range kinds. The zero value is not a valid kind.
const (
	RangeCRNG RangeKind = iota + 1 // Deluxe Paint
	RangeCCRT                      // Graphicraft
	RangeDRNG                      // Deluxe Paint IV
)

func (k RangeKind) String() string {
	switch k {
	case RangeCRNG:
		return idCRNG
	case RangeCCRT:
		return idCCRT
	case RangeDRNG:
		return idDRNG
	}
	return fmt.Sprintf("RangeKind(%d)", uint8(k))
}

// ColorRange is one range of palette entries an art program cycled, from a CRNG,
// CCRT or DRNG chunk. Nothing in this package animates them; the cycle package does.
type ColorRange struct {
	// Kind is the chunk the range came from. It says which of Rate and Interval
	// carries the timing, and whether the cell records below are meaningful.
	Kind      RangeKind
	Low, High uint8 // First and last palette index in the range
	// Rate is the CRNG and DRNG cycling rate, where 16384 is one step per frame
	// and 0 is stopped. It is 0 for a range from a CCRT chunk.
	Rate uint16
	// Interval is the CCRT delay between steps. It is 0 for a range from a CRNG or
	// DRNG chunk.
	Interval time.Duration
	// Active reports whether the range was cycling when the file was written. For
	// CCRT it means the direction was not 0. A CRNG with a rate of 36 is not active
	// whatever its flags say.
	Active bool
	// Reverse reports whether the range cycled towards lower indices. DRNG has no
	// direction bit, so it is always false there.
	Reverse bool
	// TrueColors and Registers are the DRNG cell records, and are empty for the
	// other two chunks. A DRNG range is a ring of cells from Low to High rather
	// than a ring of palette entries: TrueColors seeds a cell with a literal color,
	// Registers binds a cell to the palette entry that cell drives, and a step
	// moves the cell contents around the ring. A DRNG carrying neither is an
	// ordinary Low to High rotation.
	TrueColors []DRNGColor
	Registers  []DRNGIndex
}

// DRNGColor seeds one DRNG cell with a literal color rather than a palette entry.
type DRNGColor struct{ Cell, R, G, B uint8 }

// DRNGIndex binds one DRNG cell to the palette entry that cell drives.
type DRNGIndex struct{ Cell, Index uint8 }

// Cycle range flag bits, shared by CRNG and DRNG.
const (
	rngActive  = 1 // The range was cycling when the file was written
	rngReverse = 2 // CRNG only: cycle towards lower indices
)

// rateInactive is the CRNG rate that marks a range as not cycling. The ILBM
// specification notes that one paint program always sets the active flag and uses this
// rate instead.
const rateInactive = 36

// parseCRNG decodes a CRNG chunk: two padding bytes, the rate, the flags, then the
// low and high index. Deluxe Paint writes one per cycle range, active or not.
func parseCRNG(b []byte) (ColorRange, bool) {
	if len(b) < 8 {
		return ColorRange{}, false
	}
	rate := binary.BigEndian.Uint16(b[2:4])
	flags := binary.BigEndian.Uint16(b[4:6])
	return ColorRange{
		Kind:    RangeCRNG,
		Low:     b[6],
		High:    b[7],
		Rate:    rate,
		Active:  flags&rngActive != 0 && rate != rateInactive,
		Reverse: flags&rngReverse != 0,
	}, true
}

// parseCCRT decodes a CCRT chunk, Graphicraft's equivalent of CRNG: a direction of
// -1, 0 or 1, the low and high index, then a delay as seconds plus microseconds.
func parseCCRT(b []byte) (ColorRange, bool) {
	if len(b) < 14 {
		return ColorRange{}, false
	}
	direction := signed16(b[0:2])
	secs := int64(signed32(b[4:8]))
	usecs := int64(signed32(b[8:12]))
	return ColorRange{
		Kind:     RangeCCRT,
		Low:      b[2],
		High:     b[3],
		Interval: time.Duration(secs)*time.Second + time.Duration(usecs)*time.Microsecond,
		Active:   direction != 0,
		Reverse:  direction < 0,
	}, true
}

// parseDRNG decodes a DRNG chunk, Deluxe Paint IV's enhanced cycle range: the low and
// high cell, the rate, the flags, counts of the two record kinds, then that many
// DColor and DIndex records. The chunk has no direction flag, so a DRNG range never
// cycles in reverse.
//
// The record counts are only trusted once the bytes they describe are present, which
// is both the correctness check and the allocation guard: the two slices together
// cannot exceed 255 cells of each kind. A chunk whose counts overrun its payload is
// rejected whole, since half a ring animates worse than none.
func parseDRNG(b []byte) (ColorRange, bool) {
	if len(b) < 8 {
		return ColorRange{}, false
	}
	nTrue, nRegs := int(b[6]), int(b[7])
	if len(b) < 8+4*nTrue+2*nRegs {
		return ColorRange{}, false
	}
	cr := ColorRange{
		Kind:   RangeDRNG,
		Low:    b[0],
		High:   b[1],
		Rate:   binary.BigEndian.Uint16(b[2:4]),
		Active: binary.BigEndian.Uint16(b[4:6])&rngActive != 0,
	}
	o := 8
	if nTrue > 0 {
		cr.TrueColors = make([]DRNGColor, nTrue)
		for i := range cr.TrueColors {
			cr.TrueColors[i] = DRNGColor{Cell: b[o], R: b[o+1], G: b[o+2], B: b[o+3]}
			o += 4
		}
	}
	if nRegs > 0 {
		cr.Registers = make([]DRNGIndex, nRegs)
		for i := range cr.Registers {
			cr.Registers[i] = DRNGIndex{Cell: b[o], Index: b[o+1]}
			o += 2
		}
	}
	return cr, true
}
