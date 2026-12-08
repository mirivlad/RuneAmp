// Synthetic 6510 program, three different pitches, no copyrighted music.
function toneSID(start=2,songs=3){
 const h=Buffer.alloc(124);h.write('PSID');[2,124,0x1000,0x1000,0x1040,songs,start].forEach((v,i)=>h.writeUInt16BE(v,4+i*2));h.write('Test tone',22);h.write('RuneAmp',54);
 const c=[0x0a,0x0a,0x0a,0x18,0x69,0x10,0x8d,0x01,0xd4];
 for(const [v,a] of [[0,0xd400],[0,0xd402],[8,0xd403],[0,0xd405],[0xf0,0xd406],[0x11,0xd404],[0x0f,0xd418]])c.push(0xa9,v,0x8d,a&255,a>>8);
 c.push(0x60);while(c.length<64)c.push(0xea);c.push(0x60);return Buffer.concat([h,Buffer.from(c)])
}
function multiSID(chips=3){
 const h=Buffer.alloc(124);h.write('PSID');[chips===3?4:3,124,0x1000,0x1000,0x1200,1,1].forEach((v,i)=>h.writeUInt16BE(v,4+i*2));h.write('Multi SID fixture',22);h[122]=0x42;if(chips===3)h[123]=0x44;
 const code=[],write=(v,a)=>code.push(0xa9,v,0x8d,a&255,a>>8);
 for(let c=0;c<chips;c++){
  const base=0xd400+c*32;
  for(let voice=0;voice<3;voice++){
   const a=base+voice*7;write(0,a);write(0x10+c*5+voice*3,a+1);write(0,a+2);write(8,a+3);write(0,a+5);write(0xf0,a+6);write(0x11,a+4)
  }
  write(0xf,base+24);
 }
 code.push(0x60);while(code.length<512)code.push(0xea);code.push(0x60);return Buffer.concat([h,Buffer.from(code)])
}
module.exports={toneSID,multiSID};
