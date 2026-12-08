// YM timer effects, based on the ST-Sound format semantics.
// PCM is injected at the individual channel mixer, not over the entire song.
#include "ym2-drums.h"
struct YMVoiceFX {
 const uint8_t *sample;
 unsigned length,flags;
 double pos,step,sidPhase,sidStep;
 unsigned sidVolume;
 bool sinus;
};
struct YMEffects {
 YMVoiceFX voices[3];
 double syncPhase,syncStep;
 unsigned syncShape;
};
static YMEffects effects;
static const unsigned mfpDiv[]={0,4,10,16,50,64,100,200};
static unsigned timerHz(unsigned div,unsigned count){
 return div&&count?2457600u/(mfpDiv[div&7]*count):0;
}
static void drumStart(unsigned voice,const uint8_t *sample,unsigned length,unsigned flags,unsigned frequency,unsigned sampleRate){
 if(voice>=3||!sample||!length||!frequency)return;
 auto &v=effects.voices[voice];v.sample=sample;v.length=length;v.flags=flags;
 v.pos=0;v.step=(double)frequency/sampleRate;
}
static void ymCommand(const Dump &d,const uint8_t *r,unsigned slot,unsigned rate){
 unsigned code=r[slot?3:1]>>4,voiceCode=code&3;
 if(!voiceCode)return;
 unsigned voice=voiceCode-1,frequency=timerHz(r[slot?8:6]>>5,r[slot?15:14]);
 if(!frequency)return;
 unsigned kind=d.version==5?slot:code>>2;
 if(kind==1){
  unsigned n=r[8+voice]&31;
  if(n<d.drumCount)drumStart(voice,d.drums[n].data,d.drums[n].size,d.flags,frequency,rate);
 }else if(kind==0||kind==2){
  auto &v=effects.voices[voice];v.sinus=kind==2;v.sidStep=(double)frequency/((v.sinus?8:2)*rate);v.sidVolume=r[8+voice]&15;
 }else if(kind==3){
  effects.syncStep=(double)frequency/rate;effects.syncPhase=0;effects.syncShape=r[8+voice]&15;
 }

}
static void ymFrame(const Dump &d,unsigned frame,uint8_t *r,unsigned rate){
 uint8_t previous11=r[11],previous12=r[12];
 for(unsigned i=0;i<3;++i)effects.voices[i].sidStep=0;
 effects.syncStep=0;
 uint8_t regs[16]={};
 for(unsigned i=0;i<d.stride;++i)regs[i]=d.frames[d.interleaved?i*d.count+frame:frame*d.stride+i];
 memcpy(r,regs,14);
 if(d.version==2){
  if(regs[13]!=255){r[12]=0;r[13]=10;}
  else{r[11]=previous11;r[12]=previous12;}
  if(regs[10]&128){
   unsigned n=regs[10]&127;r[7]|=0x24;
   if(n<40&&regs[12])drumStart(2,sampleAdress[n],sampleLen[n],0,614400u/regs[12],rate);
  }
 }else if(d.version>=5){
  ymCommand(d,regs,0,rate);ymCommand(d,regs,1,rate);
 }
}
static void ymSample(ayumi &chip){
 if(effects.syncStep>0){
  effects.syncPhase+=effects.syncStep;
  if(effects.syncPhase>=1){effects.syncPhase-=(unsigned)effects.syncPhase;ayumi_set_envelope_shape(&chip,effects.syncShape);}
 }
 for(unsigned i=0;i<3;++i){
  auto &v=effects.voices[i];auto &c=chip.channels[i];c.pcm_active=0;
  if(v.sidStep>0){
   // YM6 original format spec describes an eight-step signed sine loop,
   // one sample per timer interrupt. The original SIDSINPOWER is unspecified;
   // use half-scale amplitude to retain headroom in the mixed PSG output.
   if(v.sinus){
    static const double wave[]={0,.7071067811865475,1,.7071067811865475,0,-.7071067811865475,-1,-.7071067811865475};
    c.pcm_active=1;c.pcm_level=wave[(unsigned)(v.sidPhase*8)&7]*v.sidVolume/32.0;
   }else{ayumi_set_volume(&chip,i,v.sidPhase>=.5?v.sidVolume:0);c.e_on=0;}
   v.sidPhase+=v.sidStep;v.sidPhase-=(unsigned)v.sidPhase;
   continue; // SID takes precedence on the same voice, as in ST-Sound.
  }
  if(v.sample&&v.pos<v.length){
   unsigned raw=v.sample[(unsigned)v.pos];
   c.pcm_active=1;
   if(v.flags&4)c.pcm_level=chip.dac_table[(raw&15)*2+1];
   else{if(v.flags&2)raw^=128;c.pcm_level=(double)raw/255;}
   v.pos+=v.step;
   if(v.pos>=v.length)v.sample=nullptr;
  }
 }
}
