#!/usr/bin/env bash
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
target="${1:-.}"
cp "$here/files/catalog/catalog.go.txt" "$target/catalog/catalog.go"
