//go:build windows

// PS4 (DualShock 4) input on the Windows host, via Windows Raw Input HID.
//
// Why Raw Input HID (and not the alternatives):
//   - XInput does not see a DS4 at all (it is not an XInput device). A DS4
//     only appears to XInput through DS4Windows / Steam Input emulation.
//   - DirectInput (dinput8.dll) can read a DS4, but it is a COM API
//     (IDirectInput8, EnumDevices, CreateDevice, SetDataFormat, Acquire,
//     GetDeviceState) — a lot of vtable plumbing from Go, for a legacy API.
//   - Windows.Gaming.Input (WinRT) knows PS4 pads natively, but driving
//     WinRT activation + COM interfaces from Go's syscall package is
//     impractical without a binding library.
//   - A Go HID library would be a new dependency, and the common one
//     (karalabe/hid) needs cgo — this host builds with CGO_ENABLED=0.
//   - SDL2 would need SDL2.dll bundled just for input; the host uses raw
//     Win32 everywhere else.
// Raw Input HID needs only system DLLs (user32 + hid + setupapi), no COM,
// no driver, no third-party software: a stock Windows 10/11 exposes a
// DS4 as a HID game pad ("Wireless Controller"), and WM_INPUT delivers
// its reports through the message pump this host already runs.
//
// Wiring: ps4Init (called once after createWindow) enumerates HID devices
// for Sony VID 0x054C / PID 0x05C4 (v1) or 0x09CC (v2), logs what it finds,
// and registers for Raw Input (usage page 1, usages 4/5 = joystick/game
// pad, RIDEV_INPUTSINK so reports arrive even when unfocused). wndProc
// forwards WM_INPUT to ps4HandleInput and WM_INPUT_DEVICE_CHANGE to
// ps4HandleDeviceChange. The unified controller selection (padselect.go,
// v0.7.0) assigns a DS4 to a player by HID path; pollPad reads that
// player's DS4 through ps4PadKeysForPath (slot 0 -> 1P, slot 1 -> 2P was
// the old fixed mapping). Turbo is host-side (see ps4parse.go); the
// core is untouched.
//
// Detection has two independent paths, so a failure in one does not
// disable the other:
//   - ps4Scan (SetupDi + HidD_GetAttributes) at startup, for logging.
//     It is never called on the plug/unplug hot paths (fix19):
//     enumerating while a device is mid-arrival/mid-removal crashed
//     the app.
//   - ps4Adopt on the first WM_INPUT from an unknown device, checking
//     VID/PID via GetRawInputDeviceInfo — this is the path that actually
//     assigns slots, so a DS4 plugged in at any time works even if the
//     SetupDi scan could not open it (e.g. exclusive access elsewhere).

package main

import (
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	ps4VendorID  = 0x054C
	ps4ProductV1 = 0x05C4
	ps4ProductV2 = 0x09CC
	// ps4ProductWA is the DualShock 4 USB wireless adapter (0x0BA0).
	// etc_ver accepted it; the mainline scan does too, so adapter
	// users keep tilt in 0.8.1.
	ps4ProductWA = 0x0BA0
	ps4MaxPads   = 4 // up to 4 DS4s can be adopted (1P/2P use at most 2; the rest stay listed)
	// A slot with no report for this long is treated as disconnected, so
	// a missed removal cannot leave a button stuck down. A live DS4
	// reports at ~250 Hz, so 1 s is generous.
	ps4StaleAfter = time.Second
)

type ps4Device struct {
	hDevice  uintptr // Raw Input device handle (0 = slot empty)
	path     string  // HID device path, for matching on re-enumeration
	state    ps4State
	hasState bool
	lastSeen time.Time
}

type ps4Manager struct {
	devs      [ps4MaxPads]ps4Device
	turboTick uint32
	known     map[uintptr]int // hDevice -> slot index, or -1 = not a DS4
	// Diagnostics for the input path (v0.7.2, all one-time per key so
	// the 250 Hz report stream and the 60 Hz poll cannot spam the log):
	lookupLogged map[string]bool  // paths already logged by ps4PadKeysForPath (success or failure)
	flowLogged   map[string]bool  // paths already logged as delivering nonzero keys
	reportLogged [ps4MaxPads]bool // slots already logged as storing a report after adoption
}

var ps4mgr = ps4Manager{
	known:        make(map[uintptr]int),
	lookupLogged: make(map[string]bool),
	flowLogged:   make(map[string]bool),
}

// guid mirrors the Win32 GUID layout.
type guid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

