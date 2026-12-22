#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"
#include "probe_load.h"

static uint8_t romb[0x8000];
static void put(int at, const uint8_t *b, int n){ memcpy(romb+at,b,n); }

static void writePPM(const char *path){
    const uint32_t *fb = emu_framebuffer();
    FILE *f=fopen(path,"wb"); int w=emu_width(), h=emu_height();
    fprintf(f,"P6 %d %d 255\n",w,h);
    for(int i=0;i<w*h;i++){ uint8_t px[3]={fb[i]>>16,fb[i]>>8,fb[i]}; fwrite(px,1,3,f);} fclose(f);
}

/* DMG STOP LCD relaxation: D(t) = Deq + (D0-Deq)*exp(-t/tau), in
   shade units. Entry shade is 2 everywhere. At t=0 nothing has
   moved; at t=tau a non-selected row is round(2/e)=1 and the
   selected row is round(3-1/e)=3; at t=4*tau non-selected rows
   are round(2*exp(-4))=0 and the selected row stays 3. The tau
   values are unmeasured placeholders (see gb.c); this check pins
   the equation's shape, not any hardware time constant.
   darkLine: selected row, -1 = VBlank (none), -2 = SGB unchanged. */
static int stopScreenCheck(int hardware, int ly, int darkLine){
    memset(romb,0,sizeof romb);
    const uint8_t hdr[]={0x00,0xC3,0x50,0x01}; put(0x100,hdr,4);
    memcpy(romb+0x134,"STOPTEST",8); romb[0x147]=0;
    romb[0x150]=0x18; romb[0x151]=0xFE;
    emu_set_option("hardware",hardware);
    if(!emu_load_rom(romb,sizeof romb)) return 0;
    g.lcdc=0x91; g.ly=ly; g.dot=10; g.mode=(ly<144)?3:1; g.regMode=g.mode;
    for(int i=0;i<160*144;i++) g.disp[i]=2;
    g.cycles=1000000;
    enterStopMode();
    if(g.stopMode!=1) return 0;
    if(darkLine==-2){ /* SGB: no panel model, frame untouched */
        g.cycles+=4*(uint64_t)STOP_LCD_TAU_OFF_DOTS; stopLcdUpdate();
        for(int i=0;i<160*144;i++) if(g.disp[i]!=2) return 0;
        return 1;
    }
    /* t=0: still the entry frame */
    stopLcdUpdate();
    for(int i=0;i<160*144;i++) if((g.disp[i]&3)!=2) return 0;
    /* t=tau: gradual, not instant white */
    g.cycles+=(uint64_t)STOP_LCD_TAU_OFF_DOTS; stopLcdUpdate();
    for(int y=0;y<144;y++){
        int want=(y==darkLine)?3:1;
        for(int x=0;x<160;x++) if((g.disp[y*160+x]&3)!=want) return 0;
    }
    /* t=4*tau: end state (all white, or white + selected row) */
    g.cycles+=3*(uint64_t)STOP_LCD_TAU_OFF_DOTS; stopLcdUpdate();
    for(int y=0;y<144;y++){
        int want=(y==darkLine)?3:0;
        for(int x=0;x<160;x++) if((g.disp[y*160+x]&3)!=want) return 0;
    }
    /* wake: entry-shade bits dropped, shades kept */
    stopLcdFinish();
    for(int y=0;y<144;y++){
        int want=(y==darkLine)?3:0;
        for(int x=0;x<160;x++) if(g.disp[y*160+x]!=want) return 0;
    }
    return g.stopLcdRow==0;
}

