//go:build windows

package main

import (
	"fmt"
	"strings"
	"syscall"
	"unsafe"
)

// DirectInput joysticks via WinMM (0.8.7).
//
// MusashiGB reads three kinds of pad: XInput (Xbox), DualShock 4
// (Raw Input HID) and — new here — DirectInput (generic USB HID
// gamepads, e.g. the BUFFALO BGCFC801 Famicom-style pad and リコ's
// Sega Saturn-style pad, neither of which XInput or DS4 can see).
//
// Why WinMM and not dinput8.dll: the host is CGO_ENABLED=0, so COM
// (DirectInput8Create + vtable calls) would have to be hand-built,
// and DirectInput 8 has version-compatibility quirks with old
// DirectInput 7 devices. WinMM's joyGetPosEx is OS-level HID access
// that does not care about the DirectInput version, winmm.dll is
// already loaded for audio, and the whole thing is three procedures.
// Xbox pads do not appear in WinMM (XInput-only driver), so there
// is no double-counting with XInput.
//
// A DirectInput device is identified by its product name
// (joyGetDevCapsW szPname), e.g. "BGCFC801". The WinMM joystick ID
// (0-15) changes with connection order, so it is never stored; the
// name is the stable identity. Two identical pads share a name and
// the first match wins (same limitation as the XInput index fallback).

// WinMM result codes (mmsystem.h).
const (
	mmsysNoError    = 0
	joyErrUnplugged = 167
	joyErrParms     = 165
)

// joyReturnAll asks joyGetPosEx for every field (mmsystem.h).
const joyReturnAll = 0xFF

// joyInfoEx mirrors JOYINFOEX (mmsystem.h): 13 DWORDs, 52 bytes.
// dwSize and dwFlags are inputs; the rest are outputs.
type joyInfoEx struct {
	dwSize, dwFlags uint32
	dwXpos, dwYpos  uint32
	dwZpos, dwRpos  uint32
	dwUpos, dwVpos  uint32
	dwButtons       uint32
	dwButtonNumber  uint32
	dwPOV           uint32
	dwReserved1     uint32
	dwReserved2     uint32
}

// joyCapsSize is sizeof(JOYCAPSW) (mmsystem.h): wMid+wPid (4) +
// szPname WCHAR[32] (64) + X/Y/Z min/max (24) + wNumButtons (4) +
// wPeriodMin/Max (8) + R/U/V min/max (24) + wCaps/wMaxAxes/wNumAxes/
// wMaxButtons (16) + szRegKey WCHAR[32] (64) + szOEMVxD WCHAR[260]
// (520) = 728. Only szPname (offset 4) and wNumButtons (offset 92)
// are read, so the buffer is oversized on purpose.
const joyCapsSize = 728

// joyGetNumDevs returns how many joystick IDs the driver supports
// (usually 16); it is a capacity, not a connected count.
func joyGetNumDevs() int {
	n, _, _ := pJoyGetNumDevs.Call()
	return int(n)
}

// joyDeviceName returns the product name (szPname) of a WinMM
// joystick ID, or "" when no device answers there.
func joyDeviceName(id int) string {
	var buf [1024]byte
	r, _, _ := pJoyGetDevCapsW.Call(uintptr(id),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(joyCapsSize))
	if r != mmsysNoError {
		return ""
	}
	// szPname is WCHAR[32] at offset 4.
	u16s := (*[32]uint16)(unsafe.Pointer(&buf[4]))
	return syscall.UTF16ToString(u16s[:])
}

// joyNumButtons returns the button count of a WinMM joystick ID, or
// 0 when no device answers there.
func joyNumButtons(id int) int {
	var buf [1024]byte
	r, _, _ := pJoyGetDevCapsW.Call(uintptr(id),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(joyCapsSize))
	if r != mmsysNoError {
		return 0
	}
	return int(*(*uint32)(unsafe.Pointer(&buf[92])))
}

// joyReadRaw reads one WinMM joystick's current state: the 32-bit
// button mask, the POV (D-pad) angle in hundredths of a degree
// (0 = up, 9000 = right, 18000 = down, 27000 = left, 65535 = not
// pressed), and the X/Y axis positions (0-65535, centre 32768).
// Many USB pads (e.g. Saturn-style pads) report the D-pad as X/Y
// axes, not POV, so the axes are read too. ok is false when the
// device is unplugged or the ID is invalid.
func joyReadRaw(id int) (buttons uint32, pov int, x, y int, ok bool) {
	var info joyInfoEx
	info.dwSize = uint32(unsafe.Sizeof(info))
	info.dwFlags = joyReturnAll
	r, _, _ := pJoyGetPosEx.Call(uintptr(id), uintptr(unsafe.Pointer(&info)))
	if r != mmsysNoError {
		return 0, 0, 0, 0, false
	}
	return info.dwButtons, int(info.dwPOV), int(info.dwXpos), int(info.dwYpos), true
}

