import {test} from 'node:test';
import assert from 'node:assert/strict';
import {collectGroups,groupKey} from '../src/library-groups.ts';
const base={id:'a',name:'a.pt3',path:'a.pt3',source:'music',format:'pt3',mode:'ay',size:10};
test('case-insensitive normalized groups, missing tags and counts',()=>{
 const ts=[{...base,author:' Demo '},{...base,id:'b',author:'demo'},{...base,id:'c',author:'Демо'},{...base,id:'d'}];
 const gs=collectGroups(ts,'author');assert.equal(gs.find(g=>g.key==='demo')?.count,2);assert.equal(gs.at(-1)?.key,'');assert.equal(gs.at(-1)?.count,1);
 assert.equal(collectGroups(ts,'format')[0].count,4);assert.equal(groupKey(ts[0],'author'),'demo')
});
test('100000 tracks grouped without materializing track rows',()=>{
 const ts=Array.from({length:100000},(_,i)=>({...base,id:String(i),author:'Author '+i%1000}));
 const gs=collectGroups(ts,'author');assert.equal(gs.length,1000);assert.ok(gs.every(g=>g.count===100));
});
