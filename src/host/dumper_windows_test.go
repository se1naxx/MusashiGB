//go:build windows

package main

import "testing"

// Tests for the dump window's COM-port display (dumper.go
// dumpDisplay, dumpwin.go dumpResolvePort). These run on Windows
// only: dumpPortInfo lives in the windows-only dumper.go. They do
// not touch any hardware — the port list is a fixed table.

// TestDumpDisplay checks that the COM number goes first
// ("COM3 — USB-SERIAL CH340") so the number stays visible even when
// the combo box is too narrow for the whole friendly name. The
// " (COMn)" suffix is only stripped when it is exactly this port's
// own Name; any other friendly name is shown as-is.
func TestDumpDisplay(t *testing.T) {
	cases := []struct {
		in   dumpPortInfo
		want string
	}{
		{dumpPortInfo{Name: "COM3", Friendly: "USB-SERIAL CH340 (COM3)"}, "COM3 — USB-SERIAL CH340"},
		{dumpPortInfo{Name: "COM12", Friendly: "USB-SERIAL CH340 (COM12)"}, "COM12 — USB-SERIAL CH340"},
		{dumpPortInfo{Name: "COM5", Friendly: "Prolific USB-to-Serial Comm Port (COM5)"}, "COM5 — Prolific USB-to-Serial Comm Port"},
		{dumpPortInfo{Name: "COM3", Friendly: "USB-SERIAL CH340"}, "USB-SERIAL CH340"}, // no suffix: as-is
		{dumpPortInfo{Name: "COM3", CH340: true}, "COM3 (CH340)"},
		{dumpPortInfo{Name: "COM4"}, "COM4"},
		{dumpPortInfo{Name: "COM3", Friendly: "USB-SERIAL CH340 (COM4)"}, "USB-SERIAL CH340 (COM4)"},   // suffix is another port
		{dumpPortInfo{Name: "COM3", Friendly: "USB-SERIAL CH340 (COM3) "}, "USB-SERIAL CH340 (COM3) "}, // trailing space
		{dumpPortInfo{Name: "COM3", Friendly: "(COM3)"}, "(COM3)"},                                     // no device name before the suffix
	}
	for _, c := range cases {
		if got := c.in.dumpDisplay(); got != c.want {
			t.Errorf("dumpDisplay(%+v) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestDumpResolvePort checks that a combo-box text resolves to the
// right port name: the new display form ("COM3 — ..."), the bare COM
// name, and a hand-typed port name all resolve; a fake plugin's mode
// ("fake:ok") and unknown text pass through unchanged.
func TestDumpResolvePort(t *testing.T) {
	old := app.dumpPorts
	defer func() { app.dumpPorts = old }()
	app.dumpPorts = []dumpPortInfo{
		{Name: "COM3", CH340: true, Friendly: "USB-SERIAL CH340 (COM3)"},
		{Name: "COM4", Friendly: "Some Adapter (COM4)"},
	}
	cases := []struct{ in, want string }{
		{"COM3 — USB-SERIAL CH340", "COM3"}, // new display form
		{"COM4 — Some Adapter", "COM4"},
		{"COM3", "COM3"}, // hand-typed bare name
		{"COM4", "COM4"},
		{"fake:ok", "fake:ok"}, // fake plugin mode: passes through
		{"COM9", "COM9"},       // unknown port: passes through
		{"", ""},               // empty: passes through
		{"COM3 — USB-SERIAL CH340（前回）", "COM3"},                // marked as used last time
		{"USB-SERIAL CH340 (COM3)", "USB-SERIAL CH340 (COM3)"}, // old display form no longer matches
	}
	for _, c := range cases {
		if got := dumpResolvePort(c.in); got != c.want {
			t.Errorf("dumpResolvePort(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
