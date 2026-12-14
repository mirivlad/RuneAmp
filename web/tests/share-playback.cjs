// End-to-end test using an isolated real RuneAmp instance.
const {chromium}=require(process.env.PLAYWRIGHT_MODULE||'playwright');
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),os=require('node:os'),net=require('node:net');
const {spawn}=require('node:child_process'),{zipSync}=require('fflate');
const root=fs.mkdtempSync(path.join(os.tmpdir(),'runeamp-sharing-'));
const delay=ms=>new Promise(r=>setTimeout(r,ms));
function wave(){const sampleRate=8000,n=sampleRate*8,b=Buffer.alloc(44+n*2);b.write('RIFF');b.writeUInt32LE(b.length-8,4);b.write('WAVEfmt ',8);b.writeUInt32LE(16,16);b.writeUInt16LE(1,20);b.writeUInt16LE(1,22);b.writeUInt32LE(sampleRate,24);b.writeUInt32LE(sampleRate*2,28);b.writeUInt16LE(2,32);b.writeUInt16LE(16,34);b.write('data',36);b.writeUInt32LE(n*2,40);for(let i=0;i<n;i++)b.writeInt16LE(Math.round(1000*Math.sin(i*Math.PI*2*440/sampleRate)),44+i*2);return b}
function bmp(){const w=275,h=116,stride=(w*3+3)&~3,b=Buffer.alloc(54+stride*h);b.write('BM');b.writeUInt32LE(b.length,2);b.writeUInt32LE(54,10);b.writeUInt32LE(40,14);b.writeInt32LE(w,18);b.writeInt32LE(h,22);b.writeUInt16LE(1,26);b.writeUInt16LE(24,28);for(let y=0;y<h;y++)for(let x=0;x<w;x++){let i=54+y*stride+x*3;b[i]=25;b[i+1]=60;b[i+2]=190}return b}
(async()=>{
 let browser,server,logs='';try{
 const port=await new Promise((resolve,reject)=>{const s=net.createServer();s.on('error',reject);s.listen(0,'127.0.0.1',()=>{const p=s.address().port;s.close(()=>resolve(p))})});
 const url='http://127.0.0.1:'+port,dirs=Object.fromEntries(['music','uploads','data'].map(d=>[d,path.join(root,d)]));for(const d of Object.values(dirs))fs.mkdirSync(d);
 fs.writeFileSync(path.join(dirs.music,'Alpha.wav'),wave());fs.writeFileSync(path.join(dirs.music,'Beta.wav'),wave());fs.mkdirSync(path.join(dirs.music,'ZX'));fs.writeFileSync(path.join(dirs.music,'ZX','Gamma.wav'),wave());
 assert(process.env.RUNEAMP_TEST_BIN,'Set RUNEAMP_TEST_BIN to a compiled RuneAmp binary');
 server=spawn(process.env.RUNEAMP_TEST_BIN,[],{env:{...process.env,RUNEAMP_INITIAL_PUBLICATION_POLICY:'unverified',RUNEAMP_USER:'admin',RUNEAMP_PASSWORD:'test-admin-password',RUNEAMP_MUSIC:dirs.music,RUNEAMP_UPLOADS:dirs.uploads,RUNEAMP_DATA:dirs.data,RUNEAMP_WEB:path.resolve(__dirname,'../dist'),RUNEAMP_LISTEN:'127.0.0.1:'+port,RUNEAMP_SECURE_COOKIE:'0',RUNEAMP_PUBLIC_URL:url}});server.stdout.on('data',x=>logs+=x);server.stderr.on('data',x=>logs+=x);
 for(let i=0;i<80;i++){if(await fetch(url+'/healthz').then(r=>r.ok).catch(()=>false))break;if(server.exitCode!==null)throw Error(logs);if(i===79)throw Error('server timeout '+logs);await delay(100)}
 browser=await chromium.launch({executablePath:process.env.CHROME_BIN||undefined,args:['--no-sandbox']});
 const owner=await browser.newContext({permissions:['clipboard-read','clipboard-write']}),page=await owner.newPage({viewport:{width:1440,height:900}}),errors=[];page.on('pageerror',e=>errors.push(String(e)));
 const jsonHeaders={'X-RuneAmp-Request':'1','Content-Type':'application/json'};
 const register=await owner.request.post(url+'/api/register',{headers:jsonHeaders,data:{name:'alice',password:'test-password'}});assert(register.ok(),await register.text());
 const tracks=await owner.request.get(url+'/api/library').then(r=>r.json());assert.equal(tracks.length,3);const alpha=tracks.find(t=>t.name==='Alpha.wav'),beta=tracks.find(t=>t.name==='Beta.wav'),gamma=tracks.find(t=>t.name==='Gamma.wav');
 let r=await owner.request.put(url+'/api/personal-playlists',{headers:jsonHeaders,data:{name:'Private selection',ids:[beta.id,alpha.id]}});assert(r.ok(),await r.text());
 await page.addInitScript(ids=>{if(window===window.top&&!localStorage.getItem('runeamp-queue-v1'))localStorage.setItem('runeamp-queue-v1',JSON.stringify({ids,current:ids[0],selected:ids[0]}))},[alpha.id,beta.id]);
 await page.goto(url+'/library');await page.waitForFunction(()=>document.querySelector('#account').textContent.includes('alice')&&document.querySelector('#playlistcount').textContent==='2');
 await page.locator('#openPlayer').click();await page.locator('#nativeSkinSettings').click();
 await page.locator('#skinFile').setInputFiles({name:'Red test.wsz',mimeType:'application/zip',buffer:Buffer.from(zipSync({'main.bmp':bmp(),'private.txt':Buffer.from('not a skin resource')}))});
 await page.waitForFunction(()=>document.querySelector('#playerWindow').classList.contains('imported-skin'));
 const shareRequests=[];page.on('request',req=>{if(req.method()==='POST'&&req.url().endsWith('/api/shares'))shareRequests.push(req.postDataJSON())});
 // Share the queued non-current track without changing selection or playback,
 // both in the desktop window and in a mobile full-screen player.
 for(const width of [1440,390,320]){
  await page.setViewportSize({width,height:800});
  const q=page.locator('#queue').getByRole('button',{name:'Поделиться Beta.wav',exact:true});await q.waitFor();
  assert(await q.evaluate(b=>{const r=b.getBoundingClientRect(),c=b.closest('.track').getBoundingClientRect();return r.left>=c.left-1&&r.right<=c.right+1&&r.bottom<=c.bottom+1}));
  await q.click();await page.locator('#shareDialog').waitFor({state:'visible'});
  assert.equal(await page.locator('#shareTarget').textContent(),'Beta.wav');await page.locator('#shareURL').waitFor({state:'visible'});
  await page.locator('#shareClose').click();assert.equal(await page.locator('#now').textContent(),'Alpha.wav');
  assert((await page.locator('#queue .selected').textContent()).includes('Alpha.wav'));
 }
 await page.locator('#wszMin').click();
 for(const width of [320,390,1440]){
  await page.setViewportSize({width,height:800});
  assert(await page.locator('#miniShare').evaluate(b=>{const r=b.getBoundingClientRect(),p=b.closest('.mini').getBoundingClientRect(),o=document.querySelector('#miniOpen').getBoundingClientRect();return r.left>=p.left&&r.right<=p.right&&r.right<=o.left&&o.right<=innerWidth+1}));
  await page.locator('#miniShare').click();await page.locator('#shareDialog').waitFor({state:'visible'});
  assert.equal(await page.locator('#shareTarget').textContent(),'Alpha.wav');await page.locator('#shareURL').waitFor({state:'visible'});
  await page.locator('#shareClose').click();
 }
 // The ordinary library action still opens the same dialog.
 await page.locator('#library').getByRole('button',{name:'Поделиться Alpha.wav',exact:true}).click();
 await page.locator('#shareURL').waitFor({state:'visible'});await page.locator('#shareClose').click();
 await page.locator('#miniShare').click();
 await page.locator('#shareURL').waitFor({state:'visible'});
 const pixel=await page.locator('#sharePreview').evaluate(c=>Array.from(c.getContext('2d').getImageData(354,262,1,1).data));assert(pixel[0]>150&&pixel[1]<100&&pixel[2]<80,'actual skin pixel '+pixel);
 const crop=await page.locator('#sharePreview').evaluate(c=>{const ctx=c.getContext('2d');return {size:[c.width,c.height],edges:[[20,315],[1180,315],[600,20],[600,610]].map(([x,y])=>Array.from(ctx.getImageData(x,y,1,1).data))}});assert.deepEqual(crop.size,[1200,630]);assert(crop.edges.every(p=>p.join(',')==='36,40,33,255'),'safe area margins');
 const single=await page.locator('#shareURL').inputValue();assert(single.startsWith(url+'/s/'));const singleToken=single.split('/').pop();await page.waitForFunction(()=>document.querySelector('#shareStatus').textContent==='Ссылка скопирована');assert.equal(await page.evaluate(()=>navigator.clipboard.readText()),single);
 await page.locator('#shareClose').click();
 await page.locator('#listsNav').click();await page.locator('#listsCatalog .playlist-card').getByRole('button',{name:'Открыть Private selection'}).click();await page.locator('#listDetails').getByRole('button',{name:'Поделиться',exact:true}).click();assert.equal(await page.locator('#shareSkin,#shareTTL').count(),0);await page.locator('#shareURL').waitFor({state:'visible'});const playlist=await page.locator('#shareURL').inputValue();await page.locator('#shareClose').click();
 const created=await owner.request.get(url+'/api/shares').then(r=>r.json());assert(created.every(s=>s.expires===0&&s.skin==='default'));assert(shareRequests.length>0&&shareRequests.every(s=>s.skin==='default'&&s.ttl===0&&!('skinArchive' in s)&&typeof s.preview==='string'));for(const link of created){if(link.token!==singleToken&&link.token!==playlist.split('/').pop()){const deleted=await owner.request.delete(url+'/api/shares/'+link.token,{headers:jsonHeaders});assert(deleted.ok())}}
 // Exercise selected group drag, recursive folder drag, reordering and persistence
 // using the listener's ordinary playlist page (not administration).
 await page.locator('#listsNav').click();await page.locator('#userNewList').click();await page.locator('#editorName').fill('Drag test');
 const available=page.locator('#editorLibrary .catalog-row');await available.nth(1).waitFor();
 await available.nth(0).locator('.info').click();await available.nth(1).locator('.info').click({modifiers:['Shift']});
 assert((await page.locator('#editorAddSelected').textContent()).includes('(2)'));
 await available.nth(0).dragTo(page.locator('#editorTracks'));await page.waitForFunction(()=>document.querySelector('#editorTrackCount').textContent.startsWith('2 / 2'));
 await page.locator('#editorFolders button[title="ZX"]').dragTo(page.locator('#editorTracks'),{targetPosition:{x:50,y:180}});
 await page.waitForFunction(()=>document.querySelector('#editorTrackCount').textContent.startsWith('3 / 3'));
 const members=page.locator('#editorTracks .catalog-row');await members.nth(2).dragTo(members.nth(0));
 await page.waitForFunction(()=>document.querySelector('#editorTracks .catalog-row strong').textContent.includes('Gamma'));
 await page.locator('#editorSave').click();await page.locator('#listEditor').waitFor({state:'hidden'});
 const lists=await owner.request.get(url+'/api/personal-playlists').then(r=>r.json());assert.deepEqual(lists.find(p=>p.name==='Drag test').ids,[gamma.id,alpha.id,beta.id]);
 const guest=await browser.newContext({viewport:{width:393,height:738},hasTouch:true}),listener=await guest.newPage();listener.on('pageerror',e=>errors.push(String(e)));
 const saved=JSON.stringify({ids:[alpha.id],current:alpha.id,selected:alpha.id});
 await listener.addInitScript(saved=>{if(window===window.top&&!localStorage.getItem('runeamp-queue-v1'))localStorage.setItem('runeamp-queue-v1',saved)},saved);
 r=await guest.request.get(single);assert(r.ok());let html=await r.text();assert(html.includes('property="og:title" content="Трек: Alpha.wav"')&&html.includes(single+'/preview.png'));
 r=await guest.request.get(playlist);assert(r.ok());html=await r.text();assert(html.includes('property="og:title" content="Плейлист: Private selection"')&&html.includes('Плейлист в RuneAmp · 2 композиций')&&html.includes('property="og:image:width" content="1200"')&&html.includes('property="og:image:height" content="630"'));
 r=await guest.request.get(single.replace('/s/','/api/shares/')+'/skin');assert.equal(r.status(),404);
 r=await guest.request.get(single+'/preview.png');assert(r.ok()&&r.headers()['content-type']==='image/png');assert.equal((await r.body()).subarray(1,4).toString(),'PNG');
 await listener.goto(playlist);await listener.waitForFunction(()=>document.querySelector('#playlistcount').textContent==='2'&&!document.querySelector('#playerWindow').hidden);
 assert.equal(await listener.locator('#now').textContent(),'Beta.wav');assert(await listener.locator('#playerWindow').isVisible());assert(await listener.locator('#publicPage').isVisible());assert(await listener.locator('#homeHero').isVisible());assert.equal(await listener.locator('#home').getAttribute('aria-current'),'page');assert(await listener.locator('#playlistBody').isVisible());assert.equal(await listener.locator('#sharedPage').count(),0);assert((await listener.locator('#queue .track').nth(1).textContent()).includes('Alpha.wav'));
 assert.equal(await listener.locator('#playerWindow').getAttribute('data-skin'),'silver');assert(!(await listener.locator('#playerWindow').evaluate(e=>e.classList.contains('imported-skin'))));if(await listener.locator('#audio').evaluate(a=>a.paused))await listener.locator('#play').click();
 await listener.waitForFunction(()=>{const a=document.querySelector('#audio');return !a.paused&&a.currentTime>0},{},{timeout:15000});
 await listener.waitForTimeout(500);assert.equal(await listener.evaluate(()=>localStorage.getItem('runeamp-queue-v1')),saved);
 // The link uses the normal SPA; navigation must not replace its temporary queue.
 await listener.locator('#minimize').click();await listener.locator('#libraryNav').click();
 await listener.waitForURL('**/library');assert(await listener.locator('#libraryPanel').isVisible());assert.equal(await listener.locator('#playlistcount').textContent(),'2');assert.equal(await listener.locator('#now').textContent(),'Beta.wav');assert.equal(await listener.evaluate(()=>localStorage.getItem('runeamp-queue-v1')),saved);
 await listener.locator('#home').click();assert(await listener.locator('#homeHero').isVisible());assert.equal(await listener.locator('#playlistcount').textContent(),'2');
 await listener.setViewportSize({width:1440,height:900});
 const styled=await owner.request.post(url+'/api/shares',{headers:jsonHeaders,data:{kind:'track',target:alpha.id,skin:'classic',ttl:0}});assert(styled.ok(),await styled.text());const styledLink=await styled.json();
 await listener.goto(styledLink.url);await listener.waitForFunction(()=>document.querySelector('#playlistcount').textContent==='1'&&!document.querySelector('#playerWindow').hidden);
 assert.equal(await listener.locator('#playerWindow').getAttribute('data-skin'),'classic');assert.equal(await listener.evaluate(()=>localStorage.getItem('runeamp-visual-v1')),null);
 await listener.evaluate(()=>localStorage.setItem('runeamp-visual-v1',JSON.stringify({skin:'blue',explicit:true})));
 await listener.goto(styledLink.url);await listener.waitForFunction(()=>document.querySelector('#playlistcount').textContent==='1'&&!document.querySelector('#playerWindow').hidden);
 assert.equal(await listener.locator('#playerWindow').getAttribute('data-skin'),'blue');
 assert((await owner.request.delete(url+'/api/shares/'+styledLink.token,{headers:jsonHeaders})).ok());
 await listener.goto(single);await listener.waitForFunction(()=>document.querySelector('#playlistcount').textContent==='1'&&!document.querySelector('#playerWindow').hidden);
 assert.equal(await listener.locator('#now').textContent(),'Alpha.wav');assert.equal(await listener.locator('#playerWindow').getAttribute('data-skin'),'blue');assert(!(await listener.locator('#playerWindow').evaluate(e=>e.classList.contains('imported-skin'))));assert(await listener.locator('#homeHero').isVisible());assert(await listener.locator('#playlistBody').isVisible());assert.equal(await listener.locator('#home').getAttribute('aria-current'),'page');assert.equal(await listener.locator('#sharedPage').count(),0);
 await listener.setViewportSize({width:393,height:738});
 await listener.goto(url+'/library');await listener.waitForFunction(()=>document.querySelector('#playlistcount').textContent==='1');assert.equal(await listener.locator('#now').textContent(),'Alpha.wav');
 // Long press through Chromium's real touch input, then tap another track.
 const first=listener.locator('#library .track').nth(0).locator('.info');await first.waitFor();await first.evaluate(e=>e.scrollIntoView({block:'center',inline:'nearest'}));await delay(200);
 const rect=await first.boundingBox(),cdp=await guest.newCDPSession(listener),point={x:rect.x+10,y:rect.y+Math.min(10,rect.height/2)};
 assert(await listener.evaluate(({x,y})=>!!document.elementFromPoint(x,y)?.closest('#library .track'),point),'touch target not visible '+JSON.stringify(point));await cdp.send('Input.dispatchTouchEvent',{type:'touchStart',touchPoints:[point]});await delay(650);await cdp.send('Input.dispatchTouchEvent',{type:'touchEnd',touchPoints:[]});
 await listener.waitForFunction(()=>document.querySelector('#selectedTracks').textContent==='1 выбрано',{},{timeout:3000});
 assert(!(await listener.locator('#serviceActions').isVisible()),'long press should select, not open a dialog');
 await listener.locator('#library .track').nth(1).locator('.info').tap();assert.equal(await listener.locator('#selectedTracks').textContent(),'2 выбрано');

 await page.locator('#listsNav').click();await page.locator('#manageShares').click();await page.waitForFunction(()=>document.querySelectorAll('#shareListItems .catalog-row').length===2);page.once('dialog',d=>d.accept());await page.locator('#shareListItems .catalog-row').filter({hasText:'Alpha.wav'}).getByRole('button',{name:'Отозвать'}).click();await page.waitForFunction(()=>document.querySelectorAll('#shareListItems .catalog-row').length===1);
 assert.deepEqual(errors,[]);
 for(const endpoint of [single,single+'/preview.png',single.replace('/s/','/api/shares/'),single.replace('/s/','/api/shares/')+'/skin'])assert.equal((await guest.request.get(endpoint)).status(),404);
 console.log('PASS real server: queue and mini-player sharing, WSZ preview, private playlist, guest playback, saved queue isolation, Open Graph, revoke, group/folder drag and touch long press');
 }finally{await browser?.close();if(server){server.kill();await new Promise(r=>{if(server.exitCode!==null)return r();server.once('exit',r);setTimeout(r,1000).unref()})}fs.rmSync(root,{recursive:true,force:true})}
})().catch(e=>{console.error(e);process.exitCode=1});
