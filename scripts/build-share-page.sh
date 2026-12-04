#!/usr/bin/env bash
# Builds the page that a share link opens and puts it where the daemon's build takes it from.
#
#   scripts/build-share-page.sh
#
# The page is a small web app of its own (desktop/packages/web, share.html). The daemon carries it inside its
# binary (daemon/internal/shareweb): run this before `go build` of a daemon that is to offer share links. A
# daemon built without it leaves the feature out.
#
# Needs: node and npm, with the desktop workspace's packages installed (npm ci in desktop/).
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
dest="$root/daemon/internal/shareweb/page"
built="$root/desktop/packages/web/dist-share"

( cd "$root/desktop" && npm run --silent build:share )
[[ -f "$built/share.html" ]] || { echo "build-share-page: the build left no share.html in $built" >&2; exit 1; }
grep -q '__AGENTC_HOST_KEY__' "$built/share.html" || { echo "build-share-page: share.html has no place for the daemon's key" >&2; exit 1; }

find "$dest" -mindepth 1 ! -name .placeholder -delete
mkdir -p "$dest/a"
cp "$built/share.html" "$dest/index.html"
for f in "$built"/a/*; do
  name="$(basename "$f")"
  case "$name" in
    # Fonts: woff2 is all that a browser of the last ten years asks for.
    *.ttf|*.woff) ;;
    # Text is kept compressed, and served that way.
    *.js|*.css|*.svg|*.json) gzip -9 -n -c "$f" > "$dest/a/$name.gz" ;;
    *) cp "$f" "$dest/a/$name" ;;
  esac
done
echo "share page: $(find "$dest" -type f ! -name .placeholder | wc -l | tr -d ' ') files, $(du -sh "$dest" | cut -f1) in daemon/internal/shareweb/page"
