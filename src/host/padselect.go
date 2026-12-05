//go:build windows

package main

import (
	"fmt"
	"path/filepath"
	"strconv"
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

type padKind int

const (
	padXInput padKind = iota
	padDS4
)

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
// host: connected XInput devices (by index, with SetupDi names) and
// detected DualShock 4s (by HID path). The order is XInput first (by
// user index), then DS4s (by scan order).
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
	// (v0.7.0 audio stutter). The cache is refreshed on device
	// arrival/removal (WM_INPUT_DEVICE_CHANGE, now actually delivered
	// with RIDEV_DEVNOTIFY), on dialog open, and on demand (dialog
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
				return readPad(d.index)
			}
		}
		return 0
	case "xinput-index":
		n, err := strconv.Atoi(arg)
		if err != nil {
			return 0
		}
		return readPad(n)
	case "ds4":
		return ps4PadKeysForPath(arg)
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
	if migrated {
		saveConfig(filepath.Join(app.exeDir, "config.ini"), *cfg)
	}
}

// --- controller selection dialog (modeless) ---------------------------

var padWinClassRegistered bool

const (
	idPadSet1    = 101 // assign the selected device to 1P
	idPadSet2    = 102 // assign the selected device to 2P
	idPadClear   = 103 // remove the selected device's assignment
	idPadRefresh = 104 // re-enumerate devices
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

// openPadSelectWindow opens the controller selection dialog (modeless).
// If it is already open it is brought to the front and refreshed.
func openPadSelectWindow() {
	if app.padWin != 0 {
		padRefreshList()
		pSetForegroundWindow.Call(app.padWin)
		return
	}
	registerPadClass()
	hinst, _, _ := pGetModuleHandleW.Call(0)
	r := RECT{0, 0, 440, 312}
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
	hwnd, _, _ := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("MusashiGBPadWindow"))),
		uintptr(unsafe.Pointer(u16(L("コントローラーの設定")))),
		WS_CAPTION|WS_SYSMENU|WS_MINIMIZEBOX|WS_VISIBLE, uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		app.hwnd, 0, hinst, 0)
	if hwnd == 0 {
		return
	}
	app.padWin = hwnd
	app.padP1Label, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("STATIC"))),
		uintptr(unsafe.Pointer(u16(""))), WS_CHILD|WS_VISIBLE, 12, 10, 416, 16, hwnd, 0, hinst, 0)
	app.padP2Label, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("STATIC"))),
		uintptr(unsafe.Pointer(u16(""))), WS_CHILD|WS_VISIBLE, 12, 30, 416, 16, hwnd, 0, hinst, 0)
	app.padHint, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("STATIC"))),
		uintptr(unsafe.Pointer(u16(L("検出したコントローラーを選んで 1P／2P に割り当ててください")))), WS_CHILD|WS_VISIBLE, 12, 52, 416, 16, hwnd, 0, hinst, 0)
	app.padList, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("LISTBOX"))),
		0, WS_CHILD|WS_VISIBLE|WS_BORDER|WS_VSCROLL|WS_TABSTOP|LBS_NOTIFY,
		12, 74, 416, 190, hwnd, 0, hinst, 0)
	_, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("BUTTON"))),
		uintptr(unsafe.Pointer(u16(L("1Pに設定")))), WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_DEFPUSHBUTTON,
		12, 276, 88, 24, hwnd, uintptr(idPadSet1), hinst, 0)
	_, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("BUTTON"))),
		uintptr(unsafe.Pointer(u16(L("2Pに設定")))), WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON,
		108, 276, 88, 24, hwnd, uintptr(idPadSet2), hinst, 0)
	_, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("BUTTON"))),
		uintptr(unsafe.Pointer(u16(L("割り当て解除")))), WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON,
		204, 276, 88, 24, hwnd, uintptr(idPadClear), hinst, 0)
	_, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("BUTTON"))),
		uintptr(unsafe.Pointer(u16(L("更新")))), WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON,
		300, 276, 56, 24, hwnd, uintptr(idPadRefresh), hinst, 0)
	_, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("BUTTON"))),
		uintptr(unsafe.Pointer(u16(L("閉じる")))), WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON,
		364, 276, 64, 24, hwnd, uintptr(IDCANCEL), hinst, 0)
	padRefreshList()
}

