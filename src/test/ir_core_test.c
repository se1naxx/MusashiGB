/* ir_core_test.c — cartridge IR port (HuC1/HuC3): emu_ir_in shows the
 * partner's light to the game's IR reads, emu_ir_out reports the
 * cartridge LED, emu_ir_run advances until the LED changes.
 *
 * Synthetic ROMs only, no external files. Build and run in src/test:
 *   cc -O2 -o ir_core_test ir_core_test.c -lm && ./ir_core_test
 *
 * The CGB console port ($FF56, emu_set_ir) is a different port and
 * must not be affected by emu_ir_in; that is checked too, as is its
 * raw-light trio (emu_cgb_ir_in / _out / _run).
 */
#include <stdio.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"

static uint8_t romimg[0x100000];
static uint8_t state[1 << 22];
static int fails, checks;
#define CHECK(c, ...) do { checks++; if (!(c)) { fails++; printf("FAIL line %d: ", __LINE__); printf(__VA_ARGS__); printf("\n"); } } while (0)

/* ROM whose program selects IR mode, waits a little, lights the LED
 * and then loops forever with it on. Both HuC1 and HuC3 select IR
 * with $0E written to $0000 and drive the LED by writing $A000. */
static void load_ir_rom(uint8_t cart_type) {
    static const uint8_t prog[] = {
        0x3E, 0x0E,             /* ld a,$0E */
        0xEA, 0x00, 0x00,       /* ld [$0000],a  ; IR mode */
        0x06, 0x20,             /* ld b,32 */
        0x05,                   /* dec b */
        0x20, 0xFD,             /* jr nz,-3 */
        0x3E, 0x01,             /* ld a,1 */
        0xEA, 0x00, 0xA0,       /* ld [$A000],a  ; LED on */
        0x18, 0xFE              /* jr -2 */
    };
    memset(romimg, 0, sizeof romimg);
    romimg[0x100] = 0x00; romimg[0x101] = 0xC3; romimg[0x102] = 0x50; romimg[0x103] = 0x01;
    memcpy(romimg + 0x150, prog, sizeof prog);
    romimg[0x147] = cart_type; romimg[0x148] = 5; romimg[0x149] = 3;
    emu_set_option("boot_anim", 0);
    CHECK(emu_load_rom(romimg, sizeof romimg), "load type %02X", cart_type);
}

