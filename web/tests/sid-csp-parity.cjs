const assert=require('node:assert/strict');const {toneSID}=require('./sid-fixture.cjs');
(async()=>{const {SidAudioEngine:Original}=await import('libsidplayfp-wasm');const {SidAudioEngine:Patched}=await import('../public/audio/sid-v3/index.js');
 for(const rate of [44100,48000])for(const song of [1,2,3]){
  const a=new Original({engine:'residfp',sampleRate:rate,stereo:true}),b=new Patched({engine:'residfp',sampleRate:rate,stereo:true});try{
   await a.loadSidBuffer(toneSID(),song-1);await b.loadSidBuffer(toneSID(),song-1);assert.deepEqual(a.getTuneInfo(),b.getTuneInfo());b.runeSetInspect(true);
   for(let i=0;i<12;i++){const original=Int16Array.from(await a.renderFrames(4096));assert.deepEqual(await b.renderFrames(4096),original)}assert.deepEqual(a.getSidStatus(0),b.getSidStatus(0));
  }finally{a.dispose();b.dispose()}
 }console.log('PASS SID original vs CSP-safe glue: identical PCM and metadata, 6 combinations');
})().catch(e=>{console.error(e);process.exitCode=1});
