import {cp,mkdir} from 'node:fs/promises';
const source=new URL('../node_modules/libsidplayfp-wasm/dist/',import.meta.url);
const dest=new URL('../public/audio/sid/',import.meta.url);
await mkdir(dest,{recursive:true});
for(const f of ['index.js','player.js','songlengths.js','upstream-versions.js','libsidplayfp.js','libsidplayfp.wasm','LICENSE','THIRD-PARTY-NOTICES.md','MODIFICATIONS.md','UPSTREAM.json','complete-source.tar.gz']){
 await cp(new URL(f,source),new URL(f,dest));
}
