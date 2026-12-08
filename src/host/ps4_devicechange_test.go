//go:build windows

package main

import (
	"testing"
	"time"
)

// DS4 removal by handle (fix18, 0.8.7 crash): unplugging a DualShock 4
// during play crashed the app. The old handler re-scanned HID/WinMM
// devices on every WM_INPUT_DEVICE_CHANGE, re-enumerating while a
// device was mid-removal. The handler now identifies the removed
// device by its Raw Input handle (lParam) and clears exactly that
// slot, with no scan. These tests pin that behaviour: removal clears
// only the named slot, an unknown handle is a no-op, and arrival
// still forgets failed adoptions so a replug can adopt again.
func TestPS4HandleDeviceChangeRemovalByHandle(t *testing.T) {
	savedDevs := ps4mgr.devs
	savedKnown := ps4mgr.known
	defer func() {
		ps4mgr.devs = savedDevs
		ps4mgr.known = savedKnown
	}()
	ps4mgr.devs = [ps4MaxPads]ps4Device{}
	ps4mgr.known = make(map[uintptr]int)

	h0 := uintptr(0x1234)
	h1 := uintptr(0x5678)
	ps4mgr.devs[0] = ps4Device{hDevice: h0, path: "fake-ds4-0", hasState: true, lastSeen: time.Now()}
	ps4mgr.devs[1] = ps4Device{hDevice: h1, path: "fake-ds4-1", hasState: true, lastSeen: time.Now()}
	ps4mgr.known[h0] = 0
	ps4mgr.known[h1] = 1

	// Remove slot 0 by handle: only slot 0 is cleared.
	ps4HandleDeviceChange(GIDC_REMOVAL, h0)
	if ps4mgr.devs[0].hDevice != 0 || ps4mgr.devs[0].path != "" {
		t.Fatalf("slot 0 not cleared after removal: %+v", ps4mgr.devs[0])
	}
	if _, ok := ps4mgr.known[h0]; ok {
		t.Fatalf("removed handle still known after removal")
	}
	if ps4mgr.devs[1].hDevice != h1 || ps4mgr.devs[1].path != "fake-ds4-1" {
		t.Fatalf("slot 1 changed by another device's removal: %+v", ps4mgr.devs[1])
	}
	if slot, ok := ps4mgr.known[h1]; !ok || slot != 1 {
		t.Fatalf("slot 1 handle mapping changed: slot=%d ok=%v", slot, ok)
	}

	// Unknown handle: no-op, no panic, no slot touched.
	ps4HandleDeviceChange(GIDC_REMOVAL, uintptr(0x9999))
	if ps4mgr.devs[1].hDevice != h1 {
		t.Fatalf("unknown-handle removal touched slot 1: %+v", ps4mgr.devs[1])
	}

	// Arrival: forgets failed adoptions, leaves adopted slots alone.
	ps4mgr.known[uintptr(0xAAAA)] = -1
	ps4HandleDeviceChange(GIDC_ARRIVAL, uintptr(0xAAAA))
	if _, ok := ps4mgr.known[uintptr(0xAAAA)]; ok {
		t.Fatalf("failed adoption not forgotten on arrival")
	}
	if ps4mgr.devs[1].hDevice != h1 {
		t.Fatalf("arrival changed slot 1: %+v", ps4mgr.devs[1])
	}
	if slot, ok := ps4mgr.known[h1]; !ok || slot != 1 {
		t.Fatalf("arrival changed slot 1 handle mapping: slot=%d ok=%v", slot, ok)
	}
}

