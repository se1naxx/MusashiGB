/* mean_test.c — broken cartridges, saves and states against the core.
 *
 * Every round makes a ROM with a random header and random code that pokes
 * at the hardware, runs it, and does what a host does in between, with
 * broken data. Nothing may read or write outside its memory, and nothing
 * may hang.
 *
 * Build:  cc -O1 -g -fsanitize=address,undefined -fno-sanitize-recover=all -o mean_test mean_test.c -lm
 * Run:    ./mean_test [rounds] [seed] [what]   what: bit 0 = broken states too
 */
#include <stdio.h>
#include <stddef.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <signal.h>
#include <unistd.h>
#include "../core/gb.c"

static uint32_t rs;
static uint32_t rnd(void) { rs ^= rs << 13; rs ^= rs >> 17; rs ^= rs << 5; return rs; }
static int one(int n) { return rnd() % (uint32_t)n == 0; }

static uint8_t cart[0x200000];
static uint32_t now_;
static const char *doing = "";
static int breaks, damaged; /* is there damage in state[], in the running machine */
static void late(int sig) {
    (void)sig;
    fprintf(stderr, "HANG: seed %u, %s\n", now_, doing);
    _exit(3);
}

/* Code that does something: stores to every kind of address. */
static uint32_t makeCart(void) {
    static const uint32_t sizes[] = {0x150, 0x151, 0x7FFF, 0x8000, 0x8001, 0x10000, 0x18000, 0x40000, 0x80000, 0x100000, 0x200000};
    static const uint8_t types[] = {0, 1, 2, 3, 5, 6, 8, 9, 0x0B, 0x0C, 0x0D, 0x0F, 0x10, 0x11, 0x12, 0x13, 0x19, 0x1A, 0x1B, 0x1C, 0x1D, 0x1E, 0x20, 0x22, 0xFC, 0xFD, 0xFE, 0xFF};
    uint32_t n = sizes[rnd() % 11];
    for (uint32_t i = 0; i < n;) {
        uint16_t a;
        switch (rnd() % 6) {
        case 0: a = (uint16_t)(0xFF00 + rnd() % 0x80); break;
        case 1: a = (uint16_t)(0xA000 + rnd() % 0x2000); break;
        case 2: a = (uint16_t)rnd(); break;
        case 3: a = (uint16_t)(0x8000 + rnd() % 0x2000); break;
        default: a = (uint16_t)(rnd() % 0x8000); break;
        }
        uint8_t op[8]; int k = 0;
        switch (rnd() % 8) {
        case 0: op[k++] = (uint8_t)rnd(); break;
        case 1: op[k++] = 0xFA; op[k++] = (uint8_t)a; op[k++] = (uint8_t)(a >> 8); break;
        case 2: op[k++] = 0x3C; break;
        case 3: op[k++] = 0xCB; op[k++] = (uint8_t)rnd(); break;
        default: op[k++] = 0x3E; op[k++] = (uint8_t)rnd(); op[k++] = 0xEA; op[k++] = (uint8_t)a; op[k++] = (uint8_t)(a >> 8); break;
        }
        for (int j = 0; j < k && i < n; j++) cart[i++] = op[j];
    }
    cart[0x100] = 0; cart[0x101] = 0xC3; cart[0x102] = 0x50; cart[0x103] = 1;
    cart[0x143] = (uint8_t[]){0, 0x80, 0xC0, 0xFF}[rnd() & 3];
    cart[0x146] = one(2) ? 3 : 0; cart[0x14B] = 0x33;
    cart[0x147] = one(8) ? (uint8_t)rnd() : types[rnd() % sizeof types];
    cart[0x148] = one(4) ? (uint8_t)rnd() : (uint8_t)(rnd() % 9);
    cart[0x149] = one(4) ? (uint8_t)rnd() : (uint8_t)(rnd() % 6);
    return n;
}

static uint8_t junk[0x40000];
static uint8_t state[sizeof(GB) + SGB_STATE_TRAILER]; /* what emu_state_size says */

