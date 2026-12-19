#!/usr/bin/env bash
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
target="${1:-.}"
cp "$here/files/inventory/inventory.go.txt" "$target/inventory/inventory.go"
