#!/usr/bin/env bash
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
target="${1:-.}"
cp "$here/files/service/order.go.txt" "$target/service/order.go"
cp "$here/files/job/process.go.txt" "$target/job/process.go"
