#!/bin/sh
set -eu
cd "$(dirname "$0")"
: "${CC:=clang}"
"$CC" --target=wasm32 -O2 -fno-builtin -ffreestanding -nostdlib -Iinclude -Wno-return-type \
 -Wl,--no-entry -Wl,--export=rr_input -Wl,--export=rr_output -Wl,--export=rr_init -Wl,--export=rr_render -Wl,--export=rr_ended -Wl,--export=rr_chip_control -Wl,--export=rr_chip_model -Wl,--export=rr_chip_count -Wl,--export=rr_chip_inspect -Wl,--export=rr_chip_registers -Wl,--export=rr_chip_scope \
 -Wl,--initial-memory=2097152 -Wl,--max-memory=2097152 -Wl,--strip-all \
 pt3player.c ayumi.c runtime.c bridge.c -o ../../web/public/audio/pt3.wasm
