const {chromium,firefox}=require(process.env.PLAYWRIGHT_MODULE||'playwright');
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),http=require('node:http');
const {tonePT3,toneTS,toneYM}=require('./chip-fixture.cjs');
const {toneSID,multiSID}=require('./sid-fixture.cjs');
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
 await p.locator('#localFiles').setInputFiles([{name:'test.pt3',mimeType:'application/octet-stream',buffer:tonePT3()},{name:'test.ts',mimeType:'application/octet-stream',buffer:toneTS()},{name:'test.ym',mimeType:'application/octet-stream',buffer:toneYM()},{name:'test.sid',mimeType:'application/octet-stream',buffer:toneSID()},{name:'test-2sid.sid',mimeType:'application/octet-stream',buffer:multiSID(2)},{name:'test-3sid.sid',mimeType:'application/octet-stream',buffer:multiSID(3)},{name:'test.mod',mimeType:'application/octet-stream',buffer:toneMOD()}]);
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
 const columns=()=>p.locator('#chipChannels').evaluate(e=>({scroll:e.scrollWidth,client:e.clientWidth,children:Array.from(e.querySelectorAll('fieldset'),f=>{const b=f.getBoundingClientRect();return {left:b.left,right:b.right,top:b.top,width:b.width}})}));
 const checkColumns=async(n,fit=true)=>{const a=await columns();assert.equal(a.children.length,n);for(let i=1;i<n;i++){assert(Math.abs(a.children[i].top-a.children[0].top)<2,JSON.stringify(a));assert(a.children[i].left>=a.children[i-1].right,JSON.stringify(a))}if(fit)assert(a.scroll<=a.client+2,JSON.stringify(a));return a};
 await checkColumns(2);
 // Alternate the shortest and longest possible diagnostics synchronously,
 // measuring every scope and label before the real worker's next update.
 const checkStableLabels=async(kind)=>p.evaluate(kind=>{
  const labels=[...document.querySelectorAll('#chipChannels .chip-voice small')],scopes=[...document.querySelectorAll('#chipChannels canvas')],meta=[...document.querySelectorAll('#chipChannels .chip-meta')];
  const saved=[...labels,...meta].map(e=>e.textContent);
  const short=kind==='sid'?'V1 · ≈0.0 Hz · PW 0\n—\nADSR 0/0/0/0 · —':'A · 0.1 Hz\nVOL 0 · —';
  const long=kind==='sid'?'V3 · ≈3994.8 Hz · PW 4095\nTRI+SAW+PULSE+NOISE\nADSR F/F/F/F · G S R T':'C · 125000.0 Hz\nENV 31 · T N';
  const geom=()=>scopes.map(e=>{const r=e.getBoundingClientRect();return [r.top,r.left,r.width,r.height]});
  try{
   labels.forEach(e=>e.textContent=short);meta.forEach(e=>e.textContent='—\n—');const first=geom();
   for(let i=0;i<30;i++){
    labels.forEach((e,j)=>e.textContent=(i+j)%2?long:short);meta.forEach(e=>e.textContent=i%2?'Шум: 31 · ENV 65535 / FF\n2.000 MHz':'—\n—');
    if(JSON.stringify(geom())!==JSON.stringify(first))throw Error('Scope geometry changed: '+JSON.stringify({first,now:geom()}));
    for(const e of [...labels,...meta])if(e.scrollWidth>e.clientWidth+1||e.scrollHeight>e.clientHeight+1)throw Error('Clipped diagnostic text: '+e.textContent+' '+e.scrollWidth+'/'+e.clientWidth+' '+e.scrollHeight+'/'+e.clientHeight);
   }
  }finally{[...labels,...meta].forEach((e,i)=>e.textContent=saved[i])}
 },kind);
 await checkStableLabels('ay');
 // Drag the attached assembly by the CHIP header on either side.
 for(const side of ['right','left']){
  await p.locator('#playerWindow').evaluate((e,side)=>{e.style.left=(side==='right'?50:700)+'px';e.style.top='80px';e.style.right='auto';e.style.bottom='auto'},side);
  await p.evaluate(()=>window.dispatchEvent(new Event('resize')));await p.waitForTimeout(200);
  const old=await bounds();assert.equal(old.side,side);
  const header=await p.locator('#chipDrag strong').boundingBox();assert(header);
  const x=header.x+header.width/2,y=header.y+header.height/2,dx=side==='right'?60:-60,dy=35;
  await p.mouse.move(x,y);await p.mouse.down();await p.mouse.move(x+dx,y+dy,{steps:10});await p.mouse.up();
  const moved=await bounds();
  assert.equal(moved.side,side);assert(Math.abs(moved.w.left-old.w.left-dx)<3,JSON.stringify({old,moved}));assert(Math.abs(moved.w.top-old.w.top-dy)<3,JSON.stringify({old,moved}));
  assert(Math.abs(moved.c.left-old.c.left-dx)<3);assert(Math.abs(moved.c.top-old.c.top-dy)<3);
  const saved=await p.evaluate(()=>JSON.parse(localStorage.getItem('runeamp-window')));assert(Math.abs(saved.x-moved.w.left)<1&&Math.abs(saved.y-moved.w.top)<1);
 }
 await p.locator('#chipClose').click();assert(await p.locator('#chipPanel').isHidden());
 await p.locator('#chipToggle').click();await p.locator('#chipMute5').waitFor({state:'visible'});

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
  const a=await checkColumns(2,false);assert(a.scroll>a.client);await checkStableLabels('ay');await p.locator('#chipChannels').evaluate(e=>e.scrollLeft=e.scrollWidth);await p.locator('#chipMute5').click();await p.locator('#chipChannels').evaluate(e=>e.scrollLeft=0);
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
 await p.setViewportSize({width:1600,height:900});
 await p.locator('#next').click();await p.locator('#chipMute5').waitFor({state:'visible'});await checkColumns(2);
 await p.locator('#next').click();await p.locator('#chipMute8').waitFor({state:'visible'});await checkColumns(3);await checkStableLabels('sid');
 await p.waitForTimeout(200);l=await bounds();assert(l.c.left>=-1&&l.c.right<=l.width+1,JSON.stringify(l));
 await p.setViewportSize({width:900,height:650});await p.waitForTimeout(200);await checkColumns(3,false);await checkStableLabels('sid');
 l=await bounds();assert(l.c.left>=-1&&l.c.right<=l.width+1,JSON.stringify(l));
 await p.locator('#chipMute8').click();
 await p.locator('#next').click();await p.locator('#chipToggle').waitFor({state:'hidden'});assert(await p.locator('#chipPanel').isHidden());
 assert.deepEqual(errors,[]);console.log('PASS stable CHIP labels, columns and attached header drag on both sides, desktop/mobile, PT3/TurboSound/YM/SID, real register snapshots, scopes, controls, persistence, track changes and incompatible format');
}finally{await browser?.close();server.close()}})().catch(e=>{console.error(e);process.exitCode=1});
