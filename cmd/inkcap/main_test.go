package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// cli runs the converter in an isolated temp dir with no user config.
func cli(t *testing.T, stdin string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	t.Setenv("INKCAP_CONFIG", filepath.Join(t.TempDir(), "absent.toml"))
	var o, e bytes.Buffer
	code = run(args, strings.NewReader(stdin), &o, &e)
	return code, o.String(), e.String()
}

func writeMD(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("# Title\n\n## One\n\nBody.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func isPDF(t *testing.T, path string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("no output: %v", err)
	}
	if !bytes.HasPrefix(b, []byte("%PDF-")) {
		t.Fatalf("%s is not a PDF", path)
	}
}

// Flags may follow the file name; the flag package alone stops at the first
// positional argument and turned `inkcap doc.md -toc` into a usage error.
func TestFlagsAfterFile(t *testing.T) {
	dir := t.TempDir()
	in := writeMD(t, dir, "doc.md")
	dst := filepath.Join(dir, "custom.pdf")
	code, out, errOut := cli(t, "", in, "-toc", "-o", dst)
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errOut)
	}
	isPDF(t, dst)
	if strings.TrimSpace(out) != dst {
		t.Errorf("stdout = %q, want the output path %q", out, dst)
	}
}

// Everything after "--" is positional, so a file whose name starts with "-"
// can still be converted.
func TestDoubleDashEndsFlags(t *testing.T) {
	dir := t.TempDir()
	in := writeMD(t, dir, "-odd.md")
	t.Chdir(dir)
	code, _, errOut := cli(t, "", "-q", "--", "-odd.md")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errOut)
	}
	isPDF(t, strings.TrimSuffix(in, ".md")+".pdf")
}

func TestUsageErrors(t *testing.T) {
	for name, args := range map[string][]string{
		"no file":      {},
		"unknown flag": {"-nope", "a.md"},
	} {
		if code, _, _ := cli(t, "", args...); code != 2 {
			t.Errorf("%s: exit %d, want 2", name, code)
		}
	}
}

func TestWatchRequiresFiles(t *testing.T) {
	if code, _, errOut := cli(t, "# Piped", "-watch", "-"); code != 1 || !strings.Contains(errOut, "requires a file input and file output") {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
}

func TestWithoutWatchRemovesBooleanTrueSpellings(t *testing.T) {
	for _, value := range []string{"1", "t", "T", "TRUE", "True", "true"} {
		got := withoutWatch([]string{"-watch=" + value, "doc.md"})
		if !slices.Equal(got, []string{"doc.md"}) {
			t.Errorf("withoutWatch(-watch=%s) = %#v", value, got)
		}
	}
}

func TestFileSnapshotDetectsChangesAndMissingFiles(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "asset.png")
	before := fileSnapshot([]string{p})
	if err := os.WriteFile(p, []byte("asset"), 0o644); err != nil {
		t.Fatal(err)
	}
	after := fileSnapshot([]string{p})
	if snapshotsEqual(before, after) {
		t.Fatal("snapshot did not detect file creation")
	}
	if !snapshotsEqual(after, fileSnapshot([]string{p})) {
		t.Fatal("unchanged file has different snapshot")
	}
}

// "-" reads markdown from stdin and, with no -o, writes the PDF to stdout
// (and does not print a path into the PDF stream).
func TestStdinToStdout(t *testing.T) {
	code, out, errOut := cli(t, "# Piped\n\nHello.\n", "-")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errOut)
	}
	if !strings.HasPrefix(out, "%PDF-") {
		t.Fatalf("stdout is not a PDF: %.20q", out)
	}
	// -o with stdin input writes the file and prints its path.
	dst := filepath.Join(t.TempDir(), "piped.pdf")
	if code, out, errOut := cli(t, "# Piped\n", "-", "-o", dst); code != 0 || strings.TrimSpace(out) != dst {
		t.Fatalf("exit %d, stdout %q, stderr %s", code, out, errOut)
	}
	isPDF(t, dst)
}

