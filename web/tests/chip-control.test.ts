import {test} from 'node:test';
import assert from 'node:assert/strict';
import {defaultChipSettings,normalizeChipSettings,chipArguments,chipSide} from '../src/chip-control.ts';
test('validates persisted or worker settings strictly',()=>{
 assert.deepEqual(normalizeChipSettings(null),defaultChipSettings());
 assert.deepEqual(normalizeChipSettings({model:'other',layout:'wrong',muted:[true,1,'true',false,true,true,true]}),{model:'auto',layout:'ABC',muted:[true,false,false,false,true,true]});
});
test('independent three-bit masks per TurboSound chip',()=>{
 const settings={model:'ym',layout:'CBA',muted:[true,false,true,false,true,false]};
 assert.deepEqual(chipArguments(settings,0),[2,5,5]);
 assert.deepEqual(chipArguments(settings,1),[2,5,2]);
 assert.deepEqual(chipArguments({model:'ay',layout:'Mono',muted:[true,true,true,true,true,true]},1),[1,6,7]);
});
test('drawer prefers right, falls back left',()=>{
 assert.equal(chipSide(30,480,1280,250),'right');
 assert.equal(chipSide(810,1260,1280,250),'left');
 assert.equal(chipSide(300,750,1280,250,'right'),'left');
});
