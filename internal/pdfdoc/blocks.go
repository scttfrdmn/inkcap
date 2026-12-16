package pdfdoc

import (
	"image"
	"image/color"
	"strconv"
	"strings"

	"github.com/scttfrdmn/canvas"
	"golang.org/x/text/width"
)

// ---------------------------------------------------------------------------
// inline text plumbing
// ---------------------------------------------------------------------------

func buildText(runs []Run, w float64, halign canvas.TextAlign, opts *canvas.TextOptions) *canvas.Text {
	if len(runs) == 0 {
		return nil
	}
	rt := canvas.NewRichText(runs[0].Face)
	for _, r := range runs {
		if r.Math != nil {
			rt.SetFace(r.Face)
			rt.WritePath(r.Math, r.Face.Fill.Color, canvas.Baseline)
			continue
		}
		if r.SVG != nil {
			rt.SetFace(r.Face)
			rt.WriteCanvas(r.SVG, canvas.FontMiddle)
			continue
		}
		if r.Img != nil {
			rt.SetFace(r.Face)
			rt.WriteImage(r.Img, r.ImgRes, canvas.FontMiddle)
			continue
		}
		rt.WriteFace(r.Face, r.Text)
	}
	return rt.ToText(w, 0, halign, canvas.Top, opts)
}

// extractLines recovers the broken lines from a laid-out Text as run lists.
// This is the hinge that makes paragraph splitting possible: canvas does the
// Knuth-Plass break, we read the result back out and can re-flow any suffix.
func extractLines(t *canvas.Text) [][]Run {
	var out [][]Run
	if t == nil {
		return out
	}
	t.WalkLines(func(_ float64, spans []canvas.TextSpan) {
		var rs []Run
		for _, s := range spans {
			if !s.IsText() || s.Text == "" {
				continue
			}
			rs = append(rs, Run{Face: s.Face, Text: s.Text})
		}
		out = append(out, rs)
	})
	return out
}

// joinLines re-flattens a slice of lines back into a run list, restoring the
// inter-line space that the line breaker consumed and merging adjacent runs
// that share a face.
//
// A line ended by a hard break keeps its "\n" in the extracted text. No space
// is added after one (the break already separates the lines), and a trailing
// "\n" on the final line is dropped: otherwise canvas lays out an extra empty
// line, a k-line prefix measures as k+1 lines, and fitLines can never fit one.
func joinLines(lines [][]Run) []Run {
	var out []Run
	for i, ln := range lines {
		if i > 0 && len(out) > 0 && len(ln) > 0 && !strings.HasSuffix(out[len(out)-1].Text, "\n") {
			out[len(out)-1].Text += " "
		}
		for _, r := range ln {
			if n := len(out); n > 0 && out[n-1].Face == r.Face {
				out[n-1].Text += r.Text
				continue
			}
			out = append(out, r)
		}
	}
	if n := len(out); n > 0 {
		out[n-1].Text = strings.TrimSuffix(out[n-1].Text, "\n")
		if out[n-1].Text == "" {
			out = out[:n-1]
		}
	}
	return out
}

const (
	zwsp = '\u200B' // zero-width space: an invisible optional break
	shy  = '\u00AD' // soft hyphen: an optional break shown as "-" when used
)

// lineCuts maps each laid-out line back to the rune offset in the runs' text
// where it starts; cuts[len(lines)] is the end of the text. With these, a split
// cuts the ORIGINAL runs (faces, links, soft hyphens and zero-width spaces
// intact) instead of rebuilding text from the laid-out spans, which can't tell
// whether a line ended at a space, a zero-width space or a soft hyphen.
// Returns nil if the lines can't be aligned (e.g. runs holding images).
func lineCuts(runs []Run, lines [][]Run) []int {
	var src []rune
	for _, r := range runs {
		if r.Img != nil || r.SVG != nil || r.Math != nil {
			return nil
		}
		src = append(src, []rune(r.Text)...)
	}
	isSep := func(r rune) bool { return r == ' ' || r == '\t' || r == zwsp || r == shy }
	pos := 0
	cuts := make([]int, 0, len(lines)+1)
	for i, ln := range lines {
		if i > 0 {
			for pos < len(src) && isSep(src[pos]) {
				pos++
			}
		}
		cuts = append(cuts, pos)
		for _, r := range []rune(plainText(ln)) {
			// unused optional breaks inside the line are absent from its text
			for pos < len(src) && src[pos] != r && (src[pos] == zwsp || src[pos] == shy) {
				pos++
			}
			switch {
			case pos < len(src) && src[pos] == r:
				pos++
			case r == '-' && pos < len(src) && src[pos] == shy:
				pos++ // a soft hyphen used as the line's break
			default:
				return nil
			}
		}
	}
	return append(cuts, len(src))
}

