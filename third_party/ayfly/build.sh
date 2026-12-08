#!/bin/sh
set -eu
cd "$(dirname "$0")"
: "${CC:=clang}"
: "${CXX:=clang++}"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
for file in ayumi runtime; do "$CC" --target=wasm32 -O2 -ffreestanding -fno-builtin -nostdlib -I../pt3/include -c ../pt3/$file.c -o "$tmp/$file.o"; done
"$CXX" --target=wasm32 -O2 -fsigned-char -fno-exceptions -fno-rtti -fno-builtin -ffreestanding -nostdlib -I../pt3/include -Wl,--no-entry -Wl,--export=rr_input -Wl,--export=rr_output -Wl,--export=rr_init -Wl,--export=rr_render -Wl,--export=rr_ended -Wl,--export=rr_chip_control -Wl,--export=rr_chip_model -Wl,--export=rr_chip_count -Wl,--export=rr_chip_inspect -Wl,--export=rr_chip_registers -Wl,--export=rr_chip_scope -Wl,--initial-memory=8388608 -Wl,--max-memory=8388608 -Wl,--strip-all bridge.cpp "$tmp/ayumi.o" "$tmp/runtime.o" -o ../../web/public/audio/ayfly.wasm
