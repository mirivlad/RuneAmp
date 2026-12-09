// The first NDJSON record is flushed independently of the final queue array.
// Keep one snapshot and one request; truncated streams cannot silently
// masquerade as complete station cycles.
export type StationStart<T>={first:T|null;count:number;profile:string};
export async function readStationStream<T extends {id:string}>(response:Response,onFirst:(header:StationStart<T>)=>void):Promise<T[]>{
 if(!response.ok)throw Error((await response.json().catch(()=>({error:'HTTP '+response.status}))).error??'HTTP '+response.status);
 if(!response.body)throw Error('Поток радиостанции недоступен');
 const reader=response.body.getReader(),decoder=new TextDecoder();
 let header:StationStart<T>|undefined,first='',parts:string[]=[];
 try{
  for(;;){
   const {done,value}=await reader.read(),chunk=decoder.decode(value,{stream:!done});
   if(!header){
    first+=chunk;const end=first.indexOf('\n');
    if(end>=0){
     header=JSON.parse(first.slice(0,end));
     if(!header||!Number.isSafeInteger(header.count)||header.count<0||header.count>1_000_000||!!header.first!==(header.count>0)||header.first&&typeof header.first.id!=='string')throw Error('Некорректная подборка');
     onFirst(header);parts.push(first.slice(end+1));first='';
    }else if(first.length>65536)throw Error('Некорректный заголовок радиостанции');
   }else parts.push(chunk);
   if(done)break
  }
  if(!header)throw Error('Подборка не получена');
  const tracks=JSON.parse(parts.join('')) as T[];
  if(!Array.isArray(tracks)||tracks.length!==header.count||header.first&&!tracks.some(t=>t.id===header!.first!.id))throw Error('Неполная очередь радиостанции');
  return tracks
 }finally{await reader.cancel().catch(()=>{});reader.releaseLock()}
}