// padDeviceLabel is one listbox row: name (detail・state), plus the
// player it is assigned to, if any.
func padDeviceLabel(d padDevice) string {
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

// padRefreshList re-enumerates devices and rebuilds the dialog list and
// the assignment labels. It is a no-op when the dialog is not open.
func padRefreshList() {
	if app.padWin == 0 || app.padList == 0 {
		return
	}
	padRefreshDevices(true)
	sendMsg(app.padList, LB_RESETCONTENT, 0, 0)
	app.padListDevs = nil
	for _, d := range padCache {
		sendMsg(app.padList, LB_ADDSTRING, 0, uintptr(unsafe.Pointer(u16(padDeviceLabel(d)))))
		app.padListDevs = append(app.padListDevs, d)
	}
	if len(app.padListDevs) == 0 {
		sendMsg(app.padList, LB_ADDSTRING, 0, uintptr(unsafe.Pointer(u16(L("コントローラーが見つかりません")))))
	} else {
		sendMsg(app.padList, LB_SETCURSEL, 0, 0)
	}
	setText(app.padP1Label, fmt.Sprintf("1P: %s", padDisplayName(app.cfg.Pad1, app.cfg.Pad1Name)))
	setText(app.padP2Label, fmt.Sprintf("2P: %s", padDisplayName(app.cfg.Pad2, app.cfg.Pad2Name)))
	padUpdateButtons()
}

// padSelectedDevice returns the device currently selected in the list,
// or false when nothing (or the "no controllers" row) is selected.
func padSelectedDevice() (padDevice, bool) {
	if app.padWin == 0 || app.padList == 0 {
		return padDevice{}, false
	}
	sel := int(sendMsg(app.padList, LB_GETCURSEL, 0, 0))
	if sel < 0 || sel >= len(app.padListDevs) {
		return padDevice{}, false
	}
	return app.padListDevs[sel], true
}

// padUpdateButtons enables the action buttons for the current selection:
// assign buttons need a device selected; remove needs the selected
// device to be assigned to 1P or 2P.
func padUpdateButtons() {
	if app.padWin == 0 {
		return
	}
	d, ok := padSelectedDevice()
	enableCtl := func(id int, on bool) {
		h, _, _ := pGetDlgItem.Call(app.padWin, uintptr(id))
		if h != 0 {
			v := uintptr(0)
			if on {
				v = 1
			}
			pEnableWindow.Call(h, v)
		}
	}
	enableCtl(idPadSet1, ok)
	enableCtl(idPadSet2, ok)
	assigned := ok && (d.id == app.cfg.Pad1 || d.id == app.cfg.Pad2)
	enableCtl(idPadClear, assigned)
}

// padAssignSelected assigns the selected device to a player (1 or 2),
// saves the config, and refreshes the dialog.
func padAssignSelected(player int) {
	d, ok := padSelectedDevice()
	if !ok {
		return
	}
	if player == 1 {
		app.cfg.Pad1, app.cfg.Pad1Name = d.id, d.name
	} else {
		app.cfg.Pad2, app.cfg.Pad2Name = d.id, d.name
	}
	saveConfig(filepath.Join(app.exeDir, "config.ini"), app.cfg)
	logf("controller: player %d -> %s (%s)", player, d.name, d.id)
	showOSD(fmt.Sprintf(L("%dP: %s に設定しました"), player, d.name))
	padRefreshList()
}

// padClearSelected removes the selected device's assignment (whichever
// player holds it), saves the config, and refreshes the dialog.
func padClearSelected() {
	d, ok := padSelectedDevice()
	if !ok {
		return
	}
	cleared := 0
	if d.id == app.cfg.Pad1 {
		app.cfg.Pad1, app.cfg.Pad1Name = "", ""
		cleared = 1
	}
	if d.id == app.cfg.Pad2 {
		app.cfg.Pad2, app.cfg.Pad2Name = "", ""
		cleared = 2
	}
	if cleared == 0 {
		return
	}
	saveConfig(filepath.Join(app.exeDir, "config.ini"), app.cfg)
	logf("controller: player %d -> none (removed %s)", cleared, d.name)
	showOSD(fmt.Sprintf(L("%dP: コントローラーの割り当てを外しました"), cleared))
	padRefreshList()
}

func padWndProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	defer logPanic("controller settings window")
	switch msg {
	case WM_COMMAND:
		id := loword(wp)
		code := hiword(wp)
		if lp == app.padList && code == LBN_DBLCLK {
			// Double-click assigns to 1P (the common case).
			padAssignSelected(1)
			return 0
		}
		if lp == app.padList && code == LBN_SELCHANGE {
			padUpdateButtons()
			return 0
		}
		switch id {
		case idPadSet1:
			padAssignSelected(1)
			return 0
		case idPadSet2:
			padAssignSelected(2)
			return 0
		case idPadClear:
			padClearSelected()
			return 0
		case idPadRefresh:
			padRefreshList()
			return 0
		case IDCANCEL:
			pDestroyWindow.Call(hwnd)
			return 0
		}
	case WM_CLOSE:
		pDestroyWindow.Call(hwnd)
		return 0
	case WM_DESTROY:
		if hwnd == app.padWin {
			app.padWin = 0
			app.padList = 0
			app.padP1Label = 0
			app.padP2Label = 0
			app.padHint = 0
			app.padListDevs = nil
		}
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, uintptr(msg), wp, lp)
	return r
}
