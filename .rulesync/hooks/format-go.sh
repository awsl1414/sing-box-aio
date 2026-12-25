#!/usr/bin/env bash
set -euo pipefail

if command -v gofmt >/dev/null 2>&1; then
  find . -name '*.go' -not -path './node_modules/*' -not -path './.git/*' -exec gofmt -w {} +
fi
