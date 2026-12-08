export type ChipSnapshot={kind:'ay'|'sid';registers:number[];clock:number;envelope?:number;pcmMask?:number;scope?:Float32Array;model?:string};
export type ChipFrame={offset:number;chips:ChipSnapshot[]};
type TimedFrame={time:number;chips:ChipSnapshot[]};
// Associate diagnostics with the same scheduled PCM block. The emulator
// renders ahead; never display the most recently decoded block prematurely.
export class ChipTimeline{
 private frames:TimedFrame[]=[];private last:ChipSnapshot[]=[];
 add(start:number,rate:number,frames:ChipFrame[]|undefined){
  if(!frames)return;
  for(const f of frames)this.frames.push({time:start+f.offset/rate,chips:f.chips});
  if(this.frames.length>128)this.frames.splice(0,this.frames.length-128);
 }
 at(time:number){while(this.frames.length&&this.frames[0].time<=time)this.last=this.frames.shift()!.chips;return this.last}
 clear(){this.frames=[];this.last=[]}
}
export function sidMuted(value:unknown){return Array.from({length:9},(_,i)=>Array.isArray(value)&&value[i]===true)}
export function ayVoice(regs:readonly number[],clock:number,c:number){
 const period=(regs[c*2]??0)|((regs[c*2+1]??0)&15)<<8,volume=(regs[8+c]??0)&31,mixer=regs[7]??255;
 return {frequency:clock/(16*Math.max(1,period)),volume:volume&15,envelope:!!(volume&16),tone:!(mixer&(1<<c)),noise:!(mixer&(8<<c))};
}
export function sidVoice(regs:readonly number[],clock:number,c:number){
 const o=c*7,r=(i:number)=>regs[o+i]??0,control=r(4),wave=['TRI','SAW','PULSE','NOISE'].filter((_,i)=>control&(16<<i)).join('+');
 return {frequency:clock*((r(1)<<8)|r(0))/16777216,pulse:((r(3)&15)<<8)|r(2),wave:wave||'—',gate:!!(control&1),sync:!!(control&2),ring:!!(control&4),test:!!(control&8),attack:r(5)>>4,decay:r(5)&15,sustain:r(6)>>4,release:r(6)&15};
}

// Explicit lines with a fixed maximum width: changing register values must
// never change the number of lines or the position of a scope.
export function chipVoiceLabel(s:ChipSnapshot,c:number):string{
 if(s.kind==='ay'){
  const v=ayVoice(s.registers,s.clock,c);
  const flags=((s.pcmMask??0)&(1<<c))?'PCM':((v.tone?'T ':'')+(v.noise?'N':'')).trim()||'—';
  return ['ABC'[c]+' · '+v.frequency.toFixed(1)+' Hz',(v.envelope?'ENV '+(s.envelope??0):'VOL '+v.volume)+' · '+flags].join('\n');
 }
 const v=sidVoice(s.registers,s.clock,c),flags=[v.gate?'G':'',v.sync?'S':'',v.ring?'R':'',v.test?'T':''].filter(Boolean).join(' ')||'—';
 return ['V'+(c+1)+' · ≈'+v.frequency.toFixed(1)+' Hz · PW '+v.pulse,v.wave,'ADSR '+[v.attack,v.decay,v.sustain,v.release].map(n=>n.toString(16).toUpperCase()).join('/')+' · '+flags].join('\n');
}
