import {cp,mkdir,readFile,writeFile} from 'node:fs/promises';
import {sidCSP} from './sid-csp.mjs';
const source=new URL('../node_modules/libsidplayfp-wasm/dist/',import.meta.url);
const dest=new URL('../public/audio/sid-v2/',import.meta.url);
await mkdir(dest,{recursive:true});
for(const f of ['index.js','player.js','songlengths.js','upstream-versions.js','libsidplayfp.js','libsidplayfp.wasm','LICENSE','THIRD-PARTY-NOTICES.md','MODIFICATIONS.md','UPSTREAM.json','complete-source.tar.gz']){
 await cp(new URL(f,source),new URL(f,dest));
}

const glue=new URL('libsidplayfp.js',dest);
await writeFile(glue,sidCSP(await readFile(glue,'utf8')));
await cp(new URL('./sid-csp.mjs',import.meta.url),new URL('runeamp-sid-csp.mjs',dest));
