import type {LibraryTrack} from './library-view.ts';
import {chooseShuffleSlot,type ShuffleProfile} from './smart-shuffle.ts';
export type Station={id:string;name:string;description:string;public:boolean;query:string;folder:string;formats:string[];author:string;platform:string;chip:string;group:string;year:string;profile:ShuffleProfile;family?:string;art?:string;color?:string;homeHidden?:boolean;showEmpty?:boolean;order?:number;themeSlot?:string};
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
 const results=[...groups.values()].sort((a,b)=>b.count-a.count||a.name.localeCompare(b.name));
 return results.map((g,i)=>{
  const station:Station={id:'',name:g.name,description:'',public:true,query:'',folder:'',formats:group==='format'?[g.value]:[],author:'',platform:group==='platform'?g.value:'',chip:group==='chip'?g.value:'',group:'',year:'',family:group==='family'?g.value:'',profile:'balanced',art:group==='format'?g.name.slice(0,12):'♫',color:stationColors[i%stationColors.length]};
  const duplicate=existing.some(s=>!s.query&&!s.folder&&!s.author&&!s.group&&!s.year&&norm(s.platform)===norm(station.platform)&&norm(s.chip)===norm(station.chip)&&norm(s.family)===norm(station.family)&&s.formats.length===station.formats.length&&s.formats.every(f=>station.formats.includes(f)));
  return {station,count:g.count,duplicate};
 });
}
export function stationVisible(s:Station,tracks:readonly LibraryTrack[],home:boolean){
 return s.public&&(!home||!s.homeHidden)&&(!!s.showEmpty||stationPool(tracks,s).length>0)
}
export function stationPool<T extends LibraryTrack>(tracks:readonly T[],s:Station):T[]{
 const formats=new Set(s.formats),q=norm(s.query),fields=['author','platform','chip','group','year'] as const;
 const filters=fields.flatMap(k=>s[k].trim()?[[k,norm(s[k])] as const]:[]);
 return tracks.filter(t=>(!formats.size||formats.has(t.format))&&(!s.family||family(t)===s.family)&&(!s.folder||t.path.startsWith(s.folder+'/'))&&filters.every(([k,v])=>norm(k==='platform'||k==='chip'?tag(t,k):t[k])===v)&&(!q||norm([t.name,t.path,t.title,t.author,t.group,t.platform,t.chip,t.year].join(' ')).includes(q)));
}
// Bounded batches; every matching track can be drawn once per cycle.
export function stationBatch<T extends LibraryTrack>(pool:readonly T[],seen:Set<string>,taste:Taste,profile:ShuffleProfile,last:T|undefined,random:()=>number=Math.random,limit=50):T[]{
 const dislikes=new Set(taste.dislikes),eligible=pool.filter(t=>!dislikes.has(t.id));
 if(!eligible.length)return [];
 let remaining=eligible.filter(t=>!seen.has(t.id));
 let newCycle=false;
 if(!remaining.length){seen.clear();remaining=eligible.slice();newCycle=true}
 const candidates=remaining.slice();if(last)candidates.push(last);
 const bag=remaining.map((_,i)=>i),out:T[]=[];
 let current=last?candidates.length-1:-1;
 while(bag.length&&out.length<limit){
  let k:number;
  if(newCycle&&!out.length&&last&&bag.length>1){const eligibleSlots=bag.map((i,slot)=>({i,slot})).filter(x=>candidates[x.i].id!==last.id);k=eligibleSlots[chooseShuffleSlot(eligibleSlots.map(x=>x.i),candidates,current,taste,profile,random)].slot}
  else k=chooseShuffleSlot(bag,candidates,current,taste,profile,random);
  const i=bag[k];bag[k]=bag[bag.length-1];bag.pop();current=i;out.push(candidates[i]);seen.add(candidates[i].id)
 }
 return out;
}

export type StationSession={id:string;owner:string;seen:string[];seconds:number};
export function readStationSession(value:unknown):StationSession|undefined{
 if(!value||typeof value!=='object')return;
 const s=value as Record<string,unknown>;
 if(typeof s.id!=='string'||!s.id||s.id.length>128||typeof s.owner!=='string'||s.owner.length>256||!Array.isArray(s.seen))return;
 return {id:s.id,owner:s.owner,seen:s.seen.slice(-100000).filter((v):v is string=>typeof v==='string'&&v.length===32),seconds:typeof s.seconds==='number'&&Number.isFinite(s.seconds)&&s.seconds>=0?Math.min(s.seconds,604800):0};
}
