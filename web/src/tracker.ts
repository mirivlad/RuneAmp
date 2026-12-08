import {ChipTimeline,sidMuted} from './chip-inspector.ts';
import {maxSIDSize,sidLimit} from './sid-format.ts';
import {AudioEffects,flat,type EQSettings} from './equalizer.ts';
export const trackerFormats=['mod','xm','s3m','it','mptm','med','stm','mtm','669','ult','far','m15','nst','stk'] as const;
export const maxTrackerSize=32*1024*1024;
export class TrackerMusic{
 readonly analyser:AnalyserNode;duration=NaN;chipCount=0;chipModels:string[]=[];private timeline=new ChipTimeline();private inspect=false;private muted=sidMuted([]);
 private effects:AudioEffects;private gain:GainNode;private worker?:Worker;
 private nodes=new Set<AudioBufferSourceNode>();private spectrum=new Uint8Array(1024);
 private next=0;private started=0;private base=0;private token=0;private timer?:number;
 private ready=false;private pending=false;private ended=false;private paused=false;private eq=flat();private lastVolume=-1;
 constructor(private ctx:AudioContext,private status:(s:string)=>void,private complete:()=>void,private failure:(reason:string)=>void,private sid?:{song:number,limit?:number}){
  this.gain=ctx.createGain();this.effects=new AudioEffects(ctx);this.analyser=this.effects.analyser;
  this.gain.connect(this.effects.input);this.effects.update(this.eq,1,true);this.gain.gain.value=0;
 }
 get chipSnapshot(){return this.timeline.at(this.ctx.currentTime)}
 setChipInspect(value:boolean){if(!this.sid||value===this.inspect)return;this.inspect=value;if(!value)this.timeline.clear();this.worker?.postMessage({type:'inspect',enabled:value})}
 setSIDMuted(value:unknown){this.muted=sidMuted(value);if(this.sid)this.worker?.postMessage({type:'sid-mute',muted:this.muted})}
 get seconds(){return Math.min(Number.isFinite(this.duration)?this.duration:Infinity,this.base+(this.started?Math.max(0,Math.min(this.next,this.ctx.currentTime)-this.started):0))}
 get levels(){this.analyser.getByteFrequencyData(this.spectrum);return this.spectrum}
 get seekable(){return !this.sid&&Number.isFinite(this.duration)&&this.ready&&!this.ended}
 private clearWatch(){if(this.timer!==undefined)window.clearTimeout(this.timer);this.timer=undefined}
 private watch(){this.clearWatch();this.timer=window.setTimeout(()=>this.fail('Декодер не ответил'),8000)}
 private flush(){for(const n of this.nodes){try{n.stop()}catch{}n.disconnect()}this.nodes.clear();this.next=this.started=0}
 private fail(message:string){this.stop();this.status(message);this.failure(message)}
 async load(file:File,position=0){
  if(!file.size||file.size>(this.sid?maxSIDSize:maxTrackerSize)){this.fail('Трекерный файл слишком большой');return}
  const w=this.sid?new Worker(new URL('./sid-worker.ts',import.meta.url),{type:'module'}):new Worker(new URL('./tracker-worker.ts',import.meta.url),{type:'module'});this.worker=w;
  w.onerror=()=>{if(this.worker===w)this.fail('Ошибка трекерного декодера')};
  w.onmessage=({data})=>{
   if(this.worker!==w||data.token!==this.token)return;this.clearWatch();this.pending=false;
   if(data.type==='error'){this.fail(data.message);return}
   if(data.type==='ready'||data.type==='seeked'){
    if(data.type==='ready'){this.duration=data.duration;this.chipCount=this.sid?data.chips??0:0;this.chipModels=data.models??[];}
    this.base=Number.isFinite(data.pos)?data.pos:0;this.ready=true;this.ended=false;
    if(!this.paused)this.status('Воспроизведение');this.requestChunk();return;
   }
   if(data.type==='chunk'){
    const samples:Float32Array=data.samples,n=samples.length/2;
    if(n){const buffer=this.ctx.createBuffer(2,n,this.ctx.sampleRate);
     for(let c=0;c<2;c++){const ch=buffer.getChannelData(c);for(let i=0;i<n;i++)ch[i]=Math.max(-1,Math.min(1,samples[i*2+c]))}
     const source=this.ctx.createBufferSource();source.buffer=buffer;source.connect(this.gain);
     this.next=Math.max(this.next,this.ctx.currentTime+.045);if(!this.started)this.started=this.next;
     if(this.inspect)this.timeline.add(this.next,this.ctx.sampleRate,data.telemetry);source.start(this.next);this.next+=buffer.duration;this.nodes.add(source);source.onended=()=>{this.nodes.delete(source);source.disconnect()}
    }
    this.ended=!!data.ended;this.requestChunk();
   }
  };
  try{this.watch();const bytes=await file.arrayBuffer();if(this.worker!==w)return;
   w.postMessage({type:'init',token:this.token,file:bytes,rate:this.ctx.sampleRate,position,song:this.sid?.song,muted:this.muted,limit:sidLimit(this.sid?.limit),wasmUrl:new URL(import.meta.env.BASE_URL+(this.sid?'audio/sid-v3/index.js':'audio/openmpt/libopenmpt.js'),document.baseURI).href},[bytes]);
  }catch{if(this.worker===w)this.fail('Не удалось открыть трекерный файл')}
 }
 seek(seconds:number){
  if(!this.worker||!this.seekable||!Number.isFinite(seconds))return;
  this.token++;this.flush();this.base=Math.max(0,Math.min(this.duration-.1,seconds));this.pending=true;this.ready=false;this.ended=false;this.watch();
  this.worker.postMessage({type:'seek',token:this.token,position:this.base});
 }
 setPaused(value:boolean){this.paused=value;if(value&&this.ctx.state==='running')void this.ctx.suspend().catch(()=>{});else if(!value&&this.ctx.state==='suspended')void this.ctx.resume().catch(()=>{})}
 setEffects(eq:EQSettings){this.eq=eq;this.effects.update(eq,1)}
 tick(enabled:boolean,volume:number){
  const v=enabled?volume:0;if(v!==this.lastVolume){this.gain.gain.value=v;this.lastVolume=v}
  if(!this.worker||this.paused||!enabled||this.ctx.state!=='running')return;
  if(this.ended&&this.ctx.currentTime>=this.next){this.stop();this.complete();return}
  this.requestChunk()
 }
 private requestChunk(){
  if(this.worker&&!this.paused&&this.ctx.state==='running'&&this.ready&&!this.ended&&!this.pending&&this.next-this.ctx.currentTime<.65){
   this.pending=true;this.watch();this.worker.postMessage({type:'chunk',token:this.token});
  }
 }
 private stop(){this.worker?.terminate();this.worker=undefined;this.chipCount=0;this.chipModels=[];this.timeline.clear();this.clearWatch();this.flush();this.ready=false;this.pending=false;this.ended=false}
 dispose(){this.stop();this.gain.disconnect();this.effects.dispose()}
}
