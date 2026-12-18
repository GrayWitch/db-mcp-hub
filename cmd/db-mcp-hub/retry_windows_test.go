//go:build desktop

package main

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func retryTestFreePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

func retryTestWindowVisible(hwnd uintptr) bool {
	visible, _, _ := user32.NewProc("IsWindowVisible").Call(hwnd)
	return visible != 0
}

func retryTestFindWindow() uintptr {
	find := user32.NewProc("FindWindowExW")
	class := windows.StringToUTF16Ptr("DBMCPHubTray")
	pid := uint32(os.Getpid())
	var after uintptr
	for {
		hwnd, _, _ := find.Call(0, after, uintptr(unsafe.Pointer(class)), 0)
		if hwnd == 0 {
			return 0
		}
		var windowPID uint32
		user32.NewProc("GetWindowThreadProcessId").Call(hwnd, uintptr(unsafe.Pointer(&windowPID)))
		if windowPID == pid {
			return hwnd
		}
		after = hwnd
	}
}

func retryTestWaitWindow(t *testing.T, timeout time.Duration) uintptr {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if hwnd := retryTestFindWindow(); hwnd != 0 {
			return hwnd
		}
		if time.Now().After(deadline) {
			t.Fatal("tray window not found")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func retryTestPortReleased(t *testing.T, addr string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		ln, err := net.Listen("tcp", addr)
		if err == nil {
			ln.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("port %s not released: %v", addr, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

type retryTestHub struct {
	t        *testing.T
	cfg      string
	addr     string
	done     chan error
	hwnd     uintptr
	finished bool
}

func retryTestStartHub(t *testing.T, cfg string, port int, fake func(uintptr, *iconData) bool) *retryTestHub {
	t.Helper()
	prev := notifyIcon
	notifyIcon = fake
	h := &retryTestHub{
		t:    t,
		cfg:  cfg,
		addr: net.JoinHostPort("127.0.0.1", strconv.Itoa(port)),
		done: make(chan error, 1),
	}
	t.Cleanup(func() {
		h.cleanup(prev)
	})
	go func() {
		h.done <- run(cfg, "127.0.0.1", port, false, true, true)
	}()
	return h
}

func (h *retryTestHub) wait(desc string, timeout time.Duration, cond func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return
		}
		select {
		case err := <-h.done:
			h.finished = true
			h.t.Fatalf("%s: hub exited early: %v", desc, err)
		default:
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("%s: timed out", desc)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (h *retryTestHub) exit(hwnd uintptr) {
	h.t.Helper()
	if hwnd == 0 {
		h.t.Fatal("missing tray window")
	}
	if ok, _, err := postMessage.Call(hwnd, wmClose, 0, 0); ok == 0 {
		h.t.Fatalf("post WM_CLOSE: %v", err)
	}
	select {
	case err := <-h.done:
		h.finished = true
		if err != nil {
			h.t.Fatalf("run returned error: %v", err)
		}
	case <-time.After(10 * time.Second):
		h.t.Fatal("timed out waiting for hub exit")
	}
}

func (h *retryTestHub) cleanup(prev func(uintptr, *iconData) bool) {
	if !h.finished {
		select {
		case <-h.done:
			h.finished = true
		default:
		}
	}
	if !h.finished {
		hwnd := h.hwnd
		if hwnd == 0 {
			deadline := time.Now().Add(2 * time.Second)
			for hwnd == 0 && time.Now().Before(deadline) {
				hwnd = retryTestFindWindow()
				if hwnd == 0 {
					time.Sleep(20 * time.Millisecond)
				}
			}
		}
		if hwnd != 0 {
			postMessage.Call(hwnd, wmClose, 0, 0)
		}
		select {
		case <-h.done:
		case <-time.After(10 * time.Second):
		}
		h.finished = true
	}
	notifyIcon = prev
}

func TestTrayRetryKeepsHTTPAlive(t *testing.T) {
	port := retryTestFreePort(t)
	cfg := filepath.Join(t.TempDir(), "config.json")
	var allow int32
	var addAttempts, success, addSuccess, deleteCalls int32
	fake := func(action uintptr, data *iconData) bool {
		if action == nimDelete {
			atomic.AddInt32(&deleteCalls, 1)
			return true
		}
		if atomic.LoadInt32(&allow) == 0 {
			if action == nimAdd {
				atomic.AddInt32(&addAttempts, 1)
			}
			return false
		}
		atomic.AddInt32(&success, 1)
		if action == nimAdd {
			atomic.AddInt32(&addSuccess, 1)
		}
		return true
	}
	h := retryTestStartHub(t, cfg, port, fake)
	h.wait("HTTP server ready with failed tray registration", 10*time.Second, func() bool {
		return isRunningHub("http://"+h.addr, cfg)
	})
	h.wait("initial tray registration attempt", 3*time.Second, func() bool {
		return atomic.LoadInt32(&addAttempts) > 0
	})
	if got := atomic.LoadInt32(&success); got != 0 {
		t.Fatalf("unexpected successful notification call before retry: %d", got)
	}
	hwnd := retryTestWaitWindow(t, 2*time.Second)
	h.hwnd = hwnd
	atomic.StoreInt32(&allow, 1)
	h.wait("tray icon retry to succeed via WM_TIMER", 5*time.Second, func() bool {
		return atomic.LoadInt32(&success) > 0
	})
	h.wait("status window hidden after icon recovery", 2*time.Second, func() bool {
		return !retryTestWindowVisible(hwnd)
	})
	msg, _, _ := user32.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("TaskbarCreated"))))
	if msg == 0 {
		t.Fatal("RegisterWindowMessageW(TaskbarCreated) returned 0")
	}
	beforeAdd := atomic.LoadInt32(&addSuccess)
	if ok, _, err := postMessage.Call(hwnd, msg, 0, 0); ok == 0 {
		t.Fatalf("post TaskbarCreated: %v", err)
	}
	h.wait("TaskbarCreated re-register icon", 3*time.Second, func() bool {
		return atomic.LoadInt32(&addSuccess) > beforeAdd
	})
	h.exit(hwnd)
	if atomic.LoadInt32(&deleteCalls) == 0 {
		t.Fatal("tray icon was not removed on exit")
	}
	retryTestPortReleased(t, h.addr)
}

func TestTrayUnavailableCanExit(t *testing.T) {
	port := retryTestFreePort(t)
	cfg := filepath.Join(t.TempDir(), "config.json")
	var calls int32
	fake := func(action uintptr, data *iconData) bool {
		atomic.AddInt32(&calls, 1)
		return false
	}
	h := retryTestStartHub(t, cfg, port, fake)
	h.wait("HTTP server ready with tray unavailable", 10*time.Second, func() bool {
		return isRunningHub("http://"+h.addr, cfg)
	})
	hwnd := retryTestWaitWindow(t, 2*time.Second)
	h.hwnd = hwnd
	h.wait("status window shown after repeated registration failures", 8*time.Second, func() bool {
		return retryTestWindowVisible(hwnd)
	})
	h.wait("HTTP remains available while tray unavailable", 4*time.Second, func() bool {
		return isRunningHub("http://"+h.addr, cfg)
	})
	if atomic.LoadInt32(&calls) == 0 {
		t.Fatal("notifyIcon was never attempted")
	}
	h.exit(hwnd)
	retryTestPortReleased(t, h.addr)
}
