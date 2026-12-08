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
