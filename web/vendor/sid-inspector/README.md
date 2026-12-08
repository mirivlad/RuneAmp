RuneAmp's reSIDfp inspector build (0.13, GPL-2.0-or-later).
Sources: the complete-source.tar.gz from npm libsidplayfp-wasm 1.1.1,
including its pinned libsidplayfp v3.1.1 and libresidfp v1.2.3.
inspect-patch.py adds per-voice mixer mute (no register or oscillator change)
and a 512-frame ring of raw voice DAC signals before the nonlinear analog
filter; the signal is sampled at PCM output instants. The stereo output
continues to use the original filter and resampler. The new API is exposed
via the original Embind binding and a small JS adapter. DYNAMIC_EXECUTION=0
avoids relaxing CSP. For the exact source changes and the toolchain recipe
see the scripts here, and the original source archive beside the deployed
WASM. Run build-inspector.sh from a checkout with npm dependencies installed;
it builds only with the pinned emsdk and uses no runtime server component.
