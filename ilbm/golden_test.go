package ilbm

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const goldenPath = "testdata/golden.txt"

const goldenHeader = `# Golden decode records: the decoded output every fixture must keep producing.
#
# Regenerate with ` + "`go test ./ilbm/ -update`" + `. A diff here means decoded output
# changed: judge it by eye with ` + "`go test ./ilbm/ -save`" + ` before committing. See
# golden-ilbm.txt for how the values were verified in the first place.
#
# name  type  bounds  stride  palette(count/hash)  pixels(hash)
`

// goldenRecord is a canonical, diffable summary of one decoded fixture. The
// metadata stays in plain text so a failing diff is readable on its own; only the
// bulk pixel data is hashed. The palette hashes separately from the pixels, so a
// palette-only regression is distinguishable from a pixel-data one.
type goldenRecord struct {
	name    string
	typ     string
	bounds  string
	stride  string
	palette string
	pixels  string
}

func (r goldenRecord) String() string {
	return fmt.Sprintf("%-28s %-16s %-18s %-12s %-16s %s",
		r.name, r.typ, r.bounds, r.stride, r.palette, r.pixels)
}

// fields returns the comparable parts of the record, labeled so a mismatch can name
// what moved rather than just reporting that two lines differ.
func (r goldenRecord) fields() []struct{ label, value string } {
	return []struct{ label, value string }{
		{"type", r.typ},
		{"bounds", r.bounds},
		{"stride", r.stride},
		{"palette", r.palette},
		{"pixels", r.pixels},
	}
}

func shortHash(b []byte, n int) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:n])
}

// paletteHash summarizes a palette as its length and a hash of its RGBA components.
func paletteHash(pal color.Palette) string {
	if len(pal) == 0 {
		return "-"
	}
	b := make([]byte, 0, len(pal)*4)
	for _, c := range pal {
		n := toNRGBA(c)
		b = append(b, n.R, n.G, n.B, n.A)
	}
	return fmt.Sprintf("%d/%s", len(pal), shortHash(b, 4))
}

// recordFor summarizes a decoded image. A new decoder output type has to be added
// here deliberately rather than silently falling back to something generic.
func recordFor(name string, img image.Image) goldenRecord {
	r := goldenRecord{
		name:    name,
		typ:     fmt.Sprintf("%T", img),
		bounds:  img.Bounds().String(),
		palette: "-",
	}
	switch m := img.(type) {
	case *image.Paletted:
		r.stride = fmt.Sprintf("stride=%d", m.Stride)
		r.palette = paletteHash(m.Palette)
		r.pixels = shortHash(m.Pix, 8)
	case *image.RGBA:
		r.stride = fmt.Sprintf("stride=%d", m.Stride)
		r.pixels = shortHash(m.Pix, 8)
	case *image.NRGBA:
		r.stride = fmt.Sprintf("stride=%d", m.Stride)
		r.pixels = shortHash(m.Pix, 8)
	default:
		panic(fmt.Sprintf("golden: unhandled image type %T", img))
	}
	return r
}

// TestDecodeGolden is what catches a decoder change that still produces a plausible
// image. Every fixture's decoded type, bounds, stride, palette and pixels are pinned
// in testdata/golden.txt, and the file cannot drift out of sync with testdata: a
// fixture with no record and a record with no fixture both fail.
//
// Never regenerate golden.txt to make a red test green. A diff there means decoded
// output changed, and the change has to be explained first.
func TestDecodeGolden(t *testing.T) {
	records := make(map[string]goldenRecord)
	var order []string
	for _, path := range fixtures(t) {
		name := filepath.Base(path)
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		img, err := Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatalf("%s: Decode: %v", name, err)
		}
		records[name] = recordFor(name, img)
		order = append(order, name)
	}
	sort.Strings(order)

	if *flagUpdate {
		var buf bytes.Buffer
		buf.WriteString(goldenHeader)
		for _, name := range order {
			buf.WriteString(records[name].String())
			buf.WriteByte('\n')
		}
		if err := os.WriteFile(goldenPath, buf.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %d records to %s", len(order), goldenPath)
		return
	}

	want, err := readGolden()
	if err != nil {
		t.Fatalf("%v (regenerate with -update)", err)
	}
	for _, name := range order {
		w, ok := want[name]
		if !ok {
			t.Errorf("%s has no golden record; regenerate with -update", name)
			continue
		}
		got := records[name]
		for i, f := range got.fields() {
			if f.value != w.fields()[i].value {
				t.Errorf("%s: %s is %s, want %s", name, f.label, f.value, w.fields()[i].value)
			}
		}
	}
	for name := range want {
		if _, ok := records[name]; !ok {
			t.Errorf("golden record for %s has no fixture; regenerate with -update", name)
		}
	}
}

// readGolden parses testdata/golden.txt.
func readGolden() (map[string]goldenRecord, error) {
	b, err := os.ReadFile(goldenPath)
	if err != nil {
		return nil, err
	}
	out := make(map[string]goldenRecord)
	for line := range strings.SplitSeq(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		if len(f) != 6 {
			return nil, fmt.Errorf("golden: %q has %d fields, want 6", line, len(f))
		}
		out[f[0]] = goldenRecord{
			name: f[0], typ: f[1], bounds: f[2], stride: f[3], palette: f[4], pixels: f[5],
		}
	}
	return out, nil
}
