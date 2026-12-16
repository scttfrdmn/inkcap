---
layout: post
title: Typesetting math in pure Go
description: How inkcap typesets Markdown math without LaTeX or a browser, and the bugs between a TeX engine and a PDF page.
---

inkcap turns Markdown into a typeset PDF from one static Go binary. Math was the
feature most likely to break that. The usual routes both bring a large
dependency: a TeX installation (pandoc with XeLaTeX), or a headless browser
running KaTeX or MathJax (md-to-pdf and its relatives). Either way the PDF tool
stops being one file.

It doesn't have to be that way. [tdewolff/canvas](https://github.com/tdewolff/canvas),
the Go vector graphics library inkcap draws with, can typeset a formula through
[star-tex](https://sr.ht/~sbinet/star-tex/), a TeX engine written in Go. This
post covers what it took to get from "`canvas.ParseLaTeX` exists" to formulas
that sit properly in a line of text.

[![A page of formulas typeset by inkcap]({{ '/assets/img/showcase-math.png' | relative_url }})]({{ site.repo }}/raw/main/docs/showcase/math.pdf)

## The pipeline

1. **Find the math.** inkcap reads the syntax GitHub renders: `$x^2$` and
   ``$`x^2`$`` inline, a pair of double dollars for display, and ```` ```math ````
   fences. Dollar signs are also money, so a heuristic leaves `$5 and $10` alone.
   It's harder than it looks, because `$2\pi i\xi$` starts with a digit too.
2. **Translate to plain TeX.** star-tex runs plain TeX, not LaTeX, while
   Markdown math is written for KaTeX and MathJax. A short preamble defines the
   common LaTeX commands (`\mathbf`, `\text`, `\operatorname`, `\dfrac`,
   `\binom` and a few more) in plain TeX terms. Environments such as `pmatrix`,
   `cases` and `aligned` are rewritten to `\pmatrix`, `\cases` and `\eqalign`
   before TeX sees them.
3. **Typeset.** star-tex writes DVI, and canvas turns the DVI into a vector path
   drawn with the Latin Modern fonts it carries.
4. **Place.** The path goes into the paragraph as an inline object, scaled to
   the surrounding text size. Lines break and justify around it as if it were a
   word.

If TeX rejects a formula, inkcap prints the source in code style and warns. It
doesn't fail the document.

## The bugs, in the order they showed up

### A matrix that crashed the decoder

The first formula with a matrix failed with `bad command: stack is empty at
position 172`. canvas's DVI decoder read 10–13 operand bytes for the `y1`–`y4`
opcodes instead of 1–4, which threw the rest of the byte stream out of step.
Two neighbouring opcode ranges (`fnt` and `xxx`) also overlapped. I checked the
fix against the DVI format in *TeX: The Program* (§585), and it's merged
upstream as [canvas#398](https://github.com/tdewolff/canvas/pull/398).

### TeX's log inside the PDF

When a formula failed, canvas printed TeX's whole log to standard output.
inkcap can write its PDF to standard output (`inkcap - > out.pdf`), so one bad
formula would have spliced a TeX log into the PDF. canvas now returns the log in
the error instead ([canvas#399](https://github.com/tdewolff/canvas/pull/399),
merged).

### Where is the baseline?

A formula has to sit on the text baseline, like the words around it. canvas
puts a path's origin at the first character it draws. For `x^2` that's the x,
which is on the baseline. For `\frac{a}{b}` it's the a, raised above the
fraction bar, and for `\sum` it's a big operator that hangs below the line. So
formulas jumped up or down depending on how they started.

The fix is a small trick on inkcap's side. Every formula is typeset after a
period and a little space:

```go
const baseRef = `.\kern2pt `
```

A period sits on the baseline and is drawn as a single contour. After
typesetting, inkcap splits the path into contours, checks that the first is a
small dot at y = 0, drops it, and shifts the rest to x = 0. Whatever the formula
starts with, its origin is now on the baseline.

### Subscripts cut off

Next, everything below the baseline disappeared: subscripts, descenders and
denominators. canvas drew the path into a canvas that started at the origin, so
anything at y < 0 was cropped. What was left then sat on the baseline instead of
hanging below it. [canvas#400](https://github.com/tdewolff/canvas/pull/400)
draws with the path's full bounds and records how far the object extends below
the baseline, so the line can make room.

### The missing g

`\log x` came out with a speck where the g should be, as did `\arg`, `\deg` and
any `\text{…}` containing a g. An upright g was 0.55 mm wide where it should
have been about 1.7 mm. The cause is the font: in `lmroman10regular`, the g
loads with an empty outline. The 9 pt and 12 pt design sizes have a correct g.
[canvas#401](https://github.com/tdewolff/canvas/pull/401) is a contained
workaround. When a glyph's outline comes out empty, it is drawn from the next
closest design size. The root cause, in the font reader or in how the font file
was converted, is still open.

### A 500-character line

TeX reads its input a line at a time into a fixed buffer of 500 characters. inkcap's preamble started as one long line, and once it
grew past that, every formula failed. Now the preamble has one definition per
line, and a long formula is broken into lines of at most 200 characters, at a
space or before a control sequence. In math mode a newline is just a space to
TeX, so this changes nothing in the output.

### Accents beside their letters, and fat parentheses

Building a sample gallery turned up two more. `\hat f` put the hat about one
character to the left of the f, and tall parentheses from `\left(` reached into
the matrix they enclosed:

![The same formulas before and after the fix: hats, tildes and bars now sit over their letters, and the parentheses are narrower]({{ '/assets/img/accents-before-after.png' | relative_url }})

TeX positions an accent as a box whose width comes from the font metrics.
canvas mapped TeX's accent characters to Unicode *combining* marks, which in
Latin Modern have zero width and are drawn to the left of their origin. Drawing
the spacing forms instead (U+02C6 for the hat, U+02DC for the tilde, U+00AF for
the bar) puts each accent where TeX expects it.

The parenthesis pieces were stretched 1.44 times in both directions to reach
the height TeX asked for, but their natural width already matched TeX's
metrics. So they came out 1.44 times too wide. Now they stretch vertically
only. Both fixes are in [canvas#408](https://github.com/tdewolff/canvas/pull/408).

## Tests

Each fix comes with a test that fails without it. Most are one line of TeX and
a measurement. The accent test, for example, typesets `\hat a`, `\tilde a` and
the other common accents, splits the ink into accent and letter, and checks
that each accent is centred over its letter.

## Where it stands

Two of the fixes are merged upstream, and the rest are open pull requests.
Until they land, inkcap builds against a [fork](https://github.com/scttfrdmn/canvas)
that carries them. The plan is to drop the fork once upstream has everything.

There are limits. This is plain TeX with a LaTeX-flavoured preamble, not LaTeX.
There is no blackboard-bold font, so `\mathbb{R}` comes out bold. Environments
beyond the rewritten ones are rejected, and their source is shown instead. On
the other hand, the binary has no dependencies, and the page of formulas above
renders in about a quarter of a second. That's under a tenth of the time
pandoc with XeLaTeX takes on the same machine ([measured]({{ site.repo }}#how-it-compares)).

Thanks to Taco de Wolff for canvas and to the star-tex authors for a TeX engine
in Go. None of this would exist without them.

To try it, `go install github.com/scttfrdmn/inkcap/cmd/inkcap@latest`, or
see the [README]({{ site.repo }}#install) for Homebrew, Scoop, Docker and
packages.
