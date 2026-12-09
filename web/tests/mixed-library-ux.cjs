const {selectiveLibrary}=require('./library-query-fixture.cjs');
// Read-only production catalog snapshot, isolated browser and mock write endpoints.
const {chromium,firefox}=require(process.env.PLAYWRIGHT_MODULE||'playwright');
const assert=require('node:assert/strict'),http=require('node:http'),fs=require('node:fs'),path=require('node:path');
const root=path.resolve(__dirname,'../dist');
(async()=>{
 const snapshot=process.env.CATALOG_URL;
 const tracks=snapshot?await fetch(snapshot).then(r=>{if(!r.ok)throw Error('catalog HTTP '+r.status);return r.json()}):[
  ...['pt3','pt2','ts','sqt','stc','mod','xm','ym'].map((format,i)=>({id:String(i).padStart(32,'0'),name:'tone.'+format,path:(format==='mod'||format==='xm'?'MODS':'ZX/TSMusicPack/TSMusicPack')+'/tone.'+format,format,mode:'ay',source:'music',size:256}))
 ,{id:'100'.padStart(32,'0'),name:'root.mp3',path:'root.mp3',format:'mp3',mode:'native',source:'music',size:256},
 {id:'101'.padStart(32,'0'),name:'parent.pt3',path:'ZX/TSMusicPack/parent.pt3',format:'pt3',mode:'ay',source:'music',size:256}
 ];
 const nested=tracks.filter(t=>t.path.startsWith('ZX/TSMusicPack/'));
 assert(nested.some(t=>t.format==='ts')&&nested.some(t=>t.format!=='pt3'));
 const playlists=[{name:'ZX',ids:tracks.filter(t=>t.path.startsWith('ZX/')).map(t=>t.id),scope:'public'},{name:'MODS',ids:tracks.filter(t=>t.format==='mod').map(t=>t.id),scope:'public'}];
 const server=http.createServer((req,res)=>{
  const u=new URL(req.url,'http://localhost');const json=x=>{res.setHeader('content-type','application/json');res.end(JSON.stringify(x))};
  if(selectiveLibrary(req,res,u,tracks,json))return;
 if(u.pathname==='/api/library')return json(tracks);
  if(u.pathname==='/api/me')return json({role:'admin',name:'test'});
  if(u.pathname==='/api/playlists')return json(playlists);
  if(u.pathname==='/api/admin/folder')return json({entries:[],tracks:0,folders:0,writable:false});
  if(u.pathname.startsWith('/api/'))return json([]);
  const file=path.join(root,['/','/admin','/library','/radio','/playlists'].includes(u.pathname)?'index.html':u.pathname);
  if(!fs.existsSync(file)){res.statusCode=404;return res.end()}
  res.setHeader('content-type',({'.js':'text/javascript','.css':'text/css','.html':'text/html'})[path.extname(file)]||'application/octet-stream');fs.createReadStream(file).pipe(res);
 });
 await new Promise(r=>server.listen(0,'127.0.0.1',r));let browser;
 try{
  browser=process.env.BROWSER==='firefox'?await firefox.launch({headless:true,executablePath:process.env.FIREFOX_BIN}):await chromium.launch({headless:true,executablePath:'/usr/bin/google-chrome',args:['--no-sandbox']});
  const p=await browser.newPage({viewport:{width:1440,height:900}}),errors=[];p.on('pageerror',e=>errors.push(String(e)));
  const url='http://127.0.0.1:'+server.address().port;
  await p.goto(url+'/library');await p.waitForFunction(n=>document.querySelector('#libcount').textContent.endsWith('/ '+n),tracks.length);
  const rootCount=tracks.filter(t=>!t.path.includes('/')).length;const directParent=tracks.filter(t=>t.path.slice(0,t.path.lastIndexOf('/'))==='ZX/TSMusicPack');const child=nested.filter(t=>t.path.slice(0,t.path.lastIndexOf('/'))==='ZX/TSMusicPack/TSMusicPack');
  await p.waitForFunction(n=>document.querySelector('#folderSummary').textContent.startsWith(n+' '),rootCount);
  await p.locator('#libraryGlobal').check();
  const tsCount=tracks.filter(t=>t.format==='ts').length;
  await p.locator('#libraryFormat').selectOption('ts');await p.waitForFunction(n=>document.querySelector('#folderSummary').textContent.startsWith(n+' '),tsCount);
  await p.locator('#libraryReset').click();await p.waitForFunction(n=>document.querySelector('#folderSummary').textContent.startsWith(n+' '),rootCount);
  await p.locator('#folderSearch').fill('ZX/TSMusicPack');await p.locator('#folderGrid button[title="ZX/TSMusicPack"]').click();
  await p.waitForFunction(n=>document.querySelector('#folderSummary').textContent.startsWith(n+' '),directParent.length);
  assert.equal(await p.locator('#folderGrid button[title="ZX/TSMusicPack"] small').textContent(),`${directParent.length} | ${nested.length-directParent.length}`);
  const toggle=p.locator('#folderGrid .folder-tree-line').filter({has:p.locator('button[title="ZX/TSMusicPack"]')}).locator('.folder-toggle');
  await toggle.click();assert.equal(await p.locator('#folderGrid button[title="ZX/TSMusicPack/TSMusicPack"]').count(),0);
  await toggle.click();

  await p.locator('#folderGrid button[title="ZX/TSMusicPack/TSMusicPack"]').click();
  await p.waitForFunction(n=>document.querySelector('#folderSummary').textContent.startsWith(n+' '),child.length);
  const childTS=child.filter(t=>t.format==='ts').length;
  await p.locator('#libraryFormat').selectOption('ts');await p.waitForFunction(n=>document.querySelector('#folderSummary').textContent.startsWith(n+' '),childTS);
  await p.locator('#library .track').first().getByRole('button',{name:/Метаданные:/}).click();await p.locator('#metadataDialog').waitFor({state:'visible'});await p.locator('#metadataCancel').click();
  await p.goto(url+'/admin?tab=playlists');await p.locator('#adminLists .catalog-row').filter({hasText:'ZX'}).getByRole('button',{name:'Изменить'}).click();
  await p.locator('#editorFolders button[title="ZX"]').click();await p.locator('#editorFolderSearch').fill('ZX/TSMusicPack');await p.locator('#editorFolders button[title="ZX/TSMusicPack"]').click();
  await p.waitForFunction(n=>document.querySelector('#editorMatchCount').textContent.startsWith(n+' найдено'),directParent.length);
  await p.locator('#editorFolders button[title="ZX/TSMusicPack/TSMusicPack"]').click();
  await p.waitForFunction(n=>document.querySelector('#editorMatchCount').textContent.startsWith(n+' найдено'),child.length);
  const positions=await p.evaluate(()=>['#editorFolders','#editorLibrary','#editorTracks'].map(id=>document.querySelector(id).getBoundingClientRect().left));assert(positions[0]<positions[1]&&positions[1]<positions[2]);
  await p.locator('#editorFormat').selectOption('ts');await p.waitForFunction(n=>document.querySelector('#editorMatchCount').textContent.startsWith(n+' найдено'),childTS);
  await p.locator('#editorReset').click();await p.waitForFunction(n=>document.querySelector('#editorMatchCount').textContent.startsWith(n+' найдено'),child.length);
  await p.locator('#editorGlobal').check();await p.waitForFunction(n=>document.querySelector('#editorMatchCount').textContent.startsWith(n+' найдено'),tracks.length);
  await p.locator('#editorCrumbs button').first().click();await p.waitForFunction(n=>document.querySelector('#editorMatchCount').textContent.startsWith(n+' найдено'),rootCount);
  await p.locator('#editorCancel').click();await p.locator('#radioNav').click();await p.locator('#customStationsEmpty').waitFor();await p.locator('#createStation').click();await p.locator('#stationForm').waitFor();
  await p.locator('#listsNav').click();await p.locator('#listsCatalog .playlist-card').first().waitFor();
  const heights=await p.locator('#listsCatalog .playlist-card').evaluateAll(es=>es.map(e=>({h:e.getBoundingClientRect().height,b:e.querySelector('.playlist-card-actions').getBoundingClientRect().bottom})));
  assert.equal(heights.length,2);assert(Math.abs(heights[0].h-heights[1].h)<1);assert(Math.abs(heights[0].b-heights[1].b)<1);
  assert.deepEqual(errors,[]);console.log('PASS mixed catalog',tracks.length,'nested',nested.length,'TS',childTS,'equal cards, metadata and station shortcuts');
 }finally{await browser?.close();server.close()}
})().catch(e=>{console.error(e);process.exitCode=1});
