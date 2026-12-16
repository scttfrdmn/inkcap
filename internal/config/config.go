// Package config loads ~/.inkcap/config.toml and folds it into a Theme.
//
// Every knob has a default; the file is entirely optional. `inkcap init`
// writes an annotated copy of the defaults so the file doubles as the
// reference documentation for itself.
package config

import (
	"fmt"
	"image/color"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
)

// Dir is the application's dot directory.
const Dir = ".inkcap"

type Config struct {
	Page     Page       `toml:"page"`
	Fonts    Fonts      `toml:"fonts"`
	Type     Typography `toml:"typography"`
	Spacing  Spacing    `toml:"spacing"`
	Colors   Colors     `toml:"colors"`
	Code     Code       `toml:"code"`
	Document Document   `toml:"document"`

	// Filters maps a fence language to a command that turns the block's
	// source (stdin) into SVG (stdout), e.g. dot = "dot -Tsvg". Running
	// commands is opt-in: a project's .inkcap.toml may not set this, only the
	// user config or an explicit -config.
	Filters map[string]string `toml:"filters"`
}

type Page struct {
	Size   string  `toml:"size"`   // a4 | letter | legal | a5, or "" with explicit width/height
	Width  float64 `toml:"width"`  // mm, overrides size
	Height float64 `toml:"height"` // mm, overrides size
	Top    float64 `toml:"margin_top"`
	Bottom float64 `toml:"margin_bottom"`
	Left   float64 `toml:"margin_left"`
	Right  float64 `toml:"margin_right"`
}

// Face lists the four files of a family. Empty fields fall back to the
// embedded IBM Plex faces.
type Face struct {
	Regular    string `toml:"regular"`
	Bold       string `toml:"bold"`
	Italic     string `toml:"italic"`
	BoldItalic string `toml:"bold_italic"`
}

type Fonts struct {
	Text Face `toml:"text"`
	Mono Face `toml:"mono"`
	// Fallback lists font files consulted, in order, for any glyph the primary
	// text/mono face lacks. Empty by default: inkcap embeds only Latin faces,
	// so point this at e.g. a CJK or symbol font to cover those ranges.
	Fallback []string `toml:"fallback"`
}

type Typography struct {
	BodySize     float64    `toml:"body_size"`     // points
	CodeSize     float64    `toml:"code_size"`     // points
	SmallSize    float64    `toml:"small_size"`    // points
	HeadingSizes [6]float64 `toml:"heading_sizes"` // points, H1..H6
	LineHeight   float64    `toml:"line_height"`   // line pitch as a multiple of the font size, like CSS: 1.5
	Justify      bool       `toml:"justify"`
	Orphans      int        `toml:"orphans"`
	Widows       int        `toml:"widows"`
	HeadingRules int        `toml:"heading_rules"`     // hairline under H1..Hn; 0 = none
	SmartPunct   bool       `toml:"smart_punctuation"` // "quotes" -> curly, -- and --- -> dashes, ... -> ellipsis
}

type Spacing struct {
	Paragraph    float64    `toml:"paragraph"` // mm
	Block        float64    `toml:"block"`
	Indent       float64    `toml:"indent"`
	CodePadding  float64    `toml:"code_padding"`
	HeadingAbove [6]float64 `toml:"heading_above"`
	HeadingBelow [6]float64 `toml:"heading_below"`
}

type Colors struct {
	FG          string `toml:"fg"`
	Muted       string `toml:"muted"`
	Link        string `toml:"link"`
	Rule        string `toml:"rule"`
	CodeBG      string `toml:"code_bg"`
	CodeHL      string `toml:"code_highlight"` // lines marked {2,4-6} in a fence
	QuoteBar    string `toml:"quote_bar"`
	TableHeadBG string `toml:"table_head_bg"`
	TableRule   string `toml:"table_rule"`
	// GitHub alert colours: > [!NOTE], [!TIP], [!IMPORTANT], [!WARNING], [!CAUTION]
	Note      string `toml:"note"`
	Tip       string `toml:"tip"`
	Important string `toml:"important"`
	Warning   string `toml:"warning"`
	Caution   string `toml:"caution"`
}

