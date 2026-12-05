#!/usr/bin/env bash
# Builds the study guide EPUB from docs/study (needs pandoc, graphviz, librsvg).
#   scripts/build-study.sh          English, dist/runner-study.epub
#   scripts/build-study.sh pt-BR    Portuguese, dist/runner-study.pt-BR.epub
set -euo pipefail

LANG_ARG="${1:-en}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SRC="$ROOT/docs/study"
BUILD="$SRC/build"

chapters=()
diagrams=()
case "$LANG_ARG" in
  en)
    OUT="$ROOT/dist/runner-study.epub"
    META="$SRC/metadata.yaml"
    for f in "$SRC"/chapters/*.md; do [[ "$f" == *.pt-BR.md ]] || chapters+=("$f"); done
    for f in "$SRC"/diagrams/*.dot; do [[ "$f" == *.pt-BR.dot ]] || diagrams+=("$f"); done
    ;;
  pt-BR)
    OUT="$ROOT/dist/runner-study.pt-BR.epub"
    META="$SRC/metadata.pt-BR.yaml"
    chapters=("$SRC"/chapters/*.pt-BR.md)
    diagrams=("$SRC"/diagrams/*.pt-BR.dot)
    ;;
  *)
    echo "usage: $0 [en|pt-BR]"; exit 1 ;;
esac

for tool in pandoc dot rsvg-convert python3; do
  command -v "$tool" >/dev/null || { echo "missing $tool (brew install pandoc graphviz librsvg)"; exit 1; }
done

rm -rf "$BUILD" && mkdir -p "$BUILD/img" "$(dirname "$OUT")"

python3 "$SRC/diagrams/draw.py" "$BUILD/img" "$LANG_ARG" >/dev/null
# Both languages write the same image names, so chapters share their image paths.
for f in "${diagrams[@]}"; do
  name="$(basename "$f" .dot)"
  dot -Tsvg "$f" -o "$BUILD/img/${name%.pt-BR}.svg"
done
# PNG, not SVG: Kindle's SVG support is unreliable.
for f in "$BUILD"/img/*.svg; do
  width=1200; [[ "$(basename "$f")" == cover.svg ]] && width=1600
  rsvg-convert -w "$width" -b white "$f" -o "${f%.svg}.png"
done

cd "$BUILD"
pandoc "$META" "${chapters[@]}" \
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
