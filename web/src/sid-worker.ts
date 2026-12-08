import type {SidAudioEngine} from 'libsidplayfp-wasm';
import {sidHeader,sidLimit} from './sid-format.ts';
const worker=self as unknown as {onmessage:(e:MessageEvent)=>void;postMessage:(data:unknown,transfer?:Transferable[])=>void};
let engine:SidAudioEngine|undefined,remaining=0,rate=44100,busy=false;
worker.onmessage=async({data})=>{
 if(busy)return;busy=true;
 const token=data.token;
 try{
  if(data.type==='init'){
   const bytes=new Uint8Array(data.file),header=sidHeader(bytes);
   if(!header||!Number.isInteger(data.rate)||data.rate<22050||data.rate>192000)throw Error('Некорректный SID или частота дискретизации');
   const song=data.song??header.defaultSong;
   if(!Number.isInteger(song)||song<1||song>header.songs)throw Error('Некорректный подтрек SID');
   rate=data.rate;
   const {SidAudioEngine:Engine}=await import(/* @vite-ignore */ data.wasmUrl) as typeof import('libsidplayfp-wasm');
   engine=new Engine({engine:'residfp',sampleRate:rate,stereo:true});
   await engine.loadSidBuffer(bytes,song-1);
   const info=engine.getTuneInfo();
   if(!info||info.currentSong!==song||engine.getChannels()!==2||engine.getSampleRate()!==rate)throw Error('SID не запустился с заданными параметрами');
   const duration=sidLimit(data.limit);
   remaining=duration*rate;
   worker.postMessage({type:'ready',duration,pos:0,token});return;
  }
  if(data.type==='chunk'&&engine){
   const frames=Math.min(4096,remaining);
   const pcm=frames?await engine.renderFrames(frames):new Int16Array(0);
   if(pcm.length%2||pcm.length>frames*2||(!pcm.length&&frames))throw Error('SID не вернул PCM (возможно, требуются ROM C64)');
   remaining-=pcm.length/2;
   const samples=Float32Array.from(pcm,x=>x/32768),ended=remaining===0||pcm.length<frames*2;
   worker.postMessage({type:'chunk',samples,ended,token},[samples.buffer]);
   if(ended){engine.dispose();engine=undefined}
  }
 }catch(e){engine?.dispose();engine=undefined;worker.postMessage({type:'error',message:e instanceof Error?e.message:'Ошибка SID',token})}
 finally{busy=false}
};
