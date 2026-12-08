#!/usr/bin/env python3
"""RuneAmp 0.13: live reSIDfp voice mute and pre-filter scope.
Apply to the exact source archive distributed by libsidplayfp-wasm 1.1.1.
No changes to emulated oscillator, envelope, filter topology, or CPU writes.
"""
from pathlib import Path
import sys
root=Path(sys.argv[1])
def change(rel,old,new):
 p=root/rel;s=p.read_text()
 if s.count(old)!=1:raise SystemExit(f'{rel}: expected one anchor: {old[:80]}')
 s=s.replace(old,new,1)
 if '// MODIFIED by RuneAmp 0.13' not in s:s='// MODIFIED by RuneAmp 0.13, 2026-12-09; see inspect-patch.py.\n'+s
 p.write_text(s)
r='libresidfp/src/'
l='libsidplayfp/src/'
b='libsidplayfp-wasm/src/'
change(r+'Voice.h','    float* envDAC;', '''    float* envDAC;
    bool runeMuted = false;
    float runeSample = 0;''')
change(r+'Voice.h','        return wavDAC[wav] * envDAC[env];','''        runeSample = runeMuted ? 0.f : wavDAC[wav] * envDAC[env];
        return runeSample;''')
change(r+'Voice.h','    WaveformGenerator* wave() {', '''    void runeMute(bool muted) { runeMuted = muted; }
    float runeScope() const { return runeSample; }
    uint8_t runeMixerEnvelope() { return runeMuted ? 0 : envelopeGenerator.output(); }
    WaveformGenerator* wave() {''')
for i in range(1,4):
 change(r+'Filter.h',f'voice{i}.envelope()->output()',f'voice{i}.runeMixerEnvelope()')
change(r+'SID.h','    Voice voice[3];','''    Voice voice[3];
    static constexpr unsigned RuneScopeFrames = 512;
    float runeScope[3*RuneScopeFrames] = {};
    unsigned runeScopePos = 0;
    unsigned runeScopeCount = 0;
    bool runeInspect = false;
    inline void runeTap() {
        if (!runeInspect) return;
        for (unsigned c=0;c<3;c++)
            runeScope[runeScopePos*3+c] = voice[c].runeScope();
        runeScopePos = (runeScopePos+1)%RuneScopeFrames;
        if (runeScopeCount<RuneScopeFrames) ++runeScopeCount;
    }''')
change(r+'SID.h','    SID();','''    void runeMute(unsigned n, bool mute) { if(n<3) voice[n].runeMute(mute); }
    void runeSetInspect(bool enabled) {
        if(runeInspect!=enabled) { runeScopePos=0; runeScopeCount=0; }
        runeInspect=enabled;
    }
    unsigned runeGetScope(float* out) const {
        unsigned start=(runeScopePos+RuneScopeFrames-runeScopeCount)%RuneScopeFrames;
        for(unsigned i=0;i<runeScopeCount;i++)
            for(unsigned c=0;c<3;c++)
                out[i*3+c]=runeScope[((start+i)%RuneScopeFrames)*3+c];
        return runeScopeCount;
    }
    SID();''')
# There are exactly two resampler output loops.
p=root/(r+'SID.h');s=p.read_text();old='buf[s++] = resampler->getOutput(scaleFactor);'
assert s.count(old)==2;s=s.replace(old,old+'\n                    runeTap();');p.write_text(s)
change(r+'SID.cpp','void SID::reset()\n{','void SID::reset()\n{\n    runeScopePos=0; runeScopeCount=0;')
change(r+'residfp/residfp.h','    void reset();','''    void reset();
    void runeMute(unsigned voice, bool muted);
    void runeSetInspect(bool enabled);
    unsigned runeGetScope(float* out) const;''')
change(r+'residfp/residfp.cpp','void residfp::reset()','''void residfp::runeMute(unsigned voice, bool muted) { sid.runeMute(voice, muted); }
void residfp::runeSetInspect(bool enabled) { sid.runeSetInspect(enabled); }
unsigned residfp::runeGetScope(float* out) const { return sid.runeGetScope(out); }

void residfp::reset()''')
change(l+'sidemu.h','    void voice(unsigned int voice, bool mute);','''    virtual void voice(unsigned int voice, bool mute);
    virtual void runeSetInspect(bool) {}
    virtual unsigned runeGetScope(float*) const { return 0; }''')
