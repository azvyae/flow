#!/usr/bin/env bash
# Takes new pictures of the app and puts them on the site.
#
#   scripts/pictures.sh            takes them from the code as it is now
#   scripts/pictures.sh <folder>   uses the PNG files in that folder instead
#
# Names: player, library, songs, equalizer, each with -light.png and -dark.png.
# A picture that is not in the folder keeps the one the site has.
set -euo pipefail
site=$(cd "$(dirname "$0")/.." && pwd)
repo=${FLOW_REPO:-$site/..}
out=$site/src/assets/pictures
shots=${1:-}
if [ -z "$shots" ]; then
  shots=$(mktemp -d "${XDG_CACHE_HOME:-$HOME/.cache}/flow-pictures.XXXXXX")
  trap 'rm -rf "$shots"' EXIT
  # An overlay adds the file to the package for this run and leaves the repository alone.
  printf '{"Replace":{"%s":"%s"}}' "$(realpath "$repo")/internal/ui/site_pictures_test.go" "$site/scripts/pictures_test.go.txt" >"$shots/overlay.json"
  (cd "$repo" && FLOW_PICTURES=$shots scripts/capped go test -count=1 -overlay "$shots/overlay.json" -run '^TestSitePictures$' ./internal/ui)
fi
mkdir -p "$out"
for name in player library songs equalizer; do
  for theme in light dark; do
    png=$shots/$name-$theme.png
    [ -f "$png" ] || continue
    cwebp -quiet -q 86 -m 6 -sharp_yuv "$png" -o "$out/$name-$theme.webp"
    cwebp -quiet -q 84 -m 6 -sharp_yuv -resize 1180 0 "$png" -o "$out/$name-$theme-small.webp"
    echo "$name-$theme"
  done
done
