#!/usr/bin/env bash
# Builds the project's GitHub Pages site into _site (or $1): the landing
# page, docs/assets, and the demo (the web UI with VITE_DEMO=1, answering
# from site/demo/data.json). Used by .github/workflows/pages.yml and
# `make site`; needs web/node_modules.
set -euo pipefail
cd "$(dirname "$0")/.."
out="$(realpath -m "${1:-_site}")"
rm -rf "$out"
mkdir -p "$out"
cp site/index.html "$out/"
cp -r docs/assets "$out/assets"
(cd web && VITE_DEMO=1 npx vite build --base=./ --outDir "$out/demo" --emptyOutDir)
cp site/demo/data.json "$out/demo/"
cp -r site/demo/icons "$out/demo/icons"
touch "$out/.nojekyll"
echo "site built in $out"
