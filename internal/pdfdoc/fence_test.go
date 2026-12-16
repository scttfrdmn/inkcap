package pdfdoc

import (
	"image"
	"image/color"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/scttfrdmn/canvas"
	"github.com/scttfrdmn/inkcap/internal/config"
)

func TestParseFenceInfo(t *testing.T) {
	on, off := true, false
	for _, c := range []struct {
		info    string
		lang    string
		title   string
		hl      []int
		numbers *bool
		start   int // -1: unset
		include string
		lines   string
	}{
		{info: "", start: -1},
		{info: "go", lang: "go", start: -1},
		{info: `go title="main.go" {2,4-6} showLineNumbers`, lang: "go", title: "main.go", hl: []int{2, 4, 5, 6}, numbers: &on, start: -1},
		{info: "js{1,3}", lang: "js", hl: []int{1, 3}, start: -1},        // VitePress
		{info: "go {1, 3-4}", lang: "go", hl: []int{1, 3, 4}, start: -1}, // spaces inside braces
		{info: "python {.numberLines}", lang: "python", start: -1},       // Pandoc attributes: not lines
		{info: "go {5-3}", lang: "go", start: -1},                        // backwards range
		{info: "go {0}", lang: "go", start: -1},                          // lines count from 1
		{info: `title='a b.go'`, title: "a b.go", start: -1},             // no language
		{info: `sh title="run it" linenos`, lang: "sh", title: "run it", numbers: &on, start: -1},
		{info: "go showLineNumbers=false", lang: "go", numbers: &off, start: -1},
		{info: "go showLineNumbers=10", lang: "go", numbers: &on, start: 10},
		{info: "go showLineNumbers=x", lang: "go", start: -1}, // malformed: ignored
		{info: `go include="cmd/x.go" lines="10-20"`, lang: "go", include: "cmd/x.go", lines: "10-20", start: -1},
		{info: "go unknown=1 foo {2}", lang: "go", hl: []int{2}, start: -1},
	} {
		o := parseFenceInfo(c.info)
		got := slices.Sorted(maps.Keys(o.highlight))
		start := -1
		if o.start != nil {
			start = *o.start
		}
		if o.lang != c.lang || o.title != c.title || !slices.Equal(got, c.hl) ||
			(o.numbers == nil) != (c.numbers == nil) || (o.numbers != nil && *o.numbers != *c.numbers) ||
			start != c.start || o.include != c.include || o.lines != c.lines {
			t.Errorf("%q: got lang=%q title=%q hl=%v numbers=%v start=%d include=%q lines=%q",
				c.info, o.lang, o.title, got, o.numbers, start, o.include, o.lines)
		}
	}
}

func onlyCode(t *testing.T, d *Doc) *Code {
	t.Helper()
	for _, it := range d.Items {
		if c, ok := it.B.(*Code); ok {
			return c
		}
	}
	t.Fatal("no code block")
	return nil
}

// A title is a muted line before the code that travels with it.
func TestFenceTitle(t *testing.T) {
	th := theme(t, nil)
	d := parse(t, "Intro.\n\n```go title=\"cmd/main.go\"\nx := 1\n```\n", th)
	var idx int
	for i, it := range d.Items {
		if _, ok := it.B.(*Code); ok {
			idx = i
		}
	}
	p, ok := d.Items[idx-1].B.(*Para)
	if !ok || plainText(p.Runs) != "cmd/main.go" {
		t.Fatalf("item before the code = %#v, want the title", d.Items[idx-1].B)
	}
	if !p.KeepWithNext() {
		t.Error("the title must keep with its code")
	}
	if p.Runs[0].Face.Fill.Color != th.Muted {
		t.Error("the title should be muted")
	}
	if c := d.Items[idx].B.(*Code); c.SpaceBefore() != 0 {
		t.Errorf("code under a title has space before %v; the title already provides it", c.SpaceBefore())
	}

	// No title: no extra item.
	d = parse(t, "```go\nx := 1\n```\n", th)
	if len(d.Items) != 1 {
		t.Errorf("untitled fence made %d items", len(d.Items))
	}
}

// The title never ends a page, wherever the block falls.
func TestFenceTitleNeverStranded(t *testing.T) {
	th := theme(t, nil)
	var sb strings.Builder
	for i := 0; i < 40; i++ {
		sb.WriteString(strings.Repeat("Filler sentence for vertical space. ", 3) + "\n\n")
		sb.WriteString("```go title=\"main.go\"\na := 1\nb := 2\nc := 3\nd := 4\n```\n\n")
	}
	d := parse(t, sb.String(), th)
	for i, p := range d.paginate(d.Items) {
		if n := len(p.Items); n > 0 {
			if para, ok := p.Items[n-1].It.B.(*Para); ok && plainText(para.Runs) == "main.go" {
				t.Errorf("page %d ends with a code title", i+1)
			}
		}
	}
}

