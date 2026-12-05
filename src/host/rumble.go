//go:build windows

// MBC5 rumble -> controller vibration (v0.7.9, three levels).
//
// A rumble cartridge (MBC5+RUMBLE, header $0147 = 0x1C/0x1D/0x1E, e.g.
// Pokemon Pinball) drives a small motor in the cartridge through bit 3
// of the RAM bank register. The core exposes that motor state through
// emu_rumble_active (gb.c); this file maps it to the 1P controller's
// vibration motors, so the rumble can be felt on a PC that has no
// cartridge motor.
//
//   - DualShock 4 (USB only): HID output report 0x05, sent with
//     WriteFile on an overlapped handle (see ds4SendRumbleUSB).
//     HidD_SetOutputReport was used up to v0.7.16 and is kept only as
//     a fallback for other devices: it sends the report as a USB
//     control transfer (SET_REPORT), which the DS4 ignores — the DS4
//     expects output report 0x05 on its interrupt OUT endpoint
//     (0x03). The control transfer is ACKed at USB level, so
//     HidD_SetOutputReport returned TRUE every time while the DS4
//     stayed still (proved by the v0.7.16 diagnostic logs: "sent"
//     on every level change, zero vibration).
//   - Xbox controller (XInput): XInputSetState with an
//     XINPUT_VIBRATION struct (wLeftMotorSpeed / wRightMotorSpeed).
//
// USB output report (documented, not guessed):
//   - Chromium dualshock4_controller.cc SetVibrationUsb and the Linux
//     hid-sony driver: report ID 0x05, 32 bytes. [0]=0x05, [1]=0x01
//     (motors only, do not touch LEDs), [4]=small (high-frequency)
//     motor 0-255, [5]=large (low-frequency) motor 0-255, rest 0.
//     The layout is identical to Chromium's and is NOT changed by
//     the v0.7.17 send-method switch (the layout was never the
//     problem). Linux uses [1]=0xFF; Chromium treats 0x01 as
//     sufficient, so 0x01 stays. If WriteFile still does not
//     vibrate, [1]=0xFF is the next experiment — not tried here.
//   - Send method (v0.7.17, documented, not guessed):
//     WriteFile on a handle opened with FILE_FLAG_OVERLAPPED goes
//     to the interrupt OUT endpoint when the device has one;
//     HidD_SetOutputReport always uses the control-transfer
//     Set_Report (Jan Axelson, HID FAQ, http://janaxelson.com/hidfaq.htm).
//     Microsoft Learn, "Sending HID Reports"
//     (https://learn.microsoft.com/windows-hardware/drivers/hid/sending-hid-reports-by-user-mode-applications):
//     user-mode apps should send output reports continuously with
//     WriteFile; HidD_SetXxx is only for setting a collection's
//     current state, and some devices do not support
//     HidD_SetOutputReport at all. The DS4's interrupt OUT endpoint
//     is 0x03 (psdevwiki, DS4-USB,
//     https://www.psdevwiki.com/ps4/index.php?title=DS4-USB). The
//     Linux hid-sony driver sends DS4 output reports on the output
//     (interrupt) endpoint (commit e7ef53ad, "HID: sony: Send ds4
//     output reports on output end-point"). Chromium's
//     hid_writer_win.cc WriteOutputReport uses ::WriteFile
//     (overlapped + wait), never HidD_SetOutputReport
//     (https://chromium.googlesource.com/chromium/src.git/+/refs/tags/143.0.7499.23/device/gamepad/hid_writer_win.cc),
//     and hidapi's hid_write does the same (WriteFile, overlapped,
//     WaitForSingleObject 1000ms; HidD_SetOutputReport only as a
//     Win7/Bluetooth fallback). SDL uses hid_write, i.e. the same
//     WriteFile path. DS4Windows and sys-con sources could not be
//     confirmed and are NOT cited here.
// Bluetooth DS4 uses report 0x11 with a CRC and is OUT OF SCOPE for
// this build: a Bluetooth DS4 never receives a report here. USB
// and Bluetooth are told apart by the HID device path: a Bluetooth
// DS4's path contains "BTHENUM", a USB DS4's does not.
//
// Three levels (an emulator extension: the original Game Boy has no
// strength levels). The game only outputs a 1-bit on/off signal, so
// the strength is decided by the duty ratio over the last 8 frames
// (rumbleDutyWindow in rumble_level.go): 0 frames on -> off, 1-2 ->
// weak, 3-5 -> medium, 6-8 -> strong (thresholds 1/3 and 2/3). The
// levels use different motors, not different speeds on both motors:
// weak = small motor only, medium = large motor only, strong = both
// motors (see rumbleXboxMotors / rumbleDS4Motors). A minimum hold time
// (rumbleMinHoldFrames) keeps a short pulse vibrating long enough for
// the large motor to spin up.
//
// Sending policy: a report is sent only when the level changes (or
// the 1P controller changes) — never every frame.
//
// Diagnostics (v0.7.16): when the level changes, rumbleTick logs one
// line with the level, the 1P controller id, the Bluetooth check, the
// adopted PS4 slot, and the send outcome. A failed send names the
// Win32 call that failed and its GetLastError code (ds4SendRumbleUSB
// returns that as a detail string), and the two silent skips — a
// Bluetooth DS4, or a DS4 path with no adopted slot — are logged
// instead of returning silently. Before v0.7.16 only ok/fail was
// known, so a "MOTOR:ON but no vibration" case could not be located:
// the send either succeeded while the DS4 stayed still, or was
// skipped without a trace.
//
// v0.7.17: the v0.7.16 logs proved the send itself "succeeded"
// (HidD_SetOutputReport returned TRUE on every level change) while
// the DS4 never vibrated, so the send method — not the report
// layout — was the fault (see the header note above). ds4SendRumbleUSB
// now sends with WriteFile (interrupt OUT) and falls back to
// HidD_SetOutputReport only if WriteFile fails. Its detail string
// now names the method used on success ("WriteFile" or
// "SetOutputReport"), so the log line reads "sent (WriteFile)" or
// "sent (SetOutputReport)" and shows which path actually ran.

