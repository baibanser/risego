#!/usr/bin/env bash
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
target="${1:-.}"
mkdir -p "$target/page/templates/partials"
cp "$here/files/page/render.go.txt" "$target/page/render.go"
cp "$here/files/page/templates/page.html.txt" "$target/page/templates/page.html"
cp "$here/files/page/templates/partials/badge.html.txt" "$target/page/templates/partials/badge.html"
