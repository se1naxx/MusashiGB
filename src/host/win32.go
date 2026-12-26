//go:build windows

package main

import (
	"syscall"
	"unicode/utf16"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	comdlg32 = syscall.NewLazyDLL("comdlg32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	winmm    = syscall.NewLazyDLL("winmm.dll")
	imm32    = syscall.NewLazyDLL("imm32.dll")
	comctl32 = syscall.NewLazyDLL("comctl32.dll")
	hidDLL   = syscall.NewLazyDLL("hid.dll")
	setupapi = syscall.NewLazyDLL("setupapi.dll")

	pImmAssociateContext = imm32.NewProc("ImmAssociateContext")

	pRegisterClassExW   = user32.NewProc("RegisterClassExW")
	pCreateWindowExW    = user32.NewProc("CreateWindowExW")
	pDefWindowProcW     = user32.NewProc("DefWindowProcW")
	pPeekMessageW       = user32.NewProc("PeekMessageW")
	pTranslateMessage   = user32.NewProc("TranslateMessage")
	pDispatchMessageW   = user32.NewProc("DispatchMessageW")
	pPostQuitMessage    = user32.NewProc("PostQuitMessage")
	pGetDC              = user32.NewProc("GetDC")
	pReleaseDC          = user32.NewProc("ReleaseDC")
	pBeginPaint         = user32.NewProc("BeginPaint")
	pEndPaint           = user32.NewProc("EndPaint")
	pGetClientRect      = user32.NewProc("GetClientRect")
	pGetWindowRect      = user32.NewProc("GetWindowRect")
	pSetWindowPos       = user32.NewProc("SetWindowPos")
	pAdjustWindowRectEx = user32.NewProc("AdjustWindowRectEx")
	pCreateMenu         = user32.NewProc("CreateMenu")
	pCreatePopupMenu    = user32.NewProc("CreatePopupMenu")
	pAppendMenuW        = user32.NewProc("AppendMenuW")
	pSetMenu            = user32.NewProc("SetMenu")
	pCheckMenuItem      = user32.NewProc("CheckMenuItem")
	pDeleteMenu         = user32.NewProc("DeleteMenu")
	pGetMenuItemCount   = user32.NewProc("GetMenuItemCount")
	pDrawMenuBar        = user32.NewProc("DrawMenuBar")
	pEnableMenuItem     = user32.NewProc("EnableMenuItem")
	pLoadCursorW        = user32.NewProc("LoadCursorW")
	pLoadIconW          = user32.NewProc("LoadIconW")
	pMessageBoxW        = user32.NewProc("MessageBoxW")
	pSetWindowTextW     = user32.NewProc("SetWindowTextW")
	pSetTimer           = user32.NewProc("SetTimer")
	pKillTimer          = user32.NewProc("KillTimer")
	pGetKeyState        = user32.NewProc("GetKeyState")
	pGetWindowLongPtrW  = user32.NewProc("GetWindowLongPtrW")
	// Raw Input HID (PS4 DualShock 4 support; see ps4.go).
	pRegisterRawInputDevices          = user32.NewProc("RegisterRawInputDevices")
	pGetRawInputData                  = user32.NewProc("GetRawInputData")
	pGetRawInputDeviceInfoW           = user32.NewProc("GetRawInputDeviceInfoW")
	pHidD_GetAttributes               = hidDLL.NewProc("HidD_GetAttributes")
	pHidD_SetOutputReport             = hidDLL.NewProc("HidD_SetOutputReport")
	pSetupDiGetClassDevsW             = setupapi.NewProc("SetupDiGetClassDevsW")
	pSetupDiEnumDeviceInterfaces      = setupapi.NewProc("SetupDiEnumDeviceInterfaces")
	pSetupDiGetDeviceInterfaceDetailW = setupapi.NewProc("SetupDiGetDeviceInterfaceDetailW")
	pSetupDiDestroyDeviceInfoList     = setupapi.NewProc("SetupDiDestroyDeviceInfoList")
	// ROM dumper COM-port scan (see dumper.go).
	pSetupDiEnumDeviceInfo             = setupapi.NewProc("SetupDiEnumDeviceInfo")
	pSetupDiGetDeviceRegistryPropertyW = setupapi.NewProc("SetupDiGetDeviceRegistryPropertyW")
	pCreateFileW                       = kernel32.NewProc("CreateFileW")
	pCloseHandle                       = kernel32.NewProc("CloseHandle")
	// DS4 rumble via WriteFile (v0.7.17): the interrupt-OUT send path
	// (see rumble.go). Same LazyProc form as pCreateFileW above.
	pWriteFile           = kernel32.NewProc("WriteFile")
	pCreateEventW        = kernel32.NewProc("CreateEventW")
	pWaitForSingleObject = kernel32.NewProc("WaitForSingleObject")
	pGetOverlappedResult = kernel32.NewProc("GetOverlappedResult")
	pCancelIo            = kernel32.NewProc("CancelIo")
	pSetWindowLongPtrW   = user32.NewProc("SetWindowLongPtrW")
	pMonitorFromWindow   = user32.NewProc("MonitorFromWindow")
	pGetMonitorInfoW     = user32.NewProc("GetMonitorInfoW")
	pShowWindow          = user32.NewProc("ShowWindow")
	pSetProcessDPIAware  = user32.NewProc("SetProcessDPIAware")
	pInvalidateRect      = user32.NewProc("InvalidateRect")
	pDestroyWindow       = user32.NewProc("DestroyWindow")
	pDestroyMenu         = user32.NewProc("DestroyMenu")
	pGetFocus            = user32.NewProc("GetFocus")
	pSetFocus            = user32.NewProc("SetFocus")
	pIsChild             = user32.NewProc("IsChild")

	pStretchDIBits         = gdi32.NewProc("StretchDIBits")
	pSetStretchBltMode     = gdi32.NewProc("SetStretchBltMode")
	pSetBrushOrgEx         = gdi32.NewProc("SetBrushOrgEx")
	pPatBlt                = gdi32.NewProc("PatBlt")
	pCreateFontW           = gdi32.NewProc("CreateFontW")
	pSelectObject          = gdi32.NewProc("SelectObject")
	pSetBkMode             = gdi32.NewProc("SetBkMode")
	pSetTextColor          = gdi32.NewProc("SetTextColor")
	pTextOutW              = gdi32.NewProc("TextOutW")
	pGetStockObject        = gdi32.NewProc("GetStockObject")
	pPolygon               = gdi32.NewProc("Polygon")
	pRoundRect             = gdi32.NewProc("RoundRect")
	pCreatePen             = gdi32.NewProc("CreatePen")
	pCreateSolidBrush      = gdi32.NewProc("CreateSolidBrush")
	pSetBkColor            = gdi32.NewProc("SetBkColor")
	pDeleteObject          = gdi32.NewProc("DeleteObject")
	pGetTextExtentPoint32W = gdi32.NewProc("GetTextExtentPoint32W")
	pGetTextMetricsW       = gdi32.NewProc("GetTextMetricsW")
	pGetDeviceCaps         = gdi32.NewProc("GetDeviceCaps")

	pGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")

	pGetOpenFileNameW = comdlg32.NewProc("GetOpenFileNameW")

	pDragAcceptFiles = shell32.NewProc("DragAcceptFiles")
	pDragQueryFileW  = shell32.NewProc("DragQueryFileW")
	pDragFinish      = shell32.NewProc("DragFinish")
	pShellExecuteW   = shell32.NewProc("ShellExecuteW")

	pGetSysColor   = user32.NewProc("GetSysColor")
	pFillRect      = user32.NewProc("FillRect")
	pSetScrollInfo = user32.NewProc("SetScrollInfo")
	pGetScrollInfo = user32.NewProc("GetScrollInfo")

	pWaveOutOpen            = winmm.NewProc("waveOutOpen")
	pWaveOutPrepareHeader   = winmm.NewProc("waveOutPrepareHeader")
	pWaveOutUnprepareHeader = winmm.NewProc("waveOutUnprepareHeader")
	pWaveOutWrite           = winmm.NewProc("waveOutWrite")
	pWaveOutReset           = winmm.NewProc("waveOutReset")
	pWaveOutClose           = winmm.NewProc("waveOutClose")
	pTimeBeginPeriod        = winmm.NewProc("timeBeginPeriod")

	// DirectInput joysticks via WinMM (dinput.go, 0.8.7). winmm.dll
	// is already loaded for audio; these three calls are all that is
	// needed to enumerate and poll a DirectInput (USB HID) gamepad.
	// joyGetDevCapsW is the Unicode form: szPname comes back UTF-16.
	pJoyGetNumDevs  = winmm.NewProc("joyGetNumDevs")
	pJoyGetDevCapsW = winmm.NewProc("joyGetDevCapsW")
	pJoyGetPosEx    = winmm.NewProc("joyGetPosEx")

	pInitCommonControlsEx = comctl32.NewProc("InitCommonControlsEx")

	pSendMessageW        = user32.NewProc("SendMessageW")
	pSendMessageTimeoutW = user32.NewProc("SendMessageTimeoutW")
	pIsIconic            = user32.NewProc("IsIconic")
	pIsDialogMessageW    = user32.NewProc("IsDialogMessageW")
	pEnableWindow        = user32.NewProc("EnableWindow")
	pGetDlgItem          = user32.NewProc("GetDlgItem")
	pSetForegroundWindow = user32.NewProc("SetForegroundWindow")
)

const (
	WS_OVERLAPPEDWINDOW = 0x00CF0000
	WS_CLIPCHILDREN     = 0x02000000 // main window: draw() must not paint over the ROM sidebar child (0.8.7 fix14)
	WS_VISIBLE          = 0x10000000
	WS_POPUP            = 0x80000000
	CW_USEDEFAULT       = 0x80000000

	WM_DESTROY             = 0x0002
	WM_GETTEXT             = 0x000D
	WM_SIZE                = 0x0005
	WM_ACTIVATE            = 0x0006 // ROM sidebar list refresh on activation (0.8.7 fix14)
	WA_ACTIVE              = 1
	WA_CLICKACTIVE         = 2
	WM_KILLFOCUS           = 0x0008
	WM_PAINT               = 0x000F
	WM_CLOSE               = 0x0010
	WM_QUIT                = 0x0012
	WM_ERASEBKGND          = 0x0014
	WM_CTLCOLORLISTBOX     = 0x0134
	WM_CTLCOLORBTN         = 0x0135
	WM_CTLCOLORSTATIC      = 0x0138
	WM_SETFONT             = 0x0030
	WM_KEYDOWN             = 0x0100
	WM_KEYUP               = 0x0101
	WM_SYSKEYDOWN          = 0x0104
	WM_SYSKEYUP            = 0x0105
	WM_COMMAND             = 0x0111
	WM_TIMER               = 0x0113
	WM_HSCROLL             = 0x0114
	WM_VSCROLL             = 0x0115
	WM_MOUSEWHEEL          = 0x020A
	WM_LBUTTONDOWN         = 0x0201
	WM_ENTERMENULOOP       = 0x0211
	WM_EXITMENULOOP        = 0x0212
	WM_DROPFILES           = 0x0233
	WM_COPYDATA            = 0x004A
	WM_INPUT               = 0x00FF
	WM_INPUT_DEVICE_CHANGE = 0x00FE

	// mainWindowClass is the main window's class name. The
	// single-instance guard (singleinstance_windows.go) finds the
	// first instance by this class, so keep it in sync with
	// createWindow.
	mainWindowClass = "MusashiGBWindow"

	// Raw Input (see ps4.go).
	RID_INPUT       = 0x10000003
	RIDI_DEVICENAME = 0x20000007
	RIDI_DEVICEINFO = 0x2000000B
	RIM_TYPEHID     = 2
	RIDEV_INPUTSINK = 0x00000100
	// RIDEV_DEVNOTIFY (v0.7.1): without this, WM_INPUT_DEVICE_CHANGE
	// is never delivered, so ps4HandleDeviceChange (hot-plug) is dead
	// code and a replugged DS4 is never noticed. Set alongside
	// RIDEV_INPUTSINK in ps4Init.
	RIDEV_DEVNOTIFY = 0x00002000
	GIDC_ARRIVAL    = 1
	GIDC_REMOVAL    = 2

	PM_REMOVE = 1

	// CreateFileW (HID device open in ps4.go / rumble.go).
	GENERIC_READ         = 0x80000000
	GENERIC_WRITE        = 0x40000000
	FILE_SHARE_READ      = 0x00000001
	FILE_SHARE_WRITE     = 0x00000002
	OPEN_EXISTING        = 3
	FILE_FLAG_OVERLAPPED = 0x40000000

	MF_STRING     = 0x0000
	MF_GRAYED     = 0x0001
	MF_CHECKED    = 0x0008
	MF_UNCHECKED  = 0x0000
	MF_POPUP      = 0x0010
	MF_SEPARATOR  = 0x0800
	MF_BYCOMMAND  = 0x0000
	MF_BYPOSITION = 0x0400
	MF_ENABLED    = 0x0000

	SWP_NOMOVE        = 0x0002
	SWP_NOZORDER      = 0x0004
	SWP_NOACTIVATE    = 0x0010 // sidebar layout (0.8.7 fix14): do not steal focus on resize
	SWP_FRAMECHANGED  = 0x0020
	SWP_NOOWNERZORDER = 0x0200

	DIB_RGB_COLORS = 0
	SRCCOPY        = 0x00CC0020
	BLACKNESS      = 0x00000042
	COLORONCOLOR   = 3
	HALFTONE       = 4
	TRANSPARENT    = 1

	MB_OK              = 0x0
	MB_YESNO           = 0x4
	MB_ICONERROR       = 0x10
	MB_ICONQUESTION    = 0x20
	MB_ICONINFORMATION = 0x40
	MB_SETFOREGROUND   = 0x10000

	IDYES = 6

	// child-window / control styles (modeless volume + ROM picker windows)
	WS_CHILD       = 0x40000000
	WS_BORDER      = 0x00800000
	WS_VSCROLL     = 0x00200000
	WS_TABSTOP     = 0x00010000
	WS_GROUP       = 0x00020000
	WS_CAPTION     = 0x00C00000
	WS_SYSMENU     = 0x00080000
	WS_MINIMIZEBOX = 0x00020000

	LBS_NOTIFY = 0x0001

	CBS_DROPDOWN     = 0x0002
	CBS_DROPDOWNLIST = 0x0003
	CB_ADDSTRING     = 0x0143
	CB_GETCURSEL     = 0x0147
	CB_SETCURSEL     = 0x014E
	CB_SHOWDROPDOWN  = 0x014F
	CBN_SELCHANGE    = 1
	CBN_DROPDOWN     = 7

	ES_MULTILINE   = 0x0004
	ES_AUTOHSCROLL = 0x0080
	ES_AUTOVSCROLL = 0x0040
	ES_READONLY    = 0x0800

	SS_LEFT   = 0x0000
	SS_CENTER = 0x0001

	// Scrollbar (debugger memory view).
	SB_VERT          = 1
	SB_LINEUP        = 0
	SB_LINEDOWN      = 1
	SB_PAGEUP        = 2
	SB_PAGEDOWN      = 3
	SB_THUMBPOSITION = 4
	SB_THUMBTRACK    = 5
	SB_TOP           = 6
	SB_BOTTOM        = 7
	SIF_RANGE        = 0x0001
	SIF_PAGE         = 0x0002
	SIF_POS          = 0x0004
	SIF_TRACKPOS     = 0x0010

	COLOR_WINDOW        = 5
	COLOR_WINDOWTEXT    = 8
	COLOR_HIGHLIGHT     = 13
	COLOR_HIGHLIGHTTEXT = 14

	FW_NORMAL        = 400
	SHIFTJIS_CHARSET = 128
	FIXED_PITCH      = 0x01
	FF_MODERN        = 0x30

	// GetDeviceCaps index: horizontal dots per inch. Used by the
	// dump window to scale its layout for 125%/150% display scaling.
	LOGPIXELSX = 88

	BS_PUSHBUTTON    = 0x00000000
	BS_DEFPUSHBUTTON = 0x00000001
	BS_AUTOCHECKBOX  = 0x00000003

	BM_GETCHECK   = 0x00F0
	BM_SETCHECK   = 0x00F1
	BST_UNCHECKED = 0x0000
	BST_CHECKED   = 0x0001

	BN_CLICKED = 0

	LB_ADDSTRING     = 0x0180
	LB_GETCOUNT      = 0x018B
	LB_GETCURSEL     = 0x0188
	LB_SETCURSEL     = 0x0186
	LB_GETTEXT       = 0x0189
	LB_GETTEXTLEN    = 0x018A
	LB_RESETCONTENT  = 0x0184
	LB_DELETESTRING  = 0x0182
	LB_GETTOPINDEX   = 0x0196 // sidebar refresh: keep the scroll position (0.8.7 fix14)
	LB_SETTOPINDEX   = 0x0197
	LB_GETITEMHEIGHT = 0x01A1 // sidebar paging: items per page (0.8.7 fix33)

	LBN_SELCHANGE = 1
	LBN_DBLCLK    = 2

	IDOK     = 1
	IDCANCEL = 2

	// trackbar (msctls_trackbar32, comctl32)
	ICC_BAR_CLASSES  = 0x00000002
	TBS_HORZ         = 0x0000
	TBS_AUTOTICKS    = 0x0001
	TBM_GETPOS       = 0x0400
	TBM_SETPOS       = 0x0405
	TBM_SETRANGE     = 0x0406
	TBM_SETTICFREQ   = 0x0414 // WM_USER+20 (0x0408 is TBM_SETRANGEMAX — must not use)
	TBM_SETPAGESIZE  = 0x0415
	TBM_SETLINESIZE  = 0x0417
	TB_LINEUP        = 0
	TB_LINEDOWN      = 1
	TB_PAGEUP        = 2
	TB_PAGEDOWN      = 3
	TB_THUMBPOSITION = 4
	TB_THUMBTRACK    = 5
	TB_TOP           = 6
	TB_BOTTOM        = 7
	TB_ENDTRACK      = 8

	// progress bar (msctls_progress32, comctl32; also ICC_BAR_CLASSES)
	PBS_SMOOTH     = 0x01
	PBM_SETRANGE   = 0x0401
	PBM_SETPOS     = 0x0402
	PBM_SETRANGE32 = 0x0406

	// edit control messages (dumper log view)
	EM_SETSEL      = 0x00B1
	EM_REPLACESEL  = 0x00C2
	EM_SCROLLCARET = 0x00B7

	// combo box
	CB_GETLBTEXT    = 0x0148
	CB_RESETCONTENT = 0x014B

	// SetupDi (ROM dumper COM-port scan; see dumper.go)
	DIGCF_PRESENT         = 0x00000002
	DIGCF_DEVICEINTERFACE = 0x00000010
	SPDRP_DEVICEDESC      = 0
	SPDRP_HARDWAREID      = 1
	SPDRP_FRIENDLYNAME    = 12

	SW_HIDE = 0

	MONITOR_DEFAULTTONEAREST = 2
	SW_SHOW                  = 5
)

type POINT struct{ X, Y int32 }
type RECT struct{ Left, Top, Right, Bottom int32 }

type MSG struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      POINT
	Private uint32
}