// hidGUID is GUID_DEVINTERFACE_HID
// {4D1E55B2-F16F-11CF-88CB-001111000030}.
var hidGUID = guid{0x4D1E55B2, 0xF16F, 0x11CF, [8]byte{0x88, 0xCB, 0x00, 0x11, 0x11, 0x00, 0x00, 0x30}}

// spDeviceInterfaceData mirrors SP_DEVICE_INTERFACE_DATA (32 bytes on 64-bit).
type spDeviceInterfaceData struct {
	cbSize             uint32
	interfaceClassGUID [16]byte
	flags              uint32
	reserved           uintptr
}

// ps4Scan enumerates HID devices and returns the device paths of DS4s
// (VID 0x054C, PID 0x05C4/0x09CC/0x0BA0). Best effort: any failure returns what
// was found so far (possibly empty) and logs the reason.
func ps4Scan() []string {
	const digcfPresent = 0x02
	const digcfDeviceInterface = 0x10
	h, _, _ := pSetupDiGetClassDevsW.Call(
		uintptr(unsafe.Pointer(&hidGUID)), 0, 0,
		digcfPresent|digcfDeviceInterface)
	if h == ^uintptr(0) {
		logf("PS4: SetupDiGetClassDevs failed")
		return nil
	}
	defer pSetupDiDestroyDeviceInfoList.Call(h)

	var found []string
	for i := uint32(0); ; i++ {
		var idata spDeviceInterfaceData
		idata.cbSize = uint32(unsafe.Sizeof(idata))
		ok, _, _ := pSetupDiEnumDeviceInterfaces.Call(h, 0,
			uintptr(unsafe.Pointer(&hidGUID)), uintptr(i),
			uintptr(unsafe.Pointer(&idata)))
		if ok == 0 {
			break
		}
		var reqSize uint32
		pSetupDiGetDeviceInterfaceDetailW.Call(h,
			uintptr(unsafe.Pointer(&idata)), 0, 0,
			uintptr(unsafe.Pointer(&reqSize)), 0)
		if reqSize < 8 {
			continue
		}
		buf := make([]byte, reqSize)
		// SP_DEVICE_INTERFACE_DETAIL_DATA_W.cbSize is 8 on 64-bit;
		// the path (UTF-16) starts at offset 4.
		*(*uint32)(unsafe.Pointer(&buf[0])) = 8
		ok, _, _ = pSetupDiGetDeviceInterfaceDetailW.Call(h,
			uintptr(unsafe.Pointer(&idata)),
			uintptr(unsafe.Pointer(&buf[0])), uintptr(reqSize), 0, 0)
		if ok == 0 {
			continue
		}
		n := (len(buf) - 4) / 2
		path := syscall.UTF16ToString((*[1 << 15]uint16)(unsafe.Pointer(&buf[4]))[:n])
		if path == "" {
			continue
		}
		if ps4IsDS4(path) {
			found = append(found, path)
		}
	}
	return found
}

// ps4Attributes opens a HID device path and returns its VID/PID
// (HidD_GetAttributes). The handle is closed immediately; Raw Input,
// not this handle, delivers the reports.
func ps4Attributes(path string) (vid, pid uint16, ok bool) {
	pathPtr, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, 0, false
	}
	const genericRead = 0x80000000
	const genericWrite = 0x40000000
	const fileShareRead = 0x00000001
	const fileShareWrite = 0x00000002
	const openExisting = 3
	handle, _, _ := pCreateFileW.Call(
		uintptr(unsafe.Pointer(pathPtr)),
		genericRead|genericWrite, fileShareRead|fileShareWrite, 0, openExisting, 0, 0)
	if handle == ^uintptr(0) {
		return 0, 0, false
	}
	defer pCloseHandle.Call(handle)
	// HIDD_ATTRIBUTES: Size(4) + VendorID(2) + ProductID(2) +
	// VersionNumber(2), padded to 12 bytes.
	type hidAttributes struct {
		Size          uint32
		VendorID      uint16
		ProductID     uint16
		VersionNumber uint16
	}
	attrs := hidAttributes{Size: 12}
	ok2, _, _ := pHidD_GetAttributes.Call(handle, uintptr(unsafe.Pointer(&attrs)))
	if ok2 == 0 {
		return 0, 0, false
	}
	return attrs.VendorID, attrs.ProductID, true
}

