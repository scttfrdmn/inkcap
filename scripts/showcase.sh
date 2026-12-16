#!/usr/bin/env bash
# Regenerate the README gallery from testdata/showcase: PDFs in docs/showcase/,
# page images in docs/img/showcase-*.png. Output is reproducible: run it twice
# and git sees no change.
#
# Needs: go, pdftoppm (poppler), magick (ImageMagick), dot (Graphviz, for the
# runbook's diagram).
set -euo pipefail
cd "$(dirname "$0")/.."

export SOURCE_DATE_EPOCH=1767225600 # 2026-01-01; fixes the PDFs' creation date
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
go build -o "$tmp/inkcap" ./cmd/inkcap
mkdir -p docs/showcase docs/img
S=testdata/showcase

"$tmp/inkcap" -q -o docs/showcase/math.pdf "$S/math.md"
# The runbook's Graphviz figure needs a filter, which only an explicit config
# may enable.
"$tmp/inkcap" -q -config "$S/filters.toml" -o docs/showcase/runbook.pdf "$S/runbook.md"
"$tmp/inkcap" -q -toc -summary "$S/book/SUMMARY.md" -o docs/showcase/book.pdf

# One image per document: its first two pages side by side, or the first page
# alone for a one-page document. -strip and no date chunks keep PNGs
# byte-identical between runs.
for name in math runbook book; do
	pdftoppm -r 80 -png -f 1 -l 2 "docs/showcase/$name.pdf" "$tmp/$name"
	pages=("$tmp/$name"-*.png)
	magick "${pages[@]}" -bordercolor '#d0d4da' -border 1 -background white -splice 12x0 +append -chop 12x0 \
		-strip -define png:exclude-chunks=date,time "docs/img/showcase-$name.png"
done
ls -l docs/showcase docs/img/showcase-*.png
