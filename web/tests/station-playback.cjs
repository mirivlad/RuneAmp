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
  await p.locator('#miniNow').dblclick();await p.locator('#stop').click();assert(await p.locator('#activeStation').isHidden());
  assert.deepEqual(errors,[]);console.log('PASS real WAV playback, station replenishment across cycles, no adjacent duplicate, stop');
 }finally{await b.close()}
})().catch(e=>{console.error(e);process.exitCode=1});
