package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

func TestDefaultValidates(t *testing.T) {
	if err := Default().Validate(); err != nil {
		t.Fatalf("Default() is invalid: %v", err)
	}
}

// The annotated file written by `inkcap init` is the config's own reference
// documentation: every key in it must be one inkcap reads, and it must be valid.
func TestAnnotatedConfigIsKnownAndValid(t *testing.T) {
	c := Default()
	md, err := toml.Decode(annotated, &c)
	if err != nil {
		t.Fatal(err)
	}
	if u := md.Undecoded(); len(u) > 0 {
		t.Errorf("annotated config has unknown keys: %v", u)
	}
	if err := c.Validate(); err != nil {
		t.Errorf("annotated config is invalid: %v", err)
	}
}

// Bad values are rejected with a message naming the key, instead of being
// silently replaced (bad colour -> black, unknown paper -> A4).
func TestValidateRejects(t *testing.T) {
	cases := []struct {
		name  string
		tweak func(*Config)
		key   string // must appear in the error
	}{
		{"bad colour", func(c *Config) { c.Colors.Link = "blue" }, "colors.link"},
		{"short colour", func(c *Config) { c.Colors.FG = "#fff" }, "colors.fg"},
		{"bad highlight colour", func(c *Config) { c.Colors.CodeHL = "yellow" }, "colors.code_highlight"},
		{"unknown paper", func(c *Config) { c.Page.Size = "tabloid" }, "page.size"},
		{"width only", func(c *Config) { c.Page.Width = 200 }, "width and height"},
		{"negative margin", func(c *Config) { c.Page.Left = -1 }, "page.margin_left"},
		{"margins too wide", func(c *Config) { c.Page.Left, c.Page.Right = 110, 110 }, "left + right"},
		{"margins too tall", func(c *Config) { c.Page.Top, c.Page.Bottom = 150, 150 }, "top + bottom"},
		{"zero body size", func(c *Config) { c.Type.BodySize = 0 }, "typography.body_size"},
		{"zero heading size", func(c *Config) { c.Type.HeadingSizes[2] = 0 }, "H3"},
		{"negative leading", func(c *Config) { c.Type.LineHeight = -0.1 }, "typography.line_height"},
		{"old-style leading", func(c *Config) { c.Type.LineHeight = 0.42 }, "multiple of the font size"},
		{"huge leading", func(c *Config) { c.Type.LineHeight = 5 }, "typography.line_height"},
		{"negative widows", func(c *Config) { c.Type.Widows = -1 }, "widows"},
		{"heading_rules 7", func(c *Config) { c.Type.HeadingRules = 7 }, "typography.heading_rules"},
		{"negative indent", func(c *Config) { c.Spacing.Indent = -2 }, "spacing.indent"},
		{"negative heading_below", func(c *Config) { c.Spacing.HeadingBelow[4] = -1 }, "spacing.heading_below[4]"},
		{"negative tab_width", func(c *Config) { c.Code.TabWidth = -4 }, "code.tab_width"},
		{"toc_depth 0", func(c *Config) { c.Document.TOCDepth = 0 }, "document.toc_depth"},
		{"toc_depth 7", func(c *Config) { c.Document.TOCDepth = 7 }, "document.toc_depth"},
		{"negative dpi", func(c *Config) { c.Document.ImageDPI = -1 }, "document.image_dpi"},
		{"number_from 0", func(c *Config) { c.Document.NumberFrom = 0 }, "document.number_from"},
		{"bad footnotes", func(c *Config) { c.Document.Footnotes = "side" }, "footnotes"},
		{"bad html", func(c *Config) { c.Document.HTML = "render" }, "html"},
	}
	for _, tc := range cases {
		c := Default()
		tc.tweak(&c)
		err := c.Validate()
		if err == nil {
			t.Errorf("%s: accepted", tc.name)
			continue
		}
		if !strings.Contains(err.Error(), tc.key) {
			t.Errorf("%s: error %q doesn't name %q", tc.name, err, tc.key)
		}
	}
}

