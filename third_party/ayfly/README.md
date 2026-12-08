# AY/YM module replay for RuneAmp

Adapted PT1, PT2, STP, ASC, PSC, SQT and STC replay routines from Ayfly
(Copyright 2008 Deryabin Andrew; routines based on AY-3-8910/12 Emulator,
Copyright 1999–2004 S. V. Bulba):
https://github.com/l29ah/ayfly/tree/c1ff6d559edc24ec43c7df0bf23a4531b976133d
GPL-2.0-or-later. RuneAmp distributes these modifications under GPL-3.0.
The tone tables originate in PT1Play.h and STCPlay.h. Changes: isolated
static single-track state, bounded command loops and table lookups, bounded explicit terminal-loop
playback (one repeat, not a general pattern-repeat limit), PT2 relative-offset validation, ASC0 header normalization
and validation of used pattern pointers. Legacy replay is isolated in a worker;
it is not a fully verified parser for every possible module.

registers.h contains a bounded canonical-Huffman LH5 decoder and YM/VTX
register-dump readers; PSG commands are decoded in bridge.cpp. YM2 uses the
fixed ST-Sound sample bank; YM5/6 embedded digidrums (unsigned/signed 8-bit and
4-bit DAC levels), square-wave SID and sync-buzzer are decoded in ym-effects.h.
Sinus-SID uses the eight-step sine loop from the original YM6 specification, with a chosen half-scale gain. MIX1 and YMT1/2 use bounded PCM playback; the CHIP controls are disabled for these sampled formats.
The timer effects are scheduled at the PCM sample rate, not cycle-accurately.
The YM2 sample bank in ym2-drums.h is vendored from Arnaud Carré’s ST-Sound
(commit a27c29339bed5076cd3342cae8270d2e813b914c), with the original license.
Ayumi synthesizer is reused from
third_party/pt3 (MIT).

Build: clang and clang++ with wasm-ld, ./third_party/ayfly/build.sh.
Test: node third_party/ayfly/test.cjs [directory of test modules] [--full].
Real samples used for validation were from
https://github.com/vitamin-caig/zxtune/tree/736bf6006bb86993b3b256ac7fd47a572f8def19/samples/chiptunes/AY-3-8910
and are not distributed with RuneAmp. No songs are included in tests.


Loop policy: PT1/PT2/PT3, ASC1, STP, PSC and SQT repeat only the validated
unconditional end-of-song jump, once. ASC0, PSG, VTX, STC and YM3 retain
their ordinary termination. YM3b has an explicit loop footer, including
frame zero; YM5/6 use a valid nonzero loop point (zero is ambiguous).
Finite positions and instrument sample/ornament loops are never counted.
Invalid targets stop playback rather than being redirected to the start.
The existing 30-minute guard remains an emergency bound, not an algorithm
for identifying loops. libopenmpt retains repeat_count=0 so its own
finite pattern loops and infinite-loop detection work without replaying
ordinary finite songs. See the synthetic regression tests.

YM6 effect specification: https://www.lynn3686.com/ym3456_tidy.html (Arnaud Carré). MIX1 and YMT layouts and repeat semantics: ST-Sound, commit a27c29339bed5076cd3342cae8270d2e813b914c.
