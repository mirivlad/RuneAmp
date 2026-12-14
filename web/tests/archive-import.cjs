// End-to-end upload of a generated 7z into an isolated real server.
const {chromium}=require(process.env.PLAYWRIGHT_MODULE||'playwright');
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),os=require('node:os'),net=require('node:net');
const {spawn,execFileSync}=require('node:child_process'),{randomUUID}=require('node:crypto');
const root=fs.mkdtempSync(path.join(os.tmpdir(),'runeamp-archive-e2e-')),delay=ms=>new Promise(r=>setTimeout(r,ms));
(async()=>{let server,browser,logs='';try{
 const port=await new Promise(r=>{const s=net.createServer();s.listen(0,'127.0.0.1',()=>{const p=s.address().port;s.close(()=>r(p))})});
 const url='http://127.0.0.1:'+port,dirs=Object.fromEntries(['music','uploads','data'].map(d=>[d,path.join(root,d)]));for(const d of Object.values(dirs))fs.mkdirSync(d);
 const file=path.join(root,'Synthetic HVSC.7z');execFileSync('runeamp-archive-fixture',[file,'2000']);
 const password=randomUUID();assert(process.env.RUNEAMP_TEST_BIN);
 server=spawn(process.env.RUNEAMP_TEST_BIN,[],{env:{...process.env,RUNEAMP_INITIAL_PUBLICATION_POLICY:'unverified',RUNEAMP_USER:'admin',RUNEAMP_PASSWORD:password,RUNEAMP_MUSIC_WRITABLE:'1',RUNEAMP_MUSIC:dirs.music,RUNEAMP_UPLOADS:dirs.uploads,RUNEAMP_DATA:dirs.data,RUNEAMP_WEB:path.resolve(__dirname,'../dist'),RUNEAMP_LISTEN:'127.0.0.1:'+port,RUNEAMP_SECURE_COOKIE:'0'}});server.stderr.on('data',x=>logs+=x);
 for(let i=0;i<80;i++){if(await fetch(url+'/healthz').then(r=>r.ok).catch(()=>false))break;if(server.exitCode!==null||i===79)throw Error(logs);await delay(100)}
 browser=await chromium.launch({args:['--no-sandbox']});const p=await browser.newPage({viewport:{width:1280,height:800}}),errors=[];p.on('pageerror',e=>errors.push(String(e)));
 const r=await p.request.post(url+'/api/login',{headers:{'X-RuneAmp-Request':'1'},data:{name:'admin',password}});assert(r.ok(),await r.text());
 let statusRequests=0;p.on('request',r=>{if(r.method()==='GET'&&r.url().endsWith('/api/admin/archive-import'))statusRequests++});
 await p.goto(url+'/admin');await p.locator('#upload').waitFor({state:'visible'});await p.waitForFunction(()=>!document.querySelector('#upload').disabled);
 const response=p.waitForResponse(r=>r.url().includes('/api/import-archive')&&r.request().method()==='POST');
 await p.locator('#uploadFiles').setInputFiles(file);
 assert.equal((await response).status(),202);
 // The server job survives a page reload.
 await p.reload();await p.waitForFunction(()=>document.querySelector('#archiveStatus').textContent.includes('Завершено'),{},{timeout:20000});
 assert((await p.locator('#archiveStatus').textContent()).includes('треков: 2000'));
 const tracks=await p.request.get(url+'/api/library').then(r=>r.json());assert.equal(tracks.length,2000);assert(tracks.every(t=>t.format==='sid'&&t.songs===1));
 assert.equal((await p.request.get(url+'/api/admin/archive-import').then(r=>r.json())).indexed,2000);
 assert(await p.locator('#archiveCancel').isHidden());await p.waitForTimeout(500);const completedRequests=statusRequests;await p.waitForTimeout(4200);assert.equal(statusRequests,completedRequests,'no polling after completion');assert.deepEqual(errors,[]);console.log('PASS real 7z upload, 202 background job, reload recovery, 2000 SID entries');
}finally{await browser?.close();if(server){server.kill();await Promise.race([new Promise(r=>server.once('exit',r)),delay(1000)])}fs.rmSync(root,{recursive:true,force:true})}})().catch(e=>{console.error(e);process.exitCode=1});
