const {selectiveLibrary}=require('./library-query-fixture.cjs');
const {chromium,firefox}=require(process.env.PLAYWRIGHT_MODULE||'playwright');
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path');
const http=require('node:http'),{zipSync}=require('fflate');
const root=path.resolve(__dirname,'../dist');
const tracks=Array.from({length:27275},(_,i)=>({id:i.toString(16).padStart(32,'0'),source:'music',name:'song'+i+'.pt3',path:'ZX/song'+i+'.pt3',mode:'ay',format:'pt3',size:300}));
function bmp(color,w=275,h=116){const stride=(w*3+3)&~3,b=Buffer.alloc(54+stride*h,color);b.fill(0,0,54);b.write('BM');b.writeUInt32LE(b.length,2);b.writeUInt32LE(54,10);b.writeUInt32LE(40,14);b.writeInt32LE(w,18);b.writeInt32LE(h,22);b.writeUInt16LE(1,26);b.writeUInt16LE(24,28);return b}
const archives={a:zipSync({'main.bmp':bmp(40)}),b:process.env.LAYOUT_WSZ_FIXTURE?fs.readFileSync(process.env.LAYOUT_WSZ_FIXTURE):zipSync({'main.bmp':bmp(90),'pledit.bmp':bmp(70,280,120)})};
let preferred='a';
const skins=()=>['a','b','broken'].map(id=>({id,name:id,size:archives[id]?.length||1,visible:true,default:id===preferred}));
const server=http.createServer((req,res)=>{const u=new URL(req.url,'http://localhost');const json=x=>{res.setHeader('content-type','application/json');res.end(JSON.stringify(x))};
 if(selectiveLibrary(req,res,u,tracks,json))return;
 if(u.pathname==='/api/library')return json(tracks);
 if(u.pathname.startsWith('/api/library/info/')){
  const t=tracks.find(t=>t.id===u.pathname.split('/').pop());
  if(!t){res.statusCode=404;return json({error:'Unknown track'})}
  return json({...t,title:'Information fixture',license:'unknown',state:'identified',sources:[{provider:'ModLand',method:'По MD5',status:'identity',url:'https://modland.com/pub/example.pt3'}]});
 }
 if(u.pathname==='/api/me')return json({role:'guest',name:''});
 if(u.pathname==='/api/skins')return json(skins());
 if(u.pathname.startsWith('/api/skins/')){const a=archives[u.pathname.split('/').pop()];if(!a){res.statusCode=404;return res.end()}res.setHeader('content-type','application/zip');return res.end(a)}
 if(u.pathname.startsWith('/api/'))return json([]);
 const file=path.join(root,u.pathname==='/'?'index.html':u.pathname);if(!fs.existsSync(file)){res.statusCode=404;return res.end()}
 res.setHeader('content-type',({'.js':'text/javascript','.css':'text/css','.wasm':'application/wasm','.html':'text/html'})[path.extname(file)]||'application/octet-stream');fs.createReadStream(file).pipe(res);
});
(async()=>{await new Promise(r=>server.listen(0,'127.0.0.1',r));let browser;
try{
 browser=process.env.BROWSER==='firefox'?await firefox.launch({executablePath:process.env.FIREFOX_BIN||undefined}):await chromium.launch({executablePath:process.env.CHROME_BIN||undefined,args:['--no-sandbox']});
 const p=await browser.newPage({viewport:{width:393,height:738},hasTouch:true}),errors=[];p.on('pageerror',e=>errors.push(String(e)));
 await p.addInitScript(ids=>{if(window!==window.top)return;if(!localStorage.getItem('runeamp-queue-v1'))localStorage.setItem('runeamp-queue-v1',JSON.stringify({ids,current:ids[ids.length-1]}));if(!localStorage.getItem('runeamp-visual-v1'))localStorage.setItem('runeamp-visual-v1',JSON.stringify({skin:'silver',explicit:true}))},tracks.map(t=>t.id));
 const url='http://127.0.0.1:'+server.address().port;
 const waitSkin=async(s,explicit)=>p.waitForFunction(([s,e])=>{const v=JSON.parse(localStorage.getItem('runeamp-visual-v1')||'{}');return v.skin===s&&v.explicit===e&&document.querySelector('#playerWindow').classList.contains('imported-skin')===s.startsWith('server:')},[s,explicit]);
 const open=()=>p.locator('#openPlayer').click(),settings=()=>p.locator('#wszShowSettings').click();
 const checkLayout=async()=>{const l=await p.evaluate(()=>{const q=document.querySelector('#queue'),w=document.querySelector('#playerWindow'),b=document.querySelector('#wszShowSettings'),r=b.getBoundingClientRect(),t=document.querySelector(w.classList.contains('imported-skin')?'#wszPanel':'#dragHandle').getBoundingClientRect(),v=visualViewport;return {queue:q.clientHeight,scroll:q.scrollHeight,hit:document.elementFromPoint(r.x+r.width/2,r.y+r.height/2)?.id,top:t.top,headerBottom:t.bottom,headerLimit:document.querySelector('#playerTop').getBoundingClientRect().bottom,bottom:r.bottom,viewTop:v.offsetTop,viewBottom:v.offsetTop+v.height,windowBottom:w.getBoundingClientRect().bottom,scrollTop:w.scrollTop}});assert(l.queue>0&&l.queue<l.viewBottom-l.viewTop&&l.scroll>100000,JSON.stringify(l));assert.equal(l.hit,'wszShowSettings',JSON.stringify(l));assert(l.top>=l.viewTop-1&&l.headerBottom<=l.headerLimit+1&&l.bottom<=l.viewBottom+1&&l.windowBottom<=l.viewBottom+1&&l.scrollTop===0,JSON.stringify(l));};
 const checkInfo=async(button)=>{
  await p.locator('#'+button).click();
  const dialog=p.locator('#rightsInfoDialog');
  await dialog.locator('#rightsInfoTitle').getByText('Information fixture').waitFor();
  await dialog.locator('#trackInfoSources').getByText('ModLand').waitFor();
  const rect=await dialog.evaluate(d=>({left:d.getBoundingClientRect().left,right:d.getBoundingClientRect().right,width:innerWidth,overflow:d.scrollWidth>d.clientWidth+1}));
  assert(rect.left>=0&&rect.right<=rect.width&&!rect.overflow,JSON.stringify(rect));
  await dialog.locator('#rightsInfoClose').click();
  assert(await dialog.isHidden());
 };
 const checkSizes=async()=>{for(const viewport of [{width:360,height:640},{width:393,height:738},{width:412,height:860},{width:393,height:520}]){await p.setViewportSize(viewport);await p.waitForTimeout(100);await checkLayout()}};
 await p.goto(url);await p.waitForFunction(()=>document.querySelector('#playlistcount').textContent==='27275');await waitSkin('silver',true);await checkInfo('miniInfo');await open();await checkInfo('playerInfo');
 const currentVisible=()=>p.waitForFunction(()=>{const q=document.querySelector('#queue'),r=q.querySelector('.track.current');if(!r)return false;const a=q.getBoundingClientRect(),b=r.getBoundingClientRect();return b.top>=a.top-1&&b.bottom<=a.bottom+1});
 await currentVisible();await p.locator('#queue').evaluate(e=>e.scrollTop=0);await p.waitForFunction(()=>document.querySelector('#queue').scrollTop===0);await p.locator('#minimize').click();await open();await currentVisible();
 await p.locator('#nativeSkinSettings').click();await p.locator('#autoFollow').uncheck();await p.locator('#nativeSkinSettings').click();await p.locator('#queue').evaluate(e=>e.scrollTop=0);await p.locator('#minimize').click();await open();await p.waitForTimeout(100);assert.equal(await p.locator('#queue').evaluate(e=>e.scrollTop),0);
 await p.locator('#nativeSkinSettings').click();await p.locator('#autoFollow').check();await p.locator('#nativeSkinSettings').click();await currentVisible();

 const layout=await p.evaluate(()=>{const q=document.querySelector('#queue'),b=document.querySelector('#wszShowSettings'),r=b.getBoundingClientRect();return {height:q.clientHeight,scroll:q.scrollHeight,hit:document.elementFromPoint(r.x+r.width/2,r.y+r.height/2)?.id,windowScroll:document.querySelector('#playerWindow').scrollHeight,viewport:innerHeight}});
 assert(layout.height>0&&layout.height<layout.viewport&&layout.scroll>100000);assert.equal(layout.hit,'wszShowSettings');assert(layout.windowScroll<=layout.viewport+2);
 await checkSizes();await p.setViewportSize({width:393,height:738});await p.locator('#queue').evaluate(e=>e.scrollTop=e.scrollHeight);await p.waitForFunction(()=>Array.from(document.querySelectorAll('#queue .track')).some(e=>e.textContent.includes('song27274')));
 await checkLayout();await p.locator('#nativeSkinSettings').click();await checkLayout();await p.locator('#skin').selectOption('default');await waitSkin('server:a',false);
 await settings();await p.locator('#skin').selectOption('server:broken');await p.waitForFunction(()=>document.querySelector('#playerNotice').textContent.includes('Скин недоступен'));await waitSkin('server:a',false);
 await p.locator('#skin').selectOption('server:b');await waitSkin('server:b',true);await checkInfo('playerInfo');await checkSizes();await p.setViewportSize({width:393,height:738});await p.locator('#eqToggle').click();await settings();await checkLayout();await p.locator('#eqToggle').click();await settings();
 await p.locator('#wszMin').click();await open();await waitSkin('server:b',true);
 await settings();await p.locator('#skin').selectOption('default');await waitSkin('server:a',false);
 await p.locator('#wszMin').click();preferred='b';await open();await waitSkin('server:b',false);
 await p.reload();await waitSkin('server:b',false);assert.equal(await p.locator('#skin').inputValue(),'default');
 await p.setViewportSize({width:1280,height:720});await open();await p.locator('#queueResize').focus();await p.keyboard.press('End');await p.waitForTimeout(150);await checkLayout();await p.setViewportSize({width:1024,height:500});await p.waitForTimeout(150);await checkLayout();await p.locator('#wszMin').click();await p.setViewportSize({width:393,height:738});await open();await checkLayout();
 assert.deepEqual(errors,[]);console.log('PASS native and framed WSZ layout, 27275 tracks, four mobile viewports, header/footer, desktop resizing, default and manual skin choices, failed download, reopen and reload');
}finally{await browser?.close();server.close()}})().catch(e=>{console.error(e);process.exitCode=1});
