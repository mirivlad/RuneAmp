// Synthetic single-note MOD, no third-party music.
function toneMOD(old=false){
 const instruments=old?15:31,head=20+30*instruments+130+(old?0:4),b=Buffer.alloc(head+1024+64);
 b.write('RuneAmp test tone');b.write('Sine',20);b.writeUInt16BE(32,42);b[45]=64;b.writeUInt16BE(32,48);
 const order=20+30*instruments;b[order]=1;b[order+1]=0x7f;if(!old)b.write('M.K.',head-4);
 b[head]=1;b[head+1]=0xac;b[head+2]=0x10;
 for(let i=0;i<64;i++)b.writeInt8(Math.round(Math.sin(i/64*Math.PI*2)*110),head+1024+i);
 return b;
}
module.exports={toneMOD};
