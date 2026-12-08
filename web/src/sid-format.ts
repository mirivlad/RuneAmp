export const maxSIDSize=65536+126;
export const defaultSIDSeconds=180;
export function sidLimit(value:unknown){return typeof value==='number'&&Number.isInteger(value)&&value>=1&&value<=1800?value:defaultSIDSeconds}
export function sidHeader(b:Uint8Array,size=b.length){
 if(b.length<118||size>maxSIDSize)return;
 const signature=String.fromCharCode(...b.subarray(0,4)),v=new DataView(b.buffer,b.byteOffset,b.byteLength);
 const version=v.getUint16(4),offset=v.getUint16(6),songs=v.getUint16(14),defaultSong=v.getUint16(16);
 if(!['PSID','RSID'].includes(signature)||version<1||version>4||offset<(version===1?118:124)||offset>=size||songs<1||songs>256||defaultSong<1||defaultSong>songs)return;
 return {songs,defaultSong,song:defaultSong};
}
