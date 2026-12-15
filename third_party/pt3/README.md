Volutar PT3 player and Peter Sovietov Ayumi AY emulator, MIT licenses in this directory.
Sources copied from https://github.com/Volutar/pt3player at aaa5c321466d955b8a96509216a2e5cbc860d7b3.
Ayumi upstream: https://github.com/true-grue/ayumi.
R&R bridge and freestanding runtime: GPL-3.0. Build using Clang with wasm-ld: ./third_party/pt3/build.sh.
The WASM binary accepts single-chip PT3 modules. RuneAmp splits supported dual-chip TurboSound containers and native six-channel PT3 modules in its worker, using two independent instances of the existing binary. No third-party music is bundled.

Both WASM engines expose rr_chip_control(model,layout,mask), where model 0 restores the file default, 1 selects AY DAC and 2 YM DAC; layout 0–5 selects ABC/ACB/BAC/BCA/CAB/CBA, 6 mono; mask bits A/B/C mute independent channels. Muting does not stop oscillator, envelope, or sample state. rr_chip_model returns 0 (AY) or 1 (YM). See web/tests/chip-decoder.cjs.

RuneAmp stops each PT3 instance at the first end of its position list, regardless of the authored loop target. TurboSound ends when both instances have finished. The playlist controls explicit repeat; authored repeated positions inside the finite list and instrument loops remain intact. The browser worker uses a versioned WASM URL to avoid reusing the former two-pass decoder. See web/tests/pt3-end.cjs and web/tests/chip-decoder.cjs.
