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
