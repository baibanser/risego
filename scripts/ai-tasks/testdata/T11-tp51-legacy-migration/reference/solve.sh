#!/usr/bin/env bash
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
target="${1:-.}"
cp "$here/files/legacy/legacy.go.txt" "$target/legacy/legacy.go"
cp "$here/files/legacy/templates/page.html.txt" "$target/legacy/templates/page.html"
