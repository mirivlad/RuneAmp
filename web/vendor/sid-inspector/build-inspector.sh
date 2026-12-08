#!/bin/bash
# Reproducible, source-only rebuild with the same Emscripten version as upstream.
set -euo pipefail
cd "$(dirname "$0")/../../.."
archive=web/node_modules/libsidplayfp-wasm/dist/complete-source.tar.gz
test -f "$archive"
mkdir -p web/vendor/sid-inspector
docker build -t runeamp-sid-inspector-build:local -f web/vendor/sid-inspector/inspector.Dockerfile web/vendor/sid-inspector
docker run --rm --network none -e HOST_UID="$(id -u)" -e HOST_GID="$(id -g)" -v "$PWD/$archive:/source.tar.gz:ro" -v "$PWD/web/vendor/sid-inspector:/patch:ro" -v "$PWD/web/vendor/sid-inspector:/dist" --entrypoint bash runeamp-sid-inspector-build:local /patch/compile-inspector.sh
