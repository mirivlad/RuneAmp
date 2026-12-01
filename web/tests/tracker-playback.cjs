const assert=require('node:assert/strict');
const {chromium,firefox}=require(process.env.PLAYWRIGHT_MODULE||'playwright');
const {toneMOD}=require('./tracker-fixture.cjs');
const url=process.argv[2];if(!url)throw Error('Missing test URL');
(async()=>{
 const type=process.env.BROWSER==='firefox'?firefox:chromium;
 const b=await type.launch(type===firefox?{headless:true,executablePath:process.env.FIREFOX_BIN}:{headless:true,executablePath:'/usr/bin/google-chrome',args:['--no-sandbox']});
 try{
  const p=await b.newPage(),errors=[],streams=[];p.on('pageerror',e=>errors.push(String(e)));p.on('request',r=>{if(r.url().includes('/api/stream/'))streams.push(r.url())});
  const tracks=await fetch(url+'/api/library').then(r=>r.json());const main=tracks.find(t=>t.name==='tone.mod'),old=tracks.find(t=>t.name==='old.m15');assert.ok(main&&old);
  await p.addInitScript(ts=>{if(window.top!==window)return;localStorage.setItem('runeamp-queue-v1',JSON.stringify({ids:ts.map(t=>t.id),selected:ts[0].id,current:ts[0].id}));localStorage.setItem('runeamp-pref',JSON.stringify({repeat:'all',shuffle:false}))},[main,old]);
  await p.goto(url);await p.waitForFunction(()=>document.querySelector('#miniNow').textContent==='tone.mod');
  await p.locator('#miniNow').dblclick();await p.locator('#play').click();
  await p.waitForFunction(()=>document.querySelector('#duration').textContent.includes('00:07')&&!document.querySelector('#seek').disabled);
  await p.waitForFunction(()=>document.querySelector('#time').textContent==='00:01');
  assert.equal(streams.length,0);
  await p.locator('#play').click();assert.equal(await p.locator('#status').textContent(),'Пауза');
  await p.locator('#seek').evaluate(e=>{e.value='550';e.dispatchEvent(new Event('change'))});
  await p.waitForFunction(()=>parseInt(document.querySelector('#time').textContent.split(':')[1])>=4);
  await p.locator('#play').click();await p.waitForFunction(()=>document.querySelector('#now').textContent==='old.m15'&&!document.querySelector('#seek').disabled);
  await p.locator('#stop').click();assert.equal(await p.locator('#status').textContent(),'Остановлено');
  await p.locator('#localFiles').setInputFiles({name:'local.stk',mimeType:'application/octet-stream',buffer:toneMOD(true)});
  await p.locator('#queue .track').filter({hasText:'local.stk'}).dblclick();
  await p.waitForFunction(()=>document.querySelector('#now').textContent==='local.stk'&&!document.querySelector('#seek').disabled);
  assert.equal(streams.length,0);await p.locator('#stop').click();
  assert.deepEqual(errors,[]);console.log('PASS browser tracker, duration, pause, seek, automatic advance, local STK, no FFmpeg');
  // New context: a blocked worker must fall back to the existing server decoder.
  const q=await b.newPage();await q.route('**/assets/tracker-worker-*.js',r=>r.abort());
  await q.addInitScript(t=>{if(window.top===window)localStorage.setItem('runeamp-queue-v1',JSON.stringify({ids:[t.id],selected:t.id,current:t.id}))},main);
  await q.goto(url);await q.waitForFunction(()=>document.querySelector('#miniNow').textContent==='tone.mod');
  await q.locator('#miniPlay').click();await q.waitForFunction(()=>document.querySelector('#audio').getAttribute('src')?.startsWith('/api/stream/')&&!document.querySelector('#audio').paused);
  await q.waitForFunction(()=>document.querySelector('#audio').currentTime>.2);
  console.log('PASS blocked worker: FFmpeg fallback');await q.close();
 }finally{await b.close()}
})().catch(e=>{console.error(e);process.exitCode=1});
