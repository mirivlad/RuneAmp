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
function pt2Loop(){
 const b=Buffer.alloc(184);b[0]=1;b[1]=2;b[2]=1;
 b.writeUInt16LE(170,5);b.writeUInt16LE(175,67);b.writeUInt16LE(134,99);
 b.set([0,1,255],131);
 for(let c=0;c<3;c++){b.writeUInt16LE(146,134+c*2);b.writeUInt16LE(150,140+c*2)}
 b.set([0xe1,0x80,0],146);b.set([0xe1,0x85,0],150);
 b.set([1,0,0xf4,0,0],170);b.set([1,0,0],175);
 return b;
}
async function checkLoop(){
 const {instance}=await WebAssembly.instantiate(wasm),w=instance.exports,b=pt2Loop();
 new Uint8Array(w.memory.buffer,w.rr_input(),b.length).set(b);assert.equal(w.rr_init(b.length,44100,2),1);
 let n=w.rr_render(16384);assert.equal(w.rr_ended(),1);assert.equal(n,3*882,'two positions plus one repeat of the second position');
 assert.equal(w.rr_render(16384),0);console.log('PASS PT2 author-loop limit',n);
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
 await checkLoop();
 for(const fmt of Object.values(formats).filter(n=>n!==3))await decode(Buffer.alloc(16),fmt,{valid:false});
 const args=process.argv.slice(2);if(args.length){for(const name of fs.readdirSync(args[0])){const fmt=formats[path.extname(name).slice(1).toLowerCase()];if(!fmt)continue;console.log('PASS',name,await decode(fs.readFileSync(path.join(args[0],name)),fmt,{seconds:10,full:args.includes('--full')}))}}
 console.log('AY decoder tests passed');
})().catch(e=>{console.error(e);process.exitCode=1});
