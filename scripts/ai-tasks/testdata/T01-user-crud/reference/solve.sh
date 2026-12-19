#!/usr/bin/env bash
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
target="${1:-.}"
cp "$here/files/validate/validate.go.txt" "$target/validate/validate.go"
cp "$here/files/service/user.go.txt" "$target/service/user.go"
cp "$here/files/controller/user.go.txt" "$target/controller/user.go"
cp "$here/files/routes/routes.go.txt" "$target/routes/routes.go"
