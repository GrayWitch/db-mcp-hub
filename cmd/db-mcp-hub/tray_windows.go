//go:build desktop

package main

import (
	"errors"
	"log"
	"os"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32          = windows.NewLazySystemDLL("user32.dll")
	shellNotifyIcon = windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconW")
	postMessage     = user32.NewProc("PostMessageW")
	defWindowProc   = user32.NewProc("DefWindowProcW")
)

// Preserve --no-browser on servers and scheduled jobs without Explorer.
// A regular interactive launch should report tray startup failures.
func useTray(noBrowser bool) bool {
	if !noBrowser {
		return true
	}
	shell, _, _ := user32.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("Shell_TrayWnd"))), 0)
	return shell != 0
}

func silentStartup() bool {
	for _, arg := range os.Args[1:] {
		if arg == "--no-browser" || arg == "-no-browser" {
			return true
		}
	}
	return false
}

var lastNotifyError uintptr

var notifyIcon = func(action uintptr, data *iconData) bool {
	r, _, err := shellNotifyIcon.Call(action, uintptr(unsafe.Pointer(data)))
	if r == 0 {
		if errno, ok := err.(syscall.Errno); ok {
			lastNotifyError = uintptr(errno)
		} else if err != nil {
			lastNotifyError = 1
		} else {
			lastNotifyError = 0
		}
		return false
	}
	lastNotifyError = 0
	return true
}

// A GUI executable has no console of its own. Only attach to an existing
// terminal for CLI output, leaving redirected MCP pipes untouched.
func prepareConsole() {
	if h, _ := windows.GetStdHandle(windows.STD_OUTPUT_HANDLE); h != 0 && h != windows.InvalidHandle {
		return
	}
	ok, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("AttachConsole").Call(0xffffffff)
	if ok != 0 {
		if out, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
			os.Stdout, os.Stderr = out, out
			log.SetOutput(out)
		}
	}
}

func showError(message string) {
	windows.MessageBox(0, windows.StringToUTF16Ptr(message), windows.StringToUTF16Ptr("DB MCP Hub"), windows.MB_ICONERROR)
}

// Win32 WNDCLASSW, MSG and NOTIFYICONDATAW. Keep pointer-sized fields
// aligned on both supported Windows release targets (amd64 and arm64).
type windowClass struct {
	style                              uint32
	proc                               uintptr
	classExtra, windowExtra            int32
	instance, icon, cursor, background uintptr
	menu, name                         *uint16
}

type point struct{ x, y int32 }
type message struct {
	hwnd           uintptr
	msg            uint32
	wParam, lParam uintptr
	time           uint32
	pos            point
	private        uint32
}

type iconData struct {
	size                uint32
	hwnd                uintptr
	id, flags, callback uint32
	icon                uintptr
	tip                 [128]uint16
	state, mask         uint32
	info                [256]uint16
	version             uint32
	title               [64]uint16
	infoFlags           uint32
	guid                windows.GUID
	balloonIcon         uintptr
}

const (
	wmDestroy        = 0x2
	wmClose          = 0x10
	wmSetIcon        = 0x80
	wmEndSession     = 0x16
	wmCommand        = 0x111
	wmTimer          = 0x113
	wmLeftUp         = 0x202
	wmRightUp        = 0x205
	wmTray           = 0x8001
	wmStopTray       = 0x8002
	timerRetry       = 1
	timerBalloon     = 2
	menuOpen         = 1
	menuExit         = 2
	menuStartup      = 3
	menuShow         = 4
	buttonOpen       = 0x1001
	buttonStop       = 0x1002
	mfChecked        = 0x8
	nimAdd           = 0
	nimModify        = 1
	nimDelete        = 2
	nifMessage       = 1
	nifIcon          = 2
	nifTip           = 4
	nifInfo          = 0x10
	niifInfo         = 1
	ninBalloonClick  = 0x405
	imageIcon        = 1
	lrDefaultColor   = 0
	smCxIcon         = 11
	smCyIcon         = 12
	smCxSmIcon       = 49
	smCySmIcon       = 50
	iconSmall        = 0
	iconBig          = 1
	wsChild          = 0x40000000
	wsVisible        = 0x10000000
	wsCaption        = 0x00C00000
	wsSysMenu        = 0x00080000
	swHide           = 0
	swShow           = 5
	swShowNoActivate = 4
)

