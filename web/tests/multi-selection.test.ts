import {test} from 'node:test';
import assert from 'node:assert/strict';
import {MultiSelection} from '../src/multi-selection.ts';
test('click, toggle, range, additive range and clear',()=>{
 const s=new MultiSelection(),keys=['a','b','c','d','e','f'];
 s.click('b',keys);s.click('d',keys,{shiftKey:true});assert.deepEqual([...s.ids],['b','c','d']);
 s.click('f',keys,{ctrlKey:true});s.click('e',keys,{ctrlKey:true,shiftKey:true});assert.deepEqual([...s.ids],['b','c','d','f','e']);
 s.click('c',keys,{metaKey:true});assert(!s.ids.has('c'));s.clear();assert.equal(s.anchor,'');assert.equal(s.ids.size,0);
});
test('select all is independent of virtualized rows',()=>{
 const s=new MultiSelection(),keys=Array.from({length:100000},(_,i)=>String(i));
 s.all(keys);assert.equal(s.ids.size,100000);s.click('99999',keys,{ctrlKey:true});assert.equal(s.ids.size,99999);
});