// ps4IsDS4 opens a HID device path and reports whether it is a DS4
// (Sony VID 0x054C, PID 0x05C4/0x09CC/0x0BA0). The handle is closed immediately;
// Raw Input, not this handle, delivers the reports.
func ps4IsDS4(path string) bool {
	vid, pid, ok := ps4Attributes(path)
	return ok && vid == ps4VendorID &&
		(pid == ps4ProductV1 || pid == ps4ProductV2 || pid == ps4ProductWA)
}

// ps4Init registers this window for DS4 Raw Input and logs any DS4s
// already connected. Safe to call even when no DS4 exists; a failure to
// register only disables PS4 input (XInput/keyboard keep working).
func ps4Init(hwnd uintptr) {
	found := ps4Scan()
	if len(found) == 0 {
		logf("PS4: no DualShock 4 found at startup")
	}
	for _, p := range found {
		logf("PS4: found DualShock 4: %s", p)
	}
	devs := []rawInputDevice{
		// RIDEV_DEVNOTIFY (v0.7.1): without it WM_INPUT_DEVICE_CHANGE
		// is never delivered, so hot-plug (ps4HandleDeviceChange)
		// never runs and a replugged DS4 is never noticed. v0.7.0
		// registered RIDEV_INPUTSINK only, which is why the
		// replug test (2026-12-03 15:16) changed nothing.
		{UsagePage: 1, Usage: 4, Flags: RIDEV_INPUTSINK | RIDEV_DEVNOTIFY, HwndTarget: hwnd},
		{UsagePage: 1, Usage: 5, Flags: RIDEV_INPUTSINK | RIDEV_DEVNOTIFY, HwndTarget: hwnd},
	}
	ok, _, _ := pRegisterRawInputDevices.Call(
		uintptr(unsafe.Pointer(&devs[0])), uintptr(len(devs)),
		uintptr(unsafe.Sizeof(devs[0])))
	if ok == 0 {
		logf("PS4: RegisterRawInputDevices failed; PS4 input disabled")
		return
	}
	logf("PS4: Raw Input registered (joystick/game pad, input sink)")
}

// ps4Adopt checks a Raw Input device handle: if it is a DS4 it takes a
// free slot (and records its HID path), otherwise it is remembered as
// "not a DS4" so later reports from it are ignored cheaply. Returns the
// slot index, or -1.
//
// Diagnostic logging (v0.6.2): every failure path logs its reason, once
// per device (a failed device is recorded as known=-1, so it is not
// re-checked). Together with the first-WM_INPUT log in ps4HandleInput,
// this distinguishes "no WM_INPUT arrives" (no log at all) from
// "WM_INPUT arrives but adoption fails" (a failure reason is logged).
func ps4Adopt(hDevice uintptr) int {
	// RIDI_DEVICEINFO gives VID/PID for HID devices. RID_DEVICE_INFO is
	// 32 bytes (cbSize + dwType + the 24-byte keyboard union member).
	// The call follows the reference pattern (Chromium, Steam): query
	// the required size with pData NULL first, then call with an
	// exactly-sized buffer. v0.7.1 passed a 64-byte buffer with
	// *pcbSize=64 and got ERROR_INVALID_PARAMETER (87) on this system
	// while the same handle worked for RIDI_DEVICENAME; whether the
	// size was the cause is unconfirmed (not reproducible in this VM),
	// so the call now matches the reference implementations and the
	// DEVICENAME fallback still covers any failure.
	var size uint32
	n0, _, lastErr0 := pGetRawInputDeviceInfoW.Call(hDevice, RIDI_DEVICEINFO, 0,
		uintptr(unsafe.Pointer(&size)))
	if n0 != 0 || size == 0 || size > 64 {
		// pData NULL must return 0 with *pcbSize = required size.
		// Anything else: fall back with this call's error code.
		return ps4AdoptFallback(hDevice, lastErr0)
	}
	info := make([]byte, size)
	*(*uint32)(unsafe.Pointer(&info[0])) = 32 // sizeof(RID_DEVICE_INFO)
	n, _, lastErr := pGetRawInputDeviceInfoW.Call(hDevice, RIDI_DEVICEINFO,
		uintptr(unsafe.Pointer(&info[0])), uintptr(unsafe.Pointer(&size)))
	// GetRawInputDeviceInfoW returns a UINT (32 bit): (UINT)-1 on
	// failure. On 64-bit Windows that arrives zero-extended
	// (0x00000000FFFFFFFF), so comparing against ^uintptr(0)
	// (0xFFFFFFFFFFFFFFFF) never matches — the old check silently let
	// failures through and the zero-initialised info buffer was then
	// read as dwType 0 ("not HID (type 0)"). Compare the low 32 bits.
	// The error code comes from Call's 3rd return value (lastErr),
	// captured immediately: v0.7.0 fetched it with a separate
	// GetLastError call and got 0 (ERROR_SUCCESS) on a real failure,
	// because the LazyProc resolution in between clears the thread's
	// last error. lastErr is the only reliable code.
	if n == 0 || uint32(n) == 0xFFFFFFFF {
		// DEVICEINFO failed; the caller already confirmed this device
		// sends DS4-format reports, so try the other identification
		// path (DEVICENAME) instead of giving up here.
		return ps4AdoptFallback(hDevice, lastErr)
	}
	dwType := *(*uint32)(unsafe.Pointer(&info[4]))
	if dwType != RIM_TYPEHID {
		logf("PS4: adopt failed for device %#x: not HID (type %d)", hDevice, dwType)
		ps4mgr.known[hDevice] = -1
		return -1
	}
	// RID_DEVICE_INFO_HID: dwVendorId at offset 8, dwProductId at 12.
	vid := *(*uint32)(unsafe.Pointer(&info[8]))
	pid := *(*uint32)(unsafe.Pointer(&info[12]))
	if vid != ps4VendorID || (pid != ps4ProductV1 && pid != ps4ProductV2 && pid != ps4ProductWA) {
		logf("PS4: adopt failed for device %#x: not a DS4 (VID %04X PID %04X)", hDevice, vid, pid)
		ps4mgr.known[hDevice] = -1
		return -1
	}
	// The path is the stable identity the player reads by
	// (ps4SlotByPath); without it an adopted DS4 is unreachable.
	// DEVICENAME can fail independently of DEVICEINFO. When it does
	// the slot is still claimed with an empty path (the log below
	// says so); the pad is adopted but unreachable until it is
	// replugged. A SetupDi scan fallback used to live here, but
	// enumerating on the WM_INPUT adoption path is the same hazard
	// as on the device-change path (fix19): the query fails exactly
	// when the device is mid-arrival/mid-removal.
	path := ps4DevicePath(hDevice)
	if path == "" {
		logf("PS4: DualShock 4 (PID %04X) adopted but path unknown; input may not reach the player", pid)
	}
	if slot := ps4ClaimSlot(hDevice, path); slot >= 0 {
		logf("PS4: DualShock 4 connected (slot %d, PID %04X)", slot, pid)
		return slot
	}
	// No free slot (already 2 DS4s); remember it so we do not re-check.
	logf("PS4: adopt failed for device %#x: no free slot (PID %04X)", hDevice, pid)
	ps4mgr.known[hDevice] = -1
	return -1
}

