import {test} from 'node:test';
import assert from 'node:assert/strict';
import {chooseShuffleSlot,normalizeShuffleProfile} from '../src/smart-shuffle.ts';
const queue=[{id:'a',author:'A'},{id:'b',author:'A'},{id:'c',author:'B'},{id:'d',author:'C'}];
const taste={likes:['c'],dislikes:['b'],recent:['a','b'],plays:{a:8,b:2}};
test('random compatibility and empty bag',()=>{
 assert.equal(chooseShuffleSlot([],queue,0,taste,'balanced'),-1);
 assert.equal(chooseShuffleSlot([1,2,3],queue,0,taste,'random',()=>.5),1);
 assert.equal(normalizeShuffleProfile('invalid'),'random');
});
test('weighted choices respect bag and profile',()=>{
 for(const profile of ['balanced','discovery','favorites'] as const){
  assert.equal(chooseShuffleSlot([1,2,3],queue,0,taste,profile,()=>.5),1);
  assert.equal(chooseShuffleSlot([1],queue,0,taste,profile,()=>.5),0);
 }
});
test('large queue uses bounded samples and returns valid slot',()=>{
 const tracks=Array.from({length:100000},(_,i)=>({id:String(i)}));
 const bag=tracks.map((_,i)=>i);
 let calls=0;
 const slot=chooseShuffleSlot(bag,tracks,-1,taste,'discovery',()=>{calls++;return .5});
 assert.ok(slot>=0&&slot<bag.length);
 assert.ok(calls<=65);
});
test('author metadata lowers repeat probability without excluding a track',()=>{
 const tracks=[{id:'playing',author:'Composer'},{id:'same',author:' composer '},{id:'other',author:'Other'}];
 const neutral={likes:[],dislikes:[],recent:[],plays:{same:1,other:1}};
 let same=0;
 for(let i=0;i<1000;i++)if(chooseShuffleSlot([1,2],tracks,0,neutral,'balanced',()=>i/1000)===0)same++;
 assert.ok(same>0&&same<100);
});