type Code struct {
	Style       string `toml:"style"` // any chroma style name
	LineNumbers bool   `toml:"line_numbers"`
	TabWidth    int    `toml:"tab_width"`
}

type Document struct {
	TOC           bool    `toml:"toc"`
	TOCDepth      int     `toml:"toc_depth"`
	TOCTitle      string  `toml:"toc_title"`
	Footnotes     string  `toml:"footnotes"` // page | end | none
	PageNumbers   bool    `toml:"page_numbers"`
	PageTotal     bool    `toml:"page_total"` // render "3 / 12"
	RunningHeader bool    `toml:"running_header"`
	H1NewPage     bool    `toml:"h1_new_page"`     // start each H1 after the first on a new page
	NumberSects   bool    `toml:"number_sections"` // prefix headings with 1, 1.1, 1.1.1 ...
	NumberFrom    int     `toml:"number_from"`     // first numbered level; 2 leaves the H1 title unnumbered
	TitlePage     bool    `toml:"title_page"`      // a cover page from front matter (title, subtitle, author, date, logo)
	Math          bool    `toml:"math"`            // $...$, $$...$$ and ```math as typeset formulas
	HTML          string  `toml:"html"`            // strip | drop
	ImageDPI      float64 `toml:"image_dpi"`       // nominal resolution for figures; higher = smaller on the page
}

// Default is the built-in configuration. Everything else is a delta on this.
func Default() Config {
	return Config{
		Page: Page{
			Size: "a4",
			Top:  25, Bottom: 22, Left: 28, Right: 28,
		},
		Type: Typography{
			BodySize: 10.5, CodeSize: 9, SmallSize: 8.5,
			HeadingSizes: [6]float64{20, 15.5, 13, 11.5, 10.5, 10},
			LineHeight:   1.5,
			Justify:      true,
			Orphans:      2,
			Widows:       2,
			HeadingRules: 2,
		},
		Spacing: Spacing{
			Paragraph: 2.5, Block: 2.8, Indent: 7.0, CodePadding: 2.5,
			HeadingAbove: [6]float64{0, 5.6, 4.6, 3.9, 3.2, 3.2},
			HeadingBelow: [6]float64{2.8, 2.1, 1.8, 1.4, 1.1, 1.1},
		},
		Colors: Colors{
			FG: "#1a1a1e", Muted: "#6b6f76", Link: "#1a549e", Rule: "#d8dbe0",
			CodeBG: "#f6f7f9", CodeHL: "#fff3c4", QuoteBar: "#c7ccd4",
			TableHeadBG: "#f2f4f7", TableRule: "#c9ced6",
			Note: "#0969da", Tip: "#1a7f37", Important: "#8250df", Warning: "#9a6700", Caution: "#cf222e",
		},
		Code: Code{Style: "github", TabWidth: 4},
		Document: Document{
			TOCDepth: 3, TOCTitle: "Contents",
			Footnotes: "page", PageNumbers: true, RunningHeader: true, NumberFrom: 1, Math: true,
			HTML: "strip", ImageDPI: 150,
		},
	}
}

// Path returns the config file location: $INKCAP_CONFIG, else ~/.inkcap/config.toml.
func Path() string {
	if p := os.Getenv("INKCAP_CONFIG"); p != "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, Dir, "config.toml")
}

// ProjectFile is the per-project config file name, found by walking up from
// the document's directory.
const ProjectFile = ".inkcap.toml"

// Load reads path (or the default location) over the built-in defaults. A
// missing file is not an error. The returned warnings name keys in the file
// that inkcap doesn't recognise (usually typos), which would otherwise be
// silently ignored. It does not look for a project file; see LoadLayered.
func Load(path string) (Config, []string, error) {
	c, _, warn, err := LoadLayered(path, "")
	return c, warn, err
}

