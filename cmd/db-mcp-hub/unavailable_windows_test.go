//go:build desktop

package main

import (
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestTrayDegradedWindowWithoutExplorer(t *testing.T) {
	if useTray(true) {
		t.Skip("Windows taskbar available; this test requires a desktop without Explorer")
	}

	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := probe.Addr().String()
	port := probe.Addr().(*net.TCPAddr).Port
	if err := probe.Close(); err != nil {
		t.Fatal(err)
	}

	cfg := filepath.Join(t.TempDir(), "config.json")
	done := make(chan error, 1)
	go func() {
		done <- run(cfg, "127.0.0.1", port, false, true, true)
	}()

	user32 := windows.NewLazySystemDLL("user32.dll")
	findWindowEx := user32.NewProc("FindWindowExW")
	getWindowThreadProcessID := user32.NewProc("GetWindowThreadProcessId")
	isWindowVisible := user32.NewProc("IsWindowVisible")
	postMessage := user32.NewProc("PostMessageW")

	classPtr := windows.StringToUTF16Ptr("DBMCPHubTray")
	selfPID := uint32(os.Getpid())
	const wmClose = 0x0010

	findTrayWindow := func() uintptr {
		var after uintptr
		for {
			found, _, _ := findWindowEx.Call(0, after, uintptr(unsafe.Pointer(classPtr)), 0)
			if found == 0 {
				return 0
			}
			var pid uint32
			getWindowThreadProcessID.Call(found, uintptr(unsafe.Pointer(&pid)))
			if pid == selfPID {
				return found
			}
			after = found
		}
	}

	var hwnd uintptr
	stopped := false
	defer func() {
		if stopped {
			return
		}
		h := hwnd
		if h == 0 {
			h = findTrayWindow()
		}
		if h == 0 {
			return
		}
		postMessage.Call(h, wmClose, 0, 0)
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
	}()

	deadline := time.Now().Add(10 * time.Second)
	for {
		select {
		case err := <-done:
			stopped = true
			t.Fatalf("service exited before degraded tray window became visible: %v", err)
		default:
		}

		hwnd = findTrayWindow()
		httpOK := isRunningHub("http://"+addr, cfg)
		if hwnd != 0 {
			visible, _, _ := isWindowVisible.Call(hwnd)
			if visible != 0 && httpOK {
				break
			}
		}

		if time.Now().After(deadline) {
			if hwnd == 0 {
				t.Fatalf("DBMCPHubTray window for pid %d not found within 10s (http=%v)", selfPID, httpOK)
			}
			visible, _, _ := isWindowVisible.Call(hwnd)
			t.Fatalf("degraded tray window not visible with HTTP ready within 10s: visible=%v http=%v", visible != 0, httpOK)
		}
		time.Sleep(100 * time.Millisecond)
	}

	if visible, _, _ := isWindowVisible.Call(hwnd); visible == 0 {
		t.Fatal("degraded tray window became invisible")
	}
	if !isRunningHub("http://"+addr, cfg) {
		t.Fatal("HTTP service stopped while degraded tray window was visible")
	}

	if ok, _, err := postMessage.Call(hwnd, wmClose, 0, 0); ok == 0 {
		t.Fatalf("PostMessageW(WM_CLOSE) failed: %v", err)
	}

	select {
	case err := <-done:
		stopped = true
		if err != nil {
			t.Fatalf("service exited with error after WM_CLOSE: %v", err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("service did not exit within 8s after WM_CLOSE")
	}

	portDeadline := time.Now().Add(3 * time.Second)
	for {
		ln, err := net.Listen("tcp", addr)
		if err == nil {
			ln.Close()
			break
		}
		if time.Now().After(portDeadline) {
			t.Fatalf("port %s was not released after shutdown: %v", addr, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