type WNDCLASSEXW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type PAINTSTRUCT struct {
	Hdc         uintptr
	FErase      int32
	RcPaint     RECT
	FRestore    int32
	FIncUpdate  int32
	RgbReserved [32]byte
}

type BITMAPINFOHEADER struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type BITMAPINFO struct {
	Header BITMAPINFOHEADER
	Colors [1]uint32
}

type MONITORINFO struct {
	CbSize    uint32
	RcMonitor RECT
	RcWork    RECT
	DwFlags   uint32
}

type OPENFILENAMEW struct {
	LStructSize       uint32
	HwndOwner         uintptr
	HInstance         uintptr
	LpstrFilter       *uint16
	LpstrCustomFilter *uint16
	NMaxCustFilter    uint32
	NFilterIndex      uint32
	LpstrFile         *uint16
	NMaxFile          uint32
	LpstrFileTitle    *uint16
	NMaxFileTitle     uint32
	LpstrInitialDir   *uint16
	LpstrTitle        *uint16
	Flags             uint32
	NFileOffset       uint16
	NFileExtension    uint16
	LpstrDefExt       *uint16
	LCustData         uintptr
	LpfnHook          uintptr
	LpTemplateName    *uint16
	PvReserved        uintptr
	DwReserved        uint32
	FlagsEx           uint32
}