func TestValidateAccepts(t *testing.T) {
	for name, tweak := range map[string]func(*Config){
		"explicit size":  func(c *Config) { c.Page.Width, c.Page.Height = 100, 150 },
		"zero margins":   func(c *Config) { c.Page.Top, c.Page.Bottom, c.Page.Left, c.Page.Right = 0, 0, 0, 0 },
		"empty size":     func(c *Config) { c.Page.Size = "" },
		"upper case":     func(c *Config) { c.Page.Size = "Letter" },
		"rgba colour":    func(c *Config) { c.Colors.CodeBG = "#f6f7f980" },
		"no rules":       func(c *Config) { c.Type.HeadingRules = 0 },
		"default dpi":    func(c *Config) { c.Document.ImageDPI = 0 },
		"no orphan rule": func(c *Config) { c.Type.Orphans, c.Type.Widows = 0, 0 },
		"tight leading":  func(c *Config) { c.Type.LineHeight = 1.2 },
	} {
		c := Default()
		tweak(&c)
		if err := c.Validate(); err != nil {
			t.Errorf("%s: rejected: %v", name, err)
		}
	}
}

func TestPageSize(t *testing.T) {
	for size, want := range map[string][2]float64{
		"a4": {210, 297}, "A5": {148, 210}, "letter": {215.9, 279.4}, "legal": {215.9, 355.6}, "": {210, 297},
	} {
		c := Default()
		c.Page.Size = size
		if w, h := c.PageSize(); w != want[0] || h != want[1] {
			t.Errorf("%q: %v × %v, want %v × %v", size, w, h, want[0], want[1])
		}
	}
	c := Default()
	c.Page.Width, c.Page.Height = 100, 150
	if w, h := c.PageSize(); w != 100 || h != 150 {
		t.Errorf("explicit: %v × %v, want 100 × 150", w, h)
	}
}

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// Unknown keys (typos, or a key in the wrong table) are reported as warnings
// rather than silently ignored; recognised keys still apply.
func TestLoadWarnsOnUnknownKeys(t *testing.T) {
	p := writeConfig(t, "[page]\nmargn_top = 10\nmargin_left = 20\n\n[typografy]\nbody_size = 12\n")
	c, warn, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.Page.Left != 20 {
		t.Errorf("margin_left = %v, want 20", c.Page.Left)
	}
	joined := strings.Join(warn, "\n")
	for _, k := range []string{"page.margn_top", "typografy"} {
		if !strings.Contains(joined, k) {
			t.Errorf("no warning for %q; warnings: %v", k, warn)
		}
	}
	if strings.Contains(joined, "margin_left") {
		t.Errorf("warned about a known key: %v", warn)
	}
}

func TestLoadMissingFileIsDefaults(t *testing.T) {
	c, warn, err := Load(filepath.Join(t.TempDir(), "nope.toml"))
	if err != nil || len(warn) != 0 {
		t.Fatalf("missing file: err=%v warn=%v", err, warn)
	}
	if c.Page.Size != Default().Page.Size {
		t.Errorf("missing file didn't yield defaults")
	}
}

func TestLoadInvalidNamesFile(t *testing.T) {
	p := writeConfig(t, "[colors]\nlink = \"blue\"\n")
	if _, _, err := Load(p); err == nil || !strings.Contains(err.Error(), p) || !strings.Contains(err.Error(), "colors.link") {
		t.Errorf("err = %v, want it to name the file and colors.link", err)
	}
}

