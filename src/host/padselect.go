//go:build windows

package main

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// Unified controller selection (v0.7.0).
//
// The old UI assigned a player an XInput number (controller 1-4) and
// had a separate "use PS4 controller" toggle, so a DualShock 4 was a
// second-class input hidden behind a different path. This file replaces
// both with one device list: every detected controller is shown by
// name, and a click assigns it to 1P or 2P. XInput and PS4 (Raw Input
// HID) are just two kinds of device in the same list; which input path
// a player reads from follows from the device assigned to that player.
//
// Device identity (config.ini pad1=/pad2=, see padid.go) is a stable
// device path, not a transient index, so an assignment survives a
// reconnect even if the XInput index changes. The keyboard is always
// available and needs no assignment.

// padDevice is one controller currently visible to the host.
// padKind lives in padmap.go (fix37) so the untagged mapping logic
// can switch on it.
type padDevice struct {
	id        string // config identity (xinput:<path> / xinput#<n> / ds4:<path>)
	kind      padKind
	name      string // display name ("CE2040", "DualShock 4")
	detail    string // "XInput 1", "PID 05C4", ...
	path      string // device path ("" for an index-fallback XInput device)
	index     int    // XInput user index (0-3); -1 for a DS4
	connected bool   // XInput: XInputGetState succeeds; DS4: present in the SetupDi scan
	adopted   bool   // DS4 only: a Raw Input slot has adopted it (input is flowing)
}

// xinputGUID is GUID_DEVINTERFACE_XINPUT
// {EC87F1E3-C13B-4100-B5F7-F375C2A8C4F1} (Microsoft xinput.h).
// v0.7.0 had a wrong Data4 (FF32DFFCB104, matching neither the
// Microsoft GUID nor Wine's internal one), so SetupDi found 0 XInput
// interfaces and every pad fell back to the generic name.
var xinputGUID = guid{0xEC87F1E3, 0xC13B, 0x4100, [8]byte{0xB5, 0xF7, 0xF3, 0x75, 0xC2, 0xA8, 0xC4, 0xF1}}

// devIface is one enumerated device interface (path + friendly name).
type devIface struct {
	path string
	name string // friendly name, or device description, or ""
}

// enumerateDeviceInterfaces lists the present device interfaces of a
// class (HID, XInput, ...) in enumeration order, with each device's
// friendly name when one exists.
func enumerateDeviceInterfaces(classGUID guid) []devIface {
	h, _, _ := pSetupDiGetClassDevsW.Call(
		uintptr(unsafe.Pointer(&classGUID)), 0, 0,
		DIGCF_PRESENT|DIGCF_DEVICEINTERFACE)
	if h == ^uintptr(0) {
		return nil
	}
	defer pSetupDiDestroyDeviceInfoList.Call(h)
	var out []devIface
	for i := uint32(0); ; i++ {
		var idata spDeviceInterfaceData
		idata.cbSize = uint32(unsafe.Sizeof(idata))
		ok, _, _ := pSetupDiEnumDeviceInterfaces.Call(h, 0,
			uintptr(unsafe.Pointer(&classGUID)), uintptr(i),
			uintptr(unsafe.Pointer(&idata)))
		if ok == 0 {
			break
		}
		var reqSize uint32
		var devInfo spDevInfoData
		devInfo.CbSize = uint32(unsafe.Sizeof(devInfo))
		pSetupDiGetDeviceInterfaceDetailW.Call(h,
			uintptr(unsafe.Pointer(&idata)), 0, 0,
			uintptr(unsafe.Pointer(&reqSize)),
			uintptr(unsafe.Pointer(&devInfo)))
		if reqSize < 8 {
			continue
		}
		buf := make([]byte, reqSize)
		// SP_DEVICE_INTERFACE_DETAIL_DATA_W.cbSize is 8 on 64-bit;
		// the path (UTF-16) starts at offset 4.
		*(*uint32)(unsafe.Pointer(&buf[0])) = 8
		ok, _, _ = pSetupDiGetDeviceInterfaceDetailW.Call(h,
			uintptr(unsafe.Pointer(&idata)),
			uintptr(unsafe.Pointer(&buf[0])), uintptr(reqSize),
			0, uintptr(unsafe.Pointer(&devInfo)))
		if ok == 0 {
			continue
		}
		n := (len(buf) - 4) / 2
		path := syscall.UTF16ToString((*[1 << 15]uint16)(unsafe.Pointer(&buf[4]))[:n])
		if path == "" {
			continue
		}
		name := dumpDeviceProperty(h, &devInfo, SPDRP_FRIENDLYNAME)
		if name == "" {
			name = dumpDeviceProperty(h, &devInfo, SPDRP_DEVICEDESC)
		}
		out = append(out, devIface{path: path, name: name})
	}
	return out
}

