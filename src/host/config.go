package main

import (
	"bufio"
	"os"
	"sort"
	"strconv"
	"strings"
)

type Config struct {
	Scale              int
	Filter             int    // built-in filter index (0..FilterCount-1)
	FilterPlugin       string // plugin filter selection ("<dll-base>:<variant>", e.g. "filter_lcd:0"); "" = built-in
	Palette            int
	SGBBorder          int // SGB frame source (fix25, 0.8.7.2): 0 = game's border (default, real hardware), 1 = original MusashiGB border
	Ghost              int // 0 off, 1 two-frame blend, 2 LCD-like
	Slot               int
	Volume             int // 0..100
	ColorCorrection    bool
	PopReduction       bool
	ForceDMG           bool
	RomSidebar         bool // ROM list sidebar docked on the left of the main window (0.8.7 fix14); default shown
	Hardware           int  // emulated hardware model: 0 auto, 1 DMG0, 2 DMG, 3 MGB, 4 SGB, 5 SGB2, 6 CGB (Core Phase 7)
	BootAnim           bool
	LinkAudio          int    // 0 active console, 1 always 1P, 2 mix
	Lang               int    // -1 auto, 0 Japanese, 1 English
	Pad1, Pad2         string // controller device identity for 1P / 2P (see padid.go; "" = none, keyboard only)
	Pad1Name           string // remembered display name for 1P's device (shown when it is disconnected)
	Pad2Name           string // remembered display name for 2P's device
	Pad3, Pad4         string // the same for 3P / 4P (SGB multiplayer, seats.go)
	Pad3Name, Pad4Name string
	SGBSwapAB          bool // SGB menu: A and B change places
	SGBPlayers         int  // SGB multiplayer: seatsAuto, seatsOff, seats2
	// PadMaps holds the per-device button mapping (0.8.7
	// DirectInput, fix37 XInput/DS4): device identity -> the source
	// for each of the 8 Game Boy functions (bit order Right, Left,
	// Up, Down, A, B, Select, Start; see padmap.go for the source
	// encoding). A device with no entry keeps its legacy fixed
	// mapping (readPad / ps4Bits); the dialog shows the per-kind
	// default as the base for editing. Saved as one
	// padmap=<id>,<8 ints> line per device.
	PadMaps map[string][8]int
	// PadMapsX is the same for L, R, X, Y, the buttons a Super
	// Famicom controller has on top (SGB / SGB2 only). Saved as
	// padmapx=<id>,<4 ints>.
	PadMapsX map[string][4]int
	DumpPort string // remembered COM port for the ROM dumper (UI Phase 7)
	// DumpSystem is the target system for ROM dumps (gb, gbc, fc,
	// sfc, md, msx, ...), chosen in the dump menu's "機種" submenu.
	// Empty means "follow the loaded ROM" (gb, or gbc for a CGB
	// ROM). Only a system a loaded dumper plugin serves is used.
	DumpSystem   string
	Bios         bool       // use a user-supplied BIOS (boot ROM) from the bios folder if present
	Keys         [8]int     // VK codes for Right, Left, Up, Down, A, B, Select, Start
	AudioBuffers int        // queued ~16.7ms buffers (latency vs. robustness)
	Tilt         TiltConfig // DS4 tilt calibration for cartridge extensions (cart API v1, 0.8.1)
	Recent       []string
	// Pre-v0.7.0 config, read once for migration (see padselect.go).
	// legacyPad1/2 hold the old XInput index (0-3, -1 = none) when the
	// config file still has integer pad1=/pad2= values; legacyPS4 is
	// the old ps4= toggle. padKeysSeen is true when the file has any
	// pad1=/pad2= key at all (a fresh install has none, and 1P is
	// auto-assigned the first connected device instead).
	legacyPad1, legacyPad2 int
	legacyPadSet           bool
	legacyPS4              bool
	legacyPS4Set           bool
	padKeysSeen            bool
}