// joyDevice is one connected DirectInput joystick.
type joyDevice struct {
	id   int    // WinMM joystick ID (0-15, transient: do not store)
	name string // product name (stable identity)
}

// joyEnumerate lists the connected DirectInput joysticks: every
// WinMM ID whose caps answer and whose state reads. The order is
// the WinMM ID order.
func joyEnumerate() []joyDevice {
	var out []joyDevice
	n := joyGetNumDevs()
	if n > 16 {
		n = 16
	}
	for id := 0; id < n; id++ {
		name := joyDeviceName(id)
		if name == "" {
			continue
		}
		if _, _, _, _, ok := joyReadRaw(id); !ok {
			continue
		}
		out = append(out, joyDevice{id: id, name: name})
	}
	return out
}

// joyIDForName finds the WinMM ID of the connected device with the
// given product name (first match). The ID is transient: callers
// must look it up fresh on every use, never cache it.
func joyIDForName(name string) (int, bool) {
	for _, d := range joyEnumerate() {
		if d.name == name {
			return d.id, true
		}
	}
	return 0, false
}

// --- POV (D-pad) ------------------------------------------------------

// joyPOVBits converts a POV angle to the four D-pad direction bits.
// Ranges overlap at the diagonals so a diagonal press sets both
// directions (angle 4500 = up-right sets up and right). 65535 means
// the POV is not pressed.
func joyPOVBits(pov int) (up, right, down, left bool) {
	if pov == 65535 {
		return false, false, false, false
	}
	up = pov >= 31500 || pov <= 4500
	right = pov >= 4500 && pov <= 13500
	down = pov >= 13500 && pov <= 22500
	left = pov >= 22500 && pov <= 31500
	return up, right, down, left
}

// joyPOVDirection maps a POV angle to the nearest cardinal direction
// (0 = up, 1 = right, 2 = down, 3 = left), for the remap wizard's
// "which direction did the user press" detection. -1 when not pressed.
func joyPOVDirection(pov int) int {
	if pov == 65535 {
		return -1
	}
	switch {
	case pov >= 31500 || pov < 4500:
		return 0
	case pov < 13500:
		return 1
	case pov < 22500:
		return 2
	default:
		return 3
	}
}

// --- X/Y axes as a D-pad ----------------------------------------------

// joyAxisThreshold is the X/Y axis deflection from centre (32768)
// that counts as a direction press. Same value as XInput's left
// stick threshold (16000 on a +/-32768 stick): a digital D-pad
// reported as axes sits at 0 / 32768 / 65535, so any threshold well
// inside half-range works, and analogue stick noise near the centre
// never crosses it.
const joyAxisThreshold = 16000

// joyAxisBits converts X/Y axis positions to the four D-pad
// direction bits (same layout as joyPOVBits). Axes rest at 32768;
// 0 is up/left, 65535 is down/right.
func joyAxisBits(x, y int) (up, right, down, left bool) {
	up = y < 32768-joyAxisThreshold
	down = y > 32768+joyAxisThreshold
	left = x < 32768-joyAxisThreshold
	right = x > 32768+joyAxisThreshold
	return up, right, down, left
}

// --- per-device button mapping ----------------------------------------

// A pad mapping assigns each of the 8 Game Boy functions (bit index
// 0 = Right, 1 = Left, 2 = Up, 3 = Down, 4 = A, 5 = B, 6 = Select,
// 7 = Start — the same order as Config.Keys) a DirectInput source:
//
//	0..31   DirectInput button index (bit in dwButtons)
//	100..103  POV direction (100 = up, 101 = right, 102 = down, 103 = left)
//	200..203  X/Y axis direction (200 = X- left, 201 = X+ right,
//	            202 = Y- up, 203 = Y+ down; for D-pads reported as axes)
//	-1      unassigned (the function has no input)
//
// The mapping is stored per device identity (dinput:<name>) in
// config.ini (padmap= lines, see config.go), because DirectInput
// layouts differ per model: the same button index is a different
// physical button on a BGCFC801 and on a Saturn-style pad.
//
// The source codes and the per-kind default mappings live in
// padmap.go (fix37: XInput and DS4 share the same store).

