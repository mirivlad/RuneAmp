const {selectiveLibrary}=require('./library-query-fixture.cjs');
const {chromium}=require(process.env.PLAYWRIGHT_MODULE||'playwright');
const assert=require('node:assert/strict'),http=require('node:http'),fs=require('node:fs'),path=require('node:path');
const root=path.resolve(__dirname,'../dist');
const count=61,tracks=Array.from({length:count},(_,i)=>({id:i.toString(16).padStart(32,'0'),name:'tone-'+String(i).padStart(2,'0')+'.wav',path:'tone-'+i+'.wav',source:'music',format:'wav',mode:'native',size:320044}));
const station={id:'station',name:'Full station',description:'',public:true,formats:['wav'],query:'',folder:'',author:'',platform:'',chip:'',group:'',year:'',profile:'random'};
const large=Array.from({length:61157},(_,i)=>({id:i.toString(16).padStart(32,'0'),name:'tone-'+i+'.sid',path:'C64/tone-'+i+'.sid',source:'music',format:'sid',mode:'sid',size:200,songs:1,defaultSong:1,song:1}));
const wav=Buffer.alloc(320044);wav.write('RIFF');wav.writeUInt32LE(wav.length-8,4);wav.write('WAVEfmt ',8);wav.writeUInt32LE(16,16);wav.writeUInt16LE(1,20);wav.writeUInt16LE(1,22);wav.writeUInt32LE(8000,24);wav.writeUInt32LE(16000,28);wav.writeUInt16LE(2,32);wav.writeUInt16LE(16,34);wav.write('data',36);wav.writeUInt32LE(wav.length-44,40);for(let i=44;i<wav.length;i+=2)wav.writeInt16LE(Math.round(1000*Math.sin(i/20)),i);
let useLarge=false,largeDelivered=false,mediaBeforeQueue=false;
const server=http.createServer((req,res)=>{
 const u=new URL(req.url,'http://localhost'),json=x=>{res.setHeader('content-type','application/json');res.end(JSON.stringify(x))};
 if(selectiveLibrary(req,res,u,useLarge?large:tracks,json))return;
 if(u.pathname==='/api/library'){res.statusCode=500;return json({error:'Full catalog must not be requested by radio'})}
 if(u.pathname==='/api/stations/station/tracks')return json(useLarge?large:tracks);
 if(u.pathname==='/api/stations/station/start'){
  req.resume();req.on('end',()=>{const pool=useLarge?large:tracks;res.setHeader('content-type','application/x-ndjson');res.write(JSON.stringify({first:pool[pool.length-1],count:pool.length,profile:'random'})+'\n');setTimeout(()=>{if(!res.destroyed){if(useLarge)largeDelivered=true;res.end(JSON.stringify(pool)+'\n')}},useLarge?2000:50)});return
 }
 if(u.pathname==='/api/me')return json({role:'guest',name:''});
 if(u.pathname==='/api/stations')return json([{...station,formats:useLarge?['sid']:['wav']}]);
 if(u.pathname==='/api/formats')return json([{format:'sid',mode:'sid',family:'chiptune',platform:'Commodore 64'},{format:'wav',mode:'native',family:'audio'}]);
 if(u.pathname.startsWith('/api/media/')){if(useLarge&&!largeDelivered)mediaBeforeQueue=true;const b=useLarge?require('./sid-fixture.cjs').toneSID(1,1):wav;res.setHeader('content-type',useLarge?'application/octet-stream':'audio/wav');return res.end(b)}
 if(u.pathname.startsWith('/api/'))return json([]);
 const file=path.join(root,['/','/radio'].includes(u.pathname)?'index.html':u.pathname);if(!fs.existsSync(file)){res.statusCode=404;return res.end()}
 res.setHeader('content-type',({'.js':'text/javascript','.css':'text/css','.html':'text/html','.wasm':'application/wasm'})[path.extname(file)]||'application/octet-stream');fs.createReadStream(file).pipe(res);
});
(async()=>{await new Promise(r=>server.listen(0,'127.0.0.1',r));let browser;
try{
 browser=await chromium.launch({args:['--no-sandbox','--autoplay-policy=no-user-gesture-required']});const p=await browser.newPage({viewport:{width:1280,height:800}}),errors=[];p.on('pageerror',e=>errors.push(String(e)));
 const url='http://127.0.0.1:'+server.address().port;
 const waitCount=async(p,n)=>p.waitForFunction(n=>document.querySelector('#queuecount').textContent===n+' треков',n);
 await p.goto(url+'/radio');await p.locator('#customStations button').click();await waitCount(p,count);
 await p.locator('#openPlayer').click();
 await p.waitForFunction(()=>document.querySelector('#status').textContent==='Воспроизведение');
 // Freeze natural playback and use real player controls and ended events.
 await p.evaluate(()=>document.querySelector('#audio').pause());
 const selected=()=>p.locator('#now').textContent();
 const first=await selected();
 const change=async(id,value)=>p.locator(id).evaluate((e,v)=>{if(e.type==='checkbox')e.checked=v;else e.value=v;e.dispatchEvent(new Event('change'))},value);
 await change('#shuffle',false);await change('#repeat','off');
 assert(await p.locator('#activeStationBar').isVisible());
 const played=new Set([first]);
 for(let i=1;i<count;i++){
  const prev=await selected();
  if(i===20){await change('#shuffle',true);await change('#shuffleProfile','discovery')}
  if(i===40)await change('#shuffle',false);
  await p.locator('#next').click();try{await p.waitForFunction(prev=>document.querySelector('#now').textContent!==prev,prev,{timeout:5000})}catch(e){console.error('step',i,prev,await p.locator('#status').textContent(),await p.locator('#stationCycleCount').textContent(),errors);throw e}
  await p.waitForFunction(()=>document.querySelector('#status').textContent==='Воспроизведение');await p.evaluate(()=>document.querySelector('#audio').pause());
  const name=await selected();assert(!played.has(name),'repeated before full cycle: '+name);played.add(name);
  assert(await p.locator('#activeStationBar').isVisible());await waitCount(p,count);
 }
 assert.equal(played.size,count);
 await p.evaluate(()=>document.querySelector('#audio').dispatchEvent(new Event('ended')));
 await p.waitForFunction(()=>document.querySelector('#status').textContent==='Остановлено');
 const last=await selected();
 await p.waitForFunction(()=>{const s=JSON.parse(localStorage.getItem('runeamp-queue-v1'));return s?.station?.full&&s.station?.repeat==='off'&&s.ids.length===1&&s.station.visited.length===Math.ceil(61*16/3)*4});
 const saved=await p.evaluate(()=>JSON.parse(localStorage.getItem('runeamp-queue-v1')));assert.equal(saved.station.visited.length,Math.ceil(count*16/3)*4);
 await p.reload();await waitCount(p,count);await p.waitForFunction(()=>document.querySelector('#activeStation').textContent==='Радио: Full station');assert.equal(await selected(),last);
 await p.locator('#openPlayer').click();assert.equal(await p.locator('#repeat').inputValue(),'off');assert.equal(await p.locator('#shuffle').isChecked(),false);assert.equal(await p.locator('#shuffleProfile').inputValue(),'discovery');
 await change('#repeat','all');await p.locator('#next').click();await p.waitForFunction(last=>document.querySelector('#now').textContent!==last,last);await p.waitForFunction(()=>document.querySelector('#status').textContent==='Воспроизведение');await p.evaluate(()=>document.querySelector('#audio').pause());
 const repeated=await selected();await change('#repeat','one');await p.evaluate(()=>document.querySelector('#audio').dispatchEvent(new Event('ended')));await p.waitForFunction(()=>document.querySelector('#status').textContent==='Воспроизведение');assert.equal(await selected(),repeated);
 assert(await p.locator('#playerStationExit').isVisible());const beforeExit=await selected();await p.locator('#playerStationExit').click();assert.equal(await selected(),beforeExit);assert(await p.locator('#playerStationExit').isHidden());assert(await p.locator('#activeStationBar').isHidden());await waitCount(p,count);
 assert.deepEqual(errors,[]);await p.close();
 // Large queue without rendering thousands of DOM rows or serializing the catalog.
 useLarge=true;const q=await browser.newPage();q.on('pageerror',e=>errors.push(String(e)));await q.goto(url+'/radio');await q.locator('#customStations button').click();await q.waitForFunction(()=>document.querySelector('#now').textContent==='tone-61156.sid');await waitCount(q,large.length);assert(mediaBeforeQueue,'media must be requested before full queue arrives');
 await q.locator('#openPlayer').click();await q.waitForFunction(()=>!!document.querySelector('#queue .track.current'));assert((await q.locator('#queue .track').count())<100);
 await q.waitForFunction(()=>{const s=JSON.parse(localStorage.getItem('runeamp-queue-v1'));return s?.station?.full&&s.ids.length===1});
 await q.reload();await waitCount(q,large.length);await q.waitForFunction(()=>document.querySelector('#activeStation').textContent==='Радио: Full station');assert.deepEqual(errors,[]);
 console.log('PASS 61-track complete mixed-mode cycle, repeat off/all/one, reload, exit, 61157-track virtual SID queue');
}finally{await browser?.close();server.close()}})().catch(e=>{console.error(e);process.exitCode=1});