// enumeratePadDevices lists every controller currently visible to the
// host: connected XInput devices (by index, with SetupDi names),
// detected DualShock 4s (by HID path) and DirectInput joysticks
// (WinMM, by product name). The order is XInput first (by user
// index), then DS4s (by scan order), then DirectInput (by WinMM ID).
//
// XInput names come from the XInput device-interface enumeration. The
// Nth enumerated XInput interface is XInput user index N; this holds
// in practice, and the caller falls back to index identities with
// generic names when the interface count disagrees with the number of
// connected XInput devices, so a mismatch can never mislabel a pad.
func enumeratePadDevices() []padDevice {
	var out []padDevice
	// --- XInput (user indices 0-3) ---
	connected := 0
	for i := 0; i < 4; i++ {
		if padConnected(i) {
			connected++
		}
	}
	ifaces := enumerateDeviceInterfaces(xinputGUID)
	byOrder := len(ifaces) == connected
	if len(ifaces) != connected {
		// Log a persistent mismatch only when the (iface, connected)
		// pair changes; v0.7.0 logged it on every 2 s refresh, which
		// filled the log with dozens of identical lines.
		if !lastIfaceMismatchLogged || lastIfaceMismatch != [2]int{len(ifaces), connected} {
			logf("controller: XInput interface count %d != connected %d; using index identities", len(ifaces), connected)
			lastIfaceMismatch = [2]int{len(ifaces), connected}
			lastIfaceMismatchLogged = true
		}
	}
	for i := 0; i < 4; i++ {
		if !padConnected(i) {
			continue
		}
		d := padDevice{kind: padXInput, index: i, connected: true,
			detail: fmt.Sprintf("XInput %d", i+1)}
		if byOrder && i < len(ifaces) {
			d.path = ifaces[i].path
			d.id = padIDForXInput(d.path)
			d.name = ifaces[i].name
		} else {
			d.id = padIDForXInputIndex(i)
		}
		if d.name == "" {
			d.name = fmt.Sprintf(L("XInput コントローラー %d"), i+1)
		}
		out = append(out, d)
	}
	// --- DualShock 4 (Raw Input HID) ---
	hidNames := make(map[string]string, 8)
	for _, f := range enumerateDeviceInterfaces(hidGUID) {
		hidNames[f.path] = f.name
	}
	for _, path := range ps4Scan() {
		_, pid, ok := ps4Attributes(path)
		if !ok {
			continue
		}
		d := padDevice{kind: padDS4, index: -1, connected: true,
			path: path, id: padIDForDS4(path), name: "DualShock 4"}
		d.detail = fmt.Sprintf("PID %04X", pid)
		if fn := hidNames[path]; fn != "" && fn != "DualShock 4" {
			d.detail = fn + "・" + d.detail
		}
		if slot := ps4SlotByPath(path); slot >= 0 {
			d.adopted = true
		}
		out = append(out, d)
	}
	// --- DirectInput (WinMM) joysticks (0.8.7) ---
	// A WinMM joystick ID is transient (connection order), so the
	// identity is the product name; the ID is resolved fresh on
	// every read (joyIDForName).
	//
	// Exception: when two devices report the SAME product name
	// (e.g. the generic "Microsoft PC ジョイスティック ドライバー"
	// reported both by a no-name Saturn-style pad and by a DualShock
	// 4 in WinMM), a name identity cannot tell them apart — every
	// entry would read the first device, so the second pad could
	// never be selected or read (its D-pad "doesn't work"). Those
	// devices get index identities (dinput#<joyID>) instead, and the
	// detail shows the WinMM ID, so the list entries are distinct
	// and each reads its own physical device. A stored name identity
	// from before this change matches neither entry; re-select the
	// device in the dialog once after updating.
	joyDevs := joyEnumerate()
	nameCount := make(map[string]int, len(joyDevs))
	for _, jd := range joyDevs {
		nameCount[jd.name]++
	}
	for _, jd := range joyDevs {
		name := jd.name
		id := padIDForDirectInput(name)
		detail := "DirectInput"
		if nameCount[name] > 1 {
			id = padIDForDirectInputIndex(jd.id)
			detail = fmt.Sprintf("DirectInput #%d", jd.id)
		}
		d := padDevice{kind: padDirectInput, index: jd.id, connected: true,
			id: id, name: name, detail: detail}
		out = append(out, d)
	}
	// Identical display names get a suffix so two of the same pad stay
	// distinguishable (e.g. two "DualShock 4" with the same PID).
	seen := make(map[string]int)
	for i := range out {
		key := out[i].name + "（" + out[i].detail + "）"
		seen[key]++
		if seen[key] > 1 {
			out[i].name = fmt.Sprintf("%s #%d", out[i].name, seen[key])
		}
	}
	return out
}

// --- device cache -----------------------------------------------------

// padCache is the last enumeration; refreshed on device arrival/removal
// (WM_INPUT_DEVICE_CHANGE), on demand from the dialog, and at startup.
// It is deliberately NOT refreshed on a timer from pollPad: the 2 s
// throttle in v0.7.0 ran SetupDi on the main thread every 2 s and
// stalled the audio pump (audible dropouts). Hot-plug is covered by
// the device-change notification instead.
var padCache []padDevice
var padCacheAt time.Time

// padLastDeviceChangeAt is when the last WM_INPUT_DEVICE_CHANGE
// (arrival or removal of any HID game pad) was delivered (fix22).
// Enumerating devices while one is mid-arrival or mid-removal
// crashed the app (0.8.7): the dialog's 更新 button was the last
// path that enumerated on demand, and pressing it right after a
// DS4 unplug crashed instantly. A full enumeration is therefore
// only run once the bus has been quiet for padEnumerateSettle; the
// 更新 button refreshes from the cache immediately and defers the
// enumeration to a timer when the bus is not settled yet.
var padLastDeviceChangeAt time.Time

// padEnumerateSettle is how long the device bus must be quiet (no
// WM_INPUT_DEVICE_CHANGE) before a full enumeration is safe.
const padEnumerateSettle = 3 * time.Second

// padRefreshTimerArmed reports whether a deferred full refresh is
// already scheduled on the operation-settings dialog.
var padRefreshTimerArmed bool

// padRefreshTimerID is the Win32 timer ID for the deferred full
// refresh in the operation-settings dialog.
const padRefreshTimerID = 1

// padEnumerateSettled reports whether a full device enumeration is
// safe right now: no device arrival/removal notification in the
// last padEnumerateSettle. (fix22)
func padEnumerateSettled() bool {
	return time.Since(padLastDeviceChangeAt) >= padEnumerateSettle
}

// padEnumerateDelay returns how long until a full enumeration is
// safe (0 when already settled). (fix22)
func padEnumerateDelay() time.Duration {
	d := padEnumerateSettle - time.Since(padLastDeviceChangeAt)
	if d < 0 {
		return 0
	}
	return d
}

// padRefreshButton handles the dialog's 更新 button (fix22). When
// the device bus is settled it re-enumerates immediately, as
// before. When a device arrived or left recently — the DS4 was
// just unplugged — enumerating now crashed the app (0.8.7), so it
// refreshes from the cache at once and defers the full enumeration
// to a timer that fires once the bus is quiet. The timer keeps the
// DirectInput discovery the button exists for: a pad plugged in
// after startup still appears, just a few seconds later. Without
// the timer the button would never find a newly plugged
// DirectInput pad, whose WinMM ID cannot be synced from a Raw
// Input handle the way DS4/XInput entries are.
func padRefreshButton() {
	if app.padWin == 0 {
		return
	}
	if padEnumerateSettled() {
		padRefreshTimerDisarm()
		padRefreshDialog()
		setText(app.padStatusLabel, L("機器の一覧を更新しました"))
		return
	}
	padRefreshDialogNoScan()
	setText(app.padStatusLabel, L("機器の状態が落ち着くのを待っています…"))
	padRefreshTimerArm()
}

// padRefreshTimerArm schedules the deferred full refresh for when
// the device bus is settled. It is a one-shot Win32 timer on the
// dialog window, so it fires on the main thread. Re-arming resets
// the schedule to the remaining settle time. (fix22)
func padRefreshTimerArm() {
	if app.padWin == 0 {
		return
	}
	d := padEnumerateDelay()
	if d <= 0 {
		return
	}
	ms := d.Milliseconds()
	if ms < 1 {
		ms = 1
	}
	pSetTimer.Call(app.padWin, padRefreshTimerID, uintptr(ms), 0)
	padRefreshTimerArmed = true
}

