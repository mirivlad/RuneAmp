import type {ChipFrame,ChipSnapshot} from './chip-inspector.ts';
import {chipArguments,normalizeChipSettings,defaultChipSettings} from './chip-control.ts';
import {splitTurboSound,validSinglePT3} from './turbosound.ts';
type WasmAY={memory:WebAssembly.Memory;rr_input:()=>number;rr_output:()=>number;rr_init:(length:number,rate:number,format:number)=>number;rr_render:(n:number)=>number;rr_ended:()=>number;rr_chip_control:(model:number,layout:number,mask:number)=>void;rr_chip_model:()=>number;rr_chip_count:()=>number;rr_chip_inspect:(enabled:number)=>void;rr_chip_registers:()=>number;rr_chip_scope:()=>number};
const worker=self as unknown as {onmessage:(e:MessageEvent)=>void;postMessage:(data:unknown,transfer?:Transferable[])=>void};
let chips:WasmAY[]=[];let inspect=false;let settings=defaultChipSettings();
function applyChipSettings(){chips.forEach((w,i)=>w.rr_chip_control(...chipArguments(settings,i)));}
worker.onmessage=async({data})=>{try{
 if(data.type==='inspect'){inspect=!!data.enabled;return;}
 if(data.type==='chip'){settings=normalizeChipSettings(data.settings);applyChipSettings();return;}
 if(data.type==='init'){
  const file=new Uint8Array(data.file),format=data.format;
  if(!Number.isInteger(format)||format<1||format>13||file.length<16||file.length>(format===3||format===13?131088:format>=10?2*1024*1024:65536))throw Error('Неподдерживаемый размер или формат модуля.');
  const pt3=format===3||format===13,parts=pt3?splitTurboSound(file):undefined;
  if(format===13&&!parts)throw Error('Не найден контейнер 02TS.');
  const modules=parts??[file];
  if(pt3&&modules.some(b=>!validSinglePT3(b)))throw Error('Неподдерживаемый или повреждённый PT3.');
  const wasmUrl=new URL(data.wasmUrl);wasmUrl.searchParams.set("abi",pt3?"5":"4");
  const response=await fetch(wasmUrl);if(!response.ok)throw Error('Модуль проигрывателя не найден.');
  const compiled=await WebAssembly.compile(await response.arrayBuffer());
  chips=[];
  for(const b of modules){
   const instance=await WebAssembly.instantiate(compiled),w=instance.exports as unknown as WasmAY;
   new Uint8Array(w.memory.buffer,w.rr_input(),b.length).set(b);
   const result=w.rr_init(b.length,data.rate,pt3?3:format);
   if(result!==1)throw Error('Не удалось распознать музыкальный модуль.');
   chips.push(w);
  }
  const models=chips.map(w=>w.rr_chip_model());applyChipSettings();worker.postMessage({type:'ready',chips:chips.reduce((n,w)=>n+w.rr_chip_count(),0),models});return;
 }
 if(data.type==='chunk'&&chips.length){
  const frames=4096,mixed=new Float32Array(frames*2);let count=0;
  const telemetry:ChipFrame[]=[];
  // Small blocks only when inspecting, to sample registers at audible times.
  const step=inspect?1024:frames;
  for(let offset=0;offset<frames;offset+=step){
   let length=0;const snapshots:ChipSnapshot[]=[];
   for(const w of chips){
    w.rr_chip_inspect(inspect?1:0);
    const n=w.rr_ended()?0:w.rr_render(Math.min(step,frames-offset));if(n<0||n>step)throw Error('Ошибка декодера.');
    const pcm=new Float32Array(w.memory.buffer,w.rr_output(),n*2);
    for(let i=0;i<pcm.length;i++){if(!Number.isFinite(pcm[i]))throw Error('Ошибка декодирования.');mixed[offset*2+i]+=pcm[i]/chips.length}
    length=Math.max(length,n);
    if(inspect&&w.rr_chip_count()){
     const r=Array.from(new Uint32Array(w.memory.buffer,w.rr_chip_registers(),17));
     // Keep the most recent 512 genuine channel samples in this PCM segment.
     const size=Math.min(n,512),scope=n?new Float32Array(w.memory.buffer,w.rr_chip_scope()+(n-size)*12,size*3).slice():new Float32Array(512*3);
     snapshots.push({kind:'ay',registers:r.slice(0,14),clock:r[14],envelope:r[15],pcmMask:r[16],scope,model:w.rr_chip_model()?'YM2149':'AY-3-8910'});
    }
   }
   count=offset+length;
   if(snapshots.length&&length)telemetry.push({offset:count-1,chips:snapshots});
   if(length<step)break;
  }
  const samples=mixed.slice(0,count*2);
  worker.postMessage({type:'chunk',samples,ended:chips.every(w=>!!w.rr_ended()),telemetry},[samples.buffer,...telemetry.flatMap(f=>f.chips.map(c=>c.scope!.buffer))])
 }
 }catch(e){chips=[];worker.postMessage({type:'error',message:e instanceof Error?e.message:'Ошибка AY.'})}};
