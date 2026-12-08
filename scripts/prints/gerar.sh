#!/usr/bin/env bash
# Refaz os prints do README (docs/img/*.png). Precisa de Go, Python com Pillow
# e da fonte Cascadia Mono.
set -eu
cd "$(dirname "$0")/../.."
tmp="$(mktemp -d)"
OL_DUMP="$tmp" go test ./internal/tui -run TestDump -count=1 >/dev/null
for n in "1-inicio:open-llms — tela inicial" "2-conversa:open-llms — conversa" \
         "3-seletor:open-llms — Ctrl+P escolher IA" "4-comandos:open-llms — Ctrl+K comandos"; do
  python scripts/prints/ans2png.py "$tmp/${n%%:*}.ans" "docs/img/${n%%:*}.png" "${n#*:}"
done