// ps4ClaimSlot takes the first free DS4 slot for hDevice, records its
// HID path, and marks the handle known. Returns the slot, or -1 when
// no slot is free. The path is stored normalised (lowercase): the
// DEVICENAME fallback hands us the uppercase form
// (\\?\HID#VID_054C&PID_05C4#...) while the player's assignment holds
// the lowercase SetupDi form, and an exact comparison would never
// match (v0.7.1: adopted + assigned, but no input reached the game).
func ps4ClaimSlot(hDevice uintptr, path string) int {
	for i := 0; i < ps4MaxPads; i++ {
		if ps4mgr.devs[i].hDevice == 0 {
			ps4mgr.devs[i].hDevice = hDevice
			ps4mgr.devs[i].path = normalizePadPath(path)
			ps4mgr.known[hDevice] = i
			// Record the adopted pad in the cached device list
			// (fix20) so the dialog shows it without
			// enumerating: the path and PID are known here.
			padCacheNoteDS4(path)
			return i
		}
	}
	return -1
}

// ps4VIDPIDFromPath parses VID/PID from a HID device path
// (\\?\hid#vid_054c&pid_05c4#...). ok is false when the path has no
// vid_/pid_ fields.
func ps4VIDPIDFromPath(path string) (vid, pid uint16, ok bool) {
	lower := strings.ToLower(path)
	vi := strings.Index(lower, "vid_")
	pi := strings.Index(lower, "pid_")
	if vi < 0 || pi < 0 || vi+8 > len(lower) || pi+8 > len(lower) {
		return 0, 0, false
	}
	v, err1 := strconv.ParseUint(lower[vi+4:vi+8], 16, 16)
	p, err2 := strconv.ParseUint(lower[pi+4:pi+8], 16, 16)
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return uint16(v), uint16(p), true
}

