const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path');
const {toneMOD}=require('./tracker-fixture.cjs');
(async()=>{
 const {default:init}=await import('../public/audio/openmpt/libopenmpt.js');const m=await init();
 function verify(bytes,label){
  const ptr=m._malloc(bytes.length);let mod=0,buf=0;
  try{
   m.HEAPU8.set(bytes,ptr);mod=m._openmpt_module_create_from_memory(ptr,bytes.length,0,0,0);
   assert.ok(mod,label+' rejected');m._openmpt_module_set_repeat_count(mod,0);
   const duration=m._openmpt_module_get_duration_seconds(mod);
   assert.ok(duration>1&&Number.isFinite(duration),label+' duration');
   buf=m._malloc(16384*8);let total=0,energy=0;
   for(let j=0;j<20;j++){const n=m._openmpt_module_read_interleaved_float_stereo(mod,44100,16384,buf);assert(n>=0&&n<=16384);if(!n)break;const pcm=m.HEAPF32.subarray(buf/4,buf/4+n*2);for(const v of pcm){assert(Number.isFinite(v));energy+=v*v}total+=n}
   assert.ok(total>44100&&energy/total>1e-8,label+' silent');
   const pos=m._openmpt_module_set_position_seconds(mod,duration/2);assert.ok(Math.abs(pos-duration/2)<2,label+' seek');
   assert.ok(m._openmpt_module_read_interleaved_float_stereo(mod,44100,16384,buf)>0);
   console.log('PASS',label,{duration:duration.toFixed(2),rms:Math.sqrt(energy/(total*2)).toFixed(4),seek:pos.toFixed(2)});
  }finally{if(mod)m._openmpt_module_destroy(mod);if(buf)m._free(buf);m._free(ptr)}
 }
 verify(toneMOD(),'31-sample MOD');verify(toneMOD(true),'15-sample Soundtracker');
 // ProTracker E60/E63 is a finite musical pattern loop, B00 is an
 // unconditional backward order jump. Both are handled by libopenmpt.
 function renderLoopFixture(kind){
  const b=toneMOD(),head=1084;
  if(kind==='finite'){b[head+2]=0x1e;b[head+3]=0x60;b[head+3*16+2]=0x0e;b[head+3*16+3]=0x63;}
  if(kind==='infinite'){b[head+3*16+2]=0x0b;b[head+3*16+3]=0;}
  const ptr=m._malloc(b.length);let mod=0,buf=0;
  try{
   m.HEAPU8.set(b,ptr);mod=m._openmpt_module_create_from_memory(ptr,b.length,0,0,0);assert(mod);
   m._openmpt_module_set_repeat_count(mod,0);
   buf=m._malloc(16384*8);let total=0,ended=false;
   while(total<44100*30){const n=m._openmpt_module_read_interleaved_float_stereo(mod,44100,16384,buf);assert(n>=0&&n<=16384);total+=n;if(n<16384){ended=true;break}}
   assert(ended,kind+' did not terminate');return total/44100;
  }finally{if(mod)m._openmpt_module_destroy(mod);if(buf)m._free(buf);m._free(ptr)}
 }
 const plain=renderLoopFixture('normal'),finite=renderLoopFixture('finite'),infinite=renderLoopFixture('infinite');
 assert(Math.abs(finite-plain-1.44)<.03,'finite E63 must add all three extra passes');
 assert(infinite<1,'B00 must terminate without globally replaying the module');
 console.log('PASS MOD finite/infinite pattern loops',{plain,finite,infinite});

 const bytes=Buffer.alloc(64),ptr=m._malloc(bytes.length);m.HEAPU8.set(bytes,ptr);assert.equal(m._openmpt_module_create_from_memory(ptr,bytes.length,0,0,0),0);m._free(ptr);
 if(process.argv[2])for(const f of fs.readdirSync(process.argv[2]))verify(fs.readFileSync(path.join(process.argv[2],f)),f);
 console.log('libopenmpt decoder tests passed');
})().catch(e=>{console.error(e);process.exitCode=1});
