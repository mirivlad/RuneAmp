const {chromium}=require(process.env.PLAYWRIGHT_MODULE||'playwright');
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),http=require('node:http'),{execFileSync}=require('node:child_process');
const root=path.resolve(__dirname,'../dist'),id='a'.repeat(32);
const track={id,name:'test.sid',path:'test.sid',source:'music',mode:'sid',format:'sid',size:200,songs:3,defaultSong:2,song:2};
const audio=execFileSync('ffmpeg',['-v','error','-f','lavfi','-i','sine=frequency=440:duration=20','-f','mp3','pipe:1'],{maxBuffer:1024*1024});
const requests=[];
const server=http.createServer((req,res)=>{
 const u=new URL(req.url,'http://localhost'),json=x=>{res.setHeader('content-type','application/json');res.end(JSON.stringify(x))};
 if(u.pathname==='/api/library')return json([track]);if(u.pathname==='/api/me')return json({role:'guest',name:''});
 if(u.pathname.startsWith('/api/stream/')){requests.push(u.pathname);res.setHeader('content-type','audio/mpeg');return res.end(audio)}
 if(u.pathname.startsWith('/api/'))return json([]);
 const file=path.join(root,u.pathname==='/'?'index.html':u.pathname);if(!fs.existsSync(file)){res.statusCode=404;return res.end()}
 res.setHeader('content-type',({'.js':'text/javascript','.css':'text/css','.wasm':'application/wasm','.html':'text/html'})[path.extname(file)]||'application/octet-stream');fs.createReadStream(file).pipe(res);
});
(async()=>{await new Promise(r=>server.listen(0,'127.0.0.1',r));let browser;
try{
 browser=await chromium.launch({args:['--no-sandbox','--autoplay-policy=no-user-gesture-required']});const p=await browser.newPage({viewport:{width:1280,height:800}}),errors=[];p.on('pageerror',e=>errors.push(String(e)));
 await p.addInitScript(id=>{if(window!==top)return;if(!localStorage.getItem('runeamp-queue-v1'))localStorage.setItem('runeamp-queue-v1',JSON.stringify({ids:[id],current:id,selected:id}))},id);
 await p.goto('http://127.0.0.1:'+server.address().port);await p.waitForFunction(()=>document.querySelector('#playlistcount').textContent==='1');
 await p.locator('#openPlayer').click();await p.locator('#subsongSelect').waitFor({state:'visible'});assert.equal(await p.locator('#subsongSelect').inputValue(),'2');
 await p.locator('#subsongSelect').selectOption('3');await p.waitForFunction(()=>document.querySelector('#now').textContent.includes('3/3'));
 await p.waitForFunction(()=>JSON.parse(localStorage.getItem('runeamp-queue-v1')).ids[0].endsWith('~3'));
 assert.equal(await p.locator('#playlistcount').textContent(),'1');
 await p.waitForFunction(()=>document.querySelector('#audio').getAttribute('src')?.endsWith('~3'));
 assert(requests.includes('/api/stream/'+id+'~3'));
 await p.reload();await p.waitForFunction(()=>document.querySelector('#now').textContent.includes('3/3'));await p.locator('#openPlayer').click();
 assert.equal(await p.locator('#subsongSelect').inputValue(),'3');
 await p.locator('#subsongSelect').selectOption('2');await p.waitForFunction(()=>document.querySelector('#now').textContent==='test.sid');
 await p.waitForFunction(()=>JSON.parse(localStorage.getItem('runeamp-queue-v1')).ids[0].length===32);
 assert.deepEqual(errors,[]);console.log('PASS default subsong, explicit stream, one physical track, saved queue and reload');
}finally{await browser?.close();server.close()}})().catch(e=>{console.error(e);process.exitCode=1});
