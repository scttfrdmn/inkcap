---
layout: post
title: Why our PDFs weren't reproducible
description: Same Markdown, same binary, different bytes. The three causes were a timestamp, a map iteration, and a clock inside every embedded font.
---

Rendering the same Markdown twice with the same binary should give the same
bytes. When it does, you can commit generated PDFs without noise in every diff,
cache them by content, check in CI that a checked-in PDF is up to date, and use
them in reproducible builds. inkcap's PDFs didn't come out the same. There were
three causes, and each was harder to find than the one before.

## 1. The creation date

The first cause was the obvious one. A PDF records when it was made, and
canvas, the library inkcap draws with, always wrote `time.Now()` with no way to
change it. [canvas#406](https://github.com/tdewolff/canvas/pull/406) adds
`pdf.Options.CreationDate`. Its zero value keeps the current time, so existing
callers are unaffected. inkcap fills it from
[`SOURCE_DATE_EPOCH`](https://reproducible-builds.org/docs/source-date-epoch/),
the reproducible-builds convention:

```sh
SOURCE_DATE_EPOCH=$(git log -1 --format=%ct) inkcap -o guide.pdf guide.md
```

That fixed the date, but the files still differed.

## 2. A tie broken by map order

Diffing two renders showed glyph IDs and font resource names coming out in a
different order from run to run. In Go, that usually means a loop over a map,
because Go deliberately randomises map iteration order.

The map was in canvas's font lookup. Superscripts, such as footnote numbers,
are set one weight heavier than the text, so Regular text asks for SemiBold.
inkcap loads the Regular and Bold weights but no SemiBold, so `FontFamily.Face` picks the
closest loaded style by looping over a map of the loaded fonts. SemiBold is
exactly as far from Regular as from Bold. The tie went to whichever came first
in the loop, so the footnote numbers were Regular on some runs and Bold on
others.

[canvas#405](https://github.com/tdewolff/canvas/pull/405) breaks ties toward the
lighter style, so SemiBold becomes Regular with faux bold, every time. Its test
asks for SemiBold 50 times and expects the same answer each time. Before the
fix, the chance of 50 random picks agreeing was about 2⁻⁴⁹.

## 3. A clock inside every font

Now five renders in a row matched, and the test passed. Under `go test -race`
it still failed, but not every time.

The race detector makes everything slower, and that was the clue. Renders made
within the same second matched, and renders on either side of a second boundary
didn't. Something was reading the clock.

That something was [tdewolff/font](https://github.com/tdewolff/font), which
canvas uses to subset and embed fonts. `SFNT.Write` stamps `time.Now()` into
the `modified` field of the font's `head` table. On its own, that would change
a few bytes inside the embedded font. But canvas derives each font's subset tag
from a CRC32 of the font program. The subset tag is the six-letter prefix in
names like `QXCQYR+IBMPlexSerif-Regular`, and it appears wherever the font is
referenced. So every new second gave a new font program, a new tag, and
different bytes throughout the file.

[tdewolff/font#11](https://github.com/tdewolff/font/pull/11) writes the source
font's own date instead. Until that's merged, inkcap's fork of canvas puts the
source date back after writing, then recomputes the `head` table checksum and
the whole-font `checkSumAdjustment`, so the embedded font stays valid.

## The test

inkcap's `TestReproducibleOutput` renders a document with a table of contents,
a footnote, a link, math, code, a table, an alert and an image. It checks that
the fixed date is in the PDF, renders five more times, then waits 1.1 seconds
and renders once more. All seven must be byte-identical.

The wait is what catches the font clock. Without it, the test passes on a fast
machine and fails only when a run happens to cross a second boundary. That's
exactly how the bug hid in the first place.

## What it buys

inkcap's [sample gallery]({{ site.repo }}/tree/main/docs/showcase) is
rendered by a script with a fixed `SOURCE_DATE_EPOCH`. The PDFs are committed to
the repository and only change when the output really does. Of the three tools
in the [comparison]({{ site.repo }}#how-it-compares), inkcap was the only one
whose output was byte-identical across runs, with `SOURCE_DATE_EPOCH` set for
all three.

Two lessons, both general:

- **Two runs in a row prove little.** Anything that reads a clock needs a run
  on the far side of a clock tick.
- **"Pick the closest" over a Go map needs a tie-break.** Map order is random by
  design, so any choice that depends on it is random too.