// LoadLayered builds the configuration in layers, each overriding only the
// keys it sets: the built-in defaults, then the user file (userPath, else
// $INKCAP_CONFIG, else ~/.inkcap/config.toml), then the nearest ProjectFile
// found by walking up from startDir (skipped when startDir is ""). Command-line
// flags are applied by the caller on top. It returns the config, the files
// that were read (in order), and warnings for unknown keys. Missing files are
// not errors; the result is validated once all layers are applied.
//
// Relative font paths in a file are resolved against that file's directory,
// so a project config can point at fonts kept in the repository.
func LoadLayered(userPath, startDir string) (Config, []string, []string, error) {
	c := Default()
	var files, warn []string
	if userPath == "" {
		userPath = Path()
	}
	layers := []string{userPath}
	if startDir != "" {
		if p := FindProject(startDir); p != "" && !sameFile(p, userPath) {
			layers = append(layers, p)
		}
	}
	for i, path := range layers {
		if path == "" {
			continue
		}
		used, w, err := decodeLayer(path, &c, i > 0)
		if err != nil {
			return c, files, warn, err
		}
		if used {
			files = append(files, path)
			warn = append(warn, w...)
		}
	}
	if err := c.Validate(); err != nil {
		if len(files) > 0 {
			return c, files, warn, fmt.Errorf("%s: %w", strings.Join(files, ", "), err)
		}
		return c, files, warn, err
	}
	return c, files, warn, nil
}

// FindProject returns the nearest ProjectFile in dir or one of its parents,
// or "" if there is none.
func FindProject(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	for {
		p := filepath.Join(abs, ProjectFile)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p
		}
		parent := filepath.Dir(abs)
		if parent == abs {
			return ""
		}
		abs = parent
	}
}

// decodeLayer decodes one config file over c. It reports whether the file
// existed, and warnings for keys inkcap doesn't recognise. A project file
// (one found in the document's tree, not chosen by the user) may not set
// [filters]: cloning a repository must not let it run commands.
func decodeLayer(path string, c *Config, project bool) (bool, []string, error) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return false, nil, nil
	}
	if err != nil {
		return false, nil, err
	}
	prev := maps.Clone(c.Filters)
	md, err := toml.Decode(string(b), c)
	if err != nil {
		return true, nil, fmt.Errorf("%s: %w", path, err)
	}
	var warn []string
	for _, k := range md.Undecoded() {
		warn = append(warn, fmt.Sprintf("%s: unknown config key %q", path, k.String()))
	}
	if project && md.IsDefined("filters") {
		c.Filters = prev
		warn = append(warn, fmt.Sprintf("%s: [filters] ignored: a project file can't enable commands; "+
			"put them in your own config or pass -config", path))
	}
	// Resolve the font paths this file set against its own directory.
	dir := filepath.Dir(path)
	rel := func(p string) string {
		if p == "" || filepath.IsAbs(p) || strings.HasPrefix(p, "~") {
			return p
		}
		return filepath.Join(dir, p)
	}
	for _, f := range []struct {
		table string
		face  *Face
	}{{"text", &c.Fonts.Text}, {"mono", &c.Fonts.Mono}} {
		for key, field := range map[string]*string{
			"regular": &f.face.Regular, "bold": &f.face.Bold,
			"italic": &f.face.Italic, "bold_italic": &f.face.BoldItalic,
		} {
			if md.IsDefined("fonts", f.table, key) {
				*field = rel(*field)
			}
		}
	}
	if md.IsDefined("fonts", "fallback") {
		for i, p := range c.Fonts.Fallback {
			c.Fonts.Fallback[i] = rel(p)
		}
	}
	return true, warn, nil
}

// sameFile reports whether a and b are the same existing file.
func sameFile(a, b string) bool {
	fa, err1 := os.Stat(a)
	fb, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(fa, fb)
}

// numField pairs a config key with its numeric value, for range checks.
type numField struct {
	key string
	v   float64
}

// paperSizes maps the named page sizes to width × height in mm.
var paperSizes = map[string][2]float64{
	"a4":     {210, 297},
	"a5":     {148, 210},
	"letter": {215.9, 279.4},
	"legal":  {215.9, 355.6},
}

