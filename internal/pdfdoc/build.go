package pdfdoc

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	stdhtml "html"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
	"github.com/scttfrdmn/canvas"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	xast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	gmhtml "github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
)

// smartPunct is goldmark's typographer emitting the characters themselves
// rather than HTML entities. Code spans and code blocks are never touched.
// Angle quotes stay off: "<<" and ">>" are common in technical prose.
var smartPunct = extension.NewTypographer(extension.WithTypographicSubstitutions(map[extension.TypographicPunctuation]string{
	extension.LeftSingleQuote:  "\u2018",
	extension.RightSingleQuote: "\u2019",
	extension.LeftDoubleQuote:  "\u201C",
	extension.RightDoubleQuote: "\u201D",
	extension.Apostrophe:       "\u2019",
	extension.EnDash:           "\u2013",
	extension.EmDash:           "\u2014",
	extension.Ellipsis:         "\u2026",
	extension.LeftAngleQuote:   "<<",
	extension.RightAngleQuote:  ">>",
}))

// Doc is a paginate-ready flow plus the side tables the renderer needs.
type Doc struct {
	Items     []Item
	Links     map[*canvas.FontFace]string // face -> URL
	Notes     map[*canvas.FontFace]int    // face -> footnote number (the ref markers)
	Body      map[int]Note                // footnote number -> content
	noteCache map[int][]Item              // footnote items with their number, see noteItems
	Title     string
	Meta      Meta // from front matter, if any
	Warn      []string
	T         *Theme
	// Created is the PDF's creation date; zero means the time of rendering.
	// Set it (inkcap uses SOURCE_DATE_EPOCH) for byte-identical output.
	Created time.Time
}

type builder struct {
	t          *Theme
	filterBad  map[string]bool // fence languages whose filter already failed and warned
	src        []byte
	base       string // directory for resolving relative image paths
	items      []Item
	links      map[*canvas.FontFace]string
	notes      map[*canvas.FontFace]int
	body       map[int]Note
	title      string
	warn       []string
	missing    map[rune]bool                           // runes already warned about, deduped
	quotes     int                                     // blockquotes seen, for Bar IDs
	inTable    bool                                    // building table cells: their widths are only known at layout
	secs       [6]int                                  // section counters, for number_sections
	mathCache  map[string]mathResult                   // typeset formulas, by display|source
	prefix     string                                  // anchor scope of the current chapter (\"c2/\"); \"\" for a single file
	chapters   map[string]string                       // book mode: absolute chapter path -> anchor prefix
	noteOffset int                                     // book mode: footnote numbers used by earlier chapters
	ids        map[string]bool                         // heading anchors handed out so far
	monoFB     map[*canvas.FontFace][]*canvas.FontFace // code fallback faces, per primary
	targets    []string                                // "#..." link targets, checked once all ids exist
}

// Parse converts markdown source into a block flow.
func Parse(src []byte, baseDir string, t *Theme) (*Doc, error) {
	return ParseBook([]Chapter{{Src: src, BaseDir: baseDir}}, t)
}

// Chapter is one source file of a document.
type Chapter struct {
	Src     []byte
	BaseDir string // relative image paths resolve against this
	Path    string // the file, for resolving links between chapters; may be ""
}

// ParseBook converts several Markdown files into one document. With a single
// chapter it is exactly Parse. With more, each chapter starts on a new page;
// heading anchors are scoped per chapter ("c2/setup"), so equal headings in
// different files don't collide; "#x" links stay within their chapter,
// "other.md#x" and "other.md" jump to that chapter's heading or start;
// footnotes are numbered through the whole book. Title and metadata come from
// the first chapter.
func ParseBook(chapters []Chapter, t *Theme) (*Doc, error) {
	exts := []goldmark.Extender{
		extension.GFM, // tables, strikethrough, autolinks, task lists
		extension.Footnote,
		extension.DefinitionList,
	}
	if t.SmartPunct {
		exts = append(exts, smartPunct)
	}
	if t.Math {
		exts = append(exts, mathExtension{})
	}
	md := goldmark.New(
		goldmark.WithExtensions(exts...),
		// "## Install {#setup}": an explicit heading id, as in Pandoc,
		// kramdown and most static-site generators.
		goldmark.WithParserOptions(parser.WithAttribute()),
	)

	b := &builder{
		t:     t,
		links: map[*canvas.FontFace]string{},
		notes: map[*canvas.FontFace]int{},
		body:  map[int]Note{},
		ids:   map[string]bool{},
	}
	book := len(chapters) > 1
	if book {
		b.chapters = map[string]string{}
		for i, c := range chapters {
			if abs, err := filepath.Abs(c.Path); err == nil && c.Path != "" {
				b.chapters[abs] = fmt.Sprintf("c%d/", i+1)
			}
		}
	}
	var meta Meta
	for i, c := range chapters {
		m, src, err := splitFrontMatter(c.Src)
		if err != nil {
			if c.Path != "" {
				return nil, fmt.Errorf("%s: %w", c.Path, err)
			}
			return nil, err
		}
		if i == 0 {
			meta = m
			b.title = m.Title // front matter wins over the first H1
		}
		b.src, b.base = src, c.BaseDir
		if book {
			b.prefix = fmt.Sprintf("c%d/", i+1)
			if i > 0 {
				b.push(&PageBreak{}, 0, nil, nil)
			}
			b.ids[b.prefix] = true // "other.md" with no fragment lands here
			b.push(&AnchorMark{Name: b.prefix}, 0, nil, nil)
		}
		b.blocks(md.Parser().Parse(text.NewReader(src)), 0, nil, nil, 0)
		for n := range b.body {
			b.noteOffset = max(b.noteOffset, n) // the next chapter's notes continue the count
		}
	}
	b.checkTargets()
	if t.TitlePage {
		b.titlePage(meta)
	}
	if !hasContent(b.items) && len(b.body) == 0 {
		b.warn = append(b.warn, "the input has no content; the PDF is a blank page")
	}
	return &Doc{
		Items: b.items, Links: b.links, Notes: b.notes, Body: b.body,
		Title: b.title, Meta: meta, Warn: b.warn, T: t,
	}, nil
}

// MarkdownLinks returns the destinations of the links in src, in document
// order (used to read an mdBook-style SUMMARY.md).
func MarkdownLinks(src []byte) ([]string, error) {
	_, body, err := splitFrontMatter(src)
	if err != nil {
		return nil, err
	}
	root := goldmark.New(goldmark.WithExtensions(extension.GFM)).Parser().Parse(text.NewReader(body))
	var out []string
	err = ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if l, ok := n.(*ast.Link); ok && entering {
			out = append(out, string(l.Destination))
		}
		return ast.WalkContinue, nil
	})
	return out, err
}

// hasContent reports whether items holds anything but chapter scaffolding.
func hasContent(items []Item) bool {
	for _, it := range items {
		switch it.B.(type) {
		case *PageBreak, *AnchorMark:
		default:
			return true
		}
	}
	return false
}

