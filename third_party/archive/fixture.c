/* Generate real 7z test archives with libarchive; no third-party music. */
#include <archive.h>
#include <archive_entry.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
int main(int argc,char **argv){
 if(argc!=3)return 1;
 int count=atoi(argv[2]);
 struct archive *a=archive_write_new();
 if(archive_write_set_format_7zip(a)!=ARCHIVE_OK||archive_write_open_filename(a,argv[1])!=ARCHIVE_OK)return 2;
 for(int i=0;i<count;i++){
  char name[128];snprintf(name,sizeof name,"MUSICIANS/%03d/tone-%06d.sid",i/1000,i);
  unsigned char data[150]={0};memcpy(data,"PSID",4);data[5]=2;data[7]=124;data[15]=1;data[17]=1;memcpy(data+22,"Synthetic fixture",17);data[124]=0x60;
  struct archive_entry *e=archive_entry_new();
  archive_entry_set_pathname(e,name);archive_entry_set_filetype(e,AE_IFREG);archive_entry_set_perm(e,0644);archive_entry_set_size(e,sizeof data);
  if(archive_write_header(a,e)!=ARCHIVE_OK||archive_write_data(a,data,sizeof data)!=sizeof data)return 3;
  archive_entry_free(e);
 }
 return archive_write_close(a)==ARCHIVE_OK&&archive_write_free(a)==ARCHIVE_OK?0:4;
}