package main

import (
	"fmt"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

// rumbleLastSent is the rumble level last sent to the 1P controller
// (0 = off, 1 = weak, 2 = medium, 3 = strong; see rumble_level.go).
// It starts at 0 (off) so no report is sent until a game actually
// turns the rumble on.
var rumbleLastSent = 0

// rumbleLastPadID is the 1P controller identity the last rumble state
// was sent to. Tracking it means a controller change re-sends the
// current state to the new device instead of assuming it matches.
var rumbleLastPadID = ""

// rumbleCtl converts the per-frame rumble bit into a motor level,
// applying the duty-ratio window and the minimum hold time.
var rumbleCtl = newRumbleLeveler()

// rumbleFailLogged records XInput controllers whose set-vibration
// failure was already logged once, so a broken setup does not spam
// the log on every level change. (The DS4 path logs its outcome on
// every level change instead; see rumbleTick.)
var rumbleFailLogged = map[string]bool{}

// ds4IsBluetooth reports whether a DS4 HID device path belongs to a
// Bluetooth connection. A Bluetooth DS4 enumerates under BTHENUM;
// a USB DS4 enumerates under the USB HID path (VID_054C&PID_05C4).
func ds4IsBluetooth(path string) bool {
	return strings.Contains(strings.ToLower(path), "bthenum")
}

// overlapped mirrors the Win32 OVERLAPPED struct (32 bytes on
// 64-bit): Internal, InternalHigh, Offset, OffsetHigh, hEvent.
// Used only by the WriteFile send path below.
type overlapped struct {
	Internal     uintptr
	InternalHigh uintptr
	Offset       uint32
	OffsetHigh   uint32
	HEvent       uintptr
}

// ds4SendRumbleUSB writes one 32-byte USB output report (ID 0x05) to
// the DS4 at the given HID path, driving its motors at the given
// level (0 = off, 1 = weak, 2 = medium, 3 = strong; the motor values
// come from rumbleDS4Motors). The device is opened on demand and
// closed immediately; rumble state changes are infrequent (game
// events), so no handle is kept. The report layout is unchanged from
// v0.7.9 (see the header note): [0]=0x05, [1]=0x01, [4]=small,
// [5]=large, 32 bytes.
//
// Send method (v0.7.17): WriteFile on a handle opened with
// FILE_FLAG_OVERLAPPED, so the report goes to the DS4's interrupt
// OUT endpoint (0x03). HidD_SetOutputReport (used up to v0.7.16)
// sends the same bytes as a USB control transfer (SET_REPORT), which
// the DS4 ignores — it returned TRUE every time (v0.7.16 logs) while
// the DS4 never vibrated. If WriteFile fails, the old
// HidD_SetOutputReport path is tried as a fallback on a separate
// handle opened without FILE_FLAG_OVERLAPPED (an overlapped handle
// must not be used for HidD_SetOutputReport); the fallback is known
// not to vibrate a DS4, but keeps other devices working.
//
// It returns ok and a detail string: on success the method that sent
// the report ("WriteFile" or "SetOutputReport"); on failure a string
// naming the Win32 call that failed and its GetLastError code
// (v0.7.16 diagnostics, extended in v0.7.17). The procs used here
// (CreateFileW, WriteFile, CreateEventW, WaitForSingleObject,
// GetOverlappedResult, CancelIo, HidD_SetOutputReport, CloseHandle)
// are LazyProcs taken from kernel32/hid in win32.go; Find() is
// checked before use, so a proc that failed to load is reported by
// name instead of failing silently (or, on older Go, panicking on a
// nil address).
func ds4SendRumbleUSB(path string, level int) (bool, string) {
	if err := pCreateFileW.Find(); err != nil {
		return false, "CreateFileW not loaded: " + err.Error()
	}
	if err := pWriteFile.Find(); err != nil {
		return false, "WriteFile not loaded: " + err.Error()
	}
	if err := pCreateEventW.Find(); err != nil {
		return false, "CreateEventW not loaded: " + err.Error()
	}
	if err := pWaitForSingleObject.Find(); err != nil {
		return false, "WaitForSingleObject not loaded: " + err.Error()
	}
	if err := pGetOverlappedResult.Find(); err != nil {
		return false, "GetOverlappedResult not loaded: " + err.Error()
	}
	if err := pCancelIo.Find(); err != nil {
		return false, "CancelIo not loaded: " + err.Error()
	}
	if err := pHidD_SetOutputReport.Find(); err != nil {
		return false, "HidD_SetOutputReport not loaded: " + err.Error()
	}
	if err := pCloseHandle.Find(); err != nil {
		return false, "CloseHandle not loaded: " + err.Error()
	}
	pathPtr, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return false, "path encoding failed: " + err.Error()
	}
	const genericRead = 0x80000000
	const genericWrite = 0x40000000
	const fileShareRead = 0x00000001
	const fileShareWrite = 0x00000002
	const openExisting = 3
	const fileFlagOverlapped = 0x40000000
	var report [32]byte
	report[0] = 0x05 // report ID: USB output report
	report[1] = 0x01 // motors only, do not touch LEDs
	small, large := rumbleDS4Motors(level)
	report[4] = small // small (high-frequency) motor
	report[5] = large // large (low-frequency) motor
	// (1) Open with FILE_FLAG_OVERLAPPED so WriteFile below goes to
	// the interrupt OUT endpoint.
	handle, _, errno := pCreateFileW.Call(
		uintptr(unsafe.Pointer(pathPtr)),
		genericRead|genericWrite, fileShareRead|fileShareWrite, 0, openExisting, fileFlagOverlapped, 0)
	if handle == ^uintptr(0) {
		return false, fmt.Sprintf("CreateFileW failed (err=%d)", errno)
	}
	defer pCloseHandle.Call(handle)
	// (2)-(5) WriteFile path (see ds4WriteFileReport).
	if ok, wfDetail := ds4WriteFileReport(handle, &report); ok {
		return true, "WriteFile"
	} else {
		// (6) Fallback: a separate handle without
		// FILE_FLAG_OVERLAPPED, then HidD_SetOutputReport.
		handle2, _, errno := pCreateFileW.Call(
			uintptr(unsafe.Pointer(pathPtr)),
			genericRead|genericWrite, fileShareRead|fileShareWrite, 0, openExisting, 0, 0)
		if handle2 == ^uintptr(0) {
			return false, fmt.Sprintf("%s; fallback CreateFileW failed (err=%d)", wfDetail, errno)
		}
		defer pCloseHandle.Call(handle2)
		ok, _, errno := pHidD_SetOutputReport.Call(handle2,
			uintptr(unsafe.Pointer(&report[0])), uintptr(len(report)))
		if ok == 0 {
			return false, fmt.Sprintf("%s; fallback HidD_SetOutputReport failed (err=%d)", wfDetail, errno)
		}
		return true, "SetOutputReport"
	}
}

