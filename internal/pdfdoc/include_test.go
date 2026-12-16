package pdfdoc

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// project lays out root/.inkcap.toml (when withConfig), root/scripts/run.sh
// with lines "echo 1" … "echo 10", and root/docs/ for the document.
func project(t *testing.T, withConfig bool) (root, docs string) {
	t.Helper()
	root = t.TempDir()
	docs = filepath.Join(root, "docs")
	for _, d := range []string{docs, filepath.Join(root, "scripts")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var sb strings.Builder
	for i := 1; i <= 10; i++ {
		sb.WriteString("echo " + string(rune('0'+i%10)) + "\n")
	}
	write(t, filepath.Join(root, "scripts", "run.sh"), sb.String())
	if withConfig {
		write(t, filepath.Join(root, ".inkcap.toml"), "")
	}
	return root, docs
}

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func parseIn(t *testing.T, src, dir string) *Doc {
	t.Helper()
	d, err := Parse([]byte(src), dir, theme(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func codeText(c *Code) []string {
	var out []string
	for _, ln := range c.Lines {
		out = append(out, plainText(ln))
	}
	return out
}

func TestIncludeLines(t *testing.T) {
	_, docs := project(t, true)
	d := parseIn(t, "```sh include=\"../scripts/run.sh\" lines=\"3-5\" showLineNumbers\nignored\n```\n", docs)
	c := onlyCode(t, d)
	if got := codeText(c); !slices.Equal(got, []string{"echo 3", "echo 4", "echo 5"}) {
		t.Errorf("lines 3-5 = %q", got)
	}
	if c.First != 3 {
		t.Errorf("numbers start at %d, want the file's line 3", c.First)
	}
	if len(d.Warn) > 0 {
		t.Errorf("unexpected warnings %q", d.Warn)
	}

	// The whole file, and the other range forms.
	for _, rc := range []struct {
		lines string
		want  []string
	}{
		{"", nil}, // whole file: 10 lines
		{"9-", []string{"echo 9", "echo 0"}},
		{"-2", []string{"echo 1", "echo 2"}},
		{"4", []string{"echo 4"}},
	} {
		info := "sh include=\"../scripts/run.sh\""
		if rc.lines != "" {
			info += " lines=\"" + rc.lines + "\""
		}
		got := codeText(onlyCode(t, parseIn(t, "```"+info+"\n```\n", docs)))
		if rc.want == nil && len(got) != 10 || rc.want != nil && !slices.Equal(got, rc.want) {
			t.Errorf("lines=%q: %q", rc.lines, got)
		}
	}
}

// Past the end: warn and show what exists.
func TestIncludeOutOfRange(t *testing.T) {
	_, docs := project(t, true)
	d := parseIn(t, "```sh include=\"../scripts/run.sh\" lines=\"9-40\"\n```\n", docs)
	if got := codeText(onlyCode(t, d)); !slices.Equal(got, []string{"echo 9", "echo 0"}) {
		t.Errorf("lines 9-40 of 10 = %q", got)
	}
	if len(d.Warn) != 1 || !strings.Contains(d.Warn[0], "has 10") {
		t.Errorf("warnings %q, want one about the file length", d.Warn)
	}
}

// The language comes from the file name when the fence has none.
func TestIncludeInfersLanguage(t *testing.T) {
	_, docs := project(t, true)
	b := &builder{base: docs}
	o := fenceOpts{include: "../scripts/run.sh"}
	if _, ok := b.include(&o); !ok || !strings.EqualFold(o.lang, "bash") {
		t.Errorf("lang = %q, want Bash", o.lang)
	}
	o = fenceOpts{lang: "text", include: "../scripts/run.sh"}
	if b.include(&o); o.lang != "text" {
		t.Errorf("an explicit language was replaced by %q", o.lang)
	}
}

// Without a project file the document's directory is the root, so ../ is out.
func TestIncludeOutsideRootRefused(t *testing.T) {
	_, docs := project(t, false)
	d := parseIn(t, "```sh include=\"../scripts/run.sh\"\nfallback body\n```\n", docs)
	if got := codeText(onlyCode(t, d)); !slices.Equal(got, []string{"fallback body"}) {
		t.Errorf("a refused include shows %q, want the fence's own body", got)
	}
	if len(d.Warn) != 1 || !strings.Contains(d.Warn[0], "refused") {
		t.Errorf("warnings %q, want a refusal", d.Warn)
	}

	// An absolute path outside is refused the same way.
	outside := filepath.Join(t.TempDir(), "secret.txt")
	write(t, outside, "secret\n")
	d = parseIn(t, "```include=\""+filepath.ToSlash(outside)+"\"\n```\n", docs)
	if got := codeText(onlyCode(t, d)); slices.Contains(got, "secret") {
		t.Error("an absolute path outside the root was read")
	}
}

// A symlink inside the root that points outside it is refused.
func TestIncludeSymlinkEscapeRefused(t *testing.T) {
	root, _ := project(t, true)
	outside := filepath.Join(t.TempDir(), "secret.txt")
	write(t, outside, "secret\n")
	link := filepath.Join(root, "docs", "link.txt")
	if err := os.Symlink(outside, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	d := parseIn(t, "```include=\"link.txt\"\n```\n", filepath.Join(root, "docs"))
	got := codeText(onlyCode(t, d))
	if slices.Contains(got, "secret") {
		t.Fatal("followed a symlink out of the project root")
	}
	if len(d.Warn) != 1 || !strings.Contains(d.Warn[0], "refused") {
		t.Errorf("warnings %q, want a refusal", d.Warn)
	}

	// A symlink that stays inside is fine.
	if err := os.Symlink(filepath.Join(root, "scripts", "run.sh"), filepath.Join(root, "docs", "in.sh")); err != nil {
		t.Fatal(err)
	}
	d = parseIn(t, "```include=\"in.sh\" lines=\"1\"\n```\n", filepath.Join(root, "docs"))
	if got := codeText(onlyCode(t, d)); !slices.Equal(got, []string{"echo 1"}) || len(d.Warn) > 0 {
		t.Errorf("inside symlink: %q, warnings %q", got, d.Warn)
	}
}

func TestIncludeMissing(t *testing.T) {
	_, docs := project(t, true)
	d := parseIn(t, "```go include=\"nope.go\"\n```\n", docs)
	got := codeText(onlyCode(t, d))
	if len(got) != 1 || !strings.Contains(got[0], "nope.go") {
		t.Errorf("an empty fence with a missing include shows %q, want a placeholder naming it", got)
	}
	if len(d.Warn) != 1 || !strings.Contains(d.Warn[0], "no such file") {
		t.Errorf("warnings %q", d.Warn)
	}
}

// Each chapter of a book resolves includes against its own directory.
func TestIncludeBookChapters(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, ".inkcap.toml"), "")
	var chs []Chapter
	for _, name := range []string{"a", "b"} {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(dir, "snippet.txt"), "from "+name+"\n")
		chs = append(chs, Chapter{Src: []byte("# " + name + "\n\n```include=\"snippet.txt\"\n```\n"), BaseDir: dir})
	}
	d, err := ParseBook(chs, theme(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range d.Items {
		if c, ok := it.B.(*Code); ok {
			got = append(got, codeText(c)...)
		}
	}
	if !slices.Equal(got, []string{"from a", "from b"}) {
		t.Errorf("book includes = %q", got)
	}
}

// -watch re-renders when an included file changes.
func TestResourcesFindsIncludes(t *testing.T) {
	got, err := Resources([]byte("```go include=\"../cmd/main.go\" lines=\"1-3\"\n```\n\n```go\nplain\n```\n"), "docs")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{filepath.Join("cmd", "main.go")}; !slices.Equal(got, want) {
		t.Errorf("Resources() = %q, want %q", got, want)
	}
}

func TestLineRange(t *testing.T) {
	for _, c := range []struct {
		in     string
		lo, hi int
		ok     bool
	}{
		{"10-20", 10, 20, true}, {"10-", 10, 0, true}, {"-20", 1, 20, true}, {"7", 7, 7, true},
		{" 3 - 4 ", 3, 4, true}, {"0", 0, 0, false}, {"5-3", 0, 0, false}, {"x", 0, 0, false}, {"", 0, 0, false},
	} {
		lo, hi, ok := lineRange(c.in)
		if lo != c.lo || hi != c.hi || ok != c.ok {
			t.Errorf("lineRange(%q) = %d, %d, %v", c.in, lo, hi, ok)
		}
	}
}

// A relative document path under a working directory reached through a
// symlink (cd ~/link where ~/link -> /Volumes/x) still resolves inside.
func TestIncludeRelativeUnderSymlinkedCwd(t *testing.T) {
	real, _ := project(t, true)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	t.Chdir(link)
	t.Setenv("PWD", link) // as a shell would leave it; os.Getwd trusts $PWD
	d := parseIn(t, "```include=\"../scripts/run.sh\" lines=\"1\"\n```\n", "docs")
	if got := codeText(onlyCode(t, d)); !slices.Equal(got, []string{"echo 1"}) || len(d.Warn) > 0 {
		t.Errorf("got %q, warnings %q", got, d.Warn)
	}
}