type WAVEFORMATEX struct {
	WFormatTag      uint16
	NChannels       uint16
	NSamplesPerSec  uint32
	NAvgBytesPerSec uint32
	NBlockAlign     uint16
	WBitsPerSample  uint16
	CbSize          uint16
}

type WAVEHDR struct {
	LpData          uintptr
	DwBufferLength  uint32
	DwBytesRecorded uint32
	DwUser          uintptr
	DwFlags         uint32
	DwLoops         uint32
	LpNext          uintptr
	Reserved        uintptr
}

// SCROLLINFO: scrollbar state for the debugger's memory view.
type SCROLLINFO struct {
	CbSize    uint32
	FMask     uint32
	NMin      int32
	NMax      int32
	NPage     uint32
	NPos      int32
	NTrackPos int32
}

// SP_DEVINFO_DATA mirrors the Win32 struct (32 bytes on 64-bit).
type spDevInfoData struct {
	CbSize    uint32
	ClassGuid [16]byte
	DevInst   uint32
	Reserved  uintptr
}

type SIZE struct{ CX, CY int32 }

type TEXTMETRIC struct {
	TmHeight           int32
	TmAscent           int32
	TmDescent          int32
	TmInternalLeading  int32
	TmExternalLeading  int32
	TmAveCharWidth     int32
	TmMaxCharWidth     int32
	TmWeight           int32
	TmOverhang         int32
	TmDigitizedAspectX int32
	TmDigitizedAspectY int32
	TmFirstChar        byte
	TmLastChar         byte
	TmDefaultChar      byte
	TmBreakChar        byte
	TmItalic           byte
	TmUnderlined       byte
	TmStruckOut        byte
	TmPitchAndFamily   byte
	TmCharSet          byte
}

