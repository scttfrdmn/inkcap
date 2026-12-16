package pdfdoc

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/scttfrdmn/inkcap/internal/config"
)

// TestHelperFilter is not a test: it is the fake diagram tool the filter
// tests run, re-entering this test binary (the os/exec helper-process
// pattern), so the tests need no Graphviz or D2.
func TestHelperFilter(t *testing.T) {
	mode := os.Getenv("INKCAP_HELPER_FILTER")
	if mode == "" {
		return
	}
	src, _ := io.ReadAll(os.Stdin)
	if f := os.Getenv("INKCAP_HELPER_STDIN"); f != "" {
		os.WriteFile(f, src, 0o644)
	}
	if f := os.Getenv("INKCAP_HELPER_COUNT"); f != "" {
		fh, _ := os.OpenFile(f, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		fmt.Fprintln(fh, "ran")
		fh.Close()
	}
	switch mode {
	case "svg":
		// Text in a font no machine has: it must render in the document's font.
		fmt.Printf(`<svg xmlns="http://www.w3.org/2000/svg" width="40mm" height="10mm" viewBox="0 0 40 10">`+
			`<rect width="10" height="10"/><text x="12" y="8" font-family="Nope Sans,sans-Serif">%d bytes</text></svg>`, len(src))
	case "fail":
		fmt.Fprintln(os.Stderr, "syntax error on line 1")
		os.Exit(3)
	case "junk":
		fmt.Print("this is not SVG")
	case "sleep":
		time.Sleep(20 * time.Second)
	}
	os.Exit(0)
}

// filterTheme points [filters] diag at the helper in the given mode, with a
// private cache directory and an invocation counter.
func filterTheme(t *testing.T, mode string) (th *Theme, count func() int) {
	t.Helper()
	dir := t.TempDir()
	cache := filepath.Join(dir, "cache")
	prev := filterCacheDir
	filterCacheDir = func() string { return cache }
	t.Cleanup(func() { filterCacheDir = prev })
	counter := filepath.Join(dir, "count")
	t.Setenv("INKCAP_HELPER_FILTER", mode)
	t.Setenv("INKCAP_HELPER_COUNT", counter)
	t.Setenv("INKCAP_HELPER_STDIN", filepath.Join(dir, "stdin"))
	// Quoted: the test binary's path may contain spaces.
	cmd := `"` + os.Args[0] + `" -test.run=^TestHelperFilter$`
	th = theme(t, func(c *config.Config) { c.Filters = map[string]string{"diag": cmd} })
	return th, func() int {
		b, _ := os.ReadFile(counter)
		return strings.Count(string(b), "ran")
	}
}

func onlyImage(d *Doc) *Image {
	for _, it := range d.Items {
		if im, ok := it.B.(*Image); ok {
			return im
		}
	}
	return nil
}

func TestFilterDrawsFigure(t *testing.T) {
	th, count := filterTheme(t, "svg")
	d := parse(t, "```diag title=\"Figure 1\"\nA -> B\n```\n", th)
	im := onlyImage(d)
	if im == nil || im.SVG == nil {
		t.Fatalf("no vector figure; items %#v, warnings %q", d.Items, d.Warn)
	}
	if plainText(im.Caption) != "Figure 1" {
		t.Errorf("caption %q, want the fence title", plainText(im.Caption))
	}
	if len(d.Items) != 1 || len(d.Warn) > 0 || count() != 1 {
		t.Errorf("items %d, warnings %q, runs %d", len(d.Items), d.Warn, count())
	}
	if got, _ := os.ReadFile(os.Getenv("INKCAP_HELPER_STDIN")); string(got) != "A -> B\n" {
		t.Errorf("the tool read %q on stdin, want the block source", got)
	}
	// Languages without a filter are still code.
	if d := parse(t, "```dot\nA -> B\n```\n", th); onlyImage(d) != nil {
		t.Error("a language with no filter became a figure")
	}
}

// Output is cached by command and source: the same diagram doesn't run the
// tool again, a changed one does.
func TestFilterCache(t *testing.T) {
	th, count := filterTheme(t, "svg")
	src := "```diag\nA -> B\n```\n"
	parse(t, src, th)
	parse(t, src, th)
	if n := count(); n != 1 {
		t.Errorf("tool ran %d times for one diagram rendered twice", n)
	}
	if im := onlyImage(parse(t, src, th)); im == nil {
		t.Error("a cache hit produced no figure")
	}
	parse(t, "```diag\nA -> C\n```\n", th)
	if n := count(); n != 2 {
		t.Errorf("tool ran %d times after the source changed, want 2", n)
	}
}

// A failing tool shows the source as code and warns once per language.
func TestFilterFailureFallsBack(t *testing.T) {
	for _, c := range []struct{ mode, want string }{
		{"fail", "syntax error on line 1"},
		{"junk", "not usable SVG"},
	} {
		th, _ := filterTheme(t, c.mode)
		d := parse(t, "```diag\nA -> B\n```\n\n```diag\nC -> D\n```\n", th)
		var codes []string
		for _, it := range d.Items {
			if cb, ok := it.B.(*Code); ok {
				codes = append(codes, plainText(cb.Lines[0]))
			}
		}
		if len(codes) != 2 || codes[0] != "A -> B" || onlyImage(d) != nil {
			t.Errorf("%s: code blocks %q, want both sources", c.mode, codes)
		}
		if len(d.Warn) != 1 || !strings.Contains(d.Warn[0], c.want) {
			t.Errorf("%s: warnings %q, want one containing %q", c.mode, d.Warn, c.want)
		}
	}
}

func TestFilterMissingTool(t *testing.T) {
	th := theme(t, func(c *config.Config) {
		c.Filters = map[string]string{"diag": "inkcap-no-such-tool-anywhere -x"}
	})
	d := parse(t, "```diag\nA\n```\n", th)
	if onlyImage(d) != nil || len(d.Warn) != 1 || !strings.Contains(d.Warn[0], "inkcap-no-such-tool-anywhere") {
		t.Errorf("warnings %q", d.Warn)
	}
}

func TestFilterTimeout(t *testing.T) {
	th, _ := filterTheme(t, "sleep")
	prev := filterTimeout
	filterTimeout = 300 * time.Millisecond
	t.Cleanup(func() { filterTimeout = prev })
	start := time.Now()
	d := parse(t, "```diag\nA\n```\n", th)
	if el := time.Since(start); el > 10*time.Second {
		t.Errorf("took %v; the timeout didn't stop the tool", el)
	}
	if len(d.Warn) != 1 || !strings.Contains(d.Warn[0], "timed out") {
		t.Errorf("warnings %q", d.Warn)
	}
}

// An SVG image whose text names a font this machine lacks used to panic in
// the SVG parser. It now renders in the document's fonts.
func TestSVGImageWithUnknownFont(t *testing.T) {
	dir := t.TempDir()
	svg := `<svg xmlns="http://www.w3.org/2000/svg" width="40mm" height="10mm" viewBox="0 0 40 10">` +
		`<text x="1" y="8" font-family="Helvetica,sans-Serif">label</text>` +
		`<text x="1" y="9" font-family="'Courier New', monospace">code</text></svg>`
	write(t, filepath.Join(dir, "fig.svg"), svg)
	d := parseIn(t, "![A figure](fig.svg)\n", dir)
	if im := onlyImage(d); im == nil || im.SVG == nil || len(d.Warn) > 0 {
		t.Fatalf("figure %v, warnings %q", im, d.Warn)
	}
	for _, c := range []struct {
		name string
		mono bool
	}{{"Courier New", true}, {"monospace", true}, {"JetBrains Mono", true}, {"Helvetica", false}, {"serif", false}} {
		if monoFamily(c.name) != c.mono {
			t.Errorf("monoFamily(%q) = %v", c.name, !c.mono)
		}
	}
}

// The SVG parser dereferences nil on some malformed path data. That must be
// an unusable image (alt text and a warning), not a crash.
func TestSVGParserPanicIsAnError(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "bad.svg"), `<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><path d="M 1"/></svg>`)
	d := parseIn(t, "![Broken](bad.svg)\n", dir)
	if onlyImage(d) != nil || len(d.Warn) != 1 || !strings.Contains(d.Warn[0], "bad.svg") {
		t.Errorf("figure %v, warnings %q", onlyImage(d), d.Warn)
	}
}