func defaultConfig() Config {
	return Config{Scale: 4, Filter: FilterNearest, Palette: 0, Slot: 1, Volume: 50, ColorCorrection: true, PopReduction: true, AudioBuffers: 4, BootAnim: true, Bios: true, Lang: -1, RomSidebar: true, legacyPad1: -1, legacyPad2: -1,
		Tilt: defaultTiltConfig(), PadMaps: make(map[string][8]int), PadMapsX: make(map[string][4]int),
		Keys: [8]int{0x27, 0x25, 0x26, 0x28, 'X', 'Z', 0x08, 0x0D}}
}

// Hardware model names for config.ini (hardware=auto/dmg0/dmg/mgb/sgb/sgb2/cgb).
var hwNames = []string{"auto", "dmg0", "dmg", "mgb", "sgb", "sgb2", "cgb"}

func parseHardware(v string) (int, bool) {
	for i, n := range hwNames {
		if v == n {
			return i, true
		}
	}
	n, err := strconv.Atoi(v)
	if err == nil && n >= 0 && n <= 6 {
		return n, true
	}
	return 0, false
}

// padSrcValid reports whether a padmap source value is in range:
// -1 (unassigned), 0-31 (DirectInput button), 100-103 (D-pad
// direction), 200-203 (left-stick direction), 300-315 (XInput
// wButtons bit), 320-327 (XInput sticks), 330-331 (XInput
// triggers), 400-413 (DS4 button). fix5: the loader used to reject
// 200-203 (it only allowed up to 103), so a mapping whose D-pad was
// reported as axes — e.g. リコ's Saturn-style pad, whose directions
// are 200-203 — was saved fine but dropped on the next load, and the
// user had to remap all 8 buttons every session. fix37 added the
// 300-331 and 400-413 ranges the same way.
func padSrcValid(x int) bool {
	return x == -1 || (x >= 0 && x < 32) || (x >= 100 && x <= 103) || (x >= 200 && x <= 203) ||
		(x >= 300 && x <= 315) || (x >= 320 && x <= 327) || x == 330 || x == 331 ||
		(x >= 400 && x <= 413)
}

