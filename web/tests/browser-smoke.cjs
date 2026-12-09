const {selectiveLibrary}=require('./library-query-fixture.cjs');
// Run with PLAYWRIGHT_MODULE pointing to a local Playwright installation.
const {chromium,firefox}=require(process.env.PLAYWRIGHT_MODULE||'playwright');
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path');
const http=require('node:http');
const root=path.resolve(__dirname,'../dist');
const count=100000,tracks=Array.from({length:count},(_,i)=>({id:i.toString(16).padStart(32,'0'),source:'music',name:'song'+i+'.pt3',path:'ZX/deep/song'+i+'.pt3',mode:'ay',format:'pt3',size:300}));
let stations=[],duplicateMockState='idle',lists=[{name:'Test',ids:[]}],uploads=[],activeTheme='default';const palette=Object.fromEntries('bg panel line text muted accent primary hover buttonText heroA heroB personal zx ts tracker audio'.split(' ').map(k=>[k,'#123456']));
const json=(res,x)=>{res.setHeader('content-type','application/json');res.end(JSON.stringify(x))};
const server=http.createServer((req,res)=>{
 const u=new URL(req.url,'http://localhost');
 if(selectiveLibrary(req,res,u,tracks,x=>json(res,x)))return;
 if(u.pathname==='/api/library'||u.pathname==='/api/rescan')return json(res,tracks);
 if(u.pathname==='/api/upload'||u.pathname==='/api/import-zip'){let chunks=[];req.on('data',x=>chunks.push(x));req.on('end',()=>{uploads.push({path:u.pathname,dir:u.searchParams.get('dir'),source:u.searchParams.get('source'),body:Buffer.concat(chunks).toString()});json(res,u.pathname.endsWith('zip')?{tracks:2,archives:1,duplicates:0,skipped:0}:tracks[0])});return}
 if(u.pathname==='/api/admin/metadata'&&req.method==='PATCH'){let body='';req.on('data',x=>body+=x);req.on('end',()=>{const {ids,fields}=JSON.parse(body),chosen=new Set(ids);for(const t of tracks)if(chosen.has(t.id))for(const [k,v] of Object.entries(fields))if(v===null)delete t[k];else t[k]=v;json(res,{updated:ids.length})});return}
 if(u.pathname==='/api/admin/duplicates'){
  if(req.method==='POST')duplicateMockState='running';
  else if(req.method==='DELETE')duplicateMockState='cancelled';
  else if(duplicateMockState==='running')duplicateMockState='done';
  return json(res,{state:duplicateMockState,started:'2026-12-01T00:00:00Z',total:100000,candidates:2,checked:duplicateMockState==='done'?2:0,skipped:0,exact:duplicateMockState==='done'?[{label:'example-sha256',ids:[tracks[0].id,tracks[1].id],size:300}]:[],possible:duplicateMockState==='done'?[{label:'Demo author — Demo song',ids:[tracks[2].id,tracks[3].id]}]:[]})
 }
 if(u.pathname==='/api/stations')return json(res,stations.filter(s=>s.public));
 if(u.pathname.startsWith('/api/stations/')&&u.pathname.endsWith('/start')){req.resume();req.on('end',()=>{const st=stations.find(s=>s.id===u.pathname.split('/')[3]),pool=st?tracks.filter(t=>!st.formats.length||st.formats.includes(t.format)):[];res.setHeader('content-type','application/x-ndjson');res.end(JSON.stringify({first:pool[0]??null,count:pool.length,profile:st?.profile??'random'})+'\n'+JSON.stringify(pool)+'\n')});return}
 if(u.pathname.startsWith('/api/stations/')&&u.pathname.endsWith('/tracks')){const st=stations.find(s=>s.id===u.pathname.split('/')[3]);return json(res,st?tracks.filter(t=>!st.formats.length||st.formats.includes(t.format)):[])}
 if(u.pathname==='/api/admin/stations'){
  if(req.method==='PUT'){let body='';req.on('data',x=>body+=x);req.on('end',()=>{const s=JSON.parse(body);s.id=s.id||'test-station';stations=stations.filter(t=>t.id!==s.id).concat(s);json(res,s)});return}
  return json(res,stations)
 }
 if(u.pathname.startsWith('/api/admin/stations/')&&req.method==='DELETE'){stations=stations.filter(s=>s.id!==u.pathname.split('/').at(-1));return json(res,{ok:true})}
 if(u.pathname==='/api/me')return json(res,{role:'admin',name:'test'});
 if(u.pathname==='/api/theme')return json(res,activeTheme==='default'?{id:'default'}:{id:'example',manifest:{version:1,name:'Example',dark:palette,light:{...palette,bg:'#eeeeee'},radius:2,typography:'serif',artwork:'records'}});
 if(u.pathname==='/api/admin/themes')return json(res,[{id:'default',name:'Factory'},{id:'example',name:'Example'}]);
 if(u.pathname==='/api/admin/themes/active'){let b='';req.on('data',x=>b+=x);req.on('end',()=>{activeTheme=JSON.parse(b).id;json(res,{id:activeTheme})});return}
 if(u.pathname==='/api/admin/folder')return json(res,{writable:true,folders:1,tracks:0,entries:[{name:'ZX',path:'ZX',directory:true,music:false,indexed:false}]});
 if(u.pathname==='/api/playlists')return json(res,lists);
 if(u.pathname==='/api/admin/skins')return json(res,[{id:'a',name:'Classic',size:1024,visible:true,default:true},{id:'b',name:'Blue',size:2048,visible:false,default:false}]);
 if(u.pathname==='/api/personal-playlists')return json(res,[{name:'Test',ids:[tracks[1].id]}]);
 if(u.pathname==='/api/playlists/append'){let data='';req.on('data',x=>data+=x);req.on('end',()=>{const p=JSON.parse(data),list=lists[0],before=list.ids.length;list.ids=[...new Set([...list.ids,...p.ids])];json(res,{added:list.ids.length-before,skipped:p.ids.length-list.ids.length+before,unavailable:0})});return}
 if(u.pathname.startsWith('/api/'))return json(res,[]);
 let file=path.join(root,['/','/admin','/playlists','/library','/radio','/favorites','/recent'].includes(u.pathname)?'index.html':u.pathname);
 if(!fs.existsSync(file)){res.statusCode=404;return res.end()}
 res.setHeader('content-type',({'.js':'text/javascript','.css':'text/css','.wasm':'application/wasm','.html':'text/html'})[path.extname(file)]||'application/octet-stream');fs.createReadStream(file).pipe(res);
});
(async()=>{await new Promise(r=>server.listen(0,'127.0.0.1',r));let browser;
 try{
 browser=process.env.BROWSER==='firefox'?await firefox.launch({headless:true,executablePath:process.env.FIREFOX_BIN||undefined}):await chromium.launch({executablePath:process.env.CHROME_BIN||'/usr/bin/google-chrome',headless:true,args:['--no-sandbox']});
 const page=await browser.newPage({viewport:{width:1440,height:900}}),errors=[];
 page.on('pageerror',e=>{errors.push(String(e));console.error(e)});
 const url='http://127.0.0.1:'+server.address().port;
 await page.goto(url+'/admin');await page.locator('#folderContents input[type=checkbox]').first().waitFor();
 await page.waitForFunction(()=>document.querySelector('#libcount').textContent.includes('100000'));
 assert.equal(await page.locator('#uploadZip').count(),0);
 await page.getByRole('button',{name:'Действия: ZX'}).click();await page.locator('#serviceActions').waitFor({state:'visible'});assert(await page.locator('#serviceActions').getByRole('button',{name:'Переименовать'}).isEnabled());await page.keyboard.press('Escape');await page.locator('#serviceActions').waitFor({state:'hidden'});
 await page.locator('#adminLibrary summary').click();await page.locator('#browseRefresh').waitFor({state:'visible'});await page.locator('#browseRefresh').click();await page.locator('#folderContents input[type=checkbox]').first().waitFor();
 await page.setViewportSize({width:390,height:844});assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1));await page.setViewportSize({width:1440,height:900});
 console.log('PASS admin file table, contextual actions and maintenance menu');
 await page.locator('#uploadFiles').setInputFiles([{name:'test.pt3',mimeType:'application/octet-stream',buffer:Buffer.alloc(300)},{name:'archive.ZIP',mimeType:'application/zip',buffer:Buffer.from('PK')}]);
 await page.waitForFunction(()=>document.querySelector('#uploadStatus').textContent.includes('библиотека обновлена'));
 assert.deepEqual(uploads.map(x=>x.path),['/api/upload','/api/import-zip']);assert(uploads.every(x=>x.source==='music'&&x.dir==='.'));assert(uploads[0].body.includes('test.pt3')&&uploads[1].body.includes('archive.ZIP'));
 console.log('PASS mixed upload: ordinary track and ZIP routed to existing endpoints');
 await page.locator('#selectEntries').check();await page.waitForFunction(()=>document.querySelector('#selectedEntries').textContent.includes('100000'));
 await page.locator('#queueEntries').click();await page.waitForFunction(()=>document.querySelector('#queuecount').textContent.includes('100000'));
 await page.locator('#sendEntries').click();await page.locator('#appendTarget').selectOption('Test');await page.locator('#appendCommit').click();await page.locator('#appendDialog').waitFor({state:'hidden',timeout:60000});assert.equal(lists[0].ids.length,count);
 await page.locator('#tabLists').click();await page.locator('#adminLists .catalog-row').first().waitFor();await page.locator('#adminLists').getByRole('button',{name:'Изменить'}).first().click();await page.locator('#editorTracks .catalog-row').first().waitFor();assert((await page.locator('#editorTracks .catalog-row').count())<100);assert.equal(await page.locator('#editorLibrary .catalog-row').count(),0);await page.waitForFunction(()=>document.querySelector('#editorMatchCount').textContent.startsWith('0 найдено'));
 await page.locator('#editorFolders button[title="ZX"]').click();await page.waitForFunction(()=>document.querySelector('#editorMatchCount').textContent.startsWith('0 найдено'));await page.locator('#editorFolders button[title="ZX/deep"]').click();assert((await page.locator('#editorLibrary .catalog-row').count())>0);assert((await page.locator('#editorLibrary .catalog-row').count())<100);
 await page.locator('#editorSearch').fill('song99999.pt3');await page.waitForFunction(()=>document.querySelector('#editorMatchCount').textContent.startsWith('1 найдено'));
 await page.locator('#editorTrackSearch').fill('song99999.pt3');await page.waitForFunction(()=>document.querySelector('#editorTrackCount').textContent.startsWith('1 /'));
 await page.locator('#editorTracks .catalog-row button').last().click();await page.waitForFunction(()=>document.querySelector('#editorTrackCount').textContent.startsWith('0 /'));
 await page.locator('#editorAddMatches').click();await page.waitForFunction(()=>document.querySelector('#editorTrackCount').textContent.startsWith('1 / 100000'));assert(await page.locator('#editorAddMatches').isDisabled());
 await page.locator('#editorCrumbs button').first().click();await page.locator('#editorSearch').fill('SONG99998.PT3');await page.waitForFunction(()=>document.querySelector('#editorMatchCount').textContent.startsWith('1 найдено'));await page.locator('#editorSearchScope').selectOption('direct');await page.waitForFunction(()=>document.querySelector('#editorMatchCount').textContent.startsWith('0 найдено'));await page.locator('#editorGlobal').check();await page.waitForFunction(()=>document.querySelector('#editorMatchCount').textContent.startsWith('1 найдено'));
 await page.locator('#editorFolderSearch').fill('deep');await page.locator('#editorFolders button[title="ZX/deep"]').waitFor();await page.locator('#editorFormat').selectOption('pt3');
 await page.setViewportSize({width:390,height:844});assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1));await page.setViewportSize({width:1440,height:900});
 await page.locator('#editorTrackSearch').fill('');await page.locator('#editorTracks').focus();await page.keyboard.press('Control+a');assert((await page.locator('#editorRemoveSelected').textContent()).includes('100000'));await page.locator('#editorRemoveSelected').click();await page.waitForFunction(()=>document.querySelector('#editorTrackCount').textContent.startsWith('0 / 0'));await page.locator('#editorCancel').click();console.log('PASS playlist editor: folder navigation, global and playlist search, bulk add, no duplicates, mobile');
 await page.locator('#tabSkins').click();await page.locator('#serverSkinGrid .server-skin-card').first().waitFor();assert.equal(await page.locator('.default-skin').count(),1);await page.locator('#adminSkinFilter').selectOption('hidden');await page.waitForFunction(()=>document.querySelectorAll('#serverSkinGrid .server-skin-card').length===1&&document.querySelector('#serverSkinGrid .server-skin-card strong').textContent==='Blue');await page.locator('#serverSkinGrid').getByRole('button',{name:'⋯ Действия'}).click();await page.locator('#serviceActions').getByRole('button',{name:'Показать',exact:true}).waitFor();await page.keyboard.press('Escape');
 console.log('PASS admin editor virtualization, skin filtering and actions');
 await page.locator('#radioNav').click();await page.locator('#customStationsEmpty').waitFor({state:'visible'});await page.locator('#createStation').click();await page.locator('#stationForm').waitFor({state:'visible'});
 await page.locator('#stationName').fill('Test smart station');await page.locator('#stationFolder').fill('ZX/deep');await page.locator('#stationQuery').fill('song99999.pt3');
 await page.waitForFunction(()=>document.querySelector('#stationPreview').textContent.startsWith('1 треков'));
 await page.locator('#stationPublic').uncheck();await page.locator('#stationSave').click();await page.locator('#stationAdminList .catalog-row').first().waitFor();assert.equal(stations.length,1);assert.equal(stations[0].public,false);
 await page.locator('#stationAdminList').getByRole('button',{name:'Изменить'}).click();await page.locator('#stationPublic').check();await page.locator('#stationSave').click();await page.waitForFunction(()=>document.querySelector('#stationAdminStatus').textContent==='Станция сохранена');await page.waitForFunction(()=>document.querySelector('#customStations button')?.textContent.includes('Test smart station'));
 assert.equal(stations.length,1);assert.equal(stations[0].public,true);
 console.log('PASS station editor, rule preview, persistence and public visibility');
 await page.locator('#tabThemes').click();await page.locator('#themeList .catalog-row').filter({hasText:'Example'}).getByRole('button',{name:'Применить',exact:true}).click();await page.waitForFunction(()=>document.querySelector('#themeStatus').textContent.includes('Тема применена'));
 assert.equal(await page.locator('#service').getAttribute('data-service-theme'),null);
 await page.locator('#home').click();await page.waitForFunction(()=>document.querySelector('#service').dataset.serviceTheme==='custom');assert.equal(await page.locator('#service').evaluate(e=>getComputedStyle(e).getPropertyValue('--app-bg').trim()),'#123456');
 await page.locator('#theme').click();assert.equal(await page.locator('#service').evaluate(e=>getComputedStyle(e).getPropertyValue('--app-bg').trim()),'#eeeeee');await page.locator('#theme').click();
 await page.goto(url+'/?safe-theme=1');await page.waitForFunction(()=>document.querySelector('#libcount').textContent.includes('100000'));assert.equal(await page.locator('#service').getAttribute('data-service-theme'),null);
 await page.goto(url+'/admin?tab=themes');await page.locator('#resetTheme').waitFor();await page.locator('#resetTheme').click();await page.waitForFunction(()=>document.querySelector('#themeStatus').textContent.includes('восстановлена'));await page.locator('#home').click();await page.waitForFunction(()=>document.querySelector('#service').dataset.serviceTheme==='default');console.log('PASS service themes: apply, light mode, protected admin, safe mode, reset');
 await page.locator('#home').click();await page.locator('#homeHero').waitFor({state:'visible'});await page.locator('#libraryPanel').waitFor({state:'hidden'});
 await page.locator('#libraryNav').click();await page.locator('#libraryPanel').waitFor({state:'visible'});await page.locator('#homeHero').waitFor({state:'hidden'});assert(page.url().endsWith('/library'));
 await page.locator('#folderGrid button[title="ZX"]').click();await page.locator('#folderGrid button[title="ZX/deep"]').click();
 await page.waitForFunction(()=>document.querySelector('#folderSummary').textContent.includes('100000'));
 await page.locator('#folderGrid button[title="ZX"]').click();await page.waitForFunction(()=>document.querySelector('#folderSummary').textContent.startsWith('0 '));await page.locator('#search').fill('SONG99999.PT3');await page.waitForFunction(()=>document.querySelector('#folderSummary').textContent.startsWith('1 '));await page.locator('#librarySearchScope').selectOption('direct');await page.waitForFunction(()=>document.querySelector('#folderSummary').textContent.startsWith('0 '));await page.locator('#librarySearchScope').selectOption('recursive');await page.locator('#search').fill('');await page.locator('#libraryGlobal').check();await page.waitForFunction(()=>document.querySelector('#folderSummary').textContent.startsWith('100000 '));await page.locator('#folderGrid button[title="ZX/deep"]').click();assert(!(await page.locator('#libraryGlobal').isChecked()));
 await page.locator('#libraryFormat').selectOption('pt3');await page.locator('#search').fill('song99999.pt3');await page.waitForFunction(()=>document.querySelector('#folderSummary').textContent.startsWith('1 '));
 await page.locator('#search').fill('');await page.locator('#librarySort').selectOption('name-desc');await page.waitForFunction(()=>document.querySelector('#library .track').textContent.includes('song99999'));
 assert((await page.locator('#library .track').count())<100);
 await page.locator('#library .track').nth(0).locator('.info').click();await page.locator('#library .track').nth(3).locator('.info').click({modifiers:['Shift']});assert.equal(await page.locator('#selectedTracks').textContent(),'4 выбрано');await page.locator('#library .track').nth(1).locator('.info').click({modifiers:['Control']});assert.equal(await page.locator('#selectedTracks').textContent(),'3 выбрано');await page.locator('#library').focus();await page.keyboard.press('Control+a');assert.equal(await page.locator('#selectedTracks').textContent(),'100000 выбрано');await page.keyboard.press('Escape');assert.equal(await page.locator('#selectedTracks').textContent(),'0 выбрано');
 await page.locator('#toggleFolders').click();await page.locator('#folderTreeBody').waitFor({state:'hidden'});await page.locator('#toggleFolders').click();
 console.log('PASS library: nested tree, direct/global filters, format, search, sort, virtualization and collapse');
 await page.locator('#search').fill('song99999.pt3');await page.waitForFunction(()=>document.querySelector('#folderSummary').textContent.startsWith('1 '));
 assert(await page.locator('#editMetadata').isVisible());await page.locator('#library').getByRole('button',{name:'Метаданные: song99999.pt3'}).click();await page.locator('#metadataDialog').waitFor({state:'visible'});await page.locator('#metadataCancel').click();await page.locator('#selectTracks').check();await page.locator('#editMetadata').click();
 await page.locator('#metadataFields select[data-field="author"]').selectOption('set');
 await page.locator('#metadataFields input[data-field="author"]').fill('Demo Author 2026');
 await page.locator('#metadataSave').click();await page.locator('#metadataDialog').waitFor({state:'hidden'});
 await page.locator('#search').fill('Demo Author 2026');await page.waitForFunction(()=>document.querySelector('#folderSummary').textContent.startsWith('1 '));
 assert((await page.locator('#library .track').first().textContent()).includes('Demo Author 2026'));
 await page.locator('#clearTracks').click();await page.locator('#search').fill('');
 console.log('PASS metadata editor, selected tracks and tag search');
 await page.locator('#libraryGroupMode').selectOption('author');await page.locator('#libraryGroupSearch').fill('Demo Author');await page.locator('#libraryGroupList button[title="Demo Author 2026"]').click();await page.waitForFunction(()=>document.querySelector('#folderSummary').textContent.startsWith('1 '));assert(await page.locator('#folderTreeBody').isHidden());
 await page.locator('#libraryGroupClear').click();await page.waitForFunction(()=>document.querySelector('#folderSummary').textContent.startsWith('100000 '));
 await page.locator('#libraryGroupMode').selectOption('format');await page.locator('#libraryGroupList button[title="PT3"]').click();await page.waitForFunction(()=>document.querySelector('#folderSummary').textContent.startsWith('100000 '));
 await page.locator('#libraryGroupMode').selectOption('folders');assert(await page.locator('#folderTreeBody').isVisible());
 console.log('PASS library groups, metadata lookup, filter and return to folders');
 // Favorites must not inherit directory filters, grouping or admin actions.
 await page.locator('#libraryNav').click();
 await page.locator('#libraryGlobal').check();
 await page.locator('#search').fill('song99999.pt3');
 await page.waitForFunction(()=>document.querySelector('#folderSummary').textContent.startsWith('1 '));
 await page.locator('#library button[data-rating="like"]').click();
 await page.locator('#search').fill('song99998.pt3');
 await page.waitForFunction(()=>document.querySelector('#folderSummary').textContent.startsWith('1 '));
 await page.locator('#library button[data-rating="like"]').click();
 await page.locator('#favoritesNav').click();
 await page.waitForFunction(()=>document.querySelectorAll('#library .favorite-track').length===2);
 for(const selector of ['#libraryFolders','.library-toolbar','.library-group-tools','.selection-tools','#folderCrumbs','#allTracks'])assert(await page.locator('#libraryPanel '+selector).isHidden(),selector);
 assert((await page.locator('#library .favorite-track').first().textContent()).includes('song99998.pt3'));
 const favorite=page.locator('#library .favorite-track').first();assert.equal(await favorite.locator('button').count(),3);assert(await favorite.getByRole('button',{name:'Воспроизвести song99998.pt3',exact:true}).isVisible());assert(await favorite.getByRole('button',{name:'Поделиться song99998.pt3',exact:true}).isVisible());assert(await favorite.getByRole('button',{name:'Убрать из избранного: song99998.pt3',exact:true}).isVisible());
 await page.locator('#library').getByRole('button',{name:'Убрать из избранного: song99998.pt3'}).click();
 await page.waitForFunction(()=>document.querySelectorAll('#library .favorite-track').length===1);
 assert.equal(tracks.length,count);
 assert.deepEqual(await page.evaluate(()=>JSON.parse(localStorage.getItem('runeamp-taste-v1-admin:test')).dislikes),[]);
 await page.reload();
 await page.waitForFunction(()=>document.querySelectorAll('#library .favorite-track').length===1);
 assert((await page.locator('#library .favorite-track').first().textContent()).includes('song99999.pt3'));
 await page.locator('#library').getByRole('button',{name:'Убрать из избранного: song99999.pt3'}).click();
 await page.waitForFunction(()=>document.querySelector('#library .empty')?.textContent.includes('сердечком'));
 await page.locator('#libraryNav').click();assert(await page.locator('#libraryFolders').isVisible());
 await page.locator('#folderGrid button[title="ZX"]').click();await page.locator('#folderGrid button[title="ZX/deep"]').click();
 console.log('PASS favorites: flat list, remove without deleting files, persistence, empty state, return to library');
 await page.locator('#duplicateOpen').click();await page.locator('#duplicateStart').click();await page.waitForFunction(()=>document.querySelector('#duplicateCount').textContent==='1 групп');
 await page.locator('#duplicateGroups .catalog-row button').click();assert.equal(await page.locator('#duplicateTracks .catalog-row').count(),2);assert((await page.locator('#duplicateTracks').textContent()).includes('ZX/deep/song0.pt3'));
 await page.locator('#duplicateMode').selectOption('possible');await page.locator('#duplicateGroups .catalog-row button').click();assert((await page.locator('#duplicateGroups').textContent()).includes('Demo author — Demo song'));assert.equal(await page.locator('#duplicateTracks .catalog-row').count(),2);
 await page.setViewportSize({width:390,height:844});assert(await page.locator('#duplicateDialog').evaluate(e=>e.scrollWidth<=e.clientWidth+1));await page.setViewportSize({width:1440,height:900});
 await page.locator('#duplicateClose').click();await page.locator('#duplicateDialog').waitFor({state:'hidden'});
 console.log('PASS duplicate report, progress polling, group detail and mobile layout');
 await page.locator('#radioNav').click();await page.locator('#stationSection').waitFor({state:'visible'});await page.locator('#libraryPanel').waitFor({state:'hidden'});
 await page.goBack();await page.locator('#libraryPanel').waitFor({state:'visible'});assert(page.url().endsWith('/library'));
 await page.setViewportSize({width:390,height:844});assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1));await page.setViewportSize({width:1440,height:900});
 console.log('PASS service navigation, history and mobile width');
 await page.locator('#listsNav').click();await page.locator('#listsCatalog .playlist-card').first().waitFor();await page.waitForFunction(()=>document.querySelectorAll('#listsCatalog .playlist-card').length===2);
 assert.equal(await page.locator('#listsCatalog .playlist-cover').count(),2);const cards=await page.locator('#listsCatalog .playlist-card').evaluateAll(es=>es.map(e=>({h:e.getBoundingClientRect().height,action:e.querySelector('.playlist-card-actions').getBoundingClientRect().bottom})));assert(Math.abs(cards[0].h-cards[1].h)<1);assert(Math.abs(cards[0].action-cards[1].action)<1);
 await page.locator('#listsRows').click();assert.equal(await page.locator('#listsCatalog.compact .playlist-card').count(),2);
 await page.locator('#listsCards').click();await page.locator('#listsCatalog .playlist-card').filter({hasText:'Публичный'}).getByRole('button',{name:'Открыть Test'}).click();
 await page.locator('#detailTracks .track').first().waitFor();assert(new URL(page.url()).searchParams.get('scope')==='public');
 await page.locator('#detailSearch').fill('song99999.pt3');await page.waitForFunction(()=>document.querySelector('#detailCount').textContent.startsWith('1 '));assert.equal(await page.locator('#detailTracks .track').count(),1);
 await page.locator('#detailSearch').fill('');assert((await page.locator('#detailTracks .track').count())<100);
 await page.reload();await page.locator('#detailTracks .track').first().waitFor();assert(await page.locator('#listsOverview').isHidden());await page.locator('#listDetails .detail-back').click();
 await page.locator('#listsCatalog .playlist-card[data-scope="personal"]').getByRole('button',{name:'Открыть Test'}).click();await page.waitForFunction(()=>document.querySelector('#detailCount')?.textContent.startsWith('1 '));
 assert(new URL(page.url()).searchParams.get('scope')==='personal');
 await page.locator('#listDetails').getByRole('button',{name:'Изменить',exact:true}).click();
 await page.locator('#listsPage #listEditor').waitFor({state:'visible'});assert.equal(await page.locator('#editorName').inputValue(),'Test');
 await page.locator('#editorTracks .catalog-row').first().waitFor();await page.locator('#editorTracks').focus();await page.keyboard.press('Control+a');assert((await page.locator('#editorRemoveSelected').textContent()).includes('(1)'));
 await page.locator('#editorRemoveSelected').click();await page.waitForFunction(()=>document.querySelector('#editorTrackCount').textContent.startsWith('0 / 0'));
 await page.locator('#editorCancel').click();await page.goBack();await page.locator('#listsOverview').waitFor({state:'visible'});await page.locator('#userNewList').click();await page.locator('#listEditor').waitFor({state:'visible'});assert.equal(await page.locator('#editorScope').inputValue(),'personal');await page.locator('#editorCancel').click();
 await page.setViewportSize({width:390,height:844});assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1));await page.setViewportSize({width:1440,height:900});
 console.log('PASS playlists: cards, rows, scoped links, search, reload, history and virtualization');
 await page.locator('#libraryNav').click();await page.locator('#openPlayer').click();
 assert((await page.locator('#queue .track').count())<100);await page.locator('#queue').evaluate(e=>e.scrollTop=e.scrollHeight);
 await page.waitForFunction(()=>[...document.querySelectorAll('#queue .track')].some(e=>e.textContent.includes('song99999')));
 await page.reload();await page.waitForFunction(()=>document.querySelector('#queuecount').textContent.includes('100000'),{},{timeout:30000});
 assert.deepEqual(errors,[]);console.log('PASS browser: recursive selection, append 100000, virtual scroll, reload');
 // Simulate a shuffle-selected track far outside the visible window.
 await page.addInitScript(()=>{if(window.top!==window)return;const s=JSON.parse(localStorage.getItem('runeamp-queue-v1')||'null');if(!s||s.ids.length<54322)return;s.current=s.ids[54321];s.selected=s.ids[0];localStorage.setItem('runeamp-queue-v1',JSON.stringify(s));const p=JSON.parse(localStorage.getItem('runeamp-pref')||'{}');p.shuffle=true;localStorage.setItem('runeamp-pref',JSON.stringify(p))});
 await page.reload();await page.waitForFunction(()=>document.querySelector('#miniNow').textContent==='song54321.pt3');
 const locate=async(selector)=>{
  await page.locator('#queue').evaluate(e=>e.scrollTop=0);
  await page.locator(selector).dblclick();
  await page.waitForFunction(()=>{const q=document.querySelector('#queue'),r=q.querySelector('.track.current.selected');if(!r||r.dataset.index!=='54321')return false;const a=q.getBoundingClientRect(),b=r.getBoundingClientRect();return b.top>=a.top&&b.bottom<=a.bottom});
  assert((await page.locator('#queue .track').count())<100);
 };
 await page.locator('#miniNow').dblclick();
 await page.locator('#playerWindow').waitFor({state:'visible'});
 await locate('#now');
 await page.locator('#wszShowSettings').click();
 await page.locator('#shuffleProfile').selectOption('discovery');
 assert.equal(await page.evaluate(()=>JSON.parse(localStorage.getItem('runeamp-pref')).shuffleProfile),'discovery');
 await page.reload();await page.waitForFunction(()=>document.querySelector('#shuffleProfile').value==='discovery');
 await page.locator('#miniNow').dblclick();
 console.log('PASS smart shuffle profile setting and persistence');
 if(process.env.WSZ_FIXTURE){
  await page.locator('#skinFile').setInputFiles(process.env.WSZ_FIXTURE);
  await page.locator('#wszPanel').waitFor({state:'visible'});
  await page.locator('#wszPlaylist').click();
  await page.locator('#playlistBody').waitFor({state:'hidden'});
  await page.locator('#wszLocateTrack').dblclick();
  await page.locator('#playlistBody').waitFor({state:'visible'});
  await locate('#wszLocateTrack');
  console.log('PASS browser: Winamp title jump opens collapsed queue and selects current track');
 }
 assert.deepEqual(errors,[]);console.log('PASS browser: locate shuffled track 54321 in a 100000-track queue');
 // Regression: a browser with no audio output must stop rather than hang forever or skip the queue.
 const blocked=await browser.newPage();
 try{
  await blocked.addInitScript(()=>{const Native=window.AudioContext;window.AudioContext=class extends Native{get state(){return 'suspended'}resume(){return new Promise(()=>{})}}});
  await blocked.goto(url);
  await blocked.waitForFunction(()=>document.querySelector('#libcount').textContent.includes('100000'));
  await blocked.locator('#radioAll').click();
  await blocked.waitForFunction(()=>document.querySelector('#status').textContent==='Звук недоступен',null,{timeout:15000});
  assert.equal(await blocked.locator('#stop').isDisabled(),true);
  assert((await blocked.locator('#playerNotice').textContent()).includes('Проверьте устройство вывода'));
  console.log('PASS stalled audio context stops with retry guidance');
 }finally{await blocked.close()}

 if(process.env.TS_COLLECTION){
  const dir=process.env.TS_COLLECTION,files=fs.readdirSync(dir,{recursive:true,encoding:'utf8'}).filter(n=>/\.pt3$/i.test(n)).map(n=>path.join(dir,n));
  const packed=files.find(f=>fs.readFileSync(f).subarray(-4).toString()==='02TS');
  const native=files.find(f=>{const b=fs.readFileSync(f);return b[98]!==32&&b.subarray(-4).toString()!=='02TS'});
  assert(packed&&native);
  await page.locator('#openPlayer').click();
  for(const f of [packed,native]){
   await page.locator('#localFiles').setInputFiles(f);
   await page.locator('#queue').evaluate(e=>e.scrollTop=e.scrollHeight);
   await page.locator('#queue .track').filter({hasText:path.basename(f)}).dblclick();
   await page.waitForFunction(()=>document.querySelector('#status').textContent.includes('TurboSound'),{},{timeout:15000});
   await page.waitForFunction(()=>document.querySelector('#time').textContent!=='00:00',{},{timeout:15000});
   await page.locator('#stop').click();
   console.log('PASS browser TurboSound',path.basename(f));
  }
  assert.deepEqual(errors,[]);
 }
 }finally{await browser?.close();server.close()}
})().catch(e=>{console.error(e);process.exitCode=1});
