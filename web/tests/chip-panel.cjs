const {chromium,firefox}=require(process.env.PLAYWRIGHT_MODULE||'playwright');
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),http=require('node:http');
const {tonePT3,toneTS,toneYM}=require('./chip-fixture.cjs');
const {toneSID}=require('./sid-fixture.cjs');
const {toneMOD}=require('./tracker-fixture.cjs');
const root=path.resolve(__dirname,'../dist');
const server=http.createServer((req,res)=>{
 res.setHeader('Content-Security-Policy',"default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; media-src 'self' blob:; img-src 'self' data:; worker-src 'self' blob:; frame-src 'self'; connect-src 'self'; frame-ancestors 'none'; object-src 'none'; base-uri 'self'");
 const u=new URL(req.url,'http://localhost');
 if(u.pathname.startsWith('/api/')){res.setHeader('content-type','application/json');return res.end(JSON.stringify(u.pathname==='/api/me'?{role:'guest',name:''}:[]))}
 const file=path.join(root,u.pathname==='/'?'index.html':u.pathname);if(!fs.existsSync(file)){res.statusCode=404;return res.end()}
 res.setHeader('content-type',({'.js':'text/javascript','.css':'text/css','.wasm':'application/wasm','.html':'text/html'})[path.extname(file)]||'application/octet-stream');fs.createReadStream(file).pipe(res);
});
(async()=>{await new Promise(r=>server.listen(0,'127.0.0.1',r));let browser;
try{
 browser=process.env.BROWSER==='firefox'?await firefox.launch({executablePath:process.env.FIREFOX_BIN||undefined}):await chromium.launch({executablePath:process.env.CHROME_BIN||undefined,args:['--no-sandbox','--autoplay-policy=no-user-gesture-required']});
 const p=await browser.newPage({viewport:{width:1280,height:800}}),errors=[];p.on('pageerror',e=>errors.push(String(e)));
 await p.goto('http://127.0.0.1:'+server.address().port);
 await p.locator('#openPlayer').click();
 await p.locator('#localFiles').setInputFiles([{name:'test.pt3',mimeType:'application/octet-stream',buffer:tonePT3()},{name:'test.ts',mimeType:'application/octet-stream',buffer:toneTS()},{name:'test.ym',mimeType:'application/octet-stream',buffer:toneYM()},{name:'test.sid',mimeType:'application/octet-stream',buffer:toneSID()},{name:'test.mod',mimeType:'application/octet-stream',buffer:toneMOD()}]);
 await p.locator('#play').click();try{await p.locator('#chipToggle').waitFor({state:'visible',timeout:12000})}catch(e){console.error('CHIP startup:',await p.locator('#status').textContent(),await p.locator('#playerNotice').textContent(),errors);throw e}
 await p.locator('#chipToggle').click();await p.locator('#chipMute2').waitFor({state:'visible'});
 assert.equal(await p.locator('#chipChannels button').count(),3);
 await p.waitForFunction(()=>document.querySelector('#chipReg0-0').textContent!=='--');
 assert.equal(await p.locator('#chipChannels canvas').count(),3);
 const bounds=()=>p.evaluate(()=>{const w=document.querySelector('#playerWindow').getBoundingClientRect(),c=document.querySelector('#chipPanel').getBoundingClientRect();return {w:{left:w.left,right:w.right,top:w.top,bottom:w.bottom},c:{left:c.left,right:c.right,top:c.top,bottom:c.bottom},side:document.querySelector('#chipPanel').dataset.side,queue:document.querySelector('#queue').clientHeight,width:innerWidth,height:innerHeight}});
 await p.waitForTimeout(200);let l=await bounds();assert(l.c.left>=-1&&l.c.right<=l.width+1&&l.c.bottom<=l.height+1,JSON.stringify(l));assert(l.c.left>=l.w.right-3||l.c.right<=l.w.left+3,JSON.stringify(l));
 await p.locator('#chipMute0').click();assert.equal(await p.locator('#chipMute0').getAttribute('aria-pressed'),'true');
 await p.locator('#chipModel').selectOption('ym');await p.locator('#chipLayout').selectOption('CBA');
 await p.waitForFunction(()=>document.querySelector('#time').textContent!=='00:00');const before=await p.locator('#time').textContent();
 await p.waitForTimeout(1200);assert((await p.locator('#time').textContent())>before,'track continues');
 await p.locator('#next').click();await p.locator('#chipMute5').waitFor({state:'visible'});assert.equal(await p.locator('#chipChannels button').count(),6);
 assert.equal(await p.locator('#chipMute0').getAttribute('aria-pressed'),'true');assert.equal(await p.locator('#chipMute3').getAttribute('aria-pressed'),'false');
 await p.locator('#chipMute5').click();assert.equal(await p.locator('#chipMute5').getAttribute('aria-pressed'),'true');
 const stored=await p.evaluate(()=>JSON.parse(localStorage.getItem('runeamp-pref')).chipSettings);assert.deepEqual(stored,{model:'ym',layout:'CBA',muted:[true,false,false,false,false,true]});
 // Move window to both edges and verify the drawer follows it.
 for(const x of [10,800]){
  await p.locator('#playerWindow').evaluate((e,x)=>{e.style.left=x+'px';e.style.right='auto'},x);
  await p.evaluate(()=>window.dispatchEvent(new Event('resize')));await p.waitForTimeout(180);l=await bounds();
  assert(l.c.left>=-1&&l.c.right<=l.width+1,JSON.stringify(l));assert(l.c.left>=l.w.right-3||l.c.right<=l.w.left+3,JSON.stringify(l));
 }
 for(const viewport of [{width:360,height:640},{width:393,height:520},{width:412,height:860}]){
  await p.setViewportSize(viewport);await p.waitForTimeout(180);l=await bounds();
  assert(l.c.left>=-1&&l.c.right<=l.width+1&&l.c.bottom<=l.height+1&&l.queue>0,JSON.stringify(l));
  assert(await p.locator('#chipClose').isVisible());
 }
 await p.locator('#chipReset').click();assert.equal(await p.locator('#chipModel').inputValue(),'auto');assert.equal(await p.locator('#chipLayout').inputValue(),'ABC');
 await p.locator('#next').click();await p.locator('#chipMute2').waitFor({state:'visible'});
 await p.waitForFunction(()=>document.querySelector('#chipInfo').textContent.includes('YM2149'));assert.equal(await p.locator('#chipChannels button').count(),3);
 await p.locator('#next').click();await p.waitForFunction(()=>document.querySelector('#chipInfo').textContent.includes('reSIDfp'));
 await p.waitForFunction(()=>document.querySelector('#chipReg0-4').textContent==='11');
 assert(await p.locator('#chipModelRow').isHidden());assert(await p.locator('#chipLayoutRow').isHidden());
 assert.equal(await p.locator('#chipChannels canvas').count(),3);
 await p.locator('#chipMute0').click();assert.equal(await p.locator('#chipMute0').getAttribute('aria-pressed'),'true');
 await p.locator('#chipReset').click();assert.equal(await p.locator('#chipMute0').getAttribute('aria-pressed'),'false');
 await p.locator('#next').click();await p.locator('#chipToggle').waitFor({state:'hidden'});assert(await p.locator('#chipPanel').isHidden());
 assert.deepEqual(errors,[]);console.log('PASS CHIP drawer desktop/mobile, PT3/TurboSound/YM/SID, real register snapshots, scopes, controls, persistence, track changes and incompatible format');
}finally{await browser?.close();server.close()}})().catch(e=>{console.error(e);process.exitCode=1});