// Direction words by source code, shared by the label tables
// below (dedup trial 2026-12-21). The word is passed through L()
// at render time, as before.
var padPOVDirs = map[int]string{
	padSrcPOVUp: "上", padSrcPOVRight: "右",
	padSrcPOVDown: "下", padSrcPOVLeft: "左",
}
var padAxisDirs = map[int]string{
	padSrcAxisLeft: "左", padSrcAxisRight: "右",
	padSrcAxisUp: "上", padSrcAxisDown: "下",
}
var padXStickLDirs = map[int]string{
	padSrcXStickLLeft: "左", padSrcXStickLRight: "右",
	padSrcXStickLUp: "上", padSrcXStickLDown: "下",
}
var padXStickRDirs = map[int]string{
	padSrcXStickRLeft: "左", padSrcXStickRRight: "右",
	padSrcXStickRUp: "上", padSrcXStickRDown: "下",
}

// padDirLabel renders "<prefix> <direction>" for src in dirs, or
// "" when src is not a direction in the table.
func padDirLabel(prefix string, dirs map[int]string, src int) string {
	if dir, ok := dirs[src]; ok {
		return prefix + " " + L(dir)
	}
	return ""
}

// padSrcLabel renders a source for the UI (function button text).
// DirectInput only; use padSrcLabelKind for other kinds.
func padSrcLabel(src int) string {
	switch {
	case src < 0:
		return L("未設定")
	case src >= 100 && src <= 103:
		if label := padDirLabel("POV", padPOVDirs, src); label != "" {
			return label
		}
		return L("未設定")
	case src >= 200 && src <= 203:
		switch src {
		case padSrcAxisLeft:
			return L("X軸 左")
		case padSrcAxisRight:
			return L("X軸 右")
		case padSrcAxisUp:
			return L("Y軸 上")
		case padSrcAxisDown:
			return L("Y軸 下")
		}
		return L("未設定")
	case src >= 0 && src < 32:
		return fmt.Sprintf(L("ボタン %d"), src)
	default:
		return L("未設定")
	}
}

// padSrcLabelKind renders a source for the UI (function button
// text) for a device of the given kind (fix37). DirectInput keeps
// the labels above; XInput and DS4 get their own names, and the
// shared D-pad (100..103) and left-stick (200..203) ranges are
// labelled per kind ("POV 上" vs "D-pad 上", "X軸 左" vs
// "左スティック 左"). An unknown source renders as 未設定.
func padSrcLabelKind(kind padKind, src int) string {
	if kind == padDirectInput {
		return padSrcLabel(src)
	}
	if src == padSrcUnassigned {
		return L("未設定")
	}
	switch kind {
	case padXInput:
		switch {
		case src >= padSrcXInputBase && src <= padSrcXInputBase+15:
			switch src - padSrcXInputBase {
			case 0:
				return "D-pad " + L("上")
			case 1:
				return "D-pad " + L("下")
			case 2:
				return "D-pad " + L("左")
			case 3:
				return "D-pad " + L("右")
			case 4:
				return "START"
			case 5:
				return "BACK"
			case 6:
				return L("左スティック押し込み")
			case 7:
				return L("右スティック押し込み")
			case 8:
				return "LB"
			case 9:
				return "RB"
			case 12:
				return "A"
			case 13:
				return "B"
			case 14:
				return "X"
			case 15:
				return "Y"
			}
			return L("未設定")
		case src >= padSrcXStickLLeft && src <= padSrcXStickLDown:
			if label := padDirLabel(L("左スティック"), padXStickLDirs, src); label != "" {
				return label
			}
		case src >= padSrcXStickRLeft && src <= padSrcXStickRDown:
			if label := padDirLabel(L("右スティック"), padXStickRDirs, src); label != "" {
				return label
			}
		case src == padSrcXLT:
			return "LT"
		case src == padSrcXRT:
			return "RT"
		}
	case padDS4:
		switch {
		case src >= padSrcPOVUp && src <= padSrcPOVLeft:
			if label := padDirLabel("D-pad", padPOVDirs, src); label != "" {
				return label
			}
		case src >= padSrcAxisLeft && src <= padSrcAxisDown:
			if label := padDirLabel(L("左スティック"), padAxisDirs, src); label != "" {
				return label
			}
		case src >= padSrcDS4Square && src <= padSrcDS4Touch:
			switch src {
			case padSrcDS4Square:
				return "□"
			case padSrcDS4Cross:
				return "×"
			case padSrcDS4Circle:
				return "○"
			case padSrcDS4Triangle:
				return "△"
			case padSrcDS4L1:
				return "L1"
			case padSrcDS4R1:
				return "R1"
			case padSrcDS4L2:
				return "L2"
			case padSrcDS4R2:
				return "R2"
			case padSrcDS4Share:
				return "Share"
			case padSrcDS4Options:
				return "Options"
			case padSrcDS4L3:
				return "L3"
			case padSrcDS4R3:
				return "R3"
			case padSrcDS4PS:
				return "PS"
			case padSrcDS4Touch:
				return L("タッチパッド")
			}
		}
	}
	return L("未設定")
}