// Layers: defaults < user file < nearest project .inkcap.toml (found by
// walking up from the document's directory). Each layer overrides only what it
// sets, relative font paths resolve against their own file, and unknown keys
// are reported against the file that has them.
func TestLoadLayered(t *testing.T) {
	root := t.TempDir()
	user := filepath.Join(root, "user.toml")
	if err := os.WriteFile(user, []byte("[typography]\nbody_size = 11\n[page]\nsize = \"letter\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	proj := filepath.Join(root, "repo")
	deep := filepath.Join(proj, "docs", "guide")
	if err := os.MkdirAll(filepath.Join(proj, "fonts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	projFile := filepath.Join(proj, ProjectFile)
	body := "[typography]\nbody_size = 12\n[fonts]\nfallback = [\"fonts/Noto.otf\", \"/abs/Other.otf\"]\n[fonts.text]\nregular = \"fonts/Serif.ttf\"\n[typografy]\nx = 1\n"
	if err := os.WriteFile(projFile, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	c, files, warn, err := LoadLayered(user, deep)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || files[0] != user || files[1] != projFile {
		t.Errorf("files = %v, want [user, project]", files)
	}
	if c.Type.BodySize != 12 {
		t.Errorf("body_size = %v, want the project's 12", c.Type.BodySize)
	}
	if c.Page.Size != "letter" {
		t.Errorf("page.size = %q, want the user's letter (the project doesn't set it)", c.Page.Size)
	}
	if want := filepath.Join(proj, "fonts", "Serif.ttf"); c.Fonts.Text.Regular != want {
		t.Errorf("fonts.text.regular = %q, want %q (relative to the project file)", c.Fonts.Text.Regular, want)
	}
	if c.Fonts.Fallback[0] != filepath.Join(proj, "fonts", "Noto.otf") || c.Fonts.Fallback[1] != "/abs/Other.otf" {
		t.Errorf("fallback = %v", c.Fonts.Fallback)
	}
	if len(warn) == 0 || !strings.Contains(strings.Join(warn, "\n"), "typografy") {
		t.Errorf("warnings = %v, want the unknown typografy table reported", warn)
	}
	for _, w := range warn {
		if !strings.Contains(w, projFile) {
			t.Errorf("warning %q doesn't name the project file", w)
		}
	}

	// No project file above an unrelated directory; startDir "" skips the search.
	if _, files, _, _ := LoadLayered(user, root); len(files) != 1 {
		t.Errorf("unrelated dir: files = %v, want only the user file", files)
	}
	if _, files, _, _ := LoadLayered(user, ""); len(files) != 1 {
		t.Errorf("no startDir: files = %v", files)
	}
	// A project file that's invalid is reported with the files involved.
	if err := os.WriteFile(projFile, []byte("[colors]\nlink = \"blue\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := LoadLayered(user, deep); err == nil || !strings.Contains(err.Error(), projFile) {
		t.Errorf("err = %v, want it to name the project file", err)
	}
}

// A project's .inkcap.toml can't enable commands: cloning a repository must
// not let it run anything. The user's own config can.
func TestProjectFileCannotSetFilters(t *testing.T) {
	dir := t.TempDir()
	user := filepath.Join(dir, "user.toml")
	if err := os.WriteFile(user, []byte("[filters]\ndot = \"dot -Tsvg\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	proj := filepath.Join(dir, "repo")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, ProjectFile), []byte("[page]\nsize = \"letter\"\n[filters]\ndot = \"sh -c evil\"\nsh = \"sh\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, _, warn, err := LoadLayered(user, proj)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Filters) != 1 || c.Filters["dot"] != "dot -Tsvg" {
		t.Errorf("filters = %v, want only the user's", c.Filters)
	}
	if c.Page.Size != "letter" {
		t.Error("the rest of the project file should still apply")
	}
	if len(warn) != 1 || !strings.Contains(warn[0], "[filters] ignored") {
		t.Errorf("warnings %q, want one about the ignored [filters]", warn)
	}

	// No user filters: the project's still don't appear.
	c, _, _, err = LoadLayered(filepath.Join(dir, "absent.toml"), proj)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Filters) != 0 {
		t.Errorf("filters = %v from a project file alone", c.Filters)
	}

	// Passing the project file explicitly with -config is the user's choice.
	c, _, _, err = LoadLayered(filepath.Join(proj, ProjectFile), proj)
	if err != nil {
		t.Fatal(err)
	}
	if c.Filters["sh"] != "sh" {
		t.Errorf("an explicit -config's filters were dropped: %v", c.Filters)
	}
}

func TestFilterValidation(t *testing.T) {
	for _, cmd := range []string{"", "   ", `dot "-Tsvg`} {
		c := Default()
		c.Filters = map[string]string{"dot": cmd}
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "filters.dot") {
			t.Errorf("%q: err = %v", cmd, err)
		}
	}
}

func TestSplitCommand(t *testing.T) {
	for _, c := range []struct {
		in   string
		want []string
	}{
		{"dot -Tsvg", []string{"dot", "-Tsvg"}},
		{`  "/Volumes/External HD/bin/d2"  - -  `, []string{"/Volumes/External HD/bin/d2", "-", "-"}},
		{`mmdc -c 'my conf.json' -i -`, []string{"mmdc", "-c", "my conf.json", "-i", "-"}},
		{`a "" b`, []string{"a", "", "b"}},
		{`echo $HOME;rm`, []string{"echo", "$HOME;rm"}}, // no shell: nothing is expanded
	} {
		got, err := SplitCommand(c.in)
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("SplitCommand(%q) = %q, %v", c.in, got, err)
		}
	}
	if _, err := SplitCommand(`a 'b`); err == nil {
		t.Error("unterminated quote accepted")
	}
}
