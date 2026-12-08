/* Sequential libarchive reader. Never writes filesystem entries.
 * Protocol: LE name length, name, LE size (UINT64_MAX unknown), type,
 * then for regular files repeated LE chunk length + bytes, zero ends.
 * Name length zero is end of archive. */
#include <archive.h>
#include <archive_entry.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <stdlib.h>
#include <locale.h>
#include <sys/resource.h>
static void put32(uint32_t n){unsigned char b[4];for(int i=0;i<4;i++)b[i]=n>>(i*8);if(fwrite(b,1,4,stdout)!=4)exit(3);}
static void put64(uint64_t n){put32(n);put32(n>>32);}
static void die(struct archive *a){fprintf(stderr,"%s\n",archive_error_string(a)?archive_error_string(a):"archive error");exit(2);}
int main(int argc,char **argv){
 if(argc!=2)return 2;
 setlocale(LC_ALL,"C.UTF-8");
 /* Each subprocess is bounded; compressed dictionaries cannot exhaust host RAM. */
 struct rlimit lim={768ULL*1024*1024,768ULL*1024*1024};
 if(setrlimit(RLIMIT_AS,&lim))return 3;
 struct archive *a=archive_read_new();if(!a)return 3;
 archive_read_support_filter_gzip(a);archive_read_support_filter_bzip2(a);
 archive_read_support_filter_xz(a);archive_read_support_filter_zstd(a);
 archive_read_support_format_7zip(a);archive_read_support_format_rar(a);
 archive_read_support_format_rar5(a);archive_read_support_format_tar(a);
 archive_read_support_format_zip(a);
 if(!strcmp(argv[1],"raw"))archive_read_support_format_raw(a);
 if(archive_read_open_fd(a,3,65536)!=ARCHIVE_OK)die(a);
 struct archive_entry *e;int r;
 while((r=archive_read_next_header(a,&e))!=ARCHIVE_EOF){
  if(r!=ARCHIVE_OK)die(a);
  if(archive_format(a)==ARCHIVE_FORMAT_RAW&&archive_filter_code(a,0)==ARCHIVE_FILTER_NONE)die(a);
  const char *name=archive_entry_pathname_utf8(e);if(!name)name=archive_entry_pathname(e);
  if(!name||!strlen(name)||strlen(name)>65536)die(a);
  int regular=archive_entry_filetype(e)==AE_IFREG&&!archive_entry_hardlink(e)&&!archive_entry_symlink(e);
  put32(strlen(name));if(fwrite(name,1,strlen(name),stdout)!=strlen(name))return 3;
  put64(archive_entry_size_is_set(e)?(uint64_t)archive_entry_size(e):UINT64_MAX);
  if(fputc(regular?(archive_format(a)==ARCHIVE_FORMAT_RAW?3:1):archive_entry_filetype(e)==AE_IFDIR?2:0,stdout)==EOF)return 3;
  if(regular){unsigned char buf[65536];la_ssize_t n;while((n=archive_read_data(a,buf,sizeof buf))>0){put32(n);if(fwrite(buf,1,n,stdout)!=(size_t)n)return 3;}if(n<0)die(a);put32(0);}
  else {if(archive_entry_size_is_set(e)&&archive_entry_size(e)>0)die(a);if(archive_read_data_skip(a)!=ARCHIVE_OK)die(a);}
  if(fflush(stdout))return 3;
 }
 put32(0);if(fflush(stdout))return 3;
 return archive_read_free(a)==ARCHIVE_OK?0:2;
}
