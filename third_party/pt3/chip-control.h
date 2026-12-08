/* Model and mix changes preserve all playback and oscillator state. */
static int native_model;
static int chip_model;
static const unsigned char pan_order[6][3]={{0,1,2},{0,2,1},{1,0,2},{2,0,1},{1,2,0},{2,1,0}};
int rr_chip_model(void){return chip_model;}
void rr_chip_control(int model,int layout,int mask){
 if(model<0||model>2||layout<0||layout>6||mask<0||mask>7)return;
 chip_model=model?model-1:native_model;
 ayumi_set_model(&chip,chip_model);
 for(int i=0;i<3;i++){
  ayumi_set_pan(&chip,i,layout==6?.5:.1+.4*pan_order[layout][i],0);
  chip.channels[i].muted=(mask>>i)&1;
 }
}

// Diagnostic tap: no new oscillator, no changes to the stereo audio path.
// 14 latched PSG registers, clock, current envelope step, PCM voice bitmask.
static uint32_t chip_regs[17];
static float chip_scope[16384*3];
static int chip_inspect;
void rr_chip_inspect(int enabled){chip_inspect=!!enabled;}
uint32_t *rr_chip_registers(void){return chip_regs;}
float *rr_chip_scope(void){return chip_scope;}
static void chip_inspect_init(unsigned clock){
 for(int i=0;i<17;i++)chip_regs[i]=0;
 chip_regs[14]=clock;chip_inspect=0;
}
static void chip_latch(const uint8_t *r){
 static const uint8_t mask[14]={255,15,255,15,255,15,31,255,31,31,31,255,255,15};
 for(int i=0;i<14;i++)if(i!=13||r[i]!=255)chip_regs[i]=r[i]&mask[i];
}
static void chip_tap(int frame){
 if(!chip_inspect)return;
 chip_regs[15]=chip.envelope;chip_regs[16]=0;
 for(int c=0;c<3;c++){
  chip_scope[frame*3+c]=(float)chip.channels[c].scope_level;
  if(chip.channels[c].pcm_active)chip_regs[16]|=1u<<c;
 }
}