// Resources returns local files that can affect rendering of src: images, the
// logo, and code includes. Paths are relative to baseDir; remote image URLs
// are intentionally omitted.
func Resources(src []byte, baseDir string) ([]string, error) {
	meta, body, err := splitFrontMatter(src)
	if err != nil {
		return nil, err
	}
	md := goldmark.New(goldmark.WithExtensions(extension.GFM, extension.Footnote, extension.DefinitionList), goldmark.WithParserOptions(parser.WithAttribute()))
	root := md.Parser().Parse(text.NewReader(body))
	seen := map[string]bool{}
	add := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" || strings.HasPrefix(raw, "#") || strings.HasPrefix(raw, "//") {
			return
		}
		u, err := url.Parse(raw)
		if err != nil || u.IsAbs() {
			return
		}
		p := filepath.FromSlash(u.Path)
		if !filepath.IsAbs(p) {
			p = filepath.Join(baseDir, p)
		}
		p = filepath.Clean(p)
		seen[p] = true
	}
	if meta.Logo != "" {
		add(meta.Logo)
	}
	for _, im := range parseImgs(string(body)) {
		add(im.src)
	}
	_ = ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch v := n.(type) {
		case *ast.Image:
			add(string(v.Destination))
		case *ast.FencedCodeBlock:
			if v.Info == nil {
				break
			}
			if inc := parseFenceInfo(string(v.Info.Segment.Value(body))).include; inc != "" {
				p := filepath.FromSlash(inc)
				if !filepath.IsAbs(p) {
					p = filepath.Join(baseDir, p)
				}
				seen[filepath.Clean(p)] = true
			}
		case *ast.RawHTML:
			for _, im := range parseImgs(stripComments(rawHTML(v.Segments, body))) {
				add(im.src)
			}
		}
		return ast.WalkContinue, nil
	})
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	slices.Sort(out)
	return out, nil
}

// ---------------------------------------------------------------------------
// inline
// ---------------------------------------------------------------------------

type style struct {
	size   float64
	weight canvas.FontStyle
	italic bool
	strike bool
	code   bool
	link   string
	color  colorish
}

type colorish int

const (
	colFG colorish = iota
	colMuted
)

// faceArgs computes the point size and the canvas.Face() arguments (colour,
// style, decorations) for a style, independent of which family renders it.
func (b *builder) faceArgs(s style) (size float64, args []any) {
	col := b.t.FG
	if s.color == colMuted {
		col = b.t.Muted
	}
	var deco []any
	if s.strike {
		deco = append(deco, canvas.FontStrikethrough)
	}
	if s.link != "" {
		col = b.t.Link
		deco = append(deco, canvas.FontUnderline)
	}

	args = []any{col}
	if s.code {
		st := canvas.FontRegular
		if s.weight >= canvas.FontBold {
			st = canvas.FontBold
		}
		if s.italic {
			st |= canvas.FontItalic
		}
		args = append(args, st)
		args = append(args, deco...)
		return s.size * 0.92, args
	}
	st := s.weight
	if s.italic {
		st |= canvas.FontItalic
	}
	args = append(args, st)
	args = append(args, deco...)
	return s.size, args
}

func (b *builder) face(s style) *canvas.FontFace {
	size, args := b.faceArgs(s)
	if s.code {
		return b.t.Mono.Face(size, args...)
	}
	if s.link != "" {
		return b.t.LinkText.Face(size, args...)
	}
	return b.t.Text.Face(size, args...)
}

// covers reports whether face has a glyph for r. Control characters (newlines,
// the paragraph/line separators) have no glyph but are handled by the layout,
// so they always count as covered — otherwise every line break would look like
// a missing glyph.
func covers(f *canvas.FontFace, r rune) bool {
	if r < 0x20 || r == 0x2028 || r == 0x2029 || r == 0xFEFF || defaultIgnorable(r) {
		return true
	}
	return f.Font.GlyphIndex(r) != 0
}

// defaultIgnorable reports characters that are invisible by definition and
// never need a glyph: variation selectors (the U+FE0F after an emoji), the
// zero-width joiner and non-joiner, zero-width space and word joiner. They
// used to raise "no glyph" warnings of their own.
func defaultIgnorable(r rune) bool {
	switch r {
	case 0x200B, 0x200C, 0x200D, 0x2060:
		return true
	}
	return unicode.Is(unicode.Variation_Selector, r)
}

// isCJK reports Han, Hiragana and Katakana characters and CJK/fullwidth
// punctuation: scripts written without spaces between words. (Hangul is
// written with spaces, so it isn't included.)
func isCJK(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana) ||
		(r >= 0x3000 && r <= 0x303F) || (r >= 0xFF00 && r <= 0xFFEF)
}

// firstRune returns the first character of the text that starts at node n
// (descending into emphasis, links and so on), or 0.
func firstRune(n ast.Node, src []byte) rune {
	for ; n != nil; n = n.FirstChild() {
		switch v := n.(type) {
		case *ast.Text:
			for _, r := range string(v.Segment.Value(src)) {
				return r
			}
			return 0
		case *ast.String:
			for _, r := range string(v.Value) {
				return r
			}
			return 0
		}
	}
	return 0
}

// faceFor returns the face that should render r: the primary face if it covers
// r, else the first fallback family that does. A rune covered by nothing is
// reported once and rendered (as .notdef) by the primary face.
func (b *builder) faceFor(s style, primary *canvas.FontFace, r rune) *canvas.FontFace {
	if covers(primary, r) {
		return primary
	}
	size, args := b.faceArgs(s)
	for _, fam := range b.t.Fallback {
		ff := fam.Face(size, args...)
		if covers(ff, r) {
			if s.link != "" {
				b.links[ff] = s.link
			}
			return ff
		}
	}
	b.warnRune(r)
	return primary
}

// run allocates a face and, when the style carries a URL, records it so the
// renderer can attach a link annotation to the resulting spans. It does not do
// glyph fallback; use emit for text that may contain non-Latin runes.
func (b *builder) run(s style, txt string) Run {
	f := b.face(s)
	if s.link != "" {
		b.links[f] = s.link
	}
	return Run{Face: f, Text: txt, Link: s.link}
}

// emit appends txt to out as one or more runs, switching to a fallback face for
// any run of characters the primary face can't render. Adjacent characters that
// share a face are coalesced, so ASCII text still produces a single run.
func (b *builder) emit(s style, txt string, out *[]Run) {
	if txt == "" {
		return
	}
	txt = b.breakPoints(s, txt)
	primary := b.face(s)
	if s.link != "" {
		b.links[primary] = s.link
	}
	var cur strings.Builder
	curFace := primary
	flush := func() {
		if cur.Len() > 0 {
			*out = append(*out, Run{Face: curFace, Text: cur.String(), Link: s.link})
			cur.Reset()
		}
	}
	for _, r := range txt {
		f := b.faceFor(s, primary, r)
		if f != curFace {
			flush()
			curFace = f
		}
		cur.WriteRune(r)
	}
	flush()
}

// breakPoints adds optional break points to long tokens in txt. In table
// cells, whose widths aren't known until layout, any token of 12+ characters
// (code, links) or 24+ (prose) gets them, so columns can shrink. Elsewhere only
// a token wider than 70% of the text width does: a narrower one can always
// move to a line of its own. Break points aren't free (each is a candidate the
// Knuth-Plass breaker weighs on every layout pass), and adding them to every
// moderately long URL nearly doubled render time.
func (b *builder) breakPoints(s style, txt string) string {
	minLen := 24
	if s.code || s.link != "" {
		minLen = 12
	}
	if b.inTable {
		return breakable(txt, minLen)
	}
	limit := 0.7 * b.t.ContentW()
	var f *canvas.FontFace
	for _, tok := range strings.FieldsFunc(txt, unicode.IsSpace) {
		if utf8.RuneCountInString(tok) < minLen {
			continue
		}
		if f == nil {
			f = b.face(s)
		}
		if f.TextWidth(tok) > limit {
			return breakable(txt, minLen)
		}
	}
	return txt
}

// breakAfter are the characters after which a long URL, path or identifier
// may wrap.
const breakAfter = "/?&#"