static void hostDoes(int what) {
    uint32_t n;
    switch (rnd() % 20) {
    case 0:
        doing = "sram load";
        n = one(3) ? emu_sram_size() : rnd() % sizeof junk;
        for (uint32_t i = 0; i < n && i < sizeof junk; i++) junk[i] = (uint8_t)rnd();
        if (n > sizeof junk) n = sizeof junk;
        emu_sram_load(junk, n);
        break;
    case 1: doing = "sram save"; emu_sram_save(junk, one(2) ? sizeof junk : rnd() % 0x9000); break;
    case 2: doing = "state save"; if (emu_state_save(state, sizeof state)) breaks = damaged; break;
    case 3:
        doing = "state load";
        if ((what & 1) && one(2)) { /* the body is broken, the head is right */
            if (!emu_state_save(state, sizeof state)) break;
            breaks = 1;
            static const size_t zone[3][2] = { /* the numbers, not the big memories between them */
                {16, offsetof(GB, vram)}, {offsetof(GB, cgb), offsetof(GB, ram)}, {offsetof(GB, power), sizeof(GB)}};
            const size_t *z = zone[rnd() % 3];
            for (int k = (int)(1 + rnd() % 12); k--;) state[z[0] + rnd() % (z[1] - z[0])] = (uint8_t)rnd();
            if (one(3)) for (int k = (int)(1 + rnd() % 64); k--;) state[sizeof(GB) + rnd() % SGB_STATE_TRAILER] = (uint8_t)rnd(); /* the SGB part too */
        }
        if (emu_state_load(state, one(6) ? rnd() % sizeof state : sizeof state) && breaks) damaged = 1;
        break;
    case 4: doing = "state load, junk"; for (int i = 0; i < 64; i++) junk[i] = (uint8_t)rnd(); emu_state_load(junk, rnd() % sizeof junk); break;
    case 5: doing = "set time"; emu_set_time((int64_t)((uint64_t)rnd() << (rnd() % 33)) * (one(3) ? -1 : 1)); break;
    case 6: doing = "reset"; if (one(4)) emu_reset(); break;
    case 7: doing = "framebuffer"; (void)emu_framebuffer(); break;
    case 8: { doing = "audio"; static int16_t au[4096]; emu_set_audio_rate((int)(rnd() % 200000) - 1000); emu_audio_read(au, (int)(rnd() % 2049)); break; }
    case 9: doing = "ir"; emu_ir_run((int)(rnd() % 5000), (int)(rnd() & 1), 0); emu_cgb_ir_run((int)(rnd() % 5000), (int)(rnd() % 3) - 1, 0); break;
    case 10: doing = "slice"; emu_link_enable((int)(rnd() & 1)); emu_run_slice((int)(rnd() % 3000)); emu_link_set_in((int)rnd()); emu_link_receive((int)rnd()); break;
    case 11: doing = "debug"; (void)emu_debug_read((uint16_t)rnd()); (void)emu_debug_read_raw((uint16_t)rnd()); (void)emu_debug_apu((int)(rnd() % 8) - 2); break;
    case 12: doing = "option"; emu_set_option("hardware", (int)(rnd() % 9) - 1); break;
    case 13: doing = "tilt"; emu_cart_input((int)(rnd() % 4), (int)rnd(), (int)rnd()); break;
    case 14: { doing = "map"; for (int i = 0; i < 256; i++) junk[i] = (uint8_t)rnd(); emu_cart_set_map(junk, rnd() % 256); break; }
    default: doing = "frame"; emu_set_input(rnd()); emu_run_frame(); break;
    }
}

int main(int argc, char **argv) {
    int rounds = argc > 1 ? atoi(argv[1]) : 200, what = argc > 3 ? atoi(argv[3]) : 1;
    uint32_t seed = argc > 2 ? (uint32_t)strtoul(argv[2], 0, 0) : 1;
    long loaded = 0;
    signal(SIGALRM, late);
    /* A state of an extension cartridge, larger than the core's own save
       memory, and no extension attached (found by Muse). */
    rs = 1;
    emu_load_rom(cart, makeCart());
    if (!emu_state_save(state, sizeof state)) { fprintf(stderr, "state not saved\n"); return 9; } /* or nothing below is tested */
    int mbc = MBC_EXT, big = 0x40000;
    memcpy(state + offsetof(GB, mbc), &mbc, sizeof mbc);
    memcpy(state + offsetof(GB, ramSize), &big, sizeof big);
    if (emu_state_load(state, sizeof state)) { fprintf(stderr, "extension state taken without its extension\n"); return 5; }
    /* The same size with an extension that is taken away again. */
    g.mbc = MBC_EXT; g.ramSize = big; g.battery = 1;
    emu_cart_attach(0);
    if (emu_sram_size() > sizeof g.ram) { fprintf(stderr, "save larger than the save memory\n"); return 6; }
    emu_sram_save(junk, sizeof junk);
    /* No ROM banks: the next bank switch would divide by zero (Muse). */
    emu_load_rom(cart, makeCart());
    for (int n = 0; n < 2; n++) {
        emu_state_save(state, sizeof state);
        memcpy(state + offsetof(GB, romBanks), &n, sizeof n);
        if (emu_state_load(state, sizeof state)) { fprintf(stderr, "state with %d ROM banks taken\n", n); return 7; }
    }
    /* Many frames ended early by a debugger stop: healthy, and the load
       must not run them all at once. */
    emu_state_save(state, sizeof state);
    uint64_t far = g.cycles + 1000ull * 70224;
    memcpy(state + offsetof(GB, frameTarget), &far, sizeof far);
    if (!emu_state_load(state, sizeof state)) { fprintf(stderr, "state after debugger stops refused\n"); return 8; }
    uint64_t was = g.cycles;
    emu_run_frame();
    if (g.cycles - was > 5 * 70224) { fprintf(stderr, "a frame that runs too long\n"); return 9; }
    for (int i = 0; i < rounds; i++) {
        now_ = seed + (uint32_t)i;
        if (getenv("MEAN_VERBOSE")) fprintf(stderr, "seed %u\n", now_);
        rs = now_ * 2654435761u | 1;
        alarm(20);
        emu_set_option("boot_anim", one(10));
        emu_set_option("hardware", one(2) ? 0 : (int)(rnd() % 7));
        emu_set_option("force_dmg", one(5));
        emu_set_time(1700000000 + rnd() % 100000);
        doing = "load";
        if (!emu_load_rom(cart, makeCart())) continue;
        loaded++;
        damaged = 0;
        for (int k = (int)(5 + rnd() % 60); k--;) {
            hostDoes(what);
            /* anywhere in a frame, a machine that took no damage passes */
            for (int j = 0; j < 8 && !damaged; j++) {
                if (!stateSane(&g)) { fprintf(stderr, "HEALTHY STATE REFUSED: seed %u, %s\n", now_, doing); _exit(4); }
                emu_run_slice((int)(1 + rnd() % 900));
            }
        }
        (void)emu_framebuffer();
    }
    printf("mean_test: %d rounds, %ld cartridges, all standing\n", rounds, loaded);
    return 0;
}