// ps4AdoptFallback runs when GetRawInputDeviceInfoW(RIDI_DEVICEINFO)
// fails. The caller (ps4HandleInput) already confirmed this device
// sends DS4-format reports, so identification is worth retrying by
// the DEVICENAME path instead of giving up. A SetupDi scan fallback
// used to live here too, but enumerating on the WM_INPUT adoption
// path is the same hazard as on the device-change path (fix19): the
// query fails exactly when the device is mid-arrival/mid-removal.
// When both queries fail the device is remembered as not a DS4; a
// replug retries it (arrival forgets failed adoptions).
//
// The true error code (Call's lastErr, not a separate GetLastError)
// is logged so the failure cause is visible.
func ps4AdoptFallback(hDevice uintptr, lastErr error) int {
	var code uint32
	if e, ok := lastErr.(syscall.Errno); ok {
		code = uint32(e)
	}
	// Fallback: DEVICENAME path -> VID/PID.
	if path := ps4DevicePath(hDevice); path != "" {
		if vid, pid, ok := ps4VIDPIDFromPath(path); ok && vid == ps4VendorID && (pid == ps4ProductV1 || pid == ps4ProductV2 || pid == ps4ProductWA) {
			if slot := ps4ClaimSlot(hDevice, path); slot >= 0 {
				logf("PS4: DualShock 4 connected (slot %d, PID %04X) [DEVICEINFO failed GetLastError=%d; adopted via DEVICENAME]", slot, pid, code)
				return slot
			}
			logf("PS4: adopt failed for device %#x: no free slot (PID %04X)", hDevice, pid)
			ps4mgr.known[hDevice] = -1
			return -1
		}
		// A path was returned but it is not a DS4. This should not
		// happen (the caller confirmed a DS4-format report); treat
		// it as not a DS4 rather than adopting the wrong device.
		logf("PS4: adopt failed for device %#x: DEVICENAME path is not a DS4 (%s)", hDevice, path)
		ps4mgr.known[hDevice] = -1
		return -1
	}
	logf("PS4: adopt failed for device %#x: GetRawInputDeviceInfo failed (GetLastError=%d)", hDevice, code)
	ps4mgr.known[hDevice] = -1
	return -1
}