// The window, menu and message loop must belong to the same OS thread.
// Report the hidden window as soon as it exists; tray registration retries in the loop.
func startTray(url string, stop func()) (func(), error) {
	ready := make(chan uintptr, 1)
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		done <- trayLoop(url, stop, ready)
	}()
	select {
	case err := <-done:
		return nil, err
	case hwnd := <-ready:
		return func() {
			postMessage.Call(hwnd, wmStopTray, 0, 0)
			if err := <-done; err != nil {
				log.Print(err)
			}
		}, nil
	}
}

type trayState struct {
	hwnd               uintptr
	menu               uintptr
	url                string
	stop               func()
	data               iconData
	activeData         iconData
	customIcon         uintptr
	defaultIcon        uintptr
	taskbarCreated     uintptr
	registered         bool
	timerActive        bool
	balloonTimerActive bool
	statusShown        bool
	manualShown        bool
	balloonScheduled   bool
	balloonShown       bool
	stopping           bool
	lowIntegrity       bool
	firstFailure       time.Time
}

var (
	trayStatesMu sync.Mutex
	trayStates   = make(map[uintptr]*trayState)
	trayProc     = windows.NewCallback(trayWindowProc)
)

func trayStateFor(hwnd uintptr) *trayState {
	trayStatesMu.Lock()
	st := trayStates[hwnd]
	trayStatesMu.Unlock()
	return st
}

func shellNotify(action uintptr, data *iconData) bool {
	lastNotifyError = 0
	return notifyIcon(action, data)
}

func notifyData(data iconData) (iconData, bool, uintptr, uintptr) {
	if shellNotify(nimAdd, &data) {
		return data, true, 0, 0
	}
	addCode := lastNotifyError
	if shellNotify(nimModify, &data) {
		return data, true, addCode, 0
	}
	return data, false, addCode, lastNotifyError
}

func activateTray(st *trayState, data iconData) {
	st.activeData = data
	st.registered = true
	st.firstFailure = time.Time{}
	stopRetryTimer(st)
	if st.statusShown {
		user32.NewProc("ShowWindow").Call(st.hwnd, swHide)
		st.statusShown = false
	}
	scheduleTrayBalloon(st)
}

func tryRegister(st *trayState) bool {
	var addCode, modifyCode uintptr

	if st.customIcon != 0 {
		candidate := st.data
		candidate.icon = st.customIcon
		candidate.size = uint32(unsafe.Sizeof(candidate))
		if data, ok, ac, mc := notifyData(candidate); ok {
			activateTray(st, data)
			return true
		} else {
			addCode, modifyCode = ac, mc
		}
	}

	fallback := st.data
	fallback.icon = st.defaultIcon
	fallback.size = uint32(unsafe.Offsetof(fallback.guid))
	if data, ok, ac, mc := notifyData(fallback); ok {
		activateTray(st, data)
		return true
	} else {
		addCode, modifyCode = ac, mc
	}

	log.Printf("tray: Shell_NotifyIcon registration failed (NIM_ADD code=%d, NIM_MODIFY code=%d)", addCode, modifyCode)
	return false
}

func attemptRegister(st *trayState) bool {
	if st == nil || st.stopping {
		return false
	}
	if st.registered {
		return true
	}
	if tryRegister(st) {
		return true
	}
	if st.firstFailure.IsZero() {
		st.firstFailure = time.Now()
	}
	if st.lowIntegrity {
		if !st.statusShown {
			log.Print("tray: running at Low Integrity Level; Shell_NotifyIcon is blocked by Windows UIPI")
			setWindowTitle(st.hwnd, "DB MCP Hub · 受限目录模式（托盘不可用）")
			user32.NewProc("ShowWindow").Call(st.hwnd, swShowNoActivate)
			st.statusShown = true
		}
		return false
	}
	maybeShowStatusWindow(st)
	scheduleRetry(st)
	return false
}