// padRefreshTimerDisarm cancels a pending deferred refresh, if any.
// (fix22)
func padRefreshTimerDisarm() {
	if !padRefreshTimerArmed {
		return
	}
	padRefreshTimerArmed = false
	if app.padWin == 0 {
		return // window gone: Windows already destroyed its timers
	}
	pKillTimer.Call(app.padWin, padRefreshTimerID)
}

// lastIfaceMismatch is the (ifaceCount, connected) pair last logged by
// enumeratePadDevices; a persistent XInput interface mismatch is
// logged only when the pair changes.
var lastIfaceMismatch [2]int
var lastIfaceMismatchLogged bool

// padRefreshDevices returns the cached device list, re-enumerating when
// forced or when the cache is older than 2 s (or empty).
func padRefreshDevices(force bool) []padDevice {
	if padCache != nil && !force && time.Since(padCacheAt) < 2*time.Second {
		return padCache
	}
	padCache = enumeratePadDevices()
	padCacheAt = time.Now()
	return padCache
}

// padCacheRemoveDS4 drops every cached DS4 entry for the given HID
// path (fix20). Called when a DualShock 4 is removed, so the dialog
// list — and the 1P/2P assignment label, via padDisplayName — stops
// showing a pad that is gone, without enumerating anything: the
// removed path is known from the Raw Input slot, and enumerating
// while the device is mid-removal crashed the app (0.8.7). The
// comparison is normalised: slots store the lowercase form.
func padCacheRemoveDS4(path string) {
	if path == "" || padCache == nil {
		return
	}
	want := normalizePadPath(path)
	kept := make([]padDevice, 0, len(padCache))
	for _, d := range padCache {
		if d.kind == padDS4 && normalizePadPath(d.path) == want {
			continue
		}
		kept = append(kept, d)
	}
	padCache = kept
}

// padCacheNoteDS4 records a DualShock 4 in the cached device list
// (fix20). When a DS4 is adopted on its first WM_INPUT, its HID path
// and PID are known, so the dialog list can show it without
// enumerating. Called from ps4ClaimSlot. An entry for the same path
// is updated (adopted=true) rather than duplicated; a path with no
// parseable PID is skipped (it appears on the next explicit refresh).
// Together with padCacheRemoveDS4 this keeps the dialog-open list
// accurate now that opening the dialog no longer enumerates (fix20):
// removals prune the cache and adoptions add to it.
func padCacheNoteDS4(path string) {
	if path == "" {
		return
	}
	_, pid, ok := ps4VIDPIDFromPath(path)
	if !ok {
		return
	}
	norm := normalizePadPath(path)
	for i := range padCache {
		if padCache[i].kind == padDS4 && normalizePadPath(padCache[i].path) == norm {
			padCache[i].adopted = true
			return
		}
	}
	padCache = append(padCache, padDevice{
		kind: padDS4, index: -1, connected: true,
		path: norm, id: padIDForDS4(norm), name: "DualShock 4",
		detail: fmt.Sprintf("PID %04X", pid), adopted: true,
	})
}

// padCacheSyncXInput keeps the cached XInput entries in step with the
// controllers XInputGetState actually sees (fix21). It uses only
// padConnected (XInputGetState) — no SetupDi/HID/WinMM enumeration —
// so it is safe to run on a device-change notification, when a device
// may be mid-arrival or mid-removal and enumerating crashed the app
// (0.8.7). Entries for indices that are no longer connected are
// dropped; a connected index with no entry gains an index-identity
// entry (generic name, no SetupDi path — the same fallback
// enumeratePadDevices uses on an interface-count mismatch). Entries
// for still-connected indices are kept as-is, so a friendly name and
// device path found by an earlier full enumeration survive. Together
// with the DS4 maintenance (padCacheRemoveDS4 / padCacheNoteDS4) this
// keeps the dialog list accurate now that the dialog never enumerates
// except on the 更新 button: a newly plugged XInput controller
// appears when its arrival notification arrives, and a removed one
// disappears. DirectInput entries are not synced here — a WinMM ID
// cannot be mapped from a Raw Input handle — so a removed
// DirectInput pad stays listed until the next full refresh; selecting
// it is harmless (it reads as 0, i.e. keyboard fallback).
func padCacheSyncXInput() {
	if padCache == nil {
		return
	}
	kept := make([]padDevice, 0, len(padCache))
	for _, d := range padCache {
		if d.kind == padXInput && !padConnected(d.index) {
			continue
		}
		kept = append(kept, d)
	}
	padCache = kept
	for i := 0; i < 4; i++ {
		if !padConnected(i) {
			continue
		}
		found := false
		for _, d := range padCache {
			if d.kind == padXInput && d.index == i {
				found = true
				break
			}
		}
		if found {
			continue
		}
		d := padDevice{kind: padXInput, index: i, connected: true,
			id:     padIDForXInputIndex(i),
			name:   fmt.Sprintf(L("XInput コントローラー %d"), i+1),
			detail: fmt.Sprintf("XInput %d", i+1)}
		// Insert after the last XInput entry, so the list keeps the
		// enumeration order (XInput, DS4, DirectInput).
		at := 0
		for j := range padCache {
			if padCache[j].kind == padXInput {
				at = j + 1
			}
		}
		padCache = append(padCache, padDevice{})
		copy(padCache[at+1:], padCache[at:])
		padCache[at] = d
	}
}

// padDeviceByID looks a device up by its config identity in the cache.
// The second result is false when the device is not currently present
// (disconnected): the player then falls back to the keyboard.
func padDeviceByID(id string) (padDevice, bool) {
	for _, d := range padCache {
		if d.id == id {
			return d, true
		}
	}
	return padDevice{}, false
}

// padDisplayName returns the name to show for a player's assignment:
// the live device name when present, the remembered name from config
// when the device is disconnected, or "keyboard only".
func padDisplayName(id, remembered string) string {
	if id == "" {
		return L("キーボードのみ")
	}
	if d, ok := padDeviceByID(id); ok {
		return d.name
	}
	if remembered != "" {
		return remembered + L("（未接続）")
	}
	if kind, _, ok := parsePadID(id); ok && kind == "ds4" {
		return "DualShock 4" + L("（未接続）")
	}
	return L("キーボードのみ")
}

// --- unified input ----------------------------------------------------