// breakable inserts zero-width spaces (invisible optional breaks) into every
// whitespace-separated token of at least minLen characters, so a long URL,
// path or identifier can wrap instead of running off the page or across a
// table cell (#60). Break points go after the characters in breakAfter (but
// not inside "://" or "//"), at camelCase boundaries, and, where a token
// still runs 20 characters without one, every 20 characters. Break points
// are kept sparse on purpose: each one is a candidate the Knuth-Plass
// breaker must weigh on every layout, and dense ones doubled render time. Short tokens are
// left alone, and the text reads and copies the same: the zero-width space
// draws nothing.
func breakable(txt string, minLen int) string {
	const maxRun = 20
	fields := strings.FieldsFunc(txt, unicode.IsSpace)
	long := false
	for _, f := range fields {
		if utf8.RuneCountInString(f) >= minLen {
			long = true
			break
		}
	}
	if !long {
		return txt
	}
	var sb strings.Builder
	rs := []rune(txt)
	for i := 0; i < len(rs); {
		if unicode.IsSpace(rs[i]) {
			sb.WriteRune(rs[i])
			i++
			continue
		}
		j := i
		for j < len(rs) && !unicode.IsSpace(rs[j]) {
			j++
		}
		tok := rs[i:j]
		if len(tok) < minLen {
			sb.WriteString(string(tok))
		} else {
			run := 0 // characters since the last break opportunity
			for k, r := range tok {
				next := rune(0)
				if k+1 < len(tok) {
					next = tok[k+1]
				}
				if k > 0 && unicode.IsUpper(r) && unicode.IsLower(tok[k-1]) && run >= 3 {
					sb.WriteRune(zwsp) // camelCase boundary
					run = 0
				}
				sb.WriteRune(r)
				run++
				switch {
				case next == 0:
				case strings.ContainsRune(breakAfter, r) && next != '/' && !strings.ContainsRune(breakAfter, next):
					sb.WriteRune(zwsp)
					run = 0
				case r == '-' || r == zwsp || r == shy:
					run = 0 // canvas already breaks here
				case run >= maxRun:
					sb.WriteRune(zwsp)
					run = 0
				}
			}
		}
		i = j
	}
	return sb.String()
}

// warnRune records a rune that no configured font can render, once each.
func (b *builder) warnRune(r rune) {
	if b.missing == nil {
		b.missing = map[rune]bool{}
	}
	if b.missing[r] {
		return
	}
	b.missing[r] = true
	b.warn = append(b.warn, fmt.Sprintf("no glyph for %q (U+%04X) in any configured font", r, r))
}

// imageRun builds an inline-image run scaled so the image's height matches the
// cap height of the surrounding text, keeping its aspect ratio. The resolution
// is chosen to yield that target height; the run keeps the text face so canvas
// has a baseline to centre the image against.
func (b *builder) imageRun(s style, img image.Image) Run {
	f := b.face(s)
	if s.link != "" {
		b.links[f] = s.link
	}
	target := f.Metrics().CapHeight // mm
	if target <= 0 {
		target = pt(s.size) * 0.7
	}
	px := img.Bounds().Dy()
	if px <= 0 {
		px = 1
	}
	res := canvas.Resolution(float64(px) / target) // px per mm
	return Run{Face: f, Img: img, ImgRes: res, Link: s.link}
}

// svgRun builds an inline SVG run scaled so the graphic's height matches the
// cap height of the surrounding text, preserving aspect ratio.
func (b *builder) svgRun(s style, c *canvas.Canvas) Run {
	f := b.face(s)
	if s.link != "" {
		b.links[f] = s.link
	}
	target := f.Metrics().CapHeight // mm
	if target <= 0 {
		target = pt(s.size) * 0.7
	}
	return Run{Face: f, SVG: scaleCanvasToHeight(c, target), Link: s.link}
}

// scaleCanvasToHeight returns a new canvas of the source scaled uniformly so
// its height is h mm (aspect preserved). A degenerate source is returned as-is.
func scaleCanvasToHeight(src *canvas.Canvas, h float64) *canvas.Canvas {
	sw, sh := src.Size()
	if sw <= 0 || sh <= 0 || h <= 0 {
		return src
	}
	scale := h / sh
	dst := canvas.New(sw*scale, sh*scale)
	src.RenderViewTo(dst, canvas.Identity.Scale(scale, scale))
	return dst
}

func (b *builder) inline(n ast.Node, s style, out *[]Run) {
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		switch v := c.(type) {
		case *ast.Text:
			txt := decodeText(v.Segment.Value(b.src))
			if v.SoftLineBreak() {
				// A line break inside CJK text joins without a space, as
				// browsers do; elsewhere it's a word space.
				last, _ := utf8.DecodeLastRuneInString(txt)
				if !(isCJK(last) && isCJK(firstRune(v.NextSibling(), b.src))) {
					txt += " "
				}
			}
			if v.HardLineBreak() {
				txt += "\n"
			}
			b.emit(s, txt, out)
		case *ast.String:
			b.emit(s, string(v.Value), out)
		case *ast.CodeSpan:
			cs := s
			cs.code = true
			var buf bytes.Buffer
			for cc := v.FirstChild(); cc != nil; cc = cc.NextSibling() {
				if t, ok := cc.(*ast.Text); ok {
					buf.Write(t.Segment.Value(b.src))
				}
			}
			b.emit(cs, buf.String(), out)
		case *ast.Emphasis:
			es := s
			if v.Level >= 2 {
				es.weight = canvas.FontBold
			} else {
				es.italic = true
			}
			b.inline(v, es, out)
		case *xast.Strikethrough:
			ss := s
			ss.strike = true
			b.inline(v, ss, out)
		case *ast.Link:
			ls := s
			ls.link = b.resolveLink(string(v.Destination))
			b.inline(v, ls, out)
		case *ast.AutoLink:
			ls := s
			u := string(v.URL(b.src))
			if v.AutoLinkType == ast.AutoLinkEmail && !strings.HasPrefix(strings.ToLower(u), "mailto:") {
				u = "mailto:" + u // goldmark returns the bare address
			}
			ls.link = u
			b.emit(ls, string(v.Label(b.src)), out)
		case *ast.Image:
			// An inline image renders at the surrounding text's cap height,
			// vertically centred on the line. If the file is missing or fails to
			// decode, fall back to the alt text.
			switch m, c, ok := b.loadAny(string(v.Destination)); {
			case !ok:
				b.inline(v, s, out) // already warned
			case c != nil:
				*out = append(*out, b.svgRun(s, c))
			default:
				*out = append(*out, b.imageRun(s, m))
			}
		case *mathNode:
			*out = append(*out, b.mathRun(s, v.Src, v.Display)...)
		case *xast.FootnoteLink:
			if b.t.Footnotes == "none" {
				continue
			}
			f := b.t.Text.Face(s.size, b.t.Link, canvas.FontSuperscript)
			n := v.Index + b.noteOffset
			b.notes[f] = n
			*out = append(*out, Run{Face: f, Text: strconv.Itoa(n)})
		case *ast.RawHTML:
			// A tag, not text. goldmark emits the text between tags as
			// ast.Text, so "strip" simply means: ignore the tags.
			raw := stripComments(rawHTML(v.Segments, b.src))
			if brRe.MatchString(raw) {
				*out = append(*out, b.run(s, "\n"))
			}
			if imgRe.MatchString(raw) && b.t.HTML != "drop" {
				im := parseImg(raw)
				switch m, c, ok := b.loadAny(im.src); {
				case !ok:
					b.emit(s, im.alt, out)
				case c != nil:
					*out = append(*out, b.svgRun(s, c))
				default:
					*out = append(*out, b.imageRun(s, m))
				}
			}
			b.warnHTML(raw)
		default:
			b.inline(c, s, out)
		}
	}
}

// decodeText resolves backslash escapes and entity/numeric character
// references in a text segment. goldmark leaves both to the renderer, so the
// raw segment still reads "\*x\*" or "&copy;". Running it through goldmark's own
// HTML text writer gives exactly CommonMark's semantics (an escaped "\&copy;"
// stays literal); html.UnescapeString then undoes only the writer's HTML
// escaping. Code spans and code blocks never come through here.
func decodeText(seg []byte) string {
	if bytes.IndexByte(seg, '\\') < 0 && bytes.IndexByte(seg, '&') < 0 {
		return string(seg) // fast path: nothing to decode
	}
	var buf bytes.Buffer
	w := bufio.NewWriter(&buf)
	gmhtml.DefaultWriter.Write(w, seg)
	w.Flush()
	return stdhtml.UnescapeString(buf.String())
}