func stopRetryTimer(st *trayState) {
	if st.timerActive {
		user32.NewProc("KillTimer").Call(st.hwnd, timerRetry)
		st.timerActive = false
	}
}

func stopBalloonTimer(st *trayState) {
	if st != nil && st.balloonTimerActive {
		user32.NewProc("KillTimer").Call(st.hwnd, timerBalloon)
		st.balloonTimerActive = false
	}
}

func scheduleTrayBalloon(st *trayState) {
	if st == nil || st.balloonScheduled || st.balloonShown || st.stopping || silentStartup() {
		return
	}
	r, _, _ := user32.NewProc("SetTimer").Call(st.hwnd, timerBalloon, 1500, 0)
	if r != 0 {
		st.balloonScheduled = true
		st.balloonTimerActive = true
	}
}

func showTrayBalloon(st *trayState) {
	if st == nil || !st.registered || st.stopping {
		return
	}
	data := st.activeData
	if data.hwnd == 0 {
		data = st.data
	}
	data.flags = nifInfo
	data.size = uint32(unsafe.Sizeof(data))
	data.infoFlags = niifInfo
	copy(data.info[:], windows.StringToUTF16("DB MCP Hub 已启动，位于托盘或隐藏图标区。点击打开控制台，右键托盘图标可停止服务并退出。"))
	data.info[len(data.info)-1] = 0
	copy(data.title[:], windows.StringToUTF16("DB MCP Hub"))
	data.title[len(data.title)-1] = 0
	shellNotify(nimModify, &data)
}

func scheduleRetry(st *trayState) {
	if st.stopping {
		return
	}
	interval := uintptr(1000)
	if !st.firstFailure.IsZero() && time.Since(st.firstFailure) >= 5*time.Second {
		interval = 10000
	}
	r, _, _ := user32.NewProc("SetTimer").Call(st.hwnd, timerRetry, interval, 0)
	st.timerActive = r != 0
	if r == 0 {
		log.Print("tray: SetTimer failed")
	}
}

func maybeShowStatusWindow(st *trayState) {
	if st == nil || st.registered || st.statusShown || st.firstFailure.IsZero() {
		return
	}
	if time.Since(st.firstFailure) < 5*time.Second {
		return
	}
	setWindowTitle(st.hwnd, "DB MCP Hub · 服务运行中 · 正在恢复托盘")
	user32.NewProc("ShowWindow").Call(st.hwnd, swShowNoActivate)
	st.statusShown = true
}

func removeNotification(st *trayState) {
	if st == nil || !st.registered {
		return
	}
	data := st.activeData
	if data.hwnd == 0 {
		data = st.data
	}
	if !shellNotify(nimDelete, &data) {
		log.Printf("tray: NIM_DELETE failed (code=%d)", lastNotifyError)
	}
	st.registered = false
}

func cleanupTray(st *trayState) {
	if st == nil {
		return
	}
	stopRetryTimer(st)
	stopBalloonTimer(st)
	removeNotification(st)
	trayStatesMu.Lock()
	delete(trayStates, st.hwnd)
	trayStatesMu.Unlock()
}

func quitTray(st *trayState) {
	if st == nil {
		return
	}
	if st.stopping {
		user32.NewProc("PostQuitMessage").Call(0)
		return
	}
	st.stopping = true
	stopRetryTimer(st)
	stopBalloonTimer(st)
	removeNotification(st)
	user32.NewProc("PostQuitMessage").Call(0)
	if st.stop != nil {
		st.stop()
	}
}

func openTrayURL(st *trayState) {
	if err := openBrowser(st.url); err != nil {
		showError(err.Error())
	}
}

func setWindowTitle(hwnd uintptr, title string) {
	user32.NewProc("SetWindowTextW").Call(hwnd, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(title))))
}

