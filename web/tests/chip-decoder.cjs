const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path');
const {tonePT3,tonePSG,toneYM}=require('./chip-fixture.cjs');
const root=path.join(__dirname,'../public/audio');
async function engine(name,bytes,format,rate=44100){
 const {instance}=await WebAssembly.instantiate(fs.readFileSync(path.join(root,name+'.wasm'))),w=instance.exports;
 new Uint8Array(w.memory.buffer,w.rr_input(),bytes.length).set(bytes);
 assert.equal(w.rr_init(bytes.length,rate,format),1);
 return w;
}
function render(w,n=16384){assert.equal(w.rr_render(n),n);return Float32Array.from(new Float32Array(w.memory.buffer,w.rr_output(),n*2))}
function rms(p,c){let e=0;for(let i=c;i<p.length;i+=2)e+=p[i]*p[i];return Math.sqrt(e/(p.length/2))}
(async()=>{
 for(const [name,bytes,format,native] of [['pt3',tonePT3(),3,0],['ayfly',tonePSG(),10,0],['ayfly',toneYM(),11,1]]){
  const w=await engine(name,bytes,format),reference=await engine(name,bytes,format);
  assert.equal(w.rr_chip_model(),native);
  const a=render(w),b=render(reference);assert.deepEqual(a,b);assert(rms(a,0)>.005,name+' initial tone');
  w.rr_chip_control(0,0,7);render(w);const silence=render(w);assert(Math.max(rms(silence,0),rms(silence,1))<.00001,name+' muted');
  render(reference);render(reference);
  w.rr_chip_control(0,0,0);render(w);render(reference);
  const resumed=render(w),ref=render(reference);
  assert.deepEqual(resumed,ref,name+' mute did not alter playback time or oscillator state');
  w.rr_chip_control(2,6,0);render(w);const mono=render(w);
  assert.equal(w.rr_chip_model(),1);assert(rms(mono,0)>.005);assert.equal(rms(mono,0),rms(mono,1));
  w.rr_chip_control(1,0,0);assert.equal(w.rr_chip_model(),0);
  w.rr_chip_control(0,0,0);assert.equal(w.rr_chip_model(),native);
  w.rr_chip_control(99,99,99);assert.equal(w.rr_chip_model(),native);
  console.log('PASS',name,format,'live mute, no reset, mono, model override and auto');
 }
 const w=await engine('ayfly',tonePSG(),10);
 for(const layout of [0,1,2,3,4,5,6]){
  w.rr_chip_control(0,layout,0);render(w);const p=render(w),l=rms(p,0),r=rms(p,1);
  const expected=[9,9,1,1/9,1,1/9,1][layout];assert(Math.abs(l/r-expected)<.01,'pan '+layout+' '+l/r);
 }
 console.log('PASS all seven stereo layouts');
 // PT3 author loops must not replay the piece inside a playlist item.
 // Use a generated one-pattern module; exact note/tick count is independent
 // of the player loop pointer. The previous binary rendered it twice.
 for(const loop of [0,1,255]){
  const b=tonePT3();b[100]=1;b[102]=loop;
  // Three note rows at one tick each, then pattern terminator.
  for(let c=0;c<3;c++){const p=240+c*100;b.set([0xb1,1,0xd1,0xcf,0x50+24+c*7,0xd0,0xd0,0],p)}
  const w=await engine('pt3',b,3);
  const n=w.rr_render(16384);
  assert.equal(w.rr_ended(),1);
  assert.equal(n,3*882,'one finite pass, even with author loop '+loop);
  assert.equal(w.rr_render(4096),0,'no samples after end');
  assert.equal(w.rr_init(b.length,44100,3),1,'same engine can restart explicitly');
  assert.equal(w.rr_ended(),0);
  assert.equal(w.rr_render(16384),n,'explicit repeat remains possible');
 }
 console.log('PASS PT3 first loop boundary and explicit restart');

})().catch(e=>{console.error(e);process.exitCode=1});
