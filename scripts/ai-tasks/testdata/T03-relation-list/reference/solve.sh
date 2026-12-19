#!/usr/bin/env bash
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
target="${1:-.}"
cp "$here/files/service/post.go.txt" "$target/service/post.go"
