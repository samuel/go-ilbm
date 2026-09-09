package ilbm

import (
	"bytes"
	"encoding/binary"
	"image"
	"reflect"
	"testing"
	"time"
)

// TestErrorMessages pins the error text, which carries the package prefix callers see
// in logs, and the distinction between the two kinds.
func TestErrorMessages(t *testing.T) {
	if got, want := FormatError("no bitplanes").Error(), "ilbm: invalid format: no bitplanes"; got != want {
		t.Errorf("FormatError.Error() = %q, want %q", got, want)
	}
	if got, want := UnsupportedError("9 bitplanes").Error(), "ilbm: unsupported variant: 9 bitplanes"; got != want {
		t.Errorf("UnsupportedError.Error() = %q, want %q", got, want)
	}
}

func TestParseCRNG(t *testing.T) {
	for _, tc := range []struct {
		name    string
		payload []byte
		want    ColorRange
		wantOK  bool
	}{
		{
			name: "an active range",
			// Two pad bytes, rate 16384, flags 1, then low and high.
			payload: []byte{0, 0, 0x40, 0x00, 0, 1, 16, 31},
			want:    ColorRange{Low: 16, High: 31, Rate: 16384, Active: true},
			wantOK:  true,
		},
		{
			name:    "a stopped range, which is what the fixtures carry",
			payload: []byte{0, 0, 0, 0, 0, 0, 32, 47},
			want:    ColorRange{Low: 32, High: 47},
			wantOK:  true,
		},
		{
			name:    "too short to parse",
			payload: []byte{0, 0, 0},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := parseCRNG(tc.payload)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if ok && !reflect.DeepEqual(got, tc.want) {
				t.Errorf("range = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestParseCCRT(t *testing.T) {
	// Direction, low, high, then a delay as seconds plus microseconds. A negative
	// direction cycles towards lower indices; zero means stopped.
	payload := func(direction int16, low, high byte, secs, usecs int32) []byte {
		b := make([]byte, 14)
		//nolint:gosec // G115: writing the signed fields' bit patterns, as IFF does.
		binary.BigEndian.PutUint16(b[0:2], uint16(direction))
		b[2], b[3] = low, high
		//nolint:gosec // G115: writing the signed fields' bit patterns, as IFF does.
		binary.BigEndian.PutUint32(b[4:8], uint32(secs))
		//nolint:gosec // G115: writing the signed fields' bit patterns, as IFF does.
		binary.BigEndian.PutUint32(b[8:12], uint32(usecs))
		return b
	}
	for _, tc := range []struct {
		name    string
		payload []byte
		want    ColorRange
		wantOK  bool
	}{
		{
			name:    "cycling forwards",
			payload: payload(1, 4, 9, 0, 250000),
			want: ColorRange{
				Low: 4, High: 9, Interval: 250 * time.Millisecond, Active: true,
			},
			wantOK: true,
		},
		{
			name:    "cycling backwards",
			payload: payload(-1, 4, 9, 2, 0),
			want: ColorRange{
				Low: 4, High: 9, Interval: 2 * time.Second, Active: true, Reverse: true,
			},
			wantOK: true,
		},
		{
			name:    "stopped",
			payload: payload(0, 0, 15, 1, 500000),
			want: ColorRange{
				Low: 0, High: 15, Interval: 1500 * time.Millisecond,
			},
			wantOK: true,
		},
		{
			name:    "too short to parse",
			payload: make([]byte, 13),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := parseCCRT(tc.payload)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if ok && !reflect.DeepEqual(got, tc.want) {
				t.Errorf("range = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestParseDRNG(t *testing.T) {
	// Low, high, rate, flags, then counts of the variable-length records that
	// follow, which describe true-color cells this package does not animate.
	got, ok := parseDRNG([]byte{8, 24, 0x40, 0x00, 0, 1, 2, 3})
	if !ok {
		t.Fatal("parseDRNG rejected a valid chunk")
	}
	want := ColorRange{Low: 8, High: 24, Rate: 16384, Active: true}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("range = %+v, want %+v", got, want)
	}
	if _, ok := parseDRNG([]byte{8, 24, 0}); ok {
		t.Error("parseDRNG accepted a chunk too short to parse")
	}
}

// TestColorRangesFromFile pins that the ranges reach the caller in file order with
// their fields intact, across all three chunk types at once.
func TestColorRangesFromFile(t *testing.T) {
	t.Parallel()
	ti := &testImage{
		form: FormILBM, planes: 4, compress: CompressionNone, w: 8, h: 2,
		palette: colorRamp(16), values: rampValues(8, 2, 16),
	}
	ti.extra = []struct {
		id      string
		payload []byte
	}{
		{idCRNG, []byte{0, 0, 0x40, 0x00, 0, 1, 16, 31}},
		{idCCRT, []byte{0xff, 0xff, 4, 9, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0}},
		{idDRNG, []byte{8, 24, 0, 0, 0, 0, 0, 0}},
	}
	x, err := DecodeExtended(bytes.NewReader(ti.build()))
	if err != nil {
		t.Fatalf("DecodeExtended: %v", err)
	}
	want := []ColorRange{
		{Low: 16, High: 31, Rate: 16384, Active: true},
		{Low: 4, High: 9, Interval: 2 * time.Second, Active: true, Reverse: true},
		{Low: 8, High: 24},
	}
	if !reflect.DeepEqual(x.ColorRanges, want) {
		t.Errorf("ColorRanges = %+v, want %+v", x.ColorRanges, want)
	}
}

// TestMetadataChunks pins the rest of the descriptive chunks, including the trailing
// NUL some writers leave on the text ones.
func TestMetadataChunks(t *testing.T) {
	t.Parallel()
	ti := &testImage{
		form: FormILBM, planes: 4, compress: CompressionNone, w: 8, h: 2,
		palette: colorRamp(16), values: rampValues(8, 2, 16),
		viewMode: ModeHires | ModeLace,
	}
	ti.extra = []struct {
		id      string
		payload []byte
	}{
		{idGRAB, []byte{0xff, 0xfe, 0x00, 0x03}},
		{idDPI, []byte{0, 72, 0, 96}},
		{idNAME, []byte("a title\x00")},
		{idANNO, []byte("made with something")},
		{idCOPY, []byte("(c) nobody")},
	}
	x, err := DecodeExtended(bytes.NewReader(ti.build()))
	if err != nil {
		t.Fatalf("DecodeExtended: %v", err)
	}
	if x.ViewMode != ModeHires|ModeLace {
		t.Errorf("ViewMode = %#x, want %#x", uint32(x.ViewMode), uint32(ModeHires|ModeLace))
	}
	if x.ViewMode.HAM() || x.ViewMode.ExtraHalfBrite() {
		t.Error("hires and interlace must not read as HAM or Extra HalfBrite")
	}
	if x.Grab == nil || x.Grab.X != -2 || x.Grab.Y != 3 {
		t.Errorf("Grab = %v, want (-2,3)", x.Grab)
	}
	if x.DPI.X != 72 || x.DPI.Y != 96 {
		t.Errorf("DPI = %v, want (72,96)", x.DPI)
	}
	for id, want := range map[string]string{
		idNAME: "a title",
		idANNO: "made with something",
		idCOPY: "(c) nobody",
	} {
		if got := x.Text[id]; got != want {
			t.Errorf("Text[%q] = %q, want %q", id, got, want)
		}
	}
	if _, ok := x.Text[idAUTH]; ok {
		t.Error("Text holds an entry for a chunk the file did not carry")
	}
}

// TestPaletteAfterBody covers a CMAP that follows the pixel data. No writer produces
// one, but patching the palette in place is what keeps the image and the color model
// DecodeConfig already reported from disagreeing.
func TestPaletteAfterBody(t *testing.T) {
	t.Parallel()
	ti := &testImage{
		form: FormILBM, planes: 2, compress: CompressionNone, w: 8, h: 2,
		palette: colorRamp(4), values: rampValues(8, 2, 4),
	}
	file := ti.build()

	// Append a second CMAP after the body and extend the FORM to cover it.
	late := appendCMAP(grayRamp(4))
	extra := rawChunk(idCMAP, late)
	size := binary.BigEndian.Uint32(file[4:8])
	//nolint:gosec // G115: test inputs are tiny.
	binary.BigEndian.PutUint32(file[4:8], size+uint32(len(extra)))
	file = append(file, extra...)

	x, err := DecodeExtended(bytes.NewReader(file))
	if err != nil {
		t.Fatalf("DecodeExtended: %v", err)
	}
	for i, want := range grayRamp(4) {
		if got := toNRGBA(x.Palette[i]); got != want {
			t.Errorf("palette[%d] = %v, want %v from the trailing CMAP", i, got, want)
		}
	}
	// The image shares that slice, so it sees the same colors.
	pal, ok := x.Image.(*image.Paletted)
	if !ok {
		t.Fatalf("Decode returned %T, want *image.Paletted", x.Image)
	}
	for i, want := range grayRamp(4) {
		if got := toNRGBA(pal.Palette[i]); got != want {
			t.Errorf("image palette[%d] = %v, want %v", i, got, want)
		}
	}
}
