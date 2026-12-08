import {test} from 'node:test';
import assert from 'node:assert/strict';
import {ChipTimeline,ayVoice,sidVoice,sidMuted,chipVoiceLabel,type ChipSnapshot} from '../src/chip-inspector.ts';
test('AY frequency, volume, mixer and envelope flags use actual register bits',()=>{
 const r=[250,0,1,0,0,0,7,0b00111110,15,16,0,0,0,0];
 assert.deepEqual(ayVoice(r,2000000,0),{frequency:500,volume:15,envelope:false,tone:true,noise:false});
 assert.equal(ayVoice(r,2000000,1).envelope,true);
 assert.equal(ayVoice(r,2000000,1).tone,false);
});
test('SID decoded voice register fields, independent mute state',()=>{
 const r=[0,32,0,8,0x33,0x82,0xfa];
 const v=sidVoice(r,985248,0);
 assert.equal(v.frequency,481.078125);
 assert.equal(v.pulse,2048);assert.equal(v.wave,'TRI+SAW');assert(v.gate&&v.sync&&!v.ring);
 assert.deepEqual([v.attack,v.decay,v.sustain,v.release],[8,2,15,10]);
 assert.deepEqual(sidMuted([true,false,1,null,false,false,false,false,true,true]),[true,false,false,false,false,false,false,false,true]);
});
test('inspector waits for scheduled audio time and clears between tracks',()=>{
 const t=new ChipTimeline(),a:ChipSnapshot={kind:'ay',clock:2000000,registers:[1]},b:ChipSnapshot={...a,registers:[2]};
 t.add(10,1000,[{offset:10,chips:[a]},{offset:50,chips:[b]}]);
 assert.deepEqual(t.at(10),[]);assert.deepEqual(t.at(10.02),[a]);assert.deepEqual(t.at(10.04),[a]);assert.deepEqual(t.at(10.06),[b]);t.clear();assert.deepEqual(t.at(11),[]);
});

test('voice labels have fixed line counts and bounded line widths even at register extremes',()=>{
 const ay:ChipSnapshot={kind:'ay',clock:2000000,registers:Array(14).fill(0),envelope:31,pcmMask:0};
 for(const n of [0,15,16,31])for(const mask of [0,7])for(const mixer of [0,255]){
  ay.registers[8]=n;ay.registers[7]=mixer;ay.pcmMask=mask;
  const lines=chipVoiceLabel(ay,0).split('\n');assert.equal(lines.length,2);assert(lines.every(l=>l.length<=30));
 }
 const sid:ChipSnapshot={kind:'sid',clock:1022727,registers:Array(25).fill(255)};
 for(let control=0;control<=255;control++){
  sid.registers[4]=control;
  const lines=chipVoiceLabel(sid,0).split('\n');assert.equal(lines.length,3);assert(lines.every(l=>l.length<=30));
 }
 assert(chipVoiceLabel(sid,0).includes('TRI+SAW+PULSE+NOISE'));assert(chipVoiceLabel(sid,0).includes('G S R T'));
});