func u16(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

// u16z encodes a string that may contain embedded NULs (dialog filters).
func u16z(s string) *uint16 {
	b := utf16.Encode([]rune(s))
	b = append(b, 0, 0)
	return &b[0]
}

func loword(x uintptr) int { return int(x & 0xFFFF) }
func hiword(x uintptr) int { return int((x >> 16) & 0xFFFF) }

// RAWINPUTDEVICE (16 bytes): UsagePage, Usage, Flags, HwndTarget.
type rawInputDevice struct {
	UsagePage  uint16
	Usage      uint16
	Flags      uint32
	HwndTarget uintptr
}

func msgBox(hwnd uintptr, text, caption string, flags uintptr) {
	pMessageBoxW.Call(hwnd, uintptr(unsafe.Pointer(u16(text))), uintptr(unsafe.Pointer(u16(caption))), flags|MB_SETFOREGROUND)
}

// msgBoxYesNo shows a Yes/No confirmation dialog and reports whether
// the user pressed Yes (used before destructive actions such as a
// save restore, which overwrites the cartridge's save).
func msgBoxYesNo(hwnd uintptr, text, caption string) bool {
	r, _, _ := pMessageBoxW.Call(hwnd, uintptr(unsafe.Pointer(u16(text))), uintptr(unsafe.Pointer(u16(caption))), MB_YESNO|MB_ICONQUESTION|MB_SETFOREGROUND)
	return r == IDYES
}

// msgBoxAskNo is msgBoxYesNo for a question where No is the safe answer:
// No is the default button.
func msgBoxAskNo(hwnd uintptr, text, caption string) bool {
	const warningDefaultNo = 0x30 | 0x100 // MB_ICONWARNING | MB_DEFBUTTON2
	r, _, _ := pMessageBoxW.Call(hwnd, uintptr(unsafe.Pointer(u16(text))), uintptr(unsafe.Pointer(u16(caption))), MB_YESNO|warningDefaultNo|MB_SETFOREGROUND)
	return r == IDYES
}

type INITCOMMONCONTROLSEX struct {
	DwSize uint32
	DwICC  uint32
}

// sendMsg is a thin wrapper around SendMessageW for control messages.
func sendMsg(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	r, _, _ := pSendMessageW.Call(hwnd, uintptr(msg), wp, lp)
	return r
}

// setText sets the text of a window/control.
func setText(hwnd uintptr, s string) {
	pSetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(u16(s))))
}

