#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include <dlfcn.h>
typedef struct { void *h; int (*load)(const uint8_t*,uint32_t); int (*slice)(int); int (*peek)(void); void (*setin)(int); void (*recv)(int); void (*en)(int); uint8_t (*rd)(uint16_t); int (*opt)(const char*,int); } Core;
static Core open_core(const char*p){ Core c; c.h=dlopen(p,RTLD_NOW|RTLD_LOCAL); if(!c.h){puts(dlerror());exit(1);}
 c.load=dlsym(c.h,"emu_load_rom"); c.slice=dlsym(c.h,"emu_run_slice"); c.peek=dlsym(c.h,"emu_link_peek"); c.setin=dlsym(c.h,"emu_link_set_in"); c.recv=dlsym(c.h,"emu_link_receive"); c.en=dlsym(c.h,"emu_link_enable"); c.rd=dlsym(c.h,"emu_debug_read"); c.opt=dlsym(c.h,"emu_set_option"); return c; }
static void mkrom(uint8_t*r,const uint8_t*prog,int n,int cgb){ memset(r,0,0x8000); r[0x100]=0x00; r[0x101]=0xC3; r[0x102]=0x50; r[0x103]=0x01; r[0x143]=cgb?0x80:0; memcpy(r+0x150,prog,n); }
int main(int argc,char**argv){
 static uint8_t ra[0x8000], rb[0x8000];
 const uint8_t master[]={0x31,0xFE,0xFF,0x21,0x00,0xC0,0x06,0x00,
   0x78,0x87,0x80,0x3C,0xE0,0x01,0x3E,0x81,0xE0,0x02, 0xF0,0x02,0xE6,0x80,0x20,0xFA, 0xF0,0x01,0x22, 0x0E,0x00,0x0D,0x20,0xFD, 0x04,0x78,0xFE,0x0A, 0x20,0xE2, 0x18,0xFE};
 const uint8_t slave[]={0x31,0xFE,0xFF,0x21,0x00,0xC0,0x06,0x40,
   0x78,0xE0,0x01,0x3E,0x80,0xE0,0x02, 0xF0,0x02,0xE6,0x80,0x20,0xFA, 0xF0,0x01,0x22, 0xC6,0x40,0x47, 0x7D,0xFE,0x0A, 0x20,0xE8, 0x18,0xFE};
 int cgb=argc>1; mkrom(ra,master,sizeof master,cgb); mkrom(rb,slave,sizeof slave,cgb);
 Core A=open_core("./a.so"), B=open_core("./b.so");
 A.opt("boot_anim",0); B.opt("boot_anim",0);
 A.load(ra,sizeof ra); B.load(rb,sizeof rb); A.en(1); B.en(1);
 int pendA=-1,pendB=-1;
 for(int fr=0; fr<120; fr++) for(int t=0;t<70224;t+=64){
   int fa=A.slice(64), fb=B.slice(64);
   if(fa&1){ int p=B.peek(); A.setin((p&0x100)?(p&0xFF):0xFF); pendA=(fa>>8)&0xFF; }
   if(fb&1){ int p=A.peek(); B.setin((p&0x100)?(p&0xFF):0xFF); pendB=(fb>>8)&0xFF; }
   if(fa&2){ B.recv(pendA); }
   if(fb&2){ A.recv(pendB); }
 }
 printf("%s master got:", cgb?"CGB":"DMG"); for(int i=0;i<10;i++) printf(" %02X",A.rd(0xC000+i)); printf("\n");
 printf("%s slave  got:", cgb?"CGB":"DMG"); for(int i=0;i<10;i++) printf(" %02X",B.rd(0xC000+i)); printf("\n");
 printf("expected master: 40"); for(int i=1;i<10;i++) printf(" %02X",(3*(i-1)+1)+0x40); printf("\nexpected slave :"); for(int i=0;i<10;i++) printf(" %02X",3*i+1); printf("\n");
 return 0; }
