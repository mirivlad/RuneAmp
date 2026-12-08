import {sidMuted,type ChipFrame,type ChipSnapshot} from './chip-inspector.ts';
import type {SidAudioEngine} from 'libsidplayfp-wasm';
import {sidHeader,sidLimit} from './sid-format.ts';
const worker=self as unknown as {onmessage:(e:MessageEvent)=>void;postMessage:(data:unknown,transfer?:Transferable[])=>void};
type InspectorSID=SidAudioEngine & {runeSetInspect(enabled:boolean):void;runeGetScope(sid:number):Float32Array|null};
let engine:InspectorSID|undefined,remaining=0,rate=44100,busy=false;
let inspect=false,appliedInspect=false,muted=sidMuted([]),applied=sidMuted([]),chipCount=0,clock=985248,models:string[]=[];
function applyMute(){if(!engine)return;for(let i=0;i<chipCount*3;i++)if(muted[i]!==applied[i]){engine.mute(Math.floor(i/3),i%3,muted[i]);applied[i]=muted[i]}}
worker.onmessage=async({data})=>{
 if(data.type==='inspect'){inspect=!!data.enabled;return}
 if(data.type==='sid-mute'){muted=sidMuted(data.muted);return}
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
   engine=new Engine({engine:'residfp',sampleRate:rate,stereo:true}) as InspectorSID;
   await engine.loadSidBuffer(bytes,song-1);
   const info=engine.getTuneInfo();
   if(!info||info.currentSong!==song||engine.getChannels()!==2||engine.getSampleRate()!==rate)throw Error('SID не запустился с заданными параметрами');
   const duration=sidLimit(data.limit);
   remaining=duration*rate;
   chipCount=Math.max(0,Math.min(3,engine.getInstalledSids()));models=info.sidModels??[];
   // The tune's clock indication is used for nominal oscillator frequency.
   clock=String(info.clock).toLowerCase()==='ntsc'?1022727:985248;
   muted=sidMuted(data.muted??muted);applied=sidMuted([]);appliedInspect=false;applyMute();
   worker.postMessage({type:'ready',duration,pos:0,token,chips:chipCount,models});return;
  }
  if(data.type==='chunk'&&engine){
   applyMute();
   const inspecting=inspect;
   if(inspecting!==appliedInspect){engine.runeSetInspect(inspecting);appliedInspect=inspecting}
   const frames=Math.min(4096,remaining),samples=new Float32Array(frames*2);
   const telemetry:ChipFrame[]=[];let count=0;
   // At most one sample snapshot per 1024 PCM frames while CHIP is open.
   const step=inspecting?1024:4096;
   while(count<frames){
    const requested=Math.min(step,frames-count),pcm=await engine.renderFrames(requested);
    if(pcm.length%2||pcm.length>requested*2||(!pcm.length&&requested))throw Error('SID не вернул PCM (возможно, требуются ROM C64)');
    for(let i=0;i<pcm.length;i++)samples[count*2+i]=pcm[i]/32768;
    count+=pcm.length/2;remaining-=pcm.length/2;
    if(inspecting&&pcm.length){
     const snapshots:ChipSnapshot[]=[];
     for(let c=0;c<chipCount;c++){
      const r=engine.getSidStatus(c),scope=engine.runeGetScope(c);
      if(r)snapshots.push({kind:'sid',registers:Array.from(r).slice(0,25),clock,model:models[c],scope:scope??undefined});
     }
     if(snapshots.length)telemetry.push({offset:count-1,chips:snapshots});
    }
    if(pcm.length<requested*2)break;
   }
   const result=count===frames?samples:samples.slice(0,count*2),ended=remaining===0||count<frames;
   worker.postMessage({type:'chunk',samples:result,ended,token,telemetry},[result.buffer,...telemetry.flatMap(f=>f.chips.flatMap(c=>c.scope?[c.scope.buffer]:[]))]);
   if(ended){engine.dispose();engine=undefined}
  }
 }catch(e){engine?.dispose();engine=undefined;worker.postMessage({type:'error',message:e instanceof Error?e.message:'Ошибка SID',token})}
 finally{busy=false}
};