// showCtl shows or hides a control/window; hwnd 0 is a no-op
// (ShowWindow(0) was one anyway). Dedup trial 2026-12-21.
func showCtl(hwnd uintptr, on bool) {
	if hwnd == 0 {
		return
	}
	cmd := uintptr(SW_HIDE)
	if on {
		cmd = SW_SHOW
	}
	pShowWindow.Call(hwnd, cmd)
}

// bringToFront re-shows an already-open modeless window and
// foregrounds it (the opener's "already open" path).
func bringToFront(hwnd uintptr) {
	pShowWindow.Call(hwnd, SW_SHOW)
	pSetForegroundWindow.Call(hwnd)
}

// getCtlText reads a control's text (WM_GETTEXT), "" when empty.
func getCtlText(hwnd uintptr, capacity int) string {
	buf := make([]uint16, capacity)
	rn, _, _ := pSendMessageW.Call(hwnd, WM_GETTEXT, uintptr(len(buf)), uintptr(unsafe.Pointer(&buf[0])))
	n := int(rn)
	if n <= 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

// addString appends a string to a list/combo box (LB_/CB_ADDSTRING).
// The uintptr conversion stays inside the Call arguments
// (uintptrescapes): converting in a helper like the old ctlText
// hid the text from the GC until the call (2026-12-22, Claude).
func addString(hwnd uintptr, msg uint32, s string) {
	pSendMessageW.Call(hwnd, uintptr(msg), 0, uintptr(unsafe.Pointer(u16(s))))
}

// sendMsgText is sendMsg with a text lParam, same GC reason.
func sendMsgText(hwnd uintptr, msg uint32, wp uintptr, s string) uintptr {
	r, _, _ := pSendMessageW.Call(hwnd, uintptr(msg), wp, uintptr(unsafe.Pointer(u16(s))))
	return r
}

// initBarControls registers the comctl32 trackbar class
// (msctls_trackbar32) for the volume and dump windows.
func initBarControls() {
	icc := INITCOMMONCONTROLSEX{DwSize: uint32(unsafe.Sizeof(INITCOMMONCONTROLSEX{})), DwICC: ICC_BAR_CLASSES}
	pInitCommonControlsEx.Call(uintptr(unsafe.Pointer(&icc)))
}

// registerDialogClass is the shared form of the per-window class
// registration boilerplate (dedup copy, 2026-12-21): standard icon,
// cursor and dialog background, Style 3. Callers keep their own
// registered flag and class name / wndproc.
func registerDialogClass(name string, proc uintptr) {
	icon, _, _ := pLoadIconW.Call(0, 32512)
	brush, _, _ := pGetStockObject.Call(16)
	registerClass(name, proc, icon, brush)
}

// ensureDialogClass registers a dialog class once: the flag check,
// the callback creation (only when actually registering, as
// before) and the flag set were identical in every window file.
func ensureDialogClass(registered *bool, name string, wndproc interface{}) {
	if *registered {
		return
	}
	registerDialogClass(name, syscall.NewCallback(wndproc))
	*registered = true
}

// registerClass is registerDialogClass with the icon and background
// chosen by the caller (main window: embedded icon + black brush;
// debugger memory view: no icon + window brush). Style 3 and the
// standard cursor are the same for every class in the host.
func registerClass(name string, proc, icon, brush uintptr) {
	hinst, _, _ := pGetModuleHandleW.Call(0)
	cursor, _, _ := pLoadCursorW.Call(0, 32512)
	wc := WNDCLASSEXW{
		CbSize:        uint32(unsafe.Sizeof(WNDCLASSEXW{})),
		Style:         3,
		LpfnWndProc:   proc,
		HInstance:     hinst,
		HIcon:         icon,
		HCursor:       cursor,
		HbrBackground: brush,
		LpszClassName: u16(name),
		HIconSm:       icon,
	}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
}

// ------------------------------------------------------------------
// Window template (dedup trial 2026-12-21, リコ's "one template,
// apply each screen to it" idea). Every modeless dialog used to
// repeat the same three blocks: adjust the client rect for the
// caption/borders, centre on the owner, CreateWindowExW; and every
// child control repeated the same 12-argument CreateWindowExW call.
// These helpers are that template. They pass exactly the styles,
// sizes and text pointers the call sites passed before; a control
// whose text was NULL still gets NULL (nil text).
// text is *uint16, not uintptr: a uintptr text argument hid the
// converted string from the GC between conversion and the
// CreateWindowExW call (2026-12-22, Claude). The conversion to
// uintptr happens inside the Call arguments in makeCtl.

// makeCtl creates one child control. style is passed through
// unchanged (callers include WS_CHILD|WS_VISIBLE as before).
func makeCtl(parent uintptr, cls string, text *uint16, style uintptr, x, y, w, h, id int) uintptr {
	hinst, _, _ := pGetModuleHandleW.Call(0)
	c, _, _ := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16(cls))), uintptr(unsafe.Pointer(text)), style,
		uintptr(x), uintptr(y), uintptr(w), uintptr(h), parent, uintptr(id), hinst, 0)
	return c
}

