#!/usr/bin/env bash
# Regenerate docs/assets/twi-card.png, the 1200x630 social sharing card that
# site/index.html names in og:image. Social scrapers want a raster image at
# that size, and twi-banner.svg is 1200x400 SVG, so the card is the banner on
# a taller canvas: the viewBox grows by 115px above and below, and the two
# full-size background rects grow with it, so the gradient and grid fill the
# whole card. The banner stays the single source for the card's content.
#
# Needs rsvg-convert (librsvg) and ImageMagick. Text uses the system's fonts,
# so the PNG can differ slightly between machines.
#
# Usage: scripts/make-site-card.sh
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
banner="$repo_root/docs/assets/twi-banner.svg"
card="$repo_root/docs/assets/twi-card.png"

for tool in rsvg-convert magick; do
	if ! command -v "$tool" >/dev/null; then
		echo "error: $tool not found" >&2
		exit 1
	fi
done

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# Count each pattern before rewriting it, so a changed banner fails loudly
# instead of producing a half-filled card.
expect_matches() {
	local pattern="$1" count
	count="$(grep -o -- "$pattern" "$banner" | wc -l)"
	if [[ "$count" -ne "$2" ]]; then
		echo "error: expected $2 match(es) of '$pattern' in $banner, found $count" >&2
		exit 1
	fi
}
expect_matches 'svg" width="1200" height="400"' 1
expect_matches 'viewBox="0 0 1200 400"' 1
expect_matches '<rect width="1200" height="400"' 2

sed \
	-e 's|svg" width="1200" height="400"|svg" width="1200" height="630"|' \
	-e 's|viewBox="0 0 1200 400"|viewBox="0 -115 1200 630"|' \
	-e 's|<rect width="1200" height="400"|<rect y="-115" width="1200" height="630"|g' \
	"$banner" >"$work/card.svg"

rsvg-convert --width 1200 --height 630 --output "$work/card.png" "$work/card.svg"
# A 128-colour palette keeps the card under 100 KB without visible banding;
# -strip drops timestamps, so a rerun on the same machine writes the same bytes.
magick "$work/card.png" -strip -colors 128 "PNG8:$card"

echo "wrote $card ($(wc -c <"$card") bytes)"
