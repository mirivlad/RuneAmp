const {chromium,firefox}=require(process.env.PLAYWRIGHT_MODULE||'playwright');
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path');
const http=require('node:http'),{zipSync}=require('fflate');
const root=path.resolve(__dirname,'../dist');
const tracks=Array.from({length:27275},(_,i)=>({id:i.toString(16).padStart(32,'0'),source:'music',name:'song'+i+'.pt3',path:'ZX/song'+i+'.pt3',mode:'ay',format:'pt3',size:300}));
function bmp(color){const w=275,h=116,stride=(w*3+3)&~3,b=Buffer.alloc(54+stride*h,color);b.fill(0,0,54);b.write('BM');b.writeUInt32LE(b.length,2);b.writeUInt32LE(54,10);b.writeUInt32LE(40,14);b.writeInt32LE(w,18);b.writeInt32LE(h,22);b.writeUInt16LE(1,26);b.writeUInt16LE(24,28);return b}
const archives={a:zipSync({'main.bmp':bmp(40)}),b:zipSync({'main.bmp':bmp(90)})};
let preferred='a';
const skins=()=>['a','b','broken'].map(id=>({id,name:id,size:archives[id]?.length||1,visible:true,default:id===preferred}));
const server=http.createServer((req,res)=>{const u=new URL(req.url,'http://localhost');const json=x=>{res.setHeader('content-type','application/json');res.end(JSON.stringify(x))};
 if(u.pathname==='/api/library')return json(tracks);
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
 await p.addInitScript(ids=>{if(window!==window.top)return;if(!localStorage.getItem('runeamp-queue-v1'))localStorage.setItem('runeamp-queue-v1',JSON.stringify({ids,current:ids[0]}));if(!localStorage.getItem('runeamp-visual-v1'))localStorage.setItem('runeamp-visual-v1',JSON.stringify({skin:'silver',explicit:true}))},tracks.map(t=>t.id));
 const url='http://127.0.0.1:'+server.address().port;
 const waitSkin=async(s,explicit)=>p.waitForFunction(([s,e])=>{const v=JSON.parse(localStorage.getItem('runeamp-visual-v1')||'{}');return v.skin===s&&v.explicit===e&&document.querySelector('#playerWindow').classList.contains('imported-skin')===s.startsWith('server:')},[s,explicit]);
 const open=()=>p.locator('#openPlayer').click(),settings=()=>p.locator('#wszShowSettings').click();
 await p.goto(url);await p.waitForFunction(()=>document.querySelector('#playlistcount').textContent==='27275');await waitSkin('silver',true);await open();
 const layout=await p.evaluate(()=>{const q=document.querySelector('#queue'),b=document.querySelector('#wszShowSettings'),r=b.getBoundingClientRect();return {height:q.clientHeight,scroll:q.scrollHeight,hit:document.elementFromPoint(r.x+r.width/2,r.y+r.height/2)?.id,windowScroll:document.querySelector('#playerWindow').scrollHeight,viewport:innerHeight}});
 assert(layout.height>0&&layout.height<layout.viewport&&layout.scroll>100000);assert.equal(layout.hit,'wszShowSettings');assert(layout.windowScroll<=layout.viewport+2);
 await p.locator('#queue').evaluate(e=>e.scrollTop=e.scrollHeight);await p.waitForFunction(()=>Array.from(document.querySelectorAll('#queue .track')).some(e=>e.textContent.includes('song27274')));
 await p.locator('#nativeSkinSettings').click();await p.locator('#skin').selectOption('default');await waitSkin('server:a',false);
 await settings();await p.locator('#skin').selectOption('server:broken');await p.waitForFunction(()=>document.querySelector('#playerNotice').textContent.includes('Скин недоступен'));await waitSkin('server:a',false);
 await p.locator('#skin').selectOption('server:b');await waitSkin('server:b',true);
 await p.locator('#wszMin').click();await open();await waitSkin('server:b',true);
 await settings();await p.locator('#skin').selectOption('default');await waitSkin('server:a',false);
 await p.locator('#wszMin').click();preferred='b';await open();await waitSkin('server:b',false);
 await p.reload();await waitSkin('server:b',false);assert.equal(await p.locator('#skin').inputValue(),'default');
 assert.deepEqual(errors,[]);console.log('PASS 27275-track mobile queue, header and footer settings, default, explicit choice, failed download, reopen and reload');
}finally{await browser?.close();server.close()}})().catch(e=>{console.error(e);process.exitCode=1});