func (b *builder) runs(n ast.Node, s style) []Run {
	var out []Run
	b.inline(n, s, &out)
	return out
}

// ---------------------------------------------------------------------------
// blocks
// ---------------------------------------------------------------------------

// endBlock gives the last item pushed since start at least BlockSpace after
// it, so a tight list or a definition list (whose items carry only 0.7 mm) is
// set off from the paragraph that follows, like code and tables are.
func (b *builder) endBlock(start int) {
	if len(b.items) > start {
		if sp, ok := b.items[len(b.items)-1].B.(spacer); ok {
			sp.ensureAfter(b.t.BlockSpace)
		}
	}
}

func (b *builder) push(blk Block, indent float64, bars []Bar, m *Marker) {
	b.items = append(b.items, Item{B: blk, Indent: indent, Bars: bars, Marker: m})
}

// depth is the list-nesting level (0 at the document root); it selects the
// unordered-list bullet glyph independently of the millimetre inset, so a
// custom spacing.indent doesn't disturb the bullet cycle.
func (b *builder) blocks(n ast.Node, indent float64, bars []Bar, marker *Marker, depth int) {
	first := true
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		m := marker
		if !first {
			m = nil
		}
		b.block(c, indent, bars, m, depth)
		first = false
	}
}

func (b *builder) block(n ast.Node, indent float64, bars []Bar, marker *Marker, depth int) {
	t := b.t
	body := style{size: t.BodySize}

	switch v := n.(type) {
	case *ast.Heading:
		lvl := v.Level
		if lvl > 6 {
			lvl = 6
		}
		hs := style{size: t.HeadSize[lvl-1], weight: canvas.FontBold}
		runs := b.runs(v, hs)
		// The anchor and the document title come from the unnumbered text,
		// so GitHub-style links keep working when numbering is on.
		bare := strings.ReplaceAll(plainText(withoutRefs(runs, b.notes)), string(zwsp), "")
		id := b.headingID(v, bare)
		if num := b.sectionNumber(lvl); num != "" {
			runs = append([]Run{b.run(hs, num+numGap)}, runs...)
		}
		// Footnote ref markers are superscript digits in the runs; they must
		// not leak into the title, running header, outline or TOC.
		plain := strings.ReplaceAll(plainText(withoutRefs(runs, b.notes)), string(zwsp), "")
		if lvl == 1 && t.H1NewPage && len(b.items) > 0 {
			b.push(&PageBreak{}, indent, bars, nil)
		}
		if lvl == 1 && b.title == "" {
			b.title = bare
		}
		h := &Heading{
			base:  base{before: t.HeadSpaceHi[lvl-1], after: t.HeadSpaceLo[lvl-1], keep: true},
			Level: lvl, Runs: runs, Plain: plain, ID: id,
			Opts: t.textOpts(), Rule: lvl <= t.HeadingRules, T: t,
		}
		b.push(h, indent, bars, marker)

	case *ast.Paragraph, *ast.TextBlock:
		// A paragraph that is only $$...$$ is a display formula.
		if p, ok := v.(*ast.Paragraph); ok && p.ChildCount() == 1 {
			if m, ok := p.FirstChild().(*mathNode); ok && m.Display {
				b.displayMath(m.Src, indent, bars, marker)
				return
			}
		}
		// A paragraph whose only content is an image, or a link wrapping only
		// an image ([![alt](fig.png)](url)), becomes a figure.
		if p, ok := v.(*ast.Paragraph); ok {
			if img, link := soleImage(p); img != nil {
				if m, c, ok := b.loadAny(string(img.Destination)); ok {
					b.push(&Image{
						base:    base{before: t.BlockSpace, after: t.BlockSpace},
						Img:     m,
						SVG:     c,
						Caption: b.runs(img, style{size: t.SmallSize, color: colMuted}),
						Link:    link,
						T:       t,
					}, indent, bars, marker)
					return
				}
				// missing or unreadable (already warned): fall through to alt text
			}
		}
		runs := b.runs(v, body)
		if len(runs) == 0 {
			return
		}
		if pt := strings.TrimSpace(plainText(runs)); pt == `\newpage` || pt == `\pagebreak` {
			b.push(&PageBreak{}, indent, bars, marker)
			return
		}
		sp := t.ParaSpace
		if _, ok := v.(*ast.TextBlock); ok {
			sp = 0.7 // tight list items
		}
		p := &Para{
			base: base{before: 0, after: sp},
			Runs: runs, Align: t.bodyAlign(), Opts: t.textOpts(),
			Orphan: t.Orphans, Widow: t.Widows,
		}
		b.push(p, indent, bars, marker)

	case *ast.FencedCodeBlock:
		var info string
		if v.Info != nil {
			info = string(v.Info.Segment.Value(b.src))
		}
		opts := parseFenceInfo(info)
		if opts.lang == "math" && t.Math {
			var src strings.Builder
			for i := 0; i < v.Lines().Len(); i++ {
				seg := v.Lines().At(i)
				src.Write(seg.Value(b.src))
			}
			b.displayMath(strings.TrimSpace(src.String()), indent, bars, marker)
			return
		}
		src := b.segText(v.Lines())
		if opts.include != "" {
			if inc, ok := b.include(&opts); ok {
				src = inc
			} else if strings.TrimSpace(src) == "" {
				src, opts.lang = "[include "+opts.include+": not available]", "text"
			}
		}
		if b.filtered(opts, src, indent, bars, marker) {
			return
		}
		code := b.code(src, opts)
		if opts.title != "" {
			// A small muted caption above the code that never ends a page.
			f := t.Mono.Face(t.SmallSize, t.Muted, canvas.FontBold)
			b.push(&Para{
				base: base{before: t.BlockSpace, after: 1, keep: true},
				Runs: b.monoRuns(f, opts.title), Align: canvas.Left, Opts: t.monoOpts(),
			}, indent, bars, marker)
			marker = nil
			code.before = 0
		}
		b.push(code, indent, bars, marker)

	case *mathBlock:
		b.displayMath(strings.TrimSpace(v.Src.String()), indent, bars, marker)

	case *ast.CodeBlock:
		b.push(b.code(b.segText(v.Lines()), fenceOpts{}), indent, bars, marker)

	case *ast.Blockquote:
		// Each quote level adds a bar at its own inset. Copy rather than
		// append in place, so sibling quotes don't share a backing array.
		b.quotes++
		bar := Bar{ID: b.quotes, Inset: indent + t.IndentStep}
		kind := alertKind(v, b.src)
		if kind != "" {
			bar.Color = t.Alert[kind]
		}
		inner := append(slices.Clone(bars), bar)
		if kind != "" {
			// GitHub alert: a bold label in the alert colour, kept with the body.
			label := strings.ToUpper(kind[:1]) + kind[1:]
			b.push(&Para{
				base:  base{after: 0.7, keep: v.FirstChild() != nil},
				Runs:  []Run{{Face: t.Text.Face(t.BodySize, bar.Color, canvas.FontBold), Text: label}},
				Align: canvas.Left, Opts: t.textOpts(), Orphan: 1, Widow: 1,
			}, indent+t.IndentStep, inner, marker)
			marker = nil
		}
		b.blocks(v, indent+t.IndentStep, inner, marker, depth)

	case *ast.List:
		start := len(b.items)
		b.list(v, indent, bars, depth+1, marker)
		if depth == 0 {
			b.endBlock(start) // a nested list ends inside its item: keep it tight
		}

	case *ast.ListItem:
		b.blocks(v, indent, bars, marker, depth)

	case *ast.ThematicBreak:
		b.push(&Rule{base: base{before: t.BlockSpace, after: t.BlockSpace}, T: t}, indent, bars, marker)

	case *xast.Table:
		b.table(v, indent, bars, marker)

	case *xast.DefinitionList:
		start := len(b.items)
		b.blocks(v, indent, bars, marker, depth)
		if depth == 0 {
			b.endBlock(start)
		}

	case *xast.DefinitionTerm:
		// The term is inline content; render it bold and keep it with the
		// description that follows.
		runs := b.runs(v, style{size: t.BodySize, weight: canvas.FontBold})
		if len(runs) == 0 {
			return
		}
		b.push(&Para{
			base: base{after: 0.7, keep: true},
			Runs: runs, Align: t.bodyAlign(), Opts: t.textOpts(),
			Orphan: t.Orphans, Widow: t.Widows,
		}, indent, bars, marker)

	case *xast.DefinitionDescription:
		// The description is block content, inset one step under its term.
		b.blocks(v, indent+t.IndentStep, bars, nil, depth)

	case *xast.FootnoteList:
		if t.Footnotes == "none" {
			return
		}
		nt := noteTheme(t)
		for fn := n.FirstChild(); fn != nil; fn = fn.NextSibling() {
			f, ok := fn.(*xast.Footnote)
			if !ok {
				continue
			}
			// A footnote holds blocks (several paragraphs, a list, code), so
			// build them with the ordinary flow builder at the small size.
			sub := b.child(nt)
			sub.blocks(f, 0, nil, nil, 0)
			for _, w := range sub.warn {
				if !slices.Contains(b.warn, w) {
					b.warn = append(b.warn, w)
				}
			}
			b.body[f.Index+b.noteOffset] = Note{Num: f.Index + b.noteOffset, Items: sub.items}
		}
		// Footnotes are not part of the flow: the paginator places them.

	case *xast.FootnoteBacklink:
		// never rendered

	case *ast.HTMLBlock:
		raw := rawHTML(v.Lines(), b.src)
		if pageBreakRe.MatchString(strings.TrimSpace(raw)) {
			b.push(&PageBreak{}, indent, bars, marker)
			return
		}
		if v.HasClosure() {
			// goldmark keeps the closing line of a comment, <script>, etc.
			// outside Lines(); without it a multi-line comment loses its "-->"
			// and its contents leak out as text.
			raw += string(v.ClosureLine.Value(b.src))
		}
		raw = stripComments(raw)
		b.warnHTML(raw)
		if t.HTML == "drop" {
			return
		}
		// A block of nothing but <img> tags (the centred README logo) renders
		// its local images as figures; any other <img> becomes its alt text.
		if imgs := parseImgs(raw); len(imgs) > 0 {
			if strings.TrimSpace(tagRe.ReplaceAllString(raw, "")) == "" {
				for _, im := range imgs {
					b.htmlFigure(im, indent, bars, marker)
					marker = nil
				}
				return
			}
			raw = imgRe.ReplaceAllStringFunc(raw, func(tag string) string { return " " + parseImg(tag).alt + " " })
		}
		txt := strings.TrimSpace(tagRe.ReplaceAllString(raw, " "))
		txt = wsRe.ReplaceAllString(txt, " ")
		if txt == "" {
			return
		}
		b.push(&Para{
			base:  base{after: t.ParaSpace},
			Runs:  []Run{b.run(body, txt)},
			Align: t.bodyAlign(), Opts: t.textOpts(),
			Orphan: t.Orphans, Widow: t.Widows,
		}, indent, bars, marker)

	default:
		b.blocks(n, indent, bars, marker, depth)
	}
}

