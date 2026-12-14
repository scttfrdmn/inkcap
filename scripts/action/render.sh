#!/usr/bin/env bash
# Render the action's input files with inkcap. Used by action.yml.
set -euo pipefail
shopt -s nullglob

read -r -a args <<< "${INKCAP_ARGS:-}"
pdfs=()
matched=0
# split on spaces and newlines without globbing (read never expands globs)
read -r -d '' -a patterns <<< "${INKCAP_FILES:-}" || true
for pattern in ${patterns[@]+"${patterns[@]}"}; do
  # expand globs ourselves so a pattern with no match is an error, not a literal
  # shellcheck disable=SC2206 # splitting and globbing the pattern is the point
  files=( $pattern )
  if [ ${#files[@]} -eq 0 ]; then
    echo "::error::no files match $pattern"; exit 1
  fi
  for f in "${files[@]}"; do
    matched=$((matched + 1))
    out=()
    if [ -n "${INKCAP_OUTDIR:-}" ]; then
      mkdir -p "$INKCAP_OUTDIR"
      base="$(basename "$f")"
      out=(-o "$INKCAP_OUTDIR/${base%.*}.pdf")
    fi
    # ${a[@]+"${a[@]}"}: an empty array is "unbound" under set -u in bash 3.2
    pdfs+=("$(inkcap ${args[@]+"${args[@]}"} ${out[@]+"${out[@]}"} "$f")")
  done
done
if [ "$matched" -eq 0 ]; then
  echo "::error::no input files given"; exit 1
fi
{
  echo "pdfs<<INKCAP_EOF"
  printf '%s\n' "${pdfs[@]}"
  echo "INKCAP_EOF"
} >> "$GITHUB_OUTPUT"
printf 'rendered %s\n' "${pdfs[@]}"
