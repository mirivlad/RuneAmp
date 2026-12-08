SID playback uses libsidplayfp-wasm 1.1.1, GPL-2.0-or-later, reSIDfp engine.
npm locks the package version and integrity; web/scripts/sid-assets.mjs copies
the engine, notices and corresponding source archive into /audio/sid.
The worker uses original PSID/RSID bytes, never sends local files to the server,
and produces bounded interleaved stereo PCM. No native renderer or ROMs bundled.
ROM-dependent RSID may fail or be silent; unknown duration is a configurable
playback cap, not the detected song length. No SID chip panel or seeking yet.
