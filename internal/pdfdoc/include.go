package pdfdoc

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/scttfrdmn/inkcap/internal/config"
)

// includeRoot is the directory an include="…" may read from: the one holding
// the nearest .inkcap.toml, else the document's own directory. A document can
// embed its project's files, but not ~/.ssh/id_ed25519 or ../../etc/passwd.
func includeRoot(baseDir string) string {
	if p := config.FindProject(baseDir); p != "" {
		return filepath.Dir(p)
	}
	abs, err := filepath.Abs(baseDir)
	if err != nil {
		return baseDir
	}
	return abs
}

// includePath resolves an include against the document's directory and
// reports an error if it, after following symlinks, lies outside root.
func includePath(baseDir, root, name string) (string, error) {
	p := filepath.FromSlash(name)
	if !filepath.IsAbs(p) {
		p = filepath.Join(baseDir, p)
	}
	// Absolute first, then resolve: a relative path's symlinks include those
	// in the working directory, which the root's resolution also sees.
	real, err := resolve(p)
	if err != nil {
		return "", err
	}
	realRoot, err := resolve(root)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(realRoot, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("outside %s", root)
	}
	return real, nil
}

func resolve(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

// lineRange parses lines="10-20", "10-", "-20" or "10" (1-based, inclusive).
// hi is 0 for "to the end".
func lineRange(s string) (lo, hi int, ok bool) {
	s = strings.TrimSpace(s)
	a, b, isRange := strings.Cut(s, "-")
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	lo = 1
	if a != "" {
		n, err := strconv.Atoi(a)
		if err != nil || n < 1 {
			return 0, 0, false
		}
		lo = n
	}
	if !isRange {
		if a == "" {
			return 0, 0, false
		}
		return lo, lo, true
	}
	if b != "" {
		n, err := strconv.Atoi(b)
		if err != nil || n < lo {
			return 0, 0, false
		}
		hi = n
	}
	return lo, hi, true
}

// include reads the file a fence names and returns the lines to show. It
// fills in the language from the file name when the fence has none, and
// starts line numbers at the first included line. ok is false when nothing
// could be included; a warning says why.
func (b *builder) include(o *fenceOpts) (string, bool) {
	path, err := includePath(b.base, includeRoot(b.base), o.include)
	if err != nil {
		if os.IsNotExist(err) {
			b.warnOnce(fmt.Sprintf("include %q: no such file", o.include))
		} else {
			b.warnOnce(fmt.Sprintf("include %q refused: %v", o.include, err))
		}
		return "", false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		b.warnOnce(fmt.Sprintf("include %q: %v", o.include, err))
		return "", false
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	text = strings.TrimSuffix(text, "\n")
	if o.lang == "" {
		if l := lexers.Match(filepath.Base(path)); l != nil {
			o.lang = l.Config().Name
		}
	}
	if o.lines == "" {
		return text, true
	}
	lo, hi, ok := lineRange(o.lines)
	if !ok {
		b.warnOnce(fmt.Sprintf("include %q: lines=%q: want 10-20, 10-, -20 or 10", o.include, o.lines))
		return text, true
	}
	all := strings.Split(text, "\n")
	if hi == 0 {
		hi = len(all)
	}
	if lo > len(all) || hi > len(all) {
		b.warnOnce(fmt.Sprintf("include %q: lines=%q, but the file has %d", o.include, o.lines, len(all)))
		hi = min(hi, len(all))
		if lo > hi {
			return "", false
		}
	}
	if o.start == nil {
		o.start = &lo
	}
	return strings.Join(all[lo-1:hi], "\n"), true
}

// warnOnce records a warning unless an identical one is already recorded.
func (b *builder) warnOnce(w string) {
	for _, x := range b.warn {
		if x == w {
			return
		}
	}
	b.warn = append(b.warn, w)
}