func loadConfig(path string) Config {
	c := defaultConfig()
	f, err := os.Open(path)
	if err != nil {
		return c
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if k != "recent" { // allow trailing "# comment" on setting lines
			// Split on " # " (space-hash-space), not on a bare '#':
			// device identities contain '#' themselves
			// (dinput#<n>, xinput#<n>), and splitting on '#' cut
			// "dinput#0" down to "dinput", which parsePadID
			// rejects — so the assignment was lost on every load
			// (fix10, リコ's config 2026-12-08: pad1= empty).
			// saveConfig always writes comments as " # ...", and
			// a display name with a duplicate suffix ("Foo #2")
			// has no space after its '#', so it survives too.
			// An empty value written with its comment ("dumpport= # ...")
			// trims to "# ..." above, which the " # " split cannot cut,
			// so the comment text itself became the value and grew on
			// every save. A value starting with "# " is that comment
			// (possibly already duplicated); treat it as empty. Real
			// values never start with "# ": device identities carry
			// '#' inside (dinput#0), not at the front.
			if strings.HasPrefix(v, "# ") {
				v = ""
			} else {
				v = strings.TrimSpace(strings.SplitN(v, " # ", 2)[0])
			}
		}
		n, _ := strconv.Atoi(v)
		switch k {
		case "scale":
			if n >= 1 && n <= 8 {
				c.Scale = n
			}
		case "filter":
			// A plain number (0..4) is a built-in filter;
			// "plugin:<name>:<variant>" is a plugin filter
			// (0.8.6). Old numeric values keep working.
			if b, p, ok := filterParseConfig(v); ok {
				c.Filter = b
				c.FilterPlugin = p
			}
		case "palette":
			if n >= 0 && n < len(palettes) {
				c.Palette = n
			}
		case "sgbborder":
			// SGB frame source (fix25, 0.8.7.2): 0 = game's border,
			// 1 = original MusashiGB border. Out of range -> default 0.
			if n == 0 || n == 1 {
				c.SGBBorder = n
			}
		case "keys":
			parts := strings.Split(strings.TrimSpace(strings.SplitN(v, "#", 2)[0]), ",")
			if len(parts) == 8 {
				var k [8]int
				ok := true
				for i, p := range parts {
					x, err := strconv.ParseInt(strings.TrimSpace(p), 16, 32)
					if err != nil || x < 0 || x > 0xFF {
						ok = false
						break
					}
					k[i] = int(x)
				}
				if ok {
					c.Keys = k
				}
			}
		case "pad1", "pad2":
			c.padKeysSeen = true
			if n, ok := legacyPadValue(v); ok {
				// Old integer form (XInput index): keep for the
				// one-time migration in migratePadConfig.
				c.legacyPadSet = true
				if k == "pad1" {
					c.legacyPad1 = n
				} else {
					c.legacyPad2 = n
				}
			} else if _, _, ok := parsePadID(v); ok {
				if k == "pad1" {
					c.Pad1 = v
				} else {
					c.Pad2 = v
				}
			}
			// Anything else (including "") is ignored: "" means none.
		case "pad1name", "pad2name":
			if k == "pad1name" {
				c.Pad1Name = v
			} else {
				c.Pad2Name = v
			}
		case "padmap":
			// Per-device pad button mapping (0.8.7 DirectInput,
			// fix37 XInput/DS4): padmap=<device-id>,<8 source
			// ints>. The device id is the config identity
			// (xinput:<path>, xinput#<n>, ds4:<path>, ds4#<slot>,
			// dinput:<name>, dinput#<n>); the 8 values are the
			// sources for Right, Left, Up, Down, A, B, Select,
			// Start (-1 = unassigned, 0-31 = DirectInput button,
			// 100-103 = D-pad, 200-203 = left stick, 300-315 =
			// XInput button, 320-327 = XInput sticks, 330-331 =
			// XInput triggers, 400-413 = DS4 button). The last 8
			// fields are the mapping values; everything before them
			// is the device id (it may contain commas). Malformed
			// lines are ignored; a later line for the same device
			// replaces the earlier one.
			parts := strings.Split(v, ",")
			if len(parts) >= 9 {
				var m [8]int
				ok := true
				for i := 0; i < 8; i++ {
					x, err := strconv.Atoi(strings.TrimSpace(parts[len(parts)-8+i]))
					if err != nil || !padSrcValid(x) {
						ok = false
						break
					}
					m[i] = x
				}
				if ok {
					if c.PadMaps == nil {
						c.PadMaps = make(map[string][8]int)
					}
					id := strings.Join(parts[:len(parts)-8], ",")
					c.PadMaps[strings.TrimSpace(id)] = m
				}
			}
		case "padmapx":
			// Per-device L/R/X/Y mapping: same shape as
			// padmap= but 4 values for L, R, X, Y (same source
			// encoding; -1 = unassigned). The last 4 fields are
			// the mapping values; everything before them is the
			// device id (it may contain commas).
			parts := strings.Split(v, ",")
			if len(parts) >= 5 {
				var m [4]int
				ok := true
				for i := 0; i < 4; i++ {
					x, err := strconv.Atoi(strings.TrimSpace(parts[len(parts)-4+i]))
					if err != nil || !padSrcValid(x) {
						ok = false
						break
					}
					m[i] = x
				}
				if ok {
					if c.PadMapsX == nil {
						c.PadMapsX = make(map[string][4]int)
					}
					id := strings.Join(parts[:len(parts)-4], ",")
					c.PadMapsX[strings.TrimSpace(id)] = m
				}
			}
		case "pad3", "pad4":
			if _, _, ok := parsePadID(v); ok {
				id, _ := c.padSeat(int(k[3] - '0'))
				*id = v
			}
		case "pad3name", "pad4name":
			_, name := c.padSeat(int(k[3] - '0'))
			*name = v
		case "sgbswapab":
			c.SGBSwapAB = n == 1
		case "sgbplayers":
			for _, m := range seatsChoices {
				if n == m {
					c.SGBPlayers = n
				}
			}
		case "lang":
			if n == 0 || n == 1 {
				c.Lang = n
			}
		case "linkaudio":
			if n >= 0 && n <= 2 {
				c.LinkAudio = n
			}
		case "bootanim":
			c.BootAnim = n != 0
		case "romsidebar":
			c.RomSidebar = n != 0
		case "bios":
			c.Bios = n != 0
		case "ps4":
			// Pre-v0.7.0 toggle, read once for migration (migratePadConfig).
			c.legacyPS4 = n != 0
			c.legacyPS4Set = true
		case "dumpport":
			c.DumpPort = v
		case "dumpsystem":
			c.DumpSystem = strings.ToLower(strings.TrimSpace(v))
		case "forcedmg":
			c.ForceDMG = n != 0
		case "hardware":
			if h, ok := parseHardware(v); ok {
				c.Hardware = h
			}
		case "popreduction":
			c.PopReduction = n != 0
		case "audiobuffers":
			if n >= 2 && n <= 10 {
				c.AudioBuffers = n
			}
		case "colorcorrection":
			c.ColorCorrection = n != 0
		case "ghost":
			if n >= 0 && n <= 2 {
				c.Ghost = n
			}
		case "slot":
			if n >= 1 && n <= 9 {
				c.Slot = n
			}
		case "volume":
			if n >= 0 && n <= 100 {
				c.Volume = n
			}
		case "tilt_axis_x":
			if n >= 0 && n <= 2 {
				c.Tilt.AxisX = n
			}
		case "tilt_axis_y":
			if n >= 0 && n <= 2 {
				c.Tilt.AxisY = n
			}
		case "tilt_invert_x":
			c.Tilt.InvertX = n != 0
		case "tilt_invert_y":
			c.Tilt.InvertY = n != 0
		case "tilt_gain":
			if n >= 10 && n <= 500 {
				c.Tilt.Gain = n
			}
		case "tilt_deadzone":
			if n >= 0 && n <= 500 {
				c.Tilt.Deadzone = n
			}
		case "tilt_smoothing":
			if n >= 0 && n <= 100 {
				c.Tilt.Smoothing = n
			}
		case "tilt_xinput_pad":
			if n >= 0 && n <= 3 {
				c.Tilt.XInputPad = n
			}
		case "tilt_use_ds4":
			c.Tilt.UseDS4 = n != 0
		case "tilt_use_xinput":
			c.Tilt.UseXInput = n != 0
		case "recent":
			if v != "" && len(c.Recent) < 8 {
				c.Recent = append(c.Recent, v)
			}
		}
	}
	return c
}

