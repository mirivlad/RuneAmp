const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),os=require('node:os'),net=require('node:net');
const {spawn}=require('node:child_process'),{randomUUID,createHash}=require('node:crypto');
const playwright=require(process.env.PLAYWRIGHT_MODULE||'playwright'),name=process.env.RIGHTS_TEST_BROWSER||'chromium';
const {toneMOD}=require('./tracker-fixture.cjs'),{tonePT3,toneTS,toneYM}=require('./chip-fixture.cjs'),{toneSID}=require('./sid-fixture.cjs');
const delay=ms=>new Promise(r=>setTimeout(r,ms));
(async()=>{let server,browser,logs='';const root=fs.mkdtempSync(path.join(os.tmpdir(),'runeamp-admin-test-'));try{
 const port=await new Promise(r=>{const s=net.createServer();s.listen(0,'127.0.0.1',()=>{const p=s.address().port;s.close(()=>r(p))})});
 const url='http://127.0.0.1:'+port,dirs=Object.fromEntries(['music','uploads','data'].map(d=>[d,path.join(root,d)]));for(const d of Object.values(dirs))fs.mkdirSync(d);
 for(const [file,b] of Object.entries({'tone.mod':toneMOD(),'old.m15':toneMOD(true),'tone.pt3':tonePT3(),'tone.ts':toneTS(),'tone.ym':toneYM(),'tone.sid':toneSID()}))fs.writeFileSync(path.join(dirs.music,file),b);
 const password=randomUUID();
 server=spawn(process.env.RUNEAMP_TEST_BIN,[],{env:{...process.env,RUNEAMP_DEMOZOO_API_KEY:'',RUNEAMP_SEARXNG_URL:'',RUNEAMP_RIGHTS_BOTB:'',RUNEAMP_MODARCHIVE_API_KEY:'',RUNEAMP_RIGHTS_DISABLED_PROVIDERS:'',RUNEAMP_INITIAL_PUBLICATION_POLICY:'private',RUNEAMP_INITIAL_REGISTRATION_MODE:'open',RUNEAMP_USER:'admin',RUNEAMP_PASSWORD:password,RUNEAMP_MUSIC:dirs.music,RUNEAMP_UPLOADS:dirs.uploads,RUNEAMP_DATA:dirs.data,RUNEAMP_WEB:path.resolve(__dirname,'../dist'),RUNEAMP_LISTEN:'127.0.0.1:'+port}});server.stderr.on('data',x=>logs+=x);
 for(let i=0;i<100;i++){if(await fetch(url+'/healthz').then(r=>r.ok).catch(()=>false))break;if(server.exitCode!==null||i===99)throw Error(logs);await delay(100)}
 browser=await playwright[name].launch(name==='chromium'?{executablePath:process.env.CHROME_BIN||undefined,args:['--no-sandbox']}:{});const p=await browser.newPage({viewport:{width:1280,height:800}}),errors=[];
 p.on('pageerror',e=>errors.push(String(e)));
 const headers={'X-RuneAmp-Request':'1'};
 assert((await p.request.post(url+'/api/login',{headers,data:{name:'admin',password}})).ok());
 const tabs=[['library','tabLibrary','adminLibrary'],['playlists','tabLists','adminPlaylistTab'],['stations','tabStations','adminStations'],['skins','tabSkins','adminSkins'],['themes','tabThemes','adminThemes'],['rights','tabRights','adminRights'],['claims','tabClaims','adminClaims'],['users','tabUsers','adminUsers']];
 const check=async(tab,id,panel)=>{
  await p.locator('#'+panel).waitFor({state:'visible'});
  assert.equal(await p.locator('#'+id).getAttribute('aria-current'),'page');
  assert.equal(await p.locator('#'+panel).evaluate(e=>e.closest('#adminContent')!==null),true,panel+' outside adminContent');
  for(const [_,__,other] of tabs)if(other!==panel)assert(await p.locator('#'+other).isHidden(),other+' visible in '+tab);
  const overflow=await p.locator('#'+panel).evaluate(e=>({width:e.clientWidth,scroll:e.scrollWidth,rect:e.getBoundingClientRect().right,viewport:innerWidth}));
  assert(overflow.scroll<=overflow.width+2&&overflow.rect<=overflow.viewport+2,tab+' '+JSON.stringify(overflow));
 };
 await p.goto(url+'/admin');
 for(const width of [1280,390])for(const light of [false,true]){
  await p.setViewportSize({width,height:800});
  await p.evaluate(light=>document.body.classList.toggle('light',light),light);
  for(const [tab,id,panel] of tabs){await p.locator('#'+id).click();await check(tab,id,panel)}
  // Direct route with no tab restores the library instead of inheriting stale state.
  await p.evaluate(()=>{history.pushState(null,'','/admin');dispatchEvent(new PopStateEvent('popstate'))});
  await check(...tabs[0]);
  await p.locator('#tabRights').click();await p.locator('#tabUsers').click();await p.goBack();await check(...tabs[5]);await p.goForward();await check(...tabs[7]);
  // User panel must disappear on every public route.
  await p.locator('#adminBack').click();await p.locator('#publicPage').waitFor({state:'visible'});assert(await p.locator('#adminUsers').isHidden());
  await p.goto(url+'/admin?tab=users');await check(...tabs[7]);
  await p.locator('#tabLibrary').click();await check(...tabs[0]);
  for(const [button,modal,close] of [['adminFolderRights','folderRightsDialog','folderRightsClose'],['auditOpen','auditDialog','auditClose'],['zxartOpen','zxartDialog','zxartClose']]){
   if(button!=='adminFolderRights')await p.locator('#adminLibrary .admin-dropdown summary').click();
   await p.locator('#'+button).click();await p.locator('#'+modal+'[open]').waitFor({state:'visible'});
   const g=await p.locator('#'+modal).evaluate(e=>{const r=e.getBoundingClientRect();return {left:r.left,right:r.right,viewport:innerWidth,radius:getComputedStyle(e).borderRadius,scroll:e.scrollWidth,width:e.clientWidth}});
   assert(g.left>=0&&g.right<=g.viewport+1&&g.radius==='14px'&&g.scroll<=g.width+2,modal+' '+JSON.stringify(g));
   await p.locator('#'+close).click();await p.locator('#'+modal).waitFor({state:'hidden'});
   if(button!=='adminFolderRights'&&await p.locator('#adminLibrary .admin-dropdown').evaluate(e=>e.open))await p.locator('#adminLibrary .admin-dropdown summary').click();
  }
 }
 await p.setViewportSize({width:1280,height:800});
 await p.goto(url+'/admin?tab=library');await check(...tabs[0]);
 await p.locator('#adminLibrary .admin-dropdown summary').click();await p.locator('#auditOpen').click();
 await p.locator('#auditStart').waitFor({state:'visible'});await p.locator('#auditScope').selectOption('all');await p.locator('#auditStart').click();
 await p.locator('#auditStatus').getByText(/Завершено/).waitFor({timeout:120000});
 const audit=await p.locator('#auditStatus').textContent();
 assert(/6 \/ 6 · успешно 6 · ошибок 0/.test(audit),audit+' '+await p.locator('#auditResults').textContent());
 console.log('PASS real decoding audit: MOD, M15, PT3, TurboSound, YM, SID: '+audit);
 await p.locator('#auditClose').click();
 await p.locator('#tabRights').click();
 await p.locator('#rightsTab-sources').click();
 await p.locator('#rightsProvidersList').getByText('ModLand',{exact:true}).waitFor();
 const emptyML=p.getByRole('checkbox',{name:'Источник ModLand',exact:true});
 assert(await emptyML.isEnabled(),'official catalog can be selected before import');
 await emptyML.check();await p.locator('#rightsProvidersStatus').getByText('Настройки сохранены').waitFor();
 await p.waitForFunction(()=>Array.from(document.querySelectorAll('#rightsProvidersList input')).some(e=>e.getAttribute('aria-label')==='Источник ModLand'&&e.checked&&!e.disabled));
 await p.locator('#rightsCatalogAdvanced summary').click();

 p.on('dialog',d=>d.type()==='prompt'&&d.message().startsWith('Основание отзыва.')?d.accept('Fixture author revoked permission'):d.accept());
 const md5=createHash('md5').update(toneMOD()).digest('hex');
 await p.locator('#rightsCatalogFile').setInputFiles({name:'allmods_md5.txt',mimeType:'text/plain',buffer:Buffer.from(md5+' Protracker/Test Composer/tone.mod\n')});
 await p.locator('#rightsCatalogImport').click();
 await p.locator('#rightsCatalogStatus').getByText(/Импортировано 1 записей/).waitFor().catch(async e=>{console.error('CATALOG',await p.locator('#rightsCatalogStatus').textContent(),await p.request.get(url+'/api/admin/rights/catalog').then(r=>r.text()),errors);throw e});
 const ml=p.getByRole('checkbox',{name:'Источник ModLand',exact:true});await p.waitForFunction(()=>Array.from(document.querySelectorAll('#rightsProvidersList input')).some(e=>e.getAttribute('aria-label')==='Источник ModLand'&&e.checked));
 await ml.uncheck();await p.locator('#rightsProvidersStatus').getByText('Настройки сохранены').waitFor();
 await p.waitForFunction(()=>{const e=Array.from(document.querySelectorAll('#rightsProvidersList input')).find(e=>e.getAttribute('aria-label')==='Источник ModLand');return e&&!e.checked&&!e.disabled});
 await ml.check();
 await p.waitForFunction(async()=>{const p=await fetch('/api/admin/rights/providers').then(r=>r.json());return p.find(x=>x.id==='modland').enabled});
 await p.locator('#rightsCatalogProvider').selectOption('scene');assert.equal(await p.locator('#rightsCatalogFormat').inputValue(),'scene-list');await p.locator('#rightsCatalogFormat').selectOption('jsonl');
 const sha=createHash('sha256').update(toneMOD()).digest('hex');
 const record={sha256:sha,filename:'tone.mod',url:'https://example.test/work',license:'CC-BY-4.0',evidence:'Fixture release notice, CC-BY-4.0'};
 await p.locator('#rightsCatalogFile').setInputFiles({name:'scene.jsonl',mimeType:'application/json',buffer:Buffer.from(JSON.stringify(record)+'\n')});
 await p.locator('#rightsCatalogImport').click();await p.locator('#rightsCatalogStatus').getByText(/Импортировано 1 записей/).waitFor().catch(async e=>{console.error('CATALOG',await p.locator('#rightsCatalogStatus').textContent(),await p.request.get(url+'/api/admin/rights/catalog').then(r=>r.text()),errors);throw e});
 await p.locator('#rightsTab-authors').click();
 await p.locator('#rightsAuthorName').fill('RuneAmp');await p.locator('#rightsAuthorFormat').fill('sid');await p.locator('#rightsAuthorLicense').selectOption('CC-BY-NC-4.0');
 await p.locator('#rightsAuthorSource').fill('https://example.test/permission');await p.locator('#rightsAuthorEvidence').fill('Fixture permission for specific SID recordings, subject to attribution.');
 await p.locator('#rightsAuthorForm button[type=submit]').click();await p.locator('#rightsAuthorList').getByText(/RuneAmp · sid/).waitFor();
 // Explicit hash-bound manifest approval, inspect immutable entries and revoke.
 await p.locator('#rightsTrustedName').fill('Verified fixture');
 await p.locator('#rightsTrustedScope').fill('Only the listed complete recordings.');
 const manifestEntry={sha256:sha,author:'RuneAmp',license:'CC-BY-4.0',source:'https://example.test/permission',evidence:'Verified specific recording permission.'};
 await p.locator('#rightsTrustedFile').setInputFiles({name:'trusted.json',mimeType:'application/json',buffer:Buffer.from(JSON.stringify([manifestEntry]))});
 await p.locator('#rightsTrustedConfirm').check();
 await p.locator('#rightsTrustedForm button[type=submit]').click();
 await p.locator('#rightsTrustedList').getByText(/Verified fixture · Действует/).waitFor();
 await p.locator('#rightsTrustedList summary').click();
 await p.locator('#rightsTrustedList').getByText(/Verified specific recording permission/).waitFor();
 await p.locator('#rightsTrustedList').getByRole('button',{name:'Отозвать набор'}).click();
 await p.locator('#rightsTrustedList').getByText(/Verified fixture · Отозван/).waitFor();
 // New author-site registry; no outbound fetch in the browser fixture.
 await p.locator('#rightsAuthorSiteName').fill('RuneAmp');await p.locator('#rightsAuthorSiteURL').fill('https://artist.example.org/music');await p.locator('#rightsAuthorSiteForm button[type=submit]').click();
 await p.locator('#rightsAuthorSiteList').getByText('https://artist.example.org/music').waitFor();
 await p.locator('#rightsAuthorSiteList').getByRole('button',{name:'Удалить страницу'}).click();await p.locator('#rightsAuthorSiteList').getByText('Страницы не добавлены').waitFor();
 await p.locator('#rightsTab-sources').click();
 await p.locator('#rightsCatalogProvider').selectOption('demozoo');assert.equal(await p.locator('#rightsCatalogFormat').inputValue(),'demozoo-sql-gz');assert(await p.locator('#rightsCatalogDownload').isEnabled());
 const dump=['COPY public.demoscene_nick (id, releaser_id, name) FROM stdin;','1\t100\tRuneAmp','\\.','COPY public.productions_production (id, title, supertype) FROM stdin;','10\ttone\tmusic','\\.','COPY public.productions_production_author_nicks (production_id, nick_id) FROM stdin;','10\t1','\\.','COPY public.productions_productionlink (link_class, parameter, production_id) FROM stdin;','SceneOrgFile\t/music/test/tone.mod\t10','\\.','-- PostgreSQL database dump complete',''].join('\n');
 await p.locator('#rightsCatalogFile').setInputFiles({name:'demozoo-export.sql.gz',mimeType:'application/gzip',buffer:require('node:zlib').gzipSync(dump)});
 await p.locator('#rightsCatalogImport').click();
 await p.locator('#rightsCatalogStatus').getByText(/Demozoo: Импортировано 1 записей/).waitFor();
 await p.locator('#rightsCatalogProvider').selectOption('hvsc');assert.equal(await p.locator('#rightsCatalogFormat').inputValue(),'stil');assert(await p.locator('#rightsCatalogDownload').isEnabled());

 await p.locator('#rightsCatalogProvider').selectOption('botb-index');assert.equal(await p.locator('#rightsCatalogFormat').inputValue(),'botb-json');
 await p.locator('#rightsCatalogProvider').selectOption('amp');assert.equal(await p.locator('#rightsCatalogFormat').inputValue(),'amp-html');
 await p.locator('#rightsCatalogProvider').selectOption('sndh');assert.equal(await p.locator('#rightsCatalogFormat').inputValue(),'sndh-zip');
 for(const name of ['Scene.org (API)','CSDb (XML)','AMP (карточки)']){const c=p.getByRole('checkbox',{name:'Источник '+name,exact:true});assert(await c.isEnabled());assert(!(await c.isChecked()))}
 // Progress is server-owned and remains visible after a fresh page load.
 const runningCatalog={state:'downloading',provider:'modland',count:0,bytes:5*1048576,totalBytes:20*1048576,bytesPerSecond:1048576,started:Math.floor(Date.now()/1000)-5,updated:Math.floor(Date.now()/1000)};
 await p.route('**/api/admin/rights/catalog',async route=>{
  if(route.request().method()==='GET')await route.fulfill({json:runningCatalog});else await route.continue()
 });
 await p.reload();
 await p.locator('#rightsProvidersList').getByText('ModLand',{exact:true}).waitFor();
 await p.locator('#rightsCatalogProgress').waitFor({state:'visible'});
 await p.locator('#rightsCatalogStatus').getByText(/25%/).waitFor();
 assert.equal(await p.locator('#rightsCatalogProgress').evaluate(e=>e.value/e.max),0.25);
 runningCatalog.state='indexing';runningCatalog.phase='indexing';runningCatalog.count=12000;
 await p.locator('#rightsCatalogStatus').getByText(/12.000 записей/).waitFor();
 assert.equal(await p.locator('#rightsCatalogProgress').getAttribute('value'),null);
 await p.locator('#rightsTab-settings').click();
 await p.waitForFunction(()=>!document.getElementById('saveRightsPolicy').disabled);
 await p.locator('#rightsTab-sources').click();
 await p.unroute('**/api/admin/rights/catalog');
 await p.locator('#rightsCatalogProgress').waitFor({state:'hidden'});
 // Actual UI and persisted catalog integration in a real background job.
 await p.locator('#rightsTab-automatic').click();
 await p.locator('#rightsJobRecheck').check();await p.locator('#rightsJobScope').selectOption('retro');await p.locator('#rightsJobLocalOnly').check();
 await p.locator('#rightsJobStart').click();
 await p.locator('#rightsJobStatus').getByText(/Завершён/).waitFor({timeout:30000});
 const state=await p.request.get(url+'/api/admin/rights/search').then(r=>r.json());
 assert.equal(state.total,6);assert.equal(state.localOnly,true);assert.equal(state.onlinePending,0);assert(state.review>=1);assert.equal(state.applied,0);
 const review=await p.request.get(url+'/api/admin/rights/search/review?state=review').then(r=>r.json());
 assert(review.items.some(x=>x.name==='tone.mod'&&x.external.some(h=>h.provider==='ModLand'&&h.status==='identity')&&x.external.some(h=>h.provider==='Scene.org'&&h.license==='CC-BY-4.0')));
 await p.setViewportSize({width:390,height:800});
 for(const light of [false,true]){
  await p.evaluate(light=>document.body.classList.toggle('light',light),light);
  for(const name of ['settings','manual','automatic','journal','sources','authors']){
   await p.locator('#rightsTab-'+name).click();await p.locator('#rightsPane-'+name).waitFor({state:'visible'});
   assert.equal(await p.locator('#rightsTab-'+name).getAttribute('aria-selected'),'true');
   assert.equal(new URL(p.url()).searchParams.get('rights'),name);
   assert.equal(await p.locator('.rights-workspace-pane:visible').count(),1);
   await check(...tabs[5]);
  }
 }
 await p.goBack();await p.locator('#rightsPane-sources').waitFor({state:'visible'});
 await p.goForward();await p.locator('#rightsPane-authors').waitFor({state:'visible'});
 await p.reload();await p.locator('#rightsPane-authors').waitFor({state:'visible'});
 await p.setViewportSize({width:1280,height:800});
 console.log('PASS provider administration, catalog import, source switches, author grant, retro background job, mobile layout');
 await p.goto(url+'/admin?tab=users');await check(...tabs[7]);await p.locator('#account').click();
 await p.waitForFunction(()=>document.getElementById('account').textContent==='Войти');assert(await p.locator('#adminUsers').isHidden());
 await p.goto(url+'/admin?tab=users');await p.locator('#adminLocked').waitFor({state:'visible'});assert(await p.locator('#adminUsers').isHidden());
 await p.locator('#adminLogin').click();await p.locator('#authDialog[open]').waitFor({state:'visible'});
 assert.equal(await p.locator('#authDialog').evaluate(e=>getComputedStyle(e).borderRadius),'14px');
 assert.deepEqual(errors,[]);console.log('PASS admin: 8 sections, 2 widths, 2 themes, direct links, history, logout, dialogs; tracker/chiptune fixtures');
}finally{await browser?.close();if(server){server.kill();await new Promise(r=>{if(server.exitCode!==null)r();else server.once('exit',r)})}fs.rmSync(root,{recursive:true,force:true})}})().catch(e=>{console.error(e);process.exitCode=1});
