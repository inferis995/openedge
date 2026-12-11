#!/usr/bin/env bash
# Stamps the landing's CSS and JS links with a content hash (?v=…), so a
# browser that cached an older file fetches the new one as soon as the HTML
# changes. Run after editing anything under site/assets/.
set -euo pipefail
cd "$(dirname "$0")/../../site"
for f in assets/style.css assets/site.js assets/motion.js assets/vendor/lenis.min.js; do
  v=$(sha256sum "$f" | cut -c1-10)
  for page in index.html en/index.html; do
    sed -E -i "s#(\"(\.\./)?${f//./\\.})(\?v=[0-9a-f]+)?\"#\1?v=${v}\"#g" "$page"
  done
done
