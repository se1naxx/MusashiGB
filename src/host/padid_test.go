package main

import "testing"

func TestEscapePadPath(t *testing.T) {
	// A real HID device-interface path, with '#' separators.
	raw := `\\?\hid#vid_054c&pid_05c4#b&191120a3&1&0000#{4d1e55b2-f16f-11cf-88cb-001111000030}`
	esc := escapePadPath(raw)
	if esc == raw {
		t.Fatalf("escape did not change the path: %q", esc)
	}
	for _, c := range esc {
		if c == '#' {
			t.Fatalf("escaped path still contains '#': %q", esc)
		}
	}
	if got := unescapePadPath(esc); got != raw {
		t.Fatalf("round-trip mismatch:\n got %q\nwant %q", got, raw)
	}
	// A literal "%23" in the path must survive the round-trip.
	raw2 := `\\?\hid#vid_1234&pid_5678#abc%23def`
	if got := unescapePadPath(escapePadPath(raw2)); got != raw2 {
		t.Fatalf("percent round-trip mismatch:\n got %q\nwant %q", got, raw2)
	}
	// A path without '#' or '%' is unchanged.
	if got := unescapePadPath(escapePadPath("plain")); got != "plain" {
		t.Fatalf("plain path changed: %q", got)
	}
}

func TestParsePadID(t *testing.T) {
	path := `\\?\hid#vid_054c&pid_05c4#b&1&0000#{guid}`
	cases := []struct {
		id   string
		kind string
		arg  string
		ok   bool
	}{
		{padIDForXInput(path), "xinput", path, true},
		{padIDForXInputIndex(0), "xinput-index", "0", true},
		{padIDForXInputIndex(3), "xinput-index", "3", true},
		{padIDForDS4(path), "ds4", path, true},
		{padIDForDirectInput("BGCFC801"), "dinput", "BGCFC801", true},
		{padIDForDirectInputIndex(0), "dinput-index", "0", true},
		{padIDForDirectInputIndex(15), "dinput-index", "15", true},
		{"", "", "", false},
		{"0", "", "", false},  // legacy integer form: not an identity
		{"-1", "", "", false}, // legacy "none": not an identity
		{"xinput#99", "", "", false},
		{"xinput#x", "", "", false},
		{"dinput#99", "", "", false},
		{"dinput#x", "", "", false},
		{"foo:bar", "", "", false},
	}
	for _, c := range cases {
		kind, arg, ok := parsePadID(c.id)
		if kind != c.kind || arg != c.arg || ok != c.ok {
			t.Errorf("parsePadID(%q) = (%q, %q, %v), want (%q, %q, %v)",
				c.id, kind, arg, ok, c.kind, c.arg, c.ok)
		}
	}
}

func TestNormalizePadPath(t *testing.T) {
	// The two Windows APIs disagree on case for the same device:
	// SetupDi returns lowercase, RIDI_DEVICENAME returns uppercase.
	// A DS4 adopted via the DEVICENAME fallback stores the uppercase
	// form; the player's assignment (from the SetupDi scan) holds the
	// lowercase form. Normalised, they must compare equal.
	setupDi := `\\?\hid#vid_054c&pid_05c4#b&191120a3&1&0000#{4d1e55b2-f16f-11cf-88cb-001111000030}`
	devName := `\\?\HID#VID_054C&PID_05C4#B&191120A3&1&0000#{4D1E55B2-F16F-11CF-88CB-001111000030}`
	if setupDi == devName {
		t.Fatalf("test paths must differ in case: %q vs %q", setupDi, devName)
	}
	if normalizePadPath(setupDi) != normalizePadPath(devName) {
		t.Fatalf("normalised paths differ:\n got %q\nwant %q",
			normalizePadPath(devName), normalizePadPath(setupDi))
	}
	// The round-trip through padIDForDS4/parsePadID must also match
	// the DEVICENAME form after normalisation.
	_, arg, ok := parsePadID(padIDForDS4(setupDi))
	if !ok {
		t.Fatalf("parsePadID(%q) failed", padIDForDS4(setupDi))
	}
	if normalizePadPath(arg) != normalizePadPath(devName) {
		t.Fatalf("assignment arg does not match DEVICENAME path after normalisation:\n got %q\nwant %q",
			normalizePadPath(arg), normalizePadPath(devName))
	}
	// Empty and already-lowercase paths are unchanged.
	if got := normalizePadPath(""); got != "" {
		t.Fatalf("empty path changed: %q", got)
	}
	if got := normalizePadPath("plain"); got != "plain" {
		t.Fatalf("plain path changed: %q", got)
	}
}

func TestLegacyPadValue(t *testing.T) {
	for _, v := range []string{"0", "1", "3", "-1"} {
		if _, ok := legacyPadValue(v); !ok {
			t.Errorf("legacyPadValue(%q) should be legacy", v)
		}
	}
	for _, v := range []string{"4", "-2", "x", "xinput:foo", "", "  "} {
		if _, ok := legacyPadValue(v); ok {
			t.Errorf("legacyPadValue(%q) should not be legacy", v)
		}
	}
}
