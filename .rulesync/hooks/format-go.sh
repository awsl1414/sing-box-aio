#!/usr/bin/env bash
set -euo pipefail

if ! command -v gofmt >/dev/null 2>&1; then
  exit 0
fi

if git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  files=$(git status --porcelain=v1 --untracked-files=all -- '*.go' | awk '{print $NF}' | while IFS= read -r f; do [ -f "$f" ] && printf '%s\n' "$f"; done)
  if [ -n "$files" ]; then
    printf '%s\n' "$files" | xargs gofmt -w
  fi
else
  find . -name '*.go' -not -path './node_modules/*' -not -path './.git/*' -exec gofmt -w {} +
fi
