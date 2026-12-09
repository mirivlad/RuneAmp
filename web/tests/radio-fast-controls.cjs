const {chromium}=require(process.env.PLAYWRIGHT_MODULE||'playwright');
const assert=require('node:assert/strict'),http=require('node:http'),fs=require('node:fs'),path=require('node:path');
const root=path.resolve(__dirname,'../dist');
const {createGzip,constants}=require('node:zlib');
const tracks=Array.from({length:101},(_,i)=>({id:i.toString(16).padStart(32,'0'),name:'track-'+i+'.wav',path:'track-'+i+'.wav',source:'music',format:'wav',mode:'native',size:320044}));
const station=id=>({id,name:id,description:'',public:true,formats:['wav'],query:'',folder:'',author:'',platform:'',chip:'',group:'',year:'',profile:'random'});
const wav=Buffer.alloc(320044);wav.write('RIFF');wav.writeUInt32LE(wav.length-8,4);wav.write('WAVEfmt ',8);wav.writeUInt32LE(16,16);wav.writeUInt16LE(1,20);wav.writeUInt16LE(1,22);wav.writeUInt32LE(8000,24);wav.writeUInt32LE(16000,28);wav.writeUInt16LE(2,32);wav.writeUInt16LE(16,34);wav.write('data',36);wav.writeUInt32LE(wav.length-44,40);
const pending=new Map(),requests=[];
const server=http.createServer((req,res)=>{
 const u=new URL(req.url,'http://localhost'),json=x=>{res.setHeader('content-type','application/json');res.end(JSON.stringify(x))};
 if(u.pathname==='/api/me')return json({role:'guest',name:''});
 if(u.pathname==='/api/stations')return json([station('A'),station('B')]);
 if(u.pathname==='/api/stations/A/start'||u.pathname==='/api/stations/B/start'){
  const id=u.pathname.split('/')[3],pool=id==='A'?tracks.slice(0,100):tracks.slice(100);
  req.resume();req.on('end',()=>{res.setHeader('content-type','application/x-ndjson');res.setHeader('content-encoding','gzip');const gzip=createGzip({level:4});gzip.pipe(res);res.on('close',()=>gzip.destroy());gzip.write(JSON.stringify({first:pool[pool.length-1],count:pool.length,profile:'random'})+'\n');gzip.flush(constants.Z_SYNC_FLUSH);pending.set(id,()=>{if(!gzip.destroyed&&!res.destroyed)gzip.end(JSON.stringify(pool)+'\n')})});return
 }
 if(u.pathname.startsWith('/api/media/')){requests.push(u.pathname);res.setHeader('content-type','audio/wav');return res.end(wav)}
 if(u.pathname.startsWith('/api/'))return json([]);
 const file=path.join(root,u.pathname==='/'?'index.html':u.pathname);if(!fs.existsSync(file)){res.statusCode=404;return res.end()}
 res.setHeader('content-type',({'.js':'text/javascript','.css':'text/css','.html':'text/html','.wasm':'application/wasm'})[path.extname(file)]||'application/octet-stream');fs.createReadStream(file).pipe(res);
});
(async()=>{let browser;try{
 await new Promise(r=>server.listen(0,'127.0.0.1',r));browser=await chromium.launch({args:['--no-sandbox','--autoplay-policy=no-user-gesture-required']});const p=await browser.newPage({viewport:{width:1280,height:800}}),errors=[];p.on('pageerror',e=>errors.push(String(e)));
 await p.goto('http://127.0.0.1:'+server.address().port);
 const start=id=>p.locator('#customStations button[data-station="'+id+'"]').click(),now=name=>p.waitForFunction(n=>document.querySelector('#now').textContent===n,name),count=n=>p.waitForFunction(n=>document.querySelector('#queuecount').textContent===n+' треков',n);
 await start('A');await now('track-99.wav');await p.locator('#openPlayer').click();await p.waitForFunction(()=>document.querySelector('#status').textContent==='Воспроизведение');assert(requests.includes('/api/media/'+tracks[99].id));
 // Next while the queue is incomplete must not restart the first track.
 await p.locator('#next').click();await now('track-99.wav');pending.get('A')();await count(100);await p.waitForFunction(()=>document.querySelector('#now').textContent!=='track-99.wav');
 const visible=()=>p.waitForFunction(()=>{const q=document.querySelector('#queue'),r=q.querySelector('.track.current');if(!r)return false;const a=q.getBoundingClientRect(),b=r.getBoundingClientRect();return b.top>=a.top-1&&b.bottom<=a.bottom+1});
 await visible();await p.locator('#playerStationExit').click();await count(100);
 // Ordinary (non-station) queue follows current track on Next and reopening.
 await p.locator('#queue').evaluate(e=>e.scrollTop=e.scrollHeight);await p.locator('#next').click();await visible();await p.locator('#minimize').click();await p.locator('#queue').evaluate(e=>e.scrollTop=0);await p.locator('#openPlayer').click();await visible();
 await p.locator('#minimize').click();await start('A');await now('track-99.wav');await start('B');await now('track-100.wav');pending.get('A')();pending.get('B')();await count(1);await p.waitForFunction(()=>document.querySelector('#activeStation').textContent==='Радио: B');await now('track-100.wav');
 assert.deepEqual(errors,[]);console.log('PASS early audio, deferred Next, non-radio auto-follow, reopen, switching stations during stream');
}finally{await browser?.close();for(const send of pending.values())send();server.close()}})().catch(e=>{console.error(e);process.exitCode=1});
