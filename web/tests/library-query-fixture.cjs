// Mock the new selective endpoints for isolated UI tests. Production filters
// are covered separately by Go and real-server browser tests.
function selectiveLibrary(req,res,u,tracks,json){
 const norm=s=>String(s??'').trim().normalize('NFC').toLowerCase();
 const parent=t=>t.path.includes('/')?t.path.slice(0,t.path.lastIndexOf('/')):'';
 const body=fn=>{let b='';req.on('data',x=>b+=x);req.on('end',()=>{try{json(fn(JSON.parse(b)))}catch(e){res.statusCode=400;json({error:String(e)})}})};
 if(u.pathname==='/api/library/resolve'){body(ids=>{const set=new Set(ids.map(id=>id.split('~')[0]));return tracks.filter(t=>set.has(t.id))});return true}
 if(u.pathname==='/api/library/query'){body(q=>{const ids=q.ids?new Set(q.ids):null;return tracks.filter(t=>(!ids||ids.has(t.id))&&(q.source==='all'||!q.source||q.source===t.source)&&(q.format==='all'||!q.format||q.format===t.format)&&(q.recursive?!q.folder||parent(t)===q.folder||parent(t).startsWith(q.folder+'/'):parent(t)===q.folder)&&(q.groupKey==null||norm(t[q.groupField])===q.groupKey)&&(!norm(q.query)||norm([t.name,t.path,t.title,t.author,t.group,t.year,t.platform,t.chip].join(' ')).includes(norm(q.query))))});return true}
 if(u.pathname==='/api/library/tree'||u.pathname==='/api/rescan'&&u.searchParams.get('summary')==='1'){
  const nodes=new Map(),node=(path,name,parent)=>{if(!nodes.has(path))nodes.set(path,{path,name,parent,counts:{all:0},direct:{all:0}});return nodes.get(path)},root=node('','Корень','');
  for(const t of tracks){root.counts.all++;root.counts[t.source]=(root.counts[t.source]??0)+1;let p='',leaf=root;for(const name of t.path.split('/').slice(0,-1)){const next=p?p+'/'+name:name;leaf=node(next,name,p);leaf.counts.all++;leaf.counts[t.source]=(leaf.counts[t.source]??0)+1;p=next}leaf.direct.all++;leaf.direct[t.source]=(leaf.direct[t.source]??0)+1}
  json({root,folders:[...nodes.values()].filter(n=>n.path),formats:[...new Set(tracks.map(t=>t.format))].sort()});return true
 }
 if(u.pathname==='/api/library/groups'){
  const f=u.searchParams.get('field'),groups=new Map();for(const t of tracks){const key=norm(t[f]);if(!groups.has(key))groups.set(key,{key,label:key?(f==='format'?t[f].toUpperCase():t[f].trim()):'Не указано',count:0});groups.get(key).count++}json([...groups.values()]);return true
 }
 if(u.pathname==='/api/admin/library/paths'){body(paths=>tracks.filter(t=>paths.some(p=>p.source===t.source&&(p.directory?p.path==='.'||t.path.startsWith(p.path+'/'):t.path===p.path))));return true}
 if(u.pathname==='/api/admin/stations/counts'){json({});return true}
 if(u.pathname==='/api/admin/stations/preview'){body(s=>{const ts=tracks.filter(t=>!s.formats.length||s.formats.includes(t.format));return u.searchParams.get('tracks')==='1'?ts:{count:ts.length}});return true}
 if(u.pathname==='/api/admin/stations/groups'){const f=u.searchParams.get('field'),g=new Map();for(const t of tracks){const v=t[f]??(f==='platform'&&t.mode==='ay'?'ZX Spectrum':f==='family'?'chiptune':f==='chip'&&t.mode==='ay'?'AY/YM':'');if(v)g.set(v,(g.get(v)??0)+1)}json([...g].map(([value,count])=>({value,count})));return true}
 if(u.pathname==='/api/library/personal-radio'){body(p=>tracks.filter(t=>!p.dislikes.includes(t.id)).slice(0,50));return true}
 return false
}
module.exports={selectiveLibrary};
