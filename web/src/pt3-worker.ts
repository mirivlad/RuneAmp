import {chipArguments,normalizeChipSettings,defaultChipSettings} from './chip-control.ts';
import {splitTurboSound,validSinglePT3} from './turbosound.ts';
type WasmAY={memory:WebAssembly.Memory;rr_input:()=>number;rr_output:()=>number;rr_init:(length:number,rate:number,format:number)=>number;rr_render:(n:number)=>number;rr_ended:()=>number;rr_chip_control:(model:number,layout:number,mask:number)=>void;rr_chip_model:()=>number;rr_chip_count:()=>number};
const worker=self as unknown as {onmessage:(e:MessageEvent)=>void;postMessage:(data:unknown,transfer?:Transferable[])=>void};
let chips:WasmAY[]=[];let settings=defaultChipSettings();
function applyChipSettings(){chips.forEach((w,i)=>w.rr_chip_control(...chipArguments(settings,i)));}
worker.onmessage=async({data})=>{try{
 if(data.type==='chip'){settings=normalizeChipSettings(data.settings);applyChipSettings();return;}
 if(data.type==='init'){
  const file=new Uint8Array(data.file),format=data.format;
  if(!Number.isInteger(format)||format<1||format>13||file.length<16||file.length>(format===3||format===13?131088:format>=10?2*1024*1024:65536))throw Error('Неподдерживаемый размер или формат модуля.');
  const pt3=format===3||format===13,parts=pt3?splitTurboSound(file):undefined;
  if(format===13&&!parts)throw Error('Не найден контейнер 02TS.');
  const modules=parts??[file];
  if(pt3&&modules.some(b=>!validSinglePT3(b)))throw Error('Неподдерживаемый или повреждённый PT3.');
  const wasmUrl=new URL(data.wasmUrl);wasmUrl.searchParams.set("abi","3");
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
  for(const w of chips){
   if(w.rr_ended())continue;
   const n=w.rr_render(frames);if(n<0||n>frames)throw Error('Ошибка декодера.');
   const pcm=new Float32Array(w.memory.buffer,w.rr_output(),n*2);
   for(let i=0;i<pcm.length;i++){if(!Number.isFinite(pcm[i]))throw Error('Ошибка декодирования.');mixed[i]+=pcm[i]/chips.length}
   count=Math.max(count,n);
  }
  const samples=mixed.slice(0,count*2);
  worker.postMessage({type:'chunk',samples,ended:chips.every(w=>!!w.rr_ended())},[samples.buffer])
 }
 }catch(e){chips=[];worker.postMessage({type:'error',message:e instanceof Error?e.message:'Ошибка AY.'})}};