// A fence's showLineNumbers overrides [code] line_numbers either way.
func TestFenceLineNumbers(t *testing.T) {
	for _, c := range []struct {
		theme bool
		info  string
		want  bool
	}{
		{false, "go", false},
		{true, "go", true},
		{false, "go showLineNumbers", true},
		{true, "go showLineNumbers=false", false},
		{false, "go linenos", true},
	} {
		th := theme(t, func(cf *config.Config) { cf.Code.LineNumbers = c.theme })
		code := onlyCode(t, parse(t, "```"+c.info+"\nx := 1\n```\n", th))
		if got := code.gutter() > 0; got != c.want {
			t.Errorf("theme=%v %q: numbers=%v, want %v", c.theme, c.info, got, c.want)
		}
	}
	th := theme(t, nil)
	if c := onlyCode(t, parse(t, "```go showLineNumbers=7\nx\n```\n", th)); c.First != 7 {
		t.Errorf("showLineNumbers=7 starts at %d", c.First)
	}
}

// Every visual row of a highlighted line is tinted, wrapped continuations
// included, and no other row is.
func TestFenceHighlightRows(t *testing.T) {
	th := theme(t, nil)
	long := "y := " + strings.Repeat("abcdefgh ", 30)
	code := onlyCode(t, parse(t, "```go {2,4}\na := 1\n"+long+"\nc := 3\nd := 4\n```\n", th))
	w := th.ContentW() / 2
	_, src := code.visual(w)
	rows := code.highlightRows(src)
	var want []int
	for i, s := range src {
		if s == 1 || s == 3 {
			want = append(want, i)
		}
	}
	if !slices.Equal(rows, want) {
		t.Fatalf("highlighted rows %v, want %v (src %v)", rows, want, src)
	}
	if len(rows) < 3 {
		t.Fatalf("the long line should wrap; rows %v", rows)
	}

	// Draw paints one band per highlighted row in the highlight colour.
	rec := &fillRecorder{w: th.PageW, h: th.PageH}
	ctx := canvas.NewContext(rec)
	ctx.SetCoordSystem(canvas.CartesianIV)
	code.Draw(&Rctx{C: ctx, T: th}, 10, 10, w)
	if got := rec.fills[th.CodeHL]; got != len(want) {
		t.Errorf("drew %d highlight bands, want %d", got, len(want))
	}

	// Out-of-range lines are ignored rather than panicking.
	code = onlyCode(t, parse(t, "```go {9}\na\n```\n", th))
	if slices.Contains(code.HL, true) {
		t.Error("{9} on a one-line block highlighted something")
	}
}

// A split keeps each highlight on its own line and the numbering continuous.
func TestFenceHighlightSurvivesSplit(t *testing.T) {
	th := theme(t, nil)
	var sb strings.Builder
	sb.WriteString("```go {40} showLineNumbers\n")
	for i := 1; i <= 60; i++ {
		sb.WriteString("line" + strings.Repeat("x", i%7) + "\n")
	}
	sb.WriteString("```\n")
	code := onlyCode(t, parse(t, sb.String(), th))
	w := th.ContentW()
	head, tail, ok := code.Split(w, code.Measure(w)/2)
	if !ok || head == nil || tail == nil {
		t.Fatal("expected a split")
	}
	h, tl := head.(*Code), tail.(*Code)
	if len(h.HL) != len(h.Lines) || len(tl.HL) != len(tl.Lines) {
		t.Fatal("HL no longer parallel to Lines")
	}
	k := len(h.Lines)
	if k >= 40 {
		t.Fatalf("split after line %d; the test wants line 40 in the tail", k)
	}
	if !tl.HL[40-1-k] || slices.Contains(h.HL, true) || tl.First != 1+k {
		t.Errorf("after split at %d: tail first=%d, highlight at %v", k, tl.First, tl.HL)
	}
}

// fillRecorder counts path fills by colour.
type fillRecorder struct {
	w, h  float64
	fills map[color.RGBA]int
}

func (r *fillRecorder) Size() (float64, float64) { return r.w, r.h }
func (r *fillRecorder) RenderPath(_ *canvas.Path, s canvas.Style, _ canvas.Matrix) {
	if r.fills == nil {
		r.fills = map[color.RGBA]int{}
	}
	r.fills[s.Fill.Color]++
}
func (r *fillRecorder) RenderText(*canvas.Text, canvas.Matrix) {}
func (r *fillRecorder) RenderImage(image.Image, canvas.Matrix) {}
