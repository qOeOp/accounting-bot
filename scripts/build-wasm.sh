#!/usr/bin/env bash
set -euo pipefail

mkdir -p build

if command -v tinygo >/dev/null 2>&1; then
  tinygo build -target wasm -no-debug -o build/worker.wasm ./cmd/worker
  cp "$(tinygo env TINYGOROOT)/targets/wasm_exec.js" src/wasm_exec.js
else
  GOOS=js GOARCH=wasm go build -o build/worker.wasm ./cmd/worker
  cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" src/wasm_exec.js
fi
