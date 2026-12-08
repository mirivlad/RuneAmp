import {test} from 'node:test';
import assert from 'node:assert/strict';
import {stationPool,StationCycle,encodeStationSeen,decodeStationSeen,readStationSession,type Station} from '../src/smart-stations.ts';
const base={id:'a',name:'a.pt3',path:'ZX/Music/a.pt3',source:'music',format:'pt3',mode:'ay',size:10,author:'Demo',platform:'ZX Spectrum',chip:'AY'};
const station:Station={id:'s',name:'Station',description:'',public:true,query:'',folder:'',formats:[],author:'',platform:'',chip:'',group:'',year:'',profile:'balanced'};
const taste={likes:[],dislikes:['bad'],recent:[],plays:{}};
test('rules use folder boundaries, formats and normalized tags',()=>{
 const tracks=[base,{...base,id:'b',path:'ZX/Musical/b.pt3'},{...base,id:'c',format:'xm'},{...base,id:'d',author:'Other'}];
 assert.deepEqual(stationPool(tracks,{...station,folder:'ZX/Music',formats:['pt3'],author:' demo ',query:'spectrum'}).map(t=>t.id),['a'])
});
test('full 100000-song cycle never repeats and has no batch boundary',()=>{
 const tracks=Array.from({length:100000},(_,i)=>({...base,id:i.toString(16).padStart(32,'0')})),cycle=new StationCycle(tracks);
 let current=-1;
 for(let i=0;i<tracks.length;i++){
  const n=cycle.next(current,true,taste,'random',()=>.5);
  assert(n>=0);assert(!cycle.seen.has(tracks[n].id));cycle.mark(n);current=n;
 }
 assert.equal(cycle.left,0);assert.equal(cycle.seen.size,100000);assert.equal(cycle.next(current,true,taste,'random'),-1);
 const packed=encodeStationSeen(cycle.seen);assert(packed.length<2200000);
 assert.deepEqual(decodeStationSeen(packed),[...cycle.seen]);
 const resumed=new StationCycle(tracks,decodeStationSeen(packed));assert.equal(resumed.left,0);
 cycle.reset();assert.notEqual(cycle.next(current,true,taste,'balanced',()=>0),current);
});
test('switch modes without losing cycle progress; manual revisits do not advance it',()=>{
 const tracks=Array.from({length:5},(_,i)=>({...base,id:String(i)})),cycle=new StationCycle(tracks);
 let i=cycle.next(-1,false,taste,'random');assert.equal(i,0);cycle.mark(i);
 i=cycle.next(i,true,taste,'random',()=>.5);assert(!cycle.seen.has(String(i)));cycle.mark(i);
 cycle.mark(0);assert.equal(cycle.seen.size,2);
 while(cycle.left){const n=cycle.next(i,false,taste,'random');assert(!cycle.seen.has(String(n)));cycle.mark(n);i=n}
 assert.equal(cycle.next(i,false,taste,'random'),-1);
 cycle.reset();assert.equal(cycle.next(4,false,taste,'random'),0);
 assert.deepEqual(decodeStationSeen('invalid!'),[]);
});
test('saved station state validates identity, bounded history and finite seek offsets',()=>{
 const id='a'.repeat(32);
 assert.deepEqual(readStationSession({id:'s',owner:'guest:',seen:[id,null,'x'],seconds:42.5}),{id:'s',owner:'guest:',seen:[id],seconds:42.5});
 assert.equal(readStationSession({id:'s',seen:[]}),undefined);
 assert.equal(readStationSession({id:'s',owner:'guest:',seen:[],seconds:Infinity})?.seconds,0);
 assert.equal(readStationSession({id:'s',owner:'guest:',seen:[],seconds:-2})?.seconds,0);
});

import {setFormatCatalog,stationCandidates,stationVisible,supportedFormats} from '../src/smart-stations.ts';
test('catalog drives station generation, future formats and exact rule deduplication',()=>{
 setFormatCatalog([
  {format:'sid',mode:'sid',family:'chiptune',platform:'Commodore 64',chip:'SID'},
  {format:'ym',mode:'ay',family:'chiptune',platform:'Atari ST',chip:'YM2149'},
  {format:'future',mode:'sid',family:'chiptune',platform:'Commodore 64',chip:'SID'},
  {format:'ts',mode:'ay',family:'chiptune',platform:'ZX Spectrum',chip:'TurboSound'},
  {format:'mod',mode:'module',family:'tracker'}
 ]);
 const tracks=[{...base,id:'sid',format:'sid',mode:'sid',platform:'',chip:'MOS 6581'},{...base,id:'new',format:'future',mode:'sid',platform:'',chip:''},{...base,id:'ym',format:'ym',platform:'',chip:''},{...base,id:'ts',format:'ts',chip:'AY/YM'},{...base,id:'mod',format:'mod',mode:'module',platform:'',chip:''}];
 assert(supportedFormats().includes('future'));
 const groups=stationCandidates(tracks,'platform',[]);assert.equal(groups.length,3);
 const c64=groups.find(g=>g.station.name==='Commodore 64')!;assert.equal(c64.count,2);assert.deepEqual(c64.station.formats,[]);
 assert.deepEqual(stationPool(tracks,c64.station).map(t=>t.id),['sid','new']);
 assert(stationCandidates(tracks,'platform',[{...c64.station,id:'saved',name:'Custom name'}]).find(g=>g.station.platform==='Commodore 64')!.duplicate);
 assert(stationCandidates(tracks,'chip',[]).some(g=>g.station.chip==='TurboSound'));
 const family=stationCandidates(tracks,'family',[]).find(g=>g.station.family==='chiptune')!;
 assert.equal(stationPool(tracks,family.station).length,4);
 assert.equal(stationVisible({...c64.station,homeHidden:true},tracks,true),false);
 assert.equal(stationVisible({...c64.station,homeHidden:true},tracks,false),true);
 assert.equal(stationVisible(c64.station,[],true),false);
 assert.equal(stationVisible({...c64.station,showEmpty:true},[],true),true);
 assert.equal(stationVisible({...c64.station,public:false,showEmpty:true},tracks,false),false);
 assert.deepEqual(stationCandidates([],'format',[]),[]);
 setFormatCatalog([]);
});
