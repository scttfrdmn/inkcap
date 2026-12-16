package pdfdoc

import (
	"strconv"
	"strings"
)

// fenceOpts is what a fenced code block's info string asks for, in the
// Docusaurus syntax most Markdown documentation already uses:
//
//	```go title="main.go" {2,4-6} showLineNumbers
//
// Anything not recognised is ignored, so a fence written for another tool
// still renders as plain code.
type fenceOpts struct {
	lang      string
	title     string
	highlight map[int]bool // block-relative, 1 = the first line shown
	numbers   *bool        // nil: the theme's [code] line_numbers
	start     *int         // showLineNumbers=N: the first line-number label
	include   string       // include="path": the block's body comes from a file
	lines     string       // lines="10-20": the part of the include to show
}

// parseFenceInfo reads a fence info string. The language is the first word,
// unless that word is an attribute; "js{1,3}" (VitePress) is "js" plus {1,3}.
func parseFenceInfo(info string) fenceOpts {
	var o fenceOpts
	toks := fenceTokens(info)
	if len(toks) > 0 && !strings.ContainsAny(toks[0], "={") {
		o.lang = toks[0]
		toks = toks[1:]
	}
	for _, tok := range toks {
		if strings.HasPrefix(tok, "{") && strings.HasSuffix(tok, "}") {
			if set, ok := lineSet(tok[1 : len(tok)-1]); ok {
				if o.highlight == nil {
					o.highlight = map[int]bool{}
				}
				for n := range set {
					o.highlight[n] = true
				}
			}
			continue
		}
		key, val, hasVal := strings.Cut(tok, "=")
		val = unquote(val)
		switch key {
		case "title":
			o.title = val
		case "include":
			o.include = val
		case "lines":
			o.lines = val
		case "showLineNumbers", "linenos", "lineNumbers":
			on := true
			if hasVal {
				switch strings.ToLower(val) {
				case "false", "no", "off":
					on = false
				case "true", "yes", "on", "":
				default:
					if n, err := strconv.Atoi(val); err == nil && n >= 0 {
						o.start = &n
					} else {
						continue
					}
				}
			}
			o.numbers = &on
		}
	}
	return o
}

// fenceTokens splits on spaces, keeping quoted values ("a b") and brace
// groups ({1, 3}) whole.
func fenceTokens(s string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	brace := 0
	for _, r := range s {
		switch {
		case quote != 0:
			cur.WriteRune(r)
			if r == quote {
				quote = 0
			}
		case r == '"' || r == '\'':
			quote = r
			cur.WriteRune(r)
		case r == '{':
			brace++
			cur.WriteRune(r)
		case r == '}':
			if brace > 0 {
				brace--
			}
			cur.WriteRune(r)
		case (r == ' ' || r == '\t') && brace == 0:
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	// A brace group glued to the word before it ("js{1,3}") is split off.
	var split []string
	for _, t := range out {
		if i := strings.IndexByte(t, '{'); i > 0 && strings.HasSuffix(t, "}") && !strings.ContainsAny(t[:i], "=\"'") {
			split = append(split, t[:i], t[i:])
			continue
		}
		split = append(split, t)
	}
	return split
}

// lineSet parses "2,4-6" into {2,4,5,6}. Anything else (a Pandoc attribute
// block such as {.python}) reports false.
func lineSet(s string) (map[int]bool, bool) {
	set := map[int]bool{}
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		a, b, isRange := strings.Cut(part, "-")
		lo, err := strconv.Atoi(strings.TrimSpace(a))
		if err != nil || lo < 1 {
			return nil, false
		}
		hi := lo
		if isRange {
			if hi, err = strconv.Atoi(strings.TrimSpace(b)); err != nil || hi < lo {
				return nil, false
			}
		}
		if hi-lo > 100000 {
			return nil, false
		}
		for n := lo; n <= hi; n++ {
			set[n] = true
		}
	}
	return set, len(set) > 0
}
