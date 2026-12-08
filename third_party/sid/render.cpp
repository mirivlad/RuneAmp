// RuneAmp SID renderer, GPL-3.0. libsidplayfp performs C64 emulation.
// Input is a bounded PSID/RSID buffer on stdin; output is stereo S16LE.
#include <sidplayfp/sidplayfp.h>
#include <sidplayfp/SidTune.h>
#include <sidplayfp/SidConfig.h>
#include <sidplayfp/SidInfo.h>
#include <sidplayfp/builders/residfp.h>
#include <cstdio>
#include <cstdlib>
#include <cstdint>
#include <vector>
#include <algorithm>
int main(int argc,char **argv){
 if(argc!=3)return 2;
 char *end=nullptr;
 long song=strtol(argv[1],&end,10);if(*end||song<1||song>256)return 2;
 long seconds=strtol(argv[2],&end,10);if(*end||seconds<1||seconds>1800)return 2;
 std::vector<uint8_t> data(65536+126+1);
 size_t n=fread(data.data(),1,data.size(),stdin);
 if(ferror(stdin)||n<118||n>=data.size())return 2;
 SidTune tune(data.data(),n);
 if(!tune.getStatus()||tune.selectSong(song)!=(unsigned)song)return 3;
 ReSIDfpBuilder builder("RuneAmp");
 sidplayfp engine;
 builder.create(engine.info().maxsids());
 if(!builder.getStatus())return 3;
 SidConfig cfg=engine.config();cfg.sidEmulation=&builder;cfg.frequency=44100;cfg.playback=SidConfig::STEREO;
 if(!engine.config(cfg)||!engine.load(&tune))return 3;
 short pcm[8192];long remaining=seconds*44100L*2;
 while(remaining>0){
  unsigned want=std::min<long>(remaining,8192);
  unsigned count=engine.play(pcm,want);
  if(!count||count>want)return 4;
  if(fwrite(pcm,sizeof(short),count,stdout)!=count)return 5;
  remaining-=count;
 }
 return fflush(stdout)==0?0:5;
}
