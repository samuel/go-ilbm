# The IFF ILBM format

Reference notes for this package: the chunk layouts, the scanline arithmetic and the
pixel encodings, with the offsets and edge cases the decoder actually depends on.

Sources:

- https://en.wikipedia.org/wiki/ILBM
- http://fileformats.archiveteam.org/wiki/ILBM
- http://wiki.amigaos.net/wiki/ILBM_IFF_Interleaved_Bitmap
- http://www.textfiles.com/programming/FORMATS/pix_fmt.txt

All multi-byte values are big-endian.

## The container

An IFF file is a single `FORM`:

```
"FORM"          4 bytes
length          uint32, the byte count that follows, not counting these 8 bytes
form type       4 bytes, e.g. "ILBM"
chunks          length-4 bytes
```

Each chunk is:

```
id              4 bytes
length          uint32, the payload byte count
payload         length bytes
pad             1 byte if length is odd, and NOT counted in length
```

Two details matter for a reader:

- The pad byte is outside the declared length, so walking chunks means advancing by
  `8 + length + (length & 1)`. A writer that leaves the pad off the *final* chunk is
  common enough that this package accepts it; one that leaves it off a chunk in the
  middle misaligns everything after it and is rejected.
- Both the FORM length and every chunk length are untrusted 32-bit values, so neither
  can size an allocation. A thirty byte file can claim a two gigabyte palette.

Chunk order is not fixed, except that `BMHD`, `CMAP` and `CAMG` must precede the body they
describe. This package ignores one that follows it. Real files put the
body last, but Deluxe Paint writes `TINY` immediately before it and other writers put
metadata after it.

## Form types

| Form type | Body chunk | Pixel layout |
|---|---|---|
| `ILBM` | `BODY` | Interleaved bitplanes: for each scanline, one row of plane 0, then plane 1, and so on |
| `PBM ` | `BODY` | Chunky: one byte per pixel, rows padded to an even length |
| `ACBM` | `ABIT` | Contiguous bitplanes: all of plane 0 for the whole image, then all of plane 1 |

Note the trailing space in `PBM `: chunk and form IDs are always four bytes.

`RGB8`, `RGBN` and `DEEP` also live in IFF FORMs and are not ILBM.

## BMHD, the bitmap header

Twenty bytes, required:

| Offset | Size | Field |
|---|---|---|
| 0 | uint16 | width in pixels |
| 2 | uint16 | height in pixels |
| 4 | int16 | x position on the page |
| 6 | int16 | y position on the page |
| 8 | uint8 | number of bitplanes |
| 9 | uint8 | masking |
| 10 | uint8 | compression |
| 11 | uint8 | pad, must be 0 |
| 12 | uint16 | transparent color index |
| 14 | uint8 | x aspect |
| 15 | uint8 | y aspect |
| 16 | int16 | page width |
| 18 | int16 | page height |

Masking: 0 none, 1 a mask plane, 2 a transparent color index, 3 a lasso outline the
reader is expected to compute. The spec tells a reader with nothing better to do to
treat 3 as 0.

Compression: 0 none, 1 ByteRun1, 2 Atari ST vertical run-length.

The aspect fields are the pixel shape, not the image shape: 5:6 for a 320x200 DOS
mode, 1:1 for a square-pixel one.

## Scanline arithmetic

A planar row of one bitplane is padded to a 16-bit boundary, which is what the Amiga
blitter wanted:

```
rowBytes = ((width + 15) / 16) * 2
```

So a 17-pixel image uses 4 bytes per plane row, of which 15 bits are padding. Within
a row, the leftmost pixel is the *most significant* bit of the first byte.

An `ILBM` scanline is `nPlanes` such rows, plus one more for the mask when masking is
1. An `ACBM` body is `nPlanes` full planes of `rowBytes * height` each, again plus one
for the mask.

A chunky `PBM ` row is one byte per pixel padded to an even length:

```
rowBytes = width + (width & 1)
```

## ByteRun1 compression

The same run-length scheme as PackBits. Read a control byte `n`:

- `0` to `127`: the next `n + 1` bytes are literal.
- `129` to `255`: the next byte repeats `257 - n` times, so 2 to 128 copies.
- `128`: no operation.

The spec compresses each scanline independently, and a run is not supposed to cross
one. Encoders honor that; this package's decoder does not depend on it, handing out
decompressed bytes on demand so that a file whose writer let a run span a scanline
still decodes, byte for byte identically for every file whose writer did not.

`ACBM` bodies are not compressed.

## CMAP, the palette

Three bytes per entry, red, green and blue. There is no entry count: it is the chunk
length divided by three.

The components are nominally 8-bit, but files from the original chip set store 4-bit
values in the *high* nibble, so an all-ones component is `0xf0` rather than `0xff`.
Repeating the nibble into the low one — `v | v>>4` — recovers full range. The
heuristic is that every byte in the chunk has an empty low nibble and at least one is
non-zero.

A `CMAP` may hold fewer entries than the bitplanes can index, and a pixel value can
name any of them, so the palette has to be padded. It may also hold more, which no pixel
can reach and this package drops. The number a pixel can name is `1 << nPlanes`, except
that it is 16 for HAM6, 64 for HAM8 and 32 for Extra HalfBrite.

## CAMG, the viewport mode

A single uint32, the Amiga viewport mode the image was drawn in. It is the only thing
that distinguishes a HAM or Extra HalfBrite image from an ordinary paletted one of
the same depth, so a file with no `CAMG` is always an ordinary bitmap.