// Validate rejects values that would otherwise be silently replaced or would
// produce a broken layout. Every message names the offending key.
func (c Config) Validate() error {
	switch c.Document.Footnotes {
	case "page", "end", "none", "":
	default:
		return fmt.Errorf("footnotes: want page|end|none, got %q", c.Document.Footnotes)
	}
	switch c.Document.HTML {
	case "strip", "drop", "":
	default:
		return fmt.Errorf("html: want strip|drop, got %q", c.Document.HTML)
	}

	// Page geometry.
	if (c.Page.Width > 0) != (c.Page.Height > 0) || c.Page.Width < 0 || c.Page.Height < 0 {
		return fmt.Errorf("page: width and height must both be set (> 0) or both left unset, got %v × %v", c.Page.Width, c.Page.Height)
	}
	if c.Page.Width == 0 {
		if _, ok := paperSizes[strings.ToLower(c.Page.Size)]; !ok && c.Page.Size != "" {
			return fmt.Errorf("page.size: want a4|a5|letter|legal, got %q", c.Page.Size)
		}
	}
	for _, m := range []numField{
		{"margin_top", c.Page.Top}, {"margin_bottom", c.Page.Bottom},
		{"margin_left", c.Page.Left}, {"margin_right", c.Page.Right},
	} {
		if m.v < 0 {
			return fmt.Errorf("page.%s: must be >= 0, got %v", m.key, m.v)
		}
	}
	w, h := c.PageSize()
	if c.Page.Left+c.Page.Right >= w {
		return fmt.Errorf("page: left + right margins (%v mm) leave no room on a %v mm wide page", c.Page.Left+c.Page.Right, w)
	}
	if c.Page.Top+c.Page.Bottom >= h {
		return fmt.Errorf("page: top + bottom margins (%v mm) leave no room on a %v mm tall page", c.Page.Top+c.Page.Bottom, h)
	}

	// Typography.
	for _, s := range []numField{
		{"body_size", c.Type.BodySize}, {"code_size", c.Type.CodeSize}, {"small_size", c.Type.SmallSize},
	} {
		if s.v <= 0 {
			return fmt.Errorf("typography.%s: must be > 0, got %v", s.key, s.v)
		}
	}
	for i, v := range c.Type.HeadingSizes {
		if v <= 0 {
			return fmt.Errorf("typography.heading_sizes[%d] (H%d): must be > 0, got %v", i, i+1, v)
		}
	}
	if lh := c.Type.LineHeight; lh < 1 || lh > 4 {
		hint := ""
		if lh >= 0 && lh < 1 {
			// Before v0.6.0 this key was extra leading over the font's
			// natural spacing (default 0.42, which set lines 2.04x apart).
			hint = "; it is now a multiple of the font size like CSS line-height (default 1.5). The old meaning (extra leading, e.g. 0.42) no longer applies"
		}
		return fmt.Errorf("typography.line_height: want 1..4, got %v%s", lh, hint)
	}
	if c.Type.Orphans < 0 || c.Type.Widows < 0 {
		return fmt.Errorf("typography: orphans and widows must be >= 0, got %d and %d", c.Type.Orphans, c.Type.Widows)
	}
	if c.Type.HeadingRules < 0 || c.Type.HeadingRules > 6 {
		return fmt.Errorf("typography.heading_rules: want 0..6, got %d", c.Type.HeadingRules)
	}

	// Spacing.
	sp := []numField{
		{"paragraph", c.Spacing.Paragraph}, {"block", c.Spacing.Block},
		{"indent", c.Spacing.Indent}, {"code_padding", c.Spacing.CodePadding},
	}
	for i := range c.Spacing.HeadingAbove {
		sp = append(sp,
			numField{fmt.Sprintf("heading_above[%d]", i), c.Spacing.HeadingAbove[i]},
			numField{fmt.Sprintf("heading_below[%d]", i), c.Spacing.HeadingBelow[i]})
	}
	for _, s := range sp {
		if s.v < 0 {
			return fmt.Errorf("spacing.%s: must be >= 0, got %v", s.key, s.v)
		}
	}

	// Colours.
	for _, col := range []struct{ key, v string }{
		{"fg", c.Colors.FG}, {"muted", c.Colors.Muted}, {"link", c.Colors.Link},
		{"rule", c.Colors.Rule}, {"code_bg", c.Colors.CodeBG},
		{"code_highlight", c.Colors.CodeHL}, {"quote_bar", c.Colors.QuoteBar},
		{"table_head_bg", c.Colors.TableHeadBG}, {"table_rule", c.Colors.TableRule},
		{"note", c.Colors.Note}, {"tip", c.Colors.Tip}, {"important", c.Colors.Important},
		{"warning", c.Colors.Warning}, {"caution", c.Colors.Caution},
	} {
		if _, err := Hex(col.v); err != nil {
			return fmt.Errorf("colors.%s: want #rrggbb or #rrggbbaa, got %q", col.key, col.v)
		}
	}

	for _, lang := range slices.Sorted(maps.Keys(c.Filters)) {
		if words, err := SplitCommand(c.Filters[lang]); err != nil || len(words) == 0 {
			return fmt.Errorf("filters.%s: want a command such as \"dot -Tsvg\", got %q", lang, c.Filters[lang])
		}
	}

	// Code and document.
	if c.Code.TabWidth < 0 {
		return fmt.Errorf("code.tab_width: must be >= 0, got %d", c.Code.TabWidth)
	}
	if c.Document.TOCDepth < 1 || c.Document.TOCDepth > 6 {
		return fmt.Errorf("document.toc_depth: want 1..6, got %d", c.Document.TOCDepth)
	}
	if c.Document.NumberFrom < 1 || c.Document.NumberFrom > 6 {
		return fmt.Errorf("document.number_from: want 1..6, got %d", c.Document.NumberFrom)
	}
	if c.Document.ImageDPI < 0 {
		return fmt.Errorf("document.image_dpi: must be >= 0 (0 = default 150), got %v", c.Document.ImageDPI)
	}
	return nil
}

