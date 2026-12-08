// Isolated real-browser test against the built Go server and short generated WAVs.
// Pass the test server URL; the server must have a public "Station test" station.
const assert=require('node:assert/strict');
const {chromium,firefox}=require(process.env.PLAYWRIGHT_MODULE||'playwright');
(async()=>{
 const url=process.argv[2];if(!url)throw Error('Missing test server URL');
 const type=process.env.BROWSER==='firefox'?firefox:chromium;
 const opts=type===firefox?{executablePath:process.env.FIREFOX_BIN}:{executablePath:process.env.CHROME_BIN||'/usr/bin/google-chrome',args:['--no-sandbox']};
 const b=await type.launch({headless:true,...opts});
 try{
  const p=await b.newPage();const errors=[];p.on('pageerror',e=>errors.push(String(e)));
  await p.goto(url+'/radio');await p.waitForFunction(()=>document.querySelector('#libcount').textContent.includes('3'));
  await p.locator('#customStations button').filter({hasText:'Station test'}).click();
  await p.waitForFunction(()=>document.querySelector('#queuecount').textContent==='3 треков'&&document.querySelector('#status').textContent==='Воспроизведение');
  const played=[];
  for(let i=0;i<8;i++){
   const name=await p.locator('#now').textContent();played.push(name);
   await p.waitForFunction(n=>document.querySelector('#now').textContent!==n&&document.querySelector('#status').textContent==='Воспроизведение',name,{timeout:10000});
  }
  assert.equal(new Set(played.slice(0,3)).size,3);
  assert.equal(new Set(played.slice(3,6)).size,3);
  assert.notEqual(played[2],played[3]);assert.notEqual(played[5],played[6]);
  assert.equal(await p.locator('#activeStation').textContent(),'Радио: Station test');
  // Stop preserves the station. Reload validates the public config and restores without autoplay.
  await p.waitForFunction(()=>document.querySelector('#audio').currentTime>.45);
  const old=await p.locator('#now').textContent();
  await p.locator('#miniNow').dblclick();await p.locator('#stop').click();
  assert(await p.locator('#activeStationBar').isVisible());
  await p.waitForFunction(()=>JSON.parse(localStorage.getItem('runeamp-queue-v1')).station?.seconds>.4);
  const saved=await p.evaluate(()=>JSON.parse(localStorage.getItem('runeamp-queue-v1')));
  assert(saved.station.full);assert(Buffer.from(saved.station.visited,'base64').length>=16);
  await p.reload();
  await p.waitForFunction(()=>document.querySelector('#activeStation').textContent==='Радио: Station test');
  assert.equal(await p.locator('#now').textContent(),old);assert.equal(await p.locator('#audio').evaluate(a=>a.paused),true);
  await p.locator('#miniPlay').click();
  await p.waitForFunction(()=>document.querySelector('#status').textContent==='Воспроизведение');
  assert.equal(await p.locator('#now').textContent(),old);
  assert((await p.locator('#audio').evaluate(a=>a.currentTime))>=saved.station.seconds-.2,'restored native position');
  await p.locator('#miniNow').dblclick();await p.locator('#stop').click();
  await p.locator('#miniStationExit').click();assert(await p.locator('#activeStationBar').isHidden());
  await p.waitForFunction(()=>!JSON.parse(localStorage.getItem('runeamp-queue-v1')).station);
  await p.reload();assert(await p.locator('#activeStationBar').isHidden());
  // Seed storage before the application starts in separate contexts.
  async function seeded(state,changeRules=false){
   const q=await b.newPage();
   q.on('pageerror',e=>errors.push(String(e)));
   await q.addInitScript(s=>{if(window.top===window)localStorage.setItem('runeamp-queue-v1',JSON.stringify(s))},state);
   if(changeRules)await q.route('**/api/stations',async route=>{
    const response=await route.fetch(),stations=await response.json();
    await route.fulfill({response,json:stations.map(s=>({...s,query:'tone-0.wav'}))});
   });
   await q.goto(url+'/radio');return q;
  }
  const gone=await seeded({...saved,station:{...saved.station,id:'deleted-station'}});
  await gone.waitForFunction(()=>document.querySelector('#playerNotice').textContent.includes('больше не опубликована'));
  assert(await gone.locator('#activeStationBar').isHidden());await gone.close();
  const foreign=await seeded({...saved,station:{...saved.station,owner:'admin:someone'}});
  await foreign.waitForFunction(()=>!JSON.parse(localStorage.getItem('runeamp-queue-v1')).station);
  assert(await foreign.locator('#activeStationBar').isHidden());await foreign.close();
  const changed=await seeded(saved,true);
  await changed.waitForFunction(()=>document.querySelector('#activeStation').textContent==='Радио: Station test');
  assert.equal(await changed.locator('#queuecount').textContent(),'1 треков');assert.equal(await changed.locator('#now').textContent(),'tone-0.wav');await changed.close();
  assert.deepEqual(errors,[]);console.log('PASS real WAV playback, station replenishment, no adjacent duplicate, stop/resume, reload with seek, explicit exit, invalid station and identity');
 }finally{await b.close()}
})().catch(e=>{console.error(e);process.exitCode=1});
