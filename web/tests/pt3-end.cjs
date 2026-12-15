const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),http=require('node:http');
const {chromium,firefox}=require(process.env.PLAYWRIGHT_MODULE||'playwright');
const {tonePT3}=require('./chip-fixture.cjs');
const root=path.resolve(__dirname,'../dist');
function shortPT3(){
 const b=tonePT3();b[100]=5;
 for(let c=0;c<3;c++){const p=240+c*100;b.set([0xb1,1,0xd1,0xcf,0x50+24+c*7,...Array(9).fill(0xd0),0],p)}
 return b
}
const server=http.createServer((req,res)=>{
 res.setHeader('Content-Security-Policy',"default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; media-src 'self' blob:; img-src 'self' data:; worker-src 'self' blob:; frame-src 'self'; connect-src 'self'");
 const u=new URL(req.url,'http://localhost');
 if(u.pathname.startsWith('/api/')){res.setHeader('content-type','application/json');return res.end(JSON.stringify(u.pathname==='/api/me'?{role:'guest',name:''}:[]))}
 const file=path.join(root,u.pathname==='/'?'index.html':u.pathname);if(!fs.existsSync(file)){res.statusCode=404;return res.end()}
 res.setHeader('content-type',({'.js':'text/javascript','.css':'text/css','.wasm':'application/wasm','.html':'text/html'})[path.extname(file)]||'application/octet-stream');fs.createReadStream(file).pipe(res);
});
(async()=>{await new Promise(r=>server.listen(0,'127.0.0.1',r));let browser;
try{
 browser=process.env.BROWSER==='firefox'?await firefox.launch():await chromium.launch({args:['--no-sandbox','--autoplay-policy=no-user-gesture-required']});
 const p=await browser.newPage({viewport:{width:1280,height:800}}),errors=[];p.on('pageerror',e=>errors.push(String(e)));
 await p.goto('http://127.0.0.1:'+server.address().port);
 // Verify the actual browser worker (including TurboSound) without requiring
 // an audio output device. Firefox runs this in headless CI; Chromium also
 // exercises the full WebAudio playlist below.
 const asset=fs.readdirSync(path.join(root,'assets')).find(n=>/^pt3-worker-.*\.js$/.test(n));assert(asset);
 const a=shortPT3(),b=Buffer.from(a);b[100]=6;
 const tail=Buffer.alloc(16);tail.write('PT3!');tail.writeUInt16LE(a.length,4);tail.write('PT3!',6);tail.writeUInt16LE(b.length,10);tail.write('02TS',12);
 for(const [bytes,format,expected,chips] of [[a,3,44100,1],[Buffer.concat([a,b,tail]),13,52920,2]]){
  const result=await p.evaluate(async ({asset,bytes,format})=>{
   const worker=new Worker('/assets/'+asset,{type:'module'});
   try{return await new Promise((resolve,reject)=>{
    let frames=0,chips=0;
    const timeout=setTimeout(()=>reject(Error('worker end timeout')),10000);
    worker.onerror=e=>{clearTimeout(timeout);reject(Error(e.message))};
    worker.onmessage=({data})=>{
     if(data.type==='error'){clearTimeout(timeout);reject(Error(data.message));return}
     if(data.type==='ready'){chips=data.chips;worker.postMessage({type:'chunk'});return}
     if(data.type==='chunk'){
      frames+=data.samples.length/2;
      if(data.ended){clearTimeout(timeout);resolve({frames,chips});return}
      if(frames>441000){clearTimeout(timeout);reject(Error('decoder did not finish'));return}
      worker.postMessage({type:'chunk'})
     }
    };
    worker.postMessage({type:'init',file:Uint8Array.from(bytes).buffer,format,rate:44100,wasmUrl:new URL('/audio/pt3.wasm',location.href).href});
   })}finally{worker.terminate()}
  },{asset,bytes:Array.from(bytes),format});
  assert.deepEqual(result,{frames:expected,chips});
 }
 console.log('PASS PT3/TurboSound worker ends after first pass');
 if(process.env.BROWSER==='firefox'){assert.deepEqual(errors,[]);return}

 await p.locator('#openPlayer').click();
 await p.locator('#localFiles').setInputFiles([{name:'first.pt3',mimeType:'application/octet-stream',buffer:shortPT3()},{name:'second.pt3',mimeType:'application/octet-stream',buffer:shortPT3()}]);
 await p.locator('#repeat').selectOption('all');
 await p.evaluate(()=>{window.__pt3Statuses=[];new MutationObserver(()=>window.__pt3Statuses.push(document.querySelector('#status').textContent)).observe(document.querySelector('#status'),{childList:true,subtree:true,characterData:true})});
 await p.locator('#play').click();
 const status=p.locator('#status');
 try{await status.getByText('PT3: first.pt3',{exact:true}).waitFor({timeout:8000})}catch(e){console.error('START',await p.evaluate(()=>({statuses:window.__pt3Statuses,status:document.querySelector('#status').textContent,notice:document.querySelector('#playerNotice').textContent,queue:document.querySelector('#queue').textContent,time:document.querySelector('#time').textContent})),errors);throw e}
 await status.getByText('PT3: second.pt3',{exact:true}).waitFor({timeout:3500});
 await status.getByText('PT3: first.pt3',{exact:true}).waitFor({timeout:3500});
 await p.locator('#repeat').selectOption('off');
 await status.getByText('PT3: second.pt3',{exact:true}).waitFor({timeout:3500});
 await status.getByText('Остановлено',{exact:true}).waitFor({timeout:3500});
 await p.locator('#repeat').selectOption('one');
 await p.evaluate(()=>{window.__pt3Statuses.length=0});
 await p.locator('#play').click();
 await p.waitForFunction(()=>window.__pt3Statuses.filter(s=>s==='PT3: second.pt3').length>=2,{},{timeout:6500});
 assert(!(await p.evaluate(()=>window.__pt3Statuses)).includes('PT3: first.pt3'),'repeat-one must repeat only selected track');
 await p.locator('#stop').click();

 assert.deepEqual(errors,[]);
 console.log('PASS PT3 automatic advance, repeat-all wraps queue, repeat-off stops, repeat-one repeats only selected item');
}finally{if(browser)await browser.close();server.close()}})().catch(e=>{console.error(e);process.exitCode=1});