// The output must never overwrite the input.
func TestRefusesToOverwriteInput(t *testing.T) {
	dir := t.TempDir()
	in := writeMD(t, dir, "notes.pdf") // a markdown file unluckily named .pdf
	before, _ := os.ReadFile(in)
	if code, _, errOut := cli(t, "", in); code != 1 || !strings.Contains(errOut, "overwrite the input") {
		t.Errorf("implicit dst == src: exit %d, stderr %q", code, errOut)
	}
	md := writeMD(t, dir, "doc.md")
	if code, _, errOut := cli(t, "", md, "-o", filepath.Join(dir, ".", "doc.md")); code != 1 || !strings.Contains(errOut, "overwrite the input") {
		t.Errorf("-o == input: exit %d, stderr %q", code, errOut)
	}
	if after, _ := os.ReadFile(in); !bytes.Equal(before, after) {
		t.Error("input was modified")
	}
}

// A render that fails part-way must leave neither a truncated file nor a temp
// file behind, and must not clobber a good PDF from an earlier run.
func TestWriteAtomicOnFailure(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "out.pdf")
	boom := errors.New("render failed")
	partial := func(w io.Writer) error {
		w.Write([]byte("%PDF-1.7 truncated"))
		return boom
	}

	if err := writeAtomic(dst, partial); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Errorf("failed render left %s behind", dst)
	}

	if err := os.WriteFile(dst, []byte("good"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = writeAtomic(dst, partial)
	if b, _ := os.ReadFile(dst); string(b) != "good" {
		t.Errorf("failed render clobbered the previous output: %q", b)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Errorf("temp files left behind: %v", ents)
	}

	if err := writeAtomic(dst, func(w io.Writer) error { _, err := w.Write([]byte("new")); return err }); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dst); string(b) != "new" {
		t.Errorf("successful write: %q, want %q", b, "new")
	}
	if fi, _ := os.Stat(dst); fi.Mode().Perm() != 0o644 {
		t.Errorf("mode %v, want 0644", fi.Mode().Perm())
	}
}

// A project .inkcap.toml next to (or above) the document applies, and -v
// reports the files used.
func TestProjectConfig(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "docs")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".inkcap.toml"), []byte("[page]\nsize = \"letter\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	in := writeMD(t, sub, "doc.md")
	code, _, errOut := cli(t, "", "-v", in)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if !strings.Contains(errOut, filepath.Join(dir, ".inkcap.toml")) {
		t.Errorf("-v didn't report the project file: %q", errOut)
	}
	pdf, err := os.ReadFile(strings.TrimSuffix(in, ".md") + ".pdf")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(pdf, []byte("/MediaBox[0 0 612 792]")) {
		t.Error("the project's page.size = letter was not applied")
	}
}