// padKeysForPlayer returns the Game Boy button bits for one player from
// the device assigned to that player (XInput device -> XInput path,
// DS4 -> PS4 Raw Input path). 0 when unassigned or disconnected: the
// keyboard still drives the player (see app.keys).
func padKeysForPlayer(player int) uint32 {
	id := app.cfg.Pad1
	if player == 2 {
		id = app.cfg.Pad2
	}
	if id == "" {
		return 0
	}
	// Use the cached device list; do not re-enumerate here.
	// Enumeration (SetupDi + ps4Scan) runs on the main thread and
	// stalls the audio pump every 2 s when the cache expires
	// (v0.7.0 audio stutter). The cache is maintained for DS4s on
	// device arrival/removal (WM_INPUT_DEVICE_CHANGE, now actually
	// delivered with RIDEV_DEVNOTIFY: removals prune it, adoptions
	// add to it) and re-enumerated on demand (dialog dropdown /
	// 更新 button). Populate once if never built (startup already
	// does this via migratePadConfig).
	if padCache == nil {
		padRefreshDevices(true)
	}
	kind, arg, ok := parsePadID(id)
	if !ok {
		return 0
	}
	switch kind {
	case "xinput":
		for _, d := range padCache {
			if d.kind == padXInput && d.path == arg {
				return readPadMapped(d)
			}
		}
		return 0
	case "xinput-index":
		n, err := strconv.Atoi(arg)
		if err != nil {
			return 0
		}
		return readPadMappedIndex(n)
	case "ds4":
		return ps4PadKeysMapped(arg)
	case "dinput":
		// DirectInput (WinMM): resolve the transient joystick ID
		// from the product name on every read. The name identity is
		// its own fallback key for the button mapping.
		if joyID, ok := joyIDForName(arg); ok {
			return readJoy(joyID, id, arg)
		}
		return 0
	case "dinput-index":
		n, err := strconv.Atoi(arg)
		if err != nil {
			return 0
		}
		// The WinMM joystick ID is transient; pass the product name
		// too so the button mapping is found by name when the ID
		// changed since the mapping was saved (fix5).
		name := ""
		for _, d := range padCache {
			if d.kind == padDirectInput && d.index == n {
				name = d.name
				break
			}
		}
		return readJoy(n, id, name)
	}
	return 0
}

// --- migration from the old config (v0.6.2 and earlier) ---------------

// migratePadConfig converts a pre-v0.7.0 config to name-based
// assignments, once, at startup. Old config.ini has pad1=/pad2= as
// XInput indices (0-3, -1 = none) and ps4= as the DS4 toggle.
//
//   - A connected XInput index becomes that device (by path).
//   - A player with no connected XInput device gets the first detected
//     DS4 not already assigned to another player, when ps4= was on.
//   - A fresh install (no pad keys at all) auto-assigns the first
//     connected device to 1P, keeping the old out-of-the-box behaviour
//     (an Xbox-style pad drives 1P without opening the dialog).
//   - A stored identity whose device is gone is re-resolved by the
//     remembered display name (fix9, resolvePadDevices), so the
//     player does not have to re-select the device every launch.
//
// The migrated assignment is saved immediately so it is not redone.
func migratePadConfig() {
	cfg := &app.cfg
	migrated := false
	devs := padRefreshDevices(true)
	firstConnected := func() *padDevice {
		for i := range devs {
			if devs[i].connected {
				return &devs[i]
			}
		}
		return nil
	}
	xinputByIndex := func(idx int) *padDevice {
		for i := range devs {
			if devs[i].kind == padXInput && devs[i].index == idx {
				return &devs[i]
			}
		}
		return nil
	}
	firstFreeDS4 := func() *padDevice {
		for i := range devs {
			if devs[i].kind != padDS4 {
				continue
			}
			if devs[i].id == cfg.Pad1 || devs[i].id == cfg.Pad2 {
				continue
			}
			return &devs[i]
		}
		return nil
	}
	assign := func(player int, d *padDevice) {
		if player == 1 {
			cfg.Pad1, cfg.Pad1Name = d.id, d.name
		} else {
			cfg.Pad2, cfg.Pad2Name = d.id, d.name
		}
		logf("controller: migrated %dP to %s (%s)", player, d.name, d.id)
		migrated = true
	}
	if !cfg.padKeysSeen {
		// Fresh install: first connected device drives 1P.
		if d := firstConnected(); d != nil {
			assign(1, d)
		}
	} else if cfg.legacyPadSet {
		// Legacy integer config.
		if cfg.legacyPad1 >= 0 {
			if d := xinputByIndex(cfg.legacyPad1); d != nil {
				assign(1, d)
			} else {
				logf("controller: legacy 1P XInput %d not connected; left unassigned", cfg.legacyPad1)
			}
		}
		if cfg.legacyPad2 >= 0 {
			if d := xinputByIndex(cfg.legacyPad2); d != nil {
				assign(2, d)
			} else {
				logf("controller: legacy 2P XInput %d not connected; left unassigned", cfg.legacyPad2)
			}
		}
		// DS4 fallback for players left without a device.
		if cfg.legacyPS4 {
			if cfg.Pad1 == "" {
				if d := firstFreeDS4(); d != nil {
					assign(1, d)
				}
			}
			if cfg.Pad2 == "" {
				if d := firstFreeDS4(); d != nil {
					assign(2, d)
				}
			}
		}
	}
	// Remember the last used controller (fix9): a stored identity
	// whose device is gone (its WinMM joystick ID changed since the
	// last launch, a DS4 moved to another USB port) is re-resolved
	// by the remembered display name, so the player does not have
	// to re-select the device in the dialog every launch. See
	// resolvePadDevices.
	if resolvePadDevices(cfg, devs) {
		migrated = true
	}
	if migrated {
		saveConfig(filepath.Join(app.exeDir, "config.ini"), *cfg)
	}
}

// padBaseName strips the duplicate-name suffix (" #2") that
// enumeratePadDevices adds when two devices share a name and a
// detail, so a remembered name still matches after the suffix moved
// to the other device.
func padBaseName(name string) string {
	if i := strings.LastIndex(name, " #"); i >= 0 {
		if _, err := strconv.Atoi(name[i+2:]); err == nil {
			return name[:i]
		}
	}
	return name
}

// resolvePadDevices re-resolves the stored 1P/2P assignments against
// the connected devices, once, at startup (fix9: remember the last
// used controller). The identity (pad1=/pad2=) is tried first; when
// the device is gone, the remembered display name (pad1name=/
// pad2name=) is tried next — the same idea as the fix5 button-mapping
// fallback. The other player's device is never stolen. A player whose
// device is not found at all keeps the stored identity (shown as
// "name（未接続）") and falls back to the keyboard. Returns true
// when an assignment changed.
//
// A player whose identity is empty but whose name is set is also
// resolved by name (fix10): a config with pad1= empty and pad1name=
// set (リコ's config, 2026-12-08) was skipped entirely by the old
// "empty id means skip" check, so the controller was never
// remembered. Only a player with neither an id nor a name is
// skipped now.
func resolvePadDevices(cfg *Config, devs []padDevice) bool {
	changed := false
	byID := func(id string) (padDevice, bool) {
		for _, d := range devs {
			if d.id == id {
				return d, true
			}
		}
		return padDevice{}, false
	}
	ids := [2]string{cfg.Pad1, cfg.Pad2}
	names := [2]string{cfg.Pad1Name, cfg.Pad2Name}
	for p := 0; p < 2; p++ {
		if ids[p] == "" && names[p] == "" {
			continue
		}
		if ids[p] != "" {
			if _, ok := byID(ids[p]); ok {
				continue
			}
		}
		if names[p] == "" {
			continue
		}
		other := ids[1-p]
		for _, d := range devs {
			if d.id == other {
				continue
			}
			if padBaseName(d.name) == padBaseName(names[p]) {
				oldID := ids[p]
				if p == 0 {
					cfg.Pad1, cfg.Pad1Name = d.id, d.name
				} else {
					cfg.Pad2, cfg.Pad2Name = d.id, d.name
				}
				ids[p] = d.id
				if oldID == "" {
					logf("controller: %dP device id empty; found by name as %s (%s)", p+1, d.name, d.id)
				} else {
					logf("controller: %dP device %q not found by id; found by name as %s (%s)", p+1, names[p], d.name, d.id)
				}
				changed = true
				break
			}
		}
	}
	return changed
}