change(l+'builders/residfp-builder/residfp-emu.h','    void clock() override;','''    void clock() override;
    void voice(unsigned int n, bool mute) override;
    void runeSetInspect(bool enabled) override { m_sid.runeSetInspect(enabled); }
    unsigned runeGetScope(float* out) const override { return m_sid.runeGetScope(out); }''')
change(l+'builders/residfp-builder/residfp-emu.cpp','void reSIDfpEmu::clock()','''void reSIDfpEmu::voice(unsigned int n, bool mute)
{
    if(n>=3) { sidemu::voice(n,mute); return; }
    clock();
    m_sid.runeMute(n,mute);
}
void reSIDfpEmu::clock()''')
for f in ['player.h','sidplayfp/sidplayfp.h']:
 change(l+f,'    bool getSidStatus(unsigned int sidNum, uint8_t regs[32]);','''    bool getSidStatus(unsigned int sidNum, uint8_t regs[32]);
    void runeSetInspect(bool enabled);
    unsigned runeGetScope(unsigned sidNum, float* out) const;''')
change(l+'player.cpp','bool Player::getSidStatus(unsigned int sidNum, uint8_t regs[32])','''void Player::runeSetInspect(bool enabled) {
    for(auto* s:m_chips) s->runeSetInspect(enabled);
}
unsigned Player::runeGetScope(unsigned sidNum, float* out) const {
    return sidNum<m_chips.size()?m_chips[sidNum]->runeGetScope(out):0;
}
bool Player::getSidStatus(unsigned int sidNum, uint8_t regs[32])''')
change(l+'sidplayfp/sidplayfp.cpp','bool sidplayfp::getSidStatus(unsigned int sidNum, uint8_t regs[32])','''void sidplayfp::runeSetInspect(bool enabled) { sidplayer.runeSetInspect(enabled); }
unsigned sidplayfp::runeGetScope(unsigned sidNum,float* out) const { return sidplayer.runeGetScope(sidNum,out); }
bool sidplayfp::getSidStatus(unsigned int sidNum, uint8_t regs[32])''')
change(b+'bindings/bindings.cpp','    emscripten::val getSidStatus(unsigned int sidNum)','''    void runeSetInspect(bool enabled) { player.runeSetInspect(enabled); }
    emscripten::val runeGetScope(unsigned int sidNum) {
        float samples[512*3]={};
        const unsigned n=player.runeGetScope(sidNum,samples);
        emscripten::val out=emscripten::val::global("Float32Array").new_(n*3);
        out.call<void>("set",emscripten::val(emscripten::typed_memory_view(n*3,samples)));
        return out;
    }
    emscripten::val getSidStatus(unsigned int sidNum)''')
change(b+'bindings/bindings.cpp','        .function("getSidStatus", &SidPlayerContext::getSidStatus)','''        .function("getSidStatus", &SidPlayerContext::getSidStatus)
        .function("runeSetInspect", &SidPlayerContext::runeSetInspect)
        .function("runeGetScope", &SidPlayerContext::runeGetScope)''')
# Ship corresponding TS API change, as well as an equivalent deterministic
# transformation of the npm-compiled JS (no TypeScript rebuild required).
change(b+'player.ts','  getSidStatus(sidNum: number): Uint8Array | null {','''  runeSetInspect(enabled: boolean): void { this.context?.runeSetInspect(enabled); }
  runeGetScope(sidNum: number): Float32Array | null { return this.context?.runeGetScope(sidNum) ?? null; }
  getSidStatus(sidNum: number): Uint8Array | null {''')
change(b+'libsidplayfp.d.ts','  getSidStatus(sidNum: number): Uint8Array | null;','''  runeSetInspect(enabled: boolean): void;
  runeGetScope(sidNum: number): Float32Array;
  getSidStatus(sidNum: number): Uint8Array | null;''')
