const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path');
const {tonePT3,tonePSG,toneYM}=require('./chip-fixture.cjs');
const {toneSID,multiSID}=require('./sid-fixture.cjs');
async function load(name,bytes,format,old=false){
 const bin=fs.readFileSync(path.join(__dirname,'../public/audio',name+'.wasm'));
 const {instance}=await WebAssembly.instantiate(bin),w=instance.exports;
 new Uint8Array(w.memory.buffer,w.rr_input(),bytes.length).set(bytes);
 assert.equal(w.rr_init(bytes.length,44100,format),1);return w
}
function render(w,n){assert.equal(w.rr_render(n),n);return new Float32Array(w.memory.buffer,w.rr_output(),n*2).slice()}
function scope(w,n){return new Float32Array(w.memory.buffer,w.rr_chip_scope(),n*3).slice()}
function regs(w){return Array.from(new Uint32Array(w.memory.buffer,w.rr_chip_registers(),17))}
(async()=>{
 for(const [name,bytes,format] of [['pt3',tonePT3(),3],['ayfly',tonePSG(),10],['ayfly',toneYM(),11]]){
  const w=await load(name,bytes,format),ref=await load(name,bytes,format);
  w.rr_chip_inspect(1);
  for(let i=0;i<8;i++){assert.deepEqual(render(w,1024),render(ref,1024));const samples=scope(w,1024);assert(samples.every(Number.isFinite))}
  const s=scope(w,1024),r=regs(w);
  assert(r[14]>1000000&&r[14]<3000000);assert(r[8]>0);assert(s.some((v,i)=>i%3===0&&v>.1));
  assert(s.some((v,i)=>i%3===0&&v===0),'real changing channel state');
  if(format===3){for(let c=0;c<3;c++)assert(s.some((v,i)=>i%3===c&&v>0),'independent channel');assert.notEqual(r[0]+256*r[1],r[2]+256*r[3])}
  else assert(s.every((v,i)=>i%3===0||v===0),'silent B/C channels');
  w.rr_chip_control(0,0,1);render(w,1024);assert(scope(w,1024).every((v,i)=>i%3!==0||v===0));
  console.log('PASS actual PSG registers, channel tap, mute, identical PCM',name,format);
 }
 const {SidAudioEngine}=await import('../public/audio/sid-v3/index.js');
 const sid=new SidAudioEngine({engine:'residfp',sampleRate:44100,stereo:true});
 try{
  await sid.loadSidBuffer(toneSID(),0);assert.equal(sid.getInstalledSids(),1);
  const energy=p=>Math.sqrt(p.reduce((a,x)=>a+(x/32768)**2,0)/p.length);
  let p;for(let i=0;i<6;i++)p=await sid.renderFrames(4096);
  const before=energy(p),r=sid.getSidStatus(0);assert(r[1]>0);assert.equal(r[4],0x11);assert(before>.001);
  sid.runeSetInspect(true);await sid.renderFrames(4096);
  const scope=sid.runeGetScope(0);assert.equal(scope.length,512*3);assert(scope.every(Number.isFinite));assert(scope.some((v,i)=>i%3===0&&Math.abs(v)>.001));
  const t=sid.getTimeMs();sid.mute(0,0,true);for(let i=0;i<8;i++)p=await sid.renderFrames(4096);
  const muted=energy(p);assert(sid.runeGetScope(0).every((v,i)=>i%3!==0||v===0));assert.equal(sid.getSidStatus(0)[4],0x11);sid.mute(0,0,false);for(let i=0;i<8;i++)p=await sid.renderFrames(4096);
  const after=energy(p);console.log('SID energy',before,muted,after,'time',sid.getTimeMs());
  assert(muted<before*.15);assert(after>before*.5);assert(sid.getTimeMs()>t);
 }finally{sid.dispose()}
 console.log('PASS SID live voice mute/unmute, registers, advancing clock, actual scope');
 for(const count of [2,3]){
  const e=new SidAudioEngine({engine:'residfp',sampleRate:44100,stereo:true});
  try{await e.loadSidBuffer(multiSID(count),0);assert.equal(e.getInstalledSids(),count);e.runeSetInspect(true);
   for(let i=0;i<5;i++)await e.renderFrames(4096);
   const scopes=Array.from({length:count},(_,i)=>e.runeGetScope(i));
   for(const s of scopes){assert.equal(s.length,1536);for(let v=0;v<3;v++)assert(s.some((x,i)=>i%3===v&&Math.abs(x)>.001))}
   e.mute(count-1,2,true);for(let i=0;i<5;i++)await e.renderFrames(4096);
   assert(e.runeGetScope(count-1).every((x,i)=>i%3!==2||x===0));assert(e.runeGetScope(0).some((x,i)=>i%3===2&&Math.abs(x)>.001));
   console.log('PASS',count,'SID chips, independent scopes and mute')
  }finally{e.dispose()}
 }
})().catch(e=>{console.error(e);process.exitCode=1});