// --- unified input settings dialog (modeless) ---------------------------
// One dialog per player, opened from the menu ("1P操作設定" /
// "2P操作設定"). It combines input-device selection (a select box
// listing the connected devices) and pad button assignment (a button
// per function: clicking one enters "waiting for a button press" and
// the pressed pad button is assigned). The old keyboard bind
// wizard is not removed: it is started from the "キーボード設定..."
// button inside this dialog, so the two coexist (0.8.7).
//
// Why buttons, not select boxes, for the functions: a select box
// shows a dropdown arrow and technical source names ("ボタン 2",
// "POV 上") that say nothing about which physical button that is,
// and the dropdown could open instead of starting the capture. A
// button labelled with the current assignment is unambiguous:
// click "上", press the controller's up, and it is assigned. Any
// function can be assigned to any physical button — a Saturn-style
// pad has no Select button, so Select goes on C or Z, for example.

var padWinClassRegistered bool

const (
	idPadRefresh  = 104 // re-enumerate devices
	idPadKeyBind  = 105 // start the keyboard bind wizard
	idPadDevCombo = 201 // device select box
	idPadFuncBase = 210 // first function button id (210..217, one per row)
)

func registerPadClass() {
	if padWinClassRegistered {
		return
	}
	hinst, _, _ := pGetModuleHandleW.Call(0)
	icon, _, _ := pLoadIconW.Call(0, 32512)
	cursor, _, _ := pLoadCursorW.Call(0, 32512)
	brush, _, _ := pGetStockObject.Call(16) // COLOR_BTNFACE+1: standard dialog background
	wc := WNDCLASSEXW{
		CbSize:        uint32(unsafe.Sizeof(WNDCLASSEXW{})),
		Style:         3,
		LpfnWndProc:   syscall.NewCallback(padWndProc),
		HInstance:     hinst,
		HIcon:         icon,
		HCursor:       cursor,
		HbrBackground: brush,
		LpszClassName: u16("MusashiGBPadWindow"),
		HIconSm:       icon,
	}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	padWinClassRegistered = true
}

// openPadSettingsWindow opens the unified input settings dialog for a
// player (1 or 2). If it is already open it switches to that player,
// refreshes, and is brought to the front.
//
// The dialog opens from the cached device list only
// (padRefreshDialogNoScan, fix20): enumerating on open raced a DS4
// that had just been unplugged and crashed the app (0.8.7 — fix18 and
// fix19 removed enumeration from the plug/unplug hot paths, but
// opening the dialog still ran the full SetupDi/ps4Scan/WinMM
// enumeration, and clicking 操作 right after a DS4 unplug crashed).
// The list is re-enumerated only on the 更新 button instead (fix21:
// the dropdown and the device assignment no longer enumerate either
// — the dropdown was the last enumeration path in the dialog,
// crashing when opened right after an unplug to switch to a newly
// plugged XInput controller), and the cache itself is kept accurate
// for DS4s and XInput: removals prune it (padCacheRemoveDS4,
// padCacheSyncXInput) and adoptions add to it (padCacheNoteDS4,
// padCacheSyncXInput), so reopening the dialog shows the devices
// that are actually connected.
func openPadSettingsWindow(player int) {
	if player != 1 && player != 2 {
		player = 1
	}
	if app.padWin != 0 {
		app.padDlgPlayer = player
		padRefreshDialogNoScan()
		pSetForegroundWindow.Call(app.padWin)
		return
	}
	registerPadClass()
	hinst, _, _ := pGetModuleHandleW.Call(0)
	r := RECT{0, 0, 460, 416}
	pAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&r)), WS_CAPTION|WS_SYSMENU|WS_MINIMIZEBOX, 0, 0)
	w, h := int(r.Right-r.Left), int(r.Bottom-r.Top)
	var mr RECT
	pGetWindowRect.Call(app.hwnd, uintptr(unsafe.Pointer(&mr)))
	x := int(mr.Left) + (int(mr.Right-mr.Left)-w)/2
	y := int(mr.Top) + (int(mr.Bottom-mr.Top)-h)/2
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	app.padDlgPlayer = player
	hwnd, _, _ := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("MusashiGBPadWindow"))),
		uintptr(unsafe.Pointer(u16(""))),
		WS_CAPTION|WS_SYSMENU|WS_MINIMIZEBOX|WS_VISIBLE, uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		app.hwnd, 0, hinst, 0)
	if hwnd == 0 {
		return
	}
	app.padWin = hwnd
	app.padP1Label, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("STATIC"))),
		uintptr(unsafe.Pointer(u16(""))), WS_CHILD|WS_VISIBLE, 12, 10, 436, 16, hwnd, 0, hinst, 0)
	app.padP2Label, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("STATIC"))),
		uintptr(unsafe.Pointer(u16(""))), WS_CHILD|WS_VISIBLE, 12, 30, 436, 16, hwnd, 0, hinst, 0)
	_, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("STATIC"))),
		uintptr(unsafe.Pointer(u16(L("使用機器:")))), WS_CHILD|WS_VISIBLE, 12, 56, 60, 16, hwnd, 0, hinst, 0)
	app.padDevCombo, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("COMBOBOX"))),
		0, WS_CHILD|WS_VISIBLE|WS_TABSTOP|CBS_DROPDOWNLIST|WS_VSCROLL,
		76, 52, 300, 150, hwnd, uintptr(idPadDevCombo), hinst, 0)
	_, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("BUTTON"))),
		uintptr(unsafe.Pointer(u16(L("更新")))), WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON,
		384, 52, 64, 24, hwnd, uintptr(idPadRefresh), hinst, 0)
	app.padHint, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("STATIC"))),
		uintptr(unsafe.Pointer(u16(L("機器を選ぶとこのプレイヤーに割り当てられます")))), WS_CHILD|WS_VISIBLE, 12, 82, 436, 16, hwnd, 0, hinst, 0)
	_, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("STATIC"))),
		uintptr(unsafe.Pointer(u16(L("ボタンの割り当て")))), WS_CHILD|WS_VISIBLE, 12, 106, 436, 16, hwnd, 0, hinst, 0)
	for r := 0; r < 8; r++ {
		bit := bindOrder[r]
		y := 126 + r*28
		_, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("STATIC"))),
			uintptr(unsafe.Pointer(u16(L(bindNames[bit])))), WS_CHILD|WS_VISIBLE, 12, uintptr(y+2), 60, 16, hwnd, 0, hinst, 0)
		// A button (not a select box): its text is the assigned
		// source, and clicking it starts waiting for a pad button
		// press. A select box would show a dropdown arrow and
		// technical names ("ボタン 2") that say nothing about which
		// physical button that is.
		btn, _, _ := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("BUTTON"))),
			0, WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON,
			76, uintptr(y), 300, 24, hwnd, uintptr(idPadFuncBase+r), hinst, 0)
		app.padFuncButtons[r] = btn
	}
	app.padStatusLabel, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("STATIC"))),
		uintptr(unsafe.Pointer(u16(""))), WS_CHILD|WS_VISIBLE, 12, 352, 436, 16, hwnd, 0, hinst, 0)
	_, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("BUTTON"))),
		uintptr(unsafe.Pointer(u16(L("キーボード設定...")))), WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON,
		12, 380, 140, 24, hwnd, uintptr(idPadKeyBind), hinst, 0)
	_, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("BUTTON"))),
		uintptr(unsafe.Pointer(u16(L("閉じる")))), WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON,
		384, 380, 64, 24, hwnd, uintptr(IDCANCEL), hinst, 0)
	padRefreshDialogNoScan()
}