// anchorID returns the GitHub-style slug for a heading, so links written for
// GitHub's renderer ([x](#getting-started)) resolve in the PDF too: lower-case,
// punctuation dropped, spaces to hyphens, and -1, -2, ... on repeats.
func (b *builder) anchorID(plain string) string {
	var sb strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(plain)) {
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r), r == '-', r == '_':
			sb.WriteRune(r)
		case r == ' ':
			sb.WriteRune('-')
		}
	}
	base := b.prefix + sb.String()
	if b.ids == nil {
		b.ids = map[string]bool{}
	}
	id := base
	for n := 1; b.ids[id]; n++ {
		id = base + "-" + strconv.Itoa(n)
	}
	b.ids[id] = true
	return id
}

// numGap separates a section number from its title: two no-break spaces, which
// IBM Plex has (it lacks U+2002) and which keep the number with the title.
const numGap = "\u00a0\u00a0"

// sectionNumber advances the section counters for a heading at lvl and
// returns its number ("2", "2.1", "2.1.3"), or "" when numbering is off or the
// level is above number_from. A skipped level counts as 0, as in Pandoc.
func (b *builder) sectionNumber(lvl int) string {
	t := b.t
	if !t.NumberSects || lvl < t.NumberFrom {
		return ""
	}
	i := lvl - t.NumberFrom // index of this level among numbered levels
	b.secs[i]++
	for j := i + 1; j < len(b.secs); j++ {
		b.secs[j] = 0
	}
	parts := make([]string, i+1)
	for j := 0; j <= i; j++ {
		parts[j] = strconv.Itoa(b.secs[j])
	}
	return strings.Join(parts, ".")
}

// displayMath pushes a display formula: centred on its own, never split.
func (b *builder) displayMath(src string, indent float64, bars []Bar, marker *Marker) {
	t := b.t
	if src == "" {
		return
	}
	b.push(&Para{
		base:  base{before: t.BlockSpace, after: t.BlockSpace},
		Runs:  b.mathRun(style{size: t.BodySize}, src, true),
		Align: canvas.Center, Opts: t.textOpts(), Orphan: 1, Widow: 1,
	}, indent, bars, marker)
}

// titlePage puts a cover in front of the document, from front matter with
// the first H1 as the fallback title. Without any title there is no cover.
func (b *builder) titlePage(meta Meta) {
	title := meta.Title
	if title == "" {
		title = b.title
	}
	if title == "" {
		b.warn = append(b.warn, "title_page: no title in front matter and no heading; no cover page")
		return
	}
	tp := &TitlePage{Title: title, Subtitle: meta.Subtitle, Author: meta.Author, Date: meta.Date, T: b.t}
	if meta.Logo != "" {
		if m, c, ok := b.loadAny(meta.Logo); ok {
			tp.Logo = &Image{Img: m, SVG: c, T: b.t}
			if w, h := tp.Logo.dims(b.t.ContentW()); h > 40 { // logos stay modest
				tp.Logo.WidthMM = w * 40 / h
			}
		}
	}
	b.items = append([]Item{{B: tp}}, b.items...)
}

// noteTheme is the theme footnote content is built with: everything at the
// small size, with tighter spacing.
func noteTheme(t *Theme) *Theme {
	nt := *t
	nt.BodySize = t.SmallSize
	nt.CodeSize = min(t.CodeSize, t.SmallSize*0.92)
	for i := range nt.HeadSize {
		nt.HeadSize[i] = t.SmallSize
		nt.HeadSpaceHi[i] = t.HeadSpaceHi[i] * 0.5
		nt.HeadSpaceLo[i] = t.HeadSpaceLo[i] * 0.5
	}
	nt.ParaSpace = 1.2
	nt.BlockSpace = 1.4
	nt.CodePad = t.CodePad * 0.7
	return &nt
}

// child returns a builder for nested content (footnotes) with its own theme
// and item list, sharing the document-wide tables: links, footnote refs and
// bodies, anchors, and missing-glyph bookkeeping.
func (b *builder) child(t *Theme) *builder {
	if b.missing == nil {
		b.missing = map[rune]bool{}
	}
	if b.ids == nil {
		b.ids = map[string]bool{}
	}
	return &builder{
		t: t, src: b.src, base: b.base,
		links: b.links, notes: b.notes, body: b.body,
		missing: b.missing, ids: b.ids, quotes: b.quotes + 1000,
	}
}

