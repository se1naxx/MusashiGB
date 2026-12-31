package main

import (
	"os"
	"strings"
	"testing"
)

func TestToolNames(t *testing.T) {
	h := &toolPlugin{name: "tool_hotaru.dll", nameJa: "ホタル", nameEn: "Hotaru", menuJa: "ホタル（赤外線の手紙）...", menuEn: "Hotaru (infrared letters)..."}
	if h.dispName(false) != "ホタル" || h.dispName(true) != "Hotaru" {
		t.Error("dispName does not follow the language")
	}
	if h.menuText(false) != h.menuJa || h.menuText(true) != h.menuEn {
		t.Error("menuText does not follow the language")
	}
	// A menu line is never empty.
	one := &toolPlugin{name: "tool_x.dll", nameJa: "道具"}
	if one.dispName(true) != "道具" || one.menuText(true) != "道具" {
		t.Error("missing English must fall back to Japanese")
	}
	if (&toolPlugin{name: "tool_x.dll"}).menuText(false) != "tool_x.dll" {
		t.Error("no names must fall back to the file name")
	}
}

func TestToolText(t *testing.T) {
	for _, c := range []struct {
		in   string
		max  int
		want string
	}{
		{"ホタル（赤外線の手紙）...", toolMenuMax, "ホタル（赤外線の手紙）..."},
		{"a\tCtrl+O\r\nb\x00c", 40, "aCtrl+Obc"},
		{"ab\xffcd", 40, "abcd"},
		{"x\u202eevil\u200b", 40, "xevil"},
		{"あいうえお", 5, "あいうえお"},
		{"あいうえおか", 5, "あいうえ…"},
		{"  \t ", 5, ""},
	} {
		if got := toolText(c.in, c.max); got != c.want {
			t.Errorf("toolText(%q, %d) = %q, want %q", c.in, c.max, got, c.want)
		}
	}
	if got := (&toolPlugin{menuJa: "R&D"}).menuText(false); got != "R&&D" {
		t.Errorf("menu text %q", got)
	}
}

func TestToolInfoText(t *testing.T) {
	if toolInfoText("T", "R", nil, nil) != "" {
		t.Error("nothing to show must be empty")
	}
	got := toolInfoText("T", "R", []string{"a", "b"}, []string{"c"})
	if got != "\n\nT\n  a\n  b\n\nR\n  c" {
		t.Errorf("got %q", got)
	}
}

// The menu ids of tools must not reach the fixed plugin ids, and the
// plugin info line comes first in the Plugins menu.
func TestToolMenuIDs(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	s := string(src)
	for _, want := range []string{"idToolBase         = 570 ", "idPluginDir        = 590"} {
		if !strings.Contains(s, want) {
			t.Fatalf("%q not found: check toolMenuCap", want)
		}
	}
	if 570+toolMenuCap > 590 {
		t.Error("toolMenuCap reaches idPluginDir")
	}
	menu := s[strings.Index(s, "pl := popup()"):]
	if strings.Index(menu, "idPluginInfo") > strings.Index(menu, "idPluginBase+i") {
		t.Error("plugin info must be the first item")
	}
}

// The menu bar order is file, emulation, video, audio, state,
// operation, communication, plugins, dump, debug, help.
func TestMenuBarOrder(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	s := string(src)
	bar := s[strings.Index(s, "Menu bar order"):]
	prev := -1
	for _, label := range []string{"ファイル(&F)", "エミュレーション(&E)", "画像(&V)", "音声(&A)", "ステート(&S)", "操作(&O)", "通信(&C)", "プラグイン(&L)", "ROM吸い出し(&R)", "ROMデバッグ(&D)", "ヘルプ(&H)"} {
		i := strings.Index(bar, label)
		if i < 0 || i < prev {
			t.Errorf("menu %q out of order", label)
		}
		prev = i
	}
}

// Only Hotaru is listed in the Communication menu.
func TestToolIsIR(t *testing.T) {
	for file, want := range map[string]bool{
		"tool_hotaru.dll": true, "Tool_Hotaru.DLL": true,
		"tool_rosie.dll": false, "tool_buddy.dll": false, "tool_hotaru2.dll": false, "hotaru.dll": false, "": false,
	} {
		if toolIsIR(file) != want {
			t.Errorf("%q: %v", file, !want)
		}
	}
}

// Only Rosie may open by herself when MusashiGB starts.
func TestToolMayWake(t *testing.T) {
	for file, want := range map[string]bool{
		"tool_rosie.dll": true, "Tool_Rosie.DLL": true,
		"tool_buddy.dll": false, "tool_hotaru.dll": false, "tool_rosie2.dll": false, "rosie.dll": false, "": false,
	} {
		if toolMayWake(file) != want {
			t.Errorf("%q: %v", file, !want)
		}
	}
}