// boolInt is 1 for true, 0 for false (config file / core options).
func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func saveConfig(path string, c Config) {
	var b strings.Builder
	b.WriteString("# MusashiGB settings\n")
	b.WriteString("scale=" + strconv.Itoa(c.Scale) + "\n")
	rs := boolInt(c.RomSidebar)
	b.WriteString("romsidebar=" + strconv.Itoa(rs) + " # ROM list sidebar on the left of the main window (1 = shown, 0 = hidden)\n")
	b.WriteString("filter=" + filterFormatConfig(c.Filter, c.FilterPlugin) + " # 0-4 = built-in filter, plugin:<name>:<variant> = plugin filter\n")
	b.WriteString("palette=" + strconv.Itoa(c.Palette) + "\n")
	b.WriteString("sgbborder=" + strconv.Itoa(c.SGBBorder) + " # SGB frame source (fix25, 0.8.7.2): 0 = game's border, 1 = original MusashiGB border\n")
	b.WriteString("ghost=" + strconv.Itoa(c.Ghost) + "\n")
	cc := boolInt(c.ColorCorrection)
	b.WriteString("colorcorrection=" + strconv.Itoa(cc) + "\n")
	pr := boolInt(c.PopReduction)
	fd := boolInt(c.ForceDMG)
	ba := boolInt(c.BootAnim)
	bi := boolInt(c.Bios)
	ks := make([]string, 8)
	for i, k := range c.Keys {
		ks[i] = strconv.FormatInt(int64(k), 16)
	}
	b.WriteString("keys=" + strings.Join(ks, ",") + " # right,left,up,down,A,B,select,start (VK hex)\n")
	b.WriteString("pad1=" + c.Pad1 + " # controller for 1P: device identity (xinput:<path>, xinput#<n>, ds4:<path>, dinput:<name>, dinput#<n>), empty = none\n")
	b.WriteString("pad1name=" + c.Pad1Name + " # remembered display name for 1P's controller\n")
	b.WriteString("pad2=" + c.Pad2 + " # controller for 2P: device identity, empty = none\n")
	b.WriteString("pad2name=" + c.Pad2Name + " # remembered display name for 2P's controller\n")
	b.WriteString("pad3=" + c.Pad3 + " # controller for 3P (SGB multiplayer), empty = none\n")
	b.WriteString("pad3name=" + c.Pad3Name + " # remembered display name for 3P's controller\n")
	b.WriteString("pad4=" + c.Pad4 + " # controller for 4P (SGB multiplayer), empty = none\n")
	b.WriteString("pad4name=" + c.Pad4Name + " # remembered display name for 4P's controller\n")
	b.WriteString("sgbswapab=" + strconv.Itoa(boolInt(c.SGBSwapAB)) + " # SGB menu: 1 = A and B change places\n")
	b.WriteString("sgbplayers=" + strconv.Itoa(c.SGBPlayers) + " # SGB multiplayer: 0 = as the game asks (up to 4P), 1 = 1P only, 2 = up to 2P\n")
	// Per-device pad button mappings (0.8.7 DirectInput, fix37
	// XInput/DS4), one line per device, sorted by identity for
	// stable output.
	if len(c.PadMaps) > 0 {
		ids := make([]string, 0, len(c.PadMaps))
		for id := range c.PadMaps {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			m := c.PadMaps[id]
			vs := make([]string, 8)
			for i, v := range m {
				vs[i] = strconv.Itoa(v)
			}
			b.WriteString("padmap=" + id + "," + strings.Join(vs, ",") + " # pad button mapping: right,left,up,down,A,B,select,start (-1 = unassigned, 0-31 = DirectInput button, 100-103 = D-pad, 200-203 = left stick, 300-331 = XInput, 400-413 = DS4 button)\n")
		}
	}
	// Per-device L/R/X/Y mappings, same sorted order.
	if len(c.PadMapsX) > 0 {
		ids := make([]string, 0, len(c.PadMapsX))
		for id := range c.PadMapsX {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			m := c.PadMapsX[id]
			vs := make([]string, 4)
			for i, v := range m {
				vs[i] = strconv.Itoa(v)
			}
			b.WriteString("padmapx=" + id + "," + strings.Join(vs, ",") + " # pad L/R/X/Y mapping: L,R,X,Y (-1 = unassigned, 0-31 = DirectInput button, 100-103 = D-pad, 200-203 = left stick, 300-331 = XInput, 400-413 = DS4 button)\n")
		}
	}
	b.WriteString("lang=" + strconv.Itoa(c.Lang) + " # 0 = Japanese, 1 = English\n")
	b.WriteString("linkaudio=" + strconv.Itoa(c.LinkAudio) + "\n")
	b.WriteString("bootanim=" + strconv.Itoa(ba) + "\n")
	b.WriteString("bios=" + strconv.Itoa(bi) + " # use a user-supplied BIOS from the bios folder if present (1 = yes, 0 = no)\n")
	b.WriteString("dumpport=" + c.DumpPort + " # remembered COM port for the ROM dumper\n")
	b.WriteString("dumpsystem=" + c.DumpSystem + " # target system for ROM dumps (gb, gbc, fc, sfc, md, msx; empty = follow the loaded ROM)\n")
	b.WriteString("forcedmg=" + strconv.Itoa(fd) + "\n")
	hw := 0
	if c.Hardware >= 0 && c.Hardware <= 6 {
		hw = c.Hardware
	}
	b.WriteString("hardware=" + hwNames[hw] + " # emulated hardware model: auto, dmg0, dmg, mgb, sgb, sgb2, cgb\n")
	b.WriteString("popreduction=" + strconv.Itoa(pr) + "\n")
	b.WriteString("audiobuffers=" + strconv.Itoa(c.AudioBuffers) + "\n")
	b.WriteString("slot=" + strconv.Itoa(c.Slot) + "\n")
	b.WriteString("volume=" + strconv.Itoa(c.Volume) + "\n")
	// Tilt calibration for cartridge extensions (cart API v1). The
	// "[tilt]" header is cosmetic: loadConfig skips lines without "=",
	// and the tilt_* keys parse in the flat namespace.
	ti := func(b bool) string { return strconv.Itoa(boolInt(b)) }
	b.WriteString("[tilt]\n")
	b.WriteString("tilt_axis_x=" + strconv.Itoa(c.Tilt.AxisX) + " # DS4 accel axis for left/right (0-2)\n")
	b.WriteString("tilt_axis_y=" + strconv.Itoa(c.Tilt.AxisY) + " # DS4 accel axis for front/back (0-2)\n")
	b.WriteString("tilt_invert_x=" + ti(c.Tilt.InvertX) + "\n")
	b.WriteString("tilt_invert_y=" + ti(c.Tilt.InvertY) + "\n")
	b.WriteString("tilt_gain=" + strconv.Itoa(c.Tilt.Gain) + " # percent (100 = as measured)\n")
	b.WriteString("tilt_deadzone=" + strconv.Itoa(c.Tilt.Deadzone) + " # milli-g\n")
	b.WriteString("tilt_smoothing=" + strconv.Itoa(c.Tilt.Smoothing) + " # percent (0 = raw)\n")
	b.WriteString("tilt_xinput_pad=" + strconv.Itoa(c.Tilt.XInputPad) + " # XInput pad used as the tilt fallback (0-3)\n")
	b.WriteString("tilt_use_ds4=" + ti(c.Tilt.UseDS4) + "\n")
	b.WriteString("tilt_use_xinput=" + ti(c.Tilt.UseXInput) + "\n")
	for _, r := range c.Recent {
		b.WriteString("recent=" + r + "\n")
	}
	os.WriteFile(path, []byte(b.String()), 0644)
}