// headingID is the heading's explicit {#id} if it has one, else the
// GitHub-style slug of its text.
func (b *builder) headingID(h *ast.Heading, plain string) string {
	if v, ok := h.AttributeString("id"); ok {
		if raw, ok := v.([]byte); ok && len(raw) > 0 {
			id := b.prefix + string(raw)
			if b.ids == nil {
				b.ids = map[string]bool{}
			}
			b.ids[id] = true
			return id
		}
	}
	return b.anchorID(plain)
}

// resolveLink maps a link destination to what the PDF should point at.
// "#x" becomes this chapter's anchor; in book mode "other.md#x" and
// "other.md" become anchors in that chapter. Both kinds are recorded so
// missing targets can be reported. Anything else is left alone.
func (b *builder) resolveLink(dest string) string {
	if strings.HasPrefix(dest, "#") {
		// canvas turns "#name" into a GoTo to the anchor of that name; match
		// the decoded form of the slug
		frag := dest[1:]
		if u, err := url.PathUnescape(frag); err == nil {
			frag = u
		}
		b.targets = append(b.targets, b.prefix+frag)
		return "#" + b.prefix + frag
	}
	if b.chapters == nil || strings.Contains(dest, ":") || strings.HasPrefix(dest, "//") {
		return dest
	}
	path, frag, _ := strings.Cut(dest, "#")
	if u, err := url.PathUnescape(path); err == nil {
		path = u
	}
	abs, err := filepath.Abs(filepath.Join(b.base, filepath.FromSlash(path)))
	if err != nil {
		return dest
	}
	pre, ok := b.chapters[abs]
	if !ok {
		return dest // a file outside the book: leave the link as written
	}
	if u, err := url.PathUnescape(frag); err == nil {
		frag = u
	}
	b.targets = append(b.targets, pre+frag)
	return "#" + pre + frag
}

// displayTarget turns a scoped anchor ("c2/setup") back into how the link
// was written ("chapter 2, #setup") for warnings.
func displayTarget(name string) string {
	if pre, frag, ok := strings.Cut(name, "/"); ok && strings.HasPrefix(pre, "c") {
		if frag == "" {
			return "chapter " + pre[1:]
		}
		return "#" + frag + " (chapter " + pre[1:] + ")"
	}
	return "#" + name
}

// checkTargets warns, once per name, about "#name" links with no heading of
// that name: in the PDF they would silently go nowhere.
func (b *builder) checkTargets() {
	seen := map[string]bool{}
	for _, name := range b.targets {
		if b.ids[name] || seen[name] {
			continue
		}
		seen[name] = true
		b.warn = append(b.warn, fmt.Sprintf("link to %s: no heading has that anchor", displayTarget(name)))
	}
}