// cutRuns returns runs restricted to the rune range [from, to), keeping each
// run's face and link.
func cutRuns(runs []Run, from, to int) []Run {
	var out []Run
	off := 0
	for _, r := range runs {
		rs := []rune(r.Text)
		a, b := max(from-off, 0), min(to-off, len(rs))
		if a < b {
			c := r
			c.Text = string(rs[a:b])
			out = append(out, c)
		}
		off += len(rs)
	}
	return out
}

// headRuns is the first part of a split: runs up to cut, with the line break
// it ends on made explicit. Trailing spaces, zero-width spaces and a hard-break
// newline are dropped, and a trailing soft hyphen becomes a real "-", since it
// was the break and must still show once the head is laid out on its own.
func headRuns(runs []Run, cut int) []Run {
	out := cutRuns(runs, 0, cut)
	for n := len(out); n > 0; n = len(out) {
		t := strings.TrimRight(out[n-1].Text, " \t\n\u200B")
		if strings.HasSuffix(t, "\u00AD") {
			t = strings.TrimSuffix(t, "\u00AD") + "-"
		}
		if t != "" {
			out[n-1].Text = t
			break
		}
		out = out[:n-1]
	}
	return out
}

// splitAt returns the head and tail run lists for breaking after line k,
// cutting the original runs where possible and falling back to rebuilding
// from the laid-out lines.
func splitAt(runs []Run, lines [][]Run, cuts []int, k int) (head, tail []Run) {
	if cuts != nil {
		return headRuns(runs, cuts[k]), cutRuns(runs, cuts[k], cuts[len(cuts)-1])
	}
	return joinLines(lines[:k]), joinLines(lines[k:])
}