// Device-change handling must not re-enumerate (fix19, 0.8.7 crash):
// fix18 stopped the handler itself from scanning, but it still called
// padRefreshDialog, which re-enumerates whenever the operation-settings
// dialog is open — the same crash, one call deeper. A DS4 unplug/replug
// cycle with the dialog open crashed the app after fix18. The handler
// now refreshes the dialog from the cached list only
// (padRefreshDialogNoScan). The cache is NOT rebuilt from a scan —
// but fix20 does maintain it surgically: a removal prunes the removed
// DS4's entry (padCacheRemoveDS4) and an adoption adds one
// (padCacheNoteDS4), so the dialog list stays accurate without any
// enumeration. This test pins the no-re-enumeration part: an unrelated
// cache entry survives a removal and an arrival unchanged. (With the
// dialog closed the refresh is a no-op; the dialog-open case is
// covered by code inspection: padRefreshDialogNoScan never calls
// padRefreshDevices.) The sentinel is a DirectInput entry (fix21):
// the handler now also syncs XInput entries by XInputGetState, so an
// XInput sentinel would be dropped on a machine with no XInput
// controller connected — a DirectInput entry is untouched by the sync.
func TestPS4HandleDeviceChangeLeavesCacheAlone(t *testing.T) {
	savedCache := padCache
	savedCacheAt := padCacheAt
	savedDevs := ps4mgr.devs
	savedKnown := ps4mgr.known
	defer func() {
		padCache = savedCache
		padCacheAt = savedCacheAt
		ps4mgr.devs = savedDevs
		ps4mgr.known = savedKnown
	}()
	padCache = []padDevice{{kind: padDirectInput, id: "sentinel", name: "sentinel"}}
	padCacheAt = time.Now()
	ps4mgr.devs = [ps4MaxPads]ps4Device{}
	ps4mgr.known = make(map[uintptr]int)

	h0 := uintptr(0x1234)
	ps4mgr.devs[0] = ps4Device{hDevice: h0, path: "fake-ds4-0", hasState: true, lastSeen: time.Now()}
	ps4mgr.known[h0] = 0

	ps4HandleDeviceChange(GIDC_REMOVAL, h0)
	if len(padCache) != 1 || padCache[0].id != "sentinel" {
		t.Fatalf("removal re-enumerated the device list: %+v", padCache)
	}
	ps4HandleDeviceChange(GIDC_ARRIVAL, uintptr(0xAAAA))
	if len(padCache) != 1 || padCache[0].id != "sentinel" {
		t.Fatalf("arrival re-enumerated the device list: %+v", padCache)
	}
}

const testDS4Path = `\\?\hid#vid_054c&pid_05c4#b&191120a3&1&0000#{4d1e55b2-f16f-11cf-88cb-001111000030}`
const testDS4Path2 = `\\?\hid#vid_054c&pid_09cc#b&191120a3&2&0000#{4d1e55b2-f16f-11cf-88cb-001111000030}`

// Removal prunes the removed DS4 from the device cache (fix20, 0.8.7
// crash): opening the operation-settings dialog no longer enumerates,
// so the cache itself must stay accurate — the removed pad's entry
// goes away, every other entry stays. The dialog then shows the
// devices that are actually connected, with no scan anywhere on the
// unplug path. The unrelated entry here is DirectInput (fix21): the
// handler now also syncs XInput entries by XInputGetState, so an
// XInput entry would be dropped on a machine with no XInput
// controller connected.
func TestPS4HandleDeviceChangePrunesCache(t *testing.T) {
	savedCache := padCache
	savedDevs := ps4mgr.devs
	savedKnown := ps4mgr.known
	defer func() {
		padCache = savedCache
		ps4mgr.devs = savedDevs
		ps4mgr.known = savedKnown
	}()
	padCache = []padDevice{
		{kind: padDS4, index: -1, connected: true, path: testDS4Path, id: padIDForDS4(testDS4Path), name: "DualShock 4", detail: "PID 05C4", adopted: true},
		{kind: padDirectInput, index: 0, connected: true, id: "dinput:Saturn Pad", name: "Saturn Pad", detail: "DirectInput"},
		{kind: padDS4, index: -1, connected: true, path: testDS4Path2, id: padIDForDS4(testDS4Path2), name: "DualShock 4", detail: "PID 09CC", adopted: true},
	}
	ps4mgr.devs = [ps4MaxPads]ps4Device{}
	ps4mgr.known = make(map[uintptr]int)
	h0 := uintptr(0x1234)
	h1 := uintptr(0x5678)
	ps4mgr.devs[0] = ps4Device{hDevice: h0, path: normalizePadPath(testDS4Path), hasState: true, lastSeen: time.Now()}
	ps4mgr.devs[1] = ps4Device{hDevice: h1, path: normalizePadPath(testDS4Path2), hasState: true, lastSeen: time.Now()}
	ps4mgr.known[h0] = 0
	ps4mgr.known[h1] = 1

	ps4HandleDeviceChange(GIDC_REMOVAL, h0)
	if ps4mgr.devs[0].hDevice != 0 {
		t.Fatalf("slot 0 not cleared after removal: %+v", ps4mgr.devs[0])
	}
	if len(padCache) != 2 {
		t.Fatalf("cache has %d entries after removal, want 2: %+v", len(padCache), padCache)
	}
	for _, d := range padCache {
		if d.kind == padDS4 && normalizePadPath(d.path) == normalizePadPath(testDS4Path) {
			t.Fatalf("removed DS4 still in cache: %+v", padCache)
		}
	}
	if padCache[0].id != "dinput:Saturn Pad" || padCache[1].id != padIDForDS4(testDS4Path2) {
		t.Fatalf("unrelated cache entries changed by removal: %+v", padCache)
	}

	// Unknown handle: no-op, cache untouched.
	ps4HandleDeviceChange(GIDC_REMOVAL, uintptr(0x9999))
	if len(padCache) != 2 {
		t.Fatalf("unknown-handle removal changed the cache: %+v", padCache)
	}
}

