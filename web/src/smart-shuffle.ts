export type ShuffleProfile='random'|'balanced'|'discovery'|'favorites';
type Track={id:string;author?:string};
type Taste={likes:string[];dislikes:string[];recent:string[];plays:Record<string,number>};
export const shuffleProfiles:ShuffleProfile[]=['random','balanced','discovery','favorites'];
export function normalizeShuffleProfile(value:unknown):ShuffleProfile{
 return shuffleProfiles.includes(value as ShuffleProfile)?value as ShuffleProfile:'random';
}
const profiles={balanced:{like:3,dislike:.12,unheard:2,rare:1},discovery:{like:1.5,dislike:.12,unheard:6,rare:2},favorites:{like:7,dislike:.08,unheard:1.2,rare:.5}};
export function chooseShuffleSlot(bag:readonly number[],queue:readonly Track[],current:number,taste:Taste,profile:ShuffleProfile,random:()=>number=Math.random):number{
 if(!bag.length)return -1;
 if(profile==='random')return Math.floor(random()*bag.length);
 const p=profiles[profile],likes=new Set(taste.likes),dislikes=new Set(taste.dislikes),recent=new Set(taste.recent.slice(0,12));
 const author=queue[current]?.author?.trim().toLowerCase();
 // Sample distinct candidates to avoid rescanning a 100k-track queue on each song.
 const slots=new Set<number>(),count=Math.min(64,bag.length);
 if(count===bag.length){for(let i=0;i<count;i++)slots.add(i)}
 else{for(let i=bag.length-count;i<bag.length;i++){const j=Math.floor(random()*(i+1));slots.add(slots.has(j)?i:j)}}
 const candidates=[...slots].map(slot=>{
  const t=queue[bag[slot]],plays=Math.max(0,taste.plays[t.id]??0);
  let weight=(likes.has(t.id)?p.like:1)*(dislikes.has(t.id)?p.dislike:1)*(plays===0&&!recent.has(t.id)?p.unheard:1)*(1+p.rare/(1+plays));
  if(recent.has(t.id))weight*=.2;
  if(author&&t.author?.trim().toLowerCase()===author)weight*=.1;
  return {slot,weight};
 });
 let draw=random()*candidates.reduce((sum,c)=>sum+c.weight,0);
 for(const c of candidates){draw-=c.weight;if(draw<0)return c.slot}
 return candidates[candidates.length-1].slot;
}
