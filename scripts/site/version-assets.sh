#!/usr/bin/env bash
# Stamps every CSS, JS and image link of the landing with a content hash
# (?v=…), so a browser that cached an older file fetches the new one as soon
# as the HTML changes. Run after editing anything under site/assets/ or
# site/img/. With --check nothing is written: it fails if a stamp is missing
# or old, or if a linked file does not exist. The fonts have no stamp: the CSS
# asks for them without one, and a preload must name the same address.
set -euo pipefail
cd "$(dirname "$0")/../../site"

check=
[ "${1:-}" = --check ] && check=1

status=0
for page in index.html en/index.html; do
  new=$(mktemp)
  cp "$page" "$new"
  while read -r f; do
    if [ ! -f "$f" ]; then
      echo "site/$page: $f does not exist" >&2
      status=1
      continue
    fi
    v=$(sha256sum "$f" | cut -c1-10)
    sed -E -i "s#([\"/ ])${f//./\\.}(\?v=[0-9a-f]+)?([\" ])#\1${f}?v=${v}\3#g" "$new"
  done < <(grep -oE '["/ ](assets|img)/[^"? ]+|"(\.\./)?favicon\.svg' "$page" | sed -E 's#^["/ ]##; s#^\.\./##' | grep -v '^assets/fonts/' | sort -u)
  if [ -n "$check" ]; then
    if ! cmp -s "$new" "$page"; then
      echo "site/$page: old stamps, run scripts/site/version-assets.sh" >&2
      status=1
    fi
  else
    cat "$new" >"$page"
  fi
  rm -f "$new"
done
exit $status
