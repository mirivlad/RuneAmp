import {readStationStream} from './station-stream.ts';
import {chipVoiceLabel,sidMuted,type ChipSnapshot} from './chip-inspector.ts';
import {auditSelection,auditTrack} from './library-audit.ts';
import {sidHeader,maxSIDSize} from './sid-format.ts';
import {TrackerMusic,trackerFormats,maxTrackerSize} from './tracker.ts';
import {stationPool,StationCycle,encodeStationSeen,readStationSession,stationCandidates,stationCandidatesFromCounts,stationVisible,setFormatCatalog,supportedFormats,supportedFamilies,familyNames,type FormatInfo,type StationGroup,type StationSession,type Station} from './smart-stations.ts';
import {collectGroups,groupKey,groupFields,type GroupField} from './library-groups.ts';
import {resumeAudio} from './audio-resume.ts';
import './style.css';
import {chooseShuffleSlot,normalizeShuffleProfile,type ShuffleProfile} from './smart-shuffle.ts';
import {VirtualRows} from './virtual-rows.ts';
import {filterLibrary,ancestors} from './library-view.ts';
import {MultiSelection} from './multi-selection.ts';
import {playlistURL,playlistKey,playlistCover} from './playlist-view.ts';
import './skins.css';
import './service.css';
import './service-theme.css';
import {loadServiceTheme,renderServiceTheme,type ServiceTheme} from './service-theme.ts';
import {installServiceIcons} from './service-icons.ts';
import {AudioEffects,flat,sanitizeEQ,frequencies} from './equalizer.ts';
import {Visualizer,modes} from './visualizer.ts';
import {decodeSkin,disposeSkin,drawSkin,drawPlaylistFrame,hasPlaylistFrame,readableColor,hasEQFrame,drawEQ,eqSliderX,savedSkins,storeSkin} from './wsz.ts';
import {chipSide,defaultChipSettings,normalizeChipSettings} from './chip-control.ts';
import {PT3Music} from './pt3.ts';
import {formatOf,maxAYSize} from './ay-format.ts';
type Track={licenseCredit?:string,license?:string,publicAllowed?:boolean,listenerAllowed?:boolean,id:string,name:string,path:string,source:string,format:string,size:number,mode:string,author?:string,title?:string,group?:string,year?:string,platform?:string,chip?:string,songs?:number,defaultSong?:number,song?:number,sidSeconds?:number,metadataOrigins?:Record<string,{id:number,url:string,updated:number,method:string}>,file?:File};
// Resolve virtual subsong IDs from the physical library, without duplicating files.
function songTrack(t:Track,n:number):Track{
 const base=t.id.split('~')[0],name=t.name.replace(/ · \d+\/\d+$/,'');
 return {...t,id:n===(t.defaultSong??1)?base:base+'~'+n,name:n===(t.defaultSong??1)?name:name+' · '+n+'/'+t.songs,song:n};
}
function resolveSongTrack(byId:Map<string,Track>,id:string):Track|undefined{
 const exact=byId.get(id);if(exact)return exact;
 const m=/^([a-f0-9]{32})~([1-9]\d{0,2})$/.exec(id);if(!m)return;
 const t=byId.get(m[1]),n=Number(m[2]);if(!t||n>(t.songs??0))return;
 return {...songTrack(t,n),id};
}

type Playlist={name:string,ids:string[],scope?:"public"|"personal"};
type Identity={name:string,role:"guest"|"listener"|"admin"};
let activeSmart:{station:Station;cycle:StationCycle;refreshed:number;preview:boolean}|undefined,stationPending=false;
type FastLoad={controller:AbortController;state?:NonNullable<typeof activeSmart>;total:number;next?:{skip:boolean};prev?:boolean;exit?:boolean};
let fastLoad:FastLoad|undefined;
let publicStations:Station[]=[],stationsReady=false,stationsError='',stationsRequest:Promise<void>|undefined,stationAdminEpoch=0,stationEditing='',stationAdminBusy=false;
let stationCatalogReady=false,adminStations:Station[]=[],stationEditingOrder=0;
let generatedStations:ReturnType<typeof stationCandidates>=[];
let stationRestore:StationSession|undefined,stationRestoreBusy=false,stationOffset:{id:string;seconds:number}|undefined;
let identity:Identity={name:"",role:"guest"};
let identityReady=false,authBusy=false,identityCheck=false,authEpoch=0;
let sharedAutoplayPending=false;
const sharedToken=/^\/s\/([A-Za-z0-9_-]{24})\/?$/.exec(location.pathname)?.[1];
const el=<T extends HTMLElement=HTMLElement>(id:string)=>document.getElementById(id) as T;
const btn=(id:string)=>el<HTMLButtonElement>(id);
const input=(id:string)=>el<HTMLInputElement>(id);
const select=(id:string)=>el<HTMLSelectElement>(id);
const audio=el<HTMLAudioElement>('audio');
let fullLibraryReady=false,fullLibraryRequest:Promise<void>|undefined,viewTracks:Track[]=[],viewEpoch=0,treeReady=false,treeRequest:Promise<void>|undefined;
let library:Track[]=[],queue:Track[]=[],saved:Playlist[]=[],current=-1,selected=-1,bag:number[]=[],history:number[]=[],generation=0,failed=new Set<number>();
let ay:PT3Music|TrackerMusic|undefined,ayContext:AudioContext|undefined,nativeContext:AudioContext|undefined,nativeAnalyser:AnalyserNode|undefined,nativeEffects:AudioEffects|undefined,objectURL='',fallback=false,active=false,paused=false;
let chipSettings=defaultChipSettings(),sidMuteSettings=sidMuted([]);
let autoFollow=true,volume=.65,shuffle=false,repeat='all',eq=flat(),shuffleProfile:ShuffleProfile='random';
function message(s:string){el('message').textContent=s;if(!s.startsWith('В библиотеке:')&&!s.startsWith('Показаны первые'))el('playerNotice').textContent=s}
function status(s:string){el('status').textContent=s}
const fmt=(s:number)=>Number.isFinite(s)?Math.floor(s/60).toString().padStart(2,'0')+':'+Math.floor(s%60).toString().padStart(2,'0'):'--:--';
async function api<T>(path:string,method='GET',body?:BodyInit,signal?:AbortSignal){const headers:Record<string,string>={};if(method!=='GET')headers['X-RuneAmp-Request']='1';if(typeof body==='string')headers['Content-Type']='application/json';const r=await fetch('/api/'+path,{method,body,headers,signal});if(!r.ok){if((r.status===401||r.status===403)&&identity.role!=='guest'&&!authBusy&&path!=='me')void initIdentity();const x=await r.json().catch(()=>({error:'HTTP '+r.status}));throw Error(x.error??'HTTP '+r.status)}return await r.json() as T}
function pref(){if(sharedToken)return;try{localStorage.setItem('runeamp-pref',JSON.stringify({volume,shuffle,repeat,eq,shuffleProfile,chipSettings,sidMuteSettings,autoFollow}))}catch{}}
function settings(){try{const p=JSON.parse(localStorage.getItem('runeamp-pref')??'{}');if(Number.isFinite(p.volume))volume=Math.max(0,Math.min(1,p.volume));eq=sanitizeEQ(p.eq);chipSettings=normalizeChipSettings(p.chipSettings);sidMuteSettings=sidMuted(p.sidMuteSettings);autoFollow=p.autoFollow!==false;shuffle=!!p.shuffle;shuffleProfile=normalizeShuffleProfile(p.shuffleProfile);if(['off','all','one'].includes(p.repeat))repeat=p.repeat}catch{}input('volume').value=String(volume*100);input('autoFollow').checked=autoFollow;input('shuffle').checked=shuffle;select('repeat').value=repeat;select('shuffleProfile').value=shuffleProfile}
function changeVolume(){if(nativeEffects)nativeEffects.update(eq,volume);else audio.volume=volume;ay?.setEffects(eq)}
async function activate(){if(!nativeContext){nativeContext=new AudioContext();const source=nativeContext.createMediaElementSource(audio);nativeEffects=new AudioEffects(nativeContext);nativeAnalyser=nativeEffects.analyser;source.connect(nativeEffects.input);audio.volume=1;nativeEffects.update(eq,volume,true)}await resumeAudio(nativeContext)}
let stationSeekAbort:AbortController|undefined;
function stationSeekSignal(){stationSeekAbort?.abort();stationSeekAbort=new AbortController();return stationSeekAbort.signal}
function stopPlayback(keepChip=false){stationSeekAbort?.abort();recordListening(false);generation++;ay?.dispose();ay=undefined;if(!keepChip)chipWanted=false;syncChipPanel();audio.pause();audio.removeAttribute('src');audio.load();if(objectURL){URL.revokeObjectURL(objectURL);objectURL=''}active=false;paused=false;fallback=false;status('Остановлено')}
function updateNow(){const t=queue[current];paintStationProgress();syncSubsong(t);el('now').textContent=t?.name??'Выберите композицию';el('format').textContent=t?(t.format==='ts'?'TurboSound · 6ch':t.format.toUpperCase())+' / '+(t.mode==='ay'?'AY/YM':t.mode==='module'?'TRACKER':t.mode==='gme'?'CHIP':t.mode==='sid'?'C64 SID':'AUDIO'):'READY';el('queuecount').textContent=queue.length+' треков';btn('playerInfo').disabled=btn('miniInfo').disabled=!t;btn('playerShare').disabled=btn('miniShare').disabled=!t||!!t.file||t.source==='local';btn('stop').disabled=!active;btn('play').disabled=!queue.length||!!stationRestore;btn('prev').disabled=!queue.length||!!stationRestore;btn('next').disabled=!queue.length||!!stationRestore;el('miniNow').textContent=t?.name??'Музыка не выбрана';updateLike();updateMini()}
async function playAt(i:number,remember=true){if(i<0||i>=queue.length)return;if(stationRestore)return;if(stationPending)stationPending=false;const old=current,tgt=queue[i];const offset=stationOffset?.id===tgt.id?stationOffset.seconds:0;stationOffset=undefined;stopPlayback(tgt.mode==='ay'||tgt.mode==='sid');if(remember&&old>=0&&old!==i)history.push(old);current=i;selected=i;activeSmart?.cycle.mark(i);listeningStarted=true;const bagIndex=bag.indexOf(i);if(bagIndex>=0){bag[bagIndex]=bag[bag.length-1];bag.pop()}const g=generation,t=queue[i];active=true;noteRecent(t);status('Загрузка…');renderQueue();followCurrent();updateNow();try{
 if(t.mode==='ay'||t.mode==='sid'||(t.mode==='module'&&t.size<=maxTrackerSize)){
 ayContext??=new AudioContext();try{await resumeAudio(ayContext)}catch(e){if(g===generation){stopPlayback();message(String(e instanceof Error?e.message:e));status(sharedToken?'Нажмите Play для воспроизведения':'Звук недоступен');updateNow()}return}
 if(g!==generation)return;
 const f=t.file??await fetch('/api/media/'+t.id).then(async r=>{if(!r.ok)throw Error('Файл недоступен');const length=Number(r.headers.get('Content-Length'));if((t.mode==='module'&&length>maxTrackerSize)||(t.mode==='sid'&&length>maxSIDSize))throw Error('Модуль слишком большой');return new File([await r.blob()],t.name)});
 if(g!==generation)return;
 if(!f)throw Error('Файл недоступен');
 const complete=()=>{if(g===generation){recordListening(true);failed.clear();advance(true)}};
 const notice=(s:string)=>{if(g===generation&&!paused)status(s)};
 const fail=(reason:string)=>{if(g===generation)onFailure((t.mode==='module'?'libopenmpt':t.mode==='sid'?'SID':'AY')+': '+reason)};
 if(t.mode==='module'||t.mode==='sid'){const player=new TrackerMusic(ayContext,notice,complete,fail,t.mode==='sid'?{song:t.song??t.defaultSong??1,limit:t.sidSeconds}:undefined);ay=player;player.setEffects(eq);if(t.mode==='sid')player.setSIDMuted(sidMuteSettings);await player.load(f,offset)}
 else{const player=new PT3Music(ayContext,notice,complete,fail);ay=player;player.setEffects(eq);player.setChipSettings(chipSettings);await player.load(f)}
 if(g===generation&&paused)ay?.setPaused(true)
 }
 else{if(t.mode==='module')fallback=true;try{await activate()}catch(e){if(g===generation){stopPlayback();message(String(e instanceof Error?e.message:e));status(sharedToken?'Нажмите Play для воспроизведения':'Звук недоступен');updateNow()}return}if(g!==generation)return;const url=t.file?(objectURL=URL.createObjectURL(t.file)):'/api/'+(t.mode==='native'?'media/':'stream/')+t.id;audio.src=url;if(offset>0&&t.mode==='native'){stationOffset={id:t.id,seconds:offset};audio.addEventListener('loadedmetadata',()=>{if(g===generation&&active&&queue[current]?.id===t.id&&!fallback){try{if(Number.isFinite(audio.duration)&&offset<audio.duration-.1)audio.currentTime=offset}catch{}stationOffset=undefined}},{once:true,signal:stationSeekSignal()})}if(!paused)await audio.play();if(g===generation)status(paused?'Пауза':'Воспроизведение')}
 }catch(e){if(g===generation&&!paused){if(sharedToken&&e instanceof DOMException&&e.name==='NotAllowedError'){stopPlayback();status('Нажмите Play для воспроизведения');updateNow()}else onFailure(String(e instanceof Error?e.message:e))}}}
function onFailure(s:string){
 if(!active)return;const t=queue[current];
 if(t&&!t.file&&['native','module'].includes(t.mode)&&!fallback){
  fallback=true;stationOffset=undefined;ay?.dispose();ay=undefined;const g=generation;
  void (async()=>{try{await activate();if(g!==generation||!active)return;audio.src='/api/stream/'+t.id;if(!paused)await audio.play();if(g===generation)status(paused?'Пауза':'Декодирование на сервере')}catch{if(g===generation&&active)skipBad(s)}})();return
 }
 skipBad(s)
}
function skipBad(s:string){message((queue[current]?.name??'')+': '+s);failed.add(current);if(fastLoad?.state&&fastLoad.state===activeSmart){advance(true,true);return}if(failed.size>=queue.length){stopPlayback();updateNow();return}advance(true,true)}
function advance(auto=false,skip=false){if(!queue.length||stationPending||stationRestore)return;if(auto&&!skip&&repeat==='one'){playAt(current,false);return}if(fastLoad?.state&&fastLoad.state===activeSmart){fastLoad.next={skip};fastLoad.prev=false;if(auto)status('Загрузка очереди…');return}if(activeSmart){void advanceStation(skip);return}let i=current;
 for(let j=0;j<queue.length;j++){if(shuffle){if(!bag.length){if(auto&&repeat==='off'&&history.length>=queue.length-1){stopPlayback();updateNow();return}bag=queue.map((_,k)=>k).filter(k=>k!==current)}if(!bag.length)i=0;else{const k=chooseShuffleSlot(bag,queue,current,taste,shuffleProfile);i=bag[k];bag[k]=bag[bag.length-1];bag.pop()}}else{i++;if(i>=queue.length){if(auto&&repeat==='off'&&!skip){stopPlayback();updateNow();return}i=0}}if(!failed.has(i)){void playAt(i);return}}stopPlayback();updateNow()}
function add(ts:Track[]){if(!ts.length)return;radioRequest++;leaveStation();queueChanged=true;const known=new Set(queue.map(t=>t.id));for(const t of ts)if(!known.has(t.id)){queue.push(t);known.add(t.id)}bag=[];history=[];failed.clear();if(selected<0)selected=0;renderQueue();updateNow()}
const librarySelection=new MultiSelection(),selectedTrackIDs=librarySelection.ids;
let libraryView:'all'|'likes'|'recent'='all';
let folderPath='',folderPage=0;
type FolderNode={path:string,name:string,parent:string,counts:Record<string,number>,direct:Record<string,number>};
let folderIndex=new Map<string,FolderNode>();
let rootFolder:FolderNode={path:'',name:'Корень',parent:'',counts:{all:0},direct:{all:0}};
let folderChildren=new Map<string,FolderNode[]>();const expandedFolders=new Set<string>(),folderLimits=new Map<string,number>();
function sourceCount(n:FolderNode){return n.counts[select('source').value]??0}
type FolderSummary={root:FolderNode;folders:FolderNode[];formats:string[]};
function installFolderTree(data:FolderSummary){
 rootFolder=data.root;folderIndex=new Map(data.folders.map(n=>[n.path,n]));folderChildren=new Map();
 for(const n of data.folders){const children=folderChildren.get(n.parent)??[];children.push(n);folderChildren.set(n.parent,children)}
 for(const children of folderChildren.values())children.sort((a,b)=>a.name.localeCompare(b.name,undefined,{numeric:true,sensitivity:'base'}));
 const fmt=select('libraryFormat'),old=fmt.value;fmt.replaceChildren(new Option('Все форматы','all'),...data.formats.map(f=>new Option(f==='ts'?'TurboSound':f.toUpperCase(),f)));if(Array.from(fmt.options).some(o=>o.value===old))fmt.value=old;
 treeReady=true;validFolder()
}
async function ensureTree(){
 if(treeReady)return;if(treeRequest)return treeRequest;
 const owner=identity;const req=api<FolderSummary>('library/tree').then(data=>{if(owner===identity)installFolderTree(data)}).finally(()=>{if(treeRequest===req)treeRequest=undefined});treeRequest=req;return req
}
function validFolder(){while(folderPath&&(!folderIndex.has(folderPath)||!sourceCount(folderIndex.get(folderPath)!)))folderPath=folderPath.includes('/')?folderPath.slice(0,folderPath.lastIndexOf('/')):''}
function revealFolder(path:string,expanded:Set<string>,limits:Map<string,number>,count:(n:FolderNode)=>number){
 for(const p of ancestors(path)){
  expanded.add(p);
  const n=folderIndex.get(p);if(!n)continue;
  const i=(folderChildren.get(n.parent)??[]).filter(count).findIndex(x=>x.path===p);
  if(i>=0&&i>=(limits.get(n.parent)??48))limits.set(n.parent,Math.ceil((i+1)/48)*48);
 }
}
function browseLibraryFolder(path:string){
 folderPath=path;input('libraryGlobal').checked=false;input('search').value='';select('libraryFormat').value='all';
 revealFolder(path,expandedFolders,folderLimits,sourceCount);folderPage=0;input('folderSearch').value='';renderLibrary()
}
type TreeView={grid:string;search:string;pages:string;pageInfo:string;prev:string;next:string;current:string;global:boolean;expanded:Set<string>;limits:Map<string,number>;page:number;setPage:(n:number)=>void;count:(n:FolderNode)=>number;direct:(n:FolderNode)=>number;browse:(path:string)=>void;render:()=>void;folderActions?:(path:string)=>void;folderDrag?:(path:string)=>void};
function renderFolderTree(v:TreeView){
 const q=input(v.search).value.trim().toLocaleLowerCase(),grid=el(v.grid),scroll=grid.scrollTop;grid.replaceChildren();
 const counter=(n:FolderNode)=>{const count=document.createElement('small'),direct=v.direct(n),total=v.count(n),nested=total-direct;count.textContent=direct+' | '+nested;count.title=direct+' файлов в папке · '+nested+' во вложенных · '+total+' всего';count.setAttribute('aria-label',count.title);return count};
 const make=(n:FolderNode,depth:number,search=false)=>{
  const line=document.createElement('div');line.className='folder-tree-line';line.style.setProperty('--depth',String(Math.min(depth,12)));
  const children=(folderChildren.get(n.path)??[]).filter(v.count);
  if(!search&&children.length){const toggle=action(v.expanded.has(n.path)?'⌄':'›',()=>{if(v.expanded.has(n.path))v.expanded.delete(n.path);else v.expanded.add(n.path);v.render()});toggle.className='folder-toggle';toggle.setAttribute('aria-expanded',String(v.expanded.has(n.path)));toggle.setAttribute('aria-label','Подпапки '+n.name);line.append(toggle)}else{const space=document.createElement('span');space.className='folder-toggle-space';line.append(space)}
  const b=action('',()=>v.browse(n.path));b.className='library-folder';b.title=n.path;if(n.path===v.current&&!v.global)b.setAttribute('aria-current','page');
  const icon=document.createElement('span');icon.className='folder-glyph';icon.setAttribute('aria-hidden','true');const label=document.createElement('span');label.className='folder-label';label.textContent=search?n.path:n.name;b.append(icon,label,counter(n));if(v.folderDrag){b.draggable=true;b.ondragstart=e=>{v.folderDrag!(n.path);e.dataTransfer?.setData('text/plain','RuneAmp folder');if(e.dataTransfer)e.dataTransfer.effectAllowed='copy'};b.ondragend=()=>{editorDrag=undefined}}line.append(b);if(v.folderActions){b.oncontextmenu=e=>{e.preventDefault();v.folderActions!(n.path)};const more=action('⋯',()=>v.folderActions!(n.path));more.className='folder-context';more.title='Действия с папкой '+n.name;line.append(more)}grid.append(line);
 };
 const root=action('',()=>v.browse(''));root.className='folder-root library-folder';const rootLabel=document.createElement('span');rootLabel.className='folder-label';rootLabel.textContent='Корень';root.append(rootLabel,counter(rootFolder));if(!v.current&&!v.global)root.setAttribute('aria-current','page');if(v.folderActions){root.oncontextmenu=e=>{e.preventDefault();v.folderActions!('')};const line=document.createElement('div');line.className='folder-tree-line';line.append(root);const more=action('⋯',()=>v.folderActions!(''));more.className='folder-context';more.title='Действия с папкой Корень';line.append(more);grid.append(line)}else grid.append(root);
 if(q){const nodes=[...folderIndex.values()].filter(n=>v.count(n)>0&&n.path.toLocaleLowerCase().includes(q)).sort((a,b)=>a.path.localeCompare(b.path,undefined,{numeric:true,sensitivity:'base'}));const pages=Math.max(1,Math.ceil(nodes.length/24)),page=Math.max(0,Math.min(pages-1,v.page));v.setPage(page);for(const n of nodes.slice(page*24,(page+1)*24))make(n,0,true);if(!nodes.length)grid.append('Папки не найдены');el(v.pages).hidden=pages===1;el(v.pageInfo).textContent=(page+1)+' / '+pages;btn(v.prev).disabled=page===0;btn(v.next).disabled=page>=pages-1;grid.scrollTop=scroll;return}
 el(v.pages).hidden=true;
 const appendChildren=(parent:string,depth:number)=>{const nodes=(folderChildren.get(parent)??[]).filter(v.count),limit=v.limits.get(parent)??48;for(const n of nodes.slice(0,limit)){make(n,depth);if(v.expanded.has(n.path))appendChildren(n.path,depth+1)}if(nodes.length>limit){const more=action('Ещё '+(nodes.length-limit)+'…',()=>{v.limits.set(parent,limit+48);v.render()});more.className='folder-more';more.style.setProperty('--depth',String(Math.min(depth,12)));grid.append(more)}};
 appendChildren('',0);if(!folderIndex.size)grid.append('Нет каталогов');grid.scrollTop=scroll;
}
function renderPath(id:string,path:string,global:boolean,browse:(path:string)=>void){
 const crumbs=el(id),root=action('Корень',()=>browse(''));crumbs.replaceChildren(root);
 if(!path&&!global)root.setAttribute('aria-current','page');
 for(const dest of ancestors(path)){const b=action(dest.split('/').at(-1)!,()=>browse(dest));b.title=dest;if(dest===path&&!global)b.setAttribute('aria-current','page');crumbs.append(' / ',b)}
}
function favoriteMany(ts:Track[]){
 const liked=new Set(taste.likes),fresh=ts.filter(t=>!t.file&&!liked.has(t.id));
 if(fresh.length+taste.likes.length>1000){message('Избранное ограничено 1000 треками. Выберите меньше композиций.');return}
 for(const t of fresh){taste.likes.unshift(t.id);const negative=taste.dislikes.includes(t.id);taste.dislikes=taste.dislikes.filter(id=>id!==t.id);for(const k of tasteKeys(t))taste.weights[k]=Math.max(-10,Math.min(10,(taste.weights[k]??0)+(negative?7:3)))}
 writeTaste();updateLike();if(libraryView==='likes')renderLibrary();message('Добавлено в избранное: '+fresh.length)
}
function libraryTrackActions(t:Track){
 const items:ServiceAction[]=[{label:'Слушать',run:()=>startRadio([t],false)},{label:'В очередь',run:()=>add([t])},{label:'Поделиться',run:()=>openShare({kind:'track',target:t.id,title:t.name,track:t})}];
 if(identity.role!=='guest')items.push({label:'В плейлист',run:()=>void openAppend([t.id])});
 if(!taste.likes.includes(t.id))items.push({label:'В избранное',run:()=>rate(t,true)});
 if(identity.role==='admin')items.push({label:'Редактировать метаданные',run:()=>openMetadata([t.id])},{label:'Доступ к музыке',run:()=>void openRights([t])});
 if(!t.file&&t.source!=='local')items.push({label:'Сведения о композиции',run:()=>showRightsInfo(t)},{label:'Сообщить о нарушении авторских прав',run:()=>openRightsReport(t.id,t)});
 showServiceActions(t.name,items);
}
async function libraryFolderActions(path:string){
 try{const tracks=filterLibrary(await api<Track[]>('library/query','POST',JSON.stringify({query:'',source:select('source').value,folder:path,recursive:true,format:'all'})),{query:'',source:select('source').value,folder:path,recursive:true,format:'all',sort:'name'}),ids=tracks.map(t=>t.id);
 const items:ServiceAction[]=[{label:'Слушать папку и подпапки · '+tracks.length,run:()=>startRadio(tracks,false)},{label:'В очередь (с подпапками)',run:()=>add(tracks)},{label:'В избранное (с подпапками)',run:()=>favoriteMany(tracks)}];
 if(identity.role!=='guest')items.push({label:'В плейлист (с подпапками)',run:()=>void openAppend(ids)},{label:'Создать плейлист из папки',run:()=>void openAppend(ids,path.split('/').at(-1)||'Библиотека')});
 const direct=tracks.filter(t=>(t.path.includes('/')?t.path.slice(0,t.path.lastIndexOf('/')):'')===path);
 if(direct.length!==tracks.length&&direct.length){items.push({label:'Слушать (только папка)',run:()=>startRadio(direct,false)},{label:'В очередь (только папка)',run:()=>add(direct)});if(identity.role!=='guest')items.push({label:'В плейлист (только папка)',run:()=>void openAppend(direct.map(t=>t.id))})}
 showServiceActions(path||'Корень',items);
 }catch(e){message(String(e))}
}
function renderFolderNav(){
 validFolder();const global=input('libraryGlobal').checked;
 renderPath('folderCrumbs',folderPath,global,browseLibraryFolder);btn('folderUp').disabled=!folderPath;
 renderFolderTree({grid:'folderGrid',search:'folderSearch',pages:'folderPages',pageInfo:'folderPageInfo',prev:'folderPrev',next:'folderNext',current:folderPath,global,expanded:expandedFolders,limits:folderLimits,page:folderPage,setPage:n=>folderPage=n,count:sourceCount,direct:n=>n.direct[select('source').value]??0,browse:browseLibraryFolder,render:renderFolderNav,folderActions:libraryFolderActions});
}
let groupMode:GroupField|'folders'='folders',activeGroup:string|null=null,groupPage=0;
const groupCache=new Map<GroupField,ReturnType<typeof collectGroups>>();
function resetGroups(){groupMode='folders';activeGroup=null;groupPage=0;select('libraryGroupMode').value='folders';input('libraryGroupSearch').value=''}
function renderGroupNav(){
 const enabled=groupMode!=='folders';
 el('libraryGroupPanel').hidden=!enabled;el('toggleFolders').hidden=enabled;
 el('folderTreeBody').hidden=enabled||el('toggleFolders').getAttribute('aria-expanded')==='false';
 btn('libraryGroupClear').hidden=!enabled||activeGroup===null;
 el('libraryGroupActive').textContent='';
 if(!enabled)return;
 const field=groupMode as GroupField;
 let groups=groupCache.get(field);
 if(!groups){groups=[]}
 if(activeGroup!==null&&!groups.some(g=>g.key===activeGroup))activeGroup=null;
 const q=input('libraryGroupSearch').value.trim().toLocaleLowerCase();
 const found=groups.filter(g=>g.label.toLocaleLowerCase().includes(q));
 const pages=Math.max(1,Math.ceil(found.length/48));groupPage=Math.min(groupPage,pages-1);
 const choose=(key:string|null)=>{activeGroup=key;renderLibrary()};
 const all=action('Все группы',()=>choose(null));all.setAttribute('aria-pressed',String(activeGroup===null));
 el('libraryGroupList').replaceChildren(all,...found.slice(groupPage*48,(groupPage+1)*48).map(g=>{
  const b=action(g.label+' · '+g.count,()=>choose(g.key));b.title=g.label;b.setAttribute('aria-pressed',String(g.key===activeGroup));return b
 }));
 el('libraryGroupActive').textContent=activeGroup===null?'':groups.find(g=>g.key===activeGroup)?.label??'';
 btn('libraryGroupClear').hidden=activeGroup===null;
 el('libraryGroupPage').textContent=(groupPage+1)+' / '+pages+' · '+found.length;
 btn('libraryGroupPrev').disabled=groupPage===0;btn('libraryGroupNext').disabled=groupPage>=pages-1;
}
function filtered(){return viewTracks}
let viewAbort:AbortController|undefined;
async function renderLibrary(){
 if(!['/library','/favorites','/recent'].includes(location.pathname))return;
 const epoch=++viewEpoch;viewAbort?.abort();const controller=new AbortController();viewAbort=controller;
 // Don't let an old selection be applied while new filters are loading.
 viewTracks=[];libraryRows.set(0,()=>document.createElement('div'));el('library').textContent='Загрузка…';btn('addAll').disabled=btn('playSelection').disabled=true;el('libraryBulk').hidden=true;
 try{
  await ensureTree();if(epoch!==viewEpoch||controller.signal.aborted)return;
  const field=groupMode==='folders'?'':groupMode;
  if(field&&!groupCache.has(field)){
   const groups=await api<ReturnType<typeof collectGroups>>('library/groups?field='+field,'GET',undefined,controller.signal);
   if(epoch!==viewEpoch||controller.signal.aborted)return;
   groups.sort((a,b)=>a.key===''?b.key===''?0:1:b.key===''?-1:a.label.localeCompare(b.label,undefined,{numeric:true,sensitivity:'base'}));groupCache.set(field,groups)
  }
  const favorite=libraryView==='likes',global=input('libraryGlobal').checked,query=favorite?'':input('search').value,source=favorite?'all':select('source').value,folder=favorite||field||global?'':folderPath,recursive=favorite||!!field||global||!!query.trim()&&select('librarySearchScope').value==='recursive',format=favorite?'all':select('libraryFormat').value,ids=libraryView==='all'?undefined:favorite?taste.likes:taste.recent,sort=favorite?'recent':select('librarySort').value;
  const ts=await api<Track[]>('library/query','POST',JSON.stringify({query,source,folder,recursive,format,groupField:field,groupKey:field?activeGroup:null,ids}),controller.signal);
  if(epoch!==viewEpoch||controller.signal.aborted||!['/library','/favorites','/recent'].includes(location.pathname))return;
  // Server applies filters; client only performs locale-aware sorting on the result.
  viewTracks=filterLibrary(ts,{query:'',source:'all',folder:'',recursive:true,format:'all',sort,ids});renderLibraryNow()
 }catch(e){if(epoch===viewEpoch&&!controller.signal.aborted){el('library').textContent='Не удалось загрузить: '+String(e);message(String(e))}}
}
select('libraryGroupMode').onchange=()=>{const v=select('libraryGroupMode').value;groupMode=groupFields.includes(v as GroupField)?v as GroupField:'folders';activeGroup=null;groupPage=0;input('libraryGroupSearch').value='';renderLibrary()};
input('libraryGroupSearch').oninput=()=>{groupPage=0;renderGroupNav()};
btn('libraryGroupPrev').onclick=()=>{groupPage--;renderGroupNav()};btn('libraryGroupNext').onclick=()=>{groupPage++;renderGroupNav()};
btn('libraryGroupClear').onclick=()=>{activeGroup=null;renderLibrary()};

function row(t:Track,i:number,forQueue:boolean,selectable=false){const r=document.createElement('div');r.className='track'+(forQueue&&i===selected?' selected':'')+(forQueue&&i===current?' current':'');r.tabIndex=0;const info=document.createElement('div');info.className='info';const title=document.createElement('strong');title.textContent=(forQueue?String(i+1).padStart(2,'0')+'  ':'')+t.name;const sub=document.createElement('small');sub.textContent=t.source==='local'?'Локальный файл':identity.role==='admin'?(t.source==='uploads'?'Загрузки':'Сервер')+' / '+t.path:t.path;const tags=[t.author,t.title,t.group,t.year,t.platform,t.chip].filter(Boolean).join(' · ');if(tags)sub.textContent=tags+' — '+sub.textContent;info.append(title);if(!forQueue)info.append(sub);else r.title=sub.textContent;const ext=document.createElement('span');ext.className='ext';ext.textContent=t.format.toUpperCase();const b=document.createElement('button');b.textContent='▶';b.title='Играть';b.onclick=e=>{e.stopPropagation();if(forQueue){failed.clear();void playAt(i)}else{add([t]);failed.clear();void playAt(queue.findIndex(x=>x.id===t.id))}};const open=()=>{if(!forQueue)add([t]);failed.clear();void playAt(forQueue?i:queue.findIndex(x=>x.id===t.id))};r.append(info,ext,trackInfoButton(t));if(selectable)bindSelectionRow(r,t.id,librarySelection,()=>filtered().map(x=>x.id),()=>updateSelection());if(!forQueue)r.append(b);if(!t.file){const rating=makeRating(t,true);const negative=makeRating(t,false);r.append(rating,negative)}if(!forQueue&&identity.role==='admin'){const edit=action('⋯',()=>openMetadata([t.id]));edit.title='Редактировать метаданные';edit.setAttribute('aria-label','Метаданные: '+t.name);edit.onclick=e=>{e.stopPropagation();openMetadata([t.id])};r.append(edit)}if(!forQueue){const plus=document.createElement('button');plus.textContent='+';plus.title='В очередь';plus.onclick=e=>{e.stopPropagation();add([t])};r.append(plus);}if(!t.file&&t.source!=='local')r.append(trackShareButton(t,forQueue));r.onclick=e=>{if(selectable&&!(e.target as HTMLElement).closest('button,input')){librarySelection.click(t.id,filtered().map(x=>x.id),matchMedia('(pointer:coarse)').matches&&librarySelection.ids.size?{ctrlKey:true}:e);updateSelection()}if(forQueue){selected=i;for(const node of Array.from(el('queue').querySelectorAll<HTMLElement>('[data-index]')))node.classList.toggle('selected',Number(node.dataset.index)===i);scheduleQueueSave();if(matchMedia('(pointer:coarse)').matches)open()}};if(selectable)r.oncontextmenu=e=>{if(!(e.target as HTMLElement).closest('button,input')){e.preventDefault();libraryTrackActions(t)}};r.ondblclick=e=>{if(!(e.target as HTMLElement).closest('button,input'))open()};r.onkeydown=e=>{if(e.key==='Enter'&&e.target===r)open()};return r}
function favoriteRow(t:Track){
 const r=document.createElement('div');r.className='track favorite-track';r.tabIndex=0;
 const info=document.createElement('div');info.className='info';const title=document.createElement('strong');title.textContent=t.name;info.append(title);
 const tags=[t.title,t.author].filter(Boolean).join(' · ');if(tags){const sub=document.createElement('small');sub.textContent=tags;info.append(sub)}
 const ext=document.createElement('span');ext.className='ext';ext.textContent=t.format.toUpperCase();
 const play=()=>{add([t]);failed.clear();void playAt(queue.findIndex(x=>x.id===t.id))};
 const b=action('▶',play);b.title='Воспроизвести';b.setAttribute('aria-label','Воспроизвести '+t.name);
 const remove=action('×',()=>{if(taste.likes.includes(t.id))rate(t,true)});remove.title='Убрать из избранного';remove.setAttribute('aria-label','Убрать из избранного: '+t.name);
 r.append(info,ext,trackInfoButton(t),b,remove,trackShareButton(t));
 r.ondblclick=e=>{if(!(e.target as HTMLElement).closest('button'))play()};r.onkeydown=e=>{if(e.key==='Enter'&&e.target===r)play()};
 return r
}
function renderLibraryNow(){
 const favorite=libraryView==='likes';el('libraryPanel').classList.toggle('favorites-view',favorite);
 if(favorite){
  const ts=filtered(),l=el('library');el('libcount').textContent=ts.length+' треков';btn('allTracks').hidden=true;
  const scroll=l.scrollTop;libraryRows.set(ts.length,i=>favoriteRow(ts[i]));l.scrollTop=scroll;
  if(!ts.length){const e=document.createElement('p');e.className='empty';e.textContent='Здесь появятся композиции, которые вы отметили сердечком.';l.append(e)}
  return;
 }
 btn('allTracks').hidden=libraryView==='all';
 renderFolderNav();renderGroupNav();el('folderCrumbs').hidden=btn('folderUp').hidden=input('libraryGlobal').parentElement!.hidden=groupMode!=='folders';select('librarySearchScope').hidden=groupMode!=='folders';select('librarySearchScope').disabled=input('libraryGlobal').checked;btn('duplicateOpen').hidden=identity.role!=='admin';const ts=filtered(),l=el('library');const visibleIDs=new Set(ts.map(t=>t.id));for(const id of selectedTrackIDs)if(!visibleIDs.has(id))selectedTrackIDs.delete(id);l.scrollTop=0;el('libcount').textContent=ts.length+' / '+rootFolder.counts.all;el('folderSummary').textContent=ts.length+(groupMode!=='folders'||input('libraryGlobal').checked||!!input('search').value.trim()?' треков в выборке':' файлов в папке');btn('addAll').disabled=btn('playSelection').disabled=!ts.length;libraryRows.set(ts.length,i=>row(ts[i],i,false,true));if(!ts.length){const e=document.createElement('p');e.className='empty';e.textContent=libraryView==='likes'?'Здесь появятся понравившиеся композиции.':libraryView==='recent'?'Здесь появятся недавно прослушанные композиции.':rootFolder.counts.all?(groupMode==='folders'&&!input('libraryGlobal').checked&&!input('search').value&&select('libraryFormat').value==='all'?'В этой папке нет музыкальных файлов. Выберите вложенный каталог в дереве.':'Ничего не найдено. Попробуйте изменить фильтры.'):identity.role==='admin'?'Библиотека пуста. Добавьте музыку в разделе управления.':'В библиотеке пока нет музыки.';l.append(e)}updateSelection(ts);}
const queueRows=new VirtualRows(el('queue'),44);
const libraryRows=new VirtualRows(el('library'),64);
let queueSaveTimer:number|undefined,queueRestored=false,queueChanged=false;
function scheduleQueueSave(){if(!queueRestored){queueChanged=true;return}window.clearTimeout(queueSaveTimer);queueSaveTimer=window.setTimeout(saveQueue,300)}
function stationOwner(){return identity.role+':'+identity.name}
function stationPosition(){
 const t=queue[current];
 if(!activeSmart||!t||!['native','module'].includes(t.mode)||fallback)return 0;
 if(stationOffset?.id===t.id)return stationOffset.seconds;
 if(ay instanceof TrackerMusic)return ay.seconds;
 return active&&Number.isFinite(audio.duration)&&audio.seekable.length?Math.max(0,audio.currentTime):0;
}
function saveQueue(){
 if(!queueRestored||sharedToken)return;
 try{
  const persistent=activeSmart&&!activeSmart.preview&&activeSmart.station.public?activeSmart:undefined;
  const restoring=stationRestore?{...stationRestore,seen:undefined,visited:encodeStationSeen(stationRestore.seen)}:undefined;
  const station=restoring??(persistent?{id:persistent.station.id,owner:stationOwner(),visited:encodeStationSeen(persistent.cycle.seen),full:true,current:queue[current]?.id,shuffle,repeat,profile:shuffleProfile,seconds:stationPosition()}:undefined);
  // A station queue can be reconstructed from its rules. Store only current
  // track as a fallback, not a second copy of 60k+ identifiers.
  const ids=persistent||stationRestore?.full?(queue[current]?[queue[current].id]:[]):queue.filter(t=>!t.file).map(t=>t.id);
  localStorage.setItem('runeamp-queue-v1',JSON.stringify({ids,selected:queue[selected]?.id,current:queue[current]?.id,station}));
 }catch{message('Не удалось сохранить очередь в браузере')}
}
async function resolveIDs(ids:readonly string[]){
 if(!ids.length)return [];
 const ts=await api<Track[]>('library/resolve','POST',JSON.stringify(ids));
 const byID=new Map(ts.map(t=>[t.id,t]));return ids.flatMap(id=>{const t=resolveSongTrack(byID,id);return t?[t]:[]})
}
async function restoreQueue(){
 if(queueRestored)return;if(sharedToken){queueRestored=true;return}

 if(queueChanged){queueRestored=true;scheduleQueueSave();return}
 try{
  const state=JSON.parse(localStorage.getItem('runeamp-queue-v1')??'null');if(!state||!Array.isArray(state.ids)){queueRestored=true;if(queueChanged)scheduleQueueSave();return}
  const resolved=await resolveIDs(state.ids.filter((id:unknown)=>typeof id==='string'));
  queueRestored=true;if(queueChanged){scheduleQueueSave();return}
  const byId=new Map(resolved.map(t=>[t.id,t]));queue=resolved;
  current=queue.findIndex(t=>t.id===state.current);selected=queue.findIndex(t=>t.id===state.selected);if(selected<0)selected=current>=0?current:queue.length?0:-1;
  stationRestore=readStationSession(state.station);
  // Never apply a saved position to a different or unavailable song.
  if(stationRestore&&current<0){
   stationRestore.seconds=0;
   const oldIndex=state.ids.indexOf(state.current);
   if(oldIndex>=0){queue=state.ids.slice(oldIndex+1).flatMap((id:unknown)=>typeof id==='string'?(resolveSongTrack(byId,id)?[resolveSongTrack(byId,id)!]:[]):[]);current=queue.length?0:-1;selected=current}
  }
  paintStation();renderQueue();updateNow();followCurrent();void restoreSmartStation();
 }catch{queueRestored=true;message('Не удалось восстановить очередь')}
}
window.addEventListener('pagehide',saveQueue);setInterval(()=>{if(activeSmart&&!activeSmart.preview&&active)saveQueue()},10000);
function followCurrent(){if(!autoFollow||win.hidden||current<0)return;requestAnimationFrame(()=>{if(autoFollow&&!win.hidden&&current>=0&&el('queue').clientHeight>0)queueRows.scrollTo(current,true)})}
function renderQueue(){const l=el('queue');queueRows.set(queue.length,i=>row(queue[i],i,true));el('playlistcount').textContent=String(queue.length);el('wszCount').textContent=queue.length+' треков';requestAnimationFrame(renderFrame);if(!queue.length){const e=document.createElement('p');e.className='empty';e.textContent='Добавьте музыку из библиотеки или LOCAL.';l.append(e)}if(queueRestored)scheduleQueueSave()}
function setLibrary(ts:Track[]){
 library=ts;fullLibraryReady=true;groupCache.clear();
 if(queueRestored){const byID=new Map(ts.map(t=>[t.id,t]));queue=queue.map(t=>t.file?t:resolveSongTrack(byID,t.id)??t);renderQueue();updateNow()}
 if(!el('listEditor').hidden){const f=select('editorFormat'),v=f.value;f.replaceChildren(new Option('Все форматы','all'),...[...new Set(ts.map(t=>t.format))].sort().map(x=>new Option(x.toUpperCase(),x)));if(Array.from(f.options).some(o=>o.value===v))f.value=v;renderEditor()}
}
async function ensureFullLibrary(){
 if(fullLibraryReady){await ensureTree();return}
 if(fullLibraryRequest)return fullLibraryRequest;
 const owner=identity;const req=Promise.all([api<Track[]>('library'),ensureTree()]).then(([ts])=>{if(owner===identity)setLibrary(ts)}).finally(()=>{if(fullLibraryRequest===req)fullLibraryRequest=undefined});fullLibraryRequest=req;return req
}
async function fetchLibrary(scan=false){
 try{
  treeReady=false;groupCache.clear();fullLibraryReady=false;
  if(scan){installFolderTree(await api<FolderSummary>('rescan?summary=1','POST'))}
  await ensureTree();
  if(!el('listEditor').hidden)await ensureFullLibrary();
  else if(queue.length){
   const playing=queue[current],sel=queue[selected],resolved=await resolveIDs(queue.filter(t=>!t.file).map(t=>t.id)),byID=new Map(resolved.map(t=>[t.id,t]));
   if(queue[current]===playing){queue=queue.map(t=>t.file?t:byID.get(t.id)??t);renderQueue();updateNow()}
  }
  message('В библиотеке: '+rootFolder.counts.all+' композиций');void renderLibrary();
  if(location.pathname==='/admin'&&identity.role==='admin'&&adminTab==='library')await browseFolder();
  if(location.pathname==='/admin'&&identity.role==='admin'&&adminTab==='stations'){await loadAdminStations();if(!el('stationForm').hidden)renderStationPreview();if(!el('stationGenerator').hidden)renderStationCandidates()}
  if(location.pathname==='/playlists')syncPlaylistRoute()
 }catch(e){message(String(e))}
}
async function fetchSaved(){try{const id=identity;const pub=await api<Playlist[]>('playlists');const personal=id.role==='guest'?[]:await api<Playlist[]>('personal-playlists');if(id!==identity)return;saved=[...pub.map(p=>({...p,scope:'public' as const})),...personal.map(p=>({...p,scope:'personal' as const}))];renderLists();syncPlaylistRoute()}catch(e){message(String(e))}}
function remove(){if(selected<0||selected>=queue.length)return;leaveStation();const i=selected;if(i===current){stopPlayback();current=-1}else if(i<current)current--;queue.splice(i,1);selected=Math.min(i,queue.length-1);bag=[];history=[];failed.clear();renderQueue();updateNow()}
function move(d:number){const j=selected+d;if(selected<0||j<0||j>=queue.length)return;leaveStation();const i=selected;[queue[i],queue[j]]=[queue[j],queue[i]];if(current===i)current=j;else if(current===j)current=i;selected=j;bag=[];history=[];renderQueue()}
async function localFiles(files:File[]){const tracks:Track[]=[];for(const f of files){const ext=f.name.split('.').at(-1)?.toLowerCase()??'',ay=formatOf(f.name),tracker=(trackerFormats as readonly string[]).includes(ext)&&f.size>0&&f.size<=maxTrackerSize;const sid=ext==='sid'&&f.size<=maxSIDSize?sidHeader(new Uint8Array(await f.slice(0,128).arrayBuffer()),f.size):undefined;if(sid||tracker||(ay&&f.size>=16&&f.size<=maxAYSize(ay))||['mp3','flac','wav','ogg','opus','m4a','aac'].includes(ext)){tracks.push({id:'local:'+f.name+':'+f.size+':'+f.lastModified,name:f.name,path:f.name,source:'local',format:ext,size:f.size,mode:sid?'sid':ay?'ay':tracker?'module':'native',...sid,file:f})}}add(tracks);message('Локально добавлено: '+tracks.length+'; файлы не отправлены на сервер')}
type ZipReport={path:string,tracks:number,documents?:number,archives:number,duplicates:number,skipped:number,bytes:number,badArchives?:number,badFiles?:number,warnings?:string[]};
type ArchiveStatus={id:string,name:string,state:string,entries:number,indexed:number,report:ZipReport,error?:string};
let archiveID='',archiveRequest:XMLHttpRequest|undefined,archiveStopped=false,observedArchive='';
function paintArchive(j:ArchiveStatus){
 if(!j||typeof j.state!=='string')return;
 const running=['extracting','indexing','publishing'].includes(j.state);archiveID=running?j.id:'';
 el('archiveStatus').hidden=j.state==='idle';
 btn('archiveCancel').hidden=!running&&!archiveRequest;btn('archiveCancel').disabled=j.state==='publishing';updateFileTools();
 if(j.state==='idle')return;
 const phase=({extracting:'Распаковка',indexing:'Индексация',publishing:'Сохранение',done:'Завершено',failed:'Ошибка',cancelled:'Отменено'} as Record<string,string>)[j.state]??j.state;
 el('archiveStatus').textContent=j.name+' · '+phase+' · записей: '+j.entries+' · треков: '+j.report.tracks+' · документов: '+(j.report.documents??0)+' · индексировано: '+j.indexed+' · пропущено: '+j.report.skipped+' · '+Math.round(j.report.bytes/1048576)+' МиБ'+(j.error?' · '+j.error:'');
}
async function waitArchive(j:ArchiveStatus):Promise<ZipReport>{
 for(;;){
  paintArchive(j);
  if(j.state==='done')return j.report;
  if(j.state==='failed'||j.state==='cancelled')throw Error(j.error??'Импорт отменён');
  await new Promise(r=>setTimeout(r,700));
  const next=await api<ArchiveStatus>('admin/archive-import');if(next.id!==j.id)throw Error('Состояние импорта изменилось');j=next;
 }
}
btn('archiveCancel').onclick=()=>{archiveStopped=true;if(archiveRequest)archiveRequest.abort();if(archiveID)void api<ArchiveStatus>('admin/archive-import/'+encodeURIComponent(archiveID),'DELETE').then(paintArchive).catch(e=>message(String(e)))};
let archiveTimer:number|undefined,archivePageActive=false,archiveEpoch=0;
function archivePage(){
 const visible=identity.role==='admin'&&location.pathname==='/admin';
 if(visible===archivePageActive)return;
 archivePageActive=visible;archiveEpoch++;window.clearTimeout(archiveTimer);archiveTimer=undefined;
 if(visible&&!fileBusy)void refreshArchive(archiveEpoch);
}
async function refreshArchive(epoch:number){
 if(!archivePageActive||epoch!==archiveEpoch||fileBusy)return;
 try{
  const j=await api<ArchiveStatus>('admin/archive-import');
  if(epoch!==archiveEpoch||!archivePageActive||fileBusy)return;
  paintArchive(j);
  if(j.state==='done'&&j.id!==observedArchive){observedArchive=j.id;await fetchLibrary()}
  if(['extracting','indexing','publishing'].includes(j.state)&&epoch===archiveEpoch&&archivePageActive&&!fileBusy){
   archiveTimer=window.setTimeout(()=>void refreshArchive(epoch),1800);
  }
 }catch(e){if(epoch===archiveEpoch&&archivePageActive)message(String(e))}
}
function uploadWithProgress<T>(file:File,dir:string,label:string,source:string,archive:boolean):Promise<T>{return new Promise((resolve,reject)=>{const request=new XMLHttpRequest(),progress=el<HTMLProgressElement>('uploadProgress');request.open('POST','/api/'+(archive?'import-archive':'upload')+'?source='+encodeURIComponent(source)+'&dir='+encodeURIComponent(dir));request.setRequestHeader('X-RuneAmp-Request','1');if(archive){archiveRequest=request;btn('archiveCancel').hidden=false;btn('archiveCancel').disabled=false}request.upload.onprogress=e=>{if(e.lengthComputable){progress.value=e.loaded/e.total*100;el('uploadStatus').textContent=label+' · '+Math.round(progress.value)+'%'}};request.upload.onload=()=>{progress.removeAttribute('value');el('uploadStatus').textContent=label+(archive?' · распаковка и индексация…':' · сохранение и индексация…')};request.onload=()=>{if(archiveRequest===request)archiveRequest=undefined;try{const data=JSON.parse(request.responseText);if(request.status<200||request.status>=300)throw Error(data.error??'HTTP '+request.status);resolve(data as T)}catch(e){reject(e)}};request.onerror=()=>{if(archiveRequest===request)archiveRequest=undefined;reject(Error('Ошибка соединения'))};request.onabort=()=>{if(archiveRequest===request)archiveRequest=undefined;reject(Error('Загрузка прервана'))};const form=new FormData();form.append('file',file);request.send(form)})}
async function upload(files:File[]){if(identity.role!=='admin'||!files.length||!writable||fileBusy||btn('upload').disabled)return;fileBusy=true;archiveEpoch++;window.clearTimeout(archiveTimer);archiveTimer=undefined;archiveStopped=false;updateFileTools();btn('upload').disabled=btn('rescan').disabled=true;const dir=adminDir,source=select('browseSource').value;let count=0,archives=0,duplicates=0,skipped=0,badArchives=0,badFiles=0,documents=0;const problems:string[]=[],warnings:string[]=[];const progress=el<HTMLProgressElement>('uploadProgress');progress.hidden=false;try{for(const [i,f] of files.entries()){if(identity.role!=='admin'||archiveStopped)break;const label='Загрузка '+(i+1)+' / '+files.length+' · '+f.name;el('uploadStatus').textContent=label;progress.value=0;try{if(/\.(zip|7z|rar|tar|gz|bz2|xz|zst|tgz|tbz|tbz2|txz|tzst)$/i.test(f.name)){const job=await uploadWithProgress<ArchiveStatus>(f,dir,label,source,true);const report=await waitArchive(job);observedArchive=job.id;count+=report.tracks;documents+=report.documents??0;archives+=report.archives;duplicates+=report.duplicates;skipped+=report.skipped;badArchives+=report.badArchives??0;badFiles+=report.badFiles??0;for(const warning of report.warnings??[]){if(warnings.length<10)warnings.push(warning)}}else{await uploadWithProgress<Track>(f,dir,label,source,false);count++}}catch(e){problems.push(f.name+': '+String(e))}}const summary='Загружено: '+count+' треков'+(documents?' · документов релиза: '+documents:'')+(archives?' · архивов обработано: '+archives+' · дубликатов: '+duplicates+' · пропущено: '+skipped:'')+(badArchives||badFiles?' · битых/неподдерживаемых архивов: '+badArchives+' · повреждённых файлов: '+badFiles:'')+(warnings.length?' · '+warnings.join('; '):'')+(problems.length?' · '+problems.join('; '):'');el('uploadStatus').textContent='Обновление библиотеки…';try{await fetchLibrary();el('uploadStatus').textContent=summary+' · библиотека обновлена'}catch(e){el('uploadStatus').textContent=summary+' · ошибка обновления библиотеки: '+String(e)}}finally{progress.hidden=true;fileBusy=false;archiveRequest=undefined;btn('archiveCancel').hidden=!archiveID;btn('rescan').disabled=false;renderAdminEntries();if(archivePageActive&&archiveID)void refreshArchive(archiveEpoch)}}

btn('rescan').onclick=async()=>{if(identity.role!=='admin'||fileBusy)return;btn('rescan').disabled=true;el('uploadStatus').textContent='Пересканирование…';try{installFolderTree(await api<FolderSummary>('rescan?summary=1','POST'));fullLibraryReady=false;groupCache.clear();await browseFolder();el('uploadStatus').textContent='Библиотека обновлена · '+rootFolder.counts.all+' треков'}catch(e){el('uploadStatus').textContent=String(e)}finally{btn('rescan').disabled=false}};let searchTimer:number|undefined;input('search').oninput=()=>{window.clearTimeout(searchTimer);viewEpoch++;viewAbort?.abort();viewTracks=[];libraryRows.set(0,()=>document.createElement('div'));el('library').textContent='Загрузка…';btn('addAll').disabled=btn('playSelection').disabled=true;el('libraryBulk').hidden=true;searchTimer=window.setTimeout(()=>void renderLibrary(),140)};select('source').onchange=()=>{folderPage=0;renderLibrary()};input('libraryGlobal').onchange=renderLibrary;select('librarySearchScope').onchange=renderLibrary;input('folderSearch').oninput=()=>{folderPage=0;renderFolderNav()};btn('folderUp').onclick=()=>browseLibraryFolder(folderPath.includes('/')?folderPath.slice(0,folderPath.lastIndexOf('/')):'');btn('folderPrev').onclick=()=>{folderPage--;renderFolderNav()};btn('folderNext').onclick=()=>{folderPage++;renderFolderNav()};btn('addAll').onclick=()=>add(filtered());btn('playSelection').onclick=()=>startRadio(filtered(),false);select('libraryFormat').onchange=select('librarySort').onchange=renderLibrary;btn('toggleFolders').onclick=()=>{const body=el('folderTreeBody');body.hidden=!body.hidden;btn('toggleFolders').setAttribute('aria-expanded',String(!body.hidden))};
btn('upload').onclick=()=>input('uploadFiles').click();input('uploadFiles').onchange=()=>{void upload(Array.from(input('uploadFiles').files??[]));input('uploadFiles').value=''};btn('local').onclick=()=>input('localFiles').click();input('localFiles').onchange=()=>{void localFiles(Array.from(input('localFiles').files??[])).catch(e=>message(String(e)));input('localFiles').value=''};
function togglePlay(){if(fastLoad?.state&&!active){fastLoad.next=undefined;fastLoad.prev=false}if(sharedAutoplayPending){sharedAutoplayPending=false;void playAt(selected>=0?selected:0);return}if(stationRestore)return;if(stationPending){stationPending=false;stopPlayback()}failed.clear();if(!active){void playAt(selected>=0?selected:0);return}paused=!paused;if(ay)ay.setPaused(paused);else if(paused)audio.pause();else if(audio.getAttribute('src'))void audio.play().catch(e=>{if(!paused)onFailure(String(e))});status(paused?'Пауза':'Воспроизведение');updateMini()}
btn('play').onclick=togglePlay;btn('stop').onclick=()=>{if(fastLoad){fastLoad.next=undefined;fastLoad.prev=false}const t=queue[current],seconds=stationPosition();stationPending=false;stopPlayback();if(activeSmart&&t)stationOffset={id:t.id,seconds};updateNow();scheduleQueueSave()};btn('next').onclick=()=>{failed.clear();advance()};btn('prev').onclick=()=>{if(stationRestore)return;if(fastLoad?.state&&fastLoad.state===activeSmart){fastLoad.prev=true;fastLoad.next=undefined;return}if(stationPending){stationPending=false;stopPlayback()}failed.clear();const p=history.pop();void playAt(p??(current<0?queue.length-1:(current-1+queue.length)%queue.length),false)};
btn('remove').onclick=remove;btn('up').onclick=()=>move(-1);btn('down').onclick=()=>move(1);btn('clear').onclick=()=>{leaveStation();queueChanged=true;stopPlayback();queue=[];current=selected=-1;bag=[];history=[];failed.clear();renderQueue();updateNow()};
input('autoFollow').onchange=()=>{autoFollow=input('autoFollow').checked;pref();followCurrent()};
input('volume').oninput=()=>{volume=Number(input('volume').value)/100;changeVolume();pref()};input('shuffle').onchange=()=>{shuffle=input('shuffle').checked;bag=[];if(!activeSmart)history=[];pref();scheduleQueueSave()};select('repeat').onchange=()=>{repeat=select('repeat').value;pref();scheduleQueueSave()};select('shuffleProfile').onchange=()=>{shuffleProfile=normalizeShuffleProfile(select('shuffleProfile').value);pref();scheduleQueueSave()};
audio.onended=()=>{if(active&&!ay){recordListening(true);failed.clear();advance(true)}};audio.onerror=()=>{if(active&&!ay&&audio.getAttribute('src'))onFailure('Не удалось воспроизвести аудио'+(audio.error?' (код '+audio.error.code+(audio.error.message?': '+audio.error.message:'')+')':''))};input('seek').onchange=()=>{if(ay instanceof TrackerMusic){ay.seek(Number(input('seek').value)/1000*ay.duration);return}if(!ay&&Number.isFinite(audio.duration)&&audio.seekable.length)audio.currentTime=Number(input('seek').value)/1000*audio.duration};
btn('save').onclick=async()=>{if(identity.role==='guest')return;if(fastLoad?.state){message('Дождитесь загрузки очереди');return}const name=input('playlistName').value.trim();if(!name){message('Введите название');return}if(queue.some(t=>t.file)){message('Локальные файлы нельзя сохранить на сервере без загрузки.');return}const scope=identity.role==='admin'&&select('saveScope').value==='public'?'public':'personal';if(saved.some(p=>p.scope===scope&&p.name===name)&&!confirm('Заменить плейлист «'+name+'»?'))return;try{await api(scope==='public'?'playlists':'personal-playlists','PUT',JSON.stringify({name,ids:queue.map(t=>t.id)}));await fetchSaved();message((scope==='public'?'Публичный':'Личный')+' плейлист сохранён. Откройте каталог плейлистов.')}catch(e){message(String(e))}};

setInterval(()=>{ay?.tick(true,volume);syncChipPanel();const seconds=ay?.seconds??(active?audio.currentTime:0),duration=ay instanceof TrackerMusic?ay.duration:ay?NaN:audio.duration;el('time').textContent=fmt(seconds);el('miniTime').textContent=fmt(seconds);updateMini();el('duration').textContent=' / '+fmt(duration);input('seek').disabled=ay instanceof TrackerMusic?!ay.seekable:!!ay||!Number.isFinite(duration)||!audio.seekable.length||fallback||!!(queue[current]&&!queue[current].file&&queue[current].mode!=='native');if(!input('seek').matches(':active'))input('seek').value=String(Number.isFinite(duration)&&duration>0?seconds/duration*1000:0);el('visualTrack').textContent=queue[current]?.name??'RuneAmp Visualizer';btn('visualPlay').textContent=active&&!paused?'Ⅱ':'▶';},100);

type Taste={likes:string[],dislikes:string[],recent:string[],weights:Record<string,number>,plays:Record<string,number>};
let taste:Taste={likes:[],dislikes:[],recent:[],weights:{},plays:Object.create(null)},listeningStarted=false;
function tasteKey(){return 'runeamp-taste-v1-'+(identity.role==='guest'?'guest':identity.role+':'+identity.name)}
function readTaste(){taste={likes:[],dislikes:[],recent:[],weights:{},plays:Object.create(null)};try{const p=JSON.parse(localStorage.getItem(tasteKey())??'{}');for(const k of ['likes','dislikes','recent'] as const)if(Array.isArray(p[k]))taste[k]=p[k].filter((x:unknown)=>typeof x==='string').slice(0,1000);if(p.weights&&typeof p.weights==='object')for(const [k,v] of Object.entries(p.weights).slice(0,2000))if(typeof v==='number'&&Number.isFinite(v))taste.weights[k]=Math.max(-10,Math.min(10,v));if(p.plays&&typeof p.plays==='object')for(const [k,v] of Object.entries(p.plays).slice(-10000))if(typeof v==='number'&&Number.isSafeInteger(v)&&v>0)taste.plays[k]=v}catch{}updateLike()}
function writeTaste(){try{localStorage.setItem(tasteKey(),JSON.stringify(taste))}catch{}}
function tasteKeys(t:Track){return ['mode:'+t.mode,'format:'+t.format,'folder:'+t.source+':'+t.path.split('/').slice(0,-1).join('/')]}
function adjust(t:Track,delta:number){for(const k of tasteKeys(t))taste.weights[k]=Math.max(-10,Math.min(10,(taste.weights[k]??0)+delta));writeTaste()}
function noteRecent(t:Track){if(t.file)return;t={...t,id:t.id.split('~')[0]};taste.recent=[t.id,...taste.recent.filter(x=>x!==t.id)].slice(0,100);writeTaste()}
function recordListening(ended:boolean){if(!listeningStarted)return;listeningStarted=false;const t=queue[current];if(!t||t.file||!active)return;const id=t.id.split('~')[0];const seconds=ay?.seconds??audio.currentTime;if(ended||seconds>=30){const n=taste.plays[id]??0;delete taste.plays[id];taste.plays[id]=Math.min(1000000,n+1);const keys=Object.keys(taste.plays);if(keys.length>10000)delete taste.plays[keys[0]];adjust(t,1);}else if(seconds>=1&&seconds<8&&!paused)adjust(t,-.2)}
function paintRating(b:HTMLButtonElement,t:Track|undefined,positive:boolean,full=false){const on=!!t&&(positive?taste.likes:taste.dislikes).includes(t.id.split("~")[0]);b.disabled=!t||!!t.file;const ns='http://www.w3.org/2000/svg',svg=document.createElementNS(ns,'svg');svg.setAttribute('viewBox','0 0 24 24');svg.setAttribute('width','14');svg.setAttribute('height','14');svg.setAttribute('aria-hidden','true');svg.setAttribute('fill',on?'currentColor':'none');svg.setAttribute('stroke','currentColor');svg.setAttribute('stroke-width','1.8');svg.setAttribute('stroke-linejoin','round');svg.setAttribute('stroke-linecap','round');const path=document.createElementNS(ns,'path');path.setAttribute('d',positive?'M20.8 4.6a5.5 5.5 0 0 0-7.8 0L12 5.7l-1.1-1.1a5.5 5.5 0 0 0-7.8 7.8L12 21l8.8-8.6a5.5 5.5 0 0 0 0-7.8Z':'M17 14V3M7 3h10l4 1v9l-4 1h-4l1 5a2 2 0 0 1-2 2l-6-8V5a2 2 0 0 1 1-2Z');svg.append(path);b.replaceChildren(svg);if(full)b.append(positive?' Нравится':' Не нравится');b.title=positive?(on?'Убрать из избранного':'Нравится · добавить в избранное'):(on?'Отменить отметку':'Не нравится');b.setAttribute('aria-label',b.title);b.setAttribute('aria-pressed',String(on));b.classList.toggle('positive',positive);b.classList.toggle('negative',!positive)}
function updateLike(){const t=queue[current];for(const id of ['like','miniLike','dislike','miniDislike'])paintRating(btn(id),t,id==='like'||id==='miniLike',id==='like'||id==='dislike');const byId=new Map([...library,...viewTracks,...detailTracks,...queue].map(t=>[t.id,t]));document.querySelectorAll<HTMLButtonElement>('button[data-rating]').forEach(b=>paintRating(b,byId.get(b.dataset.track??''),b.dataset.rating==='like'))}
function rate(t:Track|undefined,positive:boolean){if(!t||t.file)return;t={...t,id:t.id.split("~")[0]};const wasLike=taste.likes.includes(t.id),wasDislike=taste.dislikes.includes(t.id);taste.likes=taste.likes.filter(x=>x!==t.id);taste.dislikes=taste.dislikes.filter(x=>x!==t.id);if(positive&&!wasLike)taste.likes.unshift(t.id);if(!positive&&!wasDislike)taste.dislikes.unshift(t.id);taste.likes=taste.likes.slice(0,1000);taste.dislikes=taste.dislikes.slice(0,1000);adjust(t,(taste.likes.includes(t.id)?3:taste.dislikes.includes(t.id)?-4:0)-(wasLike?3:wasDislike?-4:0));writeTaste();updateLike();if(libraryView==='likes')renderLibrary();message(positive?(wasLike?'Убрано из избранного':'Добавлено в избранное'):(wasDislike?'Отметка снята':'Исключено из персонального радио'))}
function makeRating(t:Track,positive:boolean){const b=document.createElement('button');b.className='rating';b.dataset.rating=positive?'like':'dislike';b.dataset.track=t.id;paintRating(b,t,positive);b.onclick=e=>{e.stopPropagation();rate(t,positive)};return b}
function like(){rate(queue[current],true)}
function startRadio(ts:Track[],random=true){radioRequest++;if(!ts.length){message('В этой подборке пока нет музыки');return}leaveStation();stopPlayback();queueChanged=true;queue=ts.slice();current=-1;selected=0;bag=[];history=[];failed.clear();shuffle=random;repeat='all';input('shuffle').checked=shuffle;select('repeat').value=repeat;pref();renderQueue();updateNow();void playAt(random?Math.floor(Math.random()*queue.length):0)}
let radioRequest=0;
async function loadRadio(fetchTracks:()=>Promise<Track[]>,start:(ts:Track[])=>void){
 const request=++radioRequest,owner=identity;message('Загрузка подборки…');
 try{const ts=await fetchTracks();if(request===radioRequest&&owner===identity)start(ts)}catch(e){if(request===radioRequest)message(String(e))}
}
btn('radioAll').onclick=()=>void loadRadio(()=>api<Track[]>('library'),ts=>startRadio(ts));btn('radioPersonal').onclick=()=>void loadRadio(()=>api<Track[]>('library/personal-radio','POST',JSON.stringify({likes:taste.likes,dislikes:taste.dislikes,recent:taste.recent,weights:taste.weights})),ts=>startRadio(ts,false));
function showLibrary(view:'all'|'likes'|'recent'){resetGroups();libraryView=view;select('libraryFormat').value='all';select('librarySort').value=view==='recent'?'recent':'name';input('search').value='';select('source').value='all';folderPath='';folderPage=0;input('folderSearch').value='';input('libraryGlobal').checked=view!=='all';el('libraryTitle').textContent=view==='likes'?'Избранное':view==='recent'?'Недавнее':'Библиотека';btn('allTracks').hidden=view==='all';renderLibrary();navigate(view==='likes'?'/favorites':view==='recent'?'/recent':'/library')}
btn('favorites').onclick=()=>showLibrary('likes');btn('recent').onclick=()=>showLibrary('recent');btn('allTracks').onclick=()=>showLibrary('all');btn('like').onclick=like;btn('miniLike').onclick=like;btn('dislike').onclick=btn('miniDislike').onclick=()=>rate(queue[current],false);
function updateMini(){const playing=active&&!paused;for(const id of ['play','miniPlay']){const b=btn(id);const symbol=playing?'Ⅱ':'▶';if(b.textContent!==symbol)b.textContent=symbol;b.title=playing?'Пауза':'Воспроизвести';b.setAttribute('aria-label',b.title);b.classList.toggle('playing',playing);b.disabled=!queue.length||!!stationRestore}btn('miniNext').disabled=!queue.length||!!stationRestore}
btn('miniPlay').onclick=togglePlay;btn('miniNext').onclick=()=>btn('next').click();
const win=el('playerWindow'),mobile=matchMedia('(max-width:760px)');
let opener:HTMLElement|null=null,drag:{x:number,y:number,left:number,top:number,pointer:number,side?:string}|undefined;
function clampWindow(){if(win.hidden||mobile.matches){positionChip();positionVisual();return}const b=win.getBoundingClientRect();win.style.left=Math.max(0,Math.min(innerWidth-b.width,b.left))+'px';win.style.top=Math.max(0,Math.min(innerHeight-b.height,b.top))+'px';win.style.right='auto';win.style.bottom='auto';positionChip();positionVisual()}
function syncWindow(){const full=!win.hidden&&mobile.matches;document.body.classList.toggle('player-mobile',full);el('service').inert=full||document.body.classList.contains('visual-overlay');if(full){win.setAttribute('role','dialog');win.setAttribute('aria-modal','true')}else{win.removeAttribute('role');win.removeAttribute('aria-modal');clampWindow()}}
function showPlayer(open:boolean){if(open){if(!win.hidden)return;void refreshAndFollowDefault();opener=document.activeElement as HTMLElement;win.hidden=false;win.scrollTop=0;el('playerTop').scrollTop=0;el('playerBottom').scrollTop=0;updatePlayerViewport();try{const p=JSON.parse(localStorage.getItem('runeamp-window')??'null');if(p&&Number.isFinite(p.x)&&Number.isFinite(p.y)){win.style.left=p.x+'px';win.style.top=p.y+'px';win.style.right='auto';win.style.bottom='auto'}}catch{}syncWindow();requestAnimationFrame(()=>{fitQueue();queueRows.refresh();followCurrent()});btn(win.classList.contains('imported-skin')?'wszMin':'minimize').focus({preventScroll:true})}else{if(visDialog.open)visDialog.close();win.hidden=true;syncWindow();(opener?.isConnected?opener:btn('miniOpen')).focus({preventScroll:true})}}
btn('openPlayer').onclick=()=>showPlayer(win.hidden);btn('miniOpen').onclick=()=>showPlayer(true);btn('minimize').onclick=()=>showPlayer(false);btn('adminPlayer').onclick=()=>{if(fastLoad?.state){message('Дождитесь загрузки очереди');return}openEditor(undefined,queue.filter(t=>!t.file).map(t=>t.id))};
function updatePlayerViewport(){const vv=window.visualViewport;win.style.setProperty('--player-viewport-height',Math.floor(vv?.height??innerHeight)+'px');win.style.setProperty('--player-viewport-top',Math.max(0,vv?.offsetTop??0)+'px');if(mobile.matches)win.scrollTop=0}
mobile.addEventListener('change',()=>{updatePlayerViewport();syncWindow();fitQueue()});window.addEventListener('resize',()=>{updatePlayerViewport();clampWindow()});window.visualViewport?.addEventListener('resize',updatePlayerViewport);window.visualViewport?.addEventListener('scroll',updatePlayerViewport);updatePlayerViewport();
function bindDrag(handle:HTMLElement){handle.onpointerdown=e=>{if(mobile.matches||drag||e.button!==0||(e.target as HTMLElement).closest('button,input,select'))return;const b=win.getBoundingClientRect();drag={x:e.clientX,y:e.clientY,left:b.left,top:b.top,pointer:e.pointerId,side:el('chipPanel').hidden?undefined:el('chipPanel').dataset.side};handle.setPointerCapture(e.pointerId);e.preventDefault()};
handle.onpointermove=e=>{if(!drag||drag.pointer!==e.pointerId)return;win.style.left=drag.left+e.clientX-drag.x+'px';win.style.top=drag.top+e.clientY-drag.y+'px';win.style.right='auto';win.style.bottom='auto';clampWindow()};
const end=(e:PointerEvent)=>{if(!drag||drag.pointer!==e.pointerId)return;drag=undefined;const b=win.getBoundingClientRect();try{localStorage.setItem('runeamp-window',JSON.stringify({x:b.left,y:b.top}))}catch{}};handle.onpointerup=end;handle.onpointercancel=end;handle.onlostpointercapture=end}
bindDrag(el('dragHandle'));bindDrag(el('wszDrag'));bindDrag(el('chipDrag'));
win.addEventListener('keydown',e=>{if(e.key==='Escape'){e.preventDefault();if(!el('chipPanel').hidden)setChipOpen(false,true);else showPlayer(false)}if(e.key==='Tab'&&mobile.matches&&!document.body.classList.contains('visual-docked-mobile')){const nodes=Array.from(win.querySelectorAll<HTMLElement>('button,input,select,[tabindex="0"]')).filter(n=>!n.hasAttribute('disabled')&&n.getClientRects().length>0);if(!nodes.length)return;if(e.shiftKey&&document.activeElement===nodes[0]){e.preventDefault();nodes.at(-1)?.focus()}else if(!e.shiftKey&&document.activeElement===nodes.at(-1)){e.preventDefault();nodes[0].focus()}}});
const auth=el<HTMLDialogElement>('authDialog');function openAuth(){el('authError').textContent='';input('loginPassword').value='';input('registrationInvite').value='';input('registrationEmail').value='';el<HTMLDetailsElement>('emailVerificationPanel').open=false;if(!auth.open)auth.showModal();btn('register').hidden=true;el('registrationHint').textContent='Загрузка настроек регистрации…';void refreshRegistrationInfo()}
function applyRole(){
 const admin=identityReady&&identity.role==='admin',signed=identityReady&&identity.role!=='guest';
 btn('adminNav').hidden=!admin;btn('manageStations').hidden=btn('createStation').hidden=!admin;btn('playlistSelected').hidden=!signed;select('source').hidden=!admin;if(!admin)select('source').value='all';
 el('saveTools').hidden=!signed;select('saveScope').hidden=!admin;const publicOption=select('saveScope').options[1];publicOption.hidden=!admin;publicOption.disabled=!admin;if(!admin)select('saveScope').value='personal';
 btn('manageShares').hidden=!signed;btn('userNewList').hidden=!signed;select('listsScope').hidden=!signed;if(!signed)select('listsScope').value='public';else if(select('listsScope').value==='public'&&identity.role!=='guest')select('listsScope').value='all';
 el('personalHome').hidden=!signed;btn('account').textContent=signed?identity.name+' · Выйти':'Войти';installServiceIcons();
 btn('radioPersonal').title='Предпочтения сохраняются в этом браузере';btn('favorites').title=btn('recent').title='Данные сохраняются в этом браузере';
}
async function setIdentity(id:Identity){
 const changed=identity.name!==id.name||identity.role!==id.role,first=!identityReady,oldRole=identity.role;
 if(changed){clearTrackInfo();rightsPolicyEpoch++;rightsPolicyReady=false;rightsPolicySaving=false;rightsPolicyControls();rightsCatalogEpoch++;rightsCatalogActive=false;rightsCatalogLastState='';el('rightsCatalogStatus').textContent='Загрузка состояния каталогов…';el('rightsCatalogPollStatus').textContent='';paintCatalogBar('rightsCatalogProgress');paintCatalogBar('rightsJobCatalogProgress');rightsProviderEpoch++;rightsAuthorEpoch++;rightsTrustedEpoch++;rightsTrustedCursor=0;btn('rightsTrustedNext').disabled=true;el('rightsTrustedList').replaceChildren();el('rightsTrustedStatus').textContent='';el<HTMLFormElement>('rightsTrustedForm').reset();rightsSiteEpoch++;el('rightsAuthorSiteList').replaceChildren();el('rightsAuthorSiteStatus').textContent='';input('rightsAuthorSiteName').value='';input('rightsAuthorSiteURL').value='';el('rightsProvidersList').replaceChildren();el('rightsAuthorList').replaceChildren();el('rightsAuthorStatus').textContent='';rightsGeneration++;usersEpoch++;usersCursor='';el('usersList').replaceChildren();el('invitesList').replaceChildren();input('inviteCode').value='';el('inviteCreated').hidden=true;btn('tabUsers').textContent='Пользователи';folderRightEpoch++;folderRightTarget=undefined;if(el<HTMLDialogElement>('folderRightsDialog').open)el<HTMLDialogElement>('folderRightsDialog').close();rightsJobEpoch++;rightsJobCursor='';rightsJobLastState='';el('rightsJobReviewList').replaceChildren();el('rightsJobStatus').textContent='';claimReviewEpoch++;claimReview=undefined;if(el<HTMLDialogElement>('rightsClaimDialog').open)el<HTMLDialogElement>('rightsClaimDialog').close();el('rightsClaimPossible').replaceChildren();el('rightsClaimExact').replaceChildren();el<HTMLTextAreaElement>('rightsClaimNote').value='';el('rightsExternalResults').replaceChildren();el('rightsMailStatus').textContent='';btn('tabClaims').textContent='Обращения';btn('adminNav').title='Управление';delete btn('adminNav').dataset.rightsPending;rightsTracks=[];rightsChosen.clear();rightsEditing=[];el('rightsResults').replaceChildren();el('rightsClaims').replaceChildren();el('rightsCandidates').replaceChildren();el<HTMLTextAreaElement>('rightsEvidence').value='';el<HTMLTextAreaElement>('rightsCredit').value='';if(el<HTMLDialogElement>('rightsDialog').open)el<HTMLDialogElement>('rightsDialog').close();treeReady=false;fullLibraryReady=false;treeRequest=undefined;fullLibraryRequest=undefined;groupCache.clear();library=[];auditAbort?.abort();if(auditDialog.open)auditDialog.close();auditResults=[];el('auditResults').replaceChildren();btn('auditDownload').disabled=true;}
 if(changed){if(!first)leaveStation();stationAdminEpoch++;el('stationForm').hidden=true;el('stationGenerator').hidden=true;el('stationAdminList').replaceChildren();adminSkinGeneration++;el('serverSkinGrid').replaceChildren();el('serverSkinStatus').textContent='';recordListening(false);identity=id;saved=[];el('publicLists').replaceChildren();el('personalLists').replaceChildren();el('listsCatalog').replaceChildren();el('adminLists').replaceChildren();el('listDetails').replaceChildren();el('listDetails').hidden=true;el('listEditor').hidden=true;el('editorTracks').replaceChildren();el('editorLibrary').replaceChildren();el('folderContents').replaceChildren();el('wszActionMenu').hidden=true;el('wszActionMenu').replaceChildren();input('playlistName').value='';input('editorName').value='';adminDir='.';adminSelected.clear();librarySelection.clear();moveClipboard=[];if(el<HTMLDialogElement>('duplicateDialog').open)el<HTMLDialogElement>('duplicateDialog').close();if(el<HTMLDialogElement>('zxartDialog').open)el<HTMLDialogElement>('zxartDialog').close();if(el<HTMLDialogElement>('metadataDialog').open)el<HTMLDialogElement>('metadataDialog').close();if(el<HTMLDialogElement>('appendDialog').open)el<HTMLDialogElement>('appendDialog').close();el('uploadStatus').textContent='';el('deleteStatus').textContent='';if(serviceActions.open)serviceActions.close();if(el<HTMLDialogElement>('shareDialog').open)el<HTMLDialogElement>('shareDialog').close();if(el<HTMLDialogElement>('shareListDialog').open)el<HTMLDialogElement>('shareListDialog').close();browseGeneration++;if(libraryView!=='all'){libraryView='all';el('libraryTitle').textContent='Библиотека';btn('allTracks').hidden=true}readTaste();if(active&&queue[current]&&!queue[current].file)noteRecent(queue[current])}
 identityReady=true;if(changed&&!first&&sharedToken)void loadSharedQueue();if(identity.role==='admin'){void refreshRightsSummary();void refreshUsersSummary()}void restoreSmartStation();
 if(first||changed){void loadPublicStations();applyRole();renderLibrary();renderQueue();if(oldRole==='admin'&&id.role!=='admin'&&location.pathname==='/admin')window.history.replaceState(null,'','/');routePage();await fetchSaved()}
}
async function initIdentity(){if(identityCheck||authBusy)return;identityCheck=true;const epoch=authEpoch;try{const id=await api<Identity>('me');if(epoch===authEpoch&&!authBusy)await setIdentity(id)}catch(e){if(!identityReady){identityReady=true;void restoreSmartStation();applyRole();routePage();void fetchSaved()}message(String(e))}finally{identityCheck=false}}
type RegistrationMode='disabled'|'open'|'approval'|'invite';
type RegistrationInfo={mode:RegistrationMode,captcha:boolean,emailVerification:boolean,emailAvailable:boolean};
let registrationMode:RegistrationMode='disabled',registrationCaptcha=false,registrationEmailVerify=false,captchaID='',captchaEpoch=0;
function paintRegistrationInfo(p:RegistrationInfo){
 const mode=p.mode;registrationMode=mode;registrationCaptcha=!!p.captcha&&mode!=='disabled';registrationEmailVerify=!!p.emailVerification&&mode!=='disabled';
 btn('register').hidden=mode==='disabled';el('registrationInviteLabel').hidden=mode!=='invite';
 el('registrationEmailLabel').hidden=!registrationEmailVerify;el('registrationCaptchaBox').hidden=!registrationCaptcha;
 el('registrationHint').textContent=({disabled:'Регистрация отключена.',open:'Можно создать аккаунт. Пароль от 8 символов.',approval:'Новый аккаунт должен подтвердить администратор.',invite:'Для создания аккаунта необходим одноразовый код приглашения.'})[mode]??'Регистрация недоступна.';
 if(registrationEmailVerify&&!p.emailAvailable){btn('register').hidden=true;el('registrationHint').textContent+=' SMTP временно недоступен.'}
 if(registrationCaptcha)void loadRegistrationCaptcha();else{captchaEpoch++;captchaID='';btn('register').disabled=false}
}
async function loadRegistrationCaptcha(){
 const epoch=++captchaEpoch;captchaID='';input('captchaAnswer').value='';btn('register').disabled=true;btn('captchaRefresh').disabled=true;
 el('captchaStatus').textContent='Загрузка проверки…';
 try{
  const c=await api<{id:string}>('registration/challenge','POST');
  if(epoch!==captchaEpoch||!auth.open)return;
  captchaID=c.id;el<HTMLImageElement>('captchaImage').src='/api/registration/challenge/'+encodeURIComponent(c.id)+'/image';
  el<HTMLAudioElement>('captchaAudio').src='/api/registration/challenge/'+encodeURIComponent(c.id)+'/audio';
  el('captchaStatus').textContent='';btn('register').disabled=authBusy
 }catch(e){if(epoch===captchaEpoch)el('captchaStatus').textContent=String(e)}
 finally{if(epoch===captchaEpoch)btn('captchaRefresh').disabled=false}
}
btn('captchaRefresh').onclick=()=>void loadRegistrationCaptcha();
async function refreshRegistrationInfo(){
 try{paintRegistrationInfo(await api<RegistrationInfo>('registration'))}catch(e){paintRegistrationInfo({mode:'disabled',captcha:false,emailVerification:false,emailAvailable:false});el('registrationHint').textContent='Не удалось загрузить настройки регистрации: '+String(e)}
}
async function authenticate(register:boolean){
 if(authBusy||identity.role!=='guest'||register&&(registrationMode==='disabled'||registrationCaptcha&&!captchaID))return;
 const name=input('loginName').value,password=input('loginPassword').value;
 authBusy=true;authEpoch++;btn('login').disabled=btn('register').disabled=true;
 let renew=false;
 try{
  const result=await api<Identity&{status?:string}>(register?'register':'login','POST',JSON.stringify({name,password,...(register?{invite:input('registrationInvite').value,website:input('registrationWebsite').value,email:input('registrationEmail').value,captchaID,captchaAnswer:input('captchaAnswer').value}:{})}));
  input('loginPassword').value='';input('registrationInvite').value='';input('registrationEmail').value='';
  if(result.status==='pending'){el('authError').textContent='Заявка отправлена. После подтверждения войдите с выбранным логином и паролем.';renew=registrationCaptcha;return}
  if(result.status==='email_pending'){el('authError').textContent='Проверьте почту и введите полученный код. До подтверждения вход невозможен.';el<HTMLDetailsElement>('emailVerificationPanel').open=true;renew=registrationCaptcha;return}
  auth.close();await setIdentity(result)
 }catch(e){el('authError').textContent=String(e);renew=register&&registrationCaptcha;if(!register&&String(e).includes('электронной почты'))el<HTMLDetailsElement>('emailVerificationPanel').open=true}
 finally{authBusy=false;btn('login').disabled=false;if(renew&&auth.open)void loadRegistrationCaptcha();else btn('register').disabled=registrationCaptcha&&!captchaID}
}
btn('verifyEmail').onclick=async()=>{
 if(authBusy)return;authBusy=true;btn('verifyEmail').disabled=true;
 try{const p=await api<{status:string}>('registration/verify-email','POST',JSON.stringify({code:input('emailVerificationCode').value}));input('emailVerificationCode').value='';el('authError').textContent=p.status==='pending'?'Email подтверждён. Дождитесь решения администратора.':'Email подтверждён. Теперь можно войти.'}
 catch(e){el('authError').textContent=String(e)}finally{authBusy=false;btn('verifyEmail').disabled=false}
};
btn('resendEmail').onclick=async()=>{
 if(authBusy)return;authBusy=true;btn('resendEmail').disabled=true;
 try{await api('registration/resend-email','POST',JSON.stringify({name:input('loginName').value,password:input('loginPassword').value}));el('authError').textContent='Новое письмо поставлено в очередь.'}
 catch(e){el('authError').textContent=String(e)}finally{authBusy=false;btn('resendEmail').disabled=false}
};
el<HTMLFormElement>('authForm').onsubmit=e=>{e.preventDefault();void authenticate(false)};btn('register').onclick=()=>void authenticate(true);btn('authClose').onclick=()=>auth.close();auth.addEventListener('close',()=>{captchaEpoch++;captchaID='';input('captchaAnswer').value='';input('registrationEmail').value='';input('emailVerificationCode').value='';el<HTMLAudioElement>('captchaAudio').removeAttribute('src');el<HTMLAudioElement>('captchaAudio').load()});btn('account').onclick=async()=>{if(authBusy)return;if(identity.role==='guest'){openAuth();return}authBusy=true;authEpoch++;try{await setIdentity(await api<Identity>('logout','POST'))}catch(e){message(String(e))}finally{authBusy=false}};
function routePage(){
 const wantsAdmin=location.pathname==='/admin';if(!wantsAdmin||identity.role!=='admin'){input('inviteCode').value='';el('inviteCreated').hidden=true}if(location.pathname!=='/playlists'&&!wantsAdmin)el('listEditor').hidden=true;
 if(wantsAdmin&&identityReady&&identity.role==='listener'){window.history.replaceState(null,'','/');message('Раздел доступен только администратору.')}
 renderServiceTheme();const path=location.pathname,admin=path==='/admin',lists=path==='/playlists',radio=path==='/radio',libraryPage=['/library','/favorites','/recent'].includes(path);
 if(!libraryPage){viewEpoch++;viewAbort?.abort();window.clearTimeout(searchTimer)}
 const view=path==='/favorites'?'likes':path==='/recent'?'recent':'all';
 if(libraryPage&&libraryView!==view){resetGroups();libraryView=view;select('libraryFormat').value='all';select('librarySort').value=view==='recent'?'recent':'name';folderPath='';folderPage=0;input('search').value='';input('folderSearch').value='';input('libraryGlobal').checked=view!=='all';el('libraryTitle').textContent=view==='likes'?'Избранное':view==='recent'?'Недавнее':'Библиотека';btn('allTracks').hidden=view==='all';renderLibrary()}
 el('homeHero').hidden=libraryPage;el('stationSection').hidden=libraryPage;el('homeLists').hidden=radio||libraryPage;el('libraryPanel').hidden=!libraryPage;
 el('publicPage').hidden=admin||lists;el('listsPage').hidden=!lists;el('adminPage').hidden=!admin||!identityReady;el('adminLocked').hidden=!identityReady||identity.role!=='guest';el('adminContent').hidden=!identityReady||identity.role!=='admin';
 archivePage();if(!admin&&!lists&&!libraryPage){renderPublicStations();void loadPublicStations()}if(libraryPage)void renderLibrary();if(admin&&identity.role==='admin'){showAdminTab();void fetchSaved()}else if(lists){syncPlaylistRoute();void fetchSaved()}
 for(const [id,on] of [['home',!admin&&!lists&&!radio&&!libraryPage],['radioNav',radio],['libraryNav',path==='/library'],['favoritesNav',path==='/favorites'],['recentNav',path==='/recent'],['listsNav',lists],['adminNav',admin&&identity.role==='admin']] as const){if(on)btn(id).setAttribute('aria-current','page');else btn(id).removeAttribute('aria-current')}
}
function navigate(path:string){if(location.pathname+location.search!==path){el('listEditor').hidden=true;historyAPI(path)}routePage();window.scrollTo(0,0)}
function historyAPI(path:string){window.history.pushState(null,'',path)}
window.addEventListener('popstate',()=>{el('listEditor').hidden=true;routePage()});btn('home').onclick=btn('adminBack').onclick=()=>navigate('/');btn('adminNav').onclick=()=>{if(identity.role==='admin')navigate('/admin'+(adminTab?'?tab='+adminTab:''))};btn('adminLogin').onclick=openAuth;btn('radioNav').onclick=()=>navigate('/radio');btn('libraryNav').onclick=()=>showLibrary('all');btn('favoritesNav').onclick=()=>showLibrary('likes');btn('recentNav').onclick=()=>showLibrary('recent');


function action(label:string,run:()=>void){const b=document.createElement('button');b.textContent=label;b.onclick=run;return b}
type ServiceAction={label:string,run:()=>void,disabled?:boolean,danger?:boolean};
const serviceActions=el<HTMLDialogElement>('serviceActions');let actionOpener:HTMLElement|null=null;
function showServiceActions(title:string,items:ServiceAction[]){actionOpener=document.activeElement as HTMLElement;el('serviceActionsTitle').textContent=title;const target=el('serviceActionsItems');target.replaceChildren();for(const item of items){const b=action(item.label,()=>{serviceActions.close();item.run()});b.disabled=!!item.disabled;if(item.danger)b.className='danger';target.append(b)}if(!serviceActions.open)serviceActions.showModal()}
btn('serviceActionsClose').onclick=()=>serviceActions.close();serviceActions.onclose=()=>{if(actionOpener?.isConnected)actionOpener.focus({preventScroll:true})};
document.addEventListener('click',e=>{for(const d of Array.from(document.querySelectorAll<HTMLDetailsElement>('#service .admin-dropdown[open]')))if(!d.contains(e.target as Node)||(e.target as HTMLElement).closest('button'))d.open=false});
function infoRow(name:string,detail:string){const r=document.createElement('div');r.className='catalog-row';const info=document.createElement('div');info.className='info';const title=document.createElement('strong');title.textContent=name;const sub=document.createElement('small');sub.textContent=detail;info.append(title,sub);r.append(info);return r}
let publicPage=0,adminPage=0;const PAGE=24;
function tracksFor(p:Playlist){return resolveIDs(p.ids)}
let displayedPlaylist:{name:string,scope:Playlist['scope']}|undefined,detailQuery='',detailRows:VirtualRows|undefined,detailTracks:Track[]=[];
let playlistLayout:'cards'|'rows'='cards';try{if(localStorage.getItem('runeamp-playlist-layout')==='rows')playlistLayout='rows'}catch{}
function details(p:Playlist){navigate(playlistURL(p))}
let detailEpoch=0;
async function syncPlaylistRoute(){
 const epoch=++detailEpoch;
 if(location.pathname!=='/playlists')return;
 const key=playlistKey(location.search),d=el('listDetails');el('listsOverview').hidden=!!key;d.hidden=!key;
 if(!key){displayedPlaylist=undefined;detailQuery='';d.replaceChildren();detailRows=undefined;return}
 const p=saved.find(x=>x.name===key.name&&x.scope===key.scope);
 if(!p){displayedPlaylist=undefined;d.replaceChildren(action('← Все плейлисты',()=>navigate('/playlists')),document.createTextNode(' Загрузка или плейлист недоступен.'));detailRows=undefined;return}
 const same=displayedPlaylist?.name===p.name&&displayedPlaylist.scope===p.scope;
 if(!same){detailQuery='';detailRows=undefined;detailTracks=[];d.textContent='Загрузка плейлиста…'}
 displayedPlaylist={name:p.name,scope:p.scope};
 try{const ts=await tracksFor(p);if(epoch!==detailEpoch||location.pathname!=='/playlists'||playlistKey(location.search)?.name!==p.name||playlistKey(location.search)?.scope!==p.scope)return;detailTracks=ts}catch(e){if(epoch===detailEpoch)message(String(e));return}

 const countText=detailTracks.length.toLocaleString('ru-RU')+' доступных из '+p.ids.length.toLocaleString('ru-RU')+' композиций';
 if(same&&detailRows&&d.querySelector('.detail-meta')){d.querySelector('.detail-meta')!.textContent=countText;renderDetailTracks();return}
 d.replaceChildren();const back=action('← Все плейлисты',()=>navigate('/playlists'));back.className='detail-back';d.append(back);
 const header=document.createElement('div');header.className='playlist-detail-header';header.append(playlistCover(p));
 const info=document.createElement('div');info.className='playlist-detail-info';const scope=document.createElement('small');scope.textContent=p.scope==='personal'?'Личный плейлист':'Публичная подборка';const h=document.createElement('h2');h.textContent=p.name;const meta=document.createElement('p');meta.className='detail-meta';meta.textContent=countText;
 const actions=document.createElement('div');actions.className='playlist-actions';const play=action('▶ Слушать',()=>startRadio(detailTracks,false));play.className='primary';actions.append(play,action('Перемешать',()=>startRadio(detailTracks,true)),action('+ В очередь',()=>add(detailTracks)),action('Поделиться',()=>sharePlaylist(p)));
 if(identity.role!=='guest')actions.append(action('Копировать',()=>copyPlaylist(p)));if(canEditPlaylist(p)){actions.append(action('Изменить',()=>openEditor(p)),action('Переименовать',()=>void renameList(p)));const del=action('Удалить',()=>void eraseList(p));del.className='danger';actions.append(del)}
 info.append(scope,h,meta,actions);header.append(info);d.append(header);
 const toolbar=document.createElement('div');toolbar.className='tools detail-toolbar';const search=document.createElement('input');search.type='search';search.id='detailSearch';search.placeholder='Поиск в плейлисте';search.setAttribute('aria-label','Поиск в плейлисте');search.value=detailQuery;search.oninput=()=>{detailQuery=search.value;renderDetailTracks(true)};
 const count=document.createElement('span');count.id='detailCount';toolbar.append(search,count);d.append(toolbar);
 const list=document.createElement('div');list.className='folder-contents';list.id='detailTracks';list.tabIndex=0;list.setAttribute('aria-label','Композиции плейлиста');d.append(list);detailRows=new VirtualRows(list,64);renderDetailTracks();
}
function renderDetailTracks(reset=false){if(!detailRows)return;const q=detailQuery.trim().toLocaleLowerCase(),ts=detailTracks.filter(t=>!q||(t.name+' '+t.path).toLocaleLowerCase().includes(q));el('detailCount').textContent=ts.length.toLocaleString('ru-RU')+' треков';if(reset)el('detailTracks').scrollTop=0;detailRows.set(ts.length,i=>row(ts[i],i,false));if(!ts.length)el('detailTracks').textContent='Композиции не найдены.'}
function playlistCard(p:Playlist,compact=false){
 const card=document.createElement('article');card.className='playlist-card'+(compact?' compact':'');card.dataset.scope=p.scope??'public';
 const open=action('',()=>details(p));open.className='playlist-open';open.setAttribute('aria-label','Открыть '+p.name);open.append(playlistCover(p));
 const info=document.createElement('span');info.className='playlist-card-info';const title=document.createElement('strong');title.textContent=p.name;const meta=document.createElement('small');meta.textContent=p.ids.length.toLocaleString('ru-RU')+' треков · '+(p.scope==='personal'?'Личный':'Публичный');info.append(title,meta);open.append(info);
 const tools=document.createElement('div');tools.className='playlist-card-actions';const play=action('▶',()=>void loadRadio(()=>tracksFor(p),ts=>startRadio(ts,false)));play.title='Слушать';play.setAttribute('aria-label','Слушать '+p.name);const enqueue=action('+',()=>void loadRadio(()=>tracksFor(p),add));enqueue.title='В очередь';enqueue.setAttribute('aria-label','В очередь '+p.name);const share=action('↗',()=>sharePlaylist(p));share.title='Поделиться';share.setAttribute('aria-label','Поделиться '+p.name);tools.append(play,enqueue,share);
 if(identity.role!=='guest'){
  const more=action('⋯',()=>{const items:ServiceAction[]=[];
   if(canEditPlaylist(p))items.push({label:'Изменить',run:()=>{details(p);openEditor(p)}},{label:'Переименовать',run:()=>void renameList(p)});
   items.push({label:'Копировать',run:()=>copyPlaylist(p)});
   if(canEditPlaylist(p))items.push({label:'Удалить',run:()=>void eraseList(p),danger:true});
   showServiceActions(p.name,items)
  });more.className='playlist-more';more.title='Действия с плейлистом';more.setAttribute('aria-label','Действия: '+p.name);tools.append(more)
 }
 card.append(open,tools);return card
}
async function eraseList(p:Playlist){if(identity.role==='guest'||(p.scope==='public'&&identity.role!=='admin')||!confirm('Удалить плейлист «'+p.name+'»?'))return;try{await api((p.scope==='public'?'playlists':'personal-playlists')+'?name='+encodeURIComponent(p.name),'DELETE');if(location.pathname==='/playlists'&&playlistKey(location.search)?.name===p.name&&playlistKey(location.search)?.scope===p.scope)navigate('/playlists');await fetchSaved();message('Плейлист удалён')}catch(e){message(String(e))}}
function renderLists(){const home=el('publicLists');home.replaceChildren();for(const p of saved.filter(p=>p.scope==='public').slice(0,6)){home.append(playlistCard(p))}if(!home.children.length){const empty=document.createElement('p');empty.className='playlist-empty';empty.textContent='Пока нет публичных подборок.';home.append(empty)}
 const own=el('personalLists');own.replaceChildren();if(identity.role!=='guest'){for(const p of saved.filter(p=>p.scope==='personal').slice(0,6))own.append(playlistCard(p));if(!own.children.length){const empty=document.createElement('p');empty.className='playlist-empty';empty.textContent='Создай плейлист или сохрани очередь из проигрывателя — она появится здесь.';own.append(empty)}}
 for(const admin of [false,true]){if(admin&&identity.role!=='admin'){el('adminLists').replaceChildren();continue}const q=input(admin?'adminListsSearch':'listsSearch').value.trim().toLowerCase(),scope=admin?'public':select('listsScope').value;const items=saved.filter(p=>(scope==='all'||p.scope===scope)&&p.name.toLowerCase().includes(q));const pages=Math.max(1,Math.ceil(items.length/PAGE));const page=Math.min(pages-1,admin?adminPage:publicPage);if(admin)adminPage=page;else publicPage=page;const target=el(admin?'adminLists':'listsCatalog');target.replaceChildren();if(!admin){target.classList.toggle('compact',playlistLayout==='rows');btn('listsCards').setAttribute('aria-pressed',String(playlistLayout==='cards'));btn('listsRows').setAttribute('aria-pressed',String(playlistLayout==='rows'));el('listsPagination').hidden=pages===1}for(const p of items.slice(page*PAGE,(page+1)*PAGE)){if(admin){const r=infoRow(p.name,'Публичный · '+p.ids.length+' треков');r.prepend(playlistCover(p));r.append(action('Изменить',()=>openEditor(p)),action('⋯',()=>showServiceActions(p.name,[{label:'Удалить',run:()=>void eraseList(p),danger:true}])));target.append(r)}else target.append(playlistCard(p,playlistLayout==='rows'))}if(!items.length)target.textContent='Плейлисты не найдены';el(admin?'adminListsCount':'listsPageCount').textContent=(page+1)+' / '+pages+' · '+items.length;btn(admin?'adminListsPrev':'listsPrev').disabled=page===0;btn(admin?'adminListsNext':'listsNext').disabled=page>=pages-1}
}
for(const [id,layout] of [['listsCards','cards'],['listsRows','rows']] as const)btn(id).onclick=()=>{playlistLayout=layout;try{localStorage.setItem('runeamp-playlist-layout',layout)}catch{}renderLists()};
input('listsSearch').oninput=()=>{publicPage=0;renderLists()};select('listsScope').onchange=()=>{publicPage=0;renderLists()};input('adminListsSearch').oninput=()=>{adminPage=0;renderLists()};
btn('listsPrev').onclick=()=>{publicPage--;renderLists()};btn('listsNext').onclick=()=>{publicPage++;renderLists()};btn('adminListsPrev').onclick=()=>{adminPage--;renderLists()};btn('adminListsNext').onclick=()=>{adminPage++;renderLists()};
btn('listsNav').onclick=()=>{select('listsScope').value=identity.role==='guest'?'public':'all';navigate('/playlists')};btn('allLists').onclick=()=>{select('listsScope').value='public';navigate('/playlists')};btn('myLists').onclick=()=>{if(identity.role==='guest')return;select('listsScope').value='personal';navigate('/playlists')};btn('listsBack').onclick=()=>navigate('/');btn('playerLists').onclick=()=>{showPlayer(false);navigate('/playlists')};
async function renameList(p:Playlist){
 if(!canEditPlaylist(p))return;
 const name=prompt('Новое название плейлиста',p.name)?.trim();if(!name||name===p.name)return;
 if(new TextEncoder().encode(name).length>120){message('Слишком длинное название');return}
 if(saved.some(x=>x.scope===p.scope&&x.name===name)){message('Плейлист с таким названием уже существует');return}
 const owner=identity;try{await api(p.scope==='public'?'playlists':'personal-playlists','PATCH',JSON.stringify({oldName:p.name,name}));if(owner!==identity)return;await fetchSaved();if(owner!==identity)return;details({...p,name});message('Плейлист переименован')}catch(e){message(String(e))}
}
function copyPlaylist(p:Playlist){if(identity.role==='guest')return;navigate('/playlists');openEditor(undefined,p.ids.slice());input('editorName').value=p.name+' — копия'}
function canEditPlaylist(p:Playlist){return identity.role==='admin'||(identity.role==='listener'&&p.scope==='personal')}
let editorIDs:string[]=[],editorOriginal:string|undefined,editorFolder='',editorFolderPage=0;
let editorScope:'public'|'personal'='personal';
const editorAvailableSelection=new MultiSelection(),editorMemberSelection=new MultiSelection();
let editorMemberIndices:number[]=[];
let editorDrag:{kind:'available'|'members',keys:string[]}|undefined;
function moveEditorMembers(keys:readonly string[],before:number){
 const chosen=new Set(keys.map(Number));if(chosen.has(before))return;
 const moving=editorIDs.filter((_,i)=>chosen.has(i)),rest=editorIDs.filter((_,i)=>!chosen.has(i));
 const at=Math.max(0,Math.min(rest.length,before-[...chosen].filter(i=>i<before).length));
 editorIDs=rest.slice(0,at).concat(moving,rest.slice(at));editorMemberSelection.clear();renderEditor();
}
function bindEditorDrag(r:HTMLElement,key:string,kind:'available'|'members',selection:MultiSelection){
 r.draggable=true;r.ondragstart=e=>{editorDrag={kind,keys:selection.ids.has(key)?(kind==='available'?editorAvailableKeys():editorMemberKeys()).filter(k=>selection.ids.has(k)):[key]};e.dataTransfer?.setData('text/plain','RuneAmp playlist');if(e.dataTransfer)e.dataTransfer.effectAllowed=kind==='available'?'copy':'move'};
 r.ondragend=()=>{editorDrag=undefined};
 if(kind==='members'){r.ondragover=e=>{if(editorDrag)e.preventDefault()};r.ondrop=e=>{if(!editorDrag)return;e.preventDefault();e.stopPropagation();const d=editorDrag;editorDrag=undefined;if(d.kind==='available')addEditorIDs(d.keys);else moveEditorMembers(d.keys,Number(key))}}
}

function editorAvailableKeys(){const known=new Set(editorIDs);return editorMatches.filter(t=>!known.has(t.id)).map(t=>t.id)}
function editorMemberKeys(){return editorMemberIndices.map(String)}
function updateEditorSelection(){
 paintSelection(el('editorLibrary'),editorAvailableSelection);paintSelection(el('editorTracks'),editorMemberSelection);
 const n=editorAvailableSelection.ids.size,m=editorMemberSelection.ids.size;
 btn('editorAddSelected').textContent='Добавить выбранные ('+n+')';btn('editorAddSelected').disabled=!n;
 btn('editorRemoveSelected').textContent='Удалить выбранные ('+m+')';btn('editorRemoveSelected').disabled=!m;btn('editorMoveTop').disabled=btn('editorMoveBottom').disabled=!m;
}
function addEditorIDs(ids:readonly string[]){const known=new Set(editorIDs);for(const id of ids)if(!known.has(id)){editorIDs.push(id);known.add(id)}editorAvailableSelection.clear();renderEditor()}
function bindEditorRow(r:HTMLElement,key:string,selection:MultiSelection,keys:()=>string[]){
 bindSelectionRow(r,key,selection,keys,updateEditorSelection);
 r.onclick=e=>{if(!(e.target as HTMLElement).closest('button,input')){selection.click(key,keys(),matchMedia('(pointer:coarse)').matches&&selection.ids.size?{ctrlKey:true}:e);updateEditorSelection()}};
}
let editorMatches:Track[]=[];const editorExpanded=new Set<string>(),editorLimits=new Map<string,number>();
const editorLibraryRows=new VirtualRows(el('editorLibrary'),64),editorTrackRows=new VirtualRows(el('editorTracks'),64);
function openEditor(p?:Playlist,ids:string[]=[]){
 if(identity.role==='guest'||(p&&!canEditPlaylist(p)))return;
 const adminPage=location.pathname==='/admin';
 if(adminPage&&identity.role!=='admin')return;
 const target=el(adminPage?'adminPlaylistTab':'listsPage');
 target.append(el('listEditor'));
 editorScope=p?.scope==='public'||(adminPage&&!p)?'public':'personal';
 select('editorScope').value=editorScope;select('editorScope').hidden=identity.role!=='admin'||!!p||adminPage;editorAvailableSelection.clear();editorMemberSelection.clear();
 editorOriginal=p?.name;editorIDs=[...(p?.ids??ids)];
 input('editorName').value=p?.name??'';input('editorName').readOnly=!!p;
 editorFolder='';editorFolderPage=0;editorExpanded.clear();editorLimits.clear();
 for(const id of ['editorSearch','editorFolderSearch','editorTrackSearch'])input(id).value='';
 input('editorGlobal').checked=false;select('editorSearchScope').value='recursive';
 select('editorFormat').replaceChildren(new Option('Все форматы','all'),...[...new Set(library.map(t=>t.format))].sort().map(f=>new Option(f.toUpperCase(),f)));
 el('editorLibrary').scrollTop=el('editorTracks').scrollTop=0;el('listEditor').hidden=false;renderEditor();el('listEditor').scrollIntoView({block:'nearest'});void ensureFullLibrary().then(()=>{if(!el('listEditor').hidden){const f=select('editorFormat'),v=f.value;f.replaceChildren(new Option('Все форматы','all'),...[...new Set(library.map(t=>t.format))].sort().map(x=>new Option(x.toUpperCase(),x)));if(Array.from(f.options).some(o=>o.value===v))f.value=v;renderEditor()}}).catch(e=>message(String(e)));
}
function editorBrowse(path:string){
 editorFolder=path;editorFolderPage=0;input('editorFolderSearch').value='';input('editorGlobal').checked=false;input('editorSearch').value='';select('editorFormat').value='all';
 revealFolder(path,editorExpanded,editorLimits,n=>n.counts.all);el('editorLibrary').scrollTop=0;renderEditor();
}
function renderEditorFolders(){
 while(editorFolder&&!folderIndex.has(editorFolder))editorFolder=editorFolder.includes('/')?editorFolder.slice(0,editorFolder.lastIndexOf('/')):'';
 const global=input('editorGlobal').checked;renderPath('editorCrumbs',editorFolder,global,editorBrowse);btn('editorUp').disabled=!editorFolder;
 renderFolderTree({grid:'editorFolders',search:'editorFolderSearch',pages:'editorFolderPages',pageInfo:'editorFolderPage',prev:'editorFolderPrev',next:'editorFolderNext',current:editorFolder,global,expanded:editorExpanded,limits:editorLimits,page:editorFolderPage,setPage:n=>editorFolderPage=n,count:n=>n.counts.all,direct:n=>n.direct.all,browse:editorBrowse,render:renderEditorFolders,folderDrag:path=>{editorDrag={kind:'available',keys:filterLibrary(library,{query:'',source:'all',folder:path,recursive:true,format:'all',sort:'name'}).map(t=>t.id)}},folderActions:path=>{const ts=filterLibrary(library,{query:'',source:'all',folder:path,recursive:true,format:'all',sort:'name'});showServiceActions(path||'Корень',[{label:'Добавить папку и подпапки · '+ts.length,run:()=>addEditorIDs(ts.map(t=>t.id))}])}});
}
function renderEditor(){
 renderEditorFolders();
 const global=input('editorGlobal').checked,query=input('editorSearch').value;select('editorSearchScope').disabled=global;
 editorMatches=filterLibrary(library,{query,source:'all',folder:global?'':editorFolder,recursive:global||(!!query.trim()&&select('editorSearchScope').value==='recursive'),format:select('editorFormat').value,sort:'name'});
 const known=new Set(editorIDs),byId=new Map(library.map(t=>[t.id,t]));const matching=new Set(editorAvailableKeys());for(const id of editorAvailableSelection.ids)if(!matching.has(id)||known.has(id))editorAvailableSelection.ids.delete(id);
 const available=editorMatches.reduce((n,t)=>n+Number(!known.has(t.id)),0);
 el('editorMatchCount').textContent=editorMatches.length+' найдено · '+available+' новых';btn('editorAddMatches').disabled=!available;
 editorLibraryRows.set(editorMatches.length,i=>{
  const t=editorMatches[i],r=infoRow(t.name,[t.title,t.author,t.path,t.format.toUpperCase()].filter(Boolean).join(' · '));
  const add=action(known.has(t.id)?'✓':'+',()=>{if(!known.has(t.id)){editorIDs.push(t.id);renderEditor()}});add.title=known.has(t.id)?'Уже в плейлисте':'Добавить в плейлист';add.disabled=known.has(t.id);r.append(add);if(!known.has(t.id)){bindEditorRow(r,t.id,editorAvailableSelection,editorAvailableKeys);bindEditorDrag(r,t.id,'available',editorAvailableSelection)}return r;
 });
 if(!editorMatches.length)el('editorLibrary').textContent=(!global&&!query&&select('editorFormat').value==='all')?'В этой папке нет музыкальных файлов. Выберите вложенный каталог в дереве.':'Ничего не найдено. Проверьте фильтры.';
 const q=input('editorTrackSearch').value.trim().toLocaleLowerCase();
 const indices=editorIDs.map((_,i)=>i).filter(i=>{const t=resolveSongTrack(byId,editorIDs[i]);return !q||[t?.name,t?.path,t?.title,t?.author,t?.group,t?.year,t?.platform,t?.chip,t?.format,editorIDs[i]].join(' ').toLocaleLowerCase().includes(q)});
 editorMemberIndices=indices;const memberKeys=new Set(editorMemberKeys());for(const id of editorMemberSelection.ids)if(!memberKeys.has(id))editorMemberSelection.ids.delete(id);
 editorTrackRows.set(indices.length,j=>{
  const i=indices[j],id=editorIDs[i],t=resolveSongTrack(byId,id),r=infoRow((i+1)+'. '+(t?.name||'Недоступный трек'),[t?.author,t?.path??id].filter(Boolean).join(' · '));
  const move=(d:number)=>{const j=i+d;if(j<0||j>=editorIDs.length)return;[editorIDs[i],editorIDs[j]]=[editorIDs[j],editorIDs[i]];editorMemberSelection.clear();renderEditor()};
  const up=action('↑',()=>move(-1)),down=action('↓',()=>move(1)),remove=action('×',()=>{editorIDs.splice(i,1);editorMemberSelection.clear();renderEditor()});
  up.disabled=i===0;down.disabled=i===editorIDs.length-1;up.title='На одну позицию вверх';down.title='На одну позицию вниз';remove.title='Удалить из плейлиста';r.append(up,down,remove);bindEditorRow(r,String(i),editorMemberSelection,editorMemberKeys);bindEditorDrag(r,String(i),'members',editorMemberSelection);return r;
 });
 if(!indices.length)el('editorTracks').textContent=q?'Ничего не найдено':'Добавьте треки из библиотеки';
 el('editorTrackCount').textContent=indices.length+' / '+editorIDs.length+' треков';
 el('editorTitle').textContent='Редактор плейлиста · '+editorIDs.length+' треков';updateEditorSelection();
}
btn('editorReset').onclick=()=>{select('editorSearchScope').value='recursive';input('editorSearch').value='';select('editorFormat').value='all';input('editorGlobal').checked=false;renderEditor()};
btn('libraryReset').onclick=()=>{select('librarySearchScope').value='recursive';resetGroups();input('search').value='';select('libraryFormat').value='all';input('libraryGlobal').checked=false;renderLibrary()};
input('editorSearch').oninput=()=>{el('editorLibrary').scrollTop=0;renderEditor()};
input('editorTrackSearch').oninput=()=>{el('editorTracks').scrollTop=0;renderEditor()};
input('editorFolderSearch').oninput=()=>{editorFolderPage=0;renderEditorFolders()};
select('editorSearchScope').onchange=select('editorFormat').onchange=input('editorGlobal').onchange=()=>{el('editorLibrary').scrollTop=0;renderEditor()};
btn('editorUp').onclick=()=>editorBrowse(editorFolder.includes('/')?editorFolder.slice(0,editorFolder.lastIndexOf('/')):'');
btn('editorFolderPrev').onclick=()=>{editorFolderPage--;renderEditorFolders()};btn('editorFolderNext').onclick=()=>{editorFolderPage++;renderEditorFolders()};
btn('editorAddMatches').onclick=()=>{const known=new Set(editorIDs),fresh=editorMatches.filter(t=>!known.has(t.id));if(fresh.length>500&&!confirm('Добавить '+fresh.length+' композиций в плейлист?'))return;for(const t of fresh){if(!known.has(t.id)){editorIDs.push(t.id);known.add(t.id)}}renderEditor()};
el('editorTracks').ondragover=e=>{if(editorDrag)e.preventDefault()};
el('editorTracks').ondrop=e=>{if(!editorDrag)return;e.preventDefault();const d=editorDrag;editorDrag=undefined;if(d.kind==='available')addEditorIDs(d.keys);else moveEditorMembers(d.keys,editorIDs.length)};
bindSelectionKeys(el('editorLibrary'),editorAvailableSelection,editorAvailableKeys,updateEditorSelection);
bindSelectionKeys(el('editorTracks'),editorMemberSelection,editorMemberKeys,updateEditorSelection);
btn('editorAddSelected').onclick=()=>addEditorIDs(editorMatches.filter(t=>editorAvailableSelection.ids.has(t.id)).map(t=>t.id));
btn('editorMoveTop').onclick=()=>{const keys=[...editorMemberSelection.ids];const chosen=new Set(keys.map(Number));editorIDs=editorIDs.filter((_,i)=>chosen.has(i)).concat(editorIDs.filter((_,i)=>!chosen.has(i)));editorMemberSelection.clear();renderEditor()};
btn('editorMoveBottom').onclick=()=>{const chosen=new Set([...editorMemberSelection.ids].map(Number));editorIDs=editorIDs.filter((_,i)=>!chosen.has(i)).concat(editorIDs.filter((_,i)=>chosen.has(i)));editorMemberSelection.clear();renderEditor()};
btn('editorRemoveSelected').onclick=()=>{editorIDs=editorIDs.filter((_,i)=>!editorMemberSelection.ids.has(String(i)));editorMemberSelection.clear();renderEditor()};
btn('editorSelectAvailable').onclick=()=>{const known=new Set(editorIDs);editorAvailableSelection.all(editorMatches.filter(t=>!known.has(t.id)).map(t=>t.id));updateEditorSelection()};
btn('editorSelectMembers').onclick=()=>{editorMemberSelection.all(editorMemberKeys());updateEditorSelection()};
btn('userNewList').onclick=()=>openEditor();btn('newList').onclick=()=>openEditor();btn('editorCancel').onclick=()=>{el('listEditor').hidden=true};
btn('editorSave').onclick=async()=>{if(identity.role==='guest')return;const scope=editorOriginal?editorScope:select('editorScope').value==='public'?'public':'personal';if(scope==='public'&&identity.role!=='admin')return;const name=input('editorName').value.trim();if(!name){message('Введите название');return}if(!editorOriginal&&saved.some(p=>p.scope===scope&&p.name===name)&&!confirm('Заменить существующий плейлист?'))return;btn('editorSave').disabled=true;const owner=identity;try{await api(scope==='public'?'playlists':'personal-playlists','PUT',JSON.stringify({name,ids:editorIDs}));if(owner!==identity)return;await fetchSaved();el('listEditor').hidden=true;message('Плейлист сохранён')}catch(e){message(String(e))}finally{btn('editorSave').disabled=false}};
type FolderEntry={name:string,path:string,directory:boolean,format?:string,size?:number,indexed:boolean,music:boolean};
let adminFolderTracks:Track[]=[],writable=false,browseGeneration=0,adminDir='.',adminTab='library',adminAnchor='',adminEntries:FolderEntry[]=[],adminSelected=new Map<string,{source:string,entry:FolderEntry}>(),moveClipboard:{source:string,entry:FolderEntry}[]=[],fileBusy=false;
function showAdminTab(){const v=new URLSearchParams(location.search).get('tab');adminTab=v&&['library','playlists','stations','skins','themes','rights','claims','users'].includes(v)?v:'library';for(const [name,id,tab] of [['library','adminLibrary','tabLibrary'],['playlists','adminPlaylistTab','tabLists'],['stations','adminStations','tabStations'],['skins','adminSkins','tabSkins'],['themes','adminThemes','tabThemes'],['rights','adminMusicAccess','tabRights'],['claims','adminClaims','tabClaims'],['users','adminUsers','tabUsers']]){el(id).hidden=adminTab!==name;btn(tab).setAttribute('aria-selected',String(adminTab===name));if(adminTab===name)btn(tab).setAttribute('aria-current','page');else btn(tab).removeAttribute('aria-current');btn(tab).setAttribute('aria-controls',id)}if(adminTab!=='users'){input('inviteCode').value='';el('inviteCreated').hidden=true}if(adminTab==='library')void browseFolder();if(adminTab==='stations')void loadAdminStations();if(adminTab==='skins')void loadAdminSkins();if(adminTab==='themes')void loadAdminThemes();if(adminTab==='rights')void loadMusicAccess();if(adminTab==='claims')void loadRightsClaims();if(adminTab==='users')void loadUsersPage()}
for(const [id,name] of [['tabLibrary','library'],['tabLists','playlists'],['tabStations','stations'],['tabSkins','skins'],['tabThemes','themes'],['tabRights','rights'],['tabClaims','claims'],['tabUsers','users']])btn(id).onclick=()=>{adminTab=name;navigate('/admin?tab='+name)};
type AdminTheme={id:string,name:string};
let themeBusy=false;
async function loadAdminThemes(){
 if(identity.role!=='admin')return;const target=el('themeList');
 try{const [themes,active]=await Promise.all([api<AdminTheme[]>('admin/themes'),api<ServiceTheme>('theme')]);if(identity.role!=='admin')return;target.replaceChildren();
 for(const t of themes){const r=infoRow(t.name,t.id===active.id?'Активная тема':t.id==='default'?'Встроенная, защищена от удаления':'Загруженная тема');const apply=action(t.id===active.id?'Применена':'Применить',()=>void changeTheme(t.id));apply.disabled=t.id===active.id||themeBusy;r.append(apply);
 if(t.id!=='default'){const del=action('Удалить',()=>{if(confirm('Удалить тему «'+t.name+'»?'))void changeTheme(t.id,true)});del.className='danger';del.disabled=themeBusy;r.append(del)}target.append(r)}
 }catch(e){el('themeStatus').textContent=String(e)}
}
async function changeTheme(id:string,remove=false){
 if(themeBusy||identity.role!=='admin')return;themeBusy=true;btn('uploadTheme').disabled=btn('resetTheme').disabled=true;
 try{if(remove)await api('admin/themes/'+encodeURIComponent(id),'DELETE');else await api('admin/themes/active','PUT',JSON.stringify({id}));await loadServiceTheme();el('themeStatus').textContent=remove?'Тема удалена':id==='default'?'Заводская тема восстановлена':'Тема применена. Откройте музыкальный раздел для просмотра.'}catch(e){el('themeStatus').textContent=String(e)}finally{themeBusy=false;btn('uploadTheme').disabled=btn('resetTheme').disabled=false;await loadAdminThemes()}
}
btn('resetTheme').onclick=()=>void changeTheme('default');btn('uploadTheme').onclick=()=>input('themeFile').click();
input('themeFile').onchange=async()=>{const f=input('themeFile').files?.[0];input('themeFile').value='';if(!f||themeBusy||identity.role!=='admin')return;themeBusy=true;btn('uploadTheme').disabled=btn('resetTheme').disabled=true;try{const form=new FormData();form.append('file',f);await api('admin/themes','POST',form);el('themeStatus').textContent='Тема проверена и загружена. Для активации нажмите «Применить».'}catch(e){el('themeStatus').textContent=String(e)}finally{themeBusy=false;btn('uploadTheme').disabled=btn('resetTheme').disabled=false;await loadAdminThemes()}};
function adminKey(source:string,p:string){return source+'\0'+p}
type AdminSelection={source:string,entry:FolderEntry};
function adminSelectionCount(items:AdminSelection[]){
 const dirs=new Set(items.filter(x=>x.entry.directory).map(x=>adminKey(x.source,x.entry.path)));
 return items.reduce((n,x)=>{
  for(let p=parentDir(x.entry.path);;p=parentDir(p)){if(dirs.has(adminKey(x.source,p)))return n;if(p==='.')break}
  return n+(x.entry.directory?(folderIndex.get(x.entry.path)?.counts[x.source]??0):x.entry.indexed?1:0)
 },0)
}
async function resolveAdminSelection(items:AdminSelection[]){
 return api<Track[]>('admin/library/paths','POST',JSON.stringify(items.map(x=>({source:x.source,path:x.entry.path,directory:x.entry.directory}))))
}
async function withAdminTracks(items:AdminSelection[],run:(ts:Track[])=>void){
 const owner=identity;try{const ts=await resolveAdminSelection(items);if(owner===identity)run(ts)}catch(e){message(String(e))}
}
function updateFileTools(){const source=select('browseSource').value;const can=writable&&!fileBusy&&!archiveID&&identity.role==='admin';select('browseSource').disabled=fileBusy;btn('adminUp').disabled=fileBusy||adminDir==='.';btn('browseRefresh').disabled=fileBusy;for(const id of ['mkdir','upload'])btn(id).disabled=!can;el('dropHint').hidden=!can;btn('pasteEntries').hidden=!moveClipboard.length;btn('pasteEntries').disabled=!can||moveClipboard.some(x=>x.source!==source);btn('cancelMove').hidden=!moveClipboard.length;const n=adminSelected.size;el('adminBulk').hidden=!n;el('selectedEntries').textContent=n+' выбрано';btn('clearEntries').disabled=!n;const trackCount=adminSelectionCount([...adminSelected.values()]);el('selectedEntries').textContent=n+' выбрано · '+trackCount+' треков';const hasTracks=trackCount>0;btn('adminEditMetadata').disabled=!hasTracks||trackCount>10000||fileBusy;btn('adminEditRights').disabled=!hasTracks||trackCount>1000||fileBusy;btn('sendEntries').disabled=!hasTracks||fileBusy;btn('queueEntries').disabled=!hasTracks||fileBusy;for(const id of ['cutEntries','deleteEntries'])btn(id).disabled=!can||!n||[...adminSelected.values()].some(x=>x.source!==source)}
function openAdminDir(dir:string){if(fileBusy)return;adminDir=dir;adminAnchor='';input('adminFileSearch').value='';void browseFolder()}
function visibleEntries(){const q=input('adminFileSearch').value.trim().toLowerCase(),sort=select('adminFileSort').value;return adminEntries.filter(e=>e.name.toLowerCase().includes(q)).sort((a,b)=>Number(b.directory)-Number(a.directory)||(sort==='size'?(b.size??0)-(a.size??0):sort==='type'?(a.format??'').localeCompare(b.format??''):0)||a.name.localeCompare(b.name,undefined,{numeric:true}))}
const adminFileRows=new VirtualRows(el('folderContents'),56);
function renderAdminEntries(){
 const source=select('browseSource').value,target=el('folderContents'),list=visibleEntries(),trackByPath=new Map(adminFolderTracks.filter(t=>t.source===source).map(t=>[t.path,t])),can=writable&&!fileBusy;
 const up=adminDir!=='.'?1:0;
 adminFileRows.set(list.length+up,i=>{
  if(up&&i===0){const b=action('..  На уровень выше',()=>openAdminDir(parentDir(adminDir)));b.className='admin-parent';b.disabled=fileBusy;return b}
  const e=list[i-up],r=document.createElement('div');r.className='admin-file-row';const key=adminKey(source,e.path),check=document.createElement('input');check.type='checkbox';check.checked=adminSelected.has(key);check.disabled=fileBusy;check.setAttribute('aria-label','Выбрать '+e.name);r.classList.toggle('selected',check.checked);
  check.onclick=ev=>{const start=list.findIndex(x=>adminKey(source,x.path)===adminAnchor),end=i-up,group=ev.shiftKey&&start>=0?list.slice(Math.min(start,end),Math.max(start,end)+1):[e];for(const entry of group){const k=adminKey(source,entry.path);if(check.checked)adminSelected.set(k,{source,entry});else adminSelected.delete(k)}adminAnchor=key;if(group.length>1)renderAdminEntries();else{r.classList.toggle('selected',check.checked);updateFileTools();updateAdminCheck()}};
  const name=document.createElement('div');name.className='admin-file-name';const icon=document.createElement('span');icon.className=e.directory?'folder-glyph':'admin-music-glyph';icon.textContent=e.directory?'':e.music?'♫':'◇';icon.setAttribute('aria-hidden','true');const t=trackByPath.get(e.path),open=()=>{if(fileBusy)return;if(e.directory)openAdminDir(e.path);else if(t){add([t]);void playAt(queue.findIndex(x=>x.id===t.id))}};
  const title=action(e.name,open);title.className='admin-filename';title.disabled=fileBusy||(!e.directory&&!t);title.title=e.path;name.append(icon,title);
  const type=document.createElement('span');type.className='admin-file-type';type.textContent=e.directory?'Папка':e.music?(e.format??'').toUpperCase():'Файл';
  const size=document.createElement('span');size.className='admin-file-size';size.textContent=e.directory?'—':(e.size??0)>=1048576?((e.size??0)/1048576).toFixed(1)+' МиБ':Math.round((e.size??0)/1024)+' КиБ';
  const tools=document.createElement('div');tools.className='admin-file-actions';
  if(t){const play=action('▶',open);play.title='Слушать';play.disabled=fileBusy;tools.append(play)}
  const more=action('⋯',()=>showServiceActions(e.name,[
   ...(e.directory?[{label:'Открыть папку',run:open,disabled:fileBusy}]:t?[{label:'Воспроизвести',run:open,disabled:fileBusy}]:[]),
   {label:'В очередь',run:()=>void withAdminTracks([{source,entry:e}],add),disabled:fileBusy||(!e.directory&&!e.indexed)},
   {label:'В плейлист',run:()=>void withAdminTracks([{source,entry:e}],ts=>void openAppend(ts.map(x=>x.id))),disabled:fileBusy||(!e.directory&&!e.indexed)},
   ...(t?[{label:'Редактировать метаданные',run:()=>openMetadata([t.id]),disabled:fileBusy}]:[]),
   ...(e.directory?[{label:'Публикация и доступ папки',run:()=>void openFolderRights(source,e.path),disabled:fileBusy}]:[]),{label:'Доступ к музыке',run:()=>void withAdminTracks([{source,entry:e}],ts=>void openRights(ts)),disabled:fileBusy||(!e.directory&&!e.indexed)},
   {label:'Переименовать',run:()=>void renameEntry(source,e),disabled:!can},
   {label:'Переместить',run:()=>{moveClipboard=[{source,entry:e}];updateFileTools();el('deleteStatus').textContent='Откройте папку назначения и нажмите «Переместить сюда»'},disabled:!can},
   {label:'Удалить',run:()=>void deleteMusic(source,e),disabled:!can,danger:true}
  ]));more.setAttribute('aria-label','Действия: '+e.name);more.disabled=fileBusy;tools.append(more);r.append(check,name,type,size,tools);
  r.ondblclick=ev=>{if(!(ev.target as HTMLElement).closest('button,input'))open()};return r;
 });
 if(!list.length&&!up)target.textContent='Нет файлов и папок.';updateAdminCheck();updateFileTools();
}
function updateAdminCheck(){const src=select('browseSource').value,list=visibleEntries(),n=list.filter(e=>adminSelected.has(adminKey(src,e.path))).length;input('selectEntries').checked=!!list.length&&n===list.length;input('selectEntries').indeterminate=n>0&&n<list.length}
function parentDir(p:string){return p.includes('/')?p.slice(0,p.lastIndexOf('/')):'.'}
function joinDir(dir:string,name:string){return dir==='.'?name:dir+'/'+name}
async function browseFolder(){if(identity.role!=='admin')return;const g=++browseGeneration,source=select('browseSource').value,dir=adminDir,target=el('folderContents');adminFileRows.set(0,()=>document.createElement('div'));target.scrollTop=0;target.textContent='Чтение папки…';try{const [data,tracks]=await Promise.all([api<{entries:FolderEntry[],tracks:number,folders:number,truncated:boolean,writable:boolean}>('admin/folder?source='+encodeURIComponent(source)+'&dir='+encodeURIComponent(dir)),api<Track[]>('library/query','POST',JSON.stringify({source,folder:dir==='.'?'':dir,recursive:false})),ensureTree()]);if(g!==browseGeneration||identity.role!=='admin')return;adminFolderTracks=tracks;writable=data.writable;adminEntries=data.entries;el('writeMode').textContent=writable?'Операции выполняются в открытой папке.':'Хранилище только для чтения.';el('folderCount').textContent=data.tracks+' треков · '+data.folders+' папок'+(data.truncated?' · ограниченный список':'');const nav=el('adminCrumbs');nav.replaceChildren(action('Корень',()=>openAdminDir('.')));let prefix='.';for(const part of dir==='.'?[]:dir.split('/')){prefix=joinDir(prefix,part);const p=prefix;nav.append(' / ',action(part,()=>openAdminDir(p)))}btn('adminUp').disabled=dir==='.';renderAdminEntries()}catch(e){if(g===browseGeneration){target.textContent=String(e);adminEntries=[];adminFolderTracks=[];writable=false;updateFileTools()}}}
async function refreshFiles(){
 treeReady=false;fullLibraryReady=false;groupCache.clear();await ensureTree();
 const before=queue,playing=queue[current],sel=queue[selected],resolved=await resolveIDs(queue.filter(t=>!t.file).map(t=>t.id)),byID=new Map(resolved.map(t=>[t.id,t]));
 if(queue===before){
  if(playing&&!playing.file&&!byID.has(playing.id))stopPlayback();
  if(activeSmart)leaveStation();
  queue=queue.flatMap(t=>t.file?[t]:byID.has(t.id)?[byID.get(t.id)!]:[]);
  current=playing?queue.findIndex(t=>t.id===playing.id):-1;selected=sel?queue.findIndex(t=>t.id===sel.id):-1;bag=[];history=[];failed.clear();renderQueue();updateNow()
 }
 await browseFolder()
}
async function runFileOps(items:{source:string,entry:FolderEntry}[],moveTo?:string){if(fileBusy||identity.role!=='admin')return;fileBusy=true;updateFileTools();let done=0;const errors:string[]=[];const unique=items.filter(x=>!items.some(y=>y!==x&&y.source===x.source&&y.entry.directory&&x.entry.path.startsWith(y.entry.path+'/')));try{for(const x of unique){if(identity.role!=='admin')break;try{if(moveTo!==undefined)await api('admin/move','POST',JSON.stringify({source:x.source,path:x.entry.path,destination:joinDir(moveTo,x.entry.name)}));else await api('admin/entry','DELETE',JSON.stringify({source:x.source,path:x.entry.path,directory:x.entry.directory}));done++;for(const [key,v] of adminSelected)if(v.source===x.source&&(v.entry.path===x.entry.path||v.entry.path.startsWith(x.entry.path+'/')))adminSelected.delete(key);if(moveTo!==undefined)moveClipboard=moveClipboard.filter(v=>v.source!==x.source||!(v.entry.path===x.entry.path||x.entry.directory&&v.entry.path.startsWith(x.entry.path+'/')))}catch(e){errors.push(x.entry.name+': '+String(e))}}await refreshFiles();el('deleteStatus').textContent=(moveTo!==undefined?'Перемещено: ':'Удалено: ')+done+(errors.length?' · '+errors.join('; '):'')}catch(e){el('deleteStatus').textContent='Выполнено: '+done+' · ошибка обновления: '+String(e)}finally{fileBusy=false;updateFileTools();renderAdminEntries()}}
async function deleteMusic(source:string,e:FolderEntry){if(!confirm('Удалить без восстановления: '+e.path+(e.directory?' и всё содержимое?':'?')))return;await runFileOps([{source,entry:e}])}
async function renameEntry(source:string,e:FolderEntry){const name=prompt('Новое имя',e.name)?.trim();if(!name||name===e.name||name.includes('/')||fileBusy)return;fileBusy=true;updateFileTools();try{await api('admin/move','POST',JSON.stringify({source,path:e.path,destination:joinDir(parentDir(e.path),name)}));adminSelected.clear();await refreshFiles();el('deleteStatus').textContent='Переименовано: '+name}catch(err){el('deleteStatus').textContent=String(err)}finally{fileBusy=false;renderAdminEntries()}}
select('browseSource').onchange=()=>{adminDir='.';adminSelected.clear();void browseFolder()};btn('adminUp').onclick=()=>openAdminDir(parentDir(adminDir));btn('browseRefresh').onclick=()=>void browseFolder();input('adminFileSearch').oninput=renderAdminEntries;select('adminFileSort').onchange=renderAdminEntries;
input('selectEntries').onchange=()=>{const src=select('browseSource').value;for(const entry of visibleEntries()){const k=adminKey(src,entry.path);if(input('selectEntries').checked)adminSelected.set(k,{source:src,entry});else adminSelected.delete(k)}renderAdminEntries()};
btn('clearEntries').onclick=()=>{adminSelected.clear();renderAdminEntries()};btn('queueEntries').onclick=()=>void withAdminTracks([...adminSelected.values()],ts=>{const before=queue.length,existing=new Set(queue.map(t=>t.id)),duplicates=ts.filter(t=>existing.has(t.id)).length;add(ts);const added=queue.length-before;el('adminAddStatus').textContent='В очередь: '+added+' · дубликатов: '+duplicates+' · не добавлено: '+(ts.length-added-duplicates)});btn('sendEntries').onclick=()=>void withAdminTracks([...adminSelected.values()],ts=>void openAppend(ts.map(t=>t.id)));btn('cutEntries').onclick=()=>{moveClipboard=[...adminSelected.values()];updateFileTools();el('deleteStatus').textContent='Откройте папку назначения и нажмите «Переместить сюда»'};btn('cancelMove').onclick=()=>{moveClipboard=[];updateFileTools()};btn('pasteEntries').onclick=()=>void runFileOps(moveClipboard,adminDir);btn('deleteEntries').onclick=()=>{if(confirm('Удалить выбранные файлы и папки ('+adminSelected.size+') без восстановления?'))void runFileOps([...adminSelected.values()])};
btn('mkdir').onclick=async()=>{if(identity.role!=='admin'||!writable||fileBusy)return;const name=prompt('Имя новой папки')?.trim();if(!name||name.includes('/'))return;try{await api('admin/folders?source='+encodeURIComponent(select('browseSource').value),'POST',JSON.stringify({path:joinDir(adminDir,name)}));await browseFolder();el('uploadStatus').textContent='Папка создана'}catch(e){el('uploadStatus').textContent=String(e)}};
const dropTarget=el('adminFileTable');dropTarget.ondragover=e=>{if(writable&&!fileBusy&&e.dataTransfer?.types.includes('Files')){e.preventDefault();dropTarget.classList.add('drop-target')}};dropTarget.ondragleave=()=>dropTarget.classList.remove('drop-target');dropTarget.ondrop=e=>{e.preventDefault();dropTarget.classList.remove('drop-target');if(writable&&!fileBusy)void upload(Array.from(e.dataTransfer?.files??[]))};
function setTheme(light:boolean){document.body.classList.toggle('light',light);renderServiceTheme();btn('theme').textContent=light?'Тёмная тема':'Светлая тема';installServiceIcons();try{localStorage.setItem('runeamp-theme',light?'light':'dark')}catch{}}
btn('theme').onclick=()=>setTheme(!document.body.classList.contains('light'));try{setTheme(localStorage.getItem('runeamp-theme')==='light')}catch{setTheme(false)}


const visDialog=el<HTMLDialogElement>('visualDialog');
const viz=new Visualizer(el<HTMLCanvasElement>('spectrum'),el<HTMLCanvasElement>('visualCanvas'),()=>active&&!paused?(ay?.analyser??nativeAnalyser):undefined);
const skinNames=['silver','classic','blue','violet','carbon'];
let skin='silver',explicitSkin=false,visMode='spectrum',visPalette=5,visAuto=false,scopeGain='auto';
try{const v=JSON.parse(localStorage.getItem('runeamp-visual-v1')??'{}');if(skinNames.includes(v.skin)||typeof v.skin==='string'&&/^(wsz:|server:)/.test(v.skin)){skin=v.skin;explicitSkin=v.explicit!==false};if(modes.includes(v.mode)||v.mode==='milkdrop')visMode=v.mode;if(Number.isInteger(v.palette)&&v.palette>=0&&v.palette<8)visPalette=v.palette;visAuto=!!v.auto;if(['auto','1','2','4','8'].includes(v.gain))scopeGain=v.gain}catch{}
function saveVisual(){if(sharedToken)return;try{localStorage.setItem('runeamp-visual-v1',JSON.stringify({skin,explicit:explicitSkin,mode:visMode,palette:visPalette,auto:visAuto,gain:scopeGain}))}catch{}}
const imported=new Map<string,{file:File,skin:Awaited<ReturnType<typeof decodeSkin>>}>();
function applySkin(){
 const item=imported.get(skin),frame=!!item&&hasPlaylistFrame(item.skin);
 win.dataset.skin=item?'carbon':skinNames.includes(skin)?skin:'silver';select('skin').value=!explicitSkin?'default':item||skinNames.includes(skin)?skin:'silver';
 el('wszPanel').hidden=!item;el('wszTrackInfo').hidden=true;el('playlistBody').hidden=false;el('wszPlaylistHeader').hidden=!frame;el('wszPlaylistCanvas').hidden=!frame;el('wszPlaylistFooter').hidden=!frame;el('playlistTitle').hidden=frame;el('wszBottom').hidden=false;el('playerSettings').hidden=true;el('playlistActions').hidden=true;el('wszActionMenu').hidden=true;btn('skinRemove').hidden=!item||!skin.startsWith('wsz:');
 win.classList.toggle('imported-skin',!!item);win.classList.toggle('wsz-framed',frame);if(item){const s=item.skin;win.style.setProperty('--display',s.bg);win.style.setProperty('--display-text',readableColor(s.fg,s.bg));win.style.setProperty('--display-muted',readableColor(s.fg,s.bg));win.style.setProperty('--display-hover',s.selected);win.style.setProperty('--wsz-selected',readableColor(s.fg,s.selected));win.style.setProperty('--wsz-current',readableColor(s.current,s.bg));win.style.setProperty('--wsz-current-selected',readableColor(s.current,s.selected))}else{for(const key of ['--display','--display-text','--display-muted','--display-hover','--wsz-selected','--wsz-current','--wsz-current-selected'])win.style.removeProperty(key)};
 viz.miniPalette=({silver:1,classic:2,blue:0,violet:3,carbon:4} as Record<string,number>)[skin]??1;saveVisual();if(item){renderWSZ();renderFrame()}syncEQ();fitQueue();clampWindow()
}
let frameTime='';
function renderWSZ(){const item=imported.get(skin);if(!item||win.hidden)return;
 const name=queue[current]?.name??'RuneAmp',time=el('time').textContent??'00:00',seek=input('seek'),wszSeek=input('wszSeek'),wszVolume=input('wszVolume');
 wszSeek.disabled=seek.disabled;if(!wszSeek.matches(':active'))wszSeek.value=seek.value;if(!wszVolume.matches(':active'))wszVolume.value=String(volume*100);if(!input('wszBalance').matches(':active'))input('wszBalance').value=String(eq.balance*100);
 btn('wszShuffle').setAttribute('aria-pressed',String(shuffle));btn('wszRepeat').setAttribute('aria-pressed',String(repeat!=='off'));btn('wszRepeat').title='Повтор: '+({off:'выкл.',all:'все',one:'один'}[repeat]??repeat);
 if(frameTime!==time){frameTime=time;renderFrame()}
 el('wszTrackName').textContent=name;el('wszTrackTime').textContent=time+(el('duration').textContent??'')+' · '+(queue[current]?.format.toUpperCase()??'');
 drawSkin(el<HTMLCanvasElement>('wszCanvas'),item.skin,{name,time,format:queue[current]?.format.toUpperCase(),balance:eq.balance,eqOpen:!el('eqPanel').hidden,sampleRate:active?(ay?ayContext:nativeContext)?.sampleRate:undefined,scroll:Math.floor(performance.now()/100),playing:active&&!paused,paused:active&&paused,volume,position:Number(wszSeek.value)/1000,seekable:!seek.disabled,shuffle,repeat,playlist:!el('playlistBody').hidden,levels:active&&!paused?ay?.levels??nativeSkinLevels():undefined});
}
const skinLevels=new Uint8Array(1024);function nativeSkinLevels(){nativeAnalyser?.getByteFrequencyData(skinLevels);return skinLevels}
async function addSkin(file:File,persist=true){const id='wsz:'+file.name;if([...imported.keys()].filter(k=>k.startsWith('wsz:')).length>=20&&!imported.has(id))throw Error('Не более 20 импортированных скинов');const decoded=await decodeSkin(file);const old=imported.get(id);if(old)disposeSkin(old.skin);else localSkinGroup.append(new Option(decoded.name,id));imported.set(id,{file,skin:decoded});if(persist)await storeSkin(file)}
async function restoreSkins(){try{for(const file of (await savedSkins()).slice(0,20)){try{await addSkin(file,false)}catch{}}}catch{}await refreshServerSkins();if(!skinGeneration)await chooseSkin(explicitSkin?skin:'default')}
btn('skinImport').onclick=()=>input('skinFile').click();input('skinFile').onchange=async()=>{for(const file of Array.from(input('skinFile').files??[])){try{await addSkin(file);skinGeneration++;skin='wsz:'+file.name;explicitSkin=true;applySkin();message('Скин загружен: '+file.name)}catch(e){message(String(e))}}input('skinFile').value=''};
btn('skinRemove').onclick=async()=>{const item=imported.get(skin);if(!item||!skin.startsWith('wsz:'))return;try{await storeSkin(item.file,true);disposeSkin(item.skin);imported.delete(skin);Array.from(select('skin').options).find(o=>o.value===skin)?.remove();await chooseSkin('default')}catch(e){message(String(e))}};
btn('wszPrev').onclick=()=>btn('prev').click();btn('wszPlay').onclick=()=>{if(!active||paused)togglePlay()};btn('wszPause').onclick=()=>{if(active&&!paused)togglePlay()};btn('wszStop').onclick=()=>btn('stop').click();btn('wszNext').onclick=()=>btn('next').click();
btn('wszEject').onclick=()=>btn('local').click();
input('wszVolume').oninput=()=>{input('volume').value=input('wszVolume').value;input('volume').dispatchEvent(new Event('input'));renderWSZ()};
input('wszSeek').onchange=()=>{if(input('seek').disabled)return;input('seek').value=input('wszSeek').value;input('seek').dispatchEvent(new Event('change'));renderWSZ()};
btn('wszShuffle').onclick=()=>{input('shuffle').checked=!shuffle;input('shuffle').dispatchEvent(new Event('change'));renderWSZ()};
btn('wszRepeat').onclick=()=>{select('repeat').value=repeat==='off'?'all':repeat==='all'?'one':'off';select('repeat').dispatchEvent(new Event('change'));renderWSZ()};
function toggleWSZPlaylist(){el('playlistBody').hidden=!el('playlistBody').hidden;renderWSZ();fitQueue();clampWindow();if(!el('playlistBody').hidden)followCurrent()}
btn('wszPlaylist').onclick=btn('wszPlaylistClose').onclick=btn('wszShade').onclick=toggleWSZPlaylist;
btn('wszVisual').onclick=()=>btn('visualOpen').click();
setInterval(renderWSZ,100);
btn('wszMin').onclick=btn('wszClose').onclick=()=>showPlayer(false);
function togglePlayerSettings(){void refreshServerSkins();el('playerSettings').hidden=!el('playerSettings').hidden;el('wszActionMenu').hidden=true;el('playlistActions').hidden=true;fitQueue();clampWindow()}
btn('wszMenu').onclick=btn('wszShowSettings').onclick=btn('nativeSkinSettings').onclick=togglePlayerSettings;
btn('wszShowVisual').onclick=()=>btn('visualOpen').click();
const frameRoot=el('wszPlaylistFrame'),queueView=el('queue'),scrollInput=input('wszScroll');
function renderFrame(){const item=imported.get(skin);if(!item||!hasPlaylistFrame(item.skin)||win.hidden||el('playlistBody').hidden)return;const width=frameRoot.clientWidth;if(!width)return;const scale=width/275;frameRoot.style.setProperty('--wsz-unit',scale+'px');const max=Math.max(0,queueView.scrollHeight-queueView.clientHeight);scrollInput.hidden=max===0;scrollInput.value=String(max?queueView.scrollTop/max*1000:0);drawPlaylistFrame(el<HTMLCanvasElement>('wszPlaylistCanvas'),item.skin,frameRoot.clientHeight/scale,max?queueView.scrollTop/max:0,max>0,el('time').textContent??'00:00',queue.length)}
new ResizeObserver(renderFrame).observe(frameRoot);new ResizeObserver(()=>{queueRows.refresh();renderFrame()}).observe(queueView);
queueView.addEventListener('scroll',renderFrame,{passive:true});scrollInput.oninput=()=>{queueView.scrollTop=Number(scrollInput.value)/1000*(queueView.scrollHeight-queueView.clientHeight);renderFrame()};
function queueMenu(entries:[string,()=>void][]){const menu=el('wszActionMenu');menu.replaceChildren(...entries.map(([label,fn])=>action(label,()=>{menu.hidden=true;fn();clampWindow()})));menu.hidden=false;el('playerSettings').hidden=true;el('playlistActions').hidden=true;fitQueue();clampWindow()}
for(const [id,target] of [['wszFootPrev','wszPrev'],['wszFootPlay','wszPlay'],['wszFootPause','wszPause'],['wszFootStop','wszStop'],['wszFootNext','wszNext'],['wszFootEject','wszEject']])btn(id).onclick=()=>btn(target).click();
btn('wszScrollUp').onclick=()=>queueView.scrollBy({top:-Math.max(26,queueView.clientHeight/4)});
btn('wszScrollDown').onclick=()=>queueView.scrollBy({top:Math.max(26,queueView.clientHeight/4)});
btn('wszAdd').onclick=()=>queueMenu([['Из библиотеки',()=>{showPlayer(false);navigate('/library');el('libraryTitle').scrollIntoView()}],['Локальные файлы',()=>btn('local').click()]]);
btn('wszRem').onclick=()=>queueMenu([['Убрать выбранный',()=>btn('remove').click()],['Очистить очередь',()=>btn('clear').click()]]);
function locateCurrentTrack(){
 if(current<0||current>=queue.length)return;
 showPlayer(true);
 el('playlistBody').hidden=false;
 selected=current;
 renderQueue();
 renderWSZ();fitQueue();clampWindow();
 requestAnimationFrame(()=>{queueRows.scrollTo(current,true);renderFrame()});
}
for(const id of ['now','wszLocateTrack','wszTrackName','miniNow']){
 const title=el(id);
 title.ondblclick=e=>{e.preventDefault();locateCurrentTrack()};
 title.onkeydown=e=>{if(e.key==='Enter'||e.key===' '){e.preventDefault();locateCurrentTrack()}};
}
btn('wszSel').onclick=()=>queueMenu([['Текущий трек',locateCurrentTrack],['Снять выделение',()=>{selected=-1;renderQueue()}]]);
function sortQueue(){if(fastLoad?.state){message('Дождитесь загрузки очереди');return}const playing=queue[current],sel=queue[selected];queue.sort((a,b)=>a.name.localeCompare(b.name,undefined,{numeric:true}));current=playing?queue.indexOf(playing):-1;selected=sel?queue.indexOf(sel):-1;bag=[];history=[];failed.clear();renderQueue();updateNow()}
btn('wszMisc').onclick=()=>queueMenu([['Выше',()=>btn('up').click()],['Ниже',()=>btn('down').click()],['По названию',sortQueue]]);
btn('wszList').onclick=()=>{const entries:[string,()=>void][]=[['Каталог плейлистов',()=>btn('playerLists').click()]];if(identity.role!=='guest')entries.push(['Сохранить очередь',()=>{if(identity.role==='guest')return;el('playlistActions').hidden=false;el('saveTools').scrollIntoView({block:'nearest'});input('playlistName').focus();fitQueue();clampWindow()}]);queueMenu(entries)};
let resizeStart:{y:number,h:number}|undefined;
const resize=el('queueResize');
function maxQueueHeight(){const chrome=Math.max(0,win.getBoundingClientRect().height-queueView.getBoundingClientRect().height);return Math.max(0,innerHeight-8-chrome)}
function changeQueueHeight(h:number,persist=true){const height=Math.round(Math.max(0,Math.min(maxQueueHeight(),Math.max(90,h))));queueView.style.setProperty('--queue-height',height+'px');if(persist)try{localStorage.setItem('runeamp-queue-height',String(height))}catch{}renderFrame();clampWindow()}
resize.onpointerdown=e=>{if(mobile.matches||e.button!==0)return;resizeStart={y:e.clientY,h:queueView.clientHeight};resize.setPointerCapture(e.pointerId);e.preventDefault()};
resize.onpointermove=e=>{if(resizeStart)changeQueueHeight(resizeStart.h+e.clientY-resizeStart.y,false)};
function finishResize(){if(resizeStart)try{localStorage.setItem('runeamp-queue-height',String(queueView.clientHeight))}catch{}resizeStart=undefined}
resize.onpointerup=resize.onpointercancel=resize.onlostpointercapture=finishResize;
resize.onkeydown=e=>{if(!mobile.matches&&['ArrowUp','ArrowDown','Home','End'].includes(e.key)){e.preventDefault();changeQueueHeight(e.key==='Home'?90:e.key==='End'?maxQueueHeight():queueView.clientHeight+(e.key==='ArrowDown'?32:-32))}};
let previousQueueHeight=220;
resize.ondblclick=()=>{if(mobile.matches)return;const max=maxQueueHeight();if(queueView.clientHeight>=max-5)changeQueueHeight(previousQueueHeight);else{previousQueueHeight=queueView.clientHeight;changeQueueHeight(max)}};
function fitQueue(){if(win.hidden)return;queueRows.refresh();clampWindow()}
window.addEventListener('resize',fitQueue);
try{const h=Number(localStorage.getItem('runeamp-queue-height'));if(Number.isFinite(h)&&h>=90)queueView.style.setProperty('--queue-height',Math.min(h,innerHeight-100)+'px')}catch{}
function applyVisual(){const milk=visMode==='milkdrop';el('visualCanvas').hidden=milk;el('milkFrame').hidden=!milk;el('milkTools').hidden=!milk;if(!milk)viz.setMode(visMode);viz.setPalette(visPalette);viz.scopeGain=scopeGain;select('scopeGain').value=scopeGain;select('visualMode').value=visMode;select('visualPalette').value=String(visPalette);input('visualAuto').checked=visAuto;saveVisual();if(milk&&visDialog.open)startMilk()}
select('scopeGain').onchange=()=>{scopeGain=select('scopeGain').value;applyVisual()};
select('skin').onchange=()=>{void chooseSkin(select('skin').value)};
select('visualMode').onchange=()=>{visMode=select('visualMode').value;applyVisual()};
select('visualPalette').onchange=()=>{visPalette=Number(select('visualPalette').value);applyVisual()};
input('visualAuto').onchange=()=>{visAuto=input('visualAuto').checked;saveVisual()};
let visOpener:HTMLElement|null=null;
function positionVisual(){if(!visDialog.open||visDialog.classList.contains('overlay')||visDialog.classList.contains('expanded')||document.fullscreenElement===visDialog)return;if(mobile.matches){if(!el('chipPanel').hidden)setChipOpen(false,false,true);document.body.classList.add('visual-docked-mobile');win.removeAttribute('aria-modal');visDialog.style.removeProperty('left');visDialog.style.removeProperty('top');visDialog.style.removeProperty('width');visDialog.style.removeProperty('height');return}document.body.classList.remove('visual-docked-mobile');positionChip();if(!el('chipPanel').hidden){const b=win.getBoundingClientRect(),side=el('chipPanel').dataset.side;if((side==='right'?b.left:innerWidth-b.right)<184)setChipOpen(false)}let b=win.getBoundingClientRect();const gap=4,right=!el('chipPanel').hidden?el('chipPanel').dataset.side==='left':innerWidth-b.right>=b.left;if(el('chipPanel').hidden&&Math.max(b.left,innerWidth-b.right)<288){win.style.left=(right?Math.max(4,innerWidth-b.width-288):288)+'px';win.style.right='auto';b=win.getBoundingClientRect()}const space=right?innerWidth-b.right:b.left,w=Math.min(460,Math.max(180,space-gap-4));const h=Math.min(Math.max(300,b.height),innerHeight-8);const left=right?b.right+gap:b.left-w-gap;visDialog.style.width=w+'px';visDialog.style.height=h+'px';visDialog.style.left=Math.max(4,Math.min(innerWidth-w-4,left))+'px';visDialog.style.top=Math.max(4,Math.min(innerHeight-h-4,b.top))+'px'}
function openVisual(){if(!el('chipPanel').hidden&&(mobile.matches||innerWidth-win.offsetWidth<440))setChipOpen(false);el('wszActionMenu').hidden=true;el('playlistActions').hidden=true;fitQueue();if(visDialog.open){if(!visDialog.classList.contains('overlay'))positionVisual();return}if(win.hidden)showPlayer(true);visOpener=document.activeElement as HTMLElement;visDialog.classList.remove('overlay','expanded');visDialog.show();positionVisual();if(visMode==='milkdrop')startMilk();btn('visualClose').focus()}
btn('visualOpen').onclick=openVisual;el('spectrum').onclick=openVisual;el('spectrum').onkeydown=e=>{if(e.key==='Enter'||e.key===' '){e.preventDefault();openVisual()}};
function visualModeLayout(overlay:boolean){visDialog.classList.toggle('overlay',overlay);document.body.classList.toggle('visual-overlay',overlay);document.body.classList.remove('visual-docked-mobile');btn('visualOverlay').textContent=overlay?'Пристыковать':'Поверх страницы';win.inert=overlay;el('service').inert=overlay||(!win.hidden&&mobile.matches);if(overlay){for(const k of ['left','top','width','height'])visDialog.style.removeProperty(k)}else positionVisual()}
btn('visualOverlay').onclick=()=>visualModeLayout(!visDialog.classList.contains('overlay'));
visDialog.addEventListener('keydown',e=>{if(e.key==='Escape'&&!document.fullscreenElement){e.preventDefault();visDialog.close()}});btn('visualClose').onclick=()=>visDialog.close();visDialog.onclose=()=>{if(document.fullscreenElement===visDialog)void document.exitFullscreen().catch(()=>{});visDialog.classList.remove('expanded','overlay');document.body.classList.remove('visual-docked-mobile','visual-overlay');win.inert=false;syncWindow();btn('visualOverlay').textContent='Поверх страницы';btn('visualFullscreen').textContent='На весь экран';visOpener?.focus({preventScroll:true})};
btn('visualFullscreen').onclick=async()=>{if(document.fullscreenElement===visDialog){await document.exitFullscreen().catch(()=>{});return}if(visDialog.classList.contains('expanded')){visDialog.classList.remove('expanded');btn('visualFullscreen').textContent='На весь экран';positionVisual();return}try{if(!visDialog.requestFullscreen)throw Error();await visDialog.requestFullscreen()}catch{visDialog.classList.add('expanded');btn('visualFullscreen').textContent='Свернуть экран'}};
document.addEventListener('fullscreenchange',()=>{btn('visualFullscreen').textContent=document.fullscreenElement===visDialog?'Свернуть экран':'На весь экран';if(!document.fullscreenElement)positionVisual()});
window.addEventListener('resize',positionVisual);new ResizeObserver(positionVisual).observe(win);
btn('visualPlay').onclick=togglePlay;btn('visualNext').onclick=()=>btn('next').click();
setInterval(()=>{if(visDialog.open&&visAuto&&active&&!paused){if(visMode==='milkdrop')chooseMilk(0);else{visMode=modes[(modes.indexOf(visMode as typeof modes[number])+1)%modes.length];applyVisual()}}},20000);


const milkFrame=el<HTMLIFrameElement>('milkFrame'),milkWave=new Uint8Array(1024);
let milkStarted=false,milkReady=false,milkPending=false,milkLast=0,milkNames:string[]=[],milkSelected='',milkTimeout=0;
function sendMilk(data:Record<string,unknown>){milkFrame.contentWindow?.postMessage(data,'*')}
function startMilk(){if(milkStarted)return;milkStarted=true;el('milkStatus').textContent='Загрузка MilkDrop…';milkFrame.src='/milkdrop.html';milkTimeout=window.setTimeout(()=>{if(!milkReady)el('milkStatus').textContent='MilkDrop не запустился. Проверьте WebGL 2.'},12000)}
function chooseMilk(delta:number){if(!milkReady||!milkNames.length)return;const i=milkNames.indexOf(milkSelected);let index=delta===0?Math.floor(Math.random()*milkNames.length):(i+delta+milkNames.length)%milkNames.length;if(delta===0&&milkNames.length>1&&index===i)index=(index+1)%milkNames.length;sendMilk({type:'preset',name:milkNames[index]})}
window.addEventListener('message',e=>{if(e.source!==milkFrame.contentWindow||e.origin!=='null'||!e.data||typeof e.data.type!=='string')return;const d=e.data;
 if(d.type==='ready'&&Array.isArray(d.names)){clearTimeout(milkTimeout);milkReady=true;milkNames=d.names.filter((x:unknown)=>typeof x==='string'&&x.length<300).slice(0,500);select('milkPreset').replaceChildren(...milkNames.map(n=>new Option(n,n)));el('milkStatus').textContent=milkNames.length+' пресетов';chooseMilk(0)}
 if(d.type==='selected'&&typeof d.name==='string'){milkSelected=d.name;select('milkPreset').value=d.name;milkPending=false}
 if(d.type==='imported'&&typeof d.name==='string'&&d.name.length<300){if(!milkNames.includes(d.name)){milkNames.push(d.name);select('milkPreset').add(new Option(d.name,d.name))}select('milkPreset').value=d.name;el('milkStatus').textContent='Пресет загружен'}
 if(d.type==='frame'){milkPending=false;milkLast=performance.now();milkFrame.dataset.rendered='1'}
 if(d.type==='error'){milkPending=false;el('milkStatus').textContent=String(d.message??'Ошибка MilkDrop').slice(0,250)}
});
select('milkPreset').onchange=()=>sendMilk({type:'preset',name:select('milkPreset').value});
btn('milkPrev').onclick=()=>chooseMilk(-1);btn('milkNext').onclick=()=>chooseMilk(1);btn('milkRandom').onclick=()=>chooseMilk(0);
btn('milkImport').onclick=()=>input('milkFile').click();input('milkFile').onchange=async()=>{const file=input('milkFile').files?.[0];input('milkFile').value='';if(!file||!milkReady)return;if(file.size>262144){el('milkStatus').textContent='Пресет больше 256 КиБ';return}try{sendMilk({type:'import',name:'Импорт · '+file.name.slice(0,200),text:await file.text()});el('milkStatus').textContent='Конвертация пресета…'}catch(e){el('milkStatus').textContent=String(e)}};
setInterval(()=>{if(!milkReady||!visDialog.open||visMode!=='milkdrop'||document.hidden||!milkSelected)return;if(milkPending){if(performance.now()-milkLast>5000)el('milkStatus').textContent='MilkDrop не отвечает';return}milkWave.fill(128);if(active&&!paused)(ay?.analyser??nativeAnalyser)?.getByteTimeDomainData(milkWave);milkPending=true;milkLast=performance.now();sendMilk({type:'audio',wave:milkWave})},33);
applyVisual();viz.start();

type ServerSkin={id:string,name:string,size:number,visible:boolean,default:boolean};
const localSkinGroup=document.createElement('optgroup');localSkinGroup.label='Локальные';const serverSkinGroup=document.createElement('optgroup');serverSkinGroup.label='Серверные';const builtinGroup=document.createElement('optgroup');builtinGroup.label='Встроенные';const skinSelect=select('skin');for(const o of Array.from(skinSelect.options))builtinGroup.append(o);skinSelect.append(new Option('По умолчанию (сервер)','default'),builtinGroup,serverSkinGroup,localSkinGroup);
let serverSkins:ServerSkin[]=[],skinGeneration=0,adminSkinGeneration=0,skinPage=0;
async function refreshServerSkins(){try{serverSkins=await api<ServerSkin[]>('skins');serverSkinGroup.replaceChildren(...serverSkins.map(s=>new Option(s.name,'server:'+s.id)));if(Array.from(skinSelect.options).some(o=>o.value===skin))skinSelect.value=explicitSkin?skin:'default';return true}catch(e){message(String(e));return false}}
function defaultSkin(){const preferred=serverSkins.find(s=>s.default);return preferred?'server:'+preferred.id:'silver'}
async function refreshAndFollowDefault(){const generation=skinGeneration;if(await refreshServerSkins()&&generation===skinGeneration&&!explicitSkin&&(skin!==defaultSkin()||!skinNames.includes(skin)&&!imported.has(skin)))await chooseSkin('default')}
async function skinFile(s:ServerSkin,admin=false){const response=await fetch('/api/'+(admin?'admin/':'')+'skins/'+encodeURIComponent(s.id));if(!response.ok)throw Error('Скин недоступен');return new File([await response.blob()],s.name+'.wsz')}
async function chooseSkin(value:string){const g=++skinGeneration,manual=value!=='default';if(!manual)value=defaultSkin();try{if(value.startsWith('server:')){const info=serverSkins.find(s=>'server:'+s.id===value);if(!info)throw Error('Скин недоступен');if(!imported.has(value)){const file=await skinFile(info);const decoded=await decodeSkin(file);if(g!==skinGeneration){disposeSkin(decoded);return}for(const [id,old] of imported)if(id.startsWith('server:')){disposeSkin(old.skin);imported.delete(id)}imported.set(value,{file,skin:decoded})}}else if(!skinNames.includes(value)&&!imported.has(value))throw Error('Скин недоступен');if(g!==skinGeneration)return;skin=value;explicitSkin=manual;applySkin()}catch(e){if(g===skinGeneration){if(!skinNames.includes(skin)&&!imported.has(skin)){skin='silver';explicitSkin=false;applySkin()}else skinSelect.value=explicitSkin?skin:'default';message(String(e))}}}
async function loadAdminSkins(){if(identity.role!=='admin')return;const g=++adminSkinGeneration;const grid=el('serverSkinGrid');grid.textContent='Загрузка…';try{const fetched=await api<ServerSkin[]>('admin/skins');if(g!==adminSkinGeneration||identity.role!=='admin')return;const q=input('adminSkinSearch').value.trim().toLocaleLowerCase(),filter=select('adminSkinFilter').value,all=fetched.filter(s=>(!q||s.name.toLocaleLowerCase().includes(q))&&(filter==='all'||filter==='visible'&&s.visible||filter==='hidden'&&!s.visible||filter==='default'&&s.default));const pages=Math.max(1,Math.ceil(all.length/12));skinPage=Math.min(skinPage,pages-1);grid.replaceChildren();for(const s of all.slice(skinPage*12,(skinPage+1)*12)){const card=document.createElement('div');card.className='server-skin-card'+(s.default?' default-skin':'');const canvas=document.createElement('canvas');canvas.width=275;canvas.height=116;canvas.setAttribute('aria-label',s.name);const title=document.createElement('strong');title.textContent=s.name;const meta=document.createElement('small');meta.textContent=Math.round(s.size/1024)+' КиБ · '+(s.visible?'Общедоступный':'Скрытый')+(s.default?' · По умолчанию':'');const tools=document.createElement('div');tools.className='tools';tools.append(action('⋯ Действия',()=>showServiceActions(s.name,[{label:s.visible?'Скрыть':'Показать',run:()=>void changeServerSkin(s,{visible:!s.visible,default:false})},{label:s.default?'Снять умолчание':'По умолчанию',run:()=>void changeServerSkin(s,{visible:true,default:!s.default})},{label:'Удалить',danger:true,run:()=>{if(confirm('Удалить скин «'+s.name+'»?'))void changeServerSkin(s)}}])));card.append(canvas,title,meta,tools);grid.append(card);void (async()=>{try{const decoded=await decodeSkin(await skinFile(s,true));try{if(g===adminSkinGeneration&&identity.role==='admin')drawSkin(canvas,decoded,{name:'RuneAmp',time:'02:36',playing:false,paused:false,volume:.65,position:.3,seekable:true,shuffle:false,repeat:'off',playlist:true})}finally{disposeSkin(decoded)}}catch{canvas.title='Не удалось построить предпросмотр'}})()}
 if(!all.length)grid.textContent=fetched.length?'Скины не найдены.':'Нет загруженных скинов.';const nav=document.createElement('div');nav.className='tools';const prev=action('←',()=>{skinPage--;void loadAdminSkins()}),next=action('→',()=>{skinPage++;void loadAdminSkins()});prev.disabled=skinPage===0;next.disabled=skinPage>=pages-1;nav.append(prev,(skinPage+1)+' / '+pages+' · '+all.length,next);grid.append(nav)
 }catch(e){grid.textContent=String(e)}}
async function changeServerSkin(s:ServerSkin,patch?:{visible:boolean,default:boolean}){if(identity.role!=='admin')return;try{await api('admin/skins/'+s.id,patch?'PUT':'DELETE',patch?JSON.stringify(patch):undefined);await refreshAndFollowDefault();if(skin.startsWith('server:')&&!serverSkins.some(s=>'server:'+s.id===skin))await chooseSkin('default');await loadAdminSkins()}catch(e){el('serverSkinStatus').textContent=String(e)}}
let skinSearchTimer:number|undefined;input('adminSkinSearch').oninput=()=>{skinPage=0;clearTimeout(skinSearchTimer);skinSearchTimer=window.setTimeout(()=>void loadAdminSkins(),200)};select('adminSkinFilter').onchange=()=>{skinPage=0;void loadAdminSkins()};
btn('serverSkinUpload').onclick=()=>input('serverSkinFiles').click();
input('serverSkinFiles').onchange=async()=>{if(identity.role!=='admin')return;const files=Array.from(input('serverSkinFiles').files??[]);input('serverSkinFiles').value='';btn('serverSkinUpload').disabled=true;let count=0;const errors:string[]=[];try{for(const file of files){if(identity.role!=='admin')break;el('serverSkinStatus').textContent='Загрузка '+file.name;try{const decoded=await decodeSkin(file);disposeSkin(decoded);const form=new FormData();form.append('file',file);await api('admin/skins','POST',form);count++}catch(e){errors.push(file.name+': '+String(e))}}el('serverSkinStatus').textContent='Загружено: '+count+(errors.length?' · '+errors.join('; '):'');await refreshServerSkins();await loadAdminSkins()}finally{btn('serverSkinUpload').disabled=false}};
function paintSelection(root:HTMLElement,selection:MultiSelection){root.querySelectorAll<HTMLElement>('[data-selection-key]').forEach(r=>{const on=selection.ids.has(r.dataset.selectionKey!);r.classList.toggle('bulk-selected',on);r.setAttribute('aria-selected',String(on));const check=r.querySelector<HTMLInputElement>('.track-select');if(check)check.checked=on})}
// A long press can reveal a toolbar above the list and move the original
// target. Consume its synthesized click at the document capture phase,
// including when the virtual row has been replaced or the toolbar moved.
let suppressLongPressClickUntil=0;
document.addEventListener('pointerdown',()=>{suppressLongPressClickUntil=0},true);
document.addEventListener('click',e=>{if(Date.now()<suppressLongPressClickUntil){suppressLongPressClickUntil=0;e.preventDefault();e.stopImmediatePropagation()}},true);
document.addEventListener('contextmenu',e=>{if(Date.now()<suppressLongPressClickUntil){e.preventDefault();e.stopImmediatePropagation()}},true);
function bindSelectionRow(r:HTMLElement,key:string,selection:MultiSelection,keys:()=>string[],refresh:()=>void){
 r.dataset.selectionKey=key;r.classList.toggle('bulk-selected',selection.ids.has(key));r.tabIndex=0;
 const check=document.createElement('input');check.type='checkbox';check.className='track-select';check.dataset.id=key;check.checked=selection.ids.has(key);check.setAttribute('aria-label','Выбрать '+(r.querySelector('strong')?.textContent??key));check.onclick=e=>{e.stopPropagation();selection.click(key,keys(),e,check.checked);refresh()};r.prepend(check);
 let timer:number|undefined,x=0,y=0;
 r.addEventListener('contextmenu',e=>{if((e as PointerEvent).pointerType==='touch'){e.preventDefault();e.stopImmediatePropagation()}},true);
 const cancel=()=>{window.clearTimeout(timer);timer=undefined};
 r.addEventListener('pointerdown',e=>{if(e.pointerType!=='touch'||(e.target as HTMLElement).closest('button,input'))return;x=e.clientX;y=e.clientY;timer=window.setTimeout(()=>{timer=undefined;suppressLongPressClickUntil=Date.now()+2500;selection.click(key,keys(),{ctrlKey:true});refresh()},500)});
 r.addEventListener('pointermove',e=>{if(Math.abs(e.clientX-x)+Math.abs(e.clientY-y)>10)cancel()});r.addEventListener('pointerup',cancel);r.addEventListener('pointercancel',cancel);
}
function bindSelectionKeys(root:HTMLElement,selection:MultiSelection,keys:()=>string[],refresh:()=>void){root.addEventListener('keydown',e=>{if((e.target as HTMLElement).closest('input:not([type=checkbox]),textarea,select,[contenteditable=true]'))return;if((e.ctrlKey||e.metaKey)&&e.key.toLowerCase()==='a'){e.preventDefault();selection.all(keys());refresh()}else if(e.key==='Escape'){e.preventDefault();selection.clear();refresh()}})}
function updateSelection(ts=filtered()){const count=selectedTrackIDs.size;el('libraryBulk').hidden=!count;el('selectedTracks').textContent=count+' выбрано';btn('clearTracks').disabled=!count;btn('queueSelected').disabled=!count;btn('playSelected').disabled=!count;btn('favoriteSelected').disabled=!count;btn('playlistSelected').disabled=!count;btn('playlistSelected').hidden=identity.role==='guest';btn('editMetadata').hidden=identity.role!=='admin';btn('editMetadata').disabled=!count||count>10000;btn('editMetadata').title=count>10000?'Выберите не более 10 000 треков':!count?'Выберите треки галочками для редактирования метаданных':'';let n=0;for(const t of ts)if(selectedTrackIDs.has(t.id))n++;input('selectTracks').checked=ts.length>0&&n===ts.length;input('selectTracks').indeterminate=n>0&&n<ts.length;paintSelection(el('library'),librarySelection)}
bindSelectionKeys(el('library'),librarySelection,()=>filtered().map(t=>t.id),()=>updateSelection());
input('selectTracks').onchange=()=>{for(const t of filtered())input('selectTracks').checked?selectedTrackIDs.add(t.id):selectedTrackIDs.delete(t.id);updateSelection()};
btn('clearTracks').onclick=()=>{librarySelection.clear();updateSelection()};btn('queueSelected').onclick=()=>add(filtered().filter(t=>selectedTrackIDs.has(t.id)));btn('playSelected').onclick=()=>startRadio(filtered().filter(t=>selectedTrackIDs.has(t.id)),false);btn('favoriteSelected').onclick=()=>favoriteMany(filtered().filter(t=>selectedTrackIDs.has(t.id)));btn('playlistSelected').onclick=()=>void openAppend([...selectedTrackIDs]);
let appendIDs:string[]=[],appendOwner:Identity|undefined;const appendDialog=el<HTMLDialogElement>('appendDialog');
function renderAppend(){const scope=select('appendScope').value,q=input('appendSearch').value.trim().toLowerCase(),target=select('appendTarget'),prev=target.value;target.replaceChildren(...saved.filter(p=>p.scope===scope&&p.name.toLowerCase().includes(q)).map(p=>new Option(p.name+' · '+p.ids.length+' треков',p.name)));if(Array.from(target.options).some(x=>x.value===prev))target.value=prev;target.disabled=input('appendNew').checked;input('appendName').hidden=!input('appendNew').checked}
async function openAppend(ids:string[],newName?:string){if(identity.role==='guest'||!ids.length)return;appendOwner=identity;appendIDs=[...new Set(ids)];await fetchSaved();if(appendOwner!==identity)return;select('appendScope').options[1].hidden=identity.role!=='admin';select('appendScope').options[1].disabled=identity.role!=='admin';select('appendScope').value=identity.role==='admin'&&location.pathname==='/admin'?'public':'personal';select('appendScope').hidden=identity.role!=='admin';input('appendNew').checked=newName!==undefined;input('appendName').value=newName??'';input('appendSearch').value='';el('appendStatus').textContent='';el('appendCount').textContent=appendIDs.length+' композиций. Дубликаты будут пропущены.';renderAppend();appendDialog.showModal()}
input('appendSearch').oninput=renderAppend;select('appendScope').onchange=renderAppend;input('appendNew').onchange=renderAppend;btn('appendCancel').onclick=()=>appendDialog.close();
btn('appendCommit').onclick=async()=>{if(appendOwner!==identity||identity.role==='guest')return;const create=input('appendNew').checked,name=create?input('appendName').value.trim():select('appendTarget').value;if(!name){el('appendStatus').textContent='Выберите или создайте плейлист';return}btn('appendCommit').disabled=true;try{const scope=select('appendScope').value==='public'?'playlists':'personal-playlists',ids=appendIDs.slice();let added=0,skipped=0,unavailable=0;for(let offset=0;offset<ids.length;offset+=10000){if(appendOwner!==identity)throw Error('Сессия изменилась');el('appendStatus').textContent='Добавление: '+offset+' / '+ids.length;const r=await api<{added:number,skipped:number,unavailable:number}>(scope+'/append','POST',JSON.stringify({name,ids:ids.slice(offset,offset+10000),create:create&&offset===0}));added+=r.added;skipped+=r.skipped;unavailable+=r.unavailable??0;el('adminAddStatus').textContent='Добавлено: '+added+' · дубликатов: '+skipped+' · недоступно: '+unavailable}await fetchSaved();if(appendOwner!==identity)return;appendDialog.close();const report='Плейлист сохранён · добавлено: '+added+' · дубликатов: '+skipped+' · недоступно: '+unavailable;message(report);el('adminAddStatus').textContent=report}catch(e){el('appendStatus').textContent=String(e)}finally{btn('appendCommit').disabled=false}};
const eqInputs:HTMLInputElement[]=[],eqSkinInputs:HTMLInputElement[]=[];
function eqChange(){changeVolume();pref();syncEQ();renderWSZ()}
function syncEQ(){const item=imported.get(skin),skinned=!!item&&hasEQFrame(item.skin);el('eqNative').hidden=skinned;el('eqSkin').hidden=!skinned;input('eqEnabled').checked=eq.enabled;btn('eqSkinOn').setAttribute('aria-pressed',String(eq.enabled));input('balance').value=String(eq.balance*100);input('wszBalance').value=String(eq.balance*100);el('balanceValue').textContent=eq.balance===0?'0':Math.round(Math.abs(eq.balance)*100)+(eq.balance<0?' L':' R');for(const [i,v] of [eq.preamp,...eq.bands].entries()){for(const slider of [eqInputs[i],eqSkinInputs[i]]){if(!slider)continue;slider.value=String(v);slider.title=(v>0?'+':'')+v+' dB';slider.setAttribute('aria-valuetext',v+' dB')}}if(skinned)drawEQ(el<HTMLCanvasElement>('eqCanvas'),item!.skin,eq)}
for(const [i,label] of ['PRE',...frequencies.map(f=>f>=1000?f/1000+'k':String(f))].entries()){const make=()=>{const slider=document.createElement('input');slider.type='range';slider.min='-12';slider.max='12';slider.step='1';slider.value='0';slider.setAttribute('aria-label',label+' dB');slider.oninput=()=>{if(i===0)eq.preamp=Number(slider.value);else eq.bands[i-1]=Number(slider.value);eqChange()};slider.ondblclick=()=>{slider.value='0';slider.dispatchEvent(new Event('input'))};return slider};const a=make(),b=make(),wrap=document.createElement('label');wrap.className='eq-band';wrap.append(a,label);el('eqBands').append(wrap);eqInputs.push(a);eqSkinInputs.push(b);b.className='eq-skin-slider';b.style.left=eqSliderX[i]/275*100+'%';el('eqSkinControls').append(b)}
function toggleEQ(){el('eqPanel').hidden=!el('eqPanel').hidden;syncEQ();renderWSZ();fitQueue();clampWindow()}
btn('eqToggle').onclick=btn('wszEQ').onclick=toggleEQ;btn('eqClose').onclick=btn('eqSkinClose').onclick=toggleEQ;
input('eqEnabled').onchange=()=>{eq.enabled=input('eqEnabled').checked;eqChange()};btn('eqSkinOn').onclick=()=>{eq.enabled=!eq.enabled;eqChange()};
function resetEQ(){eq={...flat(),enabled:eq.enabled,balance:eq.balance};eqChange()}
btn('eqReset').onclick=btn('eqSkinReset').onclick=resetEQ;
btn('eqNativePresets').onclick=btn('eqSkinPresets').onclick=()=>{el('eqPresetTools').hidden=!el('eqPresetTools').hidden;fitQueue();clampWindow()};btn('eqApplyPreset').onclick=()=>{const presets:Record<string,number[]>={flat:Array(10).fill(0),rock:[5,3,-1,-3,0,3,5,5,3,2],pop:[-1,2,4,4,1,-1,-2,0,2,3],bass:[6,5,3,1,0,-1,-2,-2,-2,-2],voice:[-4,-2,1,3,4,4,2,0,-2,-3],treble:[-2,-1,0,0,1,2,4,5,6,6]};eq.bands=[...(presets[select('eqPreset').value]??presets.flat)];eq.preamp=-Math.max(0,...eq.bands);eq.enabled=true;eqChange()};
for(const id of ['balance','wszBalance']){input(id).oninput=()=>{eq.balance=Number(input(id).value)/100;eqChange()};input(id).ondblclick=()=>{eq.balance=0;eqChange()}}
btn('queueActionsToggle').onclick=()=>{if(el('playlistBody').hidden){el('playlistBody').hidden=false;followCurrent()}el('playlistActions').hidden=!el('playlistActions').hidden;el('playerSettings').hidden=true;el('wszActionMenu').hidden=true;fitQueue();clampWindow()};
// CHIP is an attached drawer; never move the queue or resize the player on desktop.
let renderedChipCount=0,renderedChipKind='',chipWanted=false;
function positionChip(){
 const panel=el('chipPanel');
 if(win.hidden||panel.hidden||mobile.matches)return;
 let b=win.getBoundingClientRect();
 const desired=244+Math.max(0,renderedChipCount-1)*232;
 const available=innerWidth-b.width-12;
 const docked=visDialog.open&&!visDialog.classList.contains('overlay')&&!visDialog.classList.contains('expanded')&&!document.fullscreenElement;
 const reserve=docked&&available>=desired+190?190:0;
 // Fit the drawer in the available horizontal space. Its chip grid can
 // scroll sideways if the viewport cannot show all full-width columns.
 // If a resized player occupies nearly the entire desktop, keep the
 // inspector reachable as an overlay within the player.
 if(available<170){
  panel.dataset.side='inside';panel.style.setProperty('--chip-width',Math.min(desired,b.width-12)+'px');
  panel.style.setProperty('--chip-max-height',Math.max(100,innerHeight-b.top-8)+'px');return;
 }
 panel.style.setProperty('--chip-width',Math.min(desired,available-reserve)+'px');
 const width=panel.offsetWidth+6;
 const side=drag?.side==="left"||drag?.side==="right"?drag.side:chipSide(b.left,b.right,innerWidth,width);
 const min=side==='right'?reserve:width,max=innerWidth-b.width-(side==='right'?width:reserve);
 const left=Math.max(0,Math.min(innerWidth-b.width,Math.max(min,Math.min(max,b.left))));
 if(Math.abs(left-b.left)>1){win.style.left=left+'px';win.style.right='auto';b=win.getBoundingClientRect()}
 panel.dataset.side=side;
 panel.style.setProperty('--chip-max-height',Math.max(100,innerHeight-b.top-4)+'px');
}
function setChipOpen(open:boolean,focus=false,remember=true){
 const panel=el('chipPanel'),toggle=btn('chipToggle');
 if(open&&toggle.hidden)return;
 if(remember)chipWanted=open;
 if(open&&visDialog.open&&(mobile.matches||innerWidth-win.offsetWidth<440)&&!visDialog.classList.contains('overlay'))visDialog.close();
 panel.hidden=!open;win.classList.toggle('chip-open',open);
 toggle.setAttribute('aria-expanded',String(open));
 if(focus)(open?btn('chipClose'):toggle).focus({preventScroll:true});
 positionChip();queueRows.refresh();
}
function syncSubsong(t:Track|undefined){
 const label=el('subsongTools'),control=select('subsongSelect'),count=t?.songs??0;label.hidden=count<2;
 if(count<2)return;
 if(control.options.length!==count)control.replaceChildren(...Array.from({length:count},(_,i)=>new Option(String(i+1),String(i+1))));
 control.value=String(t?.song??t?.defaultSong??1);
}
select('subsongSelect').onchange=()=>{
 const t=queue[current],n=Number(select('subsongSelect').value);if(!t||!Number.isInteger(n)||n<1||n>(t.songs??0))return;
 const next=songTrack(t,n);if(next.id===t.id)return;
 const i=queue.findIndex(x=>x.id===next.id);leaveStation();
 if(i>=0){void playAt(i);return}
 stopPlayback();queue[current]=next;failed.clear();bag=[];history=[];renderQueue();updateNow();void playAt(current,false);
};
function chipPlayer(){return ay instanceof PT3Music?ay:ay instanceof TrackerMusic&&queue[current]?.mode==='sid'?ay:undefined}
function chipHex(n:number){return (n??0).toString(16).toUpperCase().padStart(2,'0')}
function chipText(id:string,value:string){const node=el(id);if(node.textContent!==value)node.textContent=value}
function buildChipInspector(count:number,isSID:boolean){
 const grid=el('chipChannels');grid.style.setProperty('--chip-count',String(count));grid.dataset.kind=isSID?'sid':'ay';grid.scrollLeft=0;
 grid.replaceChildren(...Array.from({length:count},(_,c)=>{
  const group=document.createElement('fieldset'),legend=document.createElement('legend'),channels=document.createElement('div');
  legend.textContent=(isSID?'SID':'Чип')+' '+(c+1);channels.className='chip-channels';group.append(legend,channels);
  for(let i=0;i<3;i++){
   const index=c*3+i,b=document.createElement('button');b.id='chipMute'+index;b.type='button';
   b.onclick=()=>{if(isSID){sidMuteSettings[index]=!sidMuteSettings[index];changeSID()}else{chipSettings.muted[index]=!chipSettings.muted[index];changeChip()}};
   channels.append(b);
  }
  const voices=document.createElement('div');voices.className='chip-voices';
  for(let i=0;i<3;i++){
   const index=c*3+i,voice=document.createElement('div'),label=document.createElement('small');voice.className='chip-voice';label.id='chipVoice'+index;label.textContent=isSID?'—\n—\n—':'—\n—';voice.append(label);
   {const canvas=document.createElement('canvas');canvas.id='chipScope'+index;canvas.width=240;canvas.height=44;canvas.setAttribute('aria-label','Осциллограмма канала '+(index+1));voice.append(canvas)}
   voices.append(voice);
  }
  const meta=document.createElement('small');meta.id='chipMeta'+c;meta.className='chip-meta';
  const details=document.createElement('details'),summary=document.createElement('summary'),regs=document.createElement('div');summary.textContent=isSID?'Записи регистров (HEX)':'Регистры (HEX)';regs.className='chip-registers';
  for(let i=0;i<(isSID?25:14);i++){const cell=document.createElement('span'),addr=document.createElement('small'),value=document.createElement('b');addr.textContent=chipHex(i);value.id='chipReg'+c+'-'+i;value.textContent='--';cell.append(addr,value);regs.append(cell)}
  details.open=true;details.append(summary,regs);group.append(voices,meta,details);return group;
 }));
}
function paintChipScope(canvas:HTMLCanvasElement,samples:Float32Array|undefined,channel:number){
 const ctx=canvas.getContext('2d');if(!ctx)return;
 const w=canvas.width,h=canvas.height;ctx.clearRect(0,0,w,h);
 ctx.strokeStyle='#80808055';ctx.lineWidth=1;ctx.beginPath();ctx.moveTo(0,h/2);ctx.lineTo(w,h/2);ctx.stroke();
 if(!samples||samples.length<6)return;
 const n=samples.length/3,scale=h*.43;
 ctx.strokeStyle=['#7dd9a3','#e7c56e','#87b8f1'][channel];ctx.beginPath();
 for(let i=0;i<n;i++){const x=i*w/(n-1),y=h/2-Math.max(-1,Math.min(1,samples[i*3+channel]))*scale;if(!i)ctx.moveTo(x,y);else ctx.lineTo(x,y)}ctx.stroke();
}
function renderChipSnapshot(c:number,s:ChipSnapshot){
 const r=s.registers;
 for(let i=0;i<r.length;i++)chipText('chipReg'+c+'-'+i,chipHex(r[i]));
 for(let i=0;i<3;i++){
  const index=c*3+i;chipText('chipVoice'+index,chipVoiceLabel(s,i));
  paintChipScope(el<HTMLCanvasElement>('chipScope'+index),s.scope,i);
 }
 if(s.kind==='ay'){
  chipText('chipMeta'+c,'Шум: '+(r[6]&31)+' · ENV '+((r[12]<<8)|r[11])+' / '+chipHex(r[13])+'\n'+(s.clock/1000000).toFixed(3)+' MHz');
 }else{
  chipText('chipMeta'+c,'VOL '+(r[24]&15)+' · FC '+((r[22]<<3)|(r[21]&7))+' · RES '+(r[23]>>4)+'\n'+(s.model??'SID'));
 }
}
function syncChipPanel(){
 const player=chipPlayer(),isSID=player instanceof TrackerMusic;
 const count=player?.chipCount??0,toggle=btn('chipToggle'),panel=el('chipPanel');
 toggle.hidden=!count;
 if(!count){
  player?.setChipInspect(false);
  if(!panel.hidden)setChipOpen(false,false,false);
  renderedChipCount=0;renderedChipKind='';return;
 }
 const kind=isSID?'sid':'ay';
 if(count!==renderedChipCount||kind!==renderedChipKind){
  renderedChipCount=count;renderedChipKind=kind;buildChipInspector(count,isSID);positionChip();
  el('chipModelRow').hidden=el('chipLayoutRow').hidden=isSID;
  el('chipInspectorNote').textContent=isSID?'SID: выходы голосов до аналогового фильтра и микшера. G/S/R/T — GATE/SYNC/RING/TEST. Частота номинальная; показаны записываемые регистры 00–18.':'Осциллограммы: выходы каналов до стереомикса и фильтров. T — тон, N — шум, ENV — огибающая.';
 }
 if(panel.hidden&&chipWanted)setChipOpen(true,false,false);
 player?.setChipInspect(!panel.hidden&&!win.hidden&&!document.hidden);
 if(panel.hidden||win.hidden||document.hidden)return;
 select('chipModel').value=chipSettings.model;select('chipLayout').value=chipSettings.layout;
 const models=player?.chipModels??[];
 const label=isSID?'reSIDfp · '+models.join(' + '):(chipSettings.model==='auto'?models.map(n=>n?'YM2149':'AY-3-8910').join(' + '):chipSettings.model==='ym'?'YM2149':'AY-3-8910');
 const info=(isSID?count+' SID · '+count*3+' голосов · ':count===2?'TurboSound · 6 каналов · ':'3 канала · ')+label;
 chipText('chipInfo',info);
 for(let i=0;i<count*3;i++){
  const b=btn('chipMute'+i),muted=isSID?sidMuteSettings[i]:chipSettings.muted[i],ch=isSID?'V'+(i%3+1):'ABC'[i%3];
  const text=ch+(muted?' · MUTE':' · ON');if(b.textContent!==text)b.textContent=text;
  b.setAttribute('aria-pressed',String(muted));b.setAttribute('aria-label','Чип '+(Math.floor(i/3)+1)+', канал '+ch+(muted?', включить':', отключить'));
 }
 player?.chipSnapshot.forEach((s,c)=>{if(c<count&&s.kind===kind)renderChipSnapshot(c,s)});
}
function changeChip(){chipSettings=normalizeChipSettings(chipSettings);if(ay instanceof PT3Music)ay.setChipSettings(chipSettings);pref();syncChipPanel()}
function changeSID(){sidMuteSettings=sidMuted(sidMuteSettings);if(ay instanceof TrackerMusic)ay.setSIDMuted(sidMuteSettings);pref();syncChipPanel()}
btn('chipToggle').onclick=()=>{setChipOpen(el('chipPanel').hidden,true);syncChipPanel();positionVisual()};
btn('chipClose').onclick=()=>{setChipOpen(false,true);positionVisual()};
select('chipModel').onchange=()=>{chipSettings=normalizeChipSettings({...chipSettings,model:select('chipModel').value});changeChip()};
select('chipLayout').onchange=()=>{chipSettings=normalizeChipSettings({...chipSettings,layout:select('chipLayout').value});changeChip()};
btn('chipReset').onclick=()=>{if(chipPlayer() instanceof TrackerMusic){sidMuteSettings=sidMuted([]);changeSID()}else{chipSettings=defaultChipSettings();changeChip()}};
new ResizeObserver(positionChip).observe(win);
installServiceIcons();if(matchMedia('(max-width:760px)').matches){el('folderTreeBody').hidden=true;btn('toggleFolders').setAttribute('aria-expanded','false')}readTaste();settings();changeVolume();syncEQ();renderQueue();updateNow();applyRole();routePage();void restoreQueue();void initIdentity();document.addEventListener('visibilitychange',()=>{if(!document.hidden)void initIdentity()});window.addEventListener('focus',()=>void initIdentity());setInterval(()=>{if(!document.hidden)void initIdentity()},60000);
void restoreSkins().then(()=>{if(sharedToken)void loadSharedQueue()});void loadServiceTheme();

const metadataFields=[['title','Название'],['author','Автор'],['group','Группа'],['year','Год'],['platform','Платформа'],['chip','Звуковой чип']] as const;
let metadataIDs:string[]=[];
const metadataDialog=el<HTMLDialogElement>('metadataDialog');
function openMetadata(ids:string[],tracks:Track[]=[]){
 if(identity.role!=='admin'||!ids.length||ids.length>10000)return;
 metadataIDs=[...new Set(ids)];
 const single=metadataIDs.length===1?[...tracks,...adminFolderTracks,...viewTracks,...queue,...detailTracks,...library].find(t=>t.id===metadataIDs[0]):undefined;
 el('metadataCount').textContent=metadataIDs.length+' треков';
 el('metadataStatus').textContent='';
 el('metadataFields').replaceChildren(...metadataFields.map(([key,label])=>{
  const row=document.createElement('label');row.className='metadata-field';const title=document.createElement('span');title.textContent=label;
  const mode=document.createElement('select');mode.dataset.field=key;mode.setAttribute('aria-label',label+': действие');
  mode.add(new Option('Не менять','keep'));mode.add(new Option('Установить','set'));mode.add(new Option('Восстановить из файла','reset'));
  const value=document.createElement('input');value.dataset.field=key;value.maxLength=512;value.value=single?.[key]??'';value.disabled=true;value.setAttribute('aria-label',label);
  mode.onchange=()=>{value.disabled=mode.value!=='set'};
  row.append(title,mode,value);
  const origin=single?.metadataOrigins?.[key];if(origin){const a=document.createElement('a');a.textContent='ZX-Art #'+origin.id+' · '+(origin.method==='sha256'?'SHA-256':origin.method==='tags'?'автор + название + формат':origin.method==='bulk'?'массовое подтверждение':'подтверждено вручную');a.title=new Date(origin.updated*1000).toLocaleString();a.href=origin.url;a.target='_blank';a.rel='noopener noreferrer';row.append(a)}
  return row;
 }));
 metadataDialog.showModal();
}
btn('editMetadata').onclick=()=>openMetadata([...selectedTrackIDs]);
btn('adminEditMetadata').onclick=()=>void withAdminTracks([...adminSelected.values()],ts=>openMetadata(ts.map(t=>t.id),ts));
btn('metadataCancel').onclick=()=>metadataDialog.close();
btn('metadataSave').onclick=async()=>{
 if(identity.role!=='admin'||btn('metadataSave').disabled)return;
 const fields:Record<string,string|null>={};
 for(const [key] of metadataFields){
  const mode=el('metadataFields').querySelector<HTMLSelectElement>('select[data-field="'+key+'"]')!.value;
  if(mode==='reset')fields[key]=null;
  if(mode==='set')fields[key]=el('metadataFields').querySelector<HTMLInputElement>('input[data-field="'+key+'"]')!.value;
 }
 if(!Object.keys(fields).length){el('metadataStatus').textContent='Выберите поля для изменения';return}
 btn('metadataSave').disabled=true;
 try{
  const result=await api<{updated:number}>('admin/metadata','PATCH',JSON.stringify({ids:metadataIDs,fields}));
  await fetchLibrary();
  metadataDialog.close();message('Метаданные обновлены: '+result.updated);
 }catch(e){el('metadataStatus').textContent=String(e)}finally{btn('metadataSave').disabled=false}
};


type ZXStatus={state:string,phase:string,mode:string,verify:boolean,authorOffset:number,authorTotal:number,musicOffset:number,catalogTotal:number,total:number,checked:number,matched:number,tagged:number,proposed:number,approved:number,pending:number,reviewTagged:number,reviewBulk:number,reviewManual:number,notFound:number,skipped:number,errors:number,error?:string};
type ZXRecord={id:number,title:string,author?:string,year?:string|number,url:string,type:string};
type ZXMatch={trackID:string,name:string,records:ZXRecord[]};
type ZXConfidence='tags'|'filename'|'single'|'ambiguous';
type ZXReview={id:string,confidence:ZXConfidence,sourceID?:number};
const zxartDialog=el<HTMLDialogElement>('zxartDialog');
const zxLabels:Record<ZXConfidence,string>={tags:'Автор + название + формат',filename:'Имя файла + формат',single:'Единственный кандидат',ambiguous:'Неоднозначное совпадение'};
let zxartIDs:string[]=[],zxartOffset=0,zxartTimer:number|undefined,zxartEpoch=0,zxartBusy=false,zxartState='idle',zxartLastChecked=-1,zxartReview:ZXReview[]=[],zxartSelected=new Set<string>(),zxartBulkStop=false,zxartBulkRunning=false,zxartMatchesEpoch=0;
function zxartOpen(ids:string[]=[]){
 if(identity.role!=='admin')return;
 zxartIDs=[...new Set(ids)];zxartOffset=0;zxartLastChecked=-1;zxartEpoch++;zxartState='loading';zxartReview=[];zxartSelected.clear();select('zxartFilter').value='all';el('zxartBulkStatus').textContent='';el('zxartScope').textContent=ids.length?'Выбранные композиции: '+ids.length:'Вся библиотека';el('zxartMatches').replaceChildren();zxartDialog.showModal();syncZXButtons();void loadZXArt();
}
function zxFiltered(){const filter=select('zxartFilter').value;return zxartReview.filter(r=>filter==='all'||r.confidence===filter)}
function syncZXButtons(){
 const blocked=zxartBusy||['running','loading'].includes(zxartState);
 btn('zxartApplyTrusted').disabled=blocked||!zxartReview.some(x=>x.confidence==='tags');
 btn('zxartApplySelected').disabled=blocked||!zxartSelected.size;
 btn('zxartSelectAll').disabled=blocked||!zxFiltered().some(x=>x.sourceID);
 btn('zxartSelectNone').disabled=blocked||!zxartSelected.size;
 btn('zxartBulkStop').hidden=!zxartBulkRunning;
 select('zxartFilter').disabled=zxartBulkRunning;
 select('zxartMode').disabled=zxartBulkRunning;
 btn('zxartStart').disabled=blocked;btn('zxartResume').disabled=blocked||!['paused','failed'].includes(zxartState);
 el('zxartSelectedCount').textContent='Выбрано: '+zxartSelected.size.toLocaleString('ru-RU');
 el('zxartMatches').querySelectorAll<HTMLButtonElement|HTMLInputElement>('button,input').forEach(e=>e.disabled=blocked||e.dataset.ambiguous==='1');
}
async function loadZXReview(){
 const epoch=zxartEpoch,items=await api<ZXReview[]>('admin/zxart/review');
 if(epoch!==zxartEpoch||!zxartDialog.open)return;
 const scope=new Set(zxartIDs);
 zxartReview=items.filter(x=>!scope.size||scope.has(x.id));
 const valid=new Set(zxartReview.filter(x=>x.sourceID).map(x=>x.id));for(const id of zxartSelected)if(!valid.has(id))zxartSelected.delete(id);
 el('zxartConfidenceCounts').textContent=Object.entries(zxLabels).map(([k,label])=>label+': '+zxartReview.filter(x=>x.confidence===k).length).join(' · ');
 await loadZXArtMatches();
}
async function loadZXArtMatches(){
 const epoch=zxartEpoch,request=++zxartMatchesEpoch,filtered=zxFiltered();
 if(zxartOffset>=filtered.length)zxartOffset=Math.max(0,Math.floor((filtered.length-1)/50)*50);
 const offset=zxartOffset,page=filtered.slice(offset,offset+50),map=new Map(page.map(x=>[x.id,x]));
 const items=page.length?await api<ZXMatch[]>('admin/zxart/matches?ids='+encodeURIComponent(page.map(x=>x.id).join(','))):[];
 if(epoch!==zxartEpoch||request!==zxartMatchesEpoch||!zxartDialog.open)return;
 const localTracks=await resolveIDs(items.map(m=>m.trackID));if(epoch!==zxartEpoch||request!==zxartMatchesEpoch||!zxartDialog.open)return;const byID=new Map(localTracks.map(t=>[t.id,t]));
 el('zxartPage').textContent=items.length?(offset+1)+'–'+(offset+items.length)+' из '+filtered.length:'Нет записей';btn('zxartPrev').disabled=offset===0;btn('zxartNext').disabled=offset+50>=filtered.length;
 el('zxartMatches').replaceChildren(...items.map(m=>{
  const summary=map.get(m.trackID)!,group=document.createElement('div');group.className='catalog-row';const info=document.createElement('div');info.className='info';
  const heading=document.createElement('label'),check=document.createElement('input'),title=document.createElement('strong');check.type='checkbox';check.checked=zxartSelected.has(m.trackID);check.dataset.ambiguous=summary.sourceID?'0':'1';check.setAttribute('aria-label','Выбрать '+m.name);check.onchange=()=>{if(check.checked)zxartSelected.add(m.trackID);else zxartSelected.delete(m.trackID);syncZXButtons()};title.textContent=m.name+' · '+zxLabels[summary.confidence];heading.append(check,title);info.append(heading);
  const local=byID.get(m.trackID);if(local){const sub=document.createElement('small');sub.textContent=[local.path,local.author,local.title].filter(Boolean).join(' · ');info.append(sub)}
  for(const candidate of m.records){
   const line=document.createElement('div'),a=document.createElement('a');a.href=candidate.url;a.target='_blank';a.rel='noopener noreferrer';a.textContent=[candidate.author,candidate.title,candidate.year].filter(Boolean).join(' — ')+(candidate.id===summary.sourceID?' · рекомендован':'');
   const approve=action('Применить',async()=>{
    if(zxartState==='running'||zxartBusy)return;
    zxartBusy=true;syncZXButtons();try{await api('admin/zxart/approve','POST',JSON.stringify({id:m.trackID,sourceID:candidate.id,mode:select('zxartMode').value}));zxartSelected.delete(m.trackID);zxartLastChecked=-1;await loadZXArt()}catch(e){el('zxartStatus').textContent=String(e)}finally{zxartBusy=false;syncZXButtons()}
   });line.append(a,approve);info.append(line)
  }
  group.append(info);return group
 }));
 syncZXButtons();
}
async function zxApplyBulk(trusted:boolean){
 if(zxartBusy||zxartState==='running')return;
 const items=zxartReview.filter(x=>x.sourceID&&(trusted?x.confidence==='tags':zxartSelected.has(x.id))).map(x=>({id:x.id,sourceID:x.sourceID!}));if(!items.length)return;
 const mode=select('zxartMode').value;
 if(!confirm('Применить метаданные к '+items.length+' композициям?'+(mode==='force'?' Существующие поля, включая ручные, будут заменены.':'')+(!trusted?' Выбранные совпадения могут относиться к другой версии композиции.':'')))return;
 zxartBusy=zxartBulkRunning=true;zxartBulkStop=false;syncZXButtons();const epoch=zxartEpoch,progress=el<HTMLProgressElement>('zxartBulkProgress');progress.hidden=false;progress.max=items.length;progress.value=0;
 let applied=0,skipped=0,processed=0,error='';
 try{for(let i=0;i<items.length&&!zxartBulkStop&&epoch===zxartEpoch;i+=128){
  const batch=items.slice(i,i+128);const r=await api<{applied:number,skipped:number}>('admin/zxart/bulk','POST',JSON.stringify({mode,items:batch}));applied+=r.applied;skipped+=r.skipped;processed+=batch.length;progress.value=processed;
  el('zxartBulkStatus').textContent='Обработано: '+processed+' / '+items.length+' · Применено: '+applied+' · Пропущено: '+skipped;
 }}catch(e){error=String(e)}finally{
  zxartBusy=zxartBulkRunning=false;
  el('zxartBulkStatus').textContent=(error?'Ошибка: '+error+' · ':processed<items.length?'Остановлено · ':'Готово · ')+'Применено: '+applied+' · Пропущено: '+skipped+' · Осталось: '+(items.length-processed);
  if(epoch===zxartEpoch&&zxartDialog.open){zxartLastChecked=-1;await loadZXArt();syncZXButtons()}
 }
}
async function loadZXArt(){
 window.clearTimeout(zxartTimer);const epoch=zxartEpoch;
 if(!zxartDialog.open||identity.role!=='admin')return;
 try{
  const s=await api<ZXStatus>('admin/zxart');if(epoch!==zxartEpoch||!zxartDialog.open)return;zxartState=s.state;
  const running=s.state==='running',paused=['paused','failed'].includes(s.state);
  btn('zxartStart').disabled=running;btn('zxartPause').disabled=!running;btn('zxartResume').disabled=!paused;btn('zxartCancel').disabled=!running&&!paused;
  const states:Record<string,string>={idle:'Не запускалось',running:'Выполняется',paused:'Пауза',failed:'Ошибка — можно продолжить',done:'Завершено',cancelled:'Отменено'};
  const phase=s.phase==='authors'?'Авторы: '+s.authorOffset+' / '+s.authorTotal:s.phase==='catalog'?'Каталог: '+s.musicOffset+' / '+s.catalogTotal:'Обработка библиотеки: '+s.checked+' / '+s.total;
  el('zxartStatus').textContent=(states[s.state]??s.state)+(s.state==='idle'?'':' · '+phase)+(s.error?' · '+s.error:'');
  const progress=el<HTMLProgressElement>('zxartProgress');progress.max=Math.max(1,s.phase==='authors'?s.authorTotal:s.phase==='catalog'?s.catalogTotal:s.total);progress.value=s.phase==='authors'?s.authorOffset:s.phase==='catalog'?s.musicOffset:s.phase==='matching'?s.checked:0;
  el('zxartCounts').textContent='Подтверждено по файлу: '+s.matched+' · По тегам: '+s.reviewTagged+' · Массово: '+s.reviewBulk+' · Вручную: '+s.reviewManual+' · На проверку: '+s.pending+' · Не найдено: '+s.notFound+' · Пропущено: '+s.skipped+' · Ошибок: '+s.errors;
  if(!running&&zxartLastChecked!==s.checked){zxartLastChecked=s.checked;await loadZXReview();if(s.state!=='idle'&&(s.matched>0||s.reviewTagged>0||s.reviewBulk>0||s.reviewManual>0))await fetchLibrary()}
  syncZXButtons();if(running&&epoch===zxartEpoch&&zxartDialog.open)zxartTimer=window.setTimeout(()=>void loadZXArt(),1500)
 }catch(e){if(epoch===zxartEpoch)el('zxartStatus').textContent=String(e)}
}
async function controlZXArt(actionName:string){
 if(zxartBusy)return;
 const mode=select('zxartMode').value;
 if(actionName==='start'&&['paused','failed'].includes(zxartState)&&!confirm('Начать новую задачу вместо продолжения предыдущей? Уже сохранённые метаданные останутся.'))return;
 if(actionName==='start'&&mode==='force'&&!confirm('Заменить существующие метаданные, включая введённые вручную, при подтверждённых совпадениях?'))return;
 zxartBusy=true;try{await api('admin/zxart','POST',JSON.stringify({action:actionName,mode,verify:input('zxartVerify').checked,refresh:input('zxartRefreshCatalog').checked,ids:actionName==='start'?zxartIDs:[]}));zxartLastChecked=-1;await loadZXArt()}catch(e){el('zxartStatus').textContent=String(e)}finally{zxartBusy=false;syncZXButtons()}
}
btn('zxartOpen').onclick=()=>zxartOpen();btn('metadataZXArt').onclick=()=>{metadataDialog.close();zxartOpen(metadataIDs)};
btn('zxartClose').onclick=()=>zxartDialog.close();zxartDialog.onclose=()=>{zxartBulkStop=true;zxartEpoch++;window.clearTimeout(zxartTimer)};
btn('zxartStart').onclick=()=>void controlZXArt('start');btn('zxartPause').onclick=()=>void controlZXArt('pause');btn('zxartResume').onclick=()=>void controlZXArt('resume');btn('zxartCancel').onclick=()=>void controlZXArt('cancel');btn('zxartRefresh').onclick=()=>void fetchLibrary();
select('zxartFilter').onchange=()=>{zxartOffset=0;void loadZXArtMatches().catch(e=>el('zxartStatus').textContent=String(e))};
btn('zxartSelectAll').onclick=()=>{for(const x of zxFiltered())if(x.sourceID)zxartSelected.add(x.id);void loadZXArtMatches().catch(e=>el('zxartStatus').textContent=String(e))};
btn('zxartSelectNone').onclick=()=>{zxartSelected.clear();void loadZXArtMatches().catch(e=>el('zxartStatus').textContent=String(e))};
btn('zxartApplyTrusted').onclick=()=>void zxApplyBulk(true);
btn('zxartApplySelected').onclick=()=>void zxApplyBulk(false);
btn('zxartBulkStop').onclick=()=>{zxartBulkStop=true};
btn('zxartPrev').onclick=()=>{zxartOffset=Math.max(0,zxartOffset-50);void loadZXArtMatches().catch(e=>el('zxartStatus').textContent=String(e))};btn('zxartNext').onclick=()=>{zxartOffset+=50;void loadZXArtMatches().catch(e=>el('zxartStatus').textContent=String(e))};
type DuplicateGroup={label:string;ids:string[];size?:number};
type DuplicateReport={state:'idle'|'running'|'done'|'cancelled';started?:string;total:number;candidates:number;checked:number;skipped:number;exact?:DuplicateGroup[];possible?:DuplicateGroup[]};
const duplicateDialog=el<HTMLDialogElement>('duplicateDialog'),duplicateGroupsRows=new VirtualRows(el('duplicateGroups'),64),duplicateTrackRows=new VirtualRows(el('duplicateTracks'),64);
let duplicateReport:DuplicateReport|undefined,duplicateIndex=-1,duplicateTimer:number|undefined,duplicateGeneration=0,duplicateBusy=false;
function duplicateGroups(){return select('duplicateMode').value==='possible'?duplicateReport?.possible??[]:duplicateReport?.exact??[]}
function renderDuplicates(){
 const report=duplicateReport,running=report?.state==='running';
 btn('duplicateStart').disabled=duplicateBusy||!!running;btn('duplicateCancel').disabled=duplicateBusy||!running;
 const progress=el<HTMLProgressElement>('duplicateProgress');progress.hidden=!running;
 if(running){if(report.candidates){progress.max=report.candidates;progress.value=report.checked}else progress.removeAttribute('value')}
 el('duplicateStatus').textContent=!report||report.state==='idle'?'Проверка ещё не выполнялась.':report.state==='running'?'Проверено '+report.checked+' / '+report.candidates+' файлов-кандидатов, пропущено '+report.skipped+'; всего в индексе '+report.total:report.state==='cancelled'?'Проверка остановлена. Запустите её снова.':'Снимок на '+new Date(report.started??'').toLocaleString()+' · '+report.total+' треков · '+report.checked+' проверено · '+report.skipped+' недоступно/изменено. Результат может устареть после изменения файлов.';
 const groups=duplicateGroups(),byID=new Map(library.map(t=>[t.id,t]));
 if(duplicateIndex>=groups.length)duplicateIndex=-1;
 el('duplicateCount').textContent=groups.length+' групп';
 duplicateGroupsRows.set(groups.length,i=>{
  const g=groups[i],first=byID.get(g.ids[0]),r=infoRow(select('duplicateMode').value==='exact'?(first?.title||first?.name||'Совпадение SHA-256'):g.label,g.ids.length+' файлов'+(g.size?' · '+g.size+' байт каждый':''));
  const b=action('Открыть',()=>{duplicateIndex=i;el('duplicateTracks').scrollTop=0;renderDuplicates()});b.setAttribute('aria-pressed',String(i===duplicateIndex));r.append(b);return r
 });
 if(!groups.length)el('duplicateGroups').textContent=report?.state==='done'?'Совпадений нет':'Результаты появятся после проверки';
 const selected=groups[duplicateIndex];
 el('duplicateDetailTitle').textContent=selected?'Файлы группы · '+selected.ids.length:'Файлы группы';
 duplicateTrackRows.set(selected?.ids.length??0,i=>{
  const id=selected!.ids[i],t=byID.get(id),r=infoRow(t?.title||t?.name||'Недоступный трек',t?[t.source,t.path,t.format.toUpperCase()].join(' / '):id);
  if(t){const b=action('+',()=>add([t]));b.title='Добавить в очередь';r.append(b)}
  return r
 });
 if(!selected)el('duplicateTracks').textContent='Выберите группу совпадений';
}
function scheduleDuplicatePoll(){
 window.clearTimeout(duplicateTimer);
 if(duplicateDialog.open&&duplicateReport?.state==='running')duplicateTimer=window.setTimeout(()=>void loadDuplicates(),1500)
}
async function loadDuplicates(method='GET'){
 if(identity.role!=='admin'||duplicateBusy)return;
 const generation=duplicateGeneration;duplicateBusy=true;renderDuplicates();
 try{
  const result=await api<DuplicateReport>('admin/duplicates',method);
  if(generation!==duplicateGeneration||identity.role!=='admin')return;
  duplicateReport=result;
  if(method==='POST')duplicateIndex=-1;
 }catch(e){if(generation===duplicateGeneration)message(String(e))}
 finally{if(generation===duplicateGeneration){duplicateBusy=false;renderDuplicates();scheduleDuplicatePoll()}}
}
btn('duplicateOpen').onclick=()=>{if(identity.role!=='admin')return;duplicateReport=undefined;duplicateIndex=-1;duplicateDialog.showModal();void ensureFullLibrary().then(()=>loadDuplicates()).catch(e=>message(String(e)))};
btn('duplicateClose').onclick=()=>duplicateDialog.close();
duplicateDialog.onclose=()=>{duplicateGeneration++;duplicateBusy=false;window.clearTimeout(duplicateTimer);duplicateReport=undefined;duplicateIndex=-1;el('duplicateGroups').replaceChildren();el('duplicateTracks').replaceChildren()};
btn('duplicateStart').onclick=()=>void loadDuplicates('POST');btn('duplicateCancel').onclick=()=>void loadDuplicates('DELETE');
select('duplicateMode').onchange=()=>{duplicateIndex=-1;el('duplicateGroups').scrollTop=el('duplicateTracks').scrollTop=0;renderDuplicates()};


const auditDialog=el<HTMLDialogElement>('auditDialog');
let auditAbort:AbortController|undefined,auditResults:{id:string;path:string;format:string;state:string;detail:string}[]=[];
btn('auditOpen').onclick=()=>{if(identity.role==='admin'&&!auditDialog.open){auditDialog.showModal();btn('auditStart').disabled=true;el('auditStatus').textContent='Загрузка каталога…';void ensureFullLibrary().then(()=>{if(auditDialog.open){btn('auditStart').disabled=false;el('auditStatus').textContent='Готово к проверке'}}).catch(e=>el('auditStatus').textContent=String(e))}};
btn('auditClose').onclick=()=>auditDialog.close();auditDialog.onclose=()=>auditAbort?.abort();
btn('auditCancel').onclick=()=>auditAbort?.abort();
btn('auditDownload').onclick=()=>{
 if(identity.role!=='admin'||!auditResults.length)return;
 const url=URL.createObjectURL(new Blob([JSON.stringify(auditResults,null,2)],{type:'application/json'})),a=document.createElement('a');
 a.href=url;a.download='runeamp-audit.json';a.click();setTimeout(()=>URL.revokeObjectURL(url),1000);
};
btn('auditStart').onclick=async()=>{
 if(identity.role!=='admin'||auditAbort)return;
 const controller=new AbortController();auditAbort=controller;const tracks=auditSelection(library,select('auditScope').value==='all'),progress=el<HTMLProgressElement>('auditProgress');
 auditResults=[];el('auditResults').replaceChildren();progress.max=Math.max(tracks.length,1);progress.value=0;
 btn('auditStart').disabled=select('auditScope').disabled=true;btn('auditCancel').disabled=false;btn('auditDownload').disabled=true;
 let ok=0,errors=0,warnings=0,listed=0;
 try{for(const t of tracks){
  if(controller.signal.aborted||identity.role!=='admin')break;
  let state='ok',detail='';
  try{const r=await auditTrack(t,AbortSignal.any([controller.signal,AbortSignal.timeout(30000)]));detail=r.seconds.toFixed(2)+' с PCM';if(r.rms<1e-5){state='warning';detail+=' · тишина в начале (не обязательно ошибка)'}}
  catch(e){if(controller.signal.aborted)break;detail=String(e instanceof Error?e.message:e);state=detail.startsWith('Проверка пропущена:')?'warning':'error'}
  if(identity.role!=='admin'||controller.signal.aborted)break;
  auditResults.push({id:t.id,path:t.source+'/'+t.path,format:t.format,state,detail});
  if(state==='ok')ok++;else{
   if(state==='error')errors++;else warnings++;
   if(listed<500){el('auditResults').append(infoRow(t.name,t.source+'/'+t.path+' · '+detail));listed++}
  }
  progress.value=auditResults.length;el('auditStatus').textContent='Проверено '+auditResults.length+' / '+tracks.length+' · успешно '+ok+' · ошибок '+errors+' · предупреждений '+warnings;
  // Yield to the UI; only one decoder or server request is active at a time.
  await new Promise<void>(r=>setTimeout(r,0));
 }}finally{
  auditAbort=undefined;btn('auditStart').disabled=select('auditScope').disabled=false;btn('auditCancel').disabled=true;btn('auditDownload').disabled=!auditResults.length;
  el('auditStatus').textContent=(controller.signal.aborted?'Остановлено':'Завершено')+' · '+auditResults.length+' / '+tracks.length+' · успешно '+ok+' · ошибок '+errors+' · предупреждений '+warnings+(errors+warnings>listed?' · полный список в JSON':'');
 }
};


function paintStationProgress(){
 const s=activeSmart;
 el('stationCycleCount').hidden=!s;
 if(s)el('stationCycleCount').textContent=fastLoad?.state===s?'Загрузка очереди · '+fastLoad.total.toLocaleString('ru-RU')+' треков':'Выбрано за цикл: '+s.cycle.seen.size.toLocaleString('ru-RU')+' / '+queue.length.toLocaleString('ru-RU');
 el('queuecount').title=s?'Радио: '+s.station.name+' · '+s.cycle.seen.size+' / '+queue.length:'';
}
function paintStation(){paintStationProgress();
 el('activeStationBar').hidden=!(activeSmart||stationRestore);
 btn('miniStationExit').hidden=btn('playerStationExit').hidden=!(activeSmart||stationRestore);
 el('activeStation').textContent=activeSmart?'Радио: '+activeSmart.station.name+(activeSmart.preview?' · предпросмотр':''):stationRestore?'Восстановление радио…':'';
}
function leaveStation(keepStart=false){
 if(!keepStart){radioRequest++;fastLoad?.controller.abort();fastLoad=undefined}
 activeSmart=undefined;stationRestore=undefined;stationPending=false;stationOffset=undefined;paintStation();
 if(queueRestored)scheduleQueueSave();
}
function exitStation(){if(fastLoad?.state&&fastLoad.state===activeSmart){fastLoad.exit=true;fastLoad.next=undefined;fastLoad.prev=false;message('Загрузка полной очереди для выхода из радио…');return}const pending=stationPending;leaveStation();if(pending)stopPlayback();updateNow()}
btn('stationExit').onclick=btn('miniStationExit').onclick=btn('playerStationExit').onclick=exitStation;
async function restoreSmartStation(){
 const state=stationRestore;
 if(!state||!identityReady||!queueRestored||stationRestoreBusy)return;
 stationRestoreBusy=true;paintStation();updateNow();
 try{
  if(state.owner!==stationOwner()){leaveStation();return}
  await loadFormatCatalog();const stations=await api<Station[]>('stations');
  if(stationRestore!==state)return;
  const station=stations.find(s=>s.id===state.id&&s.public);
  if(!station){leaveStation();message('Радиостанция больше не опубликована');return}
  const old=queue[current];
  const pool=await fetchStationTracks(station);if(stationRestore!==state)return;
  if(!pool.length){leaveStation();message('В радиостанции больше нет подходящих композиций');return}
  // Legacy batches marked all 50 as seen before playback. Do not lose their
  // unplayed tracks when migrating: start a fresh cycle at the saved song.
  const savedID=state.current??old?.id;
  queue=pool;current=queue.findIndex(t=>t.id===savedID);if(current<0)current=0;selected=current;
  const cycle=new StationCycle(queue,state.full?state.seen:[]);
  cycle.mark(current);
  stationOffset=savedID===queue[current].id&&['native','module'].includes(queue[current].mode)?{id:savedID,seconds:state.seconds}:undefined;
  activeSmart={station,cycle,refreshed:Date.now(),preview:false};stationRestore=undefined;
  if(state.full){shuffle=state.shuffle??shuffle;repeat=state.repeat??repeat;shuffleProfile=state.profile??shuffleProfile}
  else {shuffle=true;shuffleProfile=station.profile}
  syncStationModes();
  bag=[];history=[];failed.clear();paintStation();renderQueue();updateNow();followCurrent();message('Радиостанция восстановлена. Нажмите Play для продолжения.');
 }catch(e){if(stationRestore===state){leaveStation();message('Не удалось восстановить радио: '+String(e))}}
 finally{stationRestoreBusy=false;paintStation();updateNow()}
}
function stationTracks(station:Station){const dislikes=new Set(taste.dislikes);return stationPool(library,station).filter(t=>!dislikes.has(t.id))}
async function fetchStationTracks(station:Station){const dislikes=new Set(taste.dislikes);return (await api<Track[]>('stations/'+encodeURIComponent(station.id)+'/tracks')).filter(t=>!dislikes.has(t.id))}
function syncStationModes(){input('shuffle').checked=shuffle;select('repeat').value=repeat;select('shuffleProfile').value=shuffleProfile}
function beginStation(station:Station,pool:Track[],preview:boolean,first?:Track){
 leaveStation(!!first);stopPlayback();queueChanged=true;queue=pool;current=-1;selected=0;bag=[];history=[];failed.clear();
 shuffle=true;shuffleProfile=station.profile;syncStationModes();pref();
 const cycle=new StationCycle(queue),state={station,cycle,refreshed:Date.now(),preview};
 activeSmart=state;if(first&&fastLoad)fastLoad.state=state;
 paintStation();renderQueue();updateNow();void playAt(first?0:cycle.next(-1,shuffle,taste,shuffleProfile));
 return state
}
function startSmartStation(station:Station,preview=false){
 if(preview){void loadRadio(()=>api<Track[]>('admin/stations/preview?tracks=1&audience=admin','POST',JSON.stringify(station)).then(ts=>ts.filter(t=>!taste.dislikes.includes(t.id))),pool=>{if(pool.length)beginStation(station,pool,true);else message('Нет подходящих композиций (с учётом дизлайков)')});return}
 void startFastStation(station)
}
async function startFastStation(station:Station){
 if(fastLoad){if(fastLoad.state===activeSmart&&fastLoad.state)leaveStation();else{fastLoad.controller.abort();fastLoad=undefined}}
 const request=++radioRequest,owner=identity,load:FastLoad={controller:new AbortController(),total:0};
 fastLoad=load;message('Загрузка радиостанции…');
 // Activate Web Audio during the user's gesture, rather than after network IO.
 // Do not change the currently playing track until a new first track arrives.
 const gestureContext=ayContext??=new AudioContext();void resumeAudio(gestureContext).catch(()=>{});
 try{
  const response=await fetch('/api/stations/'+encodeURIComponent(station.id)+'/start',{method:'POST',headers:{'X-RuneAmp-Request':'1','Content-Type':'application/json'},body:JSON.stringify({likes:taste.likes,dislikes:taste.dislikes,recent:taste.recent,plays:taste.plays}),signal:load.controller.signal});
  const pool=await readStationStream<Track>(response,header=>{
   if(fastLoad!==load||request!==radioRequest||owner!==identity){load.controller.abort();throw Error('Запрос отменён')}
   if(!header.first){message('Нет доступных композиций: проверьте правила подборки, права доступа и дизлайки.');return}
   load.total=header.count;beginStation({...station,profile:normalizeShuffleProfile(header.profile)},[header.first],false,header.first);
   message('Загрузка очереди · '+header.count.toLocaleString('ru-RU')+' треков')
  });
  const state=load.state;if(fastLoad!==load||!state||activeSmart!==state)return;
  // Do not restart the decoder or reset the playhead. Rebind indices to
  // the complete sorted queue; the first track is already marked visited.
  const playing=queue[current],sel=queue[selected],bad=new Set([...failed].map(i=>queue[i]?.id)),visited=[...state.cycle.seen];
  queue=pool;current=playing?queue.findIndex(t=>t.id===playing.id):-1;selected=sel?queue.findIndex(t=>t.id===sel.id):current;
  state.cycle=new StationCycle(queue,visited);failed=new Set(queue.flatMap((t,i)=>bad.has(t.id)?[i]:[]));history=[];bag=[];
  fastLoad=undefined;
  if(load.exit)leaveStation();
  paintStation();renderQueue();updateNow();followCurrent();message('Радиостанция загружена · '+queue.length.toLocaleString('ru-RU')+' треков');
  if(!load.exit&&load.prev){const p=history.pop();void playAt(p??(current<0?queue.length-1:(current-1+queue.length)%queue.length),false)}
  else if(!load.exit&&load.next)void advanceStation(load.next.skip)
 }catch(e){
  if(fastLoad===load&&!load.controller.signal.aborted){
   const state=load.state;fastLoad=undefined;
   // If the remainder failed, do not pretend a one-track cycle is complete.
   // Preserve the currently playing song and let the user restart the station.
   if(state&&activeSmart===state){if(load.next)stopPlayback();leaveStation();paintStation();updateNow()}
   message('Не удалось загрузить очередь радиостанции: '+String(e))
  }
 }finally{if(fastLoad===load)fastLoad=undefined}
}
async function advanceStation(skip=false){
 const state=activeSmart;if(!state||stationPending)return;
 if(state.cycle.left===0){
  if(repeat==='off'||skip&&failed.size>=queue.length){stopPlayback();updateNow();scheduleQueueSave();return}
  // Re-evaluate the whole selection at a new cycle. Refresh server metadata
  // only at the boundary, and never override the listener's playback modes.
  stationPending=true;const g=generation,last=queue[current]?.id;let refreshedPool:Track[]|undefined;
  try{
   if(Date.now()-state.refreshed>=600000&&!state.preview){
    try{
     const stations=await api<Station[]>('stations');
     if(activeSmart!==state||generation!==g||!stationPending)return;
     const updated=stations.find(s=>s.id===state.station.id);
     if(!updated){leaveStation();stopPlayback();updateNow();message('Радиостанция больше не опубликована');return}
     const tracks=await fetchStationTracks(updated);
     if(activeSmart!==state||generation!==g||!stationPending)return;
     state.station=updated;refreshedPool=tracks;state.refreshed=Date.now();
    }catch(e){if(activeSmart!==state||generation!==g||!stationPending)return;state.refreshed=Date.now();message('Не удалось обновить радио: '+String(e))}
   }
   if(activeSmart!==state||generation!==g||!stationPending)return;
   if(repeat==='off'){stopPlayback();updateNow();return}
   const dislikes=new Set(taste.dislikes),pool=(refreshedPool??queue).filter(t=>!dislikes.has(t.id));
   if(!pool.length){leaveStation();stopPlayback();updateNow();message('В радиостанции больше нет подходящих композиций');return}
   recordListening(false);queue=pool;current=queue.findIndex(t=>t.id===last);selected=current;history=[];bag=[];failed.clear();state.cycle=new StationCycle(queue);
   paintStation();renderQueue();
  }finally{if(activeSmart===state&&generation===g)stationPending=false}
 }
 if(activeSmart!==state)return;
 const i=state.cycle.next(current,shuffle,taste,shuffleProfile);
 if(i>=0)void playAt(i);else{stopPlayback();updateNow()}
}
async function loadFormatCatalog(){if(stationCatalogReady)return;try{const fs=await api<FormatInfo[]>('formats');if(Array.isArray(fs)){setFormatCatalog(fs);stationCatalogReady=true;renderPublicStations()}}catch{}}
function renderPublicStations(){
 if(!['/','/radio'].includes(location.pathname))return;
 const items=publicStations.filter(s=>s.public&&(location.pathname==='/radio'||!s.homeHidden));
 el('customStationsEmpty').hidden=items.length>0;el('customStationsEmpty').textContent=stationsError?'Не удалось загрузить радиостанции: '+stationsError:!stationsReady?'Загрузка радиостанций…':'Нет опубликованных радиостанций.';
 el('customStations').replaceChildren(...items.map(s=>{
  const b=action('',()=>startSmartStation(s));b.dataset.art=s.art||'♫';b.dataset.station=s.id;if(s.color)b.dataset.color=s.color;if(s.themeSlot)b.dataset.themeSlot=s.themeSlot;
  const name=document.createElement('strong');name.textContent=s.name;const desc=document.createElement('span');desc.textContent=s.description||'Умная подборка';b.append(name,desc);return b
 }));
}
async function loadPublicStations(){
 if(stationsRequest)return stationsRequest;
 stationsRequest=(async()=>{try{publicStations=await api<Station[]>('stations');stationsReady=true;stationsError='';renderPublicStations()}catch(e){stationsError=String(e);renderPublicStations()}finally{stationsRequest=undefined}})();return stationsRequest
}
function stationFormValue():Station{
 return {id:stationEditing,name:input('stationName').value.trim(),description:input('stationDescription').value.trim(),public:input('stationPublic').checked,query:input('stationQuery').value.trim(),folder:input('stationFolder').value.trim(),formats:Array.from(el('stationFormats').querySelectorAll<HTMLInputElement>('input:checked')).map(e=>e.value),author:input('stationAuthor').value.trim(),platform:input('stationPlatform').value.trim(),chip:input('stationChip').value.trim(),group:input('stationGroup').value.trim(),year:input('stationYear').value.trim(),license:select('stationLicense').value,profile:normalizeShuffleProfile(select('stationProfile').value),family:select('stationFamily').value,art:input('stationArt').value.trim(),color:select('stationColor').value,homeHidden:!input('stationHome').checked,showEmpty:input('stationShowEmpty').checked,order:stationEditingOrder,themeSlot:select('stationThemeSlot').value}
}
let stationPreviewEpoch=0,stationPreviewTimer:number|undefined;
function renderStationPreview(){
 const epoch=++stationPreviewEpoch;window.clearTimeout(stationPreviewTimer);btn('stationTest').disabled=true;el('stationPreview').textContent='Подсчёт…';
 stationPreviewTimer=window.setTimeout(async()=>{try{const result=await api<{count:number,guestCount?:number,listenerCount?:number}>('admin/stations/preview?audience=admin','POST',JSON.stringify(stationFormValue()));if(epoch!==stationPreviewEpoch||el('stationForm').hidden)return;el('stationPreview').textContent=result.count+' треков для администратора'+(result.guestCount===undefined?'':' · гостям: '+result.guestCount+' · слушателям: '+result.listenerCount);btn('stationTest').disabled=!result.count||stationAdminBusy}catch(e){if(epoch===stationPreviewEpoch)el('stationPreview').textContent=String(e)}},150)
}
function editStation(s?:Station){
 if(identity.role!=='admin')return;
 stationEditing=s?.id??'';stationEditingOrder=s?.order??0;el('stationGenerator').hidden=true;
 for(const key of ['name','description','query','folder','author','platform','chip','group','year'] as const)input('station'+key[0].toUpperCase()+key.slice(1)).value=s?.[key]??'';
 select('stationLicense').value=s?.license??'';input('stationPublic').checked=s?.public??true;input('stationHome').checked=!s?.homeHidden;input('stationShowEmpty').checked=!!s?.showEmpty;input('stationArt').value=s?.art??'';select('stationColor').value=s?.color??'';select('stationFamily').replaceChildren(new Option('Все',''),...[...new Set([...supportedFamilies(),...Object.keys(familyNames),...(s?.family?[s.family]:[])])].map(f=>new Option(familyNames[f]??f,f)));select('stationFamily').value=s?.family??'';select('stationThemeSlot').value=s?.themeSlot??'';select('stationProfile').value=s?.profile??'balanced';
 const fs=[...new Set([...supportedFormats(),...library.map(t=>t.format),...(s?.formats??[])])].sort();
 el('stationFormats').replaceChildren(...fs.map(f=>{const label=document.createElement('label'),c=document.createElement('input');c.type='checkbox';c.value=f;c.checked=s?.formats.includes(f)??false;label.append(c,f.toUpperCase());return label}));
 el('stationFolderOptions').replaceChildren(...[...folderIndex.keys()].slice(0,2000).map(f=>new Option(f,f)));
 el('stationForm').hidden=false;renderStationPreview();
}
async function loadAdminStations(){
 const epoch=++stationAdminEpoch;
 try{
  await Promise.all([loadFormatCatalog(),ensureTree()]);const [items,counts]=await Promise.all([api<Station[]>('admin/stations'),api<Record<string,number>>('admin/stations/counts?audience=admin')]);if(epoch!==stationAdminEpoch||identity.role!=='admin')return;
  adminStations=items;el('stationAdminList').replaceChildren(...items.map((s,i)=>{
   const r=infoRow(s.name,(s.public?(s.homeHidden?'Публичная · не на главной':'Публичная · на главной'):'Скрытая')+' · '+(counts[s.id]??0)+' треков для администратора');r.draggable=true;r.dataset.station=s.id;r.ondragstart=e=>{e.dataTransfer?.setData('text/plain',s.id)};r.ondragover=e=>{e.preventDefault()};r.ondrop=e=>{e.preventDefault();const id=e.dataTransfer?.getData('text/plain');if(id)void moveStation(id,i)};
   const up=action('↑',()=>void moveStation(s.id,i-1)),down=action('↓',()=>void moveStation(s.id,i+1));up.disabled=i===0;down.disabled=i===items.length-1;up.title='Выше';down.title='Ниже';r.append(up,down,action('Изменить',()=>editStation(s)),action('Копировать',()=>editStation({...s,id:'',name:(s.name+' — копия').slice(0,120),order:0})),action('▶',()=>startSmartStation(s,true)),action('Удалить',()=>{if(confirm('Удалить станцию «'+s.name+'»?'))void deleteStation(s.id)}));return r
  }));
  if(!items.length)el('stationAdminList').textContent='Пока нет станций. Нажмите «Создать», задайте правила отбора и опубликуйте станцию.';
 }catch(e){if(epoch===stationAdminEpoch)el('stationAdminStatus').textContent=String(e)}
}
async function moveStation(id:string,index:number){
 if(stationAdminBusy||identity.role!=='admin')return;
 const ids=adminStations.map(s=>s.id),from=ids.indexOf(id);if(from<0||index<0||index>=ids.length||from===index)return;
 ids.splice(from,1);ids.splice(index,0,id);stationAdminBusy=true;
 try{await api('admin/stations/order','PUT',JSON.stringify(ids));await loadAdminStations();await loadPublicStations()}catch(e){el('stationAdminStatus').textContent=String(e)}finally{stationAdminBusy=false}
}

let stationCandidateEpoch=0;
async function renderStationCandidates(){
 const epoch=++stationCandidateEpoch,group=select('stationGroupBy').value as StationGroup;
 el('stationCandidates').textContent='Подсчёт…';generatedStations=[];
 try{
  const counts=await api<{value:string,count:number}[]>('admin/stations/groups?field='+group);
  if(epoch!==stationCandidateEpoch||el('stationGenerator').hidden)return;
  generatedStations=stationCandidatesFromCounts(counts,group,adminStations);
  el('stationCandidates').replaceChildren(...generatedStations.map((g,i)=>{
   const label=document.createElement('label'),check=document.createElement('input');check.type='checkbox';check.value=String(i);check.disabled=g.duplicate;check.checked=!g.duplicate;
   label.append(check,document.createTextNode(g.station.name+' · '+g.count+' треков'+(g.duplicate?' · уже существует':'')));return label
  }));
  if(!generatedStations.length)el('stationCandidates').textContent='Нет данных для группировки. Сначала наполните библиотеку.'
 }catch(e){if(epoch===stationCandidateEpoch)el('stationCandidates').textContent=String(e)}
}
btn('stationGenerate').onclick=async()=>{if(identity.role!=='admin')return;await loadFormatCatalog();await loadAdminStations();el('stationForm').hidden=true;el('stationGenerator').hidden=false;renderStationCandidates()};
select('stationGroupBy').onchange=renderStationCandidates;
btn('stationSelectAll').onclick=()=>el('stationCandidates').querySelectorAll<HTMLInputElement>('input:not(:disabled)').forEach(c=>c.checked=true);
btn('stationSelectNone').onclick=()=>el('stationCandidates').querySelectorAll<HTMLInputElement>('input').forEach(c=>c.checked=false);
btn('stationGenerateCancel').onclick=()=>el('stationGenerator').hidden=true;
btn('stationGenerateSave').onclick=async()=>{
 if(stationAdminBusy||identity.role!=='admin')return;
 const picked=Array.from(el('stationCandidates').querySelectorAll<HTMLInputElement>('input:checked:not(:disabled)')).map(c=>generatedStations[Number(c.value)]?.station).filter(Boolean);
 if(!picked.length)return;
 stationAdminBusy=true;btn('stationGenerateSave').disabled=true;let done=0;
 try{for(const s of picked){await api('admin/stations','PUT',JSON.stringify(s));done++}el('stationGenerator').hidden=true;el('stationAdminStatus').textContent='Создано станций: '+done}
 catch(e){el('stationAdminStatus').textContent='Создано: '+done+' · '+String(e)}
 finally{stationAdminBusy=false;btn('stationGenerateSave').disabled=false;await loadAdminStations();await loadPublicStations();if(!el('stationGenerator').hidden)renderStationCandidates()}
};
async function deleteStation(id:string){
 if(identity.role!=='admin'||stationAdminBusy)return;stationAdminBusy=true;
 try{await api('admin/stations/'+encodeURIComponent(id),'DELETE');if(stationEditing===id)el('stationForm').hidden=true;await loadAdminStations();await loadPublicStations()}catch(e){el('stationAdminStatus').textContent=String(e)}finally{stationAdminBusy=false}
}
btn('manageStations').onclick=()=>{if(identity.role==='admin')navigate('/admin?tab=stations')};btn('createStation').onclick=async()=>{if(identity.role==='admin'){navigate('/admin?tab=stations');await Promise.all([loadFormatCatalog(),ensureTree()]);editStation()}};btn('stationNew').onclick=async()=>{await Promise.all([loadFormatCatalog(),ensureTree()]);editStation()};btn('stationCancel').onclick=()=>{el('stationForm').hidden=true};
el<HTMLFormElement>('stationForm').oninput=renderStationPreview;
btn('stationTest').onclick=()=>startSmartStation(stationFormValue(),true);
el<HTMLFormElement>('stationForm').onsubmit=async e=>{
 e.preventDefault();if(identity.role!=='admin'||stationAdminBusy)return;
 stationAdminBusy=true;btn('stationSave').disabled=true;
 try{await api('admin/stations','PUT',JSON.stringify(stationFormValue()));el('stationForm').hidden=true;await loadAdminStations();await loadPublicStations();el('stationAdminStatus').textContent='Станция сохранена'}catch(e){el('stationAdminStatus').textContent=String(e)}finally{stationAdminBusy=false;btn('stationSave').disabled=false}
};

// Share previews use the existing skin renderer. Local WSZ archives never leave the browser.
type ShareTarget={kind:'track'|'playlist';target:string;scope?:'public'|'personal';title:string;track?:Track;count?:number};
type ShareLink={token:string;url?:string;owner:string;kind:'track'|'playlist';scope?:string;target:string;skin:string;created:number;expires:number};
type ShareView={title:string;description:string;kind:string;skin:string;tracks:Track[]};
let shareTarget:ShareTarget|undefined,shareOwner:Identity|undefined,sharePreviewGeneration=0,sharePreviewSkin='default',sharePreviewReady=false,shareBusy=false;
const shareDialog=el<HTMLDialogElement>('shareDialog'),shareListDialog=el<HTMLDialogElement>('shareListDialog');
async function sharePlaylist(p:Playlist){if(identity.role==='guest'){openAuth();return}const owner=identity;try{const ts=await resolveIDs(p.ids.slice(0,1));if(owner===identity)openShare({kind:'playlist',target:p.name,scope:p.scope??'public',title:p.name,count:p.ids.length,track:ts[0]})}catch(e){message(String(e))}}
function openShare(target:ShareTarget){
 if(identity.role==='guest'){openAuth();message('Войдите, чтобы создать ссылку. Получателю аккаунт не нужен.');return}
 if(target.track?.file||shareBusy)return;
 shareTarget=target.kind==='track'&&target.track?.title&&target.track.title!==target.track.name?{...target,title:target.track.title+' ('+target.track.name+')'}:target;shareOwner=identity;el('shareTarget').textContent=shareTarget.title;input('shareURL').hidden=btn('shareCopy').hidden=true;el('shareStatus').textContent='Создание ссылки…';btn('shareCreate').hidden=true;btn('shareCreate').disabled=true;
 if(!shareDialog.open)shareDialog.showModal();void prepareShare()
}
function fittedText(ctx:CanvasRenderingContext2D,value:string,x:number,y:number,width:number){
 let s=value;while(s.length>1&&ctx.measureText(s===value?s:s.trimEnd()+'…').width>width)s=Array.from(s).slice(0,-1).join('');ctx.fillText(s===value?s:s.trimEnd()+'…',x,y,width)
}
function builtinShareSkin(canvas:HTMLCanvasElement,value:string,title:string){
 canvas.width=550;canvas.height=232;const c=canvas.getContext('2d')!;
 const colors:Record<string,string[]>={silver:['#b9bdc6','#535761','#141b1a','#85f4ac'],classic:['#7a7564','#343329','#161b13','#c7ef74'],blue:['#7190b1','#243b61','#081a2e','#b9efff'],violet:['#9d87c5','#423259','#1b132e','#eed4ff'],carbon:['#53585c','#25292d','#101717','#b6efaf']};
 const [light,dark,bg,fg]=colors[value]??colors.silver;const gradient=c.createLinearGradient(0,0,0,232);gradient.addColorStop(0,light);gradient.addColorStop(1,dark);c.fillStyle=gradient;c.fillRect(0,0,550,232);
 c.fillStyle=dark;c.fillRect(8,8,534,28);c.fillStyle=fg;c.font='bold 16px monospace';c.fillText('RUNEAMP / PLAYER',18,28);c.fillStyle=bg;c.fillRect(15,48,520,82);c.fillStyle=fg;c.font='bold 35px monospace';c.fillText('00:00',27,94);c.font='19px sans-serif';fittedText(c,title,156,88,365);
 c.fillStyle=dark;c.fillRect(15,143,520,13);c.fillStyle=light;c.fillRect(15,143,32,13);
 for(const [i,t] of ['|◀','▶','■','▶|','EQ','PL'].entries()){c.fillStyle=light;c.fillRect(15+i*84,172,73,43);c.fillStyle=bg;c.font='bold 18px sans-serif';c.fillText(t,36+i*84,200)}
}
async function renderSharePreview(){
 const g=++sharePreviewGeneration,target=shareTarget;if(!target)return;sharePreviewReady=false;btn('shareCreate').disabled=true;
 const desired=skin;
 sharePreviewSkin=skinNames.includes(desired)||desired.startsWith('server:')?desired:'default';
 const top=document.createElement('canvas');let decoded:Awaited<ReturnType<typeof decodeSkin>>|undefined;
 try{
  let item=imported.get(desired)?.skin;
  if(!item&&desired.startsWith('server:')){const info=serverSkins.find(s=>'server:'+s.id===desired);if(info){decoded=await decodeSkin(await skinFile(info));item=decoded}}
  if(item){top.width=275;top.height=116;drawSkin(top,item,{name:target.track?.name??target.title,time:'00:00',format:target.track?.format.toUpperCase(),playing:false,paused:false,volume:.65,position:0,seekable:true,shuffle:false,repeat:'off',playlist:true})}
  else builtinShareSkin(top,desired,target.track?.name??target.title);
 }catch{builtinShareSkin(top,'silver',target.title);if(g===sharePreviewGeneration){sharePreviewSkin='default'}}
 finally{if(decoded)disposeSkin(decoded)}
 if(g!==sharePreviewGeneration||shareOwner!==identity||!shareDialog.open)return;
 const canvas=el<HTMLCanvasElement>('sharePreview'),c=canvas.getContext('2d')!;
 // Keep all meaningful content within the central 560×360 safe area,
 // so both square thumbnails and wide center crops preserve it.
 c.fillStyle='#242821';c.fillRect(0,0,1200,630);
 c.fillStyle='#30362d';c.fillRect(300,125,600,380);
 c.textAlign='center';c.fillStyle='#e7aa4e';c.font='bold 23px sans-serif';c.fillText(target.kind==='playlist'?'RUNEAMP · ПЛЕЙЛИСТ':'RUNEAMP · ТРЕК',600,165);
 c.fillStyle='#eee9dd';c.font='bold 34px sans-serif';fittedText(c,target.title,600,209,540);
 const w=540,h=top.height/top.width*w;c.imageSmoothingEnabled=false;c.drawImage(top,(1200-w)/2,315-h/2+20,w,h);
 c.fillStyle='#b9bdb0';c.font='23px sans-serif';fittedText(c,target.kind==='playlist'?String(target.count??0)+' композиций':[target.track?.author,target.track?.format.toUpperCase(),target.track?.platform,target.track?.chip].filter(Boolean).join(' · ')||'Слушать в RuneAmp',600,483,540);c.textAlign='start';
 sharePreviewReady=true;btn('shareCreate').disabled=false
}
async function copyShareURL(value:string,inputElement?:HTMLInputElement){try{await navigator.clipboard.writeText(value);message('Ссылка скопирована');return true}catch{if(inputElement){inputElement.focus();inputElement.select();try{return document.execCommand('copy')}catch{}}return false}}
btn('shareClose').onclick=()=>shareDialog.close();
shareDialog.onclose=()=>{sharePreviewGeneration++;sharePreviewReady=false};
async function prepareShare(){
 if(shareBusy)return;
 shareBusy=true;const owner=identity,target=shareTarget;
 try{
  await renderSharePreview();
  if(!target||!sharePreviewReady||owner!==identity||target!==shareTarget||!shareDialog.open)return;
  btn('shareCreate').disabled=true;
  const preview=el<HTMLCanvasElement>('sharePreview').toDataURL('image/png').split(',')[1];
  if(owner!==identity||target!==shareTarget||!shareDialog.open)return;
  const r=await api<ShareLink>('shares','POST',JSON.stringify({kind:target.kind,scope:target.scope??'',target:target.target,skin:sharePreviewSkin,ttl:0,preview}));
  if(owner!==identity||target!==shareTarget||!shareDialog.open)return;
  const url=r.url??location.origin+'/s/'+r.token;
  // Release the creation lock before exposing the result. Clipboard access
  // is optional and may complete asynchronously (e.g. permission prompt).
  input('shareURL').value=url;input('shareURL').hidden=btn('shareCopy').hidden=false;btn('shareCreate').hidden=true;el('shareStatus').textContent='Ссылка готова';
  void (async()=>{let copied=false;try{await navigator.clipboard.writeText(url);copied=true}catch{}if(owner!==identity||target!==shareTarget||!shareDialog.open)return;if(!copied){input('shareURL').focus();input('shareURL').select();try{copied=document.execCommand('copy')}catch{}}el('shareStatus').textContent=copied?'Ссылка скопирована':'Скопируйте выделенную ссылку'})();
 }catch(e){if(owner===identity&&target===shareTarget&&shareDialog.open){el('shareStatus').textContent=String(e);btn('shareCreate').hidden=false;btn('shareCreate').disabled=false}}
 finally{shareBusy=false}
}
btn('shareCreate').onclick=()=>void prepareShare();
btn('shareCopy').onclick=async()=>{if(await copyShareURL(input('shareURL').value,input('shareURL')))el('shareStatus').textContent='Ссылка скопирована';else el('shareStatus').textContent='Скопируйте выделенную ссылку вручную'};
function shareIcon(){const ns='http://www.w3.org/2000/svg',svg=document.createElementNS(ns,'svg');svg.setAttribute('viewBox','0 0 24 24');svg.setAttribute('width','16');svg.setAttribute('height','16');svg.setAttribute('aria-hidden','true');svg.setAttribute('fill','none');svg.setAttribute('stroke','currentColor');svg.setAttribute('stroke-width','1.8');svg.setAttribute('stroke-linecap','round');svg.setAttribute('stroke-linejoin','round');const path=document.createElementNS(ns,'path');path.setAttribute('d','M8.7 13.5l6.6 3.8M15.3 6.7l-6.6 3.8');svg.append(path);for(const [x,y] of [[6,12],[18,5],[18,19]]){const c=document.createElementNS(ns,'circle');c.setAttribute('cx',String(x));c.setAttribute('cy',String(y));c.setAttribute('r','3');svg.append(c)}return svg}
function shareTrack(t:Track|undefined){if(t&&!t.file&&t.source!=='local')openShare({kind:'track',target:t.id,title:t.name,track:t})}
function trackShareButton(t:Track,forQueue=false){const b=document.createElement('button');b.type='button';b.className='track-share';b.title='Поделиться';b.setAttribute('aria-label','Поделиться '+t.name);b.append(shareIcon());b.onclick=e=>{e.stopPropagation();shareTrack(t)};if(forQueue)b.ondblclick=e=>e.stopPropagation();return b}
for(const id of ['playerShare','miniShare']){const b=btn(id);b.classList.add('track-share');b.replaceChildren(shareIcon());b.onclick=()=>shareTrack(queue[current])}
async function loadShareList(){
 const owner=identity;el('shareListStatus').textContent='Загрузка…';el('shareListItems').replaceChildren();
 try{const items=await api<ShareLink[]>('shares'+(identity.role==='admin'&&input('shareAll').checked?'?all=1':''));if(owner!==identity||!shareListDialog.open)return;
  const ts=await resolveIDs(items.filter(s=>s.kind==='track').map(s=>s.target));if(owner!==identity||!shareListDialog.open)return;const byID=new Map(ts.map(t=>[t.id,t]));for(const s of items){
   const label=s.kind==='track'?(resolveSongTrack(byID,s.target)?.name??s.target):s.target;const detail=(s.kind==='track'?'Трек':'Плейлист')+' · '+s.owner+' · '+(s.expires?new Date(s.expires*1000).toLocaleString('ru-RU'):'Бессрочно');
   const r=infoRow(label,detail),url=s.url??location.origin+'/s/'+s.token;const link=document.createElement('input');link.readOnly=true;link.value=url;link.setAttribute('aria-label','Ссылка на '+label);
   r.append(link,action('Копировать',()=>void copyShareURL(url,link)),action('Отозвать',()=>{if(confirm('Отозвать ссылку «'+label+'»?'))void api('shares/'+s.token,'DELETE').then(()=>loadShareList()).catch(e=>{el('shareListStatus').textContent=String(e)})}));el('shareListItems').append(r)
  }el('shareListStatus').textContent=items.length?items.length+' активных ссылок':'Активных ссылок нет';
 }catch(e){if(owner===identity)el('shareListStatus').textContent=String(e)}
}
function openShareList(all=false){if(identity.role==='guest')return;el('shareAllLabel').hidden=identity.role!=='admin';input('shareAll').checked=all&&identity.role==='admin';if(!shareListDialog.open)shareListDialog.showModal();void loadShareList()}
btn('manageShares').onclick=()=>openShareList();btn('adminShareLinks').onclick=()=>openShareList(true);btn('shareListClose').onclick=()=>shareListDialog.close();input('shareAll').onchange=()=>void loadShareList();
async function loadSharedQueue(){
 if(!sharedToken)return;
 try{const v=await api<ShareView>('shares/'+sharedToken);
  if(!v.tracks.length){message('В плейлисте нет доступных композиций.');return}
  // Keep the recipient's own valid selection. A local sender skin is
  // represented by "default", so the already restored system skin is used.
  if(!explicitSkin&&v.skin!=='receiver'&&v.skin!=='default'){
   if(skinNames.includes(v.skin)||serverSkins.some(s=>'server:'+s.id===v.skin))await chooseSkin(v.skin);
  }
  stopPlayback();queueRestored=true;queue=v.tracks;current=selected=0;bag=[];history=[];failed.clear();shuffle=false;repeat='off';input('shuffle').checked=false;select('repeat').value='off';renderQueue();updateNow();showPlayer(true);el('playlistBody').hidden=false;renderWSZ();fitQueue();
  // Respect the browser's autoplay policy. Without a trusted gesture the
  // explicit Play button remains available, including for Web Audio formats.
  const policy=(navigator as Navigator&{getAutoplayPolicy?:(type:string)=>string}).getAutoplayPolicy?.('audiocontext');
  if(policy!=='disallowed'&&policy!=='allowed-muted'){sharedAutoplayPending=true;void playAt(0).finally(()=>{sharedAutoplayPending=false})}
 }catch(e){message('Ссылка недоступна: '+String(e))}
}


// Publication rights: use the existing server library, selection and account API.
const rightsLicenses=['unknown','reserved','public-domain','CC0-1.0',...['CC-BY-','CC-BY-SA-','CC-BY-NC-','CC-BY-NC-SA-'].flatMap(p=>['4.0','3.0','2.5','2.0','1.0'].map(v=>p+v)),'permission'];
const rightsLabel=(v:string)=>({unknown:'Неизвестно',reserved:'Все права защищены','public-domain':'Общественное достояние',permission:'Разрешение правообладателя'} as Record<string,string>)[v]??v;
for(const id of ['rightsLicense','rightsFilter','stationLicense'])select(id).append(...rightsLicenses.map(v=>new Option(rightsLabel(v),v)));
type RightInfo={license:string,evidence:string,visibility:string,credit:string};
type RightClaim={id:number,trackId:string,contact:string,reason:string,state:string,created:number,decision?:string,hidden?:number};
type RightsSummary={pending:number,queued:number,failed:number,smtpEnabled:boolean};
type RightsCopies={original?:Track,exact:Track[],possible:Track[],skipped:number};
let rightsTracks:Track[]=[],rightsChosen=new Set<string>(),rightsPage=0,rightsGeneration=0,rightsEditing:Track[]=[];
type AudiencePolicy={licenses:string[],explicit:boolean};
type AudiencePolicies={policy:string,guest:AudiencePolicy,listener:AudiencePolicy};
const rightsGroups=[['public-domain','Общественное достояние'],['CC0-1.0','CC0'],['CC-BY','CC BY'],['CC-BY-SA','CC BY-SA'],['CC-BY-NC','CC BY-NC'],['CC-BY-NC-SA','CC BY-NC-SA'],['permission','Индивидуальное разрешение'],['unknown','Неизвестная лицензия (на свой риск)'],['explicit','Только явно опубликованные']];
const audienceRoles=['guest','listener'] as const;
for(const [group,label] of rightsGroups){
 const row=document.createElement('tr'),heading=document.createElement('th');heading.scope='row';heading.textContent=label;row.append(heading);
 for(const role of audienceRoles){const cell=document.createElement('td'),check=document.createElement('input');check.type='checkbox';check.id='rightsMatrix-'+role+'-'+group;check.setAttribute('aria-label',label+' — '+(role==='guest'?'Гости':'Слушатели'));check.onchange=()=>{select('rightsPolicy').value='';if(group==='explicit'&&check.checked)input('rightsMatrix-'+role+'-unknown').checked=false;if(group==='unknown'&&check.checked)input('rightsMatrix-'+role+'-explicit').checked=false};cell.append(check);row.append(cell)}
 el('rightsMatrix').append(row)
}
function paintAudience(role:typeof audienceRoles[number],p:AudiencePolicy){for(const [g] of rightsGroups)input('rightsMatrix-'+role+'-'+g).checked=g==='explicit'?p.explicit:p.licenses.includes(g)}
function readAudience(role:typeof audienceRoles[number]):AudiencePolicy{return {licenses:rightsGroups.filter(([g])=>g!=='explicit'&&input('rightsMatrix-'+role+'-'+g).checked).map(([g])=>g),explicit:input('rightsMatrix-'+role+'-explicit').checked}}
function presetAudience(policy:string):AudiencePolicy{
 const licenses=policy==='private'?[]:['public-domain','CC0-1.0','CC-BY','CC-BY-SA','permission'];
 if(policy==='noncommercial')licenses.push('CC-BY-NC','CC-BY-NC-SA');if(policy==='unverified')licenses.push('unknown');
 return {licenses,explicit:policy==='manual'}
}
function paintAudiencePolicies(p:AudiencePolicies){
 for(const role of audienceRoles)paintAudience(role,p[role]);
 const match=['private','licensed','noncommercial','manual','unverified'].find(key=>audienceRoles.every(role=>JSON.stringify([...p[role].licenses].sort())===JSON.stringify([...presetAudience(key).licenses].sort())&&p[role].explicit===presetAudience(key).explicit));
 select('rightsPolicy').value=match??''
}
select('rightsPolicy').onchange=()=>{const v=select('rightsPolicy').value;if(v)for(const role of audienceRoles)paintAudience(role,presetAudience(v))};
let rightsPolicyEpoch=0,rightsPolicyReady=false,rightsPolicySaving=false;
function rightsPolicyControls(){
 const disabled=!rightsPolicyReady||rightsPolicySaving||identity.role!=='admin';
 select('rightsPolicy').disabled=disabled;btn('saveRightsPolicy').disabled=disabled;
 for(const role of audienceRoles)for(const [g] of rightsGroups)input('rightsMatrix-'+role+'-'+g).disabled=disabled;
}
async function loadRightsPolicy(){
 if(rightsPolicySaving)return;
 const owner=identity,epoch=++rightsPolicyEpoch;rightsPolicyReady=false;rightsPolicyControls();el('rightsStatus').textContent='Загрузка политики…';
 try{
  const p=await api<AudiencePolicies>('admin/rights/policy');
  if(owner!==identity||epoch!==rightsPolicyEpoch)return;
  paintAudiencePolicies(p);rightsPolicyReady=true;el('rightsStatus').textContent='';
 }catch(e){if(owner===identity&&epoch===rightsPolicyEpoch)el('rightsStatus').textContent=String(e)}
 finally{if(owner===identity&&epoch===rightsPolicyEpoch)rightsPolicyControls()}
}
rightsPolicyControls();

const rightsWorkspaceTabs=['settings','manual','automatic','journal','sources','authors'] as const;
type RightsWorkspaceTab=typeof rightsWorkspaceTabs[number];
let rightsWorkspace:RightsWorkspaceTab='settings';
function selectRightsWorkspace(){
 const raw=new URLSearchParams(location.search).get('rights');
 rightsWorkspace=rightsWorkspaceTabs.includes(raw as RightsWorkspaceTab)?raw as RightsWorkspaceTab:'settings';
 for(const key of rightsWorkspaceTabs){
  const active=key===rightsWorkspace;
  el('rightsPane-'+key).hidden=!active;const tab=btn('rightsTab-'+key);tab.setAttribute('aria-selected',String(active));tab.tabIndex=active?0:-1
 }
}
function goRightsWorkspace(key:RightsWorkspaceTab){navigate('/admin?tab=rights&rights='+key)}
for(const [i,key] of rightsWorkspaceTabs.entries()){
 const tab=btn('rightsTab-'+key);tab.onclick=()=>goRightsWorkspace(key);
 tab.onkeydown=e=>{
  let next:number;if(e.key==='ArrowRight')next=(i+1)%rightsWorkspaceTabs.length;else if(e.key==='ArrowLeft')next=(i+rightsWorkspaceTabs.length-1)%rightsWorkspaceTabs.length;else if(e.key==='Home')next=0;else if(e.key==='End')next=rightsWorkspaceTabs.length-1;else return;
  e.preventDefault();goRightsWorkspace(rightsWorkspaceTabs[next]);btn('rightsTab-'+rightsWorkspaceTabs[next]).focus()
 }
}
async function loadRightsPage(){
 if(identity.role!=='admin')return;
 selectRightsWorkspace();
 switch(rightsWorkspace){
 case 'settings':
  await loadRightsPolicy();break;
 case 'manual':await findRights();break;
 case 'automatic':await refreshRightsJob();break;
 case 'journal':await loadRightsJobReview('');break;
 case 'sources':await Promise.all([loadRightsProviders(),refreshRightsCatalog()]);break;
 case 'authors':await Promise.all([loadRightsAuthors(),loadRightsAuthorSites(),loadRightsTrusted()]);break;
 }
}
btn('saveRightsPolicy').onclick=async()=>{
 if(!rightsPolicyReady||rightsPolicySaving||identity.role!=='admin')return;
 const guest=readAudience('guest'),listener=readAudience('listener');
 if(!confirm([guest,listener].some(p=>p.licenses.includes('unknown'))?'Неизвестная лицензия не даёт прав на распространение. Разрешить доступ к неподтверждённым трекам под ответственность администратора?':'Применить матрицу доступа ко всей музыкальной библиотеке?'))return;
 const owner=identity,epoch=++rightsPolicyEpoch;rightsPolicySaving=true;rightsPolicyControls();el('rightsStatus').textContent='Сохранение…';
 try{const p=await api<AudiencePolicies>('admin/rights/policy','PUT',JSON.stringify({guest,listener}));if(owner!==identity||epoch!==rightsPolicyEpoch)return;paintAudiencePolicies(p);el('rightsStatus').textContent='Политика сохранена';await fetchLibrary()}catch(e){if(owner===identity&&epoch===rightsPolicyEpoch)el('rightsStatus').textContent=String(e)}finally{if(owner===identity&&epoch===rightsPolicyEpoch){rightsPolicySaving=false;rightsPolicyControls()}}
};
type FolderRight={source:string,path:string,visibility:string,recursive:boolean};
type FolderRightView={rule:FolderRight,effective:string,total:number,guests:number,listeners:number};
let folderRightTarget:FolderRight|undefined,folderRightEpoch=0;
const folderVisibilityLabels:Record<string,string>={inherit:'По политике сервера',private:'Только администратор',registered:'Только слушатели',public:'Гости и слушатели'};
function paintFolderRights(v:FolderRightView){
 folderRightTarget=v.rule;select('folderRightsVisibility').value=v.rule.visibility;input('folderRightsRecursive').checked=v.rule.recursive;
 el('folderRightsPreview').textContent='Текущее ограничение: '+(folderVisibilityLabels[v.effective]??v.effective)+' · Всего треков: '+v.total+' · Гостям доступно: '+v.guests+' · Слушателям доступно: '+v.listeners+' (по индексу)';
}
async function openFolderRights(source:string,path:string){
 const owner=identity,epoch=++folderRightEpoch;if(owner.role!=='admin')return;
 try{const v=await api<FolderRightView>('admin/rights/folder?source='+encodeURIComponent(source)+'&path='+encodeURIComponent(path));if(owner!==identity||epoch!==folderRightEpoch)return;paintFolderRights(v);el('folderRightsPath').textContent=source+' / '+path;el('folderRightsStatus').textContent='';el<HTMLDialogElement>('folderRightsDialog').showModal()}catch(e){if(owner===identity)message(String(e))}
}
btn('folderRightsClose').onclick=()=>{folderRightEpoch++;el<HTMLDialogElement>('folderRightsDialog').close()};
el<HTMLFormElement>('folderRightsForm').onsubmit=async e=>{
 e.preventDefault();const target=folderRightTarget,owner=identity,epoch=folderRightEpoch;if(!target||owner.role!=='admin')return;
 btn('folderRightsSave').disabled=true;el('folderRightsStatus').textContent='Сохранение…';
 try{const v=await api<FolderRightView>('admin/rights/folder','PUT',JSON.stringify({...target,visibility:select('folderRightsVisibility').value,recursive:input('folderRightsRecursive').checked}));if(owner!==identity||epoch!==folderRightEpoch)return;paintFolderRights(v);el('folderRightsStatus').textContent='Правило сохранено';await fetchLibrary()}catch(e){if(owner===identity)el('folderRightsStatus').textContent=String(e)}finally{btn('folderRightsSave').disabled=false}
};
async function findRights(){
 const epoch=++rightsGeneration;el('rightsResultsStatus').textContent='Поиск…';
 try{const ts=await api<Track[]>('library/query','POST',JSON.stringify({query:input('rightsSearch').value,recursive:true,license:select('rightsFilter').value}));if(epoch!==rightsGeneration||identity.role!=='admin')return;rightsTracks=ts;rightsChosen.clear();rightsPage=0;renderRightsResults()}catch(e){if(epoch===rightsGeneration)el('rightsResultsStatus').textContent=String(e)}
}
type RightsJob={state:string,scope:string,phase?:string,localOnly?:boolean,localPending?:number,onlinePending?:number,onlineTotal?:number,rate?:number,eta?:number,error?:string,catalog?:RightsCatalogJob,catalogWarnings?:string[],total:number,pending:number,applied:number,review:number,missing:number,failed:number,deferred?:number,skipped:number};
type RightsJobHint={author?:string,license?:string,source?:string,text?:string,status?:string,provider?:string};
type RightsJobResult={id:string,name:string,state:string,updated:number,error?:string,local:RightsJobHint[]|null,external:RightsJobHint[]|null};
let rightsJobCursor='',rightsJobEpoch=0,rightsJobBusy=false,rightsJobLastState='',rightsJobPolling=false,rightsJobPollEpoch=0;
const rightsJobScopeLabels:Record<string,string>={retro:'Трекеры и чиптюн',tracker:'Трекерные модули',chiptune:'Чиптюн',audio:'Обычные аудиофайлы',all:'Вся библиотека'};
const rightsJobLabels:Record<string,string>={idle:'Не запущен',running:'Выполняется',paused:'Приостановлен',done:'Завершён',failed:'Ошибка',cancelled:'Отменён'};
function rightsEta(seconds:number){
 if(seconds<60)return Math.ceil(seconds)+' с';
 const minutes=Math.ceil(seconds/60),days=Math.floor(minutes/1440),hours=Math.floor(minutes%1440/60),rest=minutes%60;
 return [days?days+' д.':'',hours?hours+' ч.':'',rest?rest+' мин.':''].filter(Boolean).join(' ')
}
function paintRightsJobPhase(s:RightsJob){
 const phase=s.phase??'',visible=['local','online','catalogs'].includes(phase)&&['running','paused','failed','cancelled'].includes(s.state);
 el('rightsJobPhase').hidden=!visible;
 const bar=el<HTMLProgressElement>('rightsJobPhaseProgress');
 bar.hidden=phase==='catalogs';
 if(!visible){el('rightsJobPhaseText').textContent='';el('rightsJobRate').textContent='';return}
 if(phase==='catalogs'){el('rightsJobPhaseText').textContent='Подготовка официальных каталогов';el('rightsJobRate').textContent='';return}
 const local=phase==='local',total=local?s.total:(s.onlineTotal??s.onlinePending??0),pending=local?(s.localPending??s.pending):(s.onlinePending??0);
 const done=Math.max(0,total-pending),num=(n:number)=>n.toLocaleString('ru-RU');
 bar.max=Math.max(1,total);bar.value=done;
 el('rightsJobPhaseText').textContent=(local?'Этап 1 — локальная проверка':'Этап 2 — внешние источники')+' · '+num(done)+' / '+num(total)+(local&&!s.localOnly?' · в сетевой очереди '+num(s.onlinePending??0):'');
 el('rightsJobRate').textContent=s.rate&&s.state==='running'?(s.rate.toLocaleString('ru-RU',{maximumFractionDigits:2})+' треков/с'+(s.eta?' · до конца текущего этапа примерно '+rightsEta(s.eta):'')):(s.state==='running'?'Расчёт скорости…':'')
}
function paintRightsJob(s:RightsJob){
 const progress=el<HTMLProgressElement>('rightsJobProgress');progress.max=Math.max(1,s.total);progress.value=s.total-s.pending;
 el('rightsJobStatus').textContent=(rightsJobLabels[s.state]??s.state)+' · '+(s.total-s.pending)+' / '+s.total+' · Присвоено: '+s.applied+' · На проверку: '+s.review+' · Не найдено: '+s.missing+' · Отложено: '+(s.deferred??0)+' · Ошибки: '+s.failed+' · Пропущено: '+s.skipped+(s.state!=='idle'?' · '+(rightsJobScopeLabels[s.scope]??s.scope):'')+(s.error?' · '+s.error:'');
 if(s.catalog)el('rightsJobStatus').textContent+=' · '+catalogProgressText(s.catalog);
 paintCatalogBar('rightsJobCatalogProgress',s.catalog);paintRightsJobPhase(s);
 if(s.catalogWarnings?.length)el('rightsJobStatus').textContent+=' · '+s.catalogWarnings.join(' · ');

 btn('rightsJobStart').disabled=rightsJobBusy||!!s.catalog||['running','paused'].includes(s.state);
 select('rightsJobScope').disabled=rightsJobBusy||!!s.catalog||['running','paused'].includes(s.state);input('rightsJobRecheck').disabled=select('rightsJobScope').disabled;input('rightsJobLocalOnly').disabled=select('rightsJobScope').disabled;if(['running','paused','failed'].includes(s.state)){select('rightsJobScope').value=s.scope;input('rightsJobLocalOnly').checked=!!s.localOnly}
 btn('rightsJobPause').disabled=rightsJobBusy||s.state!=='running';
 btn('rightsJobResume').disabled=rightsJobBusy||!!s.catalog||!['paused','failed'].includes(s.state);
 btn('rightsJobCancel').disabled=rightsJobBusy||!['running','paused','failed'].includes(s.state);
 const done=rightsJobLastState==='running'&&s.state==='done';rightsJobLastState=s.state;
 if(done&&rightsWorkspace==='journal')void loadRightsJobReview('');
}
async function refreshRightsJob(){
 if(identity.role!=='admin'||adminTab!=='rights'||location.pathname!=='/admin'||rightsJobBusy||rightsJobPolling||rightsWorkspace!=='automatic')return;
 const owner=identity,epoch=rightsJobPollEpoch;rightsJobPolling=true;
 try{const s=await api<RightsJob>('admin/rights/search','GET',undefined,AbortSignal.timeout(10000));if(owner===identity&&epoch===rightsJobPollEpoch&&!rightsJobBusy&&adminTab==='rights')paintRightsJob(s)}catch(e){if(owner===identity&&epoch===rightsJobPollEpoch)el('rightsJobStatus').textContent='Не удалось обновить состояние поиска; повторяем запрос. '+String(e)}finally{rightsJobPolling=false}
}
async function rightsJobAction(action:string){
 if(rightsJobBusy||identity.role!=='admin')return;
 rightsJobBusy=true;rightsJobPollEpoch++;select('rightsJobScope').disabled=true;
 for(const id of ['rightsJobStart','rightsJobPause','rightsJobResume','rightsJobCancel'])btn(id).disabled=true;
 const owner=identity;
 try{const s=await api<RightsJob>('admin/rights/search','POST',JSON.stringify({action,scope:select('rightsJobScope').value,recheck:input('rightsJobRecheck').checked,localOnly:input('rightsJobLocalOnly').checked}));if(owner===identity){rightsJobBusy=false;paintRightsJob(s)}}catch(e){if(owner===identity)message(String(e))}finally{rightsJobBusy=false;if(owner===identity)void refreshRightsJob()}
}
for(const [id,action] of [['rightsJobStart','start'],['rightsJobPause','pause'],['rightsJobResume','resume'],['rightsJobCancel','cancel']])btn(id).onclick=()=>void rightsJobAction(action);
async function loadRightsJobReview(after:string){
 const owner=identity,epoch=++rightsJobEpoch,box=el('rightsJobReviewList');
 if(owner.role!=='admin')return;
 box.textContent='Загрузка…';btn('rightsJobReviewNext').disabled=true;
 try{
  const data=await api<{items:RightsJobResult[],next:string}>('admin/rights/search/review?state='+encodeURIComponent(select('rightsJobReviewFilter').value)+'&after='+encodeURIComponent(after));
  if(owner!==identity||epoch!==rightsJobEpoch)return;
  box.replaceChildren();rightsJobCursor=data.next;btn('rightsJobReviewNext').disabled=!data.next;
  if(!data.items.length){box.textContent='Нет результатов с таким статусом';return}
  for(const result of data.items){
   const row=document.createElement('article');row.className='rights-review-row';const title=document.createElement('strong');title.textContent=(result.name||result.id)+' · '+new Date(result.updated*1000).toLocaleString('ru-RU');row.append(title);if(result.error){const p=document.createElement('p');p.textContent=result.error;row.append(p)}
   for(const hint of [...(result.local??[]),...(result.external??[])]){
    const p=document.createElement('p');p.textContent=[hint.provider,hint.license?rightsLabel(hint.license):(rightsArchiveStatus[hint.status??'']??hint.status),hint.source,hint.text].filter(Boolean).join(' · ');row.append(p);if(hint.source&&safeRightsSource(hint.source)){const link=document.createElement('a');link.textContent='Первоисточник';link.href=hint.source;link.target='_blank';link.rel='noopener noreferrer';row.append(link);if(hint.author&&hint.text?.startsWith('Ссылка из профиля автора'))row.append(action('Добавить страницу автора',()=>prefillAuthorSite(hint.author!,hint.source!)))}
   }
   if(result.state==='review'||result.state==='applied')row.append(action('Проверить и изменить',async()=>{try{const ts=await api<Track[]>('library/resolve','POST',JSON.stringify([result.id]));if(owner===identity&&ts.length)await openRights(ts);else message('Трек недоступен')}catch(e){message(String(e))}}));box.append(row)
  }
 }catch(e){if(owner===identity&&epoch===rightsJobEpoch)box.textContent=String(e)}
}
btn('rightsJobReviewRefresh').onclick=()=>void loadRightsJobReview('');select('rightsJobReviewFilter').onchange=()=>void loadRightsJobReview('');
btn('rightsJobReviewNext').onclick=()=>{if(rightsJobCursor)void loadRightsJobReview(rightsJobCursor)};
setInterval(()=>{if(!document.hidden)void refreshRightsJob()},3000);
const rightsPageSize=100;
function renderRightsResults(){
 const start=rightsPage*rightsPageSize,end=Math.min(start+rightsPageSize,rightsTracks.length),container=el('rightsResults');container.replaceChildren();
 el('rightsResultsStatus').textContent=rightsTracks.length+' треков · '+rightsChosen.size+' выбрано · '+(rightsTracks.length?start+1:0)+'–'+end;
 for(const t of rightsTracks.slice(start,end)){const row=document.createElement('div');row.className='rights-result-row';const check=document.createElement('input');check.type='checkbox';check.checked=rightsChosen.has(t.id);check.setAttribute('aria-label','Выбрать '+t.name);check.onchange=()=>{if(check.checked)rightsChosen.add(t.id);else rightsChosen.delete(t.id);renderRightsResults()};const text=document.createElement('span');text.className='rights-result-info';text.textContent=(t.title||t.name)+' · '+(t.author||'Автор неизвестен')+' · '+rightsLabel(t.license||'unknown')+' · '+(t.publicAllowed&&t.listenerAllowed?'Гости и слушатели':t.publicAllowed?'Только гости':t.listenerAllowed?'Только слушатели':'Не опубликован');const lookup=document.createElement('a');lookup.textContent='Поиск разрешения';lookup.href='https://www.google.com/search?q='+encodeURIComponent([t.author,t.title||t.name,'license copyright permission'].filter(Boolean).join(' '));lookup.target='_blank';lookup.rel='noopener noreferrer';const actions=document.createElement('div');actions.className='rights-result-actions';actions.append(action('Изменить',()=>void openRights([t])),lookup);row.append(check,text,actions);const origin=Object.values(t.metadataOrigins??{}).find(o=>o.url.startsWith('https://zxart.ee/'));if(origin){const source=document.createElement('a');source.textContent='Источник ZX-Art';source.href=origin.url;source.target='_blank';source.rel='noopener noreferrer';actions.append(source)}container.append(row)}
 btn('rightsPrev').disabled=rightsPage===0;btn('rightsNext').disabled=end>=rightsTracks.length;btn('rightsEditSelected').disabled=rightsChosen.size===0||rightsChosen.size>1000;
}
btn('rightsFind').onclick=()=>void findRights();
input('rightsSearch').onkeydown=e=>{if(e.key==='Enter')void findRights()};
select('rightsFilter').onchange=()=>void findRights();
btn('rightsPrev').onclick=()=>{rightsPage--;renderRightsResults()};
btn('rightsNext').onclick=()=>{rightsPage++;renderRightsResults()};
btn('rightsSelectAll').onclick=()=>{for(const t of rightsTracks.slice(rightsPage*rightsPageSize,(rightsPage+1)*rightsPageSize))rightsChosen.add(t.id);renderRightsResults()};
btn('rightsEditSelected').onclick=()=>void openRights(rightsTracks.filter(t=>rightsChosen.has(t.id)));
btn('adminFolderRights').onclick=()=>void openFolderRights(select('browseSource').value,adminDir);
btn('adminEditRights').onclick=()=>void withAdminTracks([...adminSelected.values()],ts=>void openRights(ts));
async function openRights(ts:Track[]){
 if(!ts.length||ts.length>1000){message('Выберите от 1 до 1000 треков');return}
 try{const details=await api<Record<string,RightInfo>>('admin/rights/details','POST',JSON.stringify(ts.map(t=>t.id)));if(identity.role!=='admin')return;rightsEditing=ts;el('rightsSelection').textContent=ts.length===1?ts[0].name:ts.length+' треков — новые значения заменят прежние';const v=ts.length===1?details[ts[0].id]:undefined;select('rightsLicense').value=v?.license??'unknown';select('rightsVisibility').value=v?.visibility??'inherit';el<HTMLTextAreaElement>('rightsEvidence').value=v?.evidence??'';el<HTMLTextAreaElement>('rightsCredit').value=v?.credit??'';el('rightsEditStatus').textContent='';el('rightsCandidates').replaceChildren();btn('rightsScan').disabled=ts.length>100;btn('rightsExternal').disabled=ts.length>10;el('rightsExternalResults').replaceChildren();el<HTMLDialogElement>('rightsDialog').showModal()}catch(e){message(String(e))}
}
btn('rightsCancel').onclick=()=>el<HTMLDialogElement>('rightsDialog').close();
el<HTMLFormElement>('rightsForm').onsubmit=async e=>{
 e.preventDefault();if(rightsEditing.length>1&&!confirm('Изменить доступ ко всем выбранным трекам?'))return;
 btn('rightsApply').disabled=true;try{await api('admin/music-access/tracks','PATCH',JSON.stringify({ids:rightsEditing.map(t=>t.id),visibility:select('rightsVisibility').value}));el<HTMLDialogElement>('rightsDialog').close();await fetchLibrary();if(adminTab==='rights'&&rightsWorkspace==='manual')await findRights();else if(adminTab==='rights'&&rightsWorkspace==='journal')await loadRightsJobReview('')}catch(e){el('rightsEditStatus').textContent=String(e)}finally{btn('rightsApply').disabled=false}
};
const claimState:Record<string,string>={pending:'Ожидает рассмотрения',hide:'Снято с публикации',dismiss:'Отклонено',released:'Ограничение снято'};
async function refreshRightsSummary(){
 if(identity.role!=='admin')return;
 const owner=identity;try{const v=await api<RightsSummary>('admin/rights/summary');if(owner!==identity)return;btn('tabClaims').textContent='Обращения'+(v.pending?' ('+v.pending+')':'');if(v.pending)btn('adminNav').dataset.rightsPending=String(v.pending);else delete btn('adminNav').dataset.rightsPending;btn('adminNav').title=v.pending?'Новых обращений правообладателей: '+v.pending:'Управление';el('rightsMailStatus').textContent='Ожидают: '+v.pending+' · '+(v.smtpEnabled?'SMTP: в очереди '+v.queued+', ошибки отправки '+v.failed:'SMTP не настроен; проверяйте обращения в админке')}catch{if(owner===identity)el('rightsMailStatus').textContent='Не удалось обновить состояние обращений'}
}
async function loadRightsClaims(){
 const container=el('rightsClaims'),owner=identity;
 try{
  const claims=await api<RightClaim[]>('admin/rights/claims');if(identity!==owner||identity.role!=='admin')return;
  container.replaceChildren();if(!claims.length){container.textContent='Обращений нет';return}
  const filter=select('rightsClaimFilter').value;const filtered=claims.filter(c=>!filter||c.state===filter);if(!filtered.length){container.textContent='Обращений с таким статусом нет';return}for(const c of filtered){
   const row=document.createElement('div');row.className='service-panel rights-claim-card';const h=document.createElement('strong');h.textContent='#'+c.id+' · '+(claimState[c.state]??c.state)+' · '+new Date(c.created*1000).toLocaleString('ru-RU');const p=document.createElement('p');p.textContent=c.contact+' — '+c.reason;const meta=document.createElement('p');meta.textContent='ID '+c.trackId+(c.hidden?' · скрыто: '+c.hidden:'')+(c.decision?' · решение: '+c.decision:'');row.append(h,p,meta);
   if(c.state==='pending')row.append(action('Снять с публикации',()=>void openClaimReview(c)),action('Отклонить',async()=>{const note=prompt('Основание отклонения обращения');if(!note?.trim())return;try{await api('admin/rights/claims','PATCH',JSON.stringify({id:c.id,action:'dismiss',note}));await loadRightsClaims()}catch(e){message(String(e))}}));
   if(c.state==='hide')row.append(action('Снять ограничение по жалобе',async()=>{const note=prompt('Основание снятия ограничения. Треки останутся приватными до повторной публикации.');if(!note||note.trim().length<5)return;try{await api('admin/rights/claims/release','POST',JSON.stringify({id:c.id,note}));await loadRightsClaims();await fetchLibrary();if(adminTab==='rights'&&rightsWorkspace==='manual')await findRights()}catch(e){message(String(e))}}));
   container.append(row)
  }
 }catch(e){if(owner===identity)container.textContent=String(e)}finally{void refreshRightsSummary()}
}
let claimReview:RightClaim|undefined,claimReviewEpoch=0;
async function openClaimReview(c:RightClaim){
 claimReview=c;const epoch=++claimReviewEpoch;el('rightsClaimCopyStatus').textContent='Поиск точных и возможных копий…';el('rightsClaimExact').replaceChildren();el('rightsClaimPossible').replaceChildren();el<HTMLTextAreaElement>('rightsClaimNote').value='';el('rightsClaimError').textContent='';btn('rightsClaimAccept').disabled=true;el<HTMLDialogElement>('rightsClaimDialog').showModal();
 try{
  const copies=await api<RightsCopies>('admin/rights/claims/copies','POST',JSON.stringify({id:c.id}));
  if(epoch!==claimReviewEpoch||identity.role!=='admin')return;
  el('rightsClaimCopyStatus').textContent=(copies.original?'Исходный трек: '+copies.original.path:'Исходный файл отсутствует; будет скрыт его ID')+' · точных копий: '+copies.exact.length+' · возможных: '+copies.possible.length+(copies.skipped?' · не прочитано: '+copies.skipped:'');
  const ex=el('rightsClaimExact'),pos=el('rightsClaimPossible');
  const title=document.createElement('strong');title.textContent='Точные копии (скрываются автоматически)';ex.append(title);
  for(const t of copies.exact){const p=document.createElement('p');p.textContent=t.source+'/'+t.path;ex.append(p)}
  const caption=document.createElement('strong');caption.textContent='Возможные совпадения — отметьте после проверки';pos.append(caption);
  for(const t of copies.possible){const l=document.createElement('label'),check=document.createElement('input');check.type='checkbox';check.value=t.id;l.append(check,' '+t.source+'/'+t.path+' · '+(t.author??'')+' — '+(t.title??t.name));pos.append(l,document.createElement('div'))}
  btn('rightsClaimAccept').disabled=false
 }catch(e){if(epoch===claimReviewEpoch)el('rightsClaimError').textContent=String(e)}
}
btn('rightsClaimCancel').onclick=()=>{claimReviewEpoch++;claimReview=undefined;el<HTMLDialogElement>('rightsClaimDialog').close()};
el<HTMLFormElement>('rightsClaimForm').onsubmit=async e=>{
 e.preventDefault();const c=claimReview;if(!c)return;
 const selected=Array.from(el('rightsClaimPossible').querySelectorAll<HTMLInputElement>('input:checked')).map(x=>x.value);
 btn('rightsClaimAccept').disabled=true;
 try{const r=await api<{hidden:number,skipped:number}>('admin/rights/claims','PATCH',JSON.stringify({id:c.id,action:'hide',selected,note:el<HTMLTextAreaElement>('rightsClaimNote').value}));el<HTMLDialogElement>('rightsClaimDialog').close();claimReview=undefined;await loadRightsClaims();await fetchLibrary();if(adminTab==='rights'&&rightsWorkspace==='manual')await findRights();message('Снято с публикации: '+r.hidden+(r.skipped?' · не прочитано: '+r.skipped:''))}catch(e){el('rightsClaimError').textContent=String(e);btn('rightsClaimAccept').disabled=false}
};
btn('rightsRefreshClaims').onclick=()=>void loadRightsClaims();select('rightsClaimFilter').onchange=()=>void loadRightsClaims();
function openRightsReport(id='',track?:Track){
 const details=el('rightsReportTrack');details.hidden=!track;details.textContent=track?(track.title||track.name)+' · '+(track.author||'Автор неизвестен'):'';
 input('rightsReportID').value=id;input('rightsReportContact').value='';el<HTMLTextAreaElement>('rightsReportReason').value='';el('rightsReportStatus').textContent='';el<HTMLDialogElement>('rightsReportDialog').showModal()
}
btn('reportRights').onclick=()=>openRightsReport();
btn('rightsReportCancel').onclick=()=>el<HTMLDialogElement>('rightsReportDialog').close();
el<HTMLFormElement>('rightsReportForm').onsubmit=async e=>{
 e.preventDefault();btn('rightsReportSend').disabled=true;
 try{await api('rights/claims','POST',JSON.stringify({trackId:input('rightsReportID').value,contact:input('rightsReportContact').value,reason:el<HTMLTextAreaElement>('rightsReportReason').value}));el<HTMLDialogElement>('rightsReportDialog').close();message('Обращение передано администратору')}catch(e){el('rightsReportStatus').textContent=String(e)}finally{btn('rightsReportSend').disabled=false}
};
btn('rightsScan').onclick=async()=>{
 const selected=rightsEditing,box=el('rightsCandidates');box.textContent='Поиск…';btn('rightsScan').disabled=true;
 try{const data=await api<Record<string,{license:string,source:string,text:string}[]>>('admin/rights/candidates','POST',JSON.stringify(selected.map(t=>t.id)));if(identity.role!=='admin'||selected!==rightsEditing)return;box.replaceChildren();let n=0;for(const t of selected)for(const c of data[t.id]??[]){n++;const p=document.createElement('p');p.textContent=t.name+' · '+rightsLabel(c.license)+' · '+c.source+' — '+c.text;box.append(p);if(selected.length===1){const use=action('Использовать как основание после проверки',()=>{select('rightsLicense').value=c.license;el<HTMLTextAreaElement>('rightsEvidence').value=c.source+' — '+c.text});use.type='button';box.append(use)}}if(!n)box.textContent='Явные указания лицензии не найдены. Проверьте источник вручную.'}catch(e){box.textContent=String(e)}finally{btn('rightsScan').disabled=rightsEditing.length>100}
};

type TrackInfoSource={provider:string,url?:string,method:string,license?:string,status:string,text?:string};
type TrackInfoView=Pick<Track,'id'|'name'|'title'|'author'|'group'|'year'|'platform'|'chip'|'format'|'size'|'songs'|'song'>&{license:string,credit?:string,evidence?:string,state:string,updated?:number,sources:TrackInfoSource[]};
let trackInfoEpoch=0,trackInfoAbort:AbortController|undefined,trackInfoTarget:Track|undefined;
function clearTrackInfo(){
 trackInfoEpoch++;trackInfoAbort?.abort();trackInfoAbort=undefined;trackInfoTarget=undefined;
 const d=el<HTMLDialogElement>('rightsInfoDialog');if(d.open)d.close();
 el('trackInfoFields').replaceChildren();el('trackInfoSources').replaceChildren();el('trackInfoEvidence').textContent='';el('trackInfoEvidence').hidden=true;el('rightsInfoCredit').textContent='';el('rightsInfoLicense').textContent='';el('trackInfoStatus').textContent='';el('rightsInfoLink').hidden=true;el('rightsInfoLink').removeAttribute('href');el('rightsInfoTitle').textContent='Сведения о композиции';
}
function trackInfoButton(t:Track){const b=action('ⓘ',()=>{});b.type='button';b.className='track-info';b.title='Сведения о композиции';b.setAttribute('aria-label','Сведения: '+t.name);b.onclick=e=>{e.stopPropagation();void showRightsInfo(t)};b.ondblclick=e=>e.stopPropagation();return b}
function paintTrackInfo(v:TrackInfoView){
 el('rightsInfoTitle').textContent=v.title||v.name;
 const fields=el('trackInfoFields');fields.replaceChildren();
 const values:[string,string|undefined][]=[['Файл',v.name],['Автор',v.author||'Не установлен'],['Группа',v.group],['Год',v.year],['Формат',v.format.toUpperCase()],['Платформа',v.platform],['Чип',v.chip],['Размер',v.size.toLocaleString('ru-RU')+' Б'],['Подтрек',v.song?String(v.song)+' / '+v.songs:undefined]];
 for(const [key,value] of values){if(!value)continue;const dt=document.createElement('dt'),dd=document.createElement('dd');dt.textContent=key;dd.textContent=value;fields.append(dt,dd)}
 el('rightsInfoLicense').textContent='';el('rightsInfoCredit').textContent='';el<HTMLAnchorElement>('rightsInfoLink').hidden=true;el('trackInfoEvidence').hidden=true;
 const states:Record<string,string>={unchecked:'Поиск ещё не выполнен',identified:'Найдены сведения о происхождении; лицензия не подтверждена',missing:'Сведения не найдены',review:'Требует проверки',licensed:'Лицензия указана',applied:'Лицензия указана',failed:'Ошибка проверки',deferred:'Проверка отложена',skipped:'Пропущено'};
 el('trackInfoStatus').textContent=(states[v.state]??'Сведения требуют проверки')+(v.updated?' · '+new Date(v.updated*1000).toLocaleString('ru-RU'):'');
 const box=el('trackInfoSources');box.replaceChildren();
 for(const source of v.sources){const card=document.createElement('div');card.className='track-info-source';const title=document.createElement('strong');title.textContent=source.provider;card.append(title);
 const p=document.createElement('p');p.textContent=source.method+' · '+(rightsArchiveStatus[source.status]??source.status)+(source.license?' · '+rightsLabel(source.license):'');card.append(p);
 if(source.text){const detail=document.createElement('p');detail.textContent=source.text;card.append(detail)}
 if(source.url&&safeRightsSource(source.url))card.append(providerLink(source.url,'Первоисточник'));
 box.append(card)}
}
async function showRightsInfo(t:Track){
 clearTrackInfo();const epoch=++trackInfoEpoch;const owner=identity;trackInfoTarget=t;
 const d=el<HTMLDialogElement>('rightsInfoDialog'),local=!!t.file||t.source==='local';
 if(local)paintTrackInfo({...t,license:'unknown',state:'unchecked',sources:[]});btn('trackInfoClaim').hidden=true;btn('trackInfoClaim').disabled=true;d.showModal();
 if(local){el('trackInfoStatus').textContent='Локальный файл: сведения сервера отсутствуют';return}
 el('trackInfoStatus').textContent='Загрузка сведений…';const controller=new AbortController();trackInfoAbort=controller;
 try{const info=await api<TrackInfoView>('library/info/'+encodeURIComponent(t.id),'GET',undefined,controller.signal);if(epoch!==trackInfoEpoch||owner!==identity||!d.open)return;paintTrackInfo(info);btn('trackInfoClaim').disabled=false}
 catch(e){if(epoch===trackInfoEpoch&&d.open&&!controller.signal.aborted)el('trackInfoStatus').textContent='Сведения недоступны: '+String(e)}
}
btn('rightsInfoClose').onclick=()=>clearTrackInfo();
el<HTMLDialogElement>('rightsInfoDialog').addEventListener('cancel',()=>clearTrackInfo());
btn('trackInfoClaim').onclick=()=>{const t=trackInfoTarget;if(t){clearTrackInfo();openRightsReport(t.id,t)}};
for(const id of ['playerInfo','miniInfo'])btn(id).onclick=()=>{const t=queue[current];if(t)void showRightsInfo(t)};

setInterval(()=>{if(identity.role==='admin'&&!document.hidden)void refreshRightsSummary()},30000);
const rightsArchiveStatus:Record<string,string>={candidate:'Найдена явная лицензия — проверьте',review:'Найден текст разрешения — ручная проверка','archive-only':'Разрешение только архиву; не переносится на RuneAmp','no-license':'Явная лицензия не обнаружена','not-found':'Совпадение не найдено','not-configured':'Источник не настроен',error:'Ошибка доступа к источнику','query-error':'Архив отклонил запрос','previous-identity':'Ранее найденное совпадение происхождения, не лицензия',identity:'Совпадение происхождения, не лицензия','search-hit':'Результат поиска, не подтверждение прав',backoff:'Источник временно приостановлен'};
btn('rightsExternal').onclick=async()=>{
 const selected=rightsEditing,box=el('rightsExternalResults');box.textContent='Поиск в архивах…';btn('rightsExternal').disabled=true;
 try{
  const data=await api<Record<string,{provider:string,source?:string,license?:string,text?:string,status:string,author?:string}[]>>('admin/rights/external','POST',JSON.stringify(selected.map(t=>t.id)));
  if(identity.role!=='admin'||selected!==rightsEditing)return;box.replaceChildren();
  for(const t of selected){const heading=document.createElement('strong');heading.textContent=t.name;box.append(heading);for(const h of data[t.id]??[]){const p=document.createElement('p');p.textContent=h.provider+' · '+(rightsArchiveStatus[h.status]??h.status)+(h.license?' · '+rightsLabel(h.license):'')+(h.text?' · '+h.text:'');box.append(p);if(h.source&&safeRightsSource(h.source)){const a=document.createElement('a');a.textContent='Первоисточник';a.href=h.source;a.target='_blank';a.rel='noopener noreferrer';box.append(a);if(h.author&&h.text?.startsWith('Ссылка из профиля автора'))box.append(action('Добавить страницу автора',()=>{el<HTMLDialogElement>('rightsDialog').close();prefillAuthorSite(h.author!,h.source!)}))}if(h.license&&h.license!=='unknown'&&h.license!=='reserved'&&['candidate','review'].includes(h.status)&&selected.length===1){const use=action('Использовать после проверки',()=>{select('rightsLicense').value=h.license!;el<HTMLTextAreaElement>('rightsEvidence').value=(h.source??h.provider)+' — '+(h.text??'')});use.type='button';box.append(use)}}}
 }catch(e){box.textContent=String(e)}finally{btn('rightsExternal').disabled=rightsEditing.length>10}
};


// Account administration. Invitation plaintext is held only until the
// admin leaves this section or creates another invitation.
type ListenerView={name:string,status:string,created:number,updated:number};
type InviteView={id:number,label:string,created:number,expires:number,usedBy:string,revoked:boolean};
let usersEpoch=0,usersCursor='';
const userStates:Record<string,string>={email_pending:'Ожидает подтверждения email',pending:'Ожидает подтверждения',active:'Активен',blocked:'Заблокирован',rejected:'Отклонён'};
async function refreshUsersSummary(){
 if(identity.role!=='admin')return;
 const owner=identity;try{const v=await api<{pending:number,queued:number,failed:number,smtpEnabled:boolean}>('admin/users/summary');if(owner===identity){btn('tabUsers').textContent='Пользователи'+(v.pending?' ('+v.pending+')':'');el('registrationMailStatus').textContent='Ожидают: '+v.pending+' · '+(v.smtpEnabled?'SMTP: в очереди '+v.queued+', ошибки '+v.failed:'SMTP-уведомления выключены')}}catch{}
}
setInterval(()=>{if(!document.hidden)void refreshUsersSummary()},30000);
let registrationSettingsEpoch=0,registrationSettingsBusy=false;
function lockRegistrationSettings(locked:boolean,emailAvailable=true){select('registrationMode').disabled=locked;btn('registrationSettingsSave').disabled=locked;input('registrationCaptcha').disabled=locked;input('registrationEmailVerify').disabled=locked||!emailAvailable&&!input('registrationEmailVerify').checked}
function paintRegistrationSettings(p:RegistrationInfo){select('registrationMode').value=p.mode;input('registrationCaptcha').checked=p.captcha;input('registrationEmailVerify').checked=p.emailVerification;el('registrationEmailHint').textContent=p.emailAvailable?'':'Для проверки email настройте SMTP';lockRegistrationSettings(registrationSettingsBusy,p.emailAvailable)}
async function loadUsersPage(){
 const owner=identity;if(owner.role!=='admin'||registrationSettingsBusy)return;const epoch=++registrationSettingsEpoch;
 lockRegistrationSettings(true);
 el('registrationSettingsStatus').textContent='Загрузка…';
 try{
  const p=await api<RegistrationInfo>('admin/registration');
  if(owner!==identity||epoch!==registrationSettingsEpoch)return;
  paintRegistrationSettings(p);el('registrationSettingsStatus').textContent='';
  await Promise.all([loadUsers(''),loadInvites(),refreshUsersSummary()])
 }catch(e){if(owner===identity&&epoch===registrationSettingsEpoch)el('registrationSettingsStatus').textContent=String(e)}
}
el<HTMLFormElement>('registrationSettingsForm').onsubmit=async e=>{
 e.preventDefault();const owner=identity;if(owner.role!=='admin'||registrationSettingsBusy||select('registrationMode').disabled)return;
 registrationSettingsBusy=true;const epoch=++registrationSettingsEpoch,mode=select('registrationMode').value,captcha=input('registrationCaptcha').checked,emailVerification=input('registrationEmailVerify').checked;
 lockRegistrationSettings(true);el('registrationSettingsStatus').textContent='Сохранение…';
 try{const p=await api<RegistrationInfo>('admin/registration','PUT',JSON.stringify({mode,captcha,emailVerification}));if(owner!==identity||epoch!==registrationSettingsEpoch)return;registrationSettingsBusy=false;paintRegistrationSettings(p);el('registrationSettingsStatus').textContent='Настройки сохранены'}catch(e){if(owner===identity&&epoch===registrationSettingsEpoch)el('registrationSettingsStatus').textContent=String(e)}finally{registrationSettingsBusy=false;if(owner===identity)lockRegistrationSettings(false,el('registrationEmailHint').textContent==='')}
};
function userDate(t:number){return t?new Date(t*1000).toLocaleString('ru-RU'):'До обновления'}
async function loadUsers(after:string){
 const owner=identity,epoch=++usersEpoch,box=el('usersList');if(owner.role!=='admin')return;
 btn('usersNext').disabled=true;box.textContent='Загрузка…';
 try{
  const v=await api<{items:ListenerView[],next:string}>('admin/users?status='+encodeURIComponent(select('usersFilter').value)+'&after='+encodeURIComponent(after));
  if(owner!==identity||epoch!==usersEpoch)return;
  box.replaceChildren();usersCursor=v.next;btn('usersNext').disabled=!usersCursor;
  if(!v.items.length)box.textContent='Нет аккаунтов с таким статусом';
  for(const u of v.items){
   const row=document.createElement('article');row.className='account-admin-row';
   const title=document.createElement('strong');title.textContent=u.name;row.append(title);
   const detail=document.createElement('p');detail.textContent=(userStates[u.status]??u.status)+' · '+userDate(u.created);row.append(detail);
   const actions:Record<string,[string,string][]>= {pending:[['Подтвердить','approve'],['Отклонить','reject']],active:[['Заблокировать','block']],blocked:[['Разблокировать','unblock']],rejected:[['Вернуть на рассмотрение','reconsider']]};
   const tools=document.createElement('div');tools.className='tools';
   for(const [label,verb] of actions[u.status]??[]){const b=action(label,async()=>{if(owner!==identity||!confirm(label+' аккаунт '+u.name+'?'))return;b.disabled=true;try{await api('admin/users','PATCH',JSON.stringify({name:u.name,action:verb}));if(owner===identity){el('usersStatus').textContent='Аккаунт обновлён';await Promise.all([loadUsers(''),refreshUsersSummary()])}}catch(e){if(owner===identity)el('usersStatus').textContent=String(e)}finally{b.disabled=false}});tools.append(b)}
   row.append(tools);box.append(row)
  }
 }catch(e){if(owner===identity&&epoch===usersEpoch)box.textContent=String(e)}
}
select('usersFilter').onchange=()=>void loadUsers('');
btn('usersRefresh').onclick=()=>void loadUsers('');
btn('usersNext').onclick=()=>{if(usersCursor)void loadUsers(usersCursor)};
async function loadInvites(){
 const owner=identity,box=el('invitesList');if(owner.role!=='admin')return;
 try{
  const items=await api<InviteView[]>('admin/invites');if(owner!==identity)return;box.replaceChildren();
  if(!items.length)box.textContent='Нет приглашений';
  for(const v of items){
   const row=document.createElement('article');row.className='account-admin-row';
   const title=document.createElement('strong');title.textContent=v.label||'Приглашение №'+v.id;row.append(title);
   const detail=document.createElement('p');const status=v.usedBy?'Использовано: '+v.usedBy:v.revoked?'Отозвано':v.expires*1000<=Date.now()?'Истекло':'Действует';detail.textContent=status+' · до '+userDate(v.expires);row.append(detail);
   if(!v.revoked&&!v.usedBy&&v.expires*1000>Date.now())row.append(action('Отозвать',async()=>{if(!confirm('Отозвать приглашение?'))return;try{await api('admin/invites','DELETE',JSON.stringify({id:v.id}));if(owner===identity)await loadInvites()}catch(e){if(owner===identity)el('invitesStatus').textContent=String(e)}}));
   box.append(row)
  }
 }catch(e){if(owner===identity)box.textContent=String(e)}
}
el<HTMLFormElement>('inviteForm').onsubmit=async e=>{
 e.preventDefault();const owner=identity;if(owner.role!=='admin')return;input('inviteCode').value='';el('inviteCreated').hidden=true;
 try{const v=await api<{code:string}>('admin/invites','POST',JSON.stringify({label:input('inviteLabel').value,hours:Number(select('inviteHours').value)}));if(owner!==identity||adminTab!=='users'||location.pathname!=='/admin')return;input('inviteCode').value=v.code;el('inviteCreated').hidden=false;input('inviteLabel').value='';await loadInvites()}catch(e){if(owner===identity)el('invitesStatus').textContent=String(e)}
};
btn('inviteCopy').onclick=()=>void copyShareURL(input('inviteCode').value,input('inviteCode'));

// Multi-source rights discovery. Configurable local catalogs stay on the
// server; no arbitrary result URLs are requested by RuneAmp.
function safeRightsSource(raw:string){try{const u=new URL(raw);return u.protocol==='https:'&&!u.username&&!u.password&&!!u.hostname}catch{return false}}
type RightsProviderView={id:string,name:string,enabled:boolean,available:boolean,local:boolean,official?:boolean,refreshError?:string,refreshAttempt?:number,count:number,updated:number,lookups:number,matches:number,candidates:number,errors:number,backoff:number};
type RightsAuthorGrant={id:number,author:string,format:string,license:string,source:string,evidence:string,created:number};
let rightsProviderEpoch=0,rightsAuthorEpoch=0,rightsProviderBusy=false,rightsAuthorBusy=false;
function providerLink(url:string,label:string){const a=document.createElement('a');a.textContent=label;a.href=url;a.target='_blank';a.rel='noopener noreferrer';return a}
function paintRightsProviders(rows:RightsProviderView[]){
 const box=el('rightsProvidersList');box.replaceChildren();
 for(const v of rows){
  const row=document.createElement('article');row.className='rights-provider-row';
  const label=document.createElement('label'),check=document.createElement('input');check.type='checkbox';check.checked=v.enabled;check.dataset.available=String(v.available);check.disabled=rightsProviderBusy||rightsCatalogActive||rightsCatalogSubmitting||!v.available;check.setAttribute('aria-label','Источник '+v.name);label.append(check,' '+v.name);row.append(label);
  const p=document.createElement('p');p.textContent=(v.available?(v.enabled?'Включён':'Отключён'):'Не настроен')+(v.local?' · локальный':' · внешний')+(v.count?' · '+v.count.toLocaleString('ru-RU')+' записей':'')+(v.updated?' · '+new Date(v.updated*1000).toLocaleDateString('ru-RU'):'')+' · проверок '+v.lookups+' · совпадений '+v.matches+' · кандидатов '+v.candidates+' · ошибок '+v.errors+(v.backoff*1000>Date.now()?' · пауза до '+new Date(v.backoff*1000).toLocaleTimeString('ru-RU'):'');row.append(p);
  if(v.official){
   const info=document.createElement('p');info.className='muted';
   const stale=!v.updated||Date.now()-v.updated*1000>=7*86400000;
   info.textContent=!v.count?'Каталог ещё не загружен'+(v.enabled?' — загрузится перед поиском':''):stale?'Каталог старше недели'+(v.enabled?' — обновится перед поиском':''):'Каталог актуален';
   if(v.refreshError)info.textContent+=' · '+v.refreshError+(v.count?'; используется прежний индекс':'');
   row.append(info)
  }
  check.onchange=async()=>{if(rightsProviderBusy||rightsCatalogActive||identity.role!=='admin')return;const owner=identity;rightsProviderEpoch++;rightsProviderBusy=true;box.querySelectorAll('input').forEach(c=>c.disabled=true);el('rightsProvidersStatus').textContent='Сохранение…';try{const result=await api<RightsProviderView[]>('admin/rights/providers','PUT',JSON.stringify({id:v.id,enabled:check.checked}));if(owner!==identity)return;rightsProviderBusy=false;paintRightsProviders(result);el('rightsProvidersStatus').textContent='Настройки сохранены'}catch(e){if(owner===identity){rightsProviderBusy=false;paintRightsProviders(rows);el('rightsProvidersStatus').textContent=String(e)}}finally{rightsProviderBusy=false}};
  box.append(row)
 }
}
async function loadRightsProviders(){
 if(identity.role!=='admin'||rightsProviderBusy)return;const owner=identity,epoch=++rightsProviderEpoch;
 if(!el('rightsProvidersList').children.length)el('rightsProvidersStatus').textContent='Загрузка источников…';
 try{const rows=await api<RightsProviderView[]>('admin/rights/providers','GET',undefined,AbortSignal.timeout(10000));if(owner===identity&&epoch===rightsProviderEpoch&&!rightsProviderBusy){paintRightsProviders(rows);if(el('rightsProvidersStatus').textContent==='Загрузка источников…')el('rightsProvidersStatus').textContent=''}}catch(e){if(owner===identity)el('rightsProvidersStatus').textContent=String(e)}
}
btn('rightsProvidersRefresh').onclick=()=>void loadRightsProviders();
function catalogSelection(){
 const id=select('rightsCatalogProvider').value,fmt=select('rightsCatalogFormat');
 for(const opt of Array.from(fmt.options))opt.disabled=opt.value!=='jsonl'&&!(id==='modland'&&opt.value==='modland')&&!(id==='hvsc'&&opt.value==='stil')&&!(id==='amp'&&opt.value==='amp-html')&&!(id==='sndh'&&opt.value==='sndh-zip')&&!(id==='demozoo'&&opt.value==='demozoo-sql-gz')&&!(id==='scene'&&opt.value==='scene-list')&&!(id==='botb-index'&&opt.value==='botb-json');
 fmt.value=id==='modland'?'modland':id==='hvsc'?'stil':id==='amp'?'amp-html':id==='sndh'?'sndh-zip':id==='demozoo'?'demozoo-sql-gz':id==='scene'?'scene-list':id==='botb-index'?'botb-json':'jsonl';btn('rightsCatalogDownload').disabled=rightsProviderBusy||!['modland','sndh','demozoo','scene','hvsc'].includes(id)
 const help:Record<string,string>={modland:'Официальный индекс MD5. Можно скачать автоматически.',demozoo:'Официальный SQL.GZ, до 512 МиБ. API-ключ не нужен. Индексируются музыкальные произведения и ссылки.',scene:'Официальный ls-lR, список файлов, без скачивания музыки.',sndh:'Официальный полный ZIP SNDH. Можно скачать автоматически.',hvsc:'Скачать STIL.txt с официально указанного зеркала HVSC или импортировать DOCUMENTS/STIL.txt из своей коллекции.',amp:'Импорт сохранённой HTML-таблицы AMP. Официальная выгрузка пока не проверена.',csdb:'Прямой XML-провайдер работает по ID; готовая полная выгрузка не подтверждена.', 'botb-index':'Прямой API-провайдер доступен отдельно. Можно импортировать JSON-массив записей API без преобразования; полный дамп не подтверждён.'};
 el('rightsCatalogHelp').textContent=help[id]??'JSONL — пользовательский каталог.';
 const urls:Record<string,string>={modland:'https://ftp.modland.com/pub/documents/allmods_md5.zip',demozoo:'https://data.demozoo.org/demozoo-export.sql.gz',scene:'https://archive.scene.org/ls-lR.gz',sndh:'https://sndh.atari.org/download.php',hvsc:'https://hvsc.c64.org/downloads',amp:'https://amp.dascene.net/download.php',csdb:'https://csdb.dk/webservice/','botb-index':'https://battleofthebits.com/api/v1/documentation/index'};
 if(urls[id])el('rightsCatalogHelp').append(' ',providerLink(urls[id],'Официальный источник'));


}
select('rightsCatalogProvider').onchange=catalogSelection;catalogSelection();
type RightsCatalogJob={state:string,provider?:string,count:number,error?:string,phase?:string,started?:number,updated?:number,bytes?:number,totalBytes?:number,bytesPerSecond?:number,processed?:number};
let rightsCatalogActive=false,rightsCatalogSubmitting=false,rightsCatalogEpoch=0,rightsCatalogLastState='',rightsCatalogPolling=false;
const catalogNames:Record<string,string>={modland:'ModLand',sndh:'SNDH Archive',hvsc:'HVSC / STIL',scene:'Scene.org',amp:'AMP',demozoo:'Demozoo',csdb:'CSDb','botb-index':'Battle of the Bits'};
function catalogActive(v?:RightsCatalogJob){return !!v&&['downloading','indexing'].includes(v.state)}
function catalogBytes(n:number){return n>=1048576?(n/1048576).toLocaleString('ru-RU',{maximumFractionDigits:1})+' МиБ':(n/1024).toLocaleString('ru-RU',{maximumFractionDigits:0})+' КиБ'}
function catalogProgressText(v:RightsCatalogJob){
 const label=catalogNames[v.provider??'']??v.provider??'';
 const elapsed=v.started?' · '+Math.max(0,Math.floor(Date.now()/1000-v.started)).toLocaleString('ru-RU')+' с':'';
 if(v.state==='downloading'){
  const n=v.bytes??0,total=v.totalBytes??0;
  let text=label+': скачивание официального каталога · '+catalogBytes(n)+(total?' / '+catalogBytes(total)+' ('+Math.min(100,Math.floor(n/total*100))+'%)':'');
  if(v.bytesPerSecond)text+=' · '+catalogBytes(v.bytesPerSecond)+'/с';
  if(!n)text+=' · ожидание данных';
  else if(v.updated&&Date.now()/1000-v.updated>8)text+=' · ожидание следующих данных';
  return text+elapsed
 }
 if(v.state==='indexing'){
  if(v.phase==='cleanup'||v.phase==='preparing'||v.phase==='discarding'){const phase=v.phase==='cleanup'?'каталог готов, удаление прежней версии':v.phase==='preparing'?'подготовка нового индекса':'удаление незавершённого индекса';return label+': '+phase+(v.phase==='cleanup'?' · '+v.count.toLocaleString('ru-RU')+' записей в новом индексе':'')+(v.processed?' · удалено '+v.processed.toLocaleString('ru-RU'):'')+elapsed}
  if(v.phase==='parsing')return label+': разбор каталога'+(v.processed?' · обработано '+v.processed.toLocaleString('ru-RU')+(v.provider==='demozoo'?' строк дампа':' элементов'):'')+elapsed;
  return label+': индексация · '+v.count.toLocaleString('ru-RU')+' записей'+elapsed
 }
 if(v.state==='done')return label+': Импортировано '+v.count.toLocaleString('ru-RU')+' записей. Для повторного поиска используйте вкладку «Автоматика».';
 if(v.state==='failed')return label+': '+(v.error??'Ошибка импорта')+'; прежний каталог сохранён.';
 return 'Выбранные официальные каталоги обновляются перед автоматическим поиском.'
}
function paintCatalogBar(id:string,v?:RightsCatalogJob){
 const bar=el<HTMLProgressElement>(id);bar.hidden=!catalogActive(v);
 if(v?.state==='downloading'&&v.totalBytes){bar.max=v.totalBytes;bar.value=Math.min(v.bytes??0,v.totalBytes)}
 else{bar.max=1;bar.removeAttribute('value')}
}
function catalogControls(){
 const busy=rightsCatalogActive||rightsCatalogSubmitting||rightsProviderBusy;
 btn('rightsCatalogImport').disabled=busy;btn('rightsCatalogDownload').disabled=busy||!['modland','sndh','demozoo','scene','hvsc'].includes(select('rightsCatalogProvider').value);
 select('rightsCatalogProvider').disabled=busy;select('rightsCatalogFormat').disabled=busy;input('rightsCatalogFile').disabled=busy;
 el('rightsProvidersList').querySelectorAll<HTMLInputElement>('input[data-available]').forEach(c=>c.disabled=busy||c.dataset.available!=='true');
}
function paintRightsCatalog(v:RightsCatalogJob){
 const was=rightsCatalogLastState,key=[v.provider,v.started,v.state].join(':');
 rightsCatalogLastState=key;rightsCatalogActive=catalogActive(v);catalogControls();
 el('rightsCatalogStatus').textContent=catalogProgressText(v);el('rightsCatalogPollStatus').textContent='';paintCatalogBar('rightsCatalogProgress',v);
 if(was!==key&&['done','failed'].includes(v.state))void loadRightsProviders()
}
async function refreshRightsCatalog(){
 if(identity.role!=='admin'||rightsCatalogSubmitting||rightsCatalogPolling)return;
 const owner=identity,epoch=++rightsCatalogEpoch;rightsCatalogPolling=true;
 try{const v=await api<RightsCatalogJob>('admin/rights/catalog','GET',undefined,AbortSignal.timeout(10000));if(owner===identity&&epoch===rightsCatalogEpoch&&!rightsCatalogSubmitting)paintRightsCatalog(v)}
 catch(e){if(owner===identity&&epoch===rightsCatalogEpoch)el('rightsCatalogPollStatus').textContent='Не удалось обновить состояние; повторяем запрос. '+String(e)}
 finally{rightsCatalogPolling=false}
}
setInterval(()=>{if(!document.hidden&&identity.role==='admin'&&(rightsCatalogActive||adminTab==='rights'&&rightsWorkspace==='sources'&&location.pathname==='/admin'))void refreshRightsCatalog()},1000);
async function importRightsCatalog(download:boolean){
 if(identity.role!=='admin'||rightsProviderBusy||rightsCatalogActive||rightsCatalogSubmitting)return;
 const owner=identity,id=select('rightsCatalogProvider').value,format=download?({modland:'modland',sndh:'sndh-zip',demozoo:'demozoo-sql-gz',scene:'scene-list',hvsc:'stil'} as Record<string,string>)[id]:select('rightsCatalogFormat').value,file=input('rightsCatalogFile').files?.[0];
 if(!download&&!file){el('rightsCatalogStatus').textContent='Выберите файл каталога';return}
 if(!confirm('Заменить текущий локальный каталог выбранного источника?'))return;
 rightsCatalogSubmitting=true;rightsCatalogEpoch++;catalogControls();el('rightsCatalogStatus').textContent=download?'Запуск загрузки…':'Передача файла…';const bar=el<HTMLProgressElement>('rightsCatalogProgress');bar.hidden=false;bar.removeAttribute('value');
 try{
  const v=await api<RightsCatalogJob>('admin/rights/catalog?provider='+encodeURIComponent(id)+'&format='+encodeURIComponent(format)+(download?'&download=1':''),'POST',download?undefined:file);
  if(owner===identity){input('rightsCatalogFile').value='';paintRightsCatalog(v)}
 }catch(e){if(owner===identity){el('rightsCatalogStatus').textContent=String(e);paintCatalogBar('rightsCatalogProgress')}}
 finally{rightsCatalogSubmitting=false;catalogControls();if(owner===identity&&rightsCatalogActive)void refreshRightsCatalog()}
}
btn('rightsCatalogImport').onclick=()=>void importRightsCatalog(false);btn('rightsCatalogDownload').onclick=()=>void importRightsCatalog(true);
select('rightsAuthorLicense').replaceChildren(...Array.from(select('rightsLicense').options).filter(o=>o.value!=='unknown'&&o.value!=='reserved').map(o=>o.cloneNode(true)));
function paintRightsAuthors(items:RightsAuthorGrant[]){
 const box=el('rightsAuthorList');box.replaceChildren();if(!items.length){box.textContent='Разрешения ещё не добавлены';return}
 for(const g of items){const row=document.createElement('article');row.className='rights-provider-row';const title=document.createElement('strong');title.textContent=g.author+(g.format?' · '+g.format:' · все форматы')+' · '+rightsLabel(g.license);row.append(title);
  const p=document.createElement('p');p.textContent=g.evidence;row.append(p);if(safeRightsSource(g.source))row.append(providerLink(g.source,'Первоисточник'));
  const remove=action('Удалить правило',async()=>{if(rightsAuthorBusy||identity.role!=='admin'||!confirm('Удалить разрешение из реестра? Уже присвоенные лицензии не изменятся.'))return;const owner=identity;rightsAuthorBusy=true;try{const rows=await api<RightsAuthorGrant[]>('admin/rights/author-grants','DELETE',JSON.stringify({id:g.id}));if(owner===identity)paintRightsAuthors(rows)}catch(e){if(owner===identity)el('rightsAuthorStatus').textContent=String(e)}finally{rightsAuthorBusy=false;void loadRightsProviders()}});row.append(remove);box.append(row)
 }
}
async function loadRightsAuthors(){if(identity.role!=='admin'||rightsAuthorBusy)return;const owner=identity,epoch=++rightsAuthorEpoch;try{const rows=await api<RightsAuthorGrant[]>('admin/rights/author-grants');if(owner===identity&&epoch===rightsAuthorEpoch&&!rightsAuthorBusy)paintRightsAuthors(rows)}catch(e){if(owner===identity)el('rightsAuthorStatus').textContent=String(e)}}
el<HTMLFormElement>('rightsAuthorForm').onsubmit=async e=>{
 e.preventDefault();if(identity.role!=='admin'||rightsAuthorBusy)return;const owner=identity;rightsAuthorBusy=true;
 try{const rows=await api<RightsAuthorGrant[]>('admin/rights/author-grants','POST',JSON.stringify({author:input('rightsAuthorName').value,format:input('rightsAuthorFormat').value,license:select('rightsAuthorLicense').value,source:input('rightsAuthorSource').value,evidence:el<HTMLTextAreaElement>('rightsAuthorEvidence').value}));if(owner===identity){paintRightsAuthors(rows);el<HTMLFormElement>('rightsAuthorForm').reset();el('rightsAuthorStatus').textContent='Разрешение сохранено. При необходимости запустите повторный поиск.'}}catch(e){if(owner===identity)el('rightsAuthorStatus').textContent=String(e)}finally{rightsAuthorBusy=false;void loadRightsProviders()}
};

type RightsTrustedManifest={id:number,name:string,scope:string,created:number,approvedBy:string,revokedBy?:string,revoked?:number,reason?:string,count:number,applied:number};
type RightsTrustedEntry={sha256:string,author:string,license:string,source:string,evidence:string};
let rightsTrustedEpoch=0,rightsTrustedBusy=false,rightsTrustedCursor=0;
function paintRightsTrusted(items:RightsTrustedManifest[],append=false){
 const box=el('rightsTrustedList');if(!append)box.replaceChildren();rightsTrustedCursor=items.length===200?items[items.length-1].id:0;btn('rightsTrustedNext').disabled=!rightsTrustedCursor;if(!items.length&&!append){box.textContent='Доверенные наборы не добавлены';return}
 for(const m of items){
  const row=document.createElement('article');row.className='rights-provider-row';const title=document.createElement('strong');title.textContent='#'+m.id+' · '+m.name+' · '+(m.revoked?'Отозван':'Действует');row.append(title);
  const p=document.createElement('p');p.textContent=m.scope+' · Записей: '+m.count+' · Назначено: '+m.applied+' · '+new Date(m.created*1000).toLocaleString('ru-RU')+' · '+m.approvedBy;row.append(p);
  if(m.revoked){const reason=document.createElement('p');reason.textContent='Отозван '+new Date(m.revoked*1000).toLocaleString('ru-RU')+' · '+(m.revokedBy??'')+': '+m.reason;row.append(reason)}
  const details=document.createElement('details');const summary=document.createElement('summary');summary.textContent='Содержимое набора';details.append(summary);const list=document.createElement('div');details.append(list);row.append(details);
  details.ontoggle=async()=>{if(!details.open||list.childElementCount||identity.role!=='admin')return;const owner=identity;list.textContent='Загрузка…';try{const entries=await api<RightsTrustedEntry[]>('admin/rights/trusted?id='+m.id);if(owner!==identity||!row.isConnected)return;list.replaceChildren();for(const e of entries){const item=document.createElement('p');item.textContent=e.author+' · '+rightsLabel(e.license)+' · '+e.sha256+' · '+e.evidence;if(safeRightsSource(e.source))item.append(' · ',providerLink(e.source,'Источник'));list.append(item)}}catch(e){if(owner===identity)list.textContent=String(e)}};
  if(!m.revoked)row.append(action('Отозвать набор',async()=>{if(rightsTrustedBusy||identity.role!=='admin')return;const reason=prompt('Основание отзыва. Зависимые автоматические лицензии станут неизвестными и приватными.');if(!reason||reason.trim().length<10||!confirm('Отозвать доверенный набор и снять зависимые лицензии?'))return;const owner=identity;rightsTrustedBusy=true;try{const rows=await api<RightsTrustedManifest[]>('admin/rights/trusted','DELETE',JSON.stringify({id:m.id,reason,confirmed:true}));if(owner===identity){paintRightsTrusted(rows);el('rightsTrustedStatus').textContent='Набор отозван';await fetchLibrary()}}catch(e){if(owner===identity)el('rightsTrustedStatus').textContent=String(e)}finally{rightsTrustedBusy=false;void loadRightsProviders()}}));
  box.append(row)
 }
}
async function loadRightsTrusted(append=false){if(identity.role!=='admin'||rightsTrustedBusy||append&&!rightsTrustedCursor)return;const owner=identity,epoch=++rightsTrustedEpoch;try{const rows=await api<RightsTrustedManifest[]>('admin/rights/trusted'+(append?'?before='+rightsTrustedCursor:''));if(owner===identity&&epoch===rightsTrustedEpoch&&!rightsTrustedBusy)paintRightsTrusted(rows,append)}catch(e){if(owner===identity)el('rightsTrustedStatus').textContent=String(e)}}
btn('rightsTrustedNext').onclick=()=>void loadRightsTrusted(true);
el<HTMLFormElement>('rightsTrustedForm').onsubmit=async e=>{
 e.preventDefault();if(identity.role!=='admin'||rightsTrustedBusy)return;const owner=identity,file=input('rightsTrustedFile').files?.[0];if(!file||file.size>8*1024*1024){el('rightsTrustedStatus').textContent='Выберите JSON-файл до 8 МиБ';return}
 rightsTrustedBusy=true;
 try{const entries=JSON.parse(await file.text());if(!Array.isArray(entries)||!entries.length||entries.length>1000)throw Error('Нужен массив из 1–1000 записей');if(owner!==identity)return;if(!confirm('Подтвердить доверие к '+entries.length+' записям?'))return;
 const rows=await api<RightsTrustedManifest[]>('admin/rights/trusted','POST',JSON.stringify({name:input('rightsTrustedName').value,scope:el<HTMLTextAreaElement>('rightsTrustedScope').value,confirmed:input('rightsTrustedConfirm').checked,entries}));if(owner===identity){paintRightsTrusted(rows);el<HTMLFormElement>('rightsTrustedForm').reset();el('rightsTrustedStatus').textContent='Набор сохранён. Запустите повторную проверку неизвестных лицензий.'}
 }catch(e){if(owner===identity)el('rightsTrustedStatus').textContent=String(e)}finally{rightsTrustedBusy=false;void loadRightsProviders()}
};

type RightsAuthorSite={id:number,author:string,url:string,created:number};
type RightsAuthorSitesPage={items:RightsAuthorSite[],next:number};
let rightsSiteEpoch=0,rightsSiteBusy=false,rightsSiteCursor=0;
function prefillAuthorSite(author:string,url:string){
 if(identity.role!=='admin'||!safeRightsSource(url))return;
 goRightsWorkspace('authors');input('rightsAuthorSiteName').value=author;input('rightsAuthorSiteURL').value=url;el('rightsAuthorSiteForm').scrollIntoView({block:'center'});input('rightsAuthorSiteURL').focus()
}
function paintRightsAuthorSites(data:RightsAuthorSitesPage,append=false){
 const box=el('rightsAuthorSiteList');if(!append)box.replaceChildren();rightsSiteCursor=data.next;btn('rightsAuthorSiteNext').disabled=!data.next;
 if(!data.items.length&&!append){box.textContent='Страницы не добавлены';return}
 for(const s of data.items){
  const row=document.createElement('article');row.className='rights-provider-row';const title=document.createElement('strong');title.textContent=s.author;row.append(title);
  if(safeRightsSource(s.url))row.append(' · ',providerLink(s.url,s.url));
  row.append(action('Удалить страницу',async()=>{if(identity.role!=='admin'||rightsSiteBusy||!confirm('Удалить страницу автора из автоматического поиска?'))return;
   const owner=identity;rightsSiteBusy=true;try{const data=await api<RightsAuthorSitesPage>('admin/rights/author-sites','DELETE',JSON.stringify({id:s.id}));if(owner===identity)paintRightsAuthorSites(data)}catch(e){if(owner===identity)el('rightsAuthorSiteStatus').textContent=String(e)}finally{rightsSiteBusy=false;void loadRightsProviders()}
  }));box.append(row)
 }
}
async function loadRightsAuthorSites(after=0){
 if(identity.role!=='admin'||rightsSiteBusy)return;
 const owner=identity,epoch=++rightsSiteEpoch;
 try{const data=await api<RightsAuthorSitesPage>('admin/rights/author-sites?after='+after);if(owner===identity&&epoch===rightsSiteEpoch&&!rightsSiteBusy)paintRightsAuthorSites(data,after!==0)}catch(e){if(owner===identity)el('rightsAuthorSiteStatus').textContent=String(e)}
}
btn('rightsAuthorSiteNext').onclick=()=>{if(rightsSiteCursor)void loadRightsAuthorSites(rightsSiteCursor)};
el<HTMLFormElement>('rightsAuthorSiteForm').onsubmit=async e=>{
 e.preventDefault();if(identity.role!=='admin'||rightsSiteBusy)return;
 if(!confirm('Подтверждаете, что страница принадлежит автору? Найденные условия всё равно потребуют проверки.'))return;
 const owner=identity;rightsSiteBusy=true;
 try{const data=await api<RightsAuthorSitesPage>('admin/rights/author-sites','POST',JSON.stringify({author:input('rightsAuthorSiteName').value,url:input('rightsAuthorSiteURL').value}));if(owner===identity){paintRightsAuthorSites(data);el<HTMLFormElement>('rightsAuthorSiteForm').reset();el('rightsAuthorSiteStatus').textContent='Страница сохранена; она будет проверена при поиске треков автора.'}}catch(e){if(owner===identity)el('rightsAuthorSiteStatus').textContent=String(e)}finally{rightsSiteBusy=false;void loadRightsProviders()}
};

async function loadMusicAccess(){
 try { const p=await api<{enabled:boolean,visibility:string}>('admin/music-access'); select('musicAccessVisibility').value=p.visibility; el('musicAccessStatus').textContent=p.enabled?'': 'Выберите и сохраните общий уровень доступа; до этого действуют прежние настройки.'; } catch(e){el('musicAccessStatus').textContent=String(e)}
}
el<HTMLFormElement>('musicAccessForm').onsubmit=async e=>{e.preventDefault();try{await api('admin/music-access','PUT',JSON.stringify({visibility:select('musicAccessVisibility').value}));el('musicAccessStatus').textContent='Настройки сохранены';await fetchLibrary()}catch(err){el('musicAccessStatus').textContent=String(err)}};