// ds4WriteFileReport sends one 32-byte report with WriteFile on an
// overlapped handle (the interrupt OUT path). It creates a
// manual-reset event, issues the overlapped write, and waits up to
// 100 ms for completion — the same shape as hidapi's hid_write
// (WriteFile, overlapped, WaitForSingleObject), except hidapi waits
// 1000 ms and a rumble report is small and frequent, so 100 ms is
// enough here. Returns ok and, on failure, a detail string naming
// the failing call and its GetLastError code (or the timeout).
func ds4WriteFileReport(handle uintptr, report *[32]byte) (bool, string) {
	const errorIOPending = 997
	const waitObject0 = 0
	const waitTimeout = 258
	// (2) Manual-reset event for the OVERLAPPED struct.
	hev, _, errno := pCreateEventW.Call(0, 1, 0, 0)
	if hev == 0 {
		return false, fmt.Sprintf("CreateEventW failed (err=%d)", errno)
	}
	defer pCloseHandle.Call(hev)
	var ov overlapped
	ov.HEvent = hev
	var written uint32
	r, _, errno := pWriteFile.Call(handle,
		uintptr(unsafe.Pointer(&report[0])), uintptr(len(report)),
		uintptr(unsafe.Pointer(&written)), uintptr(unsafe.Pointer(&ov)))
	// (3) Synchronous completion: all 32 bytes must have gone out.
	if r != 0 {
		if written == 32 {
			return true, ""
		}
		return false, fmt.Sprintf("WriteFile wrote %d bytes (want 32)", written)
	}
	// (5) Any error other than ERROR_IO_PENDING is a hard failure.
	// (errno is the error interface returned by proc.Call; compare
	// it as a syscall.Errno, as in the CreateFileW checks above.)
	if errno != syscall.Errno(errorIOPending) {
		return false, fmt.Sprintf("WriteFile failed (err=%d)", errno)
	}
	// (4) Pending: wait up to 100 ms for the overlapped write.
	wr, _, _ := pWaitForSingleObject.Call(hev, 100)
	switch wr {
	case waitObject0:
		ok, _, errno := pGetOverlappedResult.Call(handle,
			uintptr(unsafe.Pointer(&ov)), uintptr(unsafe.Pointer(&written)), 1)
		if ok == 0 {
			return false, fmt.Sprintf("GetOverlappedResult failed (err=%d)", errno)
		}
		if written == 32 {
			return true, ""
		}
		return false, fmt.Sprintf("GetOverlappedResult wrote %d bytes (want 32)", written)
	case waitTimeout:
		// Cancel the stuck write, wait for the cancellation to
		// complete, then report the timeout as a failure.
		pCancelIo.Call(handle)
		pWaitForSingleObject.Call(hev, 100)
		return false, "WriteFile timed out after 100ms"
	default:
		return false, fmt.Sprintf("WaitForSingleObject failed (result=%d)", wr)
	}
}

