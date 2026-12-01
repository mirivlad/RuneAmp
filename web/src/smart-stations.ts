import type {LibraryTrack} from './library-view.ts';
import {chooseShuffleSlot,type ShuffleProfile} from './smart-shuffle.ts';
export type Station={id:string;name:string;description:string;public:boolean;query:string;folder:string;formats:string[];author:string;platform:string;chip:string;group:string;year:string;profile:ShuffleProfile};
type Taste={likes:string[];dislikes:string[];recent:string[];plays:Record<string,number>};
const norm=(s:string|undefined)=>(s??'').trim().normalize('NFC').toLocaleLowerCase();
export function stationPool<T extends LibraryTrack>(tracks:readonly T[],s:Station):T[]{
 const formats=new Set(s.formats),q=norm(s.query),fields=['author','platform','chip','group','year'] as const;
 const filters=fields.flatMap(k=>s[k].trim()?[[k,norm(s[k])] as const]:[]);
 return tracks.filter(t=>(!formats.size||formats.has(t.format))&&(!s.folder||t.path.startsWith(s.folder+'/'))&&filters.every(([k,v])=>norm(t[k])===v)&&(!q||norm([t.name,t.path,t.title,t.author,t.group,t.platform,t.chip,t.year].join(' ')).includes(q)));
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