// padMapFor returns the stored mapping for a device identity, or
// the per-kind default when the device has never been remapped.
// Exact identity only; see padMapForDevice for the name fallback.
func padMapFor(id string) [8]int {
	if m, ok := app.cfg.PadMaps[id]; ok {
		return m
	}
	return padMapDefaultForID(id)
}

// padMapForDevice returns the stored mapping for a DirectInput
// device, trying the exact identity first and then the product-name
// identity (fix5). The WinMM joystick ID in a dinput#<n> identity is
// transient (connection order), so a device that enumerates under a
// different ID next session still finds its mapping through its
// name — the name is the stable part. A device remapped under
// neither key uses the per-kind default (padMapDefaultForID). The
// name fallback applies to DirectInput identities only: an XInput
// or DS4 identity must never pick up a DirectInput device's map
// through a shared display name (fix37).
func padMapForDevice(id, name string) [8]int {
	if m, ok := app.cfg.PadMaps[id]; ok {
		return m
	}
	kind, _, _ := parsePadID(id)
	if (kind == "dinput" || kind == "dinput-index") && name != "" {
		if m, ok := app.cfg.PadMaps[padIDForDirectInput(padMapName(name))]; ok {
			return m
		}
	}
	return padMapDefaultForID(id)
}

// padMapLookupForPad returns the stored mapping for a device, or
// false when the device has never been remapped. The lookup tries
// the exact identity first, then a kind-specific fallback key (fix5
// for DirectInput: the product-name identity; fix37 for XInput: the
// user-index identity xinput#<n>; for DS4: the slot identity
// ds4#<slot>). The fallback matters when the stable part changed
// since the mapping was saved — an XInput device whose SetupDi path
// changed, a DS4 that moved to another USB port. The caller decides
// what "no stored mapping" means: the dialog shows the per-kind
// default, while the read path keeps the legacy fixed mapping (see
// padKeysForPlayer).
func padMapLookupForPad(d padDevice) ([8]int, bool) {
	if m, ok := app.cfg.PadMaps[d.id]; ok {
		return m, true
	}
	switch d.kind {
	case padXInput:
		if m, ok := app.cfg.PadMaps[padIDForXInputIndex(d.index)]; ok {
			return m, true
		}
	case padDS4:
		if slot := ps4SlotByPath(d.path); slot >= 0 {
			if m, ok := app.cfg.PadMaps[padIDForDS4Slot(slot)]; ok {
				return m, true
			}
		}
	case padDirectInput:
		if d.name != "" {
			if m, ok := app.cfg.PadMaps[padIDForDirectInput(padMapName(d.name))]; ok {
				return m, true
			}
		}
	}
	return [8]int{}, false
}

// padMapForPad returns the stored mapping for a device, or the
// per-kind default when the device has never been remapped. This is
// what the settings dialog shows and what a remap starts from.
func padMapForPad(d padDevice) [8]int {
	if m, ok := padMapLookupForPad(d); ok {
		return m
	}
	switch d.kind {
	case padXInput:
		return defaultXInputMap()
	case padDS4:
		return defaultDS4Map()
	default:
		return defaultPadMap()
	}
}

// padMapSet stores a mapping for a device identity. The caller saves
// the config (saveConfig) after changing a mapping.
func padMapSet(id string, m [8]int) {
	if app.cfg.PadMaps == nil {
		app.cfg.PadMaps = make(map[string][8]int)
	}
	app.cfg.PadMaps[id] = m
}

// padMapKeys lists the names a device's mapping is stored under: the
// exact identity, then the fallback of padMapLookupForPad.
func padMapKeys(d padDevice) []string {
	keys := []string{d.id}
	switch d.kind {
	case padXInput:
		keys = append(keys, padIDForXInputIndex(d.index))
	case padDS4:
		if slot := ps4SlotByPath(d.path); slot >= 0 {
			keys = append(keys, padIDForDS4Slot(slot))
		}
	case padDirectInput:
		if d.name != "" {
			keys = append(keys, padIDForDirectInput(padMapName(d.name)))
		}
	}
	return keys
}

