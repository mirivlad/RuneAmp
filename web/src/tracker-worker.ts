// A dedicated worker keeps libopenmpt parsing and decoding off the UI/audio thread.
type OpenMPT={
 HEAPU8:Uint8Array;HEAPF32:Float32Array;
 _malloc:(size:number)=>number;_free:(ptr:number)=>void;
 _openmpt_module_create_from_memory:(p:number,n:number,l:number,u:number,c:number)=>number;
 _openmpt_module_destroy:(p:number)=>void;
 _openmpt_module_set_repeat_count:(p:number,n:number)=>number;
 _openmpt_module_get_duration_seconds:(p:number)=>number;
 _openmpt_module_set_position_seconds:(p:number,s:number)=>number;
 _openmpt_module_read_interleaved_float_stereo:(p:number,r:number,n:number,b:number)=>number;
};
const worker=self as unknown as {onmessage:(e:MessageEvent)=>void;postMessage:(data:unknown,transfer?:Transferable[])=>void};
let m:OpenMPT|undefined,mod=0,buf=0,rate=44100,duration=0;
worker.onmessage=async({data})=>{try{
 const token=data.token;
 if(data.type==='init'){
  const file=new Uint8Array(data.file);
  if(!file.length||file.length>32*1024*1024||!Number.isInteger(data.rate)||data.rate<22050||data.rate>192000)throw Error('Неподдерживаемый размер трекерного модуля');
  const {default:init}=await import(/* @vite-ignore */ data.wasmUrl);
  m=await init() as OpenMPT;rate=data.rate;
  const ptr=m._malloc(file.length);if(!ptr)throw Error('Недостаточно памяти');
  try{m.HEAPU8.set(file,ptr);mod=m._openmpt_module_create_from_memory(ptr,file.length,0,0,0)}finally{m._free(ptr)}
  if(!mod)throw Error('Не удалось распознать трекерный модуль');
  // Never request a global replay: libopenmpt honors finite pattern loops and
  // terminates its detected infinite loops at song end.
  m._openmpt_module_set_repeat_count(mod,0);
  duration=m._openmpt_module_get_duration_seconds(mod);
  if(!Number.isFinite(duration)||duration<=0)throw Error('Некорректная длительность модуля');
  buf=m._malloc(16384*2*4);if(!buf)throw Error('Недостаточно памяти');
  const pos=data.position>0?m._openmpt_module_set_position_seconds(mod,Math.min(data.position,Math.max(0,duration-.1))):0;
  worker.postMessage({type:'ready',duration,pos,token});return;
 }
 if(!m||!mod||!buf)return;
 if(data.type==='seek'){
  const pos=m._openmpt_module_set_position_seconds(mod,Math.max(0,Math.min(duration-.1,data.position)));
  worker.postMessage({type:'seeked',pos,token});return;
 }
 if(data.type==='chunk'){
  const n=m._openmpt_module_read_interleaved_float_stereo(mod,rate,16384,buf);
  if(!Number.isInteger(n)||n<0||n>16384)throw Error('Ошибка декодирования');
  const samples=m.HEAPF32.slice(buf/4,buf/4+n*2);
  if(samples.some(v=>!Number.isFinite(v)))throw Error('Некорректные данные PCM');
  worker.postMessage({type:'chunk',samples,ended:n<16384,token},[samples.buffer]);
 }
}catch(e){
 if(m){if(mod)m._openmpt_module_destroy(mod);if(buf)m._free(buf)}mod=buf=0;
 worker.postMessage({type:'error',message:e instanceof Error?e.message:'Ошибка libopenmpt',token:data.token});
}};