// ps4DevicePath returns the HID device path (\\?\HID#VID_054C...) for a
// Raw Input device handle, or "" on failure.
func ps4DevicePath(hDevice uintptr) string {
	var size uint32
	_, _, _ = pGetRawInputDeviceInfoW.Call(hDevice, RIDI_DEVICENAME, 0,
		uintptr(unsafe.Pointer(&size)))
	if size == 0 || size > 512 {
		return ""
	}
	buf := make([]uint16, size)
	n, _, _ := pGetRawInputDeviceInfoW.Call(hDevice, RIDI_DEVICENAME,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	// UINT return: (UINT)-1 is 0x00000000FFFFFFFF on 64-bit, not
	// ^uintptr(0) (see ps4Adopt).
	if n == 0 || uint32(n) == 0xFFFFFFFF {
		return ""
	}
	return syscall.UTF16ToString(buf)
}

// ps4HandleInput processes one WM_INPUT message (lParam = HRAWINPUT).
// It ignores non-HID input, adopts unknown DS4 devices (VID/PID check
// via GetRawInputDeviceInfo), and stores the latest report in the
// device's slot. RAWINPUT is 24-byte header + 8-byte HID header +
// the report bytes.
//
// An unknown device is only adopted after its report parses as a DS4
// report (v0.7.1): the report format is the discriminator. Without
// this, a non-DS4 HID device (e.g. an XInput pad's HID interface)
// could be adopted as the DS4, consuming the DS4's path and blocking
// the real DS4.
func ps4HandleInput(lParam uintptr) {
	var size uint32
	_, _, _ = pGetRawInputData.Call(lParam, RID_INPUT, 0,
		uintptr(unsafe.Pointer(&size)), 24)
	if size == 0 || size > 4096 {
		return
	}
	buf := make([]byte, size)
	n, _, _ := pGetRawInputData.Call(lParam, RID_INPUT,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 24)
	// UINT return: compare the low 32 bits against (UINT)-1 (see
	// ps4Adopt). The uint32(n) != size check already caught this, but
	// the explicit check documents the failure mode.
	if n == 0 || uint32(n) == 0xFFFFFFFF || uint32(n) != size {
		return
	}
	if len(buf) < 32 {
		return
	}
	dwType := *(*uint32)(unsafe.Pointer(&buf[0]))
	if dwType != RIM_TYPEHID {
		return
	}
	hDevice := *(*uintptr)(unsafe.Pointer(&buf[8]))
	dwSizeHid := *(*uint32)(unsafe.Pointer(&buf[24]))
	dwCount := *(*uint32)(unsafe.Pointer(&buf[28]))
	if dwCount < 1 || dwSizeHid == 0 || 32+dwSizeHid > uint32(len(buf)) {
		return
	}
	report := buf[32 : 32+dwSizeHid]
	slot, ok := ps4mgr.known[hDevice]
	if !ok {
		// Diagnostic (v0.6.2): log the first WM_INPUT from an unknown
		// HID device, with its handle and type. A live DS4 reports at
		// ~250 Hz, so this must stay a one-time log per device: the
		// adoption below records the device as known either way, so
		// later reports take the cheap path and never log again.
		// If this line never appears, WM_INPUT is not reaching the
		// app at all; if it appears without a "connected" line, the
		// adoption failure reason logged by ps4Adopt is the next clue.
		logf("PS4: WM_INPUT from HID device %#x (type %d)", hDevice, dwType)
		// Only a device that sends a DS4-format report is a DS4
		// candidate. Anything else is remembered as "not a DS4"
		// and ignored cheaply from here on.
		st, okParse := parseDS4Report(report)
		if !okParse {
			ps4mgr.known[hDevice] = -1
			return
		}
		slot = ps4Adopt(hDevice)
		if slot < 0 {
			return
		}
		dev := &ps4mgr.devs[slot]
		dev.state = st
		dev.hasState = true
		dev.lastSeen = time.Now()
		return
	}
	if slot < 0 || slot >= ps4MaxPads {
		return
	}
	st, ok := parseDS4Report(report)
	if !ok {
		return
	}
	dev := &ps4mgr.devs[slot]
	dev.state = st
	dev.hasState = true
	dev.lastSeen = time.Now()
	// Diagnostic (v0.7.2, once per slot): a report stored after
	// adoption proves WM_INPUT keeps arriving and the slot keeps
	// receiving input — the "reports stop after adoption" hypothesis
	// is then ruled out, and a missing input must be downstream
	// (path lookup / pollPad).
	if !ps4mgr.reportLogged[slot] {
		ps4mgr.reportLogged[slot] = true
		logf("PS4: report stored in slot %d", slot)
	}
}

// ps4HandleDeviceChange runs on WM_INPUT_DEVICE_CHANGE (wParam is
// GIDC_ARRIVAL=1 or GIDC_REMOVAL=2, lParam is the Raw Input device
// handle). On removal it clears the slot of that device, so a
// removed pad cannot leave a button stuck down. (The 1 s staleness
// check in ps4PadKeys is the second line of defence.) It also
// refreshes the unified controller dialog, so an arriving/leaving
// DS4 appears in the selection dialog.
//
// The removed device is identified by its handle (lParam), not by
// re-scanning: re-enumerating HID/WinMM devices while one is
// mid-removal crashed the app (0.8.7, DS4 unplugged during play),
// and a scan is not needed — the message names the device. The
// cached device list is maintained surgically instead: removals
// prune it (padCacheRemoveDS4 below) and adoptions add to it
// (padCacheNoteDS4 in ps4ClaimSlot), so the dialog still shows the
// devices that are actually connected even though nothing here
// enumerates.
//
// The dialog refresh here must not enumerate either (fix19): the
// old handler called padRefreshDialog, which re-enumerates whenever
// the dialog is open — the same crash, one call deeper. A DS4
// unplug/replug cycle with the operation-settings dialog open
// crashed the app after fix18 because every device change triggered
// a full SetupDi/ps4Scan enumeration. padRefreshDialogNoScan only
// rebuilds the dialog from the cached list; the list itself is
// maintained surgically (DS4 prune/add, XInput sync by
// XInputGetState) and re-enumerated only on the dialog's 更新 button
// (fix20: dialog open no longer enumerates; fix21: the dropdown and
// the device assignment no longer enumerate either; fix22: the
// 更新 button itself defers its enumeration until the bus has
// been quiet for padEnumerateSettle).
func ps4HandleDeviceChange(wParam, lParam uintptr) {
	if wParam != GIDC_ARRIVAL && wParam != GIDC_REMOVAL {
		return
	}
	// Record the change (fix22): a full enumeration is unsafe until
	// the bus has been quiet for padEnumerateSettle, so the dialog's
	// 更新 button defers its enumeration when a change is recent.
	// Stamp every arrival/removal, even of a handle with no slot:
	// the PnP tree is in flux either way.
	padLastDeviceChangeAt = time.Now()
	if wParam == GIDC_ARRIVAL {
		// A device that failed adoption is recorded as known=-1 and
		// never retried in-session. A (re)plug is a new chance, so
		// forget failures and let the next WM_INPUT retry adoption.
		// (v0.7.0 also never received this message at all: without
		// RIDEV_DEVNOTIFY, WM_INPUT_DEVICE_CHANGE is not delivered.)
		for h, slot := range ps4mgr.known {
			if slot < 0 {
				delete(ps4mgr.known, h)
			}
		}
	} else {
		// Removal: clear exactly the slot this handle belongs to.
		// lParam is the Raw Input device handle, the same value
		// WM_INPUT delivers in RAWINPUTHEADER.hDevice and the one
		// stored in the slot at adoption. A handle that was never
		// adopted (or already cleared) matches nothing and is
		// ignored; the staleness check covers any missed removal.
		for i := range ps4mgr.devs {
			d := &ps4mgr.devs[i]
			if d.hDevice != 0 && d.hDevice == lParam {
				logf("PS4: DualShock 4 removed (slot %d)", i)
				removedPath := d.path
				delete(ps4mgr.known, d.hDevice)
				*d = ps4Device{}
				// Drop the removed pad from the cached device
				// list (fix20) so the dialog no longer lists
				// it; the path is known from the slot, no
				// scan is needed.
				padCacheRemoveDS4(removedPath)
				break
			}
		}
	}
	// Keep the XInput entries in step too (fix21): an Xbox
	// controller's arrival/removal also delivers this notification
	// (it is an HID game pad), and XInputGetState alone — no
	// enumeration — is enough to know which indices are live, so a
	// newly plugged XInput controller appears in the dialog and a
	// removed one disappears without ever enumerating.
	padCacheSyncXInput()
	// No enumeration here: padRefreshDialog would re-enumerate
	// whenever the dialog is open (fix19, see above).
	padRefreshDialogNoScan()
}

// ps4Tick advances the turbo counter. Call once per pollPad (once per
// frame), matching gb-from-scratch's once-per-poll increment, so turbo
// toggles at ~10 Hz at 60 fps.
func ps4Tick() {
	ps4mgr.turboTick++
}

// ps4SlotByPath returns the adopted slot for a DS4 HID path, or -1
// when that device has not reported (and been adopted) yet. Slots are
// assigned in first-report order by ps4Adopt; the path is the stable
// identity the unified controller selection assigns by. The
// comparison is normalised (lowercase): the slot stores the
// DEVICENAME form (uppercase) while the assignment holds the SetupDi
// form (lowercase) — see normalizePadPath (v0.7.2).
func ps4SlotByPath(path string) int {
	if path == "" {
		return -1
	}
	want := normalizePadPath(path)
	for i := range ps4mgr.devs {
		if ps4mgr.devs[i].hDevice != 0 && ps4mgr.devs[i].path == want {
			return i
		}
	}
	return -1
}

// ps4PadKeysForPath returns the Game Boy button bits for the DS4 with
// the given HID path, or 0 when it is not adopted yet (no WM_INPUT has
// arrived) or its last report is stale. This is the per-player DS4
// read for the unified controller selection (v0.7.0): a player reads
// the DS4 assigned to them by path, not a fixed slot.
//
// Diagnostics (v0.7.2, one-time per path): a failed lookup logs the
// looked-up path together with every adopted slot's path, so a path
// mismatch is visible in the log instead of silently reading 0; a
// successful lookup logs once; the first nonzero keys log once, which
// proves end-to-end that input reaches the player.
func ps4PadKeysForPath(path string) uint32 {
	slot := ps4SlotByPath(path)
	if slot < 0 {
		if !ps4mgr.lookupLogged[path] {
			ps4mgr.lookupLogged[path] = true
			var slots string
			any := false
			for i := range ps4mgr.devs {
				if ps4mgr.devs[i].hDevice != 0 {
					if any {
						slots += ", "
					}
					slots += "slot " + strconv.Itoa(i) + ": " + ps4mgr.devs[i].path
					any = true
				}
			}
			if !any {
				slots = "no slots adopted"
			}
			logf("PS4: input lookup: no slot for path %s (%s)", path, slots)
		}
		return 0
	}
	if !ps4mgr.lookupLogged[path] {
		ps4mgr.lookupLogged[path] = true
		logf("PS4: input lookup: path %s -> slot %d", path, slot)
	}
	keys := ps4PadKeys(slot)
	if keys != 0 && !ps4mgr.flowLogged[path] {
		ps4mgr.flowLogged[path] = true
		logf("PS4: input flowing from slot %d (path %s)", slot, path)
	}
	return keys
}

// ps4AccelForPath returns the latest accelerometer reading (raw int16
// values, 8192 ~= 1g) and touchpad state for the DS4 with the given HID
// path, or ok=false when it is not adopted yet, its last report is
// stale, or its last report carried no accelerometer data (a Bluetooth
// DS4 sends short reports without acceleration; treating those as
// "acceleration 0" would silently disable tilt and block the XInput
// fallback, so they report "no tilt source" instead). This is the tilt
// source for cartridge extensions (cart API v1): it reads the same Raw
// Input report the buttons already use, so the device is never opened
// twice.
func ps4AccelForPath(path string) (ax, ay, az int, touch bool, ok bool) {
	slot := ps4SlotByPath(path)
	if slot < 0 {
		return 0, 0, 0, false, false
	}
	d := &ps4mgr.devs[slot]
	if d.hDevice == 0 || !d.hasState {
		return 0, 0, 0, false, false
	}
	if time.Since(d.lastSeen) > ps4StaleAfter {
		return 0, 0, 0, false, false
	}
	if !d.state.hasAccel {
		return 0, 0, 0, false, false
	}
	return d.state.ax, d.state.ay, d.state.az, d.state.touch, true
}

// ps4NoAccelDS4 reports whether a DS4 is adopted (fresh report) but no
// adopted DS4 carries accelerometer data — a Bluetooth DS4, whose short
// reports have no acceleration. The calibration window uses it to tell
// the user to connect via USB instead of saying the DS4 is missing.
func ps4NoAccelDS4() bool {
	any := false
	for i := range ps4mgr.devs {
		d := &ps4mgr.devs[i]
		if d.hDevice == 0 || !d.hasState {
			continue
		}
		if time.Since(d.lastSeen) > ps4StaleAfter {
			continue
		}
		any = true
		if d.state.hasAccel {
			return false
		}
	}
	return any
}

// ps4PadKeys returns the Game Boy button bits for a DS4 slot, or 0 when
// the slot is empty or its last report is stale. A held R2 also sets
// app.fastHold, like the XInput right trigger. There is no PS4 on/off
// gate here: the unified controller selection (v0.7.0) assigns a DS4
// to a player, and only assigned players call this.
// ps4LiveState returns the latest live report for a DS4 slot, or
// false when the slot is empty, has never reported, or its last
// report is stale (fix37: the remap capture and the mapped read
// path need the raw state, not the fixed mapping).
func ps4LiveState(slot int) (ps4State, bool) {
	if slot < 0 || slot >= ps4MaxPads {
		return ps4State{}, false
	}
	d := &ps4mgr.devs[slot]
	if d.hDevice == 0 || !d.hasState {
		return ps4State{}, false
	}
	if time.Since(d.lastSeen) > ps4StaleAfter {
		return ps4State{}, false
	}
	return d.state, true
}

// ps4PadKeysMapped returns the Game Boy button bits for the DS4 with
// the given HID path through its stored remap when one exists, else
// the legacy fixed mapping (ps4PadKeysForPath). A device with no
// stored mapping behaves exactly as before fix37 (including turbo
// A/B and R2 fast-forward).
func ps4PadKeysMapped(path string) uint32 {
	slot := ps4SlotByPath(path)
	if slot < 0 {
		return ps4PadKeysForPath(path)
	}
	d := padDevice{kind: padDS4, path: path, id: padIDForDS4(path)}
	if m, ok := padMapLookupForPad(d); ok {
		st, ok := ps4LiveState(slot)
		if !ok {
			return 0
		}
		k, ff := ps4MapApply(m, st)
		if ff {
			app.fastHold = true
		}
		if k != 0 && !ps4mgr.flowLogged[path] {
			ps4mgr.flowLogged[path] = true
			logf("PS4: input flowing from slot %d (path %s, remapped)", slot, path)
		}
		return k
	}
	return ps4PadKeysForPath(path)
}
func ps4PadKeys(slot int) uint32 {
	if slot < 0 || slot >= ps4MaxPads {
		return 0
	}
	d := &ps4mgr.devs[slot]
	if d.hDevice == 0 || !d.hasState {
		return 0
	}
	if time.Since(d.lastSeen) > ps4StaleAfter {
		return 0
	}
	bits, ff := ps4Bits(d.state, ps4mgr.turboTick)
	if ff {
		app.fastHold = true
	}
	return bits
}