// padDeviceComboLabel is one device select box row: name
// (detail・state), plus the player it is assigned to, if any.
func padDeviceComboLabel(d padDevice) string {
	state := L("接続中")
	if d.kind == padDS4 && !d.adopted {
		state = L("検出済み")
	}
	s := fmt.Sprintf("%s（%s・%s）", d.name, d.detail, state)
	if d.id != "" && d.id == app.cfg.Pad1 {
		s += " ← 1P"
	}
	if d.id != "" && d.id == app.cfg.Pad2 {
		s += " ← 2P"
	}
	return s
}

// padRefreshDialog re-enumerates devices and rebuilds the dialog: the
// title, the current player's assignment label (the other player's row
// is hidden), the device select box, and the function
// buttons for the currently selected device. It is a no-op when
// the dialog is not open. It also ends any button capture in progress
// (the device may have changed).
//
// Only the dialog's 更新 button uses this function (fix21), via
// padRefreshButton (fix22): it is an explicit user action, taken
// when the device has settled — the button defers the enumeration
// to a timer when a device arrived or left recently, because
// enumerating while one is mid-arrival or mid-removal crashed the
// app (0.8.7). Opening the dialog (fix20), the dropdown and the
// device assignment (fix21) must NOT use it:
// enumerating while a device was mid-arrival or mid-removal crashed
// the app (0.8.7, fix18/fix19); use
// padRefreshDialogNoScan instead.
func padRefreshDialog() {
	padRefreshDialogMode(true)
}

// padRefreshDialogNoScan rebuilds the dialog from the cached device
// list without enumerating anything. Used by ps4HandleDeviceChange
// (WM_INPUT_DEVICE_CHANGE), by openPadSettingsWindow, by the device
// select box dropdown, and by padAssignSelectedDevice: the assignment
// label is updated from the cache (a removed device shows as
// "未接続"), and the select box keeps its previous entries — a stale
// entry is harmless (selecting it assigns an id that reads as 0,
// i.e. keyboard fallback). The cache itself is kept accurate for DS4s
// (removals prune it, adoptions add to it) and for XInput
// (padCacheSyncXInput on device change), and the list is fully
// re-enumerated only on the 更新 button, an explicit user action.
func padRefreshDialogNoScan() {
	padRefreshDialogMode(false)
}

func padRefreshDialogMode(enumerate bool) {
	if app.padWin == 0 || app.padDevCombo == 0 {
		return
	}
	padBindCancel()
	title := "1P操作設定"
	if app.padDlgPlayer == 2 {
		title = "2P操作設定"
	}
	setText(app.padWin, L(title))
	// Only the player this dialog configures is shown: the other
	// player's row is hidden so the dialog stays readable (0.8.7).
	// The visible row is always at the top (y=10).
	if app.padDlgPlayer == 2 {
		setText(app.padP2Label, fmt.Sprintf("2P: %s", padDisplayName(app.cfg.Pad2, app.cfg.Pad2Name)))
		pSetWindowPos.Call(app.padP2Label, 0, 12, 10, 436, 16, SWP_NOZORDER)
		pShowWindow.Call(app.padP1Label, SW_HIDE)
		pShowWindow.Call(app.padP2Label, SW_SHOW)
	} else {
		setText(app.padP1Label, fmt.Sprintf("1P: %s", padDisplayName(app.cfg.Pad1, app.cfg.Pad1Name)))
		pSetWindowPos.Call(app.padP1Label, 0, 12, 10, 436, 16, SWP_NOZORDER)
		pShowWindow.Call(app.padP2Label, SW_HIDE)
		pShowWindow.Call(app.padP1Label, SW_SHOW)
	}
	// The device list is rebuilt from the cache below. Only a
	// user-initiated refresh re-enumerates (see padRefreshDialog):
	// enumerating here, on a device-change notification, crashed
	// the app while a DS4 was mid-removal/mid-arrival (fix19).
	if enumerate {
		padRefreshDevices(true)
	}
	sendMsg(app.padDevCombo, CB_RESETCONTENT, 0, 0)
	app.padComboDevs = nil
	sendMsg(app.padDevCombo, CB_ADDSTRING, 0, uintptr(unsafe.Pointer(u16(L("キーボードのみ")))))
	app.padComboDevs = append(app.padComboDevs, padDevice{})
	curID := app.cfg.Pad1
	if app.padDlgPlayer == 2 {
		curID = app.cfg.Pad2
	}
	sel := 0
	for _, d := range padCache {
		sendMsg(app.padDevCombo, CB_ADDSTRING, 0, uintptr(unsafe.Pointer(u16(padDeviceComboLabel(d)))))
		app.padComboDevs = append(app.padComboDevs, d)
		if d.id != "" && d.id == curID {
			sel = len(app.padComboDevs) - 1
		}
	}
	sendMsg(app.padDevCombo, CB_SETCURSEL, uintptr(sel), 0)
	padUpdateFuncCombos()
}

