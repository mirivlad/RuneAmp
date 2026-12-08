// Synthetic tones only. A PT3 with one instrument and three independent notes.
function tonePT3(){
 const b=Buffer.alloc(600);b.write('ProTracker 3.6 test');b[98]=32;b[99]=0;b[100]=6;b[101]=1;b[102]=0;b[201]=0;b[202]=255;
 b.writeUInt16LE(205,103);b.writeUInt16LE(220,107);b.writeUInt16LE(226,169);
 b.set([0,1,1,0x8f,0,0],220);b.set([0,1,0],226);
 for(let c=0;c<3;c++){const p=240+c*100;b.writeUInt16LE(p,205+c*2);b.set([0xd1,0xcf,0x50+24+c*7,...Array(70).fill(0xd0),0],p)}
 return b;
}
function toneTS(){const a=tonePT3(),tail=Buffer.alloc(16);tail.write('PT3!');tail.writeUInt16LE(a.length,4);tail.write('PT3!',6);tail.writeUInt16LE(a.length,10);tail.write('02TS',12);return Buffer.concat([a,a,tail])}
function tonePSG(){return Buffer.from([80,83,71,26,...Array(12).fill(0),0,250,1,0,7,62,8,15,...Array(1000).fill(255),253])}
function toneYM(){const frames=1000,b=Buffer.alloc(4+frames*14);b.write('YM3!');b.fill(250,4,4+frames);b.fill(62,4+7*frames,4+8*frames);b.fill(12,4+8*frames,4+9*frames);b.fill(255,4+13*frames);return b}
module.exports={tonePT3,toneTS,tonePSG,toneYM};
