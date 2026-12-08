const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path');
const wasm=fs.readFileSync(path.resolve(__dirname,'../public/audio/ayfly.wasm'));
const sample=Buffer.from(Array.from({length:400},(_,i)=>Math.round(128+100*Math.sin(i/8))));
function mix(bad=false){const h=Buffer.alloc(36);h.write('MIX1LeOnArD!');h.writeUInt32BE(sample.length,16);h.writeUInt32BE(1,20);h.writeUInt32BE(bad?sample.length+4:sample.length,28);h.writeUInt16BE(4,32);h.writeUInt16BE(800,34);return Buffer.concat([h,Buffer.alloc(3),sample])}
function ymt(version,interleaved,loop=0,bad=false){
 const h=Buffer.alloc(30);h.write('YMT'+version+'LeOnArD!');h.writeUInt16BE(1,12);h.writeUInt16BE(50,14);h.writeUInt32BE(100,16);h.writeUInt32BE(loop,20);h.writeUInt16BE(1,24);h.writeUInt32BE(interleaved?1:0,26);
 const s=Buffer.alloc(version===2?6:2);s.writeUInt16BE(sample.length);if(version===2)s.writeUInt16BE(100,2);
 const r=Buffer.alloc(400);
 for(let f=0;f<100;f++){const put=(i,v)=>r[interleaved?i*100+f:f*4+i]=v;put(0,f===0?(bad?1:0):255);put(1,127);put(2,3);put(3,32)}
 return Buffer.concat([h,Buffer.alloc(3),s,sample,r,Buffer.from('End!')])
}
function sinus(){
 const h=Buffer.alloc(37);h.write('YM6!LeOnArD!');h.writeUInt32BE(100,12);h.writeUInt32BE(1,16);h.writeUInt32BE(2000000,22);h.writeUInt16BE(50,26);
 const r=Buffer.alloc(1600);r.fill(0x90,100,200);r.fill(0x20,600,700);r.fill(63,700,800);r.fill(15,800,900);r.fill(255,1300,1400);r.fill(100,1400,1500);
 return Buffer.concat([h,r,Buffer.from('End!')])
}
async function check(b,seconds,chips){
 const {instance}=await WebAssembly.instantiate(wasm),w=instance.exports;new Uint8Array(w.memory.buffer,w.rr_input(),b.length).set(b);
 if(seconds===0){assert.notEqual(w.rr_init(b.length,64000,11),1);return}
 assert.equal(w.rr_init(b.length,64000,11),1);assert.equal(w.rr_chip_count(),chips);let n=0,e=0;
 while(!w.rr_ended()&&n<64000*10){const q=w.rr_render(4096);for(const x of new Float32Array(w.memory.buffer,w.rr_output(),q*2)){assert(Number.isFinite(x));e+=x*x}n+=q;}
 assert.equal(w.rr_ended(),1);assert(Math.abs(n/64000-seconds)<.01,n/64000+' vs '+seconds);assert(e/n>.00001);
}
(async()=>{
 await check(mix(),2,0);await check(mix(true),0,0);
 await check(ymt(1,true),2,0);await check(ymt(2,false,25),3.5,0);await check(ymt(2,true,0,true),0,0);
 await check(sinus(),2,1);console.log('PASS MIX1, YMT1/YMT2 layouts, finite repeats, terminal loop, invalid bounds and Sinus-SID PCM')
})().catch(e=>{console.error(e);process.exitCode=1});
