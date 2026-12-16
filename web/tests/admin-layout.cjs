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
 const tabs=[['library','tabLibrary','adminLibrary'],['playlists','tabLists','adminPlaylistTab'],['stations','tabStations','adminStations'],['skins','tabSkins','adminSkins'],['themes','tabThemes','adminThemes'],['rights','tabRights','adminMusicAccess'],['users','tabUsers','adminUsers']];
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
  await p.locator('#tabRights').click();await p.locator('#tabUsers').click();await p.goBack();await check(...tabs[5]);await p.goForward();await check(...tabs[6]);
  // User panel must disappear on every public route.
  await p.locator('#adminBack').click();await p.locator('#publicPage').waitFor({state:'visible'});assert(await p.locator('#adminUsers').isHidden());
  await p.goto(url+'/admin?tab=users');await check(...tabs[6]);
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
 await p.locator('#musicAccessVisibility').selectOption('registered');
 await p.locator('#musicAccessForm button[type=submit]').click();
 await p.locator('#musicAccessStatus').getByText('Настройки сохранены').waitFor();
 assert.equal((await p.request.get(url+'/api/admin/music-access').then(r=>r.json())).visibility,'registered');
 assert.equal(await p.locator('#adminRights').count(),0);
 await p.reload();await check(...tabs[5]);
 await p.waitForFunction(()=>document.querySelector('#musicAccessVisibility').value==='registered');
 await p.goto(url+'/admin?tab=users');await check(...tabs[6]);await p.locator('#account').click();
 await p.waitForFunction(()=>document.getElementById('account').textContent==='Войти');assert(await p.locator('#adminUsers').isHidden());
 await p.goto(url+'/admin?tab=users');await p.locator('#adminLocked').waitFor({state:'visible'});assert(await p.locator('#adminUsers').isHidden());
 await p.locator('#adminLogin').click();await p.locator('#authDialog[open]').waitFor({state:'visible'});
 assert.equal(await p.locator('#authDialog').evaluate(e=>getComputedStyle(e).borderRadius),'14px');
 assert.deepEqual(errors,[]);console.log('PASS admin: 7 sections, 2 widths, 2 themes, direct links, history, logout, dialogs; tracker/chiptune fixtures');
}finally{await browser?.close();if(server){server.kill();await new Promise(r=>{if(server.exitCode!==null)r();else server.once('exit',r)})}fs.rmSync(root,{recursive:true,force:true})}})().catch(e=>{console.error(e);process.exitCode=1});
