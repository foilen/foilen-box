#!/bin/bash
#
# Downloads the pinned vendor fonts listed in vendor-fonts.list (exact,
# versioned fonts.gstatic.com URLs that never change) and installs the
# checked-in google-fonts.css, which is already rewritten to local file names.
# Because every fetched URL is immutable, the output of this script is stable
# and the Nix fixed-output hash (flake.nix: vendorFonts outputHash) never
# mismatches.
#
# To upgrade a font: update its URL in vendor-fonts.list and its src in
# google-fonts.css, then refresh the outputHash in flake.nix.

set -e

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

OUT_DIR="$1"
if [ -z "$OUT_DIR" ]; then
    echo "usage: fetch-vendor-fonts.sh <output-dir>" >&2
    exit 1
fi

if [ -f "$OUT_DIR/google-fonts.css" ]; then
    echo "Fonts already present at $OUT_DIR, skipping (delete the directory to refetch)"
    exit 0
fi

mkdir -p "$OUT_DIR"

FONT_COUNT=0
while IFS= read -r url; do
    case "$url" in
        ""|\#*) continue ;;
    esac
    filename=$(basename "$url")
    echo "  Downloading $filename"
    curl -s -f "$url" -o "$OUT_DIR/$filename"
    FONT_COUNT=$((FONT_COUNT + 1))
done < "$SCRIPT_DIR/vendor-fonts.list"

if [ "$FONT_COUNT" -eq 0 ]; then
    echo "ERROR: no font URLs found in $SCRIPT_DIR/vendor-fonts.list"
    exit 1
fi

cp "$SCRIPT_DIR/google-fonts.css" "$OUT_DIR/google-fonts.css"

echo "Downloaded $FONT_COUNT font files"
echo "✓ Fonts fetched"