// padSelectedDevice returns the device currently chosen in the device
// select box, or false for "keyboard only" (index 0).
func padSelectedDevice() (padDevice, bool) {
	if app.padWin == 0 || app.padDevCombo == 0 {
		return padDevice{}, false
	}
	sel := int(sendMsg(app.padDevCombo, CB_GETCURSEL, 0, 0))
	if sel <= 0 || sel >= len(app.padComboDevs) {
		return padDevice{}, false
	}
	return app.padComboDevs[sel], true
}

// padUpdateFuncCombos rebuilds the 8 function buttons for the
// device currently chosen in the device select box: each button
// shows the source assigned to that function ("POV 上", "ボタン 2",
// "Y軸 上", "未設定" for DirectInput; "D-pad 上", "A", "LB" for
// XInput; "○", "×", "D-pad 上" for DS4 — see padSrcLabelKind).
// The buttons are enabled for any device (fix37: XInput and DS4
// remap the same way DirectInput does); for keyboard-only they
// show the default mapping, disabled. The row being captured shows
// "押下待機中..." instead of its assignment.
func padUpdateFuncCombos() {
	if app.padWin == 0 {
		return
	}
	d, ok := padSelectedDevice()
	kind := padDirectInput
	if ok {
		kind = d.kind
	}
	var m [8]int
	if ok {
		m = padMapForPad(d)
	} else {
		m = defaultPadMap()
	}
	for r := 0; r < 8; r++ {
		btn := app.padFuncButtons[r]
		if btn == 0 {
			continue
		}
		bit := bindOrder[r]
		if app.padBindIdx == bit {
			setText(btn, L("押下待機中..."))
		} else {
			setText(btn, padSrcLabelKind(kind, m[bit]))
		}
		pEnableWindow.Call(btn, boolToUintptr(ok))
	}
	if app.padBindIdx >= 0 {
		return // a capture is in progress: keep its status text
	}
	if !ok {
		setText(app.padStatusLabel, L("キーボードのみ：パッドのボタン割り当てはありません"))
	} else {
		setText(app.padStatusLabel, L("ボタンをクリックして、割り当てたいパッドのボタンを押してください"))
	}
}

// padAssignSelectedDevice assigns the device chosen in the device
// select box to the player the dialog is configuring (or clears the
// assignment for "keyboard only"), saves the config, and refreshes
// the dialog.
func padAssignSelectedDevice() {
	padBindCancel()
	if app.padDlgPlayer == 1 {
		if d, ok := padSelectedDevice(); ok {
			app.cfg.Pad1, app.cfg.Pad1Name = d.id, d.name
			logf("controller: player 1 -> %s (%s)", d.name, d.id)
			showOSD(fmt.Sprintf(L("1P: %s に設定しました"), d.name))
		} else {
			app.cfg.Pad1, app.cfg.Pad1Name = "", ""
			logf("controller: player 1 -> none (keyboard only)")
			showOSD(L("1P: キーボードのみにしました"))
		}
	} else {
		if d, ok := padSelectedDevice(); ok {
			app.cfg.Pad2, app.cfg.Pad2Name = d.id, d.name
			logf("controller: player 2 -> %s (%s)", d.name, d.id)
			showOSD(fmt.Sprintf(L("2P: %s に設定しました"), d.name))
		} else {
			app.cfg.Pad2, app.cfg.Pad2Name = "", ""
			logf("controller: player 2 -> none (keyboard only)")
			showOSD(L("2P: キーボードのみにしました"))
		}
	}
	saveConfig(filepath.Join(app.exeDir, "config.ini"), app.cfg)
	// Rebuild from the cache only (fix21): the assignment just
	// happened, so the device is already in the list — only the
	// "← 1P/2P" labels need updating. Enumerating here crashed the
	// app when a device was selected right after an unplug/replug.
	padRefreshDialogNoScan()
}

// padBindStart begins waiting for a pad button press for the function
// in row r (bit bindOrder[r]) on the currently selected device. The
// function button shows "押下待機中..." and the status shows which
// function is waiting. It is a no-op when no capture can start (no
// device, device unplugged, or a capture already in progress). Any
// physical button can be assigned to any function — a Saturn-style
// pad has no Select button, so Select goes on C or Z, for example.
// DirectInput (0.8.7), XInput and DS4 (fix37) capture the same way;
// only the raw state read and the edge detector differ per kind
// (joyDetectNewPress / xinputDetectNewPress / ps4DetectNewPress,
// driven from pollPad).
func padBindStart(row int) {
	if app.padBindIdx >= 0 || row < 0 || row >= 8 {
		return
	}
	d, ok := padSelectedDevice()
	if !ok {
		return
	}
	// Verify the device still answers and seed the edge detector
	// with the current raw state, so a button already held down is
	// not treated as a new press. The seeding differs per kind.
	joyID := -1
	switch d.kind {
	case padXInput:
		if !padConnected(d.index) {
			setText(app.padStatusLabel, L("機器が見つかりません（再接続して更新してください）"))
			return
		}
		st, ok := xinputReadRaw(d.index)
		if !ok {
			setText(app.padStatusLabel, L("機器が見つかりません（再接続して更新してください）"))
			return
		}
		app.padBindXInput = d.index
		app.padBindPrevXInput = st
	case padDS4:
		// The DS4 must have been adopted (a report has arrived)
		// before a press can be captured.
		slot := ps4SlotByPath(d.path)
		if slot < 0 {
			setText(app.padStatusLabel, L("機器が見つかりません（再接続して更新してください）"))
			return
		}
		app.padBindDS4Slot = slot
		if st, ok := ps4LiveState(slot); ok {
			app.padBindPrevDS4 = st
		} else {
			// No report yet: seed neutral (hat 8, sticks centred)
			// so the first real report cannot look like a press.
			// A zero ps4State would read as hat 0 (up) instead.
			app.padBindPrevDS4 = ps4State{hat: 8, lx: 128, ly: 128, rx: 128, ry: 128}
		}
	default: // padDirectInput
		// Use the WinMM ID captured at enumeration time (d.index):
		// the device the user sees in the list. Resolving by
		// product name (joyIDForName) always returns the first
		// device with that name, so with two same-named devices
		// the second pad could never be captured — presses on it
		// are never detected, and the dialog said
		// "機器が見つかりません" even though the device was
		// connected. Fall back to name lookup only when the stored
		// index is out of range.
		joyID = d.index
		if joyID < 0 || joyID > 15 {
			if kind, arg, ok := parsePadID(d.id); ok {
				switch kind {
				case "dinput":
					var found bool
					joyID, found = joyIDForName(arg)
					if !found {
						setText(app.padStatusLabel, L("機器が見つかりません（再接続して更新してください）"))
						return
					}
				case "dinput-index":
					n, err := strconv.Atoi(arg)
					if err != nil {
						return
					}
					joyID = n
				default:
					return
				}
			} else {
				return
			}
		}
		// Verify the device still answers before starting the capture.
		buttons, pov, x, y, ok := joyReadRaw(joyID)
		if !ok {
			setText(app.padStatusLabel, L("機器が見つかりません（再接続して更新してください）"))
			return
		}
		app.padBindJoyID = joyID
		app.padBindPrevButtons = buttons
		app.padBindPrevPOV = pov
		app.padBindPrevX = x
		app.padBindPrevY = y
	}
	// Rows 0-7 are the Game Boy functions (bit bindOrder[row]).
	bit := bindOrder[row]
	bitName := bindNames[bit]
	app.padBindIdx = bit
	app.padBindRow = row
	app.padBindKind = d.kind
	app.padBindDevice = d.id
	app.padBindDeviceName = d.name
	app.padBindBackup = padMapForPad(d)
	setText(app.padFuncButtons[row], L("押下待機中..."))
	setText(app.padStatusLabel, fmt.Sprintf(L("「%s」のボタン押下待機中...（Escで中止）"), L(bitName)))
}