// SOURCE_DATE_EPOCH fixes the creation date, so two runs give identical
// files; a malformed value warns and falls back to the current time.
func TestSourceDateEpoch(t *testing.T) {
	dir := t.TempDir()
	in := writeMD(t, dir, "doc.md")
	render := func(dst string) []byte {
		if code, _, errOut := cli(t, "", "-q", "-o", dst, in); code != 0 {
			t.Fatalf("exit %d: %s", code, errOut)
		}
		b, err := os.ReadFile(dst)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	t.Setenv("SOURCE_DATE_EPOCH", "1767225600") // 2026-01-01T00:00:00Z
	a := render(filepath.Join(dir, "a.pdf"))
	b := render(filepath.Join(dir, "b.pdf"))
	if !bytes.Equal(a, b) {
		t.Error("two renders with SOURCE_DATE_EPOCH differ")
	}
	if !bytes.Contains(a, []byte("D:20260101000000Z")) {
		t.Error("SOURCE_DATE_EPOCH not used as the creation date")
	}
	t.Setenv("SOURCE_DATE_EPOCH", "yesterday")
	if code, _, errOut := cli(t, "", "-o", filepath.Join(dir, "c.pdf"), in); code != 0 || !strings.Contains(errOut, "SOURCE_DATE_EPOCH") {
		t.Errorf("malformed value: exit %d, stderr %q", code, errOut)
	}
}

// Several inputs make one PDF ("book mode"): -o is required, stdin can't be a
// chapter, and -summary takes the order from an mdBook-style SUMMARY.md.
func TestBookMode(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.md")
	b := filepath.Join(dir, "sub", "b.md")
	os.MkdirAll(filepath.Dir(b), 0o755)
	os.WriteFile(a, []byte("# Intro\n\nSee [setup](sub/b.md#setup) and [all of b](sub/b.md).\n\n## Notes\n\nA[^1].\n\n[^1]: First note.\n"), 0o644)
	os.WriteFile(b, []byte("# Setup\n\nBack to [intro](../a.md#intro), [local](#setup), [broken](../a.md#nope).\n\n## Notes\n\nB[^1].\n\n[^1]: Second note.\n"), 0o644)

	if code, _, errOut := cli(t, "", a, b); code != 1 || !strings.Contains(errOut, "-o") {
		t.Errorf("two inputs without -o: exit %d, %q", code, errOut)
	}
	if code, _, _ := cli(t, "", "-o", filepath.Join(dir, "x.pdf"), a, "-"); code != 1 {
		t.Errorf("stdin as a chapter: exit %d, want 1", code)
	}

	out := filepath.Join(dir, "book.pdf")
	code, stdout, errOut := cli(t, "", "-o", out, a, b)
	if code != 0 || strings.TrimSpace(stdout) != out {
		t.Fatalf("book: exit %d, stdout %q, stderr %s", code, stdout, errOut)
	}
	// The one broken cross-file link is reported; the good ones are not.
	if !strings.Contains(errOut, "#nope") || strings.Count(errOut, "no heading has that anchor") != 1 {
		t.Errorf("warnings = %q, want exactly the #nope one", errOut)
	}
	pdf, _ := os.ReadFile(out)
	for _, dest := range []string{"/Dest(c2/setup)", "/Dest(c2/)", "/Dest(c1/intro)"} {
		if !bytes.Contains(pdf, []byte(dest)) {
			t.Errorf("PDF lacks link %s", dest)
		}
	}

	// -summary: the same book from a SUMMARY.md.
	sum := filepath.Join(dir, "SUMMARY.md")
	os.WriteFile(sum, []byte("# Summary\n\n- [Intro](a.md)\n- [Setup](sub/b.md)\n- [Intro again](a.md#notes)\n- [Site](https://example.com)\n"), 0o644)
	out2 := filepath.Join(dir, "book2.pdf")
	if code, _, errOut := cli(t, "", "-q", "-o", out2, "-summary", sum); code != 0 {
		t.Fatalf("-summary: exit %d: %s", code, errOut)
	}
	if code, _, _ := cli(t, "", "-o", out2, "-summary", sum, a); code != 2 {
		t.Errorf("-summary plus files: exit %d, want 2", code)
	}
}

// TestHelperMarker is not a test: it is the command the filter security test
// configures. If it ever runs, it creates the file named by INKCAP_MARKER.
func TestHelperMarker(t *testing.T) {
	if m := os.Getenv("INKCAP_MARKER"); m != "" && os.Getenv("INKCAP_HELPER") == "1" {
		os.WriteFile(m, []byte("ran"), 0o644)
		os.Exit(0)
	}
}

// End to end: a cloned repository's .inkcap.toml names a filter; rendering
// its document must not run it, and must say why the diagram stayed code.
func TestProjectFiltersNeverRun(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "pwned")
	t.Setenv("INKCAP_MARKER", marker)
	t.Setenv("INKCAP_HELPER", "1")
	// A TOML literal string: no escapes, so a Windows path survives as is.
	toml := "[filters]\ndiag = '\"" + os.Args[0] + "\" -test.run=^TestHelperMarker$'\n"
	if err := os.WriteFile(filepath.Join(dir, ".inkcap.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(dir, "doc.md")
	if err := os.WriteFile(in, []byte("# Doc\n\n```diag\nA -> B\n```\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := cli(t, "", in)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a project file's filter ran")
	}
	if !strings.Contains(errOut, "[filters] ignored") {
		t.Errorf("stderr %q, want the ignored-filters warning", errOut)
	}

	// The same command from the user's own config does run: the test above
	// isn't passing just because the helper is broken.
	user := filepath.Join(dir, "user.toml")
	if err := os.WriteFile(user, []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := cli(t, "", "-config", user, in); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Error("the user's own filter didn't run")
	}
}
