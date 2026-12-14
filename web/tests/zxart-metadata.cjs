const {chromium}=require(process.env.PLAYWRIGHT_MODULE||'playwright');
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),os=require('node:os'),net=require('node:net');
const {spawn,execFileSync}=require('node:child_process'),{randomUUID,createHash}=require('node:crypto'),{tonePT3}=require('./chip-fixture.cjs');
const root=fs.mkdtempSync(path.join(os.tmpdir(),'runeamp-zxart-e2e-')),delay=ms=>new Promise(r=>setTimeout(r,ms));
(async()=>{let server,browser,logs='';try{
 const port=await new Promise(r=>{const s=net.createServer();s.listen(0,'127.0.0.1',()=>{const p=s.address().port;s.close(()=>r(p))})});
 const url='http://127.0.0.1:'+port,dirs=Object.fromEntries(['music','uploads','data'].map(d=>[d,path.join(root,d)]));for(const d of Object.values(dirs))fs.mkdirSync(d);
 const original=tonePT3(),different=Buffer.from(original);different[different.length-1]^=1;
 for(const [folder,bytes] of [['exact',original],['review',different]]){fs.mkdirSync(path.join(dirs.music,folder));fs.writeFileSync(path.join(dirs.music,folder,'Example.pt3'),bytes)}
 for(let i=0;i<135;i++)fs.writeFileSync(path.join(dirs.music,'bulk-'+i+'.pt3'),different);
 const password=randomUUID();assert(process.env.RUNEAMP_TEST_BIN);
 server=spawn(process.env.RUNEAMP_TEST_BIN,[],{env:{...process.env,RUNEAMP_INITIAL_PUBLICATION_POLICY:'unverified',RUNEAMP_USER:'admin',RUNEAMP_PASSWORD:password,RUNEAMP_MUSIC_WRITABLE:'1',RUNEAMP_MUSIC:dirs.music,RUNEAMP_UPLOADS:dirs.uploads,RUNEAMP_DATA:dirs.data,RUNEAMP_WEB:path.resolve(__dirname,'../dist'),RUNEAMP_LISTEN:'127.0.0.1:'+port,RUNEAMP_SECURE_COOKIE:'0'}});server.stderr.on('data',x=>logs+=x);
 for(let i=0;i<80;i++){if(await fetch(url+'/healthz').then(r=>r.ok).catch(()=>false))break;if(server.exitCode!==null||i===79)throw Error(logs);await delay(100)}
 // A preloaded catalog and cached original SHA avoid any external traffic in CI.
 const record={id:1,title:'Example',internalTitle:'Example',url:'https://zxart.ee/music/1',originalUrl:'https://zxart.ee/file/id:1/filename:Example.pt3',originalFileName:'Example.pt3',type:'PT3',year:1998,authorIds:[7]};
 execFileSync('python3',['-c',`import sqlite3,sys,time
db=sqlite3.connect(sys.argv[1])
db.execute("INSERT INTO zxart_authors VALUES(7,'Composer')")
db.execute("INSERT INTO zxart_catalog(id,record,hash) VALUES(1,?,?)",(sys.argv[2],sys.argv[3]))
db.execute("INSERT INTO zxart_cache VALUES(1,?)",(int(time.time()),))
db.commit()`,path.join(dirs.data,'runeamp.db'),JSON.stringify(record),createHash('sha256').update(original).digest('hex')]);
 browser=await chromium.launch({args:['--no-sandbox']});const p=await browser.newPage({viewport:{width:1280,height:800}}),errors=[];p.on('pageerror',e=>errors.push(String(e)));
 const r=await p.request.post(url+'/api/login',{headers:{'X-RuneAmp-Request':'1'},data:{name:'admin',password}});assert(r.ok(),await r.text());
 let polls=0;p.on('request',r=>{if(r.method()==='GET'&&r.url().endsWith('/api/admin/zxart'))polls++});
 await p.goto(url+'/admin');await p.locator('#adminLibrary .admin-dropdown').evaluate(e=>e.open=true);await p.locator('#zxartOpen').click();
 await p.waitForFunction(()=>document.querySelector('#zxartStatus').textContent.includes('Не запускалось'));
 const initialTracks=await p.request.get(url+'/api/library').then(r=>r.json());
 const started=await p.request.post(url+'/api/admin/zxart',{headers:{'X-RuneAmp-Request':'1'},data:{action:'start',mode:'fill',verify:true,ids:initialTracks.filter(t=>t.path.includes('/')).map(t=>t.id)}});assert(started.ok());await p.locator('#zxartClose').click();await p.locator('#adminLibrary .admin-dropdown').evaluate(e=>e.open=true);await p.locator('#zxartOpen').click();await p.waitForFunction(()=>document.querySelector('#zxartStatus').textContent.includes('Завершено'));
 await p.locator('#zxartMatches button').filter({hasText:'Применить'}).waitFor();
 let ts=await p.request.get(url+'/api/library').then(r=>r.json());assert.equal(ts.find(t=>t.path.startsWith('exact/')).year,'1998');assert.equal(ts.find(t=>t.path.startsWith('exact/')).metadataOrigins.year.method,'sha256');assert(!ts.find(t=>t.path.startsWith('review/')).year);
 assert((await p.locator('#zxartCounts').textContent()).includes('Подтверждено по файлу: 1'));
 await p.locator('#zxartMatches button').filter({hasText:'Применить'}).click();await p.waitForFunction(()=>!document.querySelector('#zxartMatches button'));
 ts=await p.request.get(url+'/api/library').then(r=>r.json());assert.equal(ts.find(t=>t.path.startsWith('review/')).metadataOrigins.year.method,'manual');
 // Populate pre-existing 0.14.0 proposals (no external queries, no rescan).
 const pending=ts.filter(t=>t.name.startsWith('bulk-')).map(t=>({trackID:t.id,name:t.name,sha256:createHash('sha256').update(different).digest('hex'),state:'proposed',records:[{...record,originalFileName:t.name}]}));
 execFileSync('python3',['-c',`import sqlite3,sys,json
db=sqlite3.connect(sys.argv[1])
for m in json.loads(sys.argv[2]):db.execute("INSERT OR REPLACE INTO zxart_matches VALUES(?,?)",(m["trackID"],json.dumps(m)))
db.commit()`,path.join(dirs.data,'runeamp.db'),JSON.stringify(pending)]);
 await p.locator('#zxartClose').click();await p.locator('#adminLibrary .admin-dropdown').evaluate(e=>e.open=true);await p.locator('#zxartOpen').click();
 await p.waitForFunction(()=>document.querySelector('#zxartPage').textContent.includes('из 135'));
 await p.locator('#zxartSelectAll').click();await p.waitForFunction(()=>document.querySelector('#zxartSelectedCount').textContent.includes('135'));
 let confirmations=0,requests=0;
 p.on('dialog',d=>{confirmations++;void d.accept()});p.on('request',r=>{if(r.url().endsWith('/api/admin/zxart/bulk'))requests++});
 await p.locator('#zxartApplySelected').click();await p.waitForFunction(()=>document.querySelector('#zxartBulkStatus').textContent.includes('Готово')&&document.querySelector('#zxartBulkStatus').textContent.includes('Применено: 135'));
 assert.equal(confirmations,1);assert.equal(requests,2);await p.waitForFunction(()=>document.querySelector('#zxartPage').textContent==='Нет записей');
 const finalTracks=await p.request.get(url+'/api/library').then(r=>r.json());assert.equal(finalTracks.filter(t=>t.name.startsWith('bulk-')&&t.year==='1998').length,135);
 await p.waitForTimeout(500);const completed=polls;await p.waitForTimeout(3200);assert.equal(polls,completed);
 assert.deepEqual(fs.readFileSync(path.join(dirs.music,'exact','Example.pt3')),original);assert.deepEqual(fs.readFileSync(path.join(dirs.music,'review','Example.pt3')),different);
 await p.locator('#zxartClose').click();await p.reload();assert.equal((await p.request.get(url+'/api/admin/zxart').then(r=>r.json())).state,'done');assert.deepEqual(errors,[]);
 console.log('PASS ZX-Art real server: cached catalog, exact hash, manual review, metadata provenance, unchanged music, terminal polling, reload');
}finally{await browser?.close();if(server){server.kill();await Promise.race([new Promise(r=>server.once('exit',r)),delay(1000)])}fs.rmSync(root,{recursive:true,force:true})}})().catch(e=>{console.error(e);process.exitCode=1});