// makeCtlFont is makeCtl plus the WM_SETFONT the debugger / audio
// log / dump / GBA-check windows applied to every control.
func makeCtlFont(parent uintptr, cls string, text *uint16, style uintptr, x, y, w, h, id int, font uintptr) uintptr {
	c := makeCtl(parent, cls, text, style, x, y, w, h, id)
	if c != 0 && font != 0 {
		sendMsg(c, WM_SETFONT, font, 1)
	}
	return c
}

// adjustedSize converts a client size to the outer window size for
// the given (non-WS_VISIBLE) style.
func adjustedSize(clientW, clientH int, style uintptr) (int, int) {
	r := RECT{0, 0, int32(clientW), int32(clientH)}
	pAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&r)), style, 0, 0)
	return int(r.Right - r.Left), int(r.Bottom - r.Top)
}

// createDialog creates a modeless dialog of the given client size,
// centred on owner and clamped to the top-left of the screen,
// exactly as each open* function did inline before. style is the
// base style (caption etc.); WS_VISIBLE is added here, as before.
func createDialog(owner uintptr, class, title string, style uintptr, clientW, clientH int) uintptr {
	w, h := adjustedSize(clientW, clientH, style)
	var mr RECT
	pGetWindowRect.Call(owner, uintptr(unsafe.Pointer(&mr)))
	x := int(mr.Left) + (int(mr.Right-mr.Left)-w)/2
	y := int(mr.Top) + (int(mr.Bottom-mr.Top)-h)/2
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	hinst, _, _ := pGetModuleHandleW.Call(0)
	hwnd, _, _ := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16(class))),
		uintptr(unsafe.Pointer(u16(title))), style|WS_VISIBLE,
		uintptr(x), uintptr(y), uintptr(w), uintptr(h), owner, 0, hinst, 0)
	return hwnd
}

