package ilbm

import (
	"bytes"
	"encoding/binary"
	"fmt"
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
			want:    ColorRange{Kind: RangeCRNG, Low: 16, High: 31, Rate: 16384, Active: true},
			wantOK:  true,
		},
		{
			name: "a reversed range",
			// Flags 3: active, and bit 1 says it cycles towards lower indices.
			payload: []byte{0, 0, 0x40, 0x00, 0, 3, 16, 31},
			want:    ColorRange{Kind: RangeCRNG, Low: 16, High: 31, Rate: 16384, Active: true, Reverse: true},
			wantOK:  true,
		},
		{
			name:    "rate 36, which means not cycling whatever the flag says",
			payload: []byte{0, 0, 0, 36, 0, 1, 16, 31},
			want:    ColorRange{Kind: RangeCRNG, Low: 16, High: 31, Rate: 36},
			wantOK:  true,
		},
		{
			name:    "a stopped range, which is what the fixtures carry",
			payload: []byte{0, 0, 0, 0, 0, 0, 32, 47},
			want:    ColorRange{Kind: RangeCRNG, Low: 32, High: 47},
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
				Kind: RangeCCRT,
				Low:  4, High: 9, Interval: 250 * time.Millisecond, Active: true,
			},
			wantOK: true,
		},
		{
			name:    "cycling backwards",
			payload: payload(-1, 4, 9, 2, 0),
			want: ColorRange{
				Kind: RangeCCRT,
				Low:  4, High: 9, Interval: 2 * time.Second, Active: true, Reverse: true,
			},
			wantOK: true,
		},
		{
			name:    "stopped",
			payload: payload(0, 0, 15, 1, 500000),
			want: ColorRange{
				Kind: RangeCCRT,
				Low:  0, High: 15, Interval: 1500 * time.Millisecond,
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
	// Low, high, rate, flags, then the counts of the DColor and DIndex records
	// that follow, then those records.
	for _, tc := range []struct {
		name    string
		payload []byte
		want    ColorRange
		wantOK  bool
	}{
		{
			name:    "no records, so an ordinary range",
			payload: []byte{8, 24, 0x40, 0x00, 0, 1, 0, 0},
			want:    ColorRange{Kind: RangeDRNG, Low: 8, High: 24, Rate: 16384, Active: true},
			wantOK:  true,
		},
		{
			name: "one literal color and two bound cells",
			payload: []byte{
				8, 24, 0x40, 0x00, 0, 1, 1, 2,
				3, 0x11, 0x22, 0x33, // DColor: cell 3 holds an RGB triple
				0, 8, // DIndex: cell 0 drives palette entry 8
				5, 20, // DIndex: cell 5 drives palette entry 20
			},
			want: ColorRange{
				Kind: RangeDRNG,
				Low:  8, High: 24, Rate: 16384, Active: true,
				TrueColors: []DRNGColor{{Cell: 3, R: 0x11, G: 0x22, B: 0x33}},
				Registers:  []DRNGIndex{{Cell: 0, Index: 8}, {Cell: 5, Index: 20}},
			},
			wantOK: true,
		},
		{
			name:    "the CRNG reverse bit is not a direction",
			payload: []byte{8, 24, 0x40, 0x00, 0, 3, 0, 0},
			want:    ColorRange{Kind: RangeDRNG, Low: 8, High: 24, Rate: 16384, Active: true},
			wantOK:  true,
		},
		{
			name: "counts that overrun the payload",
			// Two DIndex records promised, one delivered.
			payload: []byte{8, 24, 0x40, 0x00, 0, 1, 0, 2, 0, 8},
		},
		{
			name:    "too short to parse",
			payload: []byte{8, 24, 0},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := parseDRNG(tc.payload)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if ok && !reflect.DeepEqual(got, tc.want) {
				t.Errorf("range = %+v, want %+v", got, tc.want)
			}
		})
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
	ti.extra = []extraChunk{
		{idCRNG, []byte{0, 0, 0x40, 0x00, 0, 1, 16, 31}},
		{idCCRT, []byte{0xff, 0xff, 4, 9, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0}},
		{idDRNG, []byte{8, 24, 0, 0, 0, 0, 0, 1, 2, 9}},
	}
	x, err := DecodeFile(bytes.NewReader(ti.build()))
	if err != nil {
		t.Fatalf("DecodeFile: %v", err)
	}
	want := []ColorRange{
		{Kind: RangeCRNG, Low: 16, High: 31, Rate: 16384, Active: true},
		{Kind: RangeCCRT, Low: 4, High: 9, Interval: 2 * time.Second, Active: true, Reverse: true},
		{Kind: RangeDRNG, Low: 8, High: 24, Registers: []DRNGIndex{{Cell: 2, Index: 9}}},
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
	ti.extra = []extraChunk{
		{idGRAB, []byte{0xff, 0xfe, 0x00, 0x03}},
		{idDPI, []byte{0, 72, 0, 96}},
		{idNAME, []byte("a title\x00")},
		{idANNO, []byte("made with something")},
		{idCOPY, []byte("(c) nobody")},
		{idANNO, []byte("a second note")},
	}
	x, err := DecodeFile(bytes.NewReader(ti.build()))
	if err != nil {
		t.Fatalf("DecodeFile: %v", err)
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
	if x.DPI == nil || *x.DPI != (DPI{X: 72, Y: 96}) {
		t.Errorf("DPI = %v, want (72,96)", x.DPI)
	}
	want := []TextChunk{
		{idNAME, "a title"},
		{idANNO, "made with something"},
		{idCOPY, "(c) nobody"},
		{idANNO, "a second note"},
	}
	if !reflect.DeepEqual(x.Text, want) {
		t.Errorf("Text = %q, want %q", x.Text, want)
	}
}

// TestAbsentMetadata pins that a chunk the file does not carry is distinguishable from
// one that holds zeros.
func TestAbsentMetadata(t *testing.T) {
	t.Parallel()
	x, err := DecodeFile(bytes.NewReader(smallImage().build()))
	if err != nil {
		t.Fatalf("DecodeFile: %v", err)
	}
	if x.Grab != nil || x.DPI != nil || x.Text != nil || x.Thumbnail != nil {
		t.Errorf("Grab = %v, DPI = %v, Text = %q, Thumbnail = %v, want all nil",
			x.Grab, x.DPI, x.Text, x.Thumbnail)
	}
}

func TestStrings(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		v    fmt.Stringer
		want string
	}{
		{MaskNone, "none"},
		{MaskHasMask, "mask plane"},
		{MaskHasTransparentColor, "transparent color"},
		{MaskLasso, "lasso"},
		{Masking(9), "Masking(9)"},
		{CompressionNone, "none"},
		{CompressionByteRun1, "ByteRun1"},
		{CompressionVerticalRLE, "vertical RLE"},
		{Compression(9), "Compression(9)"},
		{RangeCRNG, "CRNG"},
		{RangeCCRT, "CCRT"},
		{RangeDRNG, "DRNG"},
		{RangeKind(0), "RangeKind(0)"},
		{ViewMode(0), "0"},
		{ModeHires | ModeLace, "Lace|Hires"},
		{ModeHAM | 0x1000, "HAM|0x1000"},
	} {
		if got := tc.v.String(); got != tc.want {
			t.Errorf("String() = %q, want %q", got, tc.want)
		}
	}
}
