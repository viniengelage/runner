#!/usr/bin/env bash
# Builds the study guide EPUB from docs/study (needs pandoc, graphviz, librsvg).
#   scripts/build-study.sh
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SRC="$ROOT/docs/study"
BUILD="$SRC/build"
OUT="$ROOT/dist/runner-estudo.epub"

for tool in pandoc dot rsvg-convert python3; do
  command -v "$tool" >/dev/null || { echo "missing $tool (brew install pandoc graphviz librsvg)"; exit 1; }
done

rm -rf "$BUILD" && mkdir -p "$BUILD/img" "$(dirname "$OUT")"

python3 "$SRC/diagrams/draw.py" "$BUILD/img" >/dev/null
for f in "$SRC"/diagrams/*.dot; do
  dot -Tsvg "$f" -o "$BUILD/img/$(basename "${f%.dot}").svg"
done
# PNG, not SVG: Kindle's SVG support is unreliable.
for f in "$BUILD"/img/*.svg; do
  width=1200; [[ "$(basename "$f")" == cover.svg ]] && width=1600
  rsvg-convert -w "$width" -b white "$f" -o "${f%.svg}.png"
done

cd "$BUILD"
pandoc "$SRC/metadata.yaml" "$SRC"/chapters/*.md \
  --from markdown \
  --to epub3 \
  --output "$OUT" \
  --resource-path="$BUILD" \
  --epub-cover-image="$BUILD/img/cover.png" \
  --css "$SRC/epub.css" \
  --toc --toc-depth=2 \
  --number-sections \
  --split-level=1 \
  --syntax-highlighting=monochrome

echo "built $OUT ($(du -h "$OUT" | cut -f1))"
