package main

import (
	"path/filepath"
	"testing"
)

func TestSeatKeys(t *testing.T) {
	o := [3]uint32{0x22, 0x33, 0x144}
	for mode, want := range map[int]uint32{seatsAuto: 0x44332211, seatsOff: 0x11, seats2: 0x2211} {
		if got := seatKeys(0xF11, o, mode); got != want {
			t.Errorf("mode %d: %08x, want %08x", mode, got, want)
		}
	}
}

func TestSeatOf(t *testing.T) {
	c := Config{Pad1: "a", Pad3: "c"}
	if c.seatOf("c", 2) != 3 || c.seatOf("c", 3) != 0 || c.seatOf("x", 1) != 0 || c.seatOf("", 1) != 0 {
		t.Fatal("seatOf")
	}
	c.Pad2 = "a"
	if !c.seatFree(1) || c.seatFree(2) || !c.seatFree(3) || !c.seatFree(4) {
		t.Fatal("seatFree")
	}
	for p := 1; p <= 4; p++ {
		id, name := c.padSeat(p)
		*id, *name = string(rune('0'+p)), "n"
	}
	if c.Pad1 != "1" || c.Pad2 != "2" || c.Pad3 != "3" || c.Pad4 != "4" || c.Pad4Name != "n" {
		t.Fatalf("%+v", c)
	}
}

func TestSeatConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.ini")
	c := defaultConfig()
	if c.SGBPlayers != seatsAuto {
		t.Fatal("default")
	}
	c.SGBPlayers = seats2
	c.Pad3, c.Pad3Name = "xinput#2", "Pad C"
	c.Pad4, c.Pad4Name = "dinput:Pico", "Pico"
	c.PadMapsX["xinput#2"] = [4]int{308, -1, 314, 7}
	saveConfig(path, c)
	d := loadConfig(path)
	if d.SGBPlayers != seats2 || d.Pad3 != c.Pad3 || d.Pad3Name != c.Pad3Name || d.Pad4 != c.Pad4 || d.Pad4Name != c.Pad4Name || d.PadMapsX["xinput#2"] != c.PadMapsX["xinput#2"] {
		t.Fatalf("%+v", d)
	}
	saveConfig(path, defaultConfig()) // empty seats stay empty
	if d = loadConfig(path); d.Pad3 != "" || d.Pad4 != "" || d.Pad3Name != "" || d.Pad4Name != "" || d.SGBPlayers != seatsAuto {
		t.Fatalf("%+v", d)
	}
}

func TestPadMapXDefaults(t *testing.T) {
	for id, want := range map[string][4]int{
		"xinput#0": {308, 309, 314, 315}, "ds4:x": {404, 405, padSrcDS4Triangle, padSrcDS4Square}, "dinput:Pico": {4, 5, 6, 7},
	} {
		if got := padMapXDefaultForID(id); got != want {
			t.Errorf("%s: %v, want %v", id, got, want)
		}
	}
}