// Adoption records the DS4 in the device cache (fix20): a replugged
// DS4 is adopted on its first WM_INPUT, and the dialog must list it
// when reopened even though opening no longer enumerates. Claiming
// the same path twice must not duplicate the entry, and a path with
// no PID (or an empty path) adds nothing.
func TestPS4ClaimSlotNotesCache(t *testing.T) {
	savedCache := padCache
	savedDevs := ps4mgr.devs
	savedKnown := ps4mgr.known
	defer func() {
		padCache = savedCache
		ps4mgr.devs = savedDevs
		ps4mgr.known = savedKnown
	}()
	padCache = []padDevice{
		{kind: padXInput, index: 0, connected: true, id: "xinput#0", name: "XInput コントローラー 1", detail: "XInput 1"},
	}
	ps4mgr.devs = [ps4MaxPads]ps4Device{}
	ps4mgr.known = make(map[uintptr]int)

	if slot := ps4ClaimSlot(uintptr(0x1234), testDS4Path); slot != 0 {
		t.Fatalf("claim returned slot %d, want 0", slot)
	}
	if len(padCache) != 2 {
		t.Fatalf("cache has %d entries after adoption, want 2: %+v", len(padCache), padCache)
	}
	d := padCache[1]
	if d.kind != padDS4 || d.id != padIDForDS4(testDS4Path) || d.name != "DualShock 4" ||
		d.detail != "PID 05C4" || !d.connected || !d.adopted {
		t.Fatalf("adopted DS4 cache entry wrong: %+v", d)
	}

	// Same path claimed on another slot: no duplicate entry.
	if slot := ps4ClaimSlot(uintptr(0x5678), testDS4Path); slot != 1 {
		t.Fatalf("second claim returned slot %d, want 1", slot)
	}
	ds4count := 0
	for _, e := range padCache {
		if e.kind == padDS4 {
			ds4count++
		}
	}
	if ds4count != 1 || len(padCache) != 2 {
		t.Fatalf("duplicate DS4 cache entry after second claim: %+v", padCache)
	}

	// Empty path / path without PID: nothing added.
	padCacheNoteDS4("")
	padCacheNoteDS4("fake-ds4-no-pid")
	if len(padCache) != 2 {
		t.Fatalf("pathless adoption added a cache entry: %+v", padCache)
	}
}

