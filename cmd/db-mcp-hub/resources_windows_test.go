//go:build desktop

package main

import (
	"debug/pe"
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestCurrentProcessResources(t *testing.T) {
	var module windows.Handle
	if err := windows.GetModuleHandleEx(0, nil, &module); err != nil {
		t.Fatalf("GetModuleHandleEx: %v", err)
	}
	if module == 0 {
		t.Fatal("GetModuleHandleEx returned zero module handle")
	}

	loadImage := user32.NewProc("LoadImageW")
	destroyIcon := user32.NewProc("DestroyIcon")
	const imageIcon = 1

	for _, size := range []int{16, 32, 48, 256} {
		icon, _, callErr := loadImage.Call(
			uintptr(module),
			uintptr(1),
			uintptr(imageIcon),
			uintptr(size),
			uintptr(size),
			0,
		)
		if icon == 0 {
			t.Errorf("LoadImageW(icon id 1, %dx%d) failed: %v", size, size, callErr)
			continue
		}
		if ok, _, destroyErr := destroyIcon.Call(icon); ok == 0 {
			t.Errorf("DestroyIcon(%dx%d) failed: %v", size, size, destroyErr)
		}
	}
}

func TestPackagedWindowsResources(t *testing.T) {
	exe := os.Getenv("HUB_TEST_EXE")
	if exe == "" {
		t.Skip("set HUB_TEST_EXE to test packaged Windows exe resources")
	}

	assertWindowsGUIWithoutExplorer(t, exe)

	const loadLibraryAsDatafile = 0x00000002
	module, err := windows.LoadLibraryEx(exe, 0, loadLibraryAsDatafile)
	if err != nil {
		t.Fatalf("LoadLibraryEx(%s): %v", exe, err)
	}
	defer func() {
		if err := windows.FreeLibrary(module); err != nil {
			t.Errorf("FreeLibrary: %v", err)
		}
	}()

	const (
		rtGroupIcon = 14
		rtVersion   = 16
		rtManifest  = 24
	)

	iconGroup := findAndLoadTestResource(t, module, 1, rtGroupIcon, "icon group id 1")
	if len(iconGroup) < 6 {
		t.Errorf("icon group id 1 is too small: %d bytes", len(iconGroup))
	}

	manifest := findAndLoadTestResource(t, module, 1, rtManifest, "manifest id 1")
	manifestText := strings.ToLower(string(manifest))
	if !strings.Contains(manifestText, "asinvoker") {
		t.Error("manifest id 1 does not contain asInvoker")
	}
	if strings.Contains(manifestText, "requireadministrator") {
		t.Error("manifest id 1 contains requireAdministrator")
	}

	version := findAndLoadTestResource(t, module, 1, rtVersion, "version resource id 1")
	const versionInfoKey = "V\x00S\x00_\x00V\x00E\x00R\x00S\x00I\x00O\x00N\x00_\x00I\x00N\x00F\x00O\x00"
	if !strings.Contains(string(version), versionInfoKey) {
		t.Error("version resource id 1 does not contain VS_VERSION_INFO")
	}
}

func assertWindowsGUIWithoutExplorer(t *testing.T, exe string) {
	t.Helper()

	f, err := pe.Open(exe)
	if err != nil {
		t.Fatalf("open PE %s: %v", exe, err)
	}
	defer f.Close()

	var subsystem uint16
	switch oh := f.OptionalHeader.(type) {
	case *pe.OptionalHeader32:
		subsystem = oh.Subsystem
	case *pe.OptionalHeader64:
		subsystem = oh.Subsystem
	default:
		t.Fatalf("unexpected PE optional header type %T", f.OptionalHeader)
	}
	if subsystem != pe.IMAGE_SUBSYSTEM_WINDOWS_GUI {
		t.Fatalf("HUB_TEST_EXE subsystem = %d, want Windows GUI (%d)", subsystem, pe.IMAGE_SUBSYSTEM_WINDOWS_GUI)
	}

	libs, err := f.ImportedLibraries()
	if err != nil {
		t.Fatalf("ImportedLibraries: %v", err)
	}
	for _, lib := range libs {
		if strings.Contains(strings.ToLower(lib), "explorer") {
			t.Fatalf("HUB_TEST_EXE has an Explorer import dependency: %q", lib)
		}
	}
}

func findAndLoadTestResource(t *testing.T, module windows.Handle, id, typ uintptr, label string) []byte {
	t.Helper()

	res, err := windows.FindResource(module, windows.ResourceID(id), windows.ResourceID(typ))
	if err != nil {
		t.Fatalf("%s: FindResource(%d, %d): %v", label, id, typ, err)
	}
	if res == 0 {
		t.Fatalf("%s: FindResource(%d, %d) returned zero handle", label, id, typ)
	}
	data, err := windows.LoadResourceData(module, res)
	if err != nil {
		t.Fatalf("%s: LoadResourceData: %v", label, err)
	}
	if len(data) == 0 {
		t.Fatalf("%s: resource data is empty", label)
	}
	return data
}