// createFont is the shared CreateFontW call shape. height is the
// signed logical height (negative = character height, as before).
func createFont(height, weight int, charset, quality, pitchFamily uintptr, face string) uintptr {
	f, _, _ := pCreateFontW.Call(uintptr(uint32(int32(height))), 0, 0, 0, uintptr(weight),
		0, 0, 0, charset, 0, 0, quality, pitchFamily,
		uintptr(unsafe.Pointer(u16(face))))
	return f
}

// monoFont is the fixed-width font the debugger and audio log use.
func monoFont() uintptr {
	return createFont(-16, FW_NORMAL, SHIFTJIS_CHARSET, 0, FIXED_PITCH|FF_MODERN, "MS Gothic")
}

// openFileDialog is the shared GetOpenFileNameW shape (dedup trial
// 2026-12-21; was repeated in pickROM and pickGBMemBackup). filter
// is the NUL-separated filter string, initialDir the starting
// folder, title the dialog title. Returns "" when cancelled.
// Flags are unchanged: OFN_FILEMUSTEXIST|OFN_PATHMUSTEXIST|
// OFN_NOCHANGEDIR|OFN_EXPLORER.
func openFileDialog(filter, initialDir, title string) string {
	buf := make([]uint16, 1024)
	ofn := OPENFILENAMEW{
		LStructSize:     uint32(unsafe.Sizeof(OPENFILENAMEW{})),
		HwndOwner:       app.hwnd,
		LpstrFilter:     u16z(filter),
		NFilterIndex:    1,
		LpstrFile:       &buf[0],
		NMaxFile:        uint32(len(buf)),
		LpstrInitialDir: u16(initialDir),
		LpstrTitle:      u16(title),
		Flags:           0x1000 | 0x800 | 0x8 | 0x80000,
	}
	r, _, _ := pGetOpenFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	if r == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}
