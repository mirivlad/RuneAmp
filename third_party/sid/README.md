SID playback uses libsidplayfp-wasm 1.1.1, GPL-2.0-or-later, reSIDfp engine.
npm locks the package version and integrity; web/scripts/sid-assets.mjs copies
the engine, notices and corresponding source archive into /audio/sid-v3.
The worker uses original PSID/RSID bytes, never sends local files to the server,
and produces bounded interleaved stereo PCM. No native renderer or ROMs bundled.
ROM-dependent RSID may fail or be silent; unknown duration is a configurable
playback cap, not the detected song length. CHIP inspection is supported; seeking is not yet supported.

RuneAmp 0.12.3 adapts the generated JS Embind invokers at build time to avoid dynamic JavaScript (CSP). The WASM binary is unchanged. The exact transformation source is distributed as /audio/sid-v2/runeamp-sid-csp.mjs alongside the upstream corresponding source.

RuneAmp 0.13 rebuilds the pinned reSIDfp engine, adds pre-filter per-voice scopes and true mixer mute for up to three SID chips, and compiles with DYNAMIC_EXECUTION=0. Corresponding source, patches and build instructions: web/vendor/sid-inspector, the npm complete-source.tar.gz and web/scripts/sid-inspector-player.mjs. See /audio/sid-v3/RUNEAMP-MODIFICATIONS.md.
