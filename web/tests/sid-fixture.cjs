// Synthetic 6510 program, three different pitches, no copyrighted music.
function toneSID(start=2,songs=3){
 const h=Buffer.alloc(124);h.write('PSID');[2,124,0x1000,0x1000,0x1040,songs,start].forEach((v,i)=>h.writeUInt16BE(v,4+i*2));h.write('Test tone',22);h.write('RuneAmp',54);
 const c=[0x0a,0x0a,0x0a,0x18,0x69,0x10,0x8d,0x01,0xd4];
 for(const [v,a] of [[0,0xd400],[0,0xd402],[8,0xd403],[0,0xd405],[0xf0,0xd406],[0x11,0xd404],[0x0f,0xd418]])c.push(0xa9,v,0x8d,a&255,a>>8);
 c.push(0x60);while(c.length<64)c.push(0xea);c.push(0x60);return Buffer.concat([h,Buffer.from(c)])
}
module.exports={toneSID};
