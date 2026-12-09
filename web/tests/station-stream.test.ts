import {test} from 'node:test';
import assert from 'node:assert/strict';
import {readStationStream} from '../src/station-stream.ts';
test('first track delivered before full array, UTF8 boundaries preserved',async()=>{
 const encoder=new TextEncoder();let writer!:ReadableStreamDefaultController<Uint8Array>;
 const stream=new ReadableStream<Uint8Array>({start(c){writer=c}});
 const first={id:'a',name:'Музыка'},tracks=[first,{id:'b',name:'Следующая'}];
 let got=false;const result=readStationStream(new Response(stream),h=>{assert.deepEqual(h.first,first);got=true});
 const header=encoder.encode(JSON.stringify({first,count:2,profile:'balanced'})+'\n');
 for(let i=0;i<header.length;i+=3)writer.enqueue(header.slice(i,i+3));
 await new Promise(r=>setTimeout(r,0));assert.equal(got,true);
 writer.enqueue(encoder.encode(JSON.stringify(tracks)+'\n'));writer.close();
 assert.deepEqual(await result,tracks);
});
test('truncated station is never accepted as complete',async()=>{
 await assert.rejects(readStationStream(new Response('{"first":{"id":"a"},"count":2,"profile":"random"}\n[{"id":"a"}]'),()=>{}),/Неполная/);
});