// xinputIndexForPadID resolves a 1P controller identity to its
// XInput user index (0-3), mirroring padKeysForPlayer's XInput
// cases. "xinput:<path>" is looked up in the cached device list by
// path; "xinput#<n>" is the index itself. Anything else (DS4,
// keyboard, empty) reports false.
func xinputIndexForPadID(id string) (int, bool) {
	if padCache == nil {
		padRefreshDevices(true)
	}
	kind, arg, ok := parsePadID(id)
	if !ok {
		return -1, false
	}
	switch kind {
	case "xinput":
		for _, d := range padCache {
			if d.kind == padXInput && d.path == arg {
				return d.index, true
			}
		}
		return -1, false
	case "xinput-index":
		n, err := strconv.Atoi(arg)
		if err != nil || n < 0 || n > 3 {
			return -1, false
		}
		return n, true
	}
	return -1, false
}

// xinputSetRumble drives an Xbox controller's vibration motors through
// XInputSetState (XINPUT_VIBRATION: wLeftMotorSpeed, wRightMotorSpeed,
// each 0-65535) at the given level (0 = off, 1 = weak, 2 = medium,
// 3 = strong; the motor values come from rumbleXboxMotors: the small
// motor is wRightMotorSpeed, the large motor is wLeftMotorSpeed).
// Returns false when XInput is unavailable or the controller is not
// connected (ERROR_DEVICE_NOT_CONNECTED).
func xinputSetRumble(index int, level int) bool {
	if app.xinputSetState == nil || index < 0 || index > 3 {
		return false
	}
	small, large := rumbleXboxMotors(level)
	var vib struct {
		Left  uint16
		Right uint16
	}
	vib.Left = large
	vib.Right = small
	r, _, _ := app.xinputSetState.Call(uintptr(index), uintptr(unsafe.Pointer(&vib)))
	return r == 0
}