func showServiceWindow(st *trayState) {
	if st == nil {
		return
	}
	st.manualShown = true
	setWindowTitle(st.hwnd, "DB MCP Hub · 服务运行中")
	user32.NewProc("ShowWindow").Call(st.hwnd, swShow)
	user32.NewProc("SetForegroundWindow").Call(st.hwnd)
}

func toggleTrayAutostart(st *trayState) {
	enabled := !autostartEnabled()
	if err := setAutostart(enabled); err != nil {
		showError(err.Error())
		return
	}
	flags := uintptr(0)
	if enabled {
		flags = mfChecked
	}
	user32.NewProc("CheckMenuItem").Call(st.menu, menuStartup, flags)
}

func trayWindowProc(hwnd, msg, w, l uintptr) uintptr {
	st := trayStateFor(hwnd)
	if st == nil {
		r, _, _ := defWindowProc.Call(hwnd, msg, w, l)
		return r
	}

	if st.taskbarCreated != 0 && msg == st.taskbarCreated {
		st.registered = false
		attemptRegister(st)
		return 0
	}

	switch msg {
	case wmTimer:
		if w == timerRetry {
			attemptRegister(st)
		} else if w == timerBalloon {
			user32.NewProc("KillTimer").Call(hwnd, timerBalloon)
			st.balloonTimerActive = false
			st.balloonShown = true
			showTrayBalloon(st)
		}
		return 0
	case wmTray:
		switch l & 0xffff {
		case ninBalloonClick:
			openTrayURL(st)
		case wmLeftUp:
			openTrayURL(st)
		case wmRightUp:
			var p point
			user32.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&p)))
			user32.NewProc("SetForegroundWindow").Call(hwnd)
			user32.NewProc("TrackPopupMenu").Call(st.menu, 2, uintptr(p.x), uintptr(p.y), 0, hwnd, 0)
			postMessage.Call(hwnd, 0, 0, 0)
		}
		return 0
	case wmCommand:
		id := w & 0xffff
		switch id {
		case menuShow:
			showServiceWindow(st)
		case menuOpen, buttonOpen:
			openTrayURL(st)
		case menuStartup:
			toggleTrayAutostart(st)
		case menuExit, buttonStop:
			quitTray(st)
		}
		return 0
	case wmClose:
		if st.registered && st.manualShown {
			user32.NewProc("ShowWindow").Call(hwnd, swHide)
			st.manualShown = false
		} else {
			quitTray(st)
		}
		return 0
	case wmEndSession:
		if w != 0 {
			quitTray(st)
		}
		return 0
	case wmStopTray:
		st.stopping = true
		stopRetryTimer(st)
		stopBalloonTimer(st)
		removeNotification(st)
		user32.NewProc("PostQuitMessage").Call(0)
		return 0
	case wmDestroy:
		user32.NewProc("PostQuitMessage").Call(0)
		return 0
	default:
		r, _, _ := defWindowProc.Call(hwnd, msg, w, l)
		return r
	}
}

