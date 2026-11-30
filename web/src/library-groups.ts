import type {LibraryTrack} from './library-view.ts';
export const groupFields=['author','format','platform','chip','group','year'] as const;
export type GroupField=typeof groupFields[number];
export type TrackGroup={key:string;label:string;count:number};
const collator=new Intl.Collator(undefined,{numeric:true,sensitivity:'base'});
export function groupKey(t:LibraryTrack,field:GroupField):string{
 return (t[field]??'').trim().normalize('NFC').toLocaleLowerCase();
}
export function collectGroups(tracks:readonly LibraryTrack[],field:GroupField):TrackGroup[]{
 const groups=new Map<string,TrackGroup>();
 for(const t of tracks){
  const key=groupKey(t,field),old=groups.get(key);
  if(old){old.count++;continue}
  groups.set(key,{key,label:key?(field==='format'?t.format.toUpperCase():t[field]!.trim()):'Не указано',count:1});
 }
 return [...groups.values()].sort((a,b)=>a.key===''?b.key===''?0:1:b.key===''?-1:collator.compare(a.label,b.label));
}