// fitLines finds the largest k such that the first k lines are no taller than
// avail. Binary search: each probe is one relayout, so O(log n) layouts.
func fitLines(runs []Run, lines [][]Run, cuts []int, w, avail float64, halign canvas.TextAlign, opts *canvas.TextOptions) int {
	lo, hi := 0, len(lines)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		head, _ := splitAt(runs, lines, cuts, mid)
		t := buildText(head, w, halign, opts)
		if t != nil && t.Height <= avail && t.Lines() <= mid {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo
}

// drawRuns paints a laid-out text and registers link rects for any span whose
// face is a known link face.
func drawRuns(r *Rctx, t *canvas.Text, x, y float64) {
	if t == nil {
		return
	}
	r.C.DrawText(x, y, t)
	if len(r.Links) == 0 {
		return
	}
	t.WalkSpans(func(sx, sy float64, span canvas.TextSpan) {
		uri, ok := r.Links[span.Face]
		if !ok {
			return
		}
		// WalkSpans reports the baseline y-up (-line.y); y here grows downward.
		m := span.Face.Metrics()
		r.Link(uri, x+sx, y-sy-m.Ascent, span.Width, m.Ascent+m.Descent)
	})
}

// ---------------------------------------------------------------------------
// Para
// ---------------------------------------------------------------------------

type Para struct {
	base
	Runs   []Run
	Align  canvas.TextAlign
	Opts   *canvas.TextOptions
	Orphan int // min lines to leave behind
	Widow  int // min lines to carry forward
}

func (p *Para) Measure(w float64) float64 {
	t := buildText(p.Runs, w, p.Align, p.Opts)
	if t == nil {
		return 0
	}
	return t.Height
}

func (p *Para) Split(w, avail float64) (Block, Block, bool) {
	t := buildText(p.Runs, w, p.Align, p.Opts)
	if t == nil {
		return nil, nil, true
	}
	if t.Height <= avail {
		return p, nil, true
	}
	// A paragraph carrying an inline image can't be line-split: extractLines /
	// joinLines rebuild runs from text spans only and would drop the image. Such
	// paragraphs are short by nature, so move the whole thing to the next page.
	if p.hasImage() {
		return nil, p, true
	}
	lines := extractLines(t)
	cuts := lineCuts(p.Runs, lines)
	k := fitLines(p.Runs, lines, cuts, w, avail, p.Align, p.Opts)

	// Orphan/widow control: don't leave fewer than Orphan lines behind, and
	// don't carry fewer than Widow lines forward. If either rule is violated
	// and can't be satisfied, push the whole paragraph to the next page.
	if k < p.Orphan || len(lines)-k < p.Widow {
		if len(lines) >= p.Orphan+p.Widow {
			k = len(lines) - p.Widow
			if k < p.Orphan {
				return nil, p, true
			}
			// re-verify the adjusted head still fits
			hr, _ := splitAt(p.Runs, lines, cuts, k)
			ht := buildText(hr, w, p.Align, p.Opts)
			if ht == nil || ht.Height > avail {
				return nil, p, true
			}
		} else {
			return nil, p, true
		}
	}
	if k == 0 {
		return nil, p, true
	}

	head, tail := *p, *p
	head.Runs, tail.Runs = splitAt(p.Runs, lines, cuts, k)
	head.after = 0
	tail.before = 0
	return &head, &tail, true
}

func (p *Para) hasImage() bool {
	for _, r := range p.Runs {
		if r.Img != nil || r.SVG != nil || r.Math != nil {
			return true
		}
	}
	return false
}

func (p *Para) Refs(reg map[*canvas.FontFace]int) []int { return refsIn(p.Runs, reg) }

func (p *Para) Draw(r *Rctx, x, y, w float64) {
	drawRuns(r, buildText(p.Runs, w, p.Align, p.Opts), x, y)
}

// ---------------------------------------------------------------------------
// Heading
// ---------------------------------------------------------------------------

type Heading struct {
	base
	Level int
	Runs  []Run
	Plain string
	Opts  *canvas.TextOptions
	Rule  bool   // hairline under the heading (H1/H2)
	ID    string // anchor name, the target of "#ID" links and TOC entries
	T     *Theme

	fromTOC bool // synthesised for the contents page; never listed in itself
}

func (h *Heading) text(w float64) *canvas.Text {
	return buildText(h.Runs, w, canvas.Left, h.Opts)
}

func (h *Heading) Measure(w float64) float64 {
	t := h.text(w)
	if t == nil {
		return 0
	}
	ht := t.Height
	if h.Rule {
		ht += pt(5)
	}
	return ht
}

// Headings never split; if one doesn't fit it moves down whole.
func (h *Heading) Split(w, avail float64) (Block, Block, bool) { return atomicSplit(h, w, avail) }

func (h *Heading) Refs(reg map[*canvas.FontFace]int) []int { return refsIn(h.Runs, reg) }

func (h *Heading) Draw(r *Rctx, x, y, w float64) {
	t := h.text(w)
	drawRuns(r, t, x, y)
	r.Outline(h.Plain, h.Level-1, y)
	r.Anchor(h.ID, x, y)
	if h.Rule && t != nil {
		ry := y + t.Height + pt(3)
		r.C.SetStrokeColor(h.T.Rule)
		r.C.SetStrokeWidth(0.25)
		r.C.MoveTo(x, ry)
		r.C.LineTo(x+w, ry)
		r.C.Stroke()
	}
}

// ---------------------------------------------------------------------------
// Code
// ---------------------------------------------------------------------------

// Code is a fenced block. Because the font is monospaced we can wrap by
// character count exactly, which preserves indentation instead of reflowing it
// away — a hanging indent marks the continuation.
type Code struct {
	base
	Lines [][]Run // logical source lines, already syntax-highlighted
	T     *Theme
	adv   float64 // advance width of one mono character
	lineH float64

	First   int    // line-number label of Lines[0]; survives a split
	Numbers bool   // draw line numbers (the fence's showLineNumbers, else the theme's)
	HL      []bool // parallel to Lines: highlighted ({2,4-6} in the fence); nil for none
	nums    *canvas.FontFace
}

// gutter is the width reserved for line numbers (zero when disabled).
func (c *Code) gutter() float64 {
	if !c.Numbers {
		return 0
	}
	digits := len(strconv.Itoa(c.First + len(c.Lines)))
	if digits < 2 {
		digits = 2
	}
	return float64(digits)*c.adv + c.T.CodePad
}

// visual returns the wrapped lines, and for each one the index in Lines of
// the source line it belongs to. A row whose index equals the previous row's
// is a wrapped continuation, which gets no number.
func (c *Code) visual(w float64) ([][]Run, []int) {
	inner := w - 2*c.T.CodePad - c.gutter()
	maxCols := int(inner / c.adv)
	if maxCols < 8 {
		maxCols = 8
	}
	var out [][]Run
	var src []int
	for i, ln := range c.Lines {
		for _, f := range wrapMono(ln, maxCols) {
			out = append(out, f)
			src = append(src, i)
		}
	}
	return out, src
}

// highlightRows returns the visual rows to tint: every row, continuations
// included, of each highlighted source line.
func (c *Code) highlightRows(src []int) []int {
	var rows []int
	for i, s := range src {
		if s < len(c.HL) && c.HL[s] {
			rows = append(rows, i)
		}
	}
	return rows
}

// monoCols is how many monospace columns r occupies: two for East Asian wide
// and fullwidth characters (CJK, mostly drawn from a fallback font), one
// otherwise. Without this a line of CJK in a code block overflows the box.
func monoCols(r rune) int {
	switch width.LookupRune(r).Kind() {
	case width.EastAsianWide, width.EastAsianFullwidth:
		return 2
	}
	return 1
}

func runCols(s string) int {
	n := 0
	for _, r := range s {
		n += monoCols(r)
	}
	return n
}

// wrapMono breaks one logical line into visual lines at maxCols columns,
// splitting runs as needed and indenting continuations by two columns. A wide
// character never straddles the limit: it moves to the next line whole.
func wrapMono(line []Run, maxCols int) [][]Run {
	total := 0
	for _, r := range line {
		total += runCols(r.Text)
	}
	if total <= maxCols {
		return [][]Run{line}
	}
	var out [][]Run
	var cur []Run
	col := 0
	limit := maxCols
	cont := false
	flush := func() {
		if cont {
			cur = append([]Run{{Face: line[0].Face, Text: "  "}}, cur...)
		}
		out = append(out, cur)
		cur = nil
		col = 0
		cont = true
		limit = maxCols - 2
	}
	for _, r := range line {
		rs := []rune(r.Text)
		for len(rs) > 0 {
			// take as many runes as fit in the remaining columns
			n, used := 0, 0
			for n < len(rs) && col+used+monoCols(rs[n]) <= limit {
				used += monoCols(rs[n])
				n++
			}
			if n == 0 {
				if col == 0 {
					n, used = 1, monoCols(rs[0]) // wider than a whole line: place it anyway
				} else {
					flush()
					continue
				}
			}
			cur = append(cur, Run{Face: r.Face, Text: string(rs[:n])})
			col += used
			rs = rs[n:]
			if len(rs) > 0 {
				flush()
			}
		}
	}
	if len(cur) > 0 {
		if cont {
			cur = append([]Run{{Face: line[0].Face, Text: "  "}}, cur...)
		}
		out = append(out, cur)
	}
	return out
}

func (c *Code) Measure(w float64) float64 {
	vis, _ := c.visual(w)
	return float64(len(vis))*c.lineH + 2*c.T.CodePad
}

// Split breaks at a source-line boundary (never mid-wrap), so a continuation
// never starts halfway through a wrapped line and the numbering stays honest.
func (c *Code) Split(w, avail float64) (Block, Block, bool) {
	if c.Measure(w) <= avail {
		return c, nil, true
	}
	inner := w - 2*c.T.CodePad - c.gutter()
	maxCols := int(inner / c.adv)
	if maxCols < 8 {
		maxCols = 8
	}
	budget := int((avail - 2*c.T.CodePad) / c.lineH)

	used, k := 0, 0
	for _, ln := range c.Lines {
		n := len(wrapMono(ln, maxCols))
		if used+n > budget {
			break
		}
		used += n
		k++
	}
	// Don't break for a sliver on either side.
	if used < 3 || k == 0 || len(c.Lines)-k < 2 {
		return nil, c, true
	}
	head := *c
	head.Lines = c.Lines[:k]
	head.after = 0
	tail := *c
	tail.Lines = c.Lines[k:]
	tail.First = c.First + k
	tail.before = 0
	if c.HL != nil {
		head.HL, tail.HL = c.HL[:k], c.HL[k:]
	}
	return &head, &tail, true
}

func (c *Code) Draw(r *Rctx, x, y, w float64) {
	vis, src := c.visual(w)
	h := float64(len(vis))*c.lineH + 2*c.T.CodePad
	g := c.gutter()

	r.C.SetFillColor(c.T.CodeBG)
	r.C.SetStrokeColor(c.T.Rule)
	r.C.SetStrokeWidth(0.2)
	r.C.DrawPath(x, y, canvas.RoundedRectangle(w, h, 1.0))

	// Highlight bands run the full inner width, inside the border. Rows start
	// CodePad below the top, clear of the 1 mm corner radius.
	if rows := c.highlightRows(src); len(rows) > 0 {
		r.C.SetFillColor(c.T.CodeHL)
		r.C.SetStrokeColor(canvas.Transparent)
		for _, i := range rows {
			r.C.DrawPath(x+0.1, y+c.T.CodePad+float64(i)*c.lineH, canvas.Rectangle(w-0.2, c.lineH))
		}
	}

	ty := y + c.T.CodePad
	for i, ln := range vis {
		if g > 0 && (i == 0 || src[i] != src[i-1]) {
			nt := buildText([]Run{{Face: c.nums, Text: strconv.Itoa(c.First + src[i])}},
				g-c.T.CodePad, canvas.Right, c.T.monoOpts())
			r.C.DrawText(x+c.T.CodePad, ty, nt)
		}
		if len(ln) > 0 {
			drawRuns(r, buildText(ln, 0, canvas.Left, c.T.monoOpts()), x+c.T.CodePad+g, ty)
		}
		ty += c.lineH
	}
}

// ---------------------------------------------------------------------------
// Rule, Image, Spacer
// ---------------------------------------------------------------------------

type Rule struct {
	base
	T *Theme
}

func (h *Rule) Measure(w float64) float64 { return pt(1) }
func (h *Rule) Split(w, avail float64) (Block, Block, bool) {
	return atomicSplit(h, w, avail)
}
func (h *Rule) Draw(r *Rctx, x, y, w float64) {
	r.C.SetStrokeColor(h.T.Rule)
	r.C.SetStrokeWidth(0.3)
	inset := w * 0.35
	r.C.MoveTo(x+inset, y)
	r.C.LineTo(x+w-inset, y)
	r.C.Stroke()
}

type Image struct {
	base
	Img     image.Image    // raster figure
	SVG     *canvas.Canvas // vector figure (mutually exclusive with Img)
	Caption []Run
	Link    string  // set when the figure is wrapped in a link; the image is clickable
	WidthMM float64 // explicit width (from an HTML <img width>), before fitting
	T       *Theme
}

func (im *Image) dims(w float64) (iw, ih float64) {
	if im.SVG != nil {
		// SVG carries its own physical size in mm; no DPI applies.
		iw, ih = im.SVG.Size()
	} else {
		b := im.Img.Bounds()
		dpi := im.T.ImageDPI
		if dpi <= 0 {
			dpi = 150
		}
		// Nominal DPI, scaled down to fit the measure.
		iw = float64(b.Dx()) * 25.4 / dpi
		ih = float64(b.Dy()) * 25.4 / dpi
	}
	if im.WidthMM > 0 && iw > 0 {
		ih *= im.WidthMM / iw
		iw = im.WidthMM
	}
	if iw > w {
		ih *= w / iw
		iw = w
	}
	// Figures never split, so one taller than the page would be drawn past the
	// bottom margin. Shrink it (aspect preserved) so figure + caption fit.
	if maxH := im.T.ContentH() - im.captionH(w); maxH > 0 && ih > maxH {
		iw *= maxH / ih
		ih = maxH
	}
	return
}

// captionH is the height the caption adds below the figure, gap included.
func (im *Image) captionH(w float64) float64 {
	if len(im.Caption) == 0 {
		return 0
	}
	t := buildText(im.Caption, w, canvas.Center, im.T.textOpts())
	if t == nil {
		return 0
	}
	return pt(4) + t.Height
}

func (im *Image) Measure(w float64) float64 {
	_, ih := im.dims(w)
	return ih + im.captionH(w)
}

func (im *Image) Split(w, avail float64) (Block, Block, bool) { return atomicSplit(im, w, avail) }

func (im *Image) Draw(r *Rctx, x, y, w float64) {
	iw, ih := im.dims(w)
	ix := x + (w-iw)/2
	r.Link(im.Link, ix, y, iw, ih)
	if im.SVG != nil {
		im.drawSVG(r, ix, y, iw, ih)
	} else {
		res := canvas.Resolution(float64(im.Img.Bounds().Dx()) / iw)
		r.C.DrawImage(ix, y, im.Img, res)
	}
	if len(im.Caption) > 0 {
		drawRuns(r, buildText(im.Caption, w, canvas.Center, im.T.textOpts()), x, y+ih+pt(4))
	}
}

// drawSVG renders the vector canvas at (x, y) with size (iw, ih), where (x, y)
// is the top-left corner in the page's y-down coordinate system. The SVG canvas
// is authored y-up with its origin bottom-left, so we flip and translate into
// PDF space (also y-up, origin bottom-left) via the raw renderer.
func (im *Image) drawSVG(r *Rctx, x, y, iw, ih float64) {
	sw, sh := im.SVG.Size()
	if sw <= 0 || sh <= 0 {
		return
	}
	sx, sy := iw/sw, ih/sh
	// Page-bottom-left origin: the figure's bottom edge is at (PageH - (y+ih)).
	yBottom := im.T.PageH - (y + ih)
	view := canvas.Identity.Translate(x, yBottom).Scale(sx, sy)
	im.SVG.RenderViewTo(r.C, view)
}

// withoutRefs returns runs minus the footnote ref markers registered in reg.
func withoutRefs(runs []Run, reg map[*canvas.FontFace]int) []Run {
	out := make([]Run, 0, len(runs))
	for _, r := range runs {
		if _, isRef := reg[r.Face]; !isRef {
			out = append(out, r)
		}
	}
	return out
}

func plainText(runs []Run) string {
	var sb strings.Builder
	for _, r := range runs {
		sb.WriteString(r.Text)
	}
	return sb.String()
}

// ---------------------------------------------------------------------------
// TocLine
// ---------------------------------------------------------------------------

// TocLine is one entry in the table of contents: the heading text, a dotted
// leader, and a page number flush to the right margin.
type TocLine struct {
	base
	Level int
	Runs  []Run
	Page  int
	ID    string // the heading's anchor; the whole line links to it
	T     *Theme
}

const tocNumW = 10.0 // width reserved for the page number, mm

func (l *TocLine) face() *canvas.FontFace {
	if l.Level == 1 {
		return l.T.Text.Face(l.T.BodySize, l.T.FG, canvas.FontBold)
	}
	return l.T.Text.Face(l.T.BodySize, l.T.FG)
}

// runs restyles the heading's runs at body size, so a bold word inside an H2
// doesn't come back at 15pt.
func (l *TocLine) runs() []Run {
	f := l.face()
	return []Run{{Face: f, Text: plainText(l.Runs)}}
}

func (l *TocLine) text(w float64) *canvas.Text {
	return buildText(l.runs(), w-tocNumW-3, canvas.Left, l.T.textOpts())
}

func (l *TocLine) Measure(w float64) float64 {
	t := l.text(w)
	if t == nil {
		return 0
	}
	return t.Height
}

func (l *TocLine) Split(w, avail float64) (Block, Block, bool) { return atomicSplit(l, w, avail) }

func (l *TocLine) Draw(r *Rctx, x, y, w float64) {
	t := l.text(w)
	if t == nil {
		return
	}
	r.C.DrawText(x, y, t)
	if l.ID != "" {
		r.Link("#"+l.ID, x, y, w, t.Height)
	}

	num := strconv.Itoa(l.Page)
	f := l.face()
	nt := buildText([]Run{{Face: f, Text: num}}, tocNumW, canvas.Right, l.T.textOpts())
	r.C.DrawText(x+w-tocNumW, y, nt)

	// Leaders only make sense when the entry is a single line.
	if t.Lines() != 1 {
		return
	}
	from := x + f.TextWidth(plainText(l.Runs)) + 1.5
	to := x + w - tocNumW - f.TextWidth(num) - 1.5
	if to-from < 4 {
		return
	}
	m := f.Metrics()
	ly := y + m.Ascent - m.XHeight*0.28
	r.C.SetStrokeColor(l.T.Muted)
	r.C.SetStrokeWidth(0.22)
	r.C.SetDashes(0, 0.35, 1.5)
	r.C.MoveTo(from, ly)
	r.C.LineTo(to, ly)
	r.C.Stroke()
	r.C.SetDashes(0)
}

// firstRunFace returns the face of the first text run, or nil.
func firstRunFace(runs []Run) *canvas.FontFace {
	for _, r := range runs {
		if r.Face != nil {
			return r.Face
		}
	}
	return nil
}

func (p *Para) firstBaseline(float64) float64 {
	if f := firstRunFace(p.Runs); f != nil {
		return baselineOf(f, p.Opts)
	}
	return 0
}

func (h *Heading) firstBaseline(float64) float64 {
	if f := firstRunFace(h.Runs); f != nil {
		return baselineOf(f, h.Opts)
	}
	return 0
}

func (c *Code) firstBaseline(float64) float64 {
	for _, ln := range c.Lines {
		if f := firstRunFace(ln); f != nil {
			return c.T.CodePad + baselineOf(f, c.T.monoOpts())
		}
	}
	return c.T.CodePad
}

func (tb *Table) firstBaseline(float64) float64 {
	row := tb.Head
	if len(row) == 0 && len(tb.Rows) > 0 {
		row = tb.Rows[0]
	}
	for _, c := range row {
		if f := firstRunFace(c.Runs); f != nil {
			return tb.PadY + baselineOf(f, tb.T.textOpts())
		}
	}
	return tb.PadY
}

// PageBreak is a forced page break: zero height, never split. The paginator
// starts a new page at it, unless it already falls at the top of one, so
// consecutive breaks never produce a blank page.
type PageBreak struct{ base }

func (*PageBreak) Measure(float64) float64 { return 0 }
func (pb *PageBreak) Split(w, avail float64) (Block, Block, bool) {
	return pb, nil, true
}
func (*PageBreak) Draw(*Rctx, float64, float64, float64) {}

// TitlePage is a cover: title, subtitle, author, date and an optional logo,
// centred on a page of their own. It measures as a whole page, so the
// paginator gives it page 1 alone; the page gets no running header or folio,
// and page numbering starts after it.
type TitlePage struct {
	base
	Title, Subtitle, Author, Date string
	Logo                          *Image // nil without a logo
	T                             *Theme
}

func (tp *TitlePage) Measure(float64) float64 { return tp.T.ContentH() }
func (tp *TitlePage) Split(w, avail float64) (Block, Block, bool) {
	return atomicSplit(tp, w, avail)
}

// lines is the cover's text, top to bottom: (runs, gap after in mm).
func (tp *TitlePage) lines() [][]Run {
	t := tp.T
	var out [][]Run
	add := func(txt string, size float64, col color.RGBA, st canvas.FontStyle) {
		if txt != "" {
			out = append(out, []Run{{Face: t.Text.Face(size, col, st), Text: txt}})
		}
	}
	add(tp.Title, t.HeadSize[0]*1.5, t.FG, canvas.FontBold)
	add(tp.Subtitle, t.HeadSize[1], t.Muted, canvas.FontRegular)
	add(tp.Author, t.BodySize*1.15, t.FG, canvas.FontRegular)
	add(tp.Date, t.BodySize, t.Muted, canvas.FontRegular)
	return out
}

func (tp *TitlePage) Draw(r *Rctx, x, y, w float64) {
	t := tp.T
	gap := 4.0
	var texts []*canvas.Text
	h := 0.0
	logoH := 0.0
	if tp.Logo != nil {
		_, logoH = tp.Logo.dims(w)
		h += logoH + 3*gap
	}
	for i, ln := range tp.lines() {
		txt := buildText(ln, w, canvas.Center, t.textOpts())
		texts = append(texts, txt)
		h += txt.Height
		if i > 0 {
			h += gap
		}
	}
	// optically centred: a little above the middle of the page
	cy := y + (t.ContentH()-h)*0.4
	if tp.Logo != nil {
		tp.Logo.Draw(r, x, cy, w)
		cy += logoH + 3*gap
	}
	for i, txt := range texts {
		if i > 0 {
			cy += gap
		}
		r.C.DrawText(x, cy, txt)
		cy += txt.Height
	}
}

// AnchorMark is a zero-height named destination: in book mode it marks where
// each chapter starts, so links to "chapter.md" land there.
type AnchorMark struct {
	base
	Name string
}

func (*AnchorMark) Measure(float64) float64 { return 0 }
func (a *AnchorMark) Split(w, avail float64) (Block, Block, bool) {
	return a, nil, true
}
func (a *AnchorMark) Draw(r *Rctx, x, y, w float64) { r.Anchor(a.Name, x, y) }
