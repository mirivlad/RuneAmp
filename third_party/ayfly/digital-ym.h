// Bounded MIX1 and YM-Tracker playback, based on ST-Sound's documented layouts.
// These are sampled-audio formats, not PSG register dumps.
struct DigitalSample {const uint8_t *data;unsigned size,repeat;};
struct DigitalVoice {unsigned sample,volume;double pos,step;bool active,loop;};
struct DigitalYM {
 unsigned kind,flags,count,hz,loop,voices,shift,sampleCount;
 const uint8_t *blocks,*samples,*frames;
 unsigned sampleSize,frame,block,repeats,passes;
 int remaining;
 double position;
 DigitalSample bank[256];
 DigitalVoice voice[8];
};
static DigitalYM digital;
static bool decodeDigitalYM(const uint8_t *p,size_t len,Dump &d){
 if(len<24||!match(p+4,"LeOnArD!",8))return false;
 digital={};
 if(match(p,"MIX1",4)){
  unsigned flags=be32(p+12),size=be32(p+16),count=be32(p+20);
  if(!count||!size||count>(len-24)/12)return false;
  size_t off=24+size_t(count)*12;
  if(!stringsEnd(p,len,off,3)||size>len-off)return false;
  for(unsigned i=0;i<count;i++){
   const uint8_t *b=p+24+i*12;unsigned start=be32(b),n=be32(b+4);
   // Some historical MIX1 blocks overstate the final sample by three bytes.
   // Clamp only this small trailing mismatch; never read outside the bank.
   if(!n||start>=size||(n>size-start&&n-(size-start)>3)||!be16(b+8)||!be16(b+10))return false;
  }
  digital.kind=1;digital.flags=flags;digital.count=count;digital.blocks=p+24;digital.samples=p+off;digital.sampleSize=size;
 }else if(match(p,"YMT1",4)||match(p,"YMT2",4)){
  if(len<30)return false;
  unsigned voices=be16(p+12),hz=be16(p+14),count=be32(p+16),loop=be32(p+20),samples=be16(p+24),flags=be32(p+26);
  bool v2=p[3]=='2';size_t off=30;
  if(!voices||voices>8||hz<1||hz>1000||!count||samples>256||!stringsEnd(p,len,off,3))return false;
  for(unsigned i=0;i<samples;i++){
   unsigned header=v2?6:2;if(len-off<header)return false;
   unsigned size=be16(p+off),repeat=v2?be16(p+off+2):size;off+=header;
   if(size>len-off)return false;
   if(repeat>size)repeat=size;
   digital.bank[i]={p+off,size,repeat};off+=size;
  }
  unsigned stride=voices*4;
  if(count>(len-off)/stride)return false;
  const uint8_t *frames=p+off;
  for(unsigned f=0;f<count;f++)for(unsigned v=0;v<voices;v++){
   unsigned note=frames[(flags&1)?v*4*count+f:f*stride+v*4];
   if(note!=255&&note>=samples)return false;
  }
  digital.kind=v2?3:2;digital.flags=flags;digital.count=count;digital.hz=hz;digital.loop=loop;digital.voices=voices;digital.shift=v2?flags>>28:0;digital.sampleCount=samples;digital.frames=frames;
 }else return false;
 d={};d.count=1;d.hz=50;d.clock=2000000;d.ym=1;d.version=100+digital.kind;return true;
}
static float sampleValue(unsigned v,bool sign){return (float)(sign?(int)(int8_t)v:(int)v-128)/128.f;}
static bool digitalNext(int rate,float &value){
 value=0;
 if(digital.kind==1){
  if(digital.block>=digital.count)return false;
  const uint8_t *b=digital.blocks+digital.block*12;unsigned start=be32(b),len=be32(b+4),freq=be16(b+10);
  if(len>digital.sampleSize-start)len=digital.sampleSize-start;
  if(!digital.repeats)digital.repeats=be16(b+8);
  value=sampleValue(digital.samples[start+(unsigned)digital.position],(digital.flags&1)!=0);
  digital.position+=(double)freq/rate;
  if(digital.position>=len){
   digital.position-= (unsigned)digital.position;
   if(!--digital.repeats)++digital.block;
  }
  return true;
 }
 if(digital.remaining<=0){
  if(digital.frame>=digital.count){
   if(!digital.loop||digital.loop>=digital.count||++digital.passes>=2)return false;
   digital.frame=digital.loop;
  }
  unsigned f=digital.frame++,stride=digital.voices*4;
  for(unsigned c=0;c<digital.voices;c++){
   auto reg=[&](unsigned r){return digital.frames[(digital.flags&1)?(c*4+r)*digital.count+f:f*stride+c*4+r];};
   auto &v=digital.voice[c];unsigned freq=(reg(2)<<8)|reg(3),note=reg(0);
   if(!freq){v.active=false;continue;}
   v.volume=reg(1)&63;v.loop=(reg(1)&64)!=0;v.step=(double)freq*(1u<<digital.shift)/rate;
   if(note!=255){v.sample=note;v.pos=0;v.active=digital.bank[note].size!=0;}
  }
  digital.remaining+=rate;
 }
 digital.remaining-=digital.hz;
 for(unsigned c=0;c<digital.voices;c++){
  auto &v=digital.voice[c];if(!v.active)continue;
  const auto &s=digital.bank[v.sample];unsigned raw=s.data[(unsigned)v.pos];
  float val=(digital.flags&4)?((float)(raw&15)-7.5f)/7.5f:sampleValue(raw,(digital.flags&2)!=0);
  value+=val*v.volume/(63.f*digital.voices);
  v.pos+=v.step;
  if(v.pos>=s.size){
   if(v.loop&&s.repeat){
    double over=v.pos-s.size;v.pos=s.size-s.repeat+over-(unsigned)(over/s.repeat)*s.repeat;
   }else v.active=false;
  }
 }
 return true;
}
