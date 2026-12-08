import {ayFormats,formatOf,maxAYSize,aySynthesisRate} from './ay-format.ts';
import {maxSIDSize} from './sid-format.ts';
import {maxTrackerSize} from './tracker.ts';

export type AuditTrack={id:string;name:string;path:string;source:string;format:string;mode:string;size:number;song?:number;defaultSong?:number;sidSeconds?:number};
export type AuditResult={seconds:number;rms:number};
export function auditSelection<T extends AuditTrack>(tracks:T[],all:boolean):T[]{
 const sorted=tracks.slice().sort((a,b)=>a.id.localeCompare(b.id));
 if(all)return sorted;
 const counts=new Map<string,number>();
 return sorted.filter(t=>{const n=counts.get(t.format)??0;if(n>=40)return false;counts.set(t.format,n+1);return true});
}
function workerRequest(w:Worker,data:unknown,signal:AbortSignal,transfer:Transferable[]=[]):Promise<any>{
 return new Promise((resolve,reject)=>{
  const finish=(error?:unknown,result?:unknown)=>{clearTimeout(timer);signal.removeEventListener('abort',cancel);w.onmessage=null;w.onerror=null;error?reject(error):resolve(result)};
  const cancel=()=>finish(new DOMException('Проверка остановлена','AbortError'));
  const timer=window.setTimeout(()=>finish(Error('Декодер не ответил')),8000);
  if(signal.aborted){cancel();return}
  signal.addEventListener('abort',cancel,{once:true});
  w.onerror=()=>finish(Error('Ошибка worker декодера'));
  w.onmessage=({data})=>data.type==='error'?finish(Error(data.message)):finish(undefined,data);
  try{w.postMessage(data,transfer)}catch(e){finish(e)}
 });
}
async function boundedFile(t:AuditTrack,limit:number,signal:AbortSignal){
 const r=await fetch('/api/media/'+encodeURIComponent(t.id),{signal});
 if(!r.ok)throw Error('Файл недоступен: HTTP '+r.status);
 if(Number(r.headers.get('Content-Length'))>limit)throw Error('Файл превышает лимит декодера');
 if(!r.body)throw Error('Нет данных файла');
 const reader=r.body.getReader(),chunks:Uint8Array[]=[];let total=0;
 try{while(true){const {done,value}=await reader.read();if(done)break;total+=value.length;if(total>limit)throw Error('Файл превышает лимит декодера');chunks.push(value)}}
 finally{await reader.cancel().catch(()=>{});reader.releaseLock()}
 const file=new Uint8Array(total);let off=0;for(const c of chunks){file.set(c,off);off+=c.length}return file.buffer;
}
export async function auditTrack(t:AuditTrack,signal:AbortSignal):Promise<AuditResult>{
 if(t.mode!=='sid'&&t.mode!=='ay'&&(t.mode!=='module'||t.size>maxTrackerSize)){
  const r=await fetch('/api/admin/check-audio/'+encodeURIComponent(t.id),{method:'POST',headers:{'X-RuneAmp-Request':'1'},signal});
  const data=await r.json();if(!r.ok)throw Error((r.status===503?'Проверка пропущена: ':'')+(data.error??'HTTP '+r.status));return data as AuditResult;
 }
 const isSID=t.mode==='sid',isAY=t.mode==='ay',fmt=formatOf(t.name);
 if(isAY&&!fmt)throw Error('Неизвестный формат AY');
 const rate=isAY?aySynthesisRate(fmt!,44100):44100;
 const file=await boundedFile(t,isSID?maxSIDSize:isAY?maxAYSize(fmt!):maxTrackerSize,signal);
 const worker=isSID?new Worker(new URL('./sid-worker.ts',import.meta.url),{type:'module'}):isAY?new Worker(new URL('./pt3-worker.ts',import.meta.url),{type:'module'}):new Worker(new URL('./tracker-worker.ts',import.meta.url),{type:'module'});
 try{
  const wasmUrl=new URL(import.meta.env.BASE_URL+'audio/'+(isAY?(fmt==='pt3'||fmt==='ts'?'pt3':'ayfly')+'.wasm':isSID?'sid-v3/index.js':'openmpt/libopenmpt.js'),document.baseURI).href;
  const ready=await workerRequest(worker,{type:'init',file,rate,format:isAY?ayFormats[fmt!]:undefined,wasmUrl,position:0,token:1,song:t.song??t.defaultSong,limit:t.sidSeconds},signal,[file]);
  if(ready.type!=='ready')throw Error('Декодер не запустился');
  let count=0,energy=0;
  while(count<rate*6){
   const data=await workerRequest(worker,{type:'chunk',token:1},signal),samples=data.samples;
   if(data.type!=='chunk'||!(samples instanceof Float32Array)||samples.length%2)throw Error('Неверные данные PCM');
   const n=Math.min(samples.length,rate*6-count);
   for(let i=0;i<n;i++){const v=samples[i];if(!Number.isFinite(v))throw Error('Некорректные данные PCM');energy+=v*v}count+=n;
   if(data.ended)break;if(!samples.length)throw Error('Декодер не вернул PCM');
  }
  if(!count)throw Error('Декодер не вернул PCM');
  return {seconds:count/2/rate,rms:Math.sqrt(energy/count)};
 }finally{worker.terminate()}
}
