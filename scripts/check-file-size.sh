#!/usr/bin/env bash
# Check source file line limits per .agents/rules/code-modularity.md:
#   - TypeScript / React (.ts, .tsx): <= 400 lines (non-test)
#   - Rust (.rs):                     <= 500 lines (non-test; mod.rs <= 150 lines)
#   - Go (.go):                       <= 500 lines (non-test)
#
# Usage:
#   bash scripts/check-file-size.sh <path1> [path2 ...]
#   bash scripts/check-file-size.sh --changed     # check git modified/untracked files

set -euo pipefail

TS_MAX=400
RS_MAX=500
RS_MOD_MAX=150
GO_MAX=500

collect_files() {
  if [[ $# -eq 0 || "${1:-}" == "--changed" ]]; then
    {
      git diff --name-only --diff-filter=ACMR HEAD 2>/dev/null || true
      git ls-files --others --exclude-standard 2>/dev/null || true
    } | sort -u
  else
    for target in "$@"; do
      if [[ -d "$target" ]]; then
        find "$target" -type f \( -name "*.ts" -o -name "*.tsx" -o -name "*.rs" -o -name "*.go" \) \
          ! -path "*/node_modules/*" ! -path "*/target/*" ! -path "*/dist/*"
      elif [[ -f "$target" ]]; then
        echo "$target"
      fi
    done | sort -u
  fi
}

is_exempt() {
  local f="$1"
  case "$f" in
    *_test.go|*.test.ts|*.test.tsx|*.spec.ts|*.spec.tsx) return 0 ;;
    */tests.rs|*/tests/*.rs|*/__tests__/*) return 0 ;;
    */data/benchmarkTemplates.ts|*.d.ts) return 0 ;;
    *) return 1 ;;
  esac
}

failures=0
checked=0

while IFS= read -r file; do
  [[ -z "$file" || ! -f "$file" ]] && continue
  if is_exempt "$file"; then
    continue
  fi

  limit=0
  case "$file" in
    *.ts|*.tsx) limit=$TS_MAX ;;
    */mod.rs)   limit=$RS_MOD_MAX ;;
    *.rs)       limit=$RS_MAX ;;
    *.go)       limit=$GO_MAX ;;
    *)          continue ;;
  esac

  lines=$(wc -l < "$file" | tr -d ' ')
  checked=$((checked + 1))

  if (( lines > limit )); then
    printf "❌ [OVER LIMIT] %s: %d lines (limit <= %d)\n" "$file" "$lines" "$limit"
    failures=$((failures + 1))
  fi
done < <(collect_files "$@")

if (( failures > 0 )); then
  printf "\nFailed: %d / %d checked source file(s) exceed modularity limits (.agents/rules/code-modularity.md).\n" "$failures" "$checked"
  exit 1
else
  printf "✅ Passed: all %d checked source file(s) satisfy modularity limits.\n" "$checked"
fi
