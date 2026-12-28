# ILBM file format

This describes the IFF bitmap formats ILBM, PBM and ACBM in enough detail to write a decoder
or an encoder. It covers the container, every pixel layout and compression scheme, per-line
palettes and color cycling. The related RGBN and RGB8 formats are described briefly.

The published specifications leave gaps, and some contradict the files programs wrote. Where
that matters, the text says which source it follows and how sure it is. [Section
18](#18-corrections-to-other-descriptions) lists the disagreements.

1. [Conventions](#1-conventions)
2. [Overview](#2-overview)
3. [IFF container](#3-iff-container)
4. [Form types](#4-form-types)
5. [BMHD: bitmap header](#5-bmhd-bitmap-header)
6. [CMAP: palette](#6-cmap-palette)
7. [CAMG: Amiga display mode](#7-camg-amiga-display-mode)
8. [Pixel data layout](#8-pixel-data-layout)
9. [Compression](#9-compression)
10. [From pixel values to colors](#10-from-pixel-values-to-colors)
11. [Per-line palettes](#11-per-line-palettes)
12. [Color cycling](#12-color-cycling)
13. [Other chunks](#13-other-chunks)
14. [RGBN and RGB8](#14-rgbn-and-rgb8)
15. [Decoding](#15-decoding)
16. [Encoding](#16-encoding)
17. [Behavior of this library](#17-behavior-of-this-library)
18. [Corrections to other descriptions](#18-corrections-to-other-descriptions)
19. [Test vectors](#19-test-vectors)
20. [References](#20-references)

## 1. Conventions

- All multi-byte integers are big-endian. `uint` is unsigned and `int` is two's complement.
- Offsets are in bytes and start at the beginning of the chunk's data, after the 8-byte
  chunk header.
- `0x` prefixes hexadecimal numbers. Byte sequences are written as bare hex pairs.
- Bit 0 is the least significant bit. Bit 7 is the most significant bit of a byte.
- Division is integer division, rounding down.
- "The specification" is the ILBM document by Jerry Morrison of Electronic Arts, 1986, with
  its 1988 additions.
- "This library" marks a choice of one implementation, not a rule of the format.

## 2. Overview

A file is one IFF `FORM` holding a list of chunks. A typical file:

```
FORM (ILBM)
  BMHD    dimensions, depth, masking, compression     required
  CMAP    palette                                     usual for 8 planes or fewer
  CAMG    Amiga display mode                          required for HAM and Extra HalfBrite
  CRNG    color cycling range                         any number
  BODY    pixels                                      required for an image
```

Pixels are normally stored as bitplanes: plane 0 holds bit 0 of every pixel, plane 1 holds
bit 1, and so on. What the combined value means depends on the number of planes and the
display mode:

| Planes | Display mode | Pixel value |
|-------:|--------------|-------------|
| 1-8 | ordinary | Palette index |
| 6 | Extra HalfBrite | 5-bit palette index and a half-brightness bit |
| 6 | HAM | 4-bit index or color component, and 2 control bits (HAM6) |
| 8 | HAM | 6-bit index or color component, and 2 control bits (HAM8) |
| 24 | ordinary | Red, green and blue, 8 bits each |
| 32 | ordinary | Red, green, blue and alpha, 8 bits each |

Usual filename extensions are `.iff`, `.ilbm` and `.lbm`. `.lbm` is common for files from
Deluxe Paint on DOS. The extension doesn't tell the form type.

## 3. IFF container

### 3.1 Chunks

| Offset from chunk start | Type | Field |
|------------------------:|------|-------|
| 0 | 4 bytes | ID, four ASCII characters in the range 0x20 to 0x7E |
| 4 | uint32 | Size of the data in bytes, without this header or the pad byte |
| 8 | size bytes | Data |
| 8 + size | 1 byte | Pad byte, only if size is odd. Write 0, ignore on read. |

The next chunk starts at `8 + size + (size & 1)`. IDs shorter than four characters are
padded with trailing spaces: `"PBM "`, `"DPI "`, `"CAT "`.

Skip chunks with an unknown ID. The ID of four spaces is a filler chunk with no meaning.

### 3.2 FORM

A `FORM` is a chunk whose data is a form type followed by more chunks:

| Offset from file start | Type | Field |
|-----------------------:|------|-------|
| 0 | 4 bytes | `FORM` |
| 4 | uint32 | Size of everything after this field: 4 plus the size of all chunks with their headers and pad bytes |
| 8 | 4 bytes | Form type, such as `ILBM` |
| 12 | | First chunk |

The size is normally the file size minus 8. Ignore anything after the end of the FORM. Some
transfer programs added bytes there.

### 3.3 Chunk order

`BMHD`, `CMAP`, `CAMG` and the per-line palettes must come before the body, because they are
needed to decode it. Apart from that the order is free, although `BMHD` is nearly always
first. If one of these chunks appears more than once before the body, the last one counts.

The specification also asks for all other chunks to come before the body, because many
readers stop there. Some writers still put text or other chunks after it.

### 3.4 LIST, CAT and PROP

A file may also start with `LIST` or `CAT `, which group several FORMs. Few image files do.
A reader that wants to support them needs these rules:

- `CAT ` holds a 4-byte contents type and then any number of `FORM`, `LIST` and `CAT `
  chunks. The contents type is a hint and may be four spaces.
- `LIST` is the same, with optional `PROP` chunks before the other content.
- `PROP` holds a form type and then property chunks such as `BMHD` and `CMAP`. They are
  defaults for every FORM of that type in the LIST, as if copied to the start of each. A
  FORM's own chunks override them, and an inner LIST overrides an outer one.
- A FORM can hold other FORMs. An `ANIM` FORM, for example, holds one `ILBM` FORM per frame.
  The first frame is an ordinary image, while later ones hold differences in chunks not
  described here.

### 3.5 Damaged containers

All sizes are untrusted. Never allocate memory from a declared size without checking that
the data exists. Problems seen in real files or handled by existing decoders:

- The pad byte is missing after the last chunk. Accept this.
- Fewer than 8 bytes are left at the end of the FORM. Ignore them.
- A chunk's size runs past the end of the FORM. RECOIL reads a body like that up to the end
  of the file, since some writers stored the size little-endian.

## 4. Form types

| Form type | Body chunk | Layout | Notes |
|-----------|------------|--------|-------|
| `ILBM` | `BODY` | Bitplanes, interleaved by row | The standard form |
| `PBM ` | `BODY` | One byte per pixel | Deluxe Paint for DOS, 8 bits only |
| `ACBM` | `ABIT` | Bitplanes, one after another | From AmigaBasic, never compressed |
| `RGBN`, `RGB8` | `BODY` | Run-length coded RGB | [Section 14](#14-rgbn-and-rgb8) |

To detect a file, check for `FORM` at offset 0 and the form type at offset 8. `FORM` alone
isn't enough, since sound and animation files use it too.

`PBM ` here has nothing to do with the Netpbm format of that name. `DEEP` is another chunky
image form, used by TVPaint, with different chunks. It isn't covered here.

## 5. BMHD: bitmap header

20 bytes, required.

| Offset | Type | Field | Meaning |
|-------:|------|-------|---------|
| 0 | uint16 | width | Width in pixels |
| 2 | uint16 | height | Height in pixels |
| 4 | int16 | x | Position on the page. Usually 0. |
| 6 | int16 | y | Position on the page. Usually 0. |
| 8 | uint8 | nPlanes | Number of bitplanes, without the mask plane |
| 9 | uint8 | masking | See below |
| 10 | uint8 | compression | See below |
| 11 | uint8 | pad | Write 0. Some programs give bit 7 a nonstandard meaning ([section 6](#6-cmap-palette)). |
| 12 | uint16 | transparentColor | Used with masking 2 and 3. Otherwise ignore it. |
| 14 | uint8 | xAspect | Width of a pixel relative to yAspect |
| 15 | uint8 | yAspect | Height of a pixel relative to xAspect |
| 16 | int16 | pageWidth | Width of the screen the image was made for |
| 18 | int16 | pageHeight | Height of that screen |

Masking:

| Value | Name | Meaning |
|------:|------|---------|
| 0 | none | All pixels are opaque |
| 1 | mask plane | The body has one extra bitplane with a transparency bit per pixel |
| 2 | transparent color | Pixels with the value transparentColor are transparent |
| 3 | lasso | The reader computes the mask. See [section 10.6](#106-transparency). |

A decoder must read masking even if it ignores transparency. With masking 1, the extra plane
is present in the body and has to be skipped.

Compression:

| Value | Name |
|------:|------|
| 0 | None |
| 1 | ByteRun1 ([section 9.1](#91-byterun1)) |
| 2 | Vertical run-length, Deluxe Paint for Atari ST ([section 9.2](#92-vertical-run-length)) |
| 4 | Used only by RGBN and RGB8 |

The aspect fields describe one pixel, not the image. To display the image in the right
shape, scale its width by `xAspect / yAspect`. An Amiga 320x200 screen has 10:11 pixels and
a DOS 320x200 screen has 5:6. If either value is 0, use 1:1. The fields are often wrong: the
320x200 files from Deluxe Paint for DOS in this repository say 1:1.

The page can be larger or smaller than the image. It has no effect on decoding.

A file with `nPlanes` 0, a `CMAP` and no body, or an empty one, is a palette without an
image.

## 6. CMAP: palette

Three bytes per color: red, green and blue, 0 to 255. The number of colors is the chunk size
divided by 3. Ignore leftover bytes. An odd number of colors gives the chunk an odd size, so
a pad byte follows.

The number of colors a pixel can select is:

| Image | Colors |
|-------|-------:|
| Ordinary, 1-8 planes | 2^nPlanes |
| Extra HalfBrite | 32 |
| HAM6 | 16 |
| HAM8 | 64 |
| 24 or 32 planes | No palette |

The chunk can hold fewer or more than that. Ignore extra entries. A pixel can still select a
missing one, so it needs a color. The specification only says to use defaults. This library
fills a short palette with black, and without a `CMAP` it uses a gray ramp from black to
white, `i * 255 / (n - 1)` for entry `i` of `n`.

**4-bit palettes.** The original Amiga had 4 bits per component. Older programs stored them
in the high nibble and left the low nibble 0, so white is F0 F0 F0. Read literally, such a
palette is too dark. The specification suggests this test: if the low nibble of every byte
in the chunk is 0, the palette has 4-bit components. Convert each one with

```
v = v | (v >> 4)        F0 becomes FF, 70 becomes 77
```

Netpbm and RECOIL treat bit 7 of the BMHD pad byte as a sign that the palette really has 8
bits. If it is set, skip the conversion. The specification doesn't mention that bit.

## 7. CAMG: Amiga display mode

One uint32. It is needed to recognize HAM and Extra HalfBrite, which look like ordinary
images otherwise.

| Bit | Name | Meaning |
|-----|------|---------|
| 0x0002 | GENLOCK_VIDEO | Ignore |
| 0x0004 | LACE | Interlaced |
| 0x0008 | DOUBLESCAN | Every line is shown twice |
| 0x0020 | SUPERHIRES | 1280 pixels per line |
| 0x0040 | PFBA | Playfield priority |
| 0x0080 | EXTRA_HALFBRITE | Extra HalfBrite |
| 0x0100 | GENLOCK_AUDIO | Ignore |
| 0x0400 | DUALPF | Dual playfield |
| 0x0800 | HAM | Hold-And-Modify |
| 0x1000 | EXTENDED_MODE | The value is a mode ID of AmigaOS 2.0 |
| 0x2000 | VP_HIDE | Ignore |
| 0x4000 | SPRITES | Ignore |
| 0x8000 | HIRES | 640 pixels per line |

Files from before AmigaOS 2.0 use only the low 16 bits. Newer ones store a 32-bit mode ID
whose upper half names the monitor, for example 0x00011000 for NTSC and 0x00021000 for PAL.
HAM and Extra HalfBrite use the same bits in both.

**Invalid values.** The specification warns about a program that stored garbage in the upper
word and a wrong lower word. Such a value has a non-zero upper word and bit 0x1000 clear. It
says to ignore the chunk then, and to guess the resolution from the size of the page.

**Which bits to trust.** HAM exists only with 6 and 8 planes, and Extra HalfBrite only
with 6. Ignore the bits at any other depth. Both bits set with 6 planes is invalid. This
library uses HAM then.

**Missing CAMG.** Six planes without `CAMG` are ambiguous. The specification says to assume
HAM. Existing decoders use the size of the palette, which is a better hint: 16 colors mean
HAM (RECOIL), 32 mean Extra HalfBrite (RECOIL and Deark), and 64 mean an ordinary image.

RECOIL and Deark also decode HAM with 5 and 7 planes, using the data bits of HAM6 and HAM8.
The missing top plane counts as 0, so only the control values 0 and 1 occur.

## 8. Pixel data layout

This section describes the data after decompression. Rows run from top to bottom and pixels
from left to right.

### 8.1 Bitplane rows

One row of one plane has one bit per pixel, padded to a multiple of 16 bits:

```
rowBytes = ((width + 15) / 16) * 2
```

The most significant bit of the first byte is the leftmost pixel. The bit for pixel `x` is

```
(row[x / 8] >> (7 - x % 8)) & 1
```

Ignore the padding bits. They aren't always 0.

The value of a pixel is the sum of its bit in plane `p` times 2^p, so plane 0 is the least
significant bit.

### 8.2 ILBM

For each row of the image, the body holds one row of plane 0, then plane 1, up to plane
`nPlanes - 1`, then the mask plane if masking is 1:

```
row 0   plane 0
row 0   plane 1
...
row 0   plane nPlanes-1
row 0   mask                only if masking is 1
row 1   plane 0
...
```

The size is `rowBytes * height * planes`, where `planes` includes the mask.

### 8.3 ACBM

The `ABIT` chunk holds all rows of plane 0, then all rows of plane 1, and so on. Rows have
the same size as in ILBM.

The ACBM description doesn't mention compression, and its purpose is to load each plane with
a single read, so write compression 0. RECOIL and Deark always read the data as uncompressed.
This library follows the compression field.

The ACBM description doesn't mention a mask. This library and Deark expect it as one more
plane at the end if masking is 1.

### 8.4 PBM

One byte per pixel holding a palette index. Rows are padded to an even number of bytes:

```
rowBytes = width + (width & 1)
```

`nPlanes` is 8. HAM, Extra HalfBrite and mask planes don't occur. Deark reports files with
an odd width and no padding, thumbnails in particular. They can be recognized when the
decompressed size is exactly `width * height`.

## 9. Compression

### 9.1 ByteRun1

This is the PackBits scheme of the Macintosh. Read a control byte `n`:

| n | Action |
|---|--------|
| 0-127 | Copy the next `n + 1` bytes |
| 128 | Nothing. Continue with the next control byte. |
| 129-255 | Repeat the next byte `257 - n` times, giving 2 to 128 copies |

```
while output is shorter than rowBytes:
    n = next byte
    if n < 128:       copy n + 1 bytes from input to output
    else if n > 128:  b = next byte; write b 257 - n times
```

Every row of every plane is compressed on its own, including mask rows and the padding. A
PBM row is one unit. There is no row length or end marker.

Files in which a run crosses into the next row break the specification. A decoder that
treats the whole body as one stream reads them too, and gives the same result for correct
files.

Only the body and `TINY` are compressed this way. The body chunk may have an odd size.

### 9.2 Vertical run-length

This is compression 2, used with the ILBM form. It isn't in the specification. The
description follows the code of RECOIL and Deark, which agree, and hasn't been checked
against a file.

The body holds one `VDAT` chunk per bitplane, in order from plane 0. Each has a normal
8-byte chunk header. Its data:

| Offset | Type | Field |
|-------:|------|-------|
| 0 | uint16 | Offset of the data words. This is the number of commands plus 2. |
| 2 | bytes | Commands, one byte each |
| offset | uint16s | Data words |

Commands are read from the first list, and counts and values from the second:

| Command | Action |
|---------|--------|
| 0 | Read a count from the data words, then copy that many data words |
| 1 | Read a count from the data words, then repeat the next data word that many times |
| 2-127 | Repeat the next data word `command` times |
| 128-255 | Copy the next `256 - command` data words |

The words fill the plane by column. A column is 16 pixels wide. The first `height` words are
the leftmost column from top to bottom, the next `height` words are the second column, and
so on for `rowBytes / 2` columns. A run can continue in the next column.

Word `i` of the output belongs to row `i % height`, bytes `2 * (i / height)` and the one
after.

The two decoders disagree about files that also have a mask plane, so treat that case as
unknown.

## 10. From pixel values to colors

Choose the mode in this order:

1. More than 8 planes: [deep](#105-deep-images).
2. HAM bit set and 6 or 8 planes, or 5 or 7 as in section 7: [HAM](#104-ham).
3. Extra HalfBrite bit set and 6 planes: [Extra HalfBrite](#103-extra-halfbrite).
4. Otherwise: [indexed](#102-indexed).

### 10.1 Widening components

To widen a component of `n` bits to 8 bits, repeat its high bits in the low ones, so that
the largest value becomes 255:

```
4 bits: v << 4 | v
6 bits: v << 2 | v >> 4
```

### 10.2 Indexed

The pixel value is an index into the palette.

### 10.3 Extra HalfBrite

The low 5 bits select one of 32 colors. If bit 5 is set, each component is halved, rounding
down. It is easiest to extend the palette to 64 entries, where entry `32 + i` is entry `i`
at half brightness. Do this after converting a 4-bit palette. Some files store all 64
colors. Compute the upper 32 anyway.

### 10.4 HAM

The top two bits are a control code. The rest, 4 bits for HAM6 and 6 bits for HAM8, are
data:

| Control | Bits (high, low) | Action |
|--------:|------------------|--------|
| 0 | 00 | Take the color from palette entry `data` |
| 1 | 01 | Keep red and green of the previous pixel. Set blue to `data`. |
| 2 | 10 | Keep green and blue of the previous pixel. Set red to `data`. |
| 3 | 11 | Keep red and blue of the previous pixel. Set green to `data`. |

The high control bit is the last plane. Widen `data` to 8 bits as described above. The order
is blue, red, green, which is easy to get wrong.

At the start of each row, the previous color is palette entry 0. The Amiga used the border
color, which is register 0.

```
for each row:
    r, g, b = palette[0]
    for each pixel value v:
        data = v & (1 << dataBits) - 1
        switch v >> dataBits:
            0: r, g, b = palette[data]
            1: b = widen(data)
            2: r = widen(data)
            3: g = widen(data)
        output r, g, b
```

### 10.5 Deep images

The planes hold the color itself, and there is normally no `CMAP`. If there is one, ignore
it. The least significant bit of each component comes first:

| Planes | Component |
|--------|-----------|
| 0-7 | Red |
| 8-15 | Green |
| 16-23 | Blue |
| 24-31 | Alpha, only with 32 planes |

Alpha is straight, not premultiplied: 0 is transparent and 255 is opaque.

Other depths divisible by 3 are possible but rare. With 12 planes, for example, 0-3 are red,
4-7 green and 8-11 blue.

The specification mentions a second order used by NewTek, from the first plane to the last:
R7 G7 B7 R6 G6 B6 and so on down to R0 G0 B0. Nothing in the file says which order is used.

### 10.6 Transparency

- **Masking 1.** A mask bit of 1 means the pixel is opaque, and 0 means it is transparent.
- **Masking 2.** Pixels whose value equals transparentColor are transparent. Compare the
  pixel value, not the color, because two entries can have the same color. Deark and this
  library ignore this for HAM and deep images.
- **Masking 3.** Surround the image with a border of pixels with the value transparentColor,
  one pixel wide, and flood fill from it. The filled pixels are transparent.
  Transparent-colored areas enclosed by the image stay opaque. Treating 3 as 0 is common.

## 11. Per-line palettes

The Amiga could change its palette while drawing the screen. Some programs used that to show
more colors, and stored the palettes in one of these chunks. They apply to indexed, Extra
HalfBrite and HAM images. At the start of each row, update the palette, then decode the row
as usual. With HAM the row starts from the updated entry 0. With Extra HalfBrite the upper
32 entries follow the changed lower ones.

A decoder that ignores these chunks still produces an image, with wrong colors on many rows.
If a file has several of them, prefer `PCHG`.

`SHAM`, `CTBL` and `BEAM` use 12-bit colors in a uint16: bits 8-11 are red, 4-7 green, 0-3
blue. Bits 12-15 are unused. No official description of these three exists. The text follows
Netpbm, RECOIL and Deark, and hasn't been checked against files.

### 11.1 SHAM

"Sliced HAM", for HAM6. Deark reports 4-plane images with it as well.

| Offset | Type | Field |
|-------:|------|-------|
| 0 | uint16 | Version, 0 |
| 2 | uint16[16] per palette | Entries 0-15 |

There is one palette per row, or one for every two rows if the image is interlaced. The size
of the chunk tells which: `2 + 32 * height` or `2 + 32 * ((height + 1) / 2)`. In the second
case row `y` uses palette `y / 2`.

### 11.2 CTBL and BEAM

One full palette per row, without a header. The number of colors per palette is `size / 2 /
height`, normally 16. NewTek's programs also wrote a `DYCP` chunk of 12 bytes, whose content
is described only as "file setup stuff".

### 11.3 PCHG

"Palette changes", by Sebastiano Vigna. It stores only the entries that change. This section
follows the final version of the specification and was checked with the two sample files
distributed with it, which use the uncompressed 12-bit form. The version in the Amiga
developer documentation is an earlier draft with a **different header**.

| Offset | Type | Field | Meaning |
|-------:|------|-------|---------|
| 0 | uint16 | compression | 0 none, 1 Huffman |
| 2 | uint16 | flags | Bit 0: 12-bit changes. Bit 1: 32-bit changes. Bit 2: alpha is used. |
| 4 | int16 | startLine | Row of the first mask bit. Can be negative. |
| 6 | uint16 | lineCount | Number of rows covered by the mask |
| 8 | uint16 | changedLines | Number of rows with changes |
| 10 | uint16 | minReg | Lowest entry changed |
| 12 | uint16 | maxReg | Highest entry changed |
| 14 | uint16 | maxChanges | Largest number of changes in one row |
| 16 | uint32 | totalChanges | Number of changes in the chunk |

With compression 0, the line data follows at offset 20. It has two parts.

**Line mask.** `(lineCount + 31) / 32` uint32 values. Each bit stands for one row, starting
with the most significant bit: bit 31 of the first value is row `startLine`, bit 30 is the
next row. A 1 means the row has changes.

**Changes.** One record for every 1 in the mask, in order, without padding. If bit 0 of
flags is set:

| Type | Field |
|------|-------|
| uint8 | count16 |
| uint8 | count32 |
| uint16[count16] | Changes to entries 0-15 |
| uint16[count32] | Changes to entries 16-31 |

Each change holds the entry number in bits 12-15 and a 12-bit color in bits 0-11. Add 16 to
the number in the second group.

If bit 1 of flags is set:

| Type | Field |
|------|-------|
| uint16 | count |
| 6 bytes each | uint16 entry, uint8 alpha, uint8 red, uint8 **blue**, uint8 **green** |

Blue comes before green. The meaning of alpha was never defined, so ignore it.

The palette starts as `CMAP`. Changes are made before drawing their row, and stay until the
entry is changed again. Apply changes for rows above the image, which a negative startLine
gives, before row 0. In interlaced images, writers change only even rows.

**Huffman compression.** With compression 1, this follows the header at offset 20:

| Offset | Type | Field |
|-------:|------|-------|
| 20 | uint32 | treeSize, size of the tree in bytes, at most 1022 |
| 24 | uint32 | originalSize, size of the decompressed line data |
| 28 | treeSize bytes | Tree, as int16 values |
| 28 + treeSize | | Compressed bits, most significant bit first, padded to 4 bytes |

Decompression gives the line mask and the changes as above. The root of the tree is its last
value:

```
p = last index of tree
while output is shorter than originalSize:
    if next bit is 1:
        if tree[p] >= 0:  output tree[p] & 0xFF;  p = last index
        else:             p = p + tree[p] / 2
    else:
        p = p - 1
        if tree[p] >= 0 and tree[p] & 0x100:
                          output tree[p] & 0xFF;  p = last index
```

Negative values are always even. Check that `p` stays inside the tree.

To write a tree, put the root at the end and work backwards. For a node at position `p`:

- A leaf is `symbol | 0x100`.
- For an inner node, write the left subtree at `p - 1`. Let `t` be the number of values it
  takes. If the right child is a leaf, store its symbol at `p`, without 0x100. Otherwise
  store `-(t + 1) * 2` at `p` and write the right subtree at `p - 1 - t`.

Bit 0 means left and 1 means right.

### 11.4 RAST

Written by Atari ST programs. This follows RECOIL alone. The chunk comes directly **after**
the body, sometimes without the pad byte before it and outside the FORM. It is a list of
records, in any order:

| Type | Field |
|------|-------|
| uint16 | Row |
| uint16[2^nPlanes] | Palette from this row on |

Colors have the bits `0000 rRRR gGGG bBBB`. On an STE the lowercase bit is the least
significant bit of the component, so the 4-bit value is `(n & 7) << 1 | n >> 3`. On an ST it
is unused, and the components have 3 bits.

## 12. Color cycling

Paint programs could animate an image by rotating part of the palette. The pixels don't
change. Each range has a list of palette entries, a direction and a speed. The chunks
describe an effect to play, and the still image is right without them.

### 12.1 CRNG

Deluxe Paint, 8 bytes. There is one chunk per range, and files usually have 4 to 16 of them,
most unused.

| Offset | Type | Field | Meaning |
|-------:|------|-------|---------|
| 0 | int16 | pad | 0 |
| 2 | int16 | rate | 16384 is 60 steps per second. Other values are proportional. |
| 4 | int16 | flags | Bit 0: active. Bit 1: reverse. |
| 6 | uint8 | low | First palette entry |
| 7 | uint8 | high | Last palette entry |

A range cycles if bit 0 is set, `rate` isn't 0 and it has more than one entry. `low` should
not be above `high`. This library swaps them if it is. The specification warns that one
program always sets bit 0 and uses a rate of 36 for ranges that don't cycle.

### 12.2 CCRT

Commodore Graphicraft, 14 bytes.

| Offset | Type | Field | Meaning |
|-------:|------|-------|---------|
| 0 | int16 | direction | 0 stopped, 1 forward, -1 reverse |
| 2 | uint8 | start | First palette entry |
| 3 | uint8 | end | Last palette entry |
| 4 | int32 | seconds | Time between steps |
| 8 | int32 | microseconds | Added to seconds |
| 12 | int16 | pad | 0 |

### 12.3 DRNG

Deluxe Paint IV. The entries of a range don't have to be adjacent, and it can hold colors
that aren't in the palette. Deluxe Paint wrote `CRNG` for ranges that don't need this.

| Offset | Type | Field | Meaning |
|-------:|------|-------|---------|
| 0 | uint8 | min | Lowest cell |
| 1 | uint8 | max | Highest cell |
| 2 | int16 | rate | As in CRNG |
| 4 | int16 | flags | Bit 0: active. Bit 2: reserved, 0. |
| 6 | uint8 | ntrue | Number of color records |
| 7 | uint8 | nregs | Number of register records |
| 8 | 4 bytes each | | Color records: uint8 cell, red, green, blue |
| 8 + 4 * ntrue | 2 bytes each | | Register records: uint8 cell, uint8 palette entry |

A range is a ring of cells. A color record puts a fixed color in a cell. A register record
ties a cell to a palette entry: the cell starts with that entry's color, and the entry shows
whatever the cell holds. Each step moves the contents of all cells forward by one. There is
no reverse flag.

The specification gives this example, where `[1]` and `[2]` are palette entries:

```
[1] [orange] [blue] [2] [green] [yellow]

step 0   entry 1 = its own color     entry 2 = its own color
step 1   entry 1 = yellow            entry 2 = blue
step 2   entry 1 = green             entry 2 = orange
step 3   entry 1 = color of 2        entry 2 = color of 1
step 4   entry 1 = blue              entry 2 = yellow
step 5   entry 1 = orange            entry 2 = green
step 6   as step 0
```

Two points are open, because no file with this chunk was available:

- Whether `cell` counts from 0 or from `min`. The specification calls it "where the color or
  register appears within the range". This library counts from 0 at `min`.
- What a cell without a record holds.

### 12.4 Rotation

Forward moves each color to the next higher entry, and the color in the last entry to the
first. For a range of `n` entries starting at `low`, after `step` steps:

```
forward:  palette[low + i] = original[low + (i - step) mod n]
reverse:  palette[low + i] = original[low + (i + step) mod n]
```

where `mod` gives a result from 0 to `n - 1`.

For timing, add `rate` to a counter 60 times per second. Each time it reaches 16384,
subtract 16384 and do one step. The specification gives rates in steps per second. Amiga
programs worked once per displayed frame, so on a 50 Hz PAL machine the same rate probably
ran slower.

Where ranges overlap, the result depends on the program. The format doesn't define it.

In an Extra HalfBrite image, the upper 32 entries follow the lower ones. A transparent color
stays with its palette entry and doesn't move.

## 13. Other chunks

### 13.1 TINY: thumbnail

Deluxe Paint. A uint16 width and a uint16 height, followed by pixels in the same layout and
with the same `nPlanes`, compression and palette as the main image. The files in this
repository have 80x50 thumbnails.

Whether it has a mask plane when the main image does is unclear. Deark assumes not, based on
few files. This library assumes it does.

### 13.2 GRAB: hotspot

Two int16, x and y, relative to the top left corner. It is the point that a brush or mouse
pointer is held by.

### 13.3 DPI: resolution

The ID is `"DPI "`. Two uint16, horizontal and vertical dots per inch.

### 13.4 DEST: plane mapping

Tells how to draw the image into a bitmap with more planes. 8 bytes:

| Offset | Type | Field | Meaning |
|-------:|------|-------|---------|
| 0 | uint8 | depth | Number of planes in the destination |
| 1 | uint8 | pad | 0 |
| 2 | uint16 | planePick | Bit `p` set: destination plane `p` gets the next plane of the image |
| 4 | uint16 | planeOnOff | For planes not picked: the bit to fill plane `p` with |
| 6 | uint16 | planeMask | Bit `p` clear: leave destination plane `p` unchanged |

Without this chunk, planePick and planeMask are both `2^nPlanes - 1`. Most readers ignore
it.

### 13.5 SPRT: sprite

One uint16, the priority of a sprite. 0 is in front.

### 13.6 Text

`NAME` (title), `AUTH` (author), `(c) ` (copyright), `ANNO` (comment) and `TEXT` hold plain
text. The length is the chunk size. Some writers add a zero byte, which isn't part of the
text. The encoding isn't stored. IFF defines ASCII, and Amiga programs used ISO 8859-1.
`ANNO` can occur more than once.

### 13.7 XBMI: picture type

Three uint16: the type, then horizontal and vertical dots per inch. Types are 0 palette, 1
gray, 2 RGB, 3 RGBA, 4 CMYK, 5 CMYK and alpha, and 6 black and white with 1 as black. For
types 2 to 5, each component has `nPlanes` divided by the number of components bits.

### 13.8 CLUT: lookup table

264 bytes: a uint32 type, a reserved uint32 and a table of 256 bytes that maps 8-bit values
to new ones. Types are 0 for all components, 1 red, 2 green, 3 blue, 4 hue and 5 saturation.

### 13.9 CMYK and CNAM: color details

`CMYK` is a second palette with 4 bytes per color: cyan, magenta, yellow and black. `CNAM`
names colors: a uint16 first entry, a uint16 last entry, then one zero-terminated string for
each.

### 13.10 Chunks that can be skipped

| ID | Content |
|----|---------|
| `DPPS` | Undocumented Deluxe Paint state. 110 bytes in the files in this repository. |
| `DPPV` | Deluxe Paint II perspective settings |
| `PRVW` | A preview, holding the chunks of a small ILBM |
| `EPSF` | The image as PostScript. Four int16 for the bounding box, then text. |
| `XSSL` | Marks a 3-D image for X-Specs glasses |
| `DCOL` | Direct color, unofficial |
| `JUNK` | Unused space |

Two Amiga video adapters, HAM-E and DCTV, hid their own encodings in images that look like
ordinary ones. The first row holds a signature. These images decode without error but look
like noise. Deark and RECOIL can detect them.

## 14. RGBN and RGB8

Turbo Silver and Imagine by Impulse. The chunks are those of ILBM, with a different `BODY`.
`BMHD` has compression 4, and `nPlanes` 13 for `RGBN` or 25 for `RGB8`. A `CAMG` is
required, but its HAM and Extra HalfBrite bits don't apply.

The body is a list of runs. Runs continue from one row to the next.

| Form | Entry | Color | Genlock bit | Count |
|------|-------|-------|-------------|-------|
| `RGBN` | uint16 | Bits 4-15, 4 bits each for red, green and blue | Bit 3 | Bits 0-2 |
| `RGB8` | uint32 | Bits 8-31, 8 bits each for red, green and blue | Bit 7 | Bits 0-6 |

If the count is 0, a uint8 count follows. If that is 0 too, a uint16 count follows. `RGB8`
files from Impulse's programs always have the count in the entry.

A set genlock bit marks a pixel where external video shows through. For a brush, it means
the pixel is transparent.

## 15. Decoding

1. Check `FORM` and the form type.
2. Read chunks. Keep the last `BMHD`, `CMAP` and `CAMG`, and any optional chunks. Skip
   unknown ones.
3. At `BODY` or `ABIT`, stop and check the header:
   - `BMHD` was present, and width and height aren't 0.
   - `width * height` is within a limit you choose. Both can be 65535, which needs 4 GB at
     one byte per pixel.
   - `nPlanes`, masking and compression are supported. `PBM ` has 8 planes and no mask.

   A file with `nPlanes` 0, or one that ends without a body, has no image. If it has a
   `CMAP`, return the palette or report an error that says so.
4. Choose the mode ([section 10](#10-from-pixel-values-to-colors)) and build the palette:
   read or generate it, convert 4-bit components, then add the Extra HalfBrite colors.
5. For each row, read and decompress `nPlanes` plane rows and the mask row, and combine the
   bits. For ACBM, read all planes first. For compression 2, decompress all planes first.
6. Apply per-line palette changes, then convert the row to colors.
7. Continue after the body if you want chunks stored there. The image is complete, so an
   error here doesn't need to fail the decode.

Some checks that matter for untrusted files:

- A count or index in the file can point past the end of the data. This applies to `DRNG`
  records, `VDAT` offsets, `PCHG` counts and trees, and palette entry numbers.
- If the body ends early, the file is truncated. Extra data at the end of the body is
  harmless.
- A `TINY` size is as untrusted as the one in `BMHD`.

## 16. Encoding

A file that every reader accepts:

1. `FORM`, size and `ILBM`. Fill in the size at the end.
2. `BMHD`. Set `pad` to 0, `x` and `y` to 0, the aspect to 1:1 or the real one, and the page
   to the size of the image. Set transparentColor to 0 if masking is 0 or 1.
3. `CMAP` with 2^nPlanes colors, or 16 for HAM6, 64 for HAM8 and 32 for Extra HalfBrite.
   Store 8-bit components. Widen 4-bit ones to `0xNN`, so that they aren't mistaken for the
   old form.
4. `CAMG` if the image is HAM or Extra HalfBrite, with 0x0800 or 0x0080. Add HIRES and LACE
   to match the resolution if the file is meant for an Amiga.
5. All optional chunks.
6. `BODY` with compression 0 or 1. Write padding bits as 0. Compress every plane row on its
   own.
7. A zero byte after every chunk with an odd size. It counts towards the FORM size, but not
   towards the chunk size.

For ByteRun1, use a repeat for three or more equal bytes. For two equal bytes, use a repeat,
except between two literal runs, where extending the literal is shorter. Don't write the
control byte 128, since some decoders stop at it. Compression makes noisy images slightly
larger. Compression 0 is then the better choice.

For 256-color images, `PBM ` is simpler to write. ILBM with 8 planes is more widely
supported.

## 17. Behavior of this library

The package at the root of this repository decodes `ILBM` and `ACBM` with 1 to 8, 24 and 32
planes, and `PBM ` with 8. Where the format leaves a choice, it does the following.

- **Container.** The file must start with `FORM`. `LIST`, `CAT ` and nested FORMs aren't
  read. A missing last pad byte and up to 7 stray bytes are accepted. A chunk that runs past
  the FORM before or at the body is an error.
- **Chunks after the body.** `BMHD`, `CMAP` and `CAMG` are ignored there. Other known chunks
  are read. Damage after the body isn't an error.
- **Palette files.** A file without a body or with `nPlanes` 0 is an error, even if it has a
  `CMAP`.
- **Limits.** 2^24 pixels per image, and 1 MiB per chunk other than the body. A larger
  `BMHD`, `CMAP` or `CAMG` is an error, and other larger chunks are skipped.
- **CAMG.** HAM and Extra HalfBrite need the bit and the right number of planes. A file
  without `CAMG` is always an ordinary image. The test for garbage in the upper word isn't
  made.
- **CMAP.** 4-bit palettes are detected by their low nibbles, and only if some byte isn't 0.
  Bit 7 of the BMHD pad byte is ignored.
- **ByteRun1.** The body is read as one stream, so runs can cross rows.
- **Masking.** Masking 3 is treated as 0. Transparent colors are ignored for HAM and deep
  images.
- **CRNG.** A rate of 36 counts as inactive.
- **DRNG.** Cells count from 0 at `min`. A cell without a record holds the color of palette
  entry `min + cell`, or black if there is none, but doesn't show it anywhere. A chunk with
  neither kind of record is an ordinary range from `min` to `max`. A chunk that is too short
  for its records is ignored.
- **TINY.** A damaged thumbnail, or one with more pixels than the image, is left out without
  an error.
- **Cycling.** Where ranges overlap, the later chunk wins.
- **Not supported.** Compression 2, the per-line palettes, `RGBN` and `RGB8`. Images with
  per-line palettes decode with the palette from `CMAP`.

## 18. Corrections to other descriptions

- **PCHG header.** The Amiga developer CD and the AmigaOS wiki have version 0.6 of the text,
  dated November 1991. Its header has the fields TreeSize, Reserved and OriginalSize, which
  the final version dropped or moved. It says that bit 0 of the line mask is row StartLine,
  without saying which end bit 0 is. Read as the least significant bit, this puts the changes
  on the wrong rows. The final version says that it is bit 31 of the first value. The sample
  files by the format's author, the author's library and Netpbm use the header in section
  11.3.
- **HAM control bits.** The appendix of the specification and Wikipedia write "10" for blue
  and "01" for red. They list the lower plane first. As a number, blue is 1 and red is 2.
- **Control byte 128.** Wikipedia says to stop decompressing. The specification says to do
  nothing and go on.
- **Rows and compression.** Wikipedia says that a row is compressed as a whole and not each
  plane. The specification compresses each plane row on its own.
- **Extra HalfBrite and HAM without CAMG.** The specification assumes HAM for all images
  with 6 planes. See section 7 for a better guess.
- **CLUT, DPPV and other proposals.** These were registered by their authors. That doesn't
  mean that other programs read them.

## 19. Test vectors

### 19.1 ByteRun1

```
Packed:    FE AA 02 80 00 2A FD AA 03 80 00 2A 22 F7 AA
Unpacked:  AA AA AA 80 00 2A AA AA AA AA 80 00 2A 22 AA AA AA AA AA AA AA AA AA AA
```

### 19.2 HAM6

A row of 4 pixels, with palette entry 0 as 00 00 00 and entry 1 as FF 88 44. The plane rows,
from plane 0 to plane 5, are:

```
E0 00
60 00
40 00
40 00
50 00
30 00
```

| Pixel | Value | Control | Data | Color |
|------:|-------|--------:|-----:|-------|
| 0 | 0x01 | 0 | 1 | FF 88 44 |
| 1 | 0x1F | 1 | 15 | FF 88 FF |
| 2 | 0x23 | 2 | 3 | 33 88 FF |
| 3 | 0x30 | 3 | 0 | 33 00 FF |

### 19.3 Vertical run-length

A plane 32 pixels wide and 3 rows high. The data of the `VDAT` chunk:

```
00 04 03 FD AA AA 11 11 22 22 33 33
```

The offset is 4, so there are 2 commands: 03 repeats AAAA three times, and FD copies three
words. The first column is AAAA in all rows, and the second is 1111, 2222, 3333. The rows
are:

```
AA AA 11 11
AA AA 22 22
AA AA 33 33
```

### 19.4 PCHG

```
00 00 00 01 00 01 00 03 00 02 00 01 00 11 00 02 00 00 00 03
A0 00 00 00
01 01 1F 00 10 F0
01 00 10 0F
```

The mask covers rows 1 to 3 and has bits for rows 1 and 3. Row 1 sets entry 1 to FF 00 00
and entry 17 to 00 FF 00. Row 3 sets entry 1 to 00 00 FF.

### 19.5 PCHG Huffman

The tree, with 7 values. Symbols are the letters a to e, 0x61 to 0x65:

```
01 64 00 65 01 63 FF FC 01 61 00 62 FF FA
```

It gives the codes a = 00, b = 01, c = 10, d = 110 and e = 111. The compressed data

```
1B 70 00 00
```

with originalSize 5 decompresses to `abcde`.

### 19.6 Complete file

[testdata/gen-1plane-byterun1.iff](testdata/gen-1plane-byterun1.iff), 74 bytes. It has 17x5
pixels, one plane, ByteRun1 and no palette:

```
0000  46 4F 52 4D 00 00 00 42 49 4C 42 4D 42 4D 48 44
0010  00 00 00 14 00 11 00 05 00 00 00 00 01 00 01 00
0020  00 00 01 01 00 11 00 05 42 4F 44 59 00 00 00 19
0030  03 55 55 00 00 03 AA AA 80 00 03 55 55 00 00 03
0040  AA AA 80 00 03 55 55 00 00 00
```

Each row is 4 bytes, `(17 + 15) / 16 * 2`. The body has 25 bytes, so a pad byte follows.
Rows, with `#` for 1, which is white:

```
.#.#.#.#.#.#.#.#.
#.#.#.#.#.#.#.#.#
.#.#.#.#.#.#.#.#.
#.#.#.#.#.#.#.#.#
.#.#.#.#.#.#.#.#.
```

### 19.7 Sample files

[testdata](testdata) holds files for most of the features above, and
[testdata/fixtures-ilbm.txt](testdata/fixtures-ilbm.txt) says what they cover.
[testdata/golden-ilbm.txt](testdata/golden-ilbm.txt) compares the results with FFmpeg.

## 20. References

Specifications:

- [ILBM IFF Interleaved Bitmap](http://wiki.amigaos.net/wiki/ILBM_IFF_Interleaved_Bitmap),
  with the descriptions of `CLUT`, `CMYK`, `CNAM`, `DPI`, `DPPV`, `DRNG`, `EPSF`, `XBMI`,
  `XSSL` and the draft of `PCHG`
- [EA IFF 85](http://wiki.amigaos.net/wiki/EA_IFF_85_Standard_for_Interchange_Format_Files),
  the container
- [ACBM](http://wiki.amigaos.net/wiki/ACBM_IFF_Amiga_Continuous_Bitmap)
- [RGBN and RGB8](http://wiki.amigaos.net/wiki/RGBN_and_RGB8_IFF_Image_Data)
- [PCHGLib 1.4](http://aminet.net/package/dev/misc/PCHGLib14), with the final `PCHG`
  specification, source code and sample files

Decoders:

- [FFmpeg](https://github.com/FFmpeg/FFmpeg/blob/master/libavcodec/iff.c)
- [Netpbm
  ilbmtoppm](https://sourceforge.net/p/netpbm/code/HEAD/tree/trunk/converter/ppm/ilbmtoppm.c),
  for `PCHG`, `SHAM` and `CTBL`
- [Deark](https://github.com/jsummers/deark/blob/master/modules/ilbm.c), for compression 2,
  `SHAM` and detection of unusual files
- [RECOIL](https://github.com/pfusik/recoil/blob/master/recoil.fu), for compression 2,
  `PCHG`, `SHAM`, `CTBL`, `BEAM` and `RAST`

Overviews:

- [Wikipedia: ILBM](https://en.wikipedia.org/wiki/ILBM)
- [Archive Team: ILBM](http://fileformats.archiveteam.org/wiki/ILBM)
- [Picture file formats](http://www.textfiles.com/programming/FORMATS/pix_fmt.txt), by Bob
  Montgomery, 1990