int main(int argc, char **argv){
    emu_set_option("boot_anim", 0);
    if(argc>1){ /* run a real ROM: test <rom> <frames> */
        static uint8_t buf[0x800000]; size_t n=probe_read_file_unchecked(argv[1],buf,sizeof buf);
        emu_load_rom(buf,(uint32_t)n); int frames=argc>2?atoi(argv[2]):600;
        for(int i=0;i<frames;i++) emu_run_frame();
        printf("serial: %s\n", emu_serial_log()); writePPM("out.ppm"); return 0;
    }
    /* synthetic ROM */
    memset(romb,0,sizeof romb);
    const uint8_t hdr[]={0x00,0xC3,0x50,0x01}; put(0x100,hdr,4);
    memcpy(romb+0x134,"TESTROM",7); romb[0x147]=0x03; romb[0x148]=0; romb[0x149]=2; /* MBC1+RAM+BATT */
    const uint8_t prog[]={
        0xF3,0x31,0xFE,0xFF,
        0xF0,0x44,0xFE,0x90,0x20,0xFA,
        0xAF,0xE0,0x40,
        0x21,0x00,0x80,0x11,0x00,0x02,0x0E,0x40,
        0x1A,0x22,0x13,0x0D,0x20,0xFA,
        0x21,0x00,0x98,0x01,0x00,0x04,
        0x7D,0xE6,0x03,0x22,0x0B,0x78,0xB1,0x20,0xF7,
        0x21,0x00,0xFE,0x3E,0x50,0x22,0x3E,0x54,0x22,0x3E,0x03,0x22,0xAF,0x22,
        0x3E,0xE4,0xE0,0x47,0xE0,0x48,
        0x3E,0x93,0xE0,0x40,
        0x3E,0x0A,0xEA,0x00,0x00,      /* enable SRAM */
        0x3E,0x42,0xEA,0x00,0xA0,      /* write 0x42 to A000 */
        0x3E,0x4F,0xE0,0x01,0x3E,0x81,0xE0,0x02,
        0x3E,0x4B,0xE0,0x01,0x3E,0x81,0xE0,0x02, /* "OK" (2nd write while busy is fine for test) */
        0x18,0xFE};
    put(0x150,prog,sizeof prog);
    uint8_t tiles[64]={0};
    for(int r=0;r<8;r++){ tiles[16+r*2]=0xFF; tiles[16+r*2+1]=0x00; }
    for(int r=0;r<8;r++){ uint8_t v=(r&1)?0x55:0xAA; tiles[32+r*2]=v; tiles[32+r*2+1]=v; }
    for(int r=0;r<8;r++){ uint8_t v=(r==0||r==7)?0xFF:0x81; tiles[48+r*2]=v; tiles[48+r*2+1]=v; }
    put(0x200,tiles,64);
    if(!emu_load_rom(romb,sizeof romb)){ puts("load fail"); return 1; }
    for(int i=0;i<30;i++) emu_run_frame();
    printf("pc=%04X serial='%s' sram=%u A000=%02X\n", emu_debug_pc(), emu_serial_log(), emu_sram_size(), g.ram[0]);
    writePPM("synthetic.ppm");
    /* state round trip */
    static uint8_t st[1<<20]; uint32_t ss=emu_state_size();
    emu_state_save(st,sizeof st);
    uint64_t c0=g.cycles; for(int i=0;i<10;i++) emu_run_frame();
    static uint8_t fbA[160*144*4]; memcpy(fbA,emu_framebuffer(),sizeof fbA); uint16_t pcA=g.pc; uint64_t cA=g.cycles;
    printf("state size=%u load=%d\n", ss, emu_state_load(st,ss));
    for(int i=0;i<10;i++) emu_run_frame();
    printf("roundtrip cycles %s, pc %s, fb %s (c0=%llu)\n", g.cycles==cA?"OK":"NG", g.pc==pcA?"OK":"NG",
        memcmp(fbA,emu_framebuffer(),sizeof fbA)==0?"OK":"NG",(unsigned long long)c0);
    /* CGB synthetic ROM: RGB555 palettes, VRAM bank 1 attributes, GDMA, speed switch */
    {
        memset(romb,0,sizeof romb); put(0x100,hdr,4);
        memcpy(romb+0x134,"CGBTEST",7); romb[0x143]=0x80; romb[0x147]=0;
        const uint8_t cp[]={
            0xF3,0x31,0xFE,0xFF, 0xF0,0x44,0xFE,0x90,0x20,0xFA, 0xAF,0xE0,0x40,
            0x3E,0x80,0xE0,0x68, 0x21,0x00,0x03, 0x0E,0x10, 0x2A,0xE0,0x69,0x0D,0x20,0xFA,
            0x3E,0x02,0xE0,0x51,0xAF,0xE0,0x52,0xAF,0xE0,0x53,0xAF,0xE0,0x54,0x3E,0x03,0xE0,0x55,
            0x21,0x00,0x98,0x01,0x00,0x04, 0x7D,0xE6,0x03,0x22,0x0B,0x78,0xB1,0x20,0xF7,
            0x3E,0x01,0xE0,0x4F, 0x21,0x00,0x98,0x01,0x00,0x04,
            0x7D,0x07,0x07,0x07,0xE6,0x01,0x22,0x0B,0x78,0xB1,0x20,0xF4,
            0xAF,0xE0,0x4F,
            0x3E,0x01,0xE0,0x4D,0x10,0x00,
            0x3E,0x91,0xE0,0x40,
            0xF0,0x4D,0xE0,0x01,0x3E,0x81,0xE0,0x02,
            0x18,0xFE};
        put(0x150,cp,sizeof cp); put(0x200,tiles,64);
        const uint16_t pals[8]={0x7FFF,0x001F,0x03E0,0x7C00, 0x0000,0x03FF,0x7C1F,0x7FE0};
        for(int i=0;i<8;i++){ romb[0x300+i*2]=pals[i]&0xFF; romb[0x300+i*2+1]=pals[i]>>8; }
        emu_load_rom(romb,sizeof romb);
        emu_set_option("color_correction",0);
        for(int i=0;i<30;i++) emu_run_frame();
        printf("CGB: color=%d dbl=%d KEY1 via serial=%02X pc=%04X\n", emu_is_color(), g.dbl, (unsigned char)emu_serial_log()[0], g.pc);
        writePPM("cgb.ppm");
        emu_set_option("color_correction",1); writePPM("cgb_cc.ppm");
    }
    /* Plain STOP LCD relaxation: gradual exponential decay toward
       white (VBlank) or white + selected row (visible line); SGB
       unchanged. Also pin the integer exp() against mathematics:
       exp(0)=1, exp(-1)=0.3679, exp(-4)=0.0183 (Q16 below). */
    {
        int vblank=stopScreenCheck(2,144,-1);
        int visible=stopScreenCheck(2,72,72);
        int sgb=stopScreenCheck(4,72,-2);
        uint32_t f0=stopLcdDecayQ16(0,STOP_LCD_TAU_OFF_DOTS);
        uint32_t f1=stopLcdDecayQ16(STOP_LCD_TAU_OFF_DOTS,STOP_LCD_TAU_OFF_DOTS);
        uint32_t f4=stopLcdDecayQ16(4*(uint64_t)STOP_LCD_TAU_OFF_DOTS,STOP_LCD_TAU_OFF_DOTS);
        int decay=(f0==65536)&&(f1>23900&&f1<24300)&&(f4>1000&&f4<1400);
        printf("STOP LCD relaxation DMG VBlank=%s visible=%s SGB=%s decay=%s (f1=%u f4=%u)\n",
               vblank?"OK":"NG",visible?"OK":"NG",sgb?"OK":"NG",
               decay?"OK":"NG",f1,f4);
        emu_set_option("hardware",0);
        if(!vblank||!visible||!sgb||!decay) return 1;
    }
    /* fuzz: random ROMs, random input */
    srand(1234); int bad=0;
    for(int t=0;t<200;t++){
        for(int i=0;i<0x8000;i++) romb[i]=rand();
        romb[0x147]=(uint8_t[]){0,1,3,5,6,0x10,0x13,0x19,0x1B}[t%9]; romb[0x149]=t%6; romb[0x148]=0; romb[0x143]=(t&1)?0x80:0;
        emu_load_rom(romb,sizeof romb);
        for(int fr=0;fr<20;fr++){ emu_set_input(rand()&0xFF); emu_run_frame(); }
        int16_t ab[4096]; int n=emu_audio_read(ab,2048); (void)n;
        if(g.ly>153||g.mode>3||g.dot>=456+8||g.dmaIdx>160) { bad++; printf("bad state t=%d ly=%d mode=%d dot=%d\n",t,g.ly,g.mode,g.dot); }
    }
    printf("fuzz done bad=%d\n",bad);
    /* speed */
    for(int i=0;i<0x8000;i++) romb[i]=0; put(0x100,hdr,4); put(0x150,prog,sizeof prog); put(0x200,tiles,64); romb[0x147]=0;
    emu_load_rom(romb,sizeof romb);
    #include <time.h>
    clock_t t0=clock(); for(int i=0;i<600;i++) emu_run_frame(); double sec=(double)(clock()-t0)/CLOCKS_PER_SEC;
    printf("600 frames in %.2fs (%.0f fps)\n",sec,600/sec);
    return 0;
}
