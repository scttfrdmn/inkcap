#!/usr/bin/env bash
# Build docs/img/watch-demo.gif: what `inkcap -watch` does, one frame per save.
# Each frame pairs a version of a Markdown file (left) with inkcap's real
# render of it (right). The frames are drawn by inkcap itself, on an A6 page
# so the text stays legible at GIF size.
#
# Needs: go, pdftoppm (poppler), magick (ImageMagick).
set -euo pipefail
cd "$(dirname "$0")/.."

export SOURCE_DATE_EPOCH=1767225600
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
go build -o "$tmp/inkcap" ./cmd/inkcap

cat > "$tmp/a6.toml" <<'EOF'
[page]
size = ""
width = 105
height = 148
margin_top = 9
margin_bottom = 9
margin_left = 9
margin_right = 9
[document]
running_header = false
page_numbers = false
EOF

# Successive saves of notes.md.
s1='# Release notes

inkcap renders this file on every save.'
s2="$s1"'

## What changed

- Fences take `title` and `{2}` highlights
- Includes pull code from real files
- Diagrams through Graphviz or D2'
s3="$s2"'

```go title="main.go" {2}
func main() {
	fmt.Println("hello")
}
```'
s4="$s3"'

The energy of a photon is $E = h\nu$, and

$$
\sum_n \frac{1}{n^2} = \frac{\pi^2}{6}
$$'
s5="$s4"'

> [!TIP]
> Keep `inkcap -watch notes.md` running
> in a terminal while you write.'

i=0
for src in "$s1" "$s2" "$s3" "$s4" "$s5"; do
	i=$((i + 1))
	printf '%s\n' "$src" > "$tmp/notes.md"
	# left: the source, shown as a Markdown code block
	printf '````markdown\n%s\n````\n' "$src" > "$tmp/source.md"
	"$tmp/inkcap" -q -config "$tmp/a6.toml" -o "$tmp/source.pdf" "$tmp/source.md" >/dev/null
	"$tmp/inkcap" -q -config "$tmp/a6.toml" -o "$tmp/notes.pdf" "$tmp/notes.md" >/dev/null
	pdftoppm -r 100 -png -f 1 -l 1 -singlefile "$tmp/source.pdf" "$tmp/l"
	pdftoppm -r 100 -png -f 1 -l 1 -singlefile "$tmp/notes.pdf" "$tmp/r"
	magick "$tmp/l.png" "$tmp/r.png" -bordercolor '#d0d4da' -border 1 \
		-background '#f6f8fa' -splice 16x0 +append -chop 16x0 \
		-bordercolor '#f6f8fa' -border 14 "$tmp/pair.png"
	w=$(magick identify -format %w "$tmp/pair.png")
	magick -size "${w}x34" xc:'#24292f' -font internal/pdfdoc/fonts/IBMPlexMono-Regular.ttf -fill '#e6edf3' -pointsize 14 \
		-annotate +14+22 "\$ inkcap -watch notes.md      save $i of 5 → notes.pdf re-rendered" \
		"$tmp/pair.png" -append +repage "$tmp/frame-$i.png"
done

magick -delay 160 "$tmp"/frame-[1-4].png -delay 400 "$tmp/frame-5.png" \
	-loop 0 -layers Optimize docs/img/watch-demo.gif
ls -l docs/img/watch-demo.gif
