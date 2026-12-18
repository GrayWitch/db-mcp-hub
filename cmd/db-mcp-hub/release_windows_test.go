//go:build desktop

package main

import (
	"bufio"
	"context"
	"debug/pe"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Set HUB_TEST_EXE to the Windows release binary on a machine with Explorer.
// Only message the hidden window belonging to the child process we launched.
func TestWindowsRelease(t *testing.T) {
	exe := os.Getenv("HUB_TEST_EXE")
	if exe == "" {
		t.Skip("set HUB_TEST_EXE to test a packaged Windows GUI binary")
	}
	f, err := pe.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if f.OptionalHeader.(*pe.OptionalHeader64).Subsystem != pe.IMAGE_SUBSYSTEM_WINDOWS_GUI {
		t.Fatal("release would open a console")
	}
	cfg := filepath.Join(t.TempDir(), "config.json")
	launch := func(t *testing.T, args ...string) *exec.Cmd {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		t.Cleanup(cancel)
		cmd := exec.CommandContext(ctx, exe, append([]string{"--config", cfg}, args...)...)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		return cmd
	}
	t.Run("stdio", func(t *testing.T) {
		cmd := launch(t, "--stdio")
		in, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer cmd.Process.Kill()
		fmt.Fprintln(in, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"smoke","version":"1"}}}`)
		line, err := bufio.NewReader(out).ReadString('\n')
		if err != nil || !json.Valid([]byte(line)) || !strings.Contains(line, "db-mcp-hub") {
			t.Fatalf("initialize: %s %v", line, err)
		}
		in.Close()
		if err := cmd.Wait(); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("tray", func(t *testing.T) {
		if !useTray(true) {
			t.Skip("Windows taskbar unavailable on this desktop")
		}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := ln.Addr().String()
		_, port, _ := net.SplitHostPort(addr)
		ln.Close()
		cmd := launch(t, "--no-browser", "--port", port)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer cmd.Process.Kill()
		deadline := time.Now().Add(8 * time.Second)
		for !isRunningHub("http://"+addr, cfg) {
			if time.Now().After(deadline) {
				t.Fatal("tray registration or HTTP startup failed")
			}
			time.Sleep(100 * time.Millisecond)
		}
		find := user32.NewProc("FindWindowExW")
		class := windows.StringToUTF16Ptr("DBMCPHubTray")
		var hwnd uintptr
		for {
			hwnd, _, _ = find.Call(0, hwnd, uintptr(unsafe.Pointer(class)), 0)
			if hwnd == 0 {
				t.Fatal("missing tray window")
			}
			var pid uint32
			user32.NewProc("GetWindowThreadProcessId").Call(hwnd, uintptr(unsafe.Pointer(&pid)))
			if int(pid) == cmd.Process.Pid {
				break
			}
		}
		if visible, _, _ := user32.NewProc("IsWindowVisible").Call(hwnd); visible != 0 {
			t.Fatal("tray window is visible")
		}
		if ok, _, err := postMessage.Call(hwnd, wmCommand, menuExit, 0); ok == 0 {
			t.Fatal(err)
		}
		if err := cmd.Wait(); err != nil {
			t.Fatal(err)
		}
		ln, err = net.Listen("tcp", addr)
		if err != nil {
			t.Fatalf("port not released: %v", err)
		}
		ln.Close()
	})
}

// Exercise the real Win32 menu, hidden window, message loop and HTTP shutdown
// on desktops without Explorer. Only the shell notification call is replaced.
func TestTrayLifecycle(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	prev := notifyIcon
	defer func() { notifyIcon = prev }()
	added := make(chan uintptr, 2)
	removed := make(chan struct{})
	notifyIcon = func(action uintptr, data *iconData) bool {
		if data.size != 976 || data.icon == 0 || data.hwnd == 0 {
			return false
		}
		switch action {
		case nimAdd:
			added <- data.hwnd
		case nimDelete:
			close(removed)
		}
		return true
	}
	cfg := filepath.Join(t.TempDir(), "config.json")
	done := make(chan error, 1)
	go func() { done <- run(cfg, "127.0.0.1", port, false, true, true) }()
	var hwnd uintptr
	select {
	case err := <-done:
		t.Fatalf("failed before tray registration: %v", err)
	case hwnd = <-added:
	case <-time.After(5 * time.Second):
		t.Fatal("tray registration timed out")
	}
	if visible, _, _ := user32.NewProc("IsWindowVisible").Call(hwnd); visible != 0 {
		t.Error("tray window is visible")
	}
	if !isRunningHub("http://"+addr, cfg) {
		t.Error("HTTP status unavailable on port " + strconv.Itoa(port))
	}
	if ok, _, err := postMessage.Call(hwnd, wmCommand, menuExit, 0); ok == 0 {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("tray exit timed out")
	}
	select {
	case <-removed:
	default:
		t.Fatal("missing icon removal")
	}
	ln, err = net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	ln.Close()
}
