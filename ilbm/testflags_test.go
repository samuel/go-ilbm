package ilbm

import "flag"

// Flags shared by the tests.
var (
	// flagSave writes every decoded image to testout/ as a PNG. The glob-driven
	// tests assert nothing about pixel content beyond the golden records, so this
	// is how a change to a decoded image gets judged by eye.
	flagSave = flag.Bool("save", false, "write decoded images to testout/ as PNG")
	// flagUpdate rewrites testdata/golden.txt and the generated fixtures from the
	// current code instead of comparing against them. Always inspect the diff,
	// and the PNGs from -save, before committing it.
	flagUpdate = flag.Bool("update", false, "rewrite golden.txt and the generated fixtures")
)