// padBindCancel ends a button capture without changing the mapping
// (Esc, device change, or dialog close). It only clears the state;
// the caller refreshes the dialog display.
func padBindCancel() {
	if app.padBindIdx < 0 {
		return
	}
	app.padBindIdx = -1
}

// padBindAssign assigns the pressed source to the function being
// captured, saves the config, and ends the capture. It is called from
// the main loop (pollPad) when a new button press is detected on the
// device being remapped. The same source is cleared from any other
// function first, so one button never drives two functions. The base
// is the mapping captured at padBindStart (app.padBindBackup), so a
// second remap in the same dialog session starts from the first
// one's result.
func padBindAssign(src int) {
	if app.padBindIdx < 0 {
		return
	}
	bit := app.padBindIdx
	id := app.padBindDevice
	m := app.padBindBackup
	for i := range m {
		if m[i] == src {
			m[i] = -1
		}
	}
	m[bit] = src
	padMapSet(id, m)
	// Also store under the kind-specific fallback key (fix5 for
	// DirectInput: the product-name identity; fix37 for XInput: the
	// user-index identity; for DS4: the slot identity), so the
	// mapping survives when the stable part of the identity
	// changes next session. For a name identity this is the same key.
	switch app.padBindKind {
	case padDirectInput:
		if name := app.padBindDeviceName; name != "" {
			padMapSet(padIDForDirectInput(padMapName(name)), m)
		}
	case padXInput:
		padMapSet(padIDForXInputIndex(app.padBindXInput), m)
	case padDS4:
		if app.padBindDS4Slot >= 0 {
			padMapSet(padIDForDS4Slot(app.padBindDS4Slot), m)
		}
	}
	saveConfig(filepath.Join(app.exeDir, "config.ini"), app.cfg)
	logf("controller: remap %s bit %d -> source %d", id, bit, src)
	app.padBindIdx = -1
	if app.padWin != 0 {
		padUpdateFuncCombos()
		setText(app.padStatusLabel, fmt.Sprintf(L("「%s」を %s に割り当てました"), L(bindNames[bit]), padSrcLabelKind(app.padBindKind, src)))
	}
	showOSD(fmt.Sprintf(L("「%s」を %s に割り当てました"), L(bindNames[bit]), padSrcLabelKind(app.padBindKind, src)))
}

func padWndProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	defer logPanic("controller settings window")
	switch msg {
	case WM_COMMAND:
		id := loword(wp)
		code := hiword(wp)
		switch {
		case id == idPadDevCombo:
			switch code {
			case CBN_DROPDOWN:
				// Rebuild the list from the cache only (fix21):
				// enumerating here crashed the app when the
				// dropdown was opened right after a device
				// unplug/replug (0.8.7) — the list is kept
				// fresh by the device-change maintenance
				// (DS4 prune/add, XInput sync), and the 更新
				// button below is the explicit full refresh.
				padRefreshDialogNoScan()
				return 0
			case CBN_SELCHANGE:
				padAssignSelectedDevice()
				return 0
			}
		case id >= idPadFuncBase && id < idPadFuncBase+8:
			row := id - idPadFuncBase
			if code == BN_CLICKED {
				// A button, not a select box: clicking it enters
				// "waiting for a button press" (no dropdown to
				// suppress, no list to pick from). The pressed pad
				// button is assigned to this function.
				padBindStart(row)
				return 0
			}
		}
		switch id {
		case idPadRefresh:
			// Re-enumerate only once the device bus is settled
			// (fix22): pressing this right after a DS4 unplug
			// crashed the app, so the button defers the
			// enumeration to a timer when a change is recent.
			padRefreshButton()
			return 0
		case idPadKeyBind:
			// Close the dialog, then start the keyboard bind wizard
			// (the old keyboard bind coexists with the new UI).
			pDestroyWindow.Call(hwnd)
			startKeyBindWizard()
			return 0
		case IDCANCEL:
			pDestroyWindow.Call(hwnd)
			return 0
		}
	case WM_TIMER:
		if wp == padRefreshTimerID {
			// Deferred full refresh (fix22): the 更新 button
			// could not enumerate yet when pressed, so it waits
			// for the device bus to settle. Run it now if the
			// bus is quiet; if another device changed meanwhile,
			// wait out the new settle window instead.
			padRefreshTimerArmed = false
			if app.padWin == 0 {
				return 0
			}
			if !padEnumerateSettled() {
				padRefreshTimerArm()
				return 0
			}
			padRefreshDialog()
			setText(app.padStatusLabel, L("機器の一覧を更新しました"))
			return 0
		}
	case WM_KEYDOWN:
		if wp == 0x1B { // VK_ESCAPE
			if app.padBindIdx >= 0 {
				padBindCancel()
				padUpdateFuncCombos()
				setText(app.padStatusLabel, L("ボタンの割り当てを中止しました"))
				return 0
			}
		}
	case WM_CLOSE:
		pDestroyWindow.Call(hwnd)
		return 0
	case WM_DESTROY:
		if hwnd == app.padWin {
			// Windows destroys the window's timers with it; just
			// drop the flag so a later dialog starts clean.
			padRefreshTimerArmed = false
			padBindCancel()
			app.padWin = 0
			app.padDevCombo = 0
			app.padP1Label = 0
			app.padP2Label = 0
			app.padHint = 0
			app.padStatusLabel = 0
			for i := range app.padFuncButtons {
				app.padFuncButtons[i] = 0
			}
			app.padComboDevs = nil
		}
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, uintptr(msg), wp, lp)
	return r
}