type Palette struct {
	Name   string
	Colors [4]uint32
}

// Palette indices (fix17): named so the auto-select in loadROM
// does not hardcode numbers. Order matches the palette menu.
const (
	palGreen    = iota // グリーン（BGB風）
	palOriginal        // オリジナル（初代の黄緑）
	palGray            // グレー
	palPocket          // ポケット
	palLight           // ライト（バックライト）
)

var palettes = []Palette{
	{"グリーン（BGB風）", [4]uint32{0xE0F8D0, 0x88C070, 0x346856, 0x081820}},
	{"オリジナル（初代の黄緑）", [4]uint32{0x9BBC0F, 0x8BAC0F, 0x306230, 0x0F380F}},
	{"グレー", [4]uint32{0xFFFFFF, 0xAAAAAA, 0x555555, 0x000000}},
	{"ポケット", [4]uint32{0xC4CFA1, 0x8B956D, 0x4D533C, 0x1F1F1F}},
	{"ライト（バックライト）", [4]uint32{0x00B581, 0x009A71, 0x00694A, 0x004F3B}},
}

// autoPaletteForROM returns the default palette for a ROM from its
// CGB flag ($0143), and whether the palette should change (fix17):
//
//	$0143=0x00 (DMG-only) -> オリジナル（初代の黄緑）
//	$0143=0x80 (CGB-compatible) -> ポケット
//	$0143=0xC0 (CGB-only) -> no change (CGB mode ignores the DMG palette)
//	anything else -> no change (keep the current palette)
//
// In SGB mode the DMG palette is unused too (the SGB palettes rule),
// so the auto-select is harmless there. Called once per loadROM;
// a manual menu choice afterwards stays until the next ROM load.
func autoPaletteForROM(data []byte) (int, bool) {
	if len(data) <= 0x143 {
		return 0, false
	}
	switch data[0x143] {
	case 0x00:
		return palOriginal, true
	case 0x80:
		return palPocket, true
	default:
		return 0, false
	}
}
