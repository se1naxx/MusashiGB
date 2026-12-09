//go:build windows

package main

import "unsafe"

// XInput raw reads and mapped reads (fix37).
//
// xinputReadRaw calls XInputGetState and returns the raw state; the
// pure mapping logic (legacy keys, remap apply, press detection)
// lives in xinputmap.go so the Linux test run can exercise it.

// xinputReadRaw returns the current XInput state for a user index
// (0-3), or false when the controller is not connected.
func xinputReadRaw(index int) (xinputState, bool) {
	if app.xinput == nil || index < 0 || index > 3 {
		return xinputState{}, false
	}
	var st xinputState
	r, _, _ := app.xinput.Call(uintptr(index), uintptr(unsafe.Pointer(&st)))
	if r != 0 {
		return xinputState{}, false
	}
	return st, true
}

// readPadMapped reads an XInput device through its stored remap
// when one exists, else the legacy fixed mapping (readPad). A device
// with no stored mapping behaves exactly as before fix37.
func readPadMapped(d padDevice) uint32 {
	if m, ok := padMapLookupForPad(d); ok {
		st, ok := xinputReadRaw(d.index)
		if !ok {
			return 0
		}
		k, ff := xinputMapApply(m, st)
		if ff {
			app.fastHold = true
		}
		return k
	}
	return readPad(d.index)
}

// readPadMappedIndex is readPadMapped for an index-identity device
// (no SetupDi path known): the mapping is looked up under the
// xinput#<n> identity, which is both the exact key and the fallback
// key for a path-identity device.
func readPadMappedIndex(n int) uint32 {
	d := padDevice{kind: padXInput, index: n, id: padIDForXInputIndex(n)}
	if m, ok := padMapLookupForPad(d); ok {
		st, ok := xinputReadRaw(n)
		if !ok {
			return 0
		}
		k, ff := xinputMapApply(m, st)
		if ff {
			app.fastHold = true
		}
		return k
	}
	return readPad(n)
}
