// Numeric IDs are part of the freestanding WASM replay ABI.
export const ayFormats={pt1:1,pt2:2,pt3:3,stp:4,asc:5,as0:6,psc:7,sqt:8,stc:9,psg:10,ym:11,vtx:12,ts:13} as const;
export type AYFormat=keyof typeof ayFormats;
export function formatOf(name:string):AYFormat|undefined{const ext=name.split('.').at(-1)?.toLowerCase()??'';return Object.prototype.hasOwnProperty.call(ayFormats,ext)?ext as AYFormat:undefined}
export function maxAYSize(format:AYFormat){return format==='pt3'||format==='ts'?131088:ayFormats[format]>=10?2*1024*1024:65536}

// Ayumi requires clock/(rate*64) < 1. Web Audio resamples buffers to the device rate.
export function aySynthesisRate(format:AYFormat,deviceRate:number){return Math.min(192000,Math.max(format==='ym'||format==='vtx'?64000:44100,deviceRate))}
