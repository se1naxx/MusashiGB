package main

import (
	"strconv"
	"strings"
)

// Controller device identity strings (config.ini pad1=/pad2=).
//
// A player is assigned one device by a stable identity, not by a
// transient number:
//
//	xinput:<escaped device path>  — XInput device, resolved by its
//	                                SetupDi device-interface path
//	xinput#<n>                    — XInput device by user index
//	                                (fallback when no path is known)
//	ds4:<escaped HID path>        — DualShock 4, resolved by its HID path
//	dinput:<escaped product name> — DirectInput device (WinMM), resolved
//	                                by its product name (joyGetDevCapsW
//	                                szPname); the WinMM joystick ID is
//	                                transient and never stored
//	dinput#<n>                    — DirectInput device by WinMM joystick
//	                                ID (fallback when the name is empty)
//
// "" means no controller (keyboard only).
//
// The path is stored escaped because a device-interface path contains
// '#' (e.g. \\?\hid#vid_054c&pid_05c4#...) and config.ini treats '#'
// as a comment start. '%' is escaped first so the encoding round-trips.

// escapePadPath escapes a device path for storage in config.ini.
func escapePadPath(s string) string {
	r := strings.NewReplacer("%", "%25", "#", "%23")
	return r.Replace(s)
}

// normalizePadPath canonicalises a device path for comparison. Windows
// device paths are case-insensitive, but the two APIs that produce
// them disagree on case: SetupDi (ps4Scan, enumerateDeviceInterfaces)
// returns lowercase (\\?\hid#vid_054c&pid_05c4#...), while
// GetRawInputDeviceInfo(RIDI_DEVICENAME) returns uppercase
// (\\?\HID#VID_054C&PID_05C4#...). A DS4 adopted through the
// DEVICENAME fallback (v0.7.1, when RIDI_DEVICEINFO fails with
// GetLastError=87) therefore stores an uppercase path, while the
// player's assignment (built from the SetupDi scan) holds the
// lowercase one — and an exact == comparison in ps4SlotByPath never
// matched, so the DS4's input never reached the game (v0.7.1 Windows
// test: adopted + assigned, but linktest SENT stayed 00). Compare
// normalised paths everywhere a stored path meets a looked-up one.
func normalizePadPath(s string) string {
	return strings.ToLower(s)
}

// unescapePadPath reverses escapePadPath. It decodes %XX sequences in a
// single pass, so a literal "%23" in the original path (stored as
// "%2523") comes back as "%23", not '#'.
func unescapePadPath(s string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			switch s[i+1 : i+3] {
			case "23":
				b.WriteByte('#')
				i += 2
				continue
			case "25":
				b.WriteByte('%')
				i += 2
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// padIDForXInput builds the identity for an XInput device from its
// device-interface path ("" when the path is unknown; use
// padIDForXInputIndex then).
func padIDForXInput(path string) string {
	return "xinput:" + escapePadPath(path)
}

// padIDForXInputIndex builds the index-fallback identity for an XInput
// device (used when the device path could not be determined).
func padIDForXInputIndex(n int) string {
	return "xinput#" + strconv.Itoa(n)
}

// padIDForDS4 builds the identity for a DualShock 4 from its HID path.
func padIDForDS4(path string) string {
	return "ds4:" + escapePadPath(path)
}

// padIDForDS4Slot builds the slot-fallback mapping key for a DualShock 4
// (fix37): "ds4#<slot>". The slot is the Raw Input adoption order, so
// it is only a fallback — the exact HID-path identity always wins.
// This form is a PadMaps key only, never a player assignment
// (parsePadID does not accept it), because a slot is transient.
func padIDForDS4Slot(slot int) string {
	return "ds4#" + strconv.Itoa(slot)
}

// padIDForDirectInput builds the identity for a DirectInput device
// from its product name ("" when the name is unknown; use
// padIDForDirectInputIndex then).
func padIDForDirectInput(name string) string {
	return "dinput:" + escapePadPath(name)
}

// padIDForDirectInputIndex builds the index identity for a
// DirectInput device (used when the product name is empty, and when
// two devices share one product name — see enumeratePadDevices).
// The WinMM joystick ID is transient (connection order), so this
// form is only used when a name identity cannot tell devices apart.
func padIDForDirectInputIndex(n int) string {
	return "dinput#" + strconv.Itoa(n)
}

// parsePadID splits an identity into its kind and argument. kind is one
// of "xinput" (arg = unescaped device path), "xinput-index" (arg = the
// user index as a decimal string), "ds4" (arg = unescaped HID path),
// "dinput" (arg = unescaped product name) or "dinput-index" (arg = the
// WinMM joystick ID as a decimal string).
// ok is false for "" and for unrecognised values.
func parsePadID(id string) (kind, arg string, ok bool) {
	if strings.HasPrefix(id, "xinput:") {
		return "xinput", unescapePadPath(id[len("xinput:"):]), true
	}
	if strings.HasPrefix(id, "xinput#") {
		n, err := strconv.Atoi(id[len("xinput#"):])
		if err != nil || n < 0 || n > 15 {
			return "", "", false
		}
		return "xinput-index", strconv.Itoa(n), true
	}
	if strings.HasPrefix(id, "ds4:") {
		return "ds4", unescapePadPath(id[len("ds4:"):]), true
	}
	if strings.HasPrefix(id, "dinput:") {
		return "dinput", unescapePadPath(id[len("dinput:"):]), true
	}
	if strings.HasPrefix(id, "dinput#") {
		n, err := strconv.Atoi(id[len("dinput#"):])
		if err != nil || n < 0 || n > 15 {
			return "", "", false
		}
		return "dinput-index", strconv.Itoa(n), true
	}
	return "", "", false
}

// legacyPadValue reports whether a config.ini pad1=/pad2= value is the
// old integer form (XInput index 0-3, -1 = none) and returns it. The old
// form is only used once, to migrate to a name-based identity.
func legacyPadValue(v string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < -1 || n > 3 {
		return 0, false
	}
	return n, true
}