func trayLoop(url string, stop func(), ready chan<- uintptr) error {
	var instance windows.Handle
	if err := windows.GetModuleHandleEx(windows.GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT, nil, &instance); err != nil {
		return err
	}

	menu, _, err := user32.NewProc("CreatePopupMenu").Call()
	if menu == 0 {
		if err == nil {
			err = errors.New("CreatePopupMenu failed")
		}
		return err
	}
	defer user32.NewProc("DestroyMenu").Call(menu)

	startupFlags := uintptr(0)
	if autostartEnabled() {
		startupFlags = mfChecked
	}
	for _, item := range []struct {
		flags, id uintptr
		label     string
	}{
		{1, 0, "DB MCP Hub · 运行中"},
		{0, menuShow, "显示服务窗口"},
		{0, menuOpen, "打开控制台"},
		{startupFlags, menuStartup, "登录时启动"},
		{0x800, 0, ""},
		{0, menuExit, "停止服务并退出"},
	} {
		label := windows.StringToUTF16Ptr(item.label)
		ok, _, err := user32.NewProc("AppendMenuW").Call(menu, item.flags, item.id, uintptr(unsafe.Pointer(label)))
		if ok == 0 {
			if err == nil {
				err = errors.New("AppendMenuW failed")
			}
			return err
		}
	}

	data := iconData{id: 1, callback: wmTray, flags: nifMessage | nifIcon | nifTip}
	data.size = uint32(unsafe.Sizeof(data))
	copy(data.tip[:127], windows.StringToUTF16("DB MCP Hub · 运行中\n"+url))

	taskbarCreated, _, _ := user32.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("TaskbarCreated"))))
	if taskbarCreated == 0 {
		log.Print("tray: RegisterWindowMessageW(TaskbarCreated) failed")
	}

	smCxSm, _, _ := user32.NewProc("GetSystemMetrics").Call(smCxSmIcon)
	smCySm, _, _ := user32.NewProc("GetSystemMetrics").Call(smCySmIcon)
	customIcon, iconErr := loadImageIcon(instance, int(smCxSm), int(smCySm))
	if customIcon == 0 {
		if iconErr != nil {
			log.Printf("tray: application icon resource unavailable: %v", iconErr)
		}
		customIcon, iconErr = databaseIcon()
		if iconErr != nil {
			log.Printf("tray: custom icon creation failed: %v", iconErr)
		}
	}
	if customIcon == 0 {
		log.Print("tray: using default application icon")
	}
	if customIcon != 0 {
		defer user32.NewProc("DestroyIcon").Call(customIcon)
	}
	windowIcon := customIcon
	smCx, _, _ := user32.NewProc("GetSystemMetrics").Call(smCxIcon)
	smCy, _, _ := user32.NewProc("GetSystemMetrics").Call(smCyIcon)
	if icon, _ := loadImageIcon(instance, int(smCx), int(smCy)); icon != 0 {
		windowIcon = icon
		defer user32.NewProc("DestroyIcon").Call(windowIcon)
	}
	defaultIcon, _, _ := user32.NewProc("LoadIconW").Call(0, 32512)
	if customIcon != 0 {
		data.icon = customIcon
	} else {
		data.icon = defaultIcon
	}
	if data.icon == 0 {
		log.Print("tray: no notification icon available")
	}

	cursor, _, _ := user32.NewProc("LoadCursorW").Call(0, 32512)
	class := windowClass{
		proc:       trayProc,
		instance:   uintptr(instance),
		icon:       windowIcon,
		cursor:     cursor,
		background: 6,
		name:       windows.StringToUTF16Ptr("DBMCPHubTray"),
	}
	atom, _, err := user32.NewProc("RegisterClassW").Call(uintptr(unsafe.Pointer(&class)))
	if atom == 0 {
		if err == nil {
			err = errors.New("RegisterClassW failed")
		}
		return err
	}
	defer user32.NewProc("UnregisterClassW").Call(atom, uintptr(instance))

	lowIntegrity := isLowIntegrity()
	screenW, _, _ := user32.NewProc("GetSystemMetrics").Call(0)
	screenH, _, _ := user32.NewProc("GetSystemMetrics").Call(1)
	winH := 150
	if lowIntegrity {
		winH = 168
	}
	x := (int(screenW) - 480) / 2
	y := (int(screenH) - winH) / 2
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	title := windows.StringToUTF16Ptr("DB MCP Hub · 服务运行中")
	hwnd, _, err := user32.NewProc("CreateWindowExW").Call(
		0,
		atom,
		uintptr(unsafe.Pointer(title)),
		wsCaption|wsSysMenu,
		uintptr(x), uintptr(y), 480, uintptr(winH),
		0, 0, uintptr(instance), 0,
	)
	if hwnd == 0 {
		if err == nil {
			err = errors.New("CreateWindowExW failed")
		}
		return err
	}
	defer user32.NewProc("DestroyWindow").Call(hwnd)

	if customIcon != 0 {
		user32.NewProc("SendMessageW").Call(hwnd, wmSetIcon, iconSmall, customIcon)
	}
	if windowIcon != 0 {
		user32.NewProc("SendMessageW").Call(hwnd, wmSetIcon, iconBig, windowIcon)
	}
	createChild := func(className, text string, style uintptr, cx, cy, width, height, id int) uintptr {
		cls := windows.StringToUTF16Ptr(className)
		txt := windows.StringToUTF16Ptr(text)
		child, _, _ := user32.NewProc("CreateWindowExW").Call(
			0,
			uintptr(unsafe.Pointer(cls)),
			uintptr(unsafe.Pointer(txt)),
			style,
			uintptr(cx), uintptr(cy), uintptr(width), uintptr(height),
			hwnd, uintptr(id), uintptr(instance), 0,
		)
		return child
	}
	statusText := url
	statusH := 40
	btnY := 75
	if lowIntegrity {
		statusText = url + "\r\n当前目录为 Windows 低完整性受限区，托盘和浏览器拉起受限，请移至普通目录运行"
		statusH = 52
		btnY = 88
	}
	createChild("STATIC", statusText, wsChild|wsVisible, 20, 18, 440, statusH, 0)
	createChild("BUTTON", "打开控制台", wsChild|wsVisible, 105, btnY, 120, 30, buttonOpen)
	createChild("BUTTON", "停止服务并退出", wsChild|wsVisible, 235, btnY, 165, 30, buttonStop)

	data.hwnd = hwnd
	st := &trayState{
		hwnd:           hwnd,
		menu:           menu,
		url:            url,
		stop:           stop,
		data:           data,
		customIcon:     customIcon,
		defaultIcon:    defaultIcon,
		taskbarCreated: taskbarCreated,
		lowIntegrity:   lowIntegrity,
	}
	trayStatesMu.Lock()
	trayStates[hwnd] = st
	trayStatesMu.Unlock()
	defer cleanupTray(st)

	ready <- hwnd
	attemptRegister(st)

	getMessage := user32.NewProc("GetMessageW")
	dispatch := user32.NewProc("DispatchMessageW")
	var m message
	for {
		r, _, err := getMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		switch int32(r) {
		case -1:
			if err == nil {
				err = errors.New("GetMessageW failed")
			}
			return err
		case 0:
			return nil
		}
		dispatch.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func loadImageIcon(instance windows.Handle, cx, cy int) (uintptr, error) {
	h, _, err := user32.NewProc("LoadImageW").Call(uintptr(instance), 1, imageIcon, uintptr(cx), uintptr(cy), lrDefaultColor)
	if h == 0 {
		if err == nil {
			err = errors.New("LoadImageW failed")
		}
		return 0, err
	}
	return h, nil
}

// Small blue database glyph, with transparent corners for light and dark taskbars.
func databaseIcon() (uintptr, error) {
	rows := [...]string{
		"    bbbbbbbb    ",
		"  bbwwwwwwwwbb  ",
		" bwwwwwwwwwwwwb ",
		" bbbwwwwwwwwbbb ",
		" bbbbbbbbbbbbbb ",
		" bwwbbbbbbbbwwb ",
		" bbwwwwwwwwwwbb ",
		" bbbbbbbbbbbbbb ",
		" bbbbbbbbbbbbbb ",
		" bwwbbbbbbbbwwb ",
		" bbwwwwwwwwwwbb ",
		" bbbbbbbbbbbbbb ",
		" bbbbbbbbbbbbbb ",
		" bwwbbbbbbbbwwb ",
		"  bbwwwwwwwwbb  ",
		"    bbbbbbbb    ",
	}
	var mask [32]byte
	var pixels [256]uint32
	for y, row := range rows {
		for x, c := range row {
			i := y*16 + x
			switch c {
			case 'b':
				pixels[i] = 0xff2563eb
			case 'w':
				pixels[i] = 0xffffffff
			default:
				mask[i/8] |= 0x80 >> (i % 8)
			}
		}
	}
	h, _, err := user32.NewProc("CreateIcon").Call(0, 16, 16, 1, 32, uintptr(unsafe.Pointer(&mask[0])), uintptr(unsafe.Pointer(&pixels[0])))
	if h == 0 {
		return 0, err
	}
	return h, nil
}