// PageSize resolves the named paper size, or the explicit override. An empty
// size means A4; Validate rejects unknown names.
func (c Config) PageSize() (w, h float64) {
	if c.Page.Width > 0 && c.Page.Height > 0 {
		return c.Page.Width, c.Page.Height
	}
	if s, ok := paperSizes[strings.ToLower(c.Page.Size)]; ok {
		return s[0], s[1]
	}
	return 210, 297
}

// Hex parses "#rrggbb" (or "#rrggbbaa").
func Hex(s string) (color.RGBA, error) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(s) != 6 && len(s) != 8 {
		return color.RGBA{}, fmt.Errorf("bad colour %q", s)
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return color.RGBA{}, fmt.Errorf("bad colour %q: %w", s, err)
	}
	if len(s) == 6 {
		return color.RGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 0xff}, nil
	}
	return color.RGBA{uint8(v >> 24), uint8(v >> 16), uint8(v >> 8), uint8(v)}, nil
}

// Init writes an annotated default config, refusing to clobber an existing one.
func Init(force bool) (string, error) {
	p := Path()
	if p == "" {
		return "", fmt.Errorf("cannot locate home directory")
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", err
	}
	if _, err := os.Stat(p); err == nil && !force {
		return p, fmt.Errorf("%s already exists (use -force to overwrite)", p)
	}
	return p, os.WriteFile(p, []byte(annotated), 0o644)
}