// XInput cache sync (fix21, 0.8.7 crash): the device-change handler
// keeps the XInput entries in step with XInputGetState alone, so a
// newly plugged Xbox controller appears in the dialog without
// enumerating and a removed one disappears. On Linux there is no
// XInput hardware, so every XInput entry is disconnected here: the
// sync drops them and leaves DS4/DirectInput entries alone, in
// order. The add path (a connected index with no entry) cannot run
// in this environment — padConnected is false for every index — and
// is covered by code inspection.
func TestPadCacheSyncXInput(t *testing.T) {
	savedCache := padCache
	defer func() { padCache = savedCache }()

	// Nil cache: no-op, no panic.
	padCache = nil
	padCacheSyncXInput()
	if padCache != nil {
		t.Fatalf("sync built a cache from nil: %+v", padCache)
	}

	// Mixed cache: XInput entries go, the rest stay in order.
	padCache = []padDevice{
		{kind: padXInput, index: 0, connected: true, id: "xinput#0", name: "XInput コントローラー 1", detail: "XInput 1"},
		{kind: padDS4, index: -1, connected: true, path: testDS4Path, id: padIDForDS4(testDS4Path), name: "DualShock 4", detail: "PID 05C4"},
		{kind: padXInput, index: 1, connected: true, id: "xinput#1", name: "XInput コントローラー 2", detail: "XInput 2"},
		{kind: padDirectInput, index: 0, connected: true, id: "dinput:Saturn Pad", name: "Saturn Pad", detail: "DirectInput"},
	}
	padCacheSyncXInput()
	if len(padCache) != 2 {
		t.Fatalf("cache has %d entries after sync, want 2: %+v", len(padCache), padCache)
	}
	if padCache[0].id != padIDForDS4(testDS4Path) || padCache[1].id != "dinput:Saturn Pad" {
		t.Fatalf("non-XInput entries changed by sync: %+v", padCache)
	}
}

// Enumeration settle gate (fix22, 0.8.7 crash): the dialog's 更新
// button was the last path that enumerated on demand, and pressing
// it right after a DS4 unplug crashed the app instantly. The button
// now enumerates only once the device bus has been quiet for
// padEnumerateSettle, refreshing from the cache immediately and
// deferring the enumeration to a timer otherwise. These tests pin
// the gate itself (the timer arm/disarm is Win32 plumbing, covered
// by code inspection): settled when no change was ever recorded or
// the last one is old, unsettled right after a change, and the
// delay is the remaining settle time. The device-change handler
// stamps the time on every arrival/removal, even of a handle with
// no slot.
func TestPadEnumerateSettled(t *testing.T) {
	saved := padLastDeviceChangeAt
	defer func() { padLastDeviceChangeAt = saved }()

	padLastDeviceChangeAt = time.Time{}
	if !padEnumerateSettled() {
		t.Fatalf("zero last-change time not settled")
	}
	if d := padEnumerateDelay(); d != 0 {
		t.Fatalf("zero last-change delay = %v, want 0", d)
	}

	padLastDeviceChangeAt = time.Now().Add(-10 * time.Second)
	if !padEnumerateSettled() {
		t.Fatalf("10 s old change not settled")
	}
	if d := padEnumerateDelay(); d != 0 {
		t.Fatalf("10 s old change delay = %v, want 0", d)
	}

	padLastDeviceChangeAt = time.Now()
	if padEnumerateSettled() {
		t.Fatalf("just-now change settled")
	}
	if d := padEnumerateDelay(); d <= 0 || d > padEnumerateSettle {
		t.Fatalf("just-now change delay = %v, want (0, %v]", d, padEnumerateSettle)
	}

	padLastDeviceChangeAt = time.Now().Add(-1 * time.Second)
	if padEnumerateSettled() {
		t.Fatalf("1 s old change settled")
	}

	padLastDeviceChangeAt = time.Now().Add(-4 * time.Second)
	if !padEnumerateSettled() {
		t.Fatalf("4 s old change not settled")
	}
}

func TestPS4HandleDeviceChangeStampsTime(t *testing.T) {
	saved := padLastDeviceChangeAt
	savedDevs := ps4mgr.devs
	savedKnown := ps4mgr.known
	defer func() {
		padLastDeviceChangeAt = saved
		ps4mgr.devs = savedDevs
		ps4mgr.known = savedKnown
	}()
	ps4mgr.devs = [ps4MaxPads]ps4Device{}
	ps4mgr.known = make(map[uintptr]int)

	// Unknown handle: nothing to clear, but the time is still
	// stamped — the PnP tree is in flux either way.
	padLastDeviceChangeAt = time.Time{}
	ps4HandleDeviceChange(GIDC_REMOVAL, uintptr(0x9999))
	if padEnumerateSettled() {
		t.Fatalf("device change did not stamp the time")
	}

	// Arrival stamps it too.
	padLastDeviceChangeAt = time.Time{}
	ps4HandleDeviceChange(GIDC_ARRIVAL, uintptr(0xAAAA))
	if padEnumerateSettled() {
		t.Fatalf("arrival did not stamp the time")
	}
}
