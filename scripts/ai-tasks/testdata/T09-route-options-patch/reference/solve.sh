#!/usr/bin/env bash
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
target="${1:-.}"
cp "$here/files/routes/routes.go.txt" "$target/routes/routes.go"
