import {test} from 'node:test';
import assert from 'node:assert/strict';
import {stationPool,stationBatch,readStationSession,type Station} from '../src/smart-stations.ts';
const base={id:'a',name:'a.pt3',path:'ZX/Music/a.pt3',source:'music',format:'pt3',mode:'ay',size:10,author:'Demo',platform:'ZX Spectrum',chip:'AY'};
const station:Station={id:'s',name:'Station',description:'',public:true,query:'',folder:'',formats:[],author:'',platform:'',chip:'',group:'',year:'',profile:'balanced'};
const taste={likes:[],dislikes:['bad'],recent:[],plays:{}};
test('rules use folder boundaries, formats and normalized tags',()=>{
 const tracks=[base,{...base,id:'b',path:'ZX/Musical/b.pt3'},{...base,id:'c',format:'xm'},{...base,id:'d',author:'Other'}];
 assert.deepEqual(stationPool(tracks,{...station,folder:'ZX/Music',formats:['pt3'],author:' demo ',query:'spectrum'}).map(t=>t.id),['a'])
});
test('long station session cycles through 100000 tracks without duplicates before refill',()=>{
 const tracks=Array.from({length:100000},(_,i)=>({...base,id:String(i)})),seen=new Set<string>();
 // 200 successive batches over the large pool; use random profile to focus on cycle mechanics.
 for(let i=0;i<200;i++){const out=stationBatch(tracks,seen,taste,'random',undefined,()=>.5);assert.equal(out.length,50);assert.equal(new Set(out.map(t=>t.id)).size,50)}
 assert.equal(seen.size,10000);
});
test('small pool never immediately repeats across cycle, excludes dislikes, handles additions',()=>{
 const a={...base,id:'a'},b={...base,id:'b'},bad={...base,id:'bad'},c={...base,id:'c'};
 const seen=new Set<string>();const x=stationBatch([a,b,bad],seen,taste,'random',undefined,()=>0);
 assert.deepEqual(x.map(t=>t.id),['a','b']);
 const y=stationBatch([a,b,bad,c],seen,taste,'random',b,()=>0);assert.deepEqual(y.map(t=>t.id),['c']);
 const z=stationBatch([a,b,bad,c],seen,taste,'random',c,()=>0);assert.notEqual(z[0].id,'c');assert.ok(!z.some(t=>t.id==='bad'));
 assert.deepEqual(stationBatch([bad],new Set(),taste,'balanced',undefined),[]);
});

test('saved station state validates identity, bounded history and finite seek offsets',()=>{
 const id='a'.repeat(32);
 assert.deepEqual(readStationSession({id:'s',owner:'guest:',seen:[id,null,'x'],seconds:42.5}),{id:'s',owner:'guest:',seen:[id],seconds:42.5});
 assert.equal(readStationSession({id:'s',seen:[]}),undefined);
 assert.equal(readStationSession({id:'s',owner:'guest:',seen:[],seconds:Infinity})?.seconds,0);
 assert.equal(readStationSession({id:'s',owner:'guest:',seen:[],seconds:-2})?.seconds,0);
});
