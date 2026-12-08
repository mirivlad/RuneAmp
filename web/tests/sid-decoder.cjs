const assert=require('node:assert/strict');
const {toneSID}=require('./sid-fixture.cjs');
(async()=>{
 const {SidAudioEngine}=await import('libsidplayfp-wasm');
 for(const rate of [44100,48000]){
  const outputs=[];
  for(const song of [1,2,3]){
   const e=new SidAudioEngine({engine:'residfp',sampleRate:rate,stereo:true});
   try{
    await e.loadSidBuffer(toneSID(),song-1);
    assert.equal(e.getTuneInfo().currentSong,song);assert.equal(e.getChannels(),2);
    const blocks=[];
    for(let n=0;n<12;n++){const pcm=await e.renderFrames(4096);assert.equal(pcm.length,8192);blocks.push(Buffer.from(pcm.buffer,pcm.byteOffset,pcm.byteLength));assert(Math.sqrt(pcm.reduce((s,x)=>s+(x/32768)**2,0)/pcm.length)>.001)}
    outputs.push(Buffer.concat(blocks));assert.equal(e.getInstalledSids(),1);assert.equal(e.getSidStatus(0).length,32);
   }finally{e.dispose()}
  }
  assert(!outputs[0].equals(outputs[1])&&!outputs[1].equals(outputs[2]));console.log('PASS SID reSIDfp rate',rate,'three subsongs, stereo PCM, register API');
 }
 const e=new SidAudioEngine({engine:'residfp'});try{await assert.rejects(e.loadSidBuffer(new Uint8Array(128)))}finally{e.dispose()}
})().catch(e=>{console.error(e);process.exitCode=1});
