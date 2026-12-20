#!/usr/bin/env bash
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
target="${1:-.}"
cp "$here/files/README.md.txt" "$target/README.md"
cp "$here/files/SKILL.md.txt" "$target/SKILL.md"
