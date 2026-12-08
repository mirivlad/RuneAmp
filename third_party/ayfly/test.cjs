// node third_party/ayfly/test.cjs [directory of real test modules]
// Generated fixtures are intentionally music-free (one test tone).
const fs=require('node:fs'),path=require('node:path'),assert=require('node:assert/strict');
const root=path.resolve(__dirname,'../..'),wasm=fs.readFileSync(path.join(root,'web/public/audio/ayfly.wasm'));
const formats={pt1:1,pt2:2,pt3:3,stp:4,asc:5,as0:6,psc:7,sqt:8,stc:9,psg:10,ym:11,vtx:12};
const frames=100;
function psg(){return Buffer.from([80,83,71,26,...Array(12).fill(0),0,250,1,0,7,62,8,15,...Array(frames).fill(255),253])}
function ym(){const b=Buffer.alloc(4+14*frames);b.write('YM3!');b.fill(250,4,4+frames);b.fill(62,4+7*frames,4+8*frames);b.fill(15,4+8*frames,4+9*frames);b.fill(255,4+13*frames);return b}
// A synthetic LH5 literal-only stream: one canonical single-symbol block
// per run of equal bytes. No external compressor or copyrighted music.
function lhaYM(raw,legacy=false){
 const bits=[];const put=(value,n)=>{for(let i=n-1;i>=0;--i)bits.push((value>>i)&1)};
 for(let i=0;i<raw.length;){let j=i+1;while(j<raw.length&&raw[j]===raw[i]&&j-i<65535)j++;
  put(j-i,16);put(0,5);put(0,5);put(0,9);put(raw[i],9);put(0,4);put(0,4);i=j;
 }
 const compressed=Buffer.alloc(Math.ceil(bits.length/8));for(let i=0;i<bits.length;i++)compressed[i>>3]|=bits[i]<<(7-(i&7));
 const name=Buffer.from('TONE.YM'),off=24+name.length,h=Buffer.alloc(off);
 h[0]=off-2;h.write('-lh5-',2);h.writeUInt32LE(compressed.length,7);h.writeUInt32LE(raw.length,11);h[19]=32;h[20]=0;h[21]=name.length;name.copy(h,22);
 let crc=0;for(const byte of raw){crc^=byte;for(let i=0;i<8;i++)crc=(crc>>>1)^((crc&1)?0xa001:0)}h.writeUInt16LE(crc,off-2);
 for(let i=2;i<off;i++)h[1]=(h[1]+h[i])&255;
 if(legacy){h[0]=h[1]=h[7]=h[8]=120}
 return Buffer.concat([h,compressed,Buffer.from([0])]);
}
function pt2Loop(positions=[0,1],loop=1){
 const pat=132+positions.length,pattern0=pat+12,pattern1=pattern0+4,sample=pattern1+20,ornament=sample+5;
 const b=Buffer.alloc(ornament+9);b[0]=1;b[1]=positions.length;b[2]=loop;
 b.writeUInt16LE(sample,5);b.writeUInt16LE(ornament,67);b.writeUInt16LE(pat,99);
 b.set([...positions,255],131);
 for(let c=0;c<3;c++){b.writeUInt16LE(pattern0,pat+c*2);b.writeUInt16LE(pattern1,pat+6+c*2)}
 b.set([0xe1,0x80,0],pattern0);b.set([0xe1,0x85,0],pattern1);
 b.set([1,0,0xf4,0,0],sample);b.set([1,0,0],ornament);
 return b;
}
async function checkLoop(){
 const {instance}=await WebAssembly.instantiate(wasm),w=instance.exports;
 for(const [positions,loop,expected] of [[[0,1],1,3],[[0,0,0,0,1],4,6],[[0,1],0,4]]){
  const b=pt2Loop(positions,loop);
  new Uint8Array(w.memory.buffer,w.rr_input(),b.length).set(b);assert.equal(w.rr_init(b.length,44100,2),1);
  let n=w.rr_render(16384);assert.equal(w.rr_ended(),1);assert.equal(n,expected*882,'all finite positions plus exactly one terminal loop');
  assert.equal(w.rr_render(16384),0);console.log('PASS PT2 positions/loop',positions,loop,n);
 }
}
function ym3b(loop){const b=Buffer.concat([ym(),Buffer.alloc(4)]);b.write('YM3b');b.writeUInt32LE(loop,b.length-4);return b}
function ym5(loop){const h=Buffer.alloc(37);h.write('YM5!LeOnArD!');h.writeUInt32BE(frames,12);h.writeUInt32BE(1,16);h.writeUInt32BE(2000000,22);h.writeUInt16BE(50,26);h.writeUInt32BE(loop,28);return Buffer.concat([h,ym().subarray(4),Buffer.alloc(2*frames),Buffer.from('End!')])}
// A drum-only stream: all three normal tone/noise channels are silent.
// Test both layouts and both sample encodings independently of musical files.
function drumYM(version,flags,interleaved=true,invalid=false){
 const h=Buffer.alloc(34);h.write('YM'+version+'!LeOnArD!');
 h.writeUInt32BE(frames,12);h.writeUInt32BE(flags|(interleaved?1:0),16);
 h.writeUInt16BE(1,20);h.writeUInt32BE(2000000,22);h.writeUInt16BE(50,26);
 const sample=Buffer.alloc(512);
 for(let i=0;i<sample.length;i++)sample[i]=flags&4?(i%32<16?15:0):(i%32<16?100:156);
 const size=Buffer.alloc(4);size.writeUInt32BE(invalid?0xffffffff:sample.length);
 const r=Buffer.alloc(frames*16);
 for(let f=0;f<frames;f++){
  const put=(reg,v)=>r[interleaved?reg*frames+f:f*16+reg]=v;
  put(7,63);put(13,255);
  if(f%5===0){
   if(version===5){put(3,0x10);put(8,0x20);put(15,100)}
   else{put(1,0x50);put(6,0x20);put(14,100)}
  }
 }
 return Buffer.concat([h,size,sample,Buffer.alloc(3),r,Buffer.from('End!')]);
}
function drumYM2(){
 const b=Buffer.alloc(4+frames*14);b.write('YM2!');
 b.fill(63,4+7*frames,4+8*frames);b.fill(255,4+13*frames);
 for(let f=0;f<frames;f+=5){b[4+10*frames+f]=128;b[4+12*frames+f]=60;}
 return b;
}
async function decode(data,fmt,{seconds=3,valid=true,full=false}={}){
 const {instance}=await WebAssembly.instantiate(fmt===3?fs.readFileSync(path.join(root,'web/public/audio/pt3.wasm')):wasm);
 const w=instance.exports;new Uint8Array(w.memory.buffer,w.rr_input(),data.length).set(data);
 if(!valid){try{assert.notEqual(w.rr_init(data.length,44100,fmt),1)}catch(e){if(!(e instanceof WebAssembly.RuntimeError))throw e}return}
 assert.equal(w.rr_init(data.length,44100,fmt),1);let samples=0,energy=0;
 const limit=44100*(full?1801:seconds);
 while(samples<limit&&!w.rr_ended()){
  const n=w.rr_render(16384);assert(n>=0&&n<=16384);assert(n||w.rr_ended());const pcm=new Float32Array(w.memory.buffer,w.rr_output(),n*2);
  for(const v of pcm){assert(Number.isFinite(v));energy+=v*v}samples+=n;
 }
 assert(samples>44100,'too short');assert(energy/samples>1e-6,'silent');
 if(full)assert.equal(w.rr_ended(),1,'did not finish');
 return {seconds:(samples/44100).toFixed(2),rms:Math.sqrt(energy/(samples*2)).toFixed(4),ended:!!w.rr_ended()};
}
(async()=>{
 for(const [name,b,fmt] of [['PSG tone',psg(),10],['YM3 tone',ym(),11]]){const r=await decode(b,fmt,{full:true});assert.equal(Number(r.seconds),2);console.log('PASS',name,r)}
 for(const legacy of [false,true]){const packed=lhaYM(ym(),legacy);const r=await decode(packed,11,{full:true});assert.equal(r.seconds,'2.00');console.log('PASS LH5 YM',legacy?'legacy xx':'standard',r);
  if(legacy){const broken=Buffer.from(packed);broken[24+broken[21]-2]^=1;await decode(broken,11,{valid:false});await decode(packed.subarray(0,packed.length-2),11,{valid:false})}
 }
 for(const [label,b,expected] of [
  ['YM3b middle loop',ym3b(25),3.5],['YM3b full loop',ym3b(0),4],
  ['YM3b invalid loop',ym3b(999),2],['YM5 explicit loop',ym5(25),3.5],
  ['YM5 ambiguous zero',ym5(0),2],['YM5 invalid loop',ym5(999),2],
 ]){const r=await decode(b,11,{full:true});assert.equal(Number(r.seconds),expected,label);console.log('PASS',label,r)}
 for(const [label,b] of [
  ['YM2 built-in drums',drumYM2()],
  ['YM5 embedded drums unsigned',drumYM(5,0)],
  ['YM6 embedded drums signed',drumYM(6,2,false)],
  ['YM6 embedded drums 4-bit',drumYM(6,4)]
 ]){const r=await decode(b,11,{full:true});assert.equal(Number(r.seconds),2,label);assert(Number(r.rms)>.005,label+' drum signal missing');console.log('PASS',label,r)}
 await decode(drumYM(6,0,true,true),11,{valid:false});
 await checkLoop();
 for(const fmt of Object.values(formats).filter(n=>n!==3))await decode(Buffer.alloc(16),fmt,{valid:false});
 const args=process.argv.slice(2);if(args.length){for(const name of fs.readdirSync(args[0])){const fmt=formats[path.extname(name).slice(1).toLowerCase()];if(!fmt)continue;console.log('PASS',name,await decode(fs.readFileSync(path.join(args[0],name)),fmt,{seconds:10,full:args.includes('--full')}))}}
 console.log('AY decoder tests passed');
})().catch(e=>{console.error(e);process.exitCode=1});
