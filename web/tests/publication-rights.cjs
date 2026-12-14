const playwright=require(process.env.PLAYWRIGHT_MODULE||'playwright');
const browserName=process.env.RIGHTS_TEST_BROWSER||'chromium';
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),os=require('node:os'),net=require('node:net');
const {spawn}=require('node:child_process'),{randomUUID}=require('node:crypto');
const root=fs.mkdtempSync(path.join(os.tmpdir(),'runeamp-rights-e2e-')),delay=ms=>new Promise(r=>setTimeout(r,ms));
(async()=>{let server,browser,logs='';try{
 const port=await new Promise(r=>{const s=net.createServer();s.listen(0,'127.0.0.1',()=>{const p=s.address().port;s.close(()=>r(p))})});
 const url='http://127.0.0.1:'+port,dirs=Object.fromEntries(['music','uploads','data'].map(d=>[d,path.join(root,d)]));for(const d of Object.values(dirs))fs.mkdirSync(d);
 fs.writeFileSync(path.join(dirs.music,'Alpha.mp3'),Buffer.alloc(500,1));fs.writeFileSync(path.join(dirs.music,'Beta.mp3'),Buffer.alloc(500,2));fs.writeFileSync(path.join(dirs.music,'Alpha.license'),'SPDX-License-Identifier: CC-BY-4.0');
 const password=randomUUID();
 server=spawn(process.env.RUNEAMP_TEST_BIN,[],{env:{...process.env,RUNEAMP_INITIAL_PUBLICATION_POLICY:'private',RUNEAMP_USER:'admin',RUNEAMP_PASSWORD:password,RUNEAMP_MUSIC:dirs.music,RUNEAMP_UPLOADS:dirs.uploads,RUNEAMP_DATA:dirs.data,RUNEAMP_WEB:path.resolve(__dirname,'../dist'),RUNEAMP_LISTEN:'127.0.0.1:'+port}});server.stderr.on('data',x=>logs+=x);
 for(let i=0;i<100;i++){if(await fetch(url+'/healthz').then(r=>r.ok).catch(()=>false))break;if(server.exitCode!==null||i===99)throw Error(logs);await delay(100)}
 browser=await playwright[browserName].launch(browserName==='chromium'?{executablePath:process.env.CHROME_BIN||undefined,args:['--no-sandbox']}:{});
 const admin=await browser.newPage({viewport:{width:1280,height:800}}),guest=await browser.newPage(),errors=[];
 admin.on('pageerror',e=>errors.push(String(e)));guest.on('pageerror',e=>errors.push(String(e)));
 const headers={'X-RuneAmp-Request':'1'};
 assert((await admin.request.post(url+'/api/login',{headers,data:{name:'admin',password}})).ok());
 const tracks=await admin.request.get(url+'/api/library').then(r=>r.json());assert.equal(tracks.length,2);
 const id=tracks.find(t=>t.name==='Alpha.mp3').id;
 assert.equal((await guest.request.get(url+'/api/media/'+id)).status(),404);
 await admin.goto(url+'/admin?tab=rights');
 await admin.locator('#rightsResults').getByText(/Alpha.mp3/).waitFor();
 // Verify rendered layout at desktop and mobile widths in both themes.
 for(const width of [1280,390])for(const light of [true,false]){
  await admin.setViewportSize({width,height:800});
  await admin.evaluate(light=>document.body.classList.toggle('light',light),light);
  const rows=await admin.locator('#rightsResults .rights-result-row').evaluateAll(rows=>rows.map(row=>{
   const check=row.querySelector('input'),r=row.getBoundingClientRect();
   return {x:check.getBoundingClientRect().x,overflow:row.scrollWidth>row.clientWidth+1,display:getComputedStyle(row).display,right:r.right};
  }));
  assert.equal(rows.length,2);
  assert(rows.every(row=>row.display==='grid'&&!row.overflow&&row.right<=width));
  assert(Math.abs(rows[0].x-rows[1].x)<1,'checkbox column alignment');
  await admin.locator('#rightsResults .rights-result-row').filter({hasText:'Alpha.mp3'}).getByRole('button',{name:'Изменить'}).click();
  await admin.locator('#rightsDialog[open]').waitFor({state:'visible'});
  const layout=await admin.locator('#rightsDialog').evaluate(d=>{
   const r=d.getBoundingClientRect(),field=d.querySelector('label'),input=field.querySelector('select');
   return {width:r.width,left:r.left,right:r.right,radius:getComputedStyle(d).borderRadius,vertical:input.getBoundingClientRect().top>field.getBoundingClientRect().top,overflow:d.scrollWidth>d.clientWidth+1};
  });
  assert(layout.width<=640&&layout.left>=0&&layout.right<=width&&layout.radius==='14px'&&layout.vertical&&!layout.overflow,JSON.stringify(layout));
  await admin.locator('#rightsCancel').click();
 }
 await admin.setViewportSize({width:1280,height:800});

 await admin.locator('#rightsResults .rights-result-row').filter({hasText:'Alpha.mp3'}).getByRole('button',{name:'Изменить'}).click();
 await admin.locator('#rightsScan').click();
 await admin.getByRole('button',{name:'Использовать как основание после проверки'}).click();
 assert.equal(await admin.locator('#rightsLicense').inputValue(),'CC-BY-4.0');
 await admin.locator('#rightsCredit').fill('Test author; test source');
 await admin.locator('#rightsVisibility').selectOption('public');
 await admin.locator('#rightsApply').click();
 await admin.locator('#rightsDialog').waitFor({state:'hidden'});
 admin.on('dialog',d=>d.accept());
 await admin.locator('#rightsPolicy').selectOption('licensed');
 await admin.locator('#saveRightsPolicy').click();
 await admin.locator('#rightsStatus').getByText('Политика сохранена').waitFor();
 const publicTracks=await guest.request.get(url+'/api/library').then(r=>r.json());assert.equal(publicTracks.length,1);assert.equal(publicTracks[0].id,id);
 assert.equal((await guest.request.get(url+'/api/media/'+id)).status(),200);
 await guest.goto(url+'/library');
 await guest.locator('#reportRights').click();
 await guest.locator('#rightsReportID').fill(id);
 await guest.locator('#rightsReportContact').fill('author@example.test');
 await guest.locator('#rightsReportReason').fill('Test rights documentation');
 await guest.locator('#rightsReportSend').click();
 await guest.locator('#rightsReportDialog').waitFor({state:'hidden'});
 await admin.locator('#tabClaims').click();
 assert(new URL(admin.url()).searchParams.get('tab')==='claims');
 assert(await admin.locator('#adminRights').isHidden());
 await admin.locator('#rightsRefreshClaims').click();
 await admin.locator('#rightsClaimFilter').selectOption('pending');
 await admin.locator('#rightsClaims').getByRole('button',{name:'Снять с публикации'}).click();
 await admin.locator('#rightsClaimNote').fill('Test complaint accepted');
 await admin.locator('#rightsClaimAccept').click();
 await admin.locator('#rightsClaimFilter').selectOption('hide');
 await admin.locator('#rightsClaims').getByText(/Снято с публикации/).waitFor();
 await admin.reload();
 await admin.locator('#adminClaims').waitFor({state:'visible'});
 await admin.locator('#rightsClaims').getByText(/Снято с публикации/).waitFor();
 assert.equal((await guest.request.get(url+'/api/media/'+id)).status(),404);
 assert.equal((await admin.request.get(url+'/api/media/'+id)).status(),200);
 assert.deepEqual(errors,[]);
 console.log('PASS publication rights: default private, discovery, edit, policy, guest complaint, takedown, administrator playback');
 }finally{await browser?.close();if(server){server.kill();await Promise.race([new Promise(r=>server.once('exit',r)),delay(1000)])}fs.rmSync(root,{recursive:true,force:true})}
})().catch(e=>{console.error(e);process.exitCode=1});