| Bit | Meaning |
|---|---|
| 0x0004 | interlaced |
| 0x0020 | super-hires |
| 0x0080 | Extra HalfBrite |
| 0x0800 | Hold-And-Modify |
| 0x8000 | hires |

The hardware only offered HAM at 6 and 8 bitplanes and Extra HalfBrite at 6, so those
bits at any other depth mean the chunk is bogus — some writers left junk in it — and
the file is an ordinary bitmap.

## Hold-And-Modify

The top two bitplanes are control bits and the rest are an index. A pixel either takes
a whole color from the palette or replaces one component of the color held from the
pixel to its left:

| Control | Meaning |
|---|---|
| 00 | take red, green and blue from palette entry `index` |
| 01 | hold red and green, replace blue with `index` |
| 10 | hold green and blue, replace red with `index` |
| 11 | hold red and blue, replace green with `index` |

HAM6 has 4 index bits and a 16-color base palette; HAM8 has 6 and a 64-color one. The
index widens to eight bits by repeating its high bits into the low ones, so `0xf`
becomes `0xff` at 4 bits and `0x3f` becomes `0xff` at 6.

A row starts from palette entry 0. On real hardware it started from the border color,
which the file does not record, and entry 0 is what art programs used for the border.
Only the leftmost pixels of a row whose first pixel is a modify code are affected, and
decoders differ; this one matches ffmpeg.

## Extra HalfBrite

Six bitplanes, where the top one halves the brightness of the color the lower five
select. So the 32 `CMAP` entries expand to 64, with entry `32+i` being entry `i` with
each component halved.

## Deep bitmaps

At 24 bitplanes the planes are the color components directly: planes 0 to 7 are red,
8 to 15 green, 16 to 23 blue. At 32, planes 24 to 31 are alpha, and it is straight
rather than premultiplied.

## Other chunks

| ID | Payload |
|---|---|
| `GRAB` | two int16, the image's hotspot |
| `DPI ` | two uint16, dots per inch |
| `CRNG` | 2 pad, uint16 rate (16384 is one step per frame), uint16 flags (bit 0 is active, bit 1 is reverse), uint8 low, uint8 high — Deluxe Paint color cycling |
| `CCRT` | int16 direction, uint8 low, uint8 high, int32 seconds, int32 microseconds, 2 pad — Graphicraft color cycling |
| `DRNG` | uint8 min, uint8 max, uint16 rate, uint16 flags, uint8 ntrue, uint8 nregs, then `ntrue` DColor records and `nregs` DIndex records — Deluxe Paint IV |
| `TINY` | uint16 width, uint16 height, then a body in the same encoding as the image's |
| `NAME` `ANNO` `AUTH` `(c) ` `TEXT` | text, sometimes NUL-terminated |
| `DPPS` | undocumented Deluxe Paint page state, 110 bytes in every file seen |
| `SHAM` `CTBL` `PCHG` | per-scanline palettes; `PCHG` is Huffman-compressed |
| `DEST` `SPRT` `CLUT` `XBMI` | destination merge, sprite precedence, lookup tables, Deluxe Paint IV extensions |

### Color cycling

A cycling range is a ring of palette entries whose contents move one position each
step; the pixels never change. The rate is a fourteen bit accumulator serviced once
per display frame — 60Hz on an NTSC machine, 50Hz on a PAL one — so a `CRNG` or
`DRNG` rate of 16384 is one step per frame, 8192 is one step every second frame, and
0 is stopped. The specification notes that one paint program always sets the active flag
and uses a rate of 36 to mean a range is not cycling, so this package treats a `CRNG` with
that rate as stopped. `CCRT` carries a delay in seconds and microseconds instead.

Forward, which is bit 1 of the `CRNG` flags clear, moves each color towards a higher
palette entry and wraps the highest back onto the lowest:

```
entry[low + i] <- entry[low + ((i - step) mod n)]
```

Reverse negates the step. The specification states both directions: normally "colors move
to the next higher position in the cycle, with the color in the high slot moving around to
the low slot", and `RNG_REVERSE` moves them the opposite way.

`DRNG` is a ring of *cells* rather than of palette entries, which is what lets one
range drive a non-contiguous set. Each `DColor` record — `uint8 cell`, then an RGB
triple — seeds a cell with a literal color, and each `DIndex` record — `uint8 cell`,
`uint8 index` — binds a cell to the palette entry it drives. A step moves the cell
contents around the ring, so a cell with a color but no binding is a carrier that
becomes visible only when a bound cell rotates onto it, and a `DRNG` with neither kind
of record is an ordinary `min` to `max` rotation. The `DRNG` flags are `RNG_ACTIVE`, 1, and
`RNG_DP_RESERVED`, 4, which should always be 0. There is no direction flag. The
specification's example, a range of `[1] [orange] [blue] [2] [green] [yellow]`, moves
forward in the sense above: after one step register 1 is yellow and register 2 is blue.

Two `DRNG` details are not settled by any description on hand, and no real file
carrying one has been found: whether `cell` is an offset within `min` to `max` or an
absolute palette entry, and what a cell named by neither record holds. This package
reads `cell` as an offset, and makes an unnamed cell a carrier holding the color of the
palette entry it sits over, or black past the end of the palette.

A `TINY` preview uses the image's own `nPlanes`, masking and compression, so decoding
it is the same code with different dimensions. Its declared size is a four byte header
and cannot size an allocation either; a preview larger than the image it previews is
nonsense and is dropped.