int main(void) {
    /* ---- HuC1: reads follow emu_ir_in, writes drive emu_ir_out ---- */
    load_ir_rom(0xFF);
    busWrite(0x0000, 0x00); busWrite(0x4000, 2); busWrite(0xA000, 0x12); /* RAM marker */
    busWrite(0x0000, 0x0E);                                              /* IR mode */
    CHECK(busRead(0xA000) == 0xC0, "HuC1 default read %02X (want C0)", busRead(0xA000));
    emu_ir_in(1);
    CHECK(busRead(0xA000) == 0xC1, "HuC1 light read %02X (want C1)", busRead(0xA000));
    emu_ir_in(0);
    CHECK(busRead(0xA000) == 0xC0, "HuC1 dark read %02X (want C0)", busRead(0xA000));
    CHECK(emu_ir_out() == 0, "HuC1 LED starts off");
    busWrite(0xA000, 0x01);
    CHECK(emu_ir_out() == 1, "HuC1 LED on after write");
    busWrite(0xA000, 0x00);
    CHECK(emu_ir_out() == 0, "HuC1 LED off after write");
    busWrite(0x0000, 0x00);
    CHECK(busRead(0xA000) == 0x12, "HuC1 IR write leaked into RAM: %02X", busRead(0xA000));

    /* emu_ir_reads counts game IR reads, not debugger reads or RAM */
    busWrite(0x0000, 0x0E);
    uint32_t reads0 = emu_ir_reads();
    (void)busRead(0xA000); (void)busRead(0xA001);
    CHECK(emu_ir_reads() == reads0 + 2, "HuC1 IR reads %u (want %u)", emu_ir_reads(), reads0 + 2);
    (void)emu_debug_read(0xA000);
    CHECK(emu_ir_reads() == reads0 + 2, "debugger read counted: %u", emu_ir_reads());
    busWrite(0x0000, 0x00); (void)busRead(0xA000);
    CHECK(emu_ir_reads() == reads0 + 2, "RAM read counted: %u", emu_ir_reads());

    /* reset returns incoming light and LED to off */
    busWrite(0x0000, 0x0E); busWrite(0xA000, 0x01); emu_ir_in(1);
    emu_reset();
    busWrite(0x0000, 0x0E);
    CHECK(busRead(0xA000) == 0xC0 && emu_ir_out() == 0,
          "HuC1 after reset read %02X out %d (want C0/0)", busRead(0xA000), emu_ir_out());

    /* ---- HuC3: same, through mode $E ---- */
    load_ir_rom(0xFE);
    busWrite(0x0000, 0x0A); busWrite(0x4000, 2); busWrite(0xA000, 0x32); /* RAM marker */
    busWrite(0x0000, 0x0E);                                              /* IR mode */
    CHECK(busRead(0xA000) == 0x80, "HuC3 default read %02X (want 80)", busRead(0xA000));
    emu_ir_in(1);
    CHECK(busRead(0xA000) == 0x81, "HuC3 light read %02X (want 81)", busRead(0xA000));
    CHECK(emu_ir_out() == 0, "HuC3 LED starts off");
    busWrite(0xA000, 0x01);
    CHECK(emu_ir_out() == 1, "HuC3 LED on after write");
    busWrite(0x0000, 0x0A);
    CHECK(busRead(0xA000) == 0x32, "HuC3 IR write leaked into RAM: %02X", busRead(0xA000));

    /* state: size unchanged, LED survives, incoming light does not */
    CHECK(emu_state_size() == 274904, "state size %u (want 274904)", emu_state_size());
    busWrite(0x0000, 0x0E); emu_ir_in(1);
    uint32_t n = emu_state_size();
    CHECK(n <= sizeof state && emu_state_save(state, n), "state save");
    emu_ir_in(1);
    CHECK(emu_state_load(state, n), "state load");
    CHECK(busRead(0xA000) == 0x80, "HuC3 read after state load %02X (want 80, light cleared)", busRead(0xA000));
    CHECK(emu_ir_out() == 1, "HuC3 LED survives state load");
    CHECK(emu_ir_reads() == 1, "IR reads after state load %u (want 1, the read above)", emu_ir_reads());
    emu_reset();
    busWrite(0x0000, 0x0E);
    CHECK(busRead(0xA000) == 0x80 && emu_ir_out() == 0,
          "HuC3 after reset read %02X out %d (want 80/0)", busRead(0xA000), emu_ir_out());

    /* ---- emu_ir_run stops when the LED changes ---- */
    const uint8_t types[2] = {0xFF, 0xFE};
    for (int i = 0; i < 2; i++) {
        load_ir_rom(types[i]);
        int out = -1;
        int ran = emu_ir_run(100000, 0, &out);
        CHECK(out == 1 && emu_ir_out() == 1, "type %02X run out %d (want 1)", types[i], out);
        CHECK(ran > 100 && ran < 2000, "type %02X run stopped at %d T (want the LED edge, not the cap)", types[i], ran);
        /* LED steady on: the cap is what ends the run, overshoot is
           less than one instruction of the jr loop */
        ran = emu_ir_run(1000, 1, &out);
        CHECK(out == 1 && ran >= 1000 && ran < 1100, "type %02X capped run %d T out %d", types[i], ran, out);
        /* max <= 0 runs nothing but applies the light */
        uint64_t before = g.cycles;
        ran = emu_ir_run(0, 0, &out);
        CHECK(ran == 0 && g.cycles == before && out == 1, "type %02X zero run", types[i]);
        CHECK(busRead(0xA000) == (types[i] == 0xFF ? 0xC0 : 0x80),
              "type %02X zero run applied light_in", types[i]);
    }

    /* ---- other cartridges have no LED to report ---- */
    memset(romimg, 0, sizeof romimg);
    romimg[0x147] = 0x00;
    emu_set_option("boot_anim", 0);
    CHECK(emu_load_rom(romimg, 0x8000), "load ROM-only");
    emu_ir_in(1);
    CHECK(emu_ir_out() == 0, "ROM-only LED out %d (want 0)", emu_ir_out());

    /* ---- CGB console port is separate from emu_ir_in ---- */
    memset(romimg, 0, sizeof romimg);
    romimg[0x143] = 0x80; romimg[0x147] = 0x00;
    emu_set_option("boot_anim", 0);
    CHECK(emu_load_rom(romimg, 0x8000), "load CGB");
    busWrite(0xFF56, 0xC0); /* RP enabled */
    emu_ir_in(1);           /* cartridge light must not reach $FF56 */
    CHECK((busRead(0xFF56) & 0x02) != 0, "$FF56 saw cartridge light");
    emu_set_ir(1);          /* console remote: light present at cycle 0 */
    g.cycles = 0;
    CHECK((busRead(0xFF56) & 0x02) == 0, "$FF56 missed console light");
    emu_ir_in(0);
    CHECK((busRead(0xFF56) & 0x02) == 0, "$FF56 changed with cartridge light");
    CHECK(emu_ir_reads() == 0, "$FF56 reads counted: %u", emu_ir_reads());

    /* ---- CGB console raw light (emu_cgb_ir_*) ---- */
    /* raw wins over the blink: in the blink's off phase, raw 1 is seen */
    emu_set_ir(1); g.cycles = 50; /* 50 % 110 = 50, past the 33 on-phase */
    CHECK((busRead(0xFF56) & 0x02) != 0, "$FF56 blink off-phase read as light");
    emu_cgb_ir_in(1);
    CHECK((busRead(0xFF56) & 0x02) == 0, "$FF56 missed raw light in blink off-phase");
    /* raw dark wins over the blink's on phase */
    g.cycles = 0;
    emu_cgb_ir_in(0);
    CHECK((busRead(0xFF56) & 0x02) != 0, "$FF56 saw blink through raw dark");
    /* releasing the raw light returns to the blink */
    emu_cgb_ir_in(-1);
    CHECK((busRead(0xFF56) & 0x02) == 0, "$FF56 blink did not return after release");
    emu_set_ir(0);
    /* the game sees raw light only while reads are enabled (bits 7-6 = 11) */
    emu_cgb_ir_in(1);
    const uint8_t gates[3] = {0x00, 0x40, 0x80};
    for (int i = 0; i < 3; i++) {
        busWrite(0xFF56, gates[i]);
        CHECK((busRead(0xFF56) & 0x02) != 0,
              "$FF56 raw light visible with bits 7-6 = %02X", gates[i]);
    }
    busWrite(0xFF56, 0xC0);
    CHECK((busRead(0xFF56) & 0x02) == 0, "$FF56 raw light hidden with reads enabled");
    /* light_out is bit 0 as written */
    CHECK(emu_cgb_ir_out() == 0, "CGB LED out with bit 0 clear: %d", emu_cgb_ir_out());
    busWrite(0xFF56, 0xC1);
    CHECK(emu_cgb_ir_out() == 1, "CGB LED out with bit 0 set: %d", emu_cgb_ir_out());
    /* state: size unchanged, bit 0 survives, raw light does not */
    CHECK(emu_state_size() == 274904, "state size %u (want 274904)", emu_state_size());
    n = emu_state_size();
    CHECK(n <= sizeof state && emu_state_save(state, n), "CGB state save");
    emu_cgb_ir_in(1);
    CHECK(emu_state_load(state, n), "CGB state load");
    CHECK(emu_cgb_ir_out() == 1, "CGB bit 0 lost on state load");
    CHECK((busRead(0xFF56) & 0x02) != 0, "$FF56 raw light survived state load");
    /* reset releases the raw light too */
    emu_cgb_ir_in(1);
    emu_reset();
    busWrite(0xFF56, 0xC0);
    CHECK((busRead(0xFF56) & 0x02) != 0, "$FF56 raw light survived reset");
    CHECK(emu_cgb_ir_out() == 0, "CGB LED out after reset: %d", emu_cgb_ir_out());

    /* emu_cgb_ir_run stops when bit 0 changes */
    {
        static const uint8_t prog[] = {
            0x3E, 0xC0,             /* ld a,$C0 */
            0xE0, 0x56,             /* ldh [$FF56],a ; reads on, LED off */
            0x06, 0x20,             /* ld b,32 */
            0x05,                   /* dec b */
            0x20, 0xFD,             /* jr nz,-3 */
            0x3E, 0xC1,             /* ld a,$C1 */
            0xE0, 0x56,             /* ldh [$FF56],a ; LED on */
            0x18, 0xFE              /* jr -2 */
        };
        memset(romimg, 0, sizeof romimg);
        romimg[0x100] = 0x00; romimg[0x101] = 0xC3; romimg[0x102] = 0x50; romimg[0x103] = 0x01;
        memcpy(romimg + 0x150, prog, sizeof prog);
        romimg[0x143] = 0x80; romimg[0x147] = 0x00;
        emu_set_option("boot_anim", 0);
        CHECK(emu_load_rom(romimg, 0x8000), "load CGB run ROM");
        int out = -1;
        int ran = emu_cgb_ir_run(100000, 0, &out);
        CHECK(out == 1 && emu_cgb_ir_out() == 1, "CGB run out %d (want 1)", out);
        CHECK(ran > 100 && ran < 2000, "CGB run stopped at %d T (want the bit-0 edge, not the cap)", ran);
        ran = emu_cgb_ir_run(1000, 1, &out);
        CHECK(out == 1 && ran >= 1000 && ran < 1100, "CGB capped run %d T out %d", ran, out);
        CHECK((busRead(0xFF56) & 0x02) == 0, "CGB run light_in not showing");
        /* max <= 0 runs nothing but applies light_in; negative releases */
        uint64_t before = g.cycles;
        ran = emu_cgb_ir_run(0, -1, &out);
        CHECK(ran == 0 && g.cycles == before && out == 1, "CGB zero run");
        emu_set_ir(0);
        CHECK((busRead(0xFF56) & 0x02) != 0, "CGB zero run did not release raw light");
    }

    /* DMG mode: no console port, light never arrives, out stays 0 */
    memset(romimg, 0, sizeof romimg);
    romimg[0x147] = 0x00;
    emu_set_option("boot_anim", 0);
    CHECK(emu_load_rom(romimg, 0x8000), "load DMG");
    busWrite(0xFF56, 0xC1);
    emu_cgb_ir_in(1);
    CHECK(busRead(0xFF56) == 0xFF, "DMG $FF56 read %02X (want FF)", busRead(0xFF56));
    CHECK(emu_cgb_ir_out() == 0, "DMG CGB LED out %d (want 0)", emu_cgb_ir_out());
    emu_cgb_ir_in(-1);

    printf("IR core: %d/%d checks passed\n", checks - fails, checks);
    return fails != 0;
}
