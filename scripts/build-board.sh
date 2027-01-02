#!/usr/bin/env bash
# Cross-build the board daemon (linux/arm, GOARM=7, static) and stage it into
# the meta-audio recipe. Run from anywhere; paths are resolved from repo root.
set -euo pipefail

REPO_ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO_ROOT"

RECIPE_FILES="linux/image/meta-audio/recipes-apps/audio-noded/files"
OUT_BIN="${RECIPE_FILES}/audio-noded"
MODELS_SRC="models/kws"
MODELS_DST="${RECIPE_FILES}/models/kws"

if ! command -v go >/dev/null 2>&1; then
    echo "error: go toolchain not found in PATH" >&2
    exit 1
fi

if [ ! -d cmd/audio-noded ]; then
    echo "error: cmd/audio-noded does not exist; cannot build audio-noded" >&2
    exit 1
fi

mkdir -p "$RECIPE_FILES" "$MODELS_DST"

echo "==> GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build -o ${OUT_BIN} ./cmd/audio-noded"
GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build -o "$OUT_BIN" ./cmd/audio-noded
chmod 0755 "$OUT_BIN"

if [ -d "$MODELS_SRC" ]; then
    cp -R "${MODELS_SRC}/." "$MODELS_DST/"
    echo "==> staged KWS model files: ${MODELS_SRC} -> ${MODELS_DST}"
else
    echo "==> ${MODELS_SRC} not present; skipping model staging (recipe will warn)"
fi

echo "built: ${REPO_ROOT}/${OUT_BIN}"