// padMapXForPad is padMapForPad for L, R, X, Y.
func padMapXForPad(d padDevice) [4]int {
	for _, k := range padMapKeys(d) {
		if m, ok := app.cfg.PadMapsX[k]; ok {
			return m
		}
	}
	return padMapXDefaultForID(d.id)
}

func padMapXSet(id string, m [4]int) {
	if app.cfg.PadMapsX == nil {
		app.cfg.PadMapsX = make(map[string][4]int)
	}
	app.cfg.PadMapsX[id] = m
}

// padMapSourceActive reports whether one mapping source is active in
// the current raw state (button mask + POV angle + X/Y axes).
func padMapSourceActive(src int, buttons uint32, pov int, x, y int) bool {
	switch {
	case src >= 0 && src < 32:
		return buttons&(1<<uint(src)) != 0
	case src >= padSrcPOVUp && src <= padSrcPOVLeft:
		up, right, down, left := joyPOVBits(pov)
		return dirSrcActive(src, padSrcPOVUp, [4]bool{up, right, down, left})
	case src >= padSrcAxisLeft && src <= padSrcAxisDown:
		up, right, down, left := joyAxisBits(x, y)
		return dirSrcActive(src, padSrcAxisLeft, [4]bool{left, right, up, down})
	}
	return false
}

// padMapApply converts a raw DirectInput state to Game Boy button
// bits using the given mapping. X/Y axes also drive the four
// direction bits on top of the mapping (many USB pads report the
// D-pad as axes, not POV) — the same idea as XInput, where the
// D-pad and the left stick both drive directions.
func padMapApply(m [8]int, buttons uint32, pov int, x, y int) uint32 {
	up, right, down, left := joyAxisBits(x, y)
	return padMapBits(m, func(src int) bool {
		return padMapSourceActive(src, buttons, pov, x, y)
	}, up, right, down, left)
}

// readJoy returns the Game Boy button bits for a WinMM joystick ID,
// using the mapping stored for the given device identity (or the
// product-name identity as a fallback when the ID changed, or the
// default when the device has never been remapped). 0 when the
// device is unplugged. mapName is the product name ("" when unknown).
func readJoy(joyID int, mapID, mapName string) uint32 {
	buttons, pov, x, y, ok := joyReadRaw(joyID)
	if !ok {
		return 0
	}
	return padMapApply(padMapForDevice(mapID, mapName), buttons, pov, x, y)
}

// --- remap capture ----------------------------------------------------

// joyDetectNewPress finds a source that became active since the
// previous frame (buttons mask + POV angle + X/Y axes), for the
// remap wizard's "press a button to assign it" step. POV directions
// are checked first (in up/right/down/left order), then button
// indices 0-31, then axis directions (D-pads reported as X/Y axes).
// found is false when nothing new was pressed. The caller passes the
// previous frame's raw state and gets the new state back to store.
func joyDetectNewPress(joyID int, prevButtons uint32, prevPOV, prevX, prevY int) (src int, newButtons uint32, newPOV, newX, newY int, found bool) {
	buttons, pov, x, y, ok := joyReadRaw(joyID)
	if !ok {
		return 0, prevButtons, prevPOV, prevX, prevY, false
	}
	// POV directions first.
	up, right, down, left := joyPOVBits(pov)
	pUp, pRight, pDown, pLeft := joyPOVBits(prevPOV)
	if src, found := firstNewPress([]padPressSrc{
		{padSrcPOVUp, up, pUp},
		{padSrcPOVRight, right, pRight},
		{padSrcPOVDown, down, pDown},
		{padSrcPOVLeft, left, pLeft},
	}); found {
		return src, buttons, pov, x, y, true
	}
	// Then button indices.
	for i := 0; i < 32; i++ {
		if buttons&(1<<uint(i)) != 0 && prevButtons&(1<<uint(i)) == 0 {
			return i, buttons, pov, x, y, true
		}
	}
	// Then axis directions (D-pads reported as X/Y axes).
	aUp, aRight, aDown, aLeft := joyAxisBits(x, y)
	pAUp, pARight, pADown, pALeft := joyAxisBits(prevX, prevY)
	if src, found := firstNewPress([]padPressSrc{
		{padSrcAxisUp, aUp, pAUp},
		{padSrcAxisRight, aRight, pARight},
		{padSrcAxisDown, aDown, pADown},
		{padSrcAxisLeft, aLeft, pALeft},
	}); found {
		return src, buttons, pov, x, y, true
	}
	return 0, buttons, pov, x, y, false
}

// padMapName normalises a DirectInput device name for use as a
// mapping key: the product name as reported by joyGetDevCapsW,
// trimmed of surrounding whitespace.
func padMapName(name string) string {
	return strings.TrimSpace(name)
}