// imgRe matches an HTML <img> tag; attrRe pulls attributes out of one.
var (
	imgRe  = regexp.MustCompile(`(?is)<img\b[^>]*>`)
	attrRe = regexp.MustCompile(`(?is)\b(src|alt|width)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
)

// htmlImg is the part of an <img> tag inkcap uses.
type htmlImg struct {
	src, alt string
	widthMM  float64 // from width="N" (CSS px, 96 per inch); 0 if unset
}

func parseImg(tag string) htmlImg {
	var im htmlImg
	for _, m := range attrRe.FindAllStringSubmatch(tag, -1) {
		v := stdhtml.UnescapeString(m[2] + m[3] + m[4])
		switch strings.ToLower(m[1]) {
		case "src":
			im.src = v
		case "alt":
			im.alt = v
		case "width":
			if px, err := strconv.ParseFloat(strings.TrimSuffix(v, "px"), 64); err == nil && px > 0 {
				im.widthMM = px * 25.4 / 96
			}
		}
	}
	return im
}

func parseImgs(raw string) []htmlImg {
	var out []htmlImg
	for _, tag := range imgRe.FindAllString(raw, -1) {
		out = append(out, parseImg(tag))
	}
	return out
}

// htmlFigure renders an HTML <img> as a figure, or its alt text if the image
// can't be loaded (remote, missing: loadAny warns).
func (b *builder) htmlFigure(im htmlImg, indent float64, bars []Bar, marker *Marker) {
	t := b.t
	if m, c, ok := b.loadAny(im.src); ok {
		var cap []Run
		if im.alt != "" {
			b.emit(style{size: t.SmallSize, color: colMuted}, im.alt, &cap)
		}
		b.push(&Image{
			base: base{before: t.BlockSpace, after: t.BlockSpace},
			Img:  m, SVG: c, Caption: cap, WidthMM: im.widthMM, T: t,
		}, indent, bars, marker)
		return
	}
	if im.alt != "" {
		var runs []Run
		b.emit(style{size: t.BodySize}, im.alt, &runs)
		b.push(&Para{
			base: base{after: t.ParaSpace}, Runs: runs,
			Align: t.bodyAlign(), Opts: t.textOpts(), Orphan: t.Orphans, Widow: t.Widows,
		}, indent, bars, marker)
	}
}

// alertRe matches a GitHub alert marker line.
var alertRe = regexp.MustCompile(`(?i)^\[!(note|tip|important|warning|caution)\]$`)

// alertKind detects a GitHub alert (a blockquote whose first line is exactly
// "[!NOTE]", "[!TIP]", "[!IMPORTANT]", "[!WARNING]" or "[!CAUTION]"),
// removes the marker from the AST, and returns the lower-cased kind, or "".
// As on GitHub, "[!NOTE] text" on the same line is an ordinary quote.
func alertKind(q *ast.Blockquote, src []byte) string {
	p, ok := q.FirstChild().(*ast.Paragraph)
	if !ok {
		return ""
	}
	var first []ast.Node
	var line strings.Builder
	for c := p.FirstChild(); c != nil; c = c.NextSibling() {
		tx, ok := c.(*ast.Text)
		if !ok {
			return ""
		}
		first = append(first, c)
		line.Write(tx.Segment.Value(src))
		if tx.SoftLineBreak() || tx.HardLineBreak() {
			break
		}
	}
	m := alertRe.FindStringSubmatch(strings.TrimSpace(line.String()))
	if m == nil {
		return ""
	}
	for _, n := range first {
		p.RemoveChild(p, n)
	}
	if p.ChildCount() == 0 {
		q.RemoveChild(q, p)
	}
	return strings.ToLower(m[1])
}

// pageBreakRe matches an HTML comment that asks for a page break.
var pageBreakRe = regexp.MustCompile(`(?i)^<!--\s*(page-?break|new-?page)\s*-->$`)

// commentRe matches the parts of HTML that are never content: comments
// (including one left unclosed at the end of a block), processing
// instructions, and <!DOCTYPE>/<![CDATA[ declarations. They are dropped
// silently, never rendered and never warned about.
var commentRe = regexp.MustCompile(`(?s)<!--.*?(?:-->|$)|<\?.*?(?:\?>|$)|<![A-Za-z\[][^>]*>`)

func stripComments(raw string) string { return commentRe.ReplaceAllString(raw, " ") }

var (
	tagRe = regexp.MustCompile(`(?s)<[^>]*>`)
	wsRe  = regexp.MustCompile(`\s+`)
	brRe  = regexp.MustCompile(`(?i)^<br\s*/?>$`)
)

func rawHTML(segs *text.Segments, src []byte) string {
	var sb strings.Builder
	for i := 0; i < segs.Len(); i++ {
		seg := segs.At(i)
		sb.Write(seg.Value(src))
	}
	return sb.String()
}

// warnHTML records dropped markup once per distinct tag name, so a document
// full of <br> produces one line of warning, not four hundred.
func (b *builder) warnHTML(raw string) {
	for _, m := range tagRe.FindAllString(raw, -1) {
		name := strings.Trim(m, "</> \t\n")
		if i := strings.IndexAny(name, " \t\n"); i > 0 {
			name = name[:i]
		}
		if name == "" || name == "br" || strings.EqualFold(name, "img") {
			continue
		}
		w := "dropped HTML tag <" + name + ">"
		if !slices.Contains(b.warn, w) {
			b.warn = append(b.warn, w)
		}
	}
}

func (b *builder) list(v *ast.List, indent float64, bars []Bar, depth int, outer *Marker) {
	t := b.t
	ms := style{size: t.BodySize, color: colFG}
	delim := "."
	if v.Marker == ')' {
		delim = ")"
	}

	// An ordered list widens its own indent to fit its widest label, so
	// "100." doesn't stick out into the margin.
	step := t.IndentStep
	if v.IsOrdered() {
		f := b.face(ms)
		last := v.Start + v.ChildCount() - 1
		for _, n := range []int{v.Start, last} {
			if w := f.TextWidth(strconv.Itoa(n)+delim) + 1.6 + 1.0; w > step {
				step = w
			}
		}
	}

	i := v.Start // goldmark sets this for every ordered list; 0 is a real start
	for li := v.FirstChild(); li != nil; li = li.NextSibling() {
		var label string
		if v.IsOrdered() {
			label = strconv.Itoa(i) + delim
			i++
		} else {
			label = markerGlyph(depth)
		}
		mk := &Marker{Text: label, Face: b.face(ms), Step: step, Outer: outer}
		outer = nil // only the first item sits on the enclosing item's line
		if label == "\u25e6" {
			mk.Shape = ShapeRing
		}

		// A task-list checkbox replaces the bullet.
		if item, ok := li.(*ast.ListItem); ok {
			if tb := item.FirstChild(); tb != nil {
				if cb, ok := tb.FirstChild().(*xast.TaskCheckBox); ok {
					if cb.IsChecked {
						mk.Text, mk.Shape = "\u2611", ShapeBoxChecked
					} else {
						mk.Text, mk.Shape = "\u2610", ShapeBox
					}
					tb.RemoveChild(tb, cb)
				}
			}
		}
		if mk.Shape == ShapeText {
			mk.Face = b.markerFace(ms, mk.Face, mk.Text)
		}
		start := len(b.items)
		b.blocks(li, indent+step, bars, mk, depth)
		if !b.placed(mk, start) {
			// An empty item ("- ", or a bare "- [ ]") still shows its marker.
			b.push(&Para{
				base: base{after: 0.7}, Runs: []Run{b.run(ms, "\u00a0")},
				Align: canvas.Left, Opts: t.textOpts(), Orphan: 1, Widow: 1,
			}, indent+step, bars, mk)
		}
	}
}

// placed reports whether an item carrying m was pushed since start, directly
// or as the Outer marker of a nested list's first item ("- - x").
func (b *builder) placed(m *Marker, start int) bool {
	for _, it := range b.items[start:] {
		for x := it.Marker; x != nil; x = x.Outer {
			if x == m {
				return true
			}
		}
	}
	return false
}

// markerFace returns a face that can render every rune of a text marker: the
// primary face if it covers them all, else the first fallback family that
// does. Uncovered runes are reported, so a custom font without "\u2022" is noticed
// rather than silently drawing .notdef boxes.
func (b *builder) markerFace(s style, primary *canvas.FontFace, txt string) *canvas.FontFace {
	all := func(f *canvas.FontFace) bool {
		for _, r := range txt {
			if !covers(f, r) {
				return false
			}
		}
		return true
	}
	if all(primary) {
		return primary
	}
	size, args := b.faceArgs(s)
	for _, fam := range b.t.Fallback {
		if ff := fam.Face(size, args...); all(ff) {
			return ff
		}
	}
	for _, r := range txt {
		if !covers(primary, r) {
			b.warnRune(r)
		}
	}
	return primary
}

// markerGlyph cycles the unordered-list bullet by nesting depth: \u2022 at the top
// level, \u25e6 one level in, \u2013 deeper, then repeating. depth is 1-based here (the
// outermost list is depth 1).
func markerGlyph(depth int) string {
	switch (depth - 1) % 3 {
	case 0:
		return "\u2022"
	case 1:
		return "\u25e6"
	default:
		return "\u2013"
	}
}

func (b *builder) table(v *xast.Table, indent float64, bars []Bar, marker *Marker) {
	t := b.t
	tb := &Table{
		base: base{before: t.BlockSpace, after: t.BlockSpace},
		T:    t, PadX: pt(5), PadY: pt(4),
	}
	align := func(a xast.Alignment) canvas.TextAlign {
		switch a {
		case xast.AlignCenter:
			return canvas.Center
		case xast.AlignRight:
			return canvas.Right
		default:
			return canvas.Left
		}
	}
	for row := v.FirstChild(); row != nil; row = row.NextSibling() {
		hdr := false
		if _, ok := row.(*xast.TableHeader); ok {
			hdr = true
		}
		var cells []Cell
		for c := row.FirstChild(); c != nil; c = c.NextSibling() {
			tc, ok := c.(*xast.TableCell)
			if !ok {
				continue
			}
			s := style{size: t.BodySize}
			if hdr {
				s.weight = canvas.FontBold
			}
			b.inTable = true
			cells = append(cells, Cell{Runs: b.runs(tc, s), Align: align(tc.Alignment)})
			b.inTable = false
		}
		if hdr {
			tb.Head = cells
		} else {
			tb.Rows = append(tb.Rows, cells)
		}
	}
	b.push(tb, indent, bars, marker)
}

// ---------------------------------------------------------------------------
// code + syntax highlighting
// ---------------------------------------------------------------------------

// filtered draws a fenced block as a figure when [filters] has a command for
// its language, with the fence's title as the caption. It reports false (the
// caller shows the code) when there is no filter or the filter failed; a
// failing language warns once, not once per block.
func (b *builder) filtered(o fenceOpts, src string, indent float64, bars []Bar, marker *Marker) bool {
	command, ok := b.t.Filters[o.lang]
	if !ok || o.lang == "" {
		return false
	}
	c, err := b.runFilter(command, src)
	if err != nil {
		if !b.filterBad[o.lang] {
			if b.filterBad == nil {
				b.filterBad = map[string]bool{}
			}
			b.filterBad[o.lang] = true
			b.warn = append(b.warn, fmt.Sprintf("filter %s (%s): %v; showing the source instead", o.lang, command, err))
		}
		return false
	}
	t := b.t
	var cap []Run
	if o.title != "" {
		b.emit(style{size: t.SmallSize, color: colMuted}, o.title, &cap)
	}
	b.push(&Image{
		base: base{before: t.BlockSpace, after: t.BlockSpace},
		SVG:  c, Caption: cap, T: t,
	}, indent, bars, marker)
	return true
}

// segText is a code block's source text.
func (b *builder) segText(segs *text.Segments) string {
	var buf bytes.Buffer
	for i := 0; i < segs.Len(); i++ {
		seg := segs.At(i)
		buf.Write(seg.Value(b.src))
	}
	return buf.String()
}

func (b *builder) code(text string, o fenceOpts) *Code {
	t := b.t
	src := b.expandTabs(strings.TrimRight(text, "\n"))

	plain := t.Mono.Face(t.CodeSize, t.FG, canvas.FontRegular)
	lines := b.highlight(src, o.lang, plain)

	c := &Code{
		base:  base{before: t.BlockSpace, after: t.BlockSpace},
		Lines: lines, T: t,
		First:   1,
		Numbers: t.LineNumbers,
		nums:    t.Mono.Face(t.CodeSize, t.Muted, canvas.FontRegular),
		adv:     plain.TextWidth("M"),
		lineH:   plain.Metrics().LineHeight * 1.12,
	}
	if o.numbers != nil {
		c.Numbers = *o.numbers
	}
	if o.start != nil {
		c.First = *o.start
	}
	if len(o.highlight) > 0 {
		c.HL = make([]bool, len(lines))
		for n := range o.highlight {
			if n <= len(lines) {
				c.HL[n-1] = true
			}
		}
	}
	return c
}

func (b *builder) highlight(src, lang string, plain *canvas.FontFace) [][]Run {
	t := b.t
	lexer := lexers.Get(lang)
	if lexer == nil {
		lexer = lexers.Analyse(src)
	}
	if lexer == nil {
		return b.plainLines(src, plain)
	}
	st := styles.Get(t.ChromaStyle)
	if st == nil {
		st = styles.Fallback
	}
	it, err := lexer.Tokenise(nil, src)
	if err != nil {
		return b.plainLines(src, plain)
	}

	cache := map[chroma.StyleEntry]*canvas.FontFace{}
	faceFor := func(tok chroma.TokenType) *canvas.FontFace {
		e := st.Get(tok)
		if f, ok := cache[e]; ok {
			return f
		}
		style := canvas.FontRegular
		if e.Bold == chroma.Yes {
			style = canvas.FontBold
		}
		if e.Italic == chroma.Yes {
			style |= canvas.FontItalic
		}
		col := t.FG
		if e.Colour.IsSet() {
			col.R, col.G, col.B = e.Colour.Red(), e.Colour.Green(), e.Colour.Blue()
		}
		f := t.Mono.Face(t.CodeSize, col, style)
		cache[e] = f
		return f
	}

	var lines [][]Run
	cur := []Run{}
	for _, tok := range it.Tokens() {
		f := faceFor(tok.Type)
		parts := strings.Split(tok.Value, "\n")
		for i, p := range parts {
			if i > 0 {
				lines = append(lines, cur)
				cur = []Run{}
			}
			if p != "" {
				cur = append(cur, b.monoRuns(f, p)...)
			}
		}
	}
	lines = append(lines, cur)
	return lines
}

func (b *builder) plainLines(src string, f *canvas.FontFace) [][]Run {
	var out [][]Run
	for _, ln := range strings.Split(src, "\n") {
		if ln == "" {
			out = append(out, nil)
			continue
		}
		out = append(out, b.monoRuns(f, ln))
	}
	return out
}

// monoRuns splits code text into runs by glyph coverage, like emit does for
// prose: characters the mono face lacks switch to the first fallback family
// that has them (same size, colour and style), and a character no font covers
// is reported once. Code blocks used to bypass both.
func (b *builder) monoRuns(primary *canvas.FontFace, txt string) []Run {
	var out []Run
	var cur strings.Builder
	curFace := primary
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, Run{Face: curFace, Text: cur.String()})
			cur.Reset()
		}
	}
	for _, r := range txt {
		f := primary
		if !covers(primary, r) {
			f = b.monoFallback(primary, r)
		}
		if f != curFace {
			flush()
			curFace = f
		}
		cur.WriteRune(r)
	}
	flush()
	return out
}

// monoFallback finds (and caches per primary face) the fallback face covering
// r, or warns and returns primary.
func (b *builder) monoFallback(primary *canvas.FontFace, r rune) *canvas.FontFace {
	if b.monoFB == nil {
		b.monoFB = map[*canvas.FontFace][]*canvas.FontFace{}
	}
	faces, ok := b.monoFB[primary]
	if !ok {
		for _, fam := range b.t.Fallback {
			faces = append(faces, fam.Face(b.t.CodeSize, primary.Fill.Color, primary.Style))
		}
		b.monoFB[primary] = faces
	}
	for _, f := range faces {
		if covers(f, r) {
			return f
		}
	}
	b.warnRune(r)
	return primary
}

// expandTabs replaces each tab with spaces up to the next tab stop (a
// multiple of tab_width columns), per line, so tab-separated columns line up.
// It runs on the whole block before highlighting, while columns are still
// known; a token-at-a-time expansion can't know where a tab starts.
func (b *builder) expandTabs(s string) string {
	if !strings.Contains(s, "\t") {
		return s
	}
	tw := b.t.TabWidth
	var sb strings.Builder
	col := 0
	for _, r := range s {
		switch r {
		case '\t':
			n := tw - col%tw
			sb.WriteString(strings.Repeat(" ", n))
			col += n
		case '\n':
			sb.WriteRune(r)
			col = 0
		default:
			sb.WriteRune(r)
			col += monoCols(r)
		}
	}
	return sb.String()
}

// soleImage returns the image when a paragraph holds nothing but an image,
// or nothing but a link wrapping only an image (with that link's URL).
func soleImage(p *ast.Paragraph) (*ast.Image, string) {
	if p.ChildCount() != 1 {
		return nil, ""
	}
	switch c := p.FirstChild().(type) {
	case *ast.Image:
		return c, ""
	case *ast.Link:
		if c.ChildCount() == 1 {
			if img, ok := c.FirstChild().(*ast.Image); ok {
				return img, string(c.Destination)
			}
		}
	}
	return nil, ""
}

// loadAny loads a raster image or an SVG. On failure it warns, once per
// destination, and reports !ok so the caller falls back to the alt text.
// Remote images are deliberately not fetched: builds stay offline and
// reproducible.
func (b *builder) loadAny(dest string) (image.Image, *canvas.Canvas, bool) {
	var (
		m   image.Image
		c   *canvas.Canvas
		err error
	)
	switch {
	case strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "//"):
		err = fmt.Errorf("image %s: remote images are not fetched; showing the alt text", dest)
	case isSVG(dest):
		c, err = b.loadSVG(dest)
	default:
		m, err = b.loadImage(dest)
		if err != nil && !strings.HasPrefix(err.Error(), "image ") {
			err = fmt.Errorf("image %s: %w", dest, err) // decode errors lack the prefix
		}
	}
	if errors.Is(err, fs.ErrNotExist) {
		err = fmt.Errorf("image %s: not found; showing the alt text", dest)
	}
	if err != nil {
		if w := err.Error(); !slices.Contains(b.warn, w) {
			b.warn = append(b.warn, w)
		}
		return nil, nil, false
	}
	return m, c, true
}

// loadImage is used by the (optional) image path; kept simple on purpose.
func (b *builder) loadImage(rel string) (image.Image, error) {
	p := rel
	if !filepath.IsAbs(p) {
		p = filepath.Join(b.base, rel)
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, fmt.Errorf("image %s: %w", rel, err)
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	return img, err
}

// isSVG reports whether a destination looks like an SVG, by extension.
func isSVG(rel string) bool {
	return strings.EqualFold(filepath.Ext(rel), ".svg")
}

// loadSVG parses an SVG file into a vector canvas that embeds losslessly into
// the PDF. Returns an error (→ alt-text fallback) if the file is missing or the
// parser rejects it.
func (b *builder) loadSVG(rel string) (*canvas.Canvas, error) {
	p := rel
	if !filepath.IsAbs(p) {
		p = filepath.Join(b.base, rel)
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, fmt.Errorf("image %s: %w", rel, err)
	}
	defer f.Close()
	c, err := b.parseSVG(f)
	if err != nil {
		return nil, fmt.Errorf("image %s: %w", rel, err)
	}
	return c, nil
}

// parseSVG parses an SVG with its text set in the document's own fonts:
// monospace families in the mono face, everything else in the text face. An
// SVG then renders the same on every machine, whatever fonts are installed,
// and a font name the system lacks (Graphviz writes "Times,serif") is not an
// error. A parser panic on malformed input becomes an error too.
func (b *builder) parseSVG(r io.Reader) (c *canvas.Canvas, err error) {
	defer func() {
		if p := recover(); p != nil {
			c, err = nil, fmt.Errorf("unsupported SVG: %v", p)
		}
	}()
	t := b.t
	return canvas.ParseSVGWith(r, canvas.SVGOptions{Font: func(name string) *canvas.FontFamily {
		if monoFamily(name) {
			return t.Mono
		}
		return t.Text
	}})
}

func monoFamily(name string) bool {
	n := strings.ToLower(name)
	for _, m := range []string{"mono", "courier", "consol", "menlo", "monaco", "code"} {
		if strings.Contains(n, m) {
			return true
		}
	}
	return false
}
