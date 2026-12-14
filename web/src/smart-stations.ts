import type {LibraryTrack} from './library-view.ts';
import {chooseShuffleSlot,type ShuffleProfile} from './smart-shuffle.ts';
export type Station={license?:string;id:string;name:string;description:string;public:boolean;query:string;folder:string;formats:string[];author:string;platform:string;chip:string;group:string;year:string;profile:ShuffleProfile;family?:string;art?:string;color?:string;homeHidden?:boolean;showEmpty?:boolean;order?:number;themeSlot?:string};
type Taste={likes:string[];dislikes:string[];recent:string[];plays:Record<string,number>};
const norm=(s:string|undefined)=>(s??'').trim().normalize('NFC').toLocaleLowerCase();
export type FormatInfo={format:string;mode:string;family:string;platform?:string;chip?:string};
let catalog=new Map<string,FormatInfo>();
export function setFormatCatalog(formats:readonly FormatInfo[]){catalog=new Map(formats.map(f=>[f.format,f]))}
export function supportedFormats(){return [...catalog.keys()]}
export function supportedFamilies(){return [...new Set([...catalog.values()].map(f=>f.family).filter(Boolean))].sort()}
export const familyNames:Record<string,string>={audio:'Обычная музыка',tracker:'Трекерная музыка',chiptune:'Чиптюн'};
export const stationColors=['blue','green','purple','orange','rose','teal','gold'] as const;
export type StationGroup='platform'|'format'|'chip'|'family';
function family(t:LibraryTrack){return catalog.get(t.format)?.family??({native:'audio',convert:'audio',module:'tracker',ay:'chiptune',gme:'chiptune',sid:'chiptune'} as Record<string,string>)[t.mode]??''}
function tag(t:LibraryTrack,k:'platform'|'chip'){
 // Respect explicit metadata, including MOS chip variants and platform overrides.
 const value=t[k]?.trim(),fallback=catalog.get(t.format)?.[k];
 return k==='chip'&&value==='AY/YM'&&fallback==='TurboSound'?fallback:value||fallback||'';
}
function groupValue(t:LibraryTrack,k:StationGroup){return k==='family'?family(t):k==='format'?t.format:tag(t,k)}
export function stationCandidates(tracks:readonly LibraryTrack[],group:StationGroup,existing:readonly Station[]){
 const groups=new Map<string,{name:string;value:string;count:number}>();
 for(const t of tracks){
  const value=groupValue(t,group);if(!value)continue;const key=norm(value),prev=groups.get(key);
  if(prev)prev.count++;else groups.set(key,{name:group==='family'?(familyNames[value]??value):group==='format'?value.toUpperCase():value,value,count:1});
 }
 return stationCandidatesFromCounts([...groups.values()],group,existing)
}
export function stationCandidatesFromCounts(counts:readonly {value:string;count:number}[],group:StationGroup,existing:readonly Station[]){
 const results=counts.map(g=>({...g,name:group==='family'?(familyNames[g.value]??g.value):group==='format'?g.value.toUpperCase():g.value})).sort((a,b)=>b.count-a.count||a.name.localeCompare(b.name));
 return results.map((g,i)=>{
  const station:Station={id:'',name:g.name,description:'',public:true,query:'',folder:'',formats:group==='format'?[g.value]:[],author:'',platform:group==='platform'?g.value:'',chip:group==='chip'?g.value:'',group:'',year:'',family:group==='family'?g.value:'',profile:'balanced',art:group==='format'?g.name.slice(0,12):'♫',color:stationColors[i%stationColors.length]};
  const duplicate=existing.some(s=>!s.license&&!s.query&&!s.folder&&!s.author&&!s.group&&!s.year&&norm(s.platform)===norm(station.platform)&&norm(s.chip)===norm(station.chip)&&norm(s.family)===norm(station.family)&&s.formats.length===station.formats.length&&s.formats.every(f=>station.formats.includes(f)));
  return {station,count:g.count,duplicate};
 });
}
export function stationVisible(s:Station,tracks:readonly LibraryTrack[],home:boolean){
 return s.public&&(!home||!s.homeHidden)&&(!!s.showEmpty||stationPool(tracks,s).length>0)
}
export function stationPool<T extends LibraryTrack>(tracks:readonly T[],s:Station):T[]{
 const formats=new Set(s.formats),q=norm(s.query),fields=['author','platform','chip','group','year'] as const;
 const filters=fields.flatMap(k=>s[k].trim()?[[k,norm(s[k])] as const]:[]);
 return tracks.filter(t=>(!s.license||s.license===(t.license??'unknown'))&&(!formats.size||formats.has(t.format))&&(!s.family||family(t)===s.family)&&(!s.folder||t.path.startsWith(s.folder+'/'))&&filters.every(([k,v])=>norm(k==='platform'||k==='chip'?tag(t,k):t[k])===v)&&(!q||norm([t.name,t.path,t.title,t.author,t.group,t.platform,t.chip,t.year].join(' ')).includes(q)));
}
// A cycle spans the complete matching queue. An O(1) removal bag avoids
// rescanning tens of thousands of songs for each random next track.
export class StationCycle {
 readonly seen:Set<string>;
 private remaining:number[]=[];
 private slots=new Map<number,number>();
 private tracks:readonly LibraryTrack[];
 constructor(tracks:readonly LibraryTrack[],visited:Iterable<string>=[]){
  this.tracks=tracks;
  const valid=new Set(tracks.map(t=>t.id));this.seen=new Set([...visited].filter(id=>valid.has(id)));this.rebuild()
 }
 private rebuild(){
  this.remaining=[];this.slots.clear();
  for(let i=0;i<this.tracks.length;i++)if(!this.seen.has(this.tracks[i].id)){this.slots.set(i,this.remaining.length);this.remaining.push(i)}
 }
 get left(){return this.remaining.length}
 mark(i:number){
  const t=this.tracks[i];if(!t)return;
  this.seen.add(t.id);const slot=this.slots.get(i);if(slot===undefined)return;
  const last=this.remaining.pop()!;this.slots.delete(i);
  if(slot<this.remaining.length){this.remaining[slot]=last;this.slots.set(last,slot)}
 }
 reset(){this.seen.clear();this.rebuild()}
 next(current:number,shuffle:boolean,taste:Taste,profile:ShuffleProfile,random:()=>number=Math.random):number{
  if(!this.remaining.length)return -1;
  if(!shuffle){
   for(let j=1;j<=this.tracks.length;j++){const i=(current+j)%this.tracks.length;if(this.slots.has(i))return i}
   return -1
  }
  // At a cycle boundary don't immediately repeat the last song if possible.
  if(this.remaining.length>1&&this.slots.has(current)){
   const slot=this.slots.get(current)!;
   const last=this.remaining.pop()!;this.slots.delete(current);
   if(slot<this.remaining.length){this.remaining[slot]=last;this.slots.set(last,slot)}
   const chosen=this.remaining[chooseShuffleSlot(this.remaining,this.tracks,current,taste,profile,random)];
   this.slots.set(current,this.remaining.length);this.remaining.push(current);return chosen
  }
  return this.remaining[chooseShuffleSlot(this.remaining,this.tracks,current,taste,profile,random)];
 }
}
// Base64 of the original 128-bit IDs: unlike a second JSON array of 32-digit
// strings this fits the browser storage quota even for 100k visited tracks.
export function encodeStationSeen(ids:Iterable<string>):string{
 const chunks:string[]=[];let chunk='';
 for(const id of ids){if(!/^[a-f0-9]{32}$/.test(id))continue;for(let i=0;i<32;i+=2)chunk+=String.fromCharCode(parseInt(id.slice(i,i+2),16));if(chunk.length>=8192){chunks.push(chunk);chunk=''}}
 chunks.push(chunk);return btoa(chunks.join(''));
}
export function decodeStationSeen(encoded:unknown):string[]{
 if(typeof encoded!=='string'||encoded.length>8_000_000)return [];
 try{const bytes=atob(encoded);if(bytes.length%16)return [];const out:string[]=[];for(let i=0;i<bytes.length;i+=16){let id='';for(let j=i;j<i+16;j++)id+=bytes.charCodeAt(j).toString(16).padStart(2,'0');out.push(id)}return out}catch{return []}
}