const annotated = `# inkcap — markdown to typeset PDF
#
# Every value below is the built-in default; delete anything you don't want to
# override. Font sizes are in points. Every other length is in millimetres.

[page]
size          = "a4"    # a4 | letter | legal | a5
# width       = 210     # explicit mm, overrides size
# height      = 297
margin_top    = 25
margin_bottom = 22
margin_left   = 28
margin_right  = 28

[typography]
body_size     = 10.5
code_size     = 9
small_size    = 8.5
heading_sizes = [20, 15.5, 13, 11.5, 10.5, 10]   # H1..H6
line_height   = 1.5     # line spacing as a multiple of the font size, like CSS
justify       = true
orphans       = 2       # min lines left at the foot of a page
widows        = 2       # min lines carried to the next page
heading_rules = 2       # hairline under H1..Hn; 0 for none
smart_punctuation = false  # curly quotes, -- en dash, --- em dash, ... ellipsis (prose only)

[spacing]
paragraph      = 2.5
block          = 2.8    # around code, tables, rules, figures
indent         = 7.0    # per level of list / blockquote nesting
code_padding   = 2.5
heading_above  = [0, 5.6, 4.6, 3.9, 3.2, 3.2]
heading_below  = [2.8, 2.1, 1.8, 1.4, 1.1, 1.1]

[colors]
fg             = "#1a1a1e"
muted          = "#6b6f76"
link           = "#1a549e"
rule           = "#d8dbe0"
code_bg        = "#f6f7f9"
code_highlight = "#fff3c4" # lines marked {2,4-6} in a code fence
quote_bar      = "#c7ccd4"
table_head_bg  = "#f2f4f7"
table_rule     = "#c9ced6"
# GitHub alerts (> [!NOTE] etc.): bar and label colour
note           = "#0969da"
tip            = "#1a7f37"
important      = "#8250df"
warning        = "#9a6700"
caution        = "#cf222e"

[code]
style        = "github"   # any chroma style: monokai, dracula, nord, tango, ...
line_numbers = false      # a fence's showLineNumbers turns them on for one block
tab_width    = 4

[document]
toc            = false
toc_depth      = 3
toc_title      = "Contents"
footnotes      = "page"   # page | end | none
page_numbers   = true
page_total     = false    # render "3 / 12" instead of "3"
running_header = true
h1_new_page    = false    # start each top-level heading (after the first) on a new page
number_sections = false   # prefix headings with 1, 1.1, 1.1.1 ...
number_from    = 1        # first numbered heading level; 2 leaves an H1 title unnumbered
title_page     = false    # cover page from front matter: title, subtitle, author, date, logo
math           = true     # $x^2$, $$...$$ and fenced math blocks as typeset formulas
html           = "strip"  # strip: keep the text, drop the tags. drop: discard.
image_dpi      = 150      # nominal image resolution; raise to shrink figures

# Fonts default to the embedded IBM Plex Serif / Mono. Point these at .ttf or
# .otf files to override; any face you leave blank falls back to the embedded one.
# [fonts.text]
# regular     = "/usr/share/fonts/.../Charter-Regular.ttf"
# bold        = "/usr/share/fonts/.../Charter-Bold.ttf"
# italic      = "/usr/share/fonts/.../Charter-Italic.ttf"
# bold_italic = "/usr/share/fonts/.../Charter-BoldItalic.ttf"
#
# [fonts.mono]
# regular = "/usr/share/fonts/.../JetBrainsMono-Regular.ttf"
# bold    = "/usr/share/fonts/.../JetBrainsMono-Bold.ttf"
# italic  = "/usr/share/fonts/.../JetBrainsMono-Italic.ttf"

# Fallback fonts, consulted in order for any glyph the primary faces lack.
# The embedded faces cover Latin only; add a CJK or symbol font here to widen
# coverage. A glyph missing from every fallback is reported once on stderr.
# [fonts]
# fallback = ["/usr/share/fonts/.../NotoSansCJK-Regular.otf"]

# Diagram filters: a fenced block in one of these languages is piped to the
# command (no shell), which must print SVG; the SVG is drawn as a figure.
# Only this file or -config may set them, never a project's .inkcap.toml.
# [filters]
# dot = "dot -Tsvg"
# d2  = "d2 - -"
`

// SplitCommand splits a filter command into words, as a shell would for
// plain words and quotes, but with no expansion of any kind: "a 'b c' \"d\""
// is [a, b c, d]. An unterminated quote is an error.
func SplitCommand(s string) ([]string, error) {
	var words []string
	var cur strings.Builder
	var quote rune
	inWord := false
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote, inWord = r, true
		case r == ' ' || r == '\t' || r == '\n':
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
		default:
			cur.WriteRune(r)
			inWord = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("unterminated %c in %q", quote, s)
	}
	if inWord {
		words = append(words, cur.String())
	}
	return words, nil
}