// rumbleTick reads the core's MBC5 rumble state once per frame,
// converts it to a motor level (duty-ratio window + minimum hold
// time), and when the level changed (or the 1P controller changed),
// drives the 1P controller's vibration: a USB DualShock 4 via its
// HID output report, or an Xbox controller via XInputSetState. For a
// DS4 it also logs one diagnostic line per level change (level, 1P
// id, Bluetooth check, adopted slot, send outcome; see ds4SendRumbleUSB).
// It is a no-op when no ROM is loaded, the core has no rumble export,
// or 1P has no controller assigned.
func rumbleTick() {
	if app.core == nil || !app.core.Has("emu_rumble_active") {
		return
	}
	on := app.core.Call("emu_rumble_active") != 0
	level := rumbleCtl.push(on)
	// 1P only: the controller assigned to player 1.
	id := app.cfg.Pad1
	if level == rumbleLastSent && id == rumbleLastPadID {
		return
	}
	rumbleLastSent = level
	rumbleLastPadID = id
	if id == "" {
		return
	}
	kind, arg, ok := parsePadID(id)
	if !ok {
		return
	}
	switch kind {
	case "ds4":
		path := arg
		bt := ds4IsBluetooth(path)
		slot := ps4SlotByPath(path)
		// One diagnostic line per level change (v0.7.16): level, 1P
		// id, Bluetooth check, adopted slot, and the send outcome.
		// The two silent skips are the prime suspects for
		// "MOTOR:ON but no vibration", so they are logged here
		// instead of returning silently. The line is emitted only
		// when the level (or the 1P controller) changed, never every
		// frame.
		result := ""
		switch {
		case bt:
			// Bluetooth is out of scope for this build (USB only).
			result = "skipped (bluetooth)"
		case slot < 0:
			// Only a DS4 that has reported (been adopted) can
			// receive a report; an assigned-but-absent path is
			// skipped.
			result = "skipped (no ps4 slot)"
		default:
			ok, detail := ds4SendRumbleUSB(path, level)
			if ok {
				// detail names the method that sent the report
				// ("WriteFile" or "SetOutputReport", v0.7.17).
				result = "sent (" + detail + ")"
			} else {
				result = "failed: " + detail
			}
		}
		logf("Rumble: level %d -> DS4 %s bluetooth=%v slot=%d %s", level, path, bt, slot, result)
	case "xinput", "xinput-index":
		idx, ok := xinputIndexForPadID(id)
		if !ok {
			return
		}
		if !xinputSetRumble(idx, level) {
			key := "xinput#" + strconv.Itoa(idx)
			if !rumbleFailLogged[key] {
				rumbleFailLogged[key] = true
				logf("Rumble: could not set vibration on XInput controller %d", idx)
			}
		}
	}
}
