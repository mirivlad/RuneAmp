const {selectiveLibrary}=require('./library-query-fixture.cjs');
const {chromium}=require(process.env.PLAYWRIGHT_MODULE||'playwright');
const assert=require('node:assert/strict'),http=require('node:http'),fs=require('node:fs'),path=require('node:path');
const root=path.resolve(__dirname,'../dist'),id='a'.repeat(32);
const tracks=[{id,name:'test.pt3',path:'ZX/test.pt3',source:'music',format:'pt3',mode:'ay',size:256}];
const lists=[{name:'MODS',ids:[id]},{name:'ZX',ids:[id]},{name:'Избранное с очень длинным названием',ids:[id]}];
let role='admin';
const server=http.createServer((req,res)=>{
 const u=new URL(req.url,'http://localhost'),json=x=>{res.setHeader('content-type','application/json');res.end(JSON.stringify(x))};
 if(u.pathname==='/api/me')return json({role,name:role==='guest'?'':'test'});
 if(selectiveLibrary(req,res,u,tracks,json))return;
 if(u.pathname==='/api/library')return json(tracks);
 if(u.pathname==='/api/playlists')return json(lists);
 if(u.pathname==='/api/personal-playlists')return json(role==='guest'?[]:[{name:'Личный плейлист',ids:[id]}]);
 if(u.pathname.startsWith('/api/'))return json([]);
 const file=path.join(root,['/','/playlists','/library'].includes(u.pathname)?'index.html':u.pathname);
 if(!fs.existsSync(file)){res.statusCode=404;return res.end()}
 res.setHeader('content-type',({'.js':'text/javascript','.css':'text/css','.html':'text/html'})[path.extname(file)]||'application/octet-stream');fs.createReadStream(file).pipe(res);
});
(async()=>{let browser;try{
 await new Promise(r=>server.listen(0,'127.0.0.1',r));const url='http://127.0.0.1:'+server.address().port;
 browser=await chromium.launch({executablePath:process.env.CHROME_BIN||undefined,args:['--no-sandbox']});
 const p=await browser.newPage({viewport:{width:1920,height:900}}),errors=[];p.on('pageerror',e=>errors.push(String(e)));
 async function check(selector){
  const failures=await p.locator(selector+' .playlist-card').evaluateAll(cards=>cards.flatMap(card=>{
   const c=card.getBoundingClientRect(),a=card.querySelector('.playlist-card-actions').getBoundingClientRect(),bs=[...card.querySelectorAll('.playlist-card-actions button')].map(b=>({label:b.getAttribute('aria-label'),r:b.getBoundingClientRect(),sw:b.scrollWidth,cw:b.clientWidth}));
   const out=[];for(const b of bs){if(b.r.left<c.left-1||b.r.right>c.right+1||b.r.top<c.top-1||b.r.bottom>c.bottom+1||b.r.left<a.left-1||b.r.right>a.right+1||b.sw>b.cw+1)out.push(b.label+' overflows '+JSON.stringify({card:c.toJSON(),button:b.r.toJSON(),sw:b.sw,cw:b.cw}))}
   for(let i=0;i<bs.length;i++)for(let j=i+1;j<bs.length;j++){const a=bs[i].r,b=bs[j].r;if(a.left<b.right-1&&a.right>b.left+1&&a.top<b.bottom-1&&a.bottom>b.top+1)out.push('buttons overlap')}
   return out;
  }));assert.deepEqual(failures,[]);assert(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1),'document overflow');
 }
 for(role of ['admin','listener','guest']){
  await p.goto(url+'/playlists');await p.locator('#listsCatalog .playlist-card').first().waitFor();await p.waitForFunction(r=>document.querySelectorAll('#listsCatalog .playlist-card').length===(r==='guest'?3:4),role);
  for(const width of [1920,1366,1024,768,600,390,360,320]){
   await p.setViewportSize({width,height:900});await p.locator('#listsCards').click();await check('#listsCatalog');await p.locator('#listsRows').click();await check('#listsCatalog');
  }
  await p.setViewportSize({width:1920,height:900});await p.locator('#listsCards').click();
  if(role==='admin'){
   await p.getByRole('button',{name:'Действия: MODS',exact:true}).click();
   for(const name of ['Изменить','Переименовать','Копировать','Удалить'])assert(await p.locator('#serviceActions').getByRole('button',{name,exact:true}).isVisible());
   await p.locator('#serviceActions').getByRole('button',{name:'Изменить',exact:true}).click();await p.locator('#listEditor').waitFor({state:'visible'});await p.locator('#editorCancel').click();
  }
  if(role==='listener'){
   await p.getByRole('button',{name:'Действия: MODS',exact:true}).click();assert.equal(await p.locator('#serviceActions').getByRole('button',{name:'Удалить',exact:true}).count(),0);assert(await p.locator('#serviceActions').getByRole('button',{name:'Копировать',exact:true}).isVisible());await p.keyboard.press('Escape');
  }
  await p.goto(url);await p.locator('#publicLists .playlist-card').first().waitFor();
  for(const width of [1920,1366,768,390,320]){await p.setViewportSize({width,height:900});await check('#publicLists');if(role!=='guest')await check('#personalLists')}
 }
 assert.deepEqual(errors,[]);console.log('PASS playlist action geometry: cards, rows, home, 320–1920px, all 3 roles and permission-aware menu');
 }finally{await browser?.close();server.close()}
})().catch(e=>{console.error(e);process.exitCode=1});
