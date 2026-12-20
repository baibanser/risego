#!/usr/bin/env bash
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
target="${1:-.}"
cp "$here/files/pricing/price_test.go.txt" "$target/pricing/price_test.go"