export type StationSession={id:string;owner:string;seen:string[];seconds:number;full?:boolean;current?:string;shuffle?:boolean;repeat?:'off'|'all'|'one';profile?:ShuffleProfile};
export function readStationSession(value:unknown):StationSession|undefined{
 if(!value||typeof value!=='object')return;
 const s=value as Record<string,unknown>;
 if(typeof s.id!=='string'||!s.id||s.id.length>128||typeof s.owner!=='string'||s.owner.length>256||(!Array.isArray(s.seen)&&typeof s.visited!=='string'))return;
 const session:StationSession={id:s.id,owner:s.owner,seen:typeof s.visited==='string'?decodeStationSeen(s.visited):(s.seen as unknown[]).slice(-100000).filter((v):v is string=>typeof v==='string'&&v.length===32),seconds:typeof s.seconds==='number'&&Number.isFinite(s.seconds)&&s.seconds>=0?Math.min(s.seconds,604800):0};
 if(s.full===true){session.full=true;if(typeof s.current==='string'&&/^[a-f0-9]{32}$/.test(s.current))session.current=s.current;if(typeof s.shuffle==='boolean')session.shuffle=s.shuffle;if(s.repeat==='off'||s.repeat==='all'||s.repeat==='one')session.repeat=s.repeat;if(s.profile==='random'||s.profile==='balanced'||s.profile==='discovery'||s.profile==='favorites')session.profile=s.profile}
 return session;
}
