#!/usr/bin/env bash
set -euo pipefail

if [ $# -lt 1 ]; then
  echo "Usage: $0 <repo_dir>" >&2
  exit 2
fi

REPO_DIR="$1"
TARGET_DIR="$REPO_DIR/src"
if [ ! -d "$TARGET_DIR" ]; then
  TARGET_DIR="$REPO_DIR"
fi

# Extractor-independent baseline scan for HTTP API URLs in frontend source trees.
RAW_MATCHES="$(grep -rhoE "(url:[[:space:]]*['\"\`][^'\"\`]+|\.(get|post|put|patch|delete)[[:space:]]*\([[:space:]]*['\"\`]/[^'\"\`]+)" \
  --include='*.js' --include='*.ts' --include='*.jsx' --include='*.tsx' --include='*.vue' --include='*.mjs' \
  "$TARGET_DIR" 2>/dev/null || true)"

UNIQUE_COUNT="$(printf '%s\n' "$RAW_MATCHES" | sed -E "s/.*['\"\`]//" | grep -E '^/' | sort -u | wc -l | tr -d ' ')"
echo "unique_urls=${UNIQUE_COUNT}"
echo "--- by top directory ---"
for sub in "$TARGET_DIR"/*; do
  [ -d "$sub" ] || continue
  name="$(basename "$sub")"
  cnt="$((grep -rhoE "(url:[[:space:]]*['\"\`][^'\"\`]+|\.(get|post|put|patch|delete)[[:space:]]*\([[:space:]]*['\"\`]/[^'\"\`]+)" \
    --include='*.js' --include='*.ts' --include='*.jsx' --include='*.tsx' --include='*.vue' --include='*.mjs' \
    "$sub" 2>/dev/null || true) | sed -E "s/.*['\"\`]//" | (grep -E '^/' || true) | sort -u | wc -l | tr -d ' ')"
  if [ "$cnt" -gt 0 ]; then
    printf "  %-20s %s\n" "$name" "$cnt"
  fi
done
