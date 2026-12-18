//go:build desktop && windows

package main

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestQuoteWindowsArg(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", `""`},
		{"plain", "plain", "plain"},
		{"spaces", `C:\Program Files\DB MCP Hub\db-mcp-hub.exe`, `"C:\Program Files\DB MCP Hub\db-mcp-hub.exe"`},
		{"trailing backslash with spaces", `a b\`, `"a b\\"`},
		{"quote", `a"b`, `"a\"b"`},
		{"backslash quote", `a\"b`, `"a\\\"b"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := quoteWindowsArg(tc.in); got != tc.want {
				t.Fatalf("quoteWindowsArg(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestBuildAutostartCommand(t *testing.T) {
	exe := `C:\Program Files\DB MCP Hub\db-mcp-hub.exe`
	args := []string{"--config", `C:\Data Folder\config.json`, "--host", "0.0.0.0", "--port", "18081", "--no-browser"}
	want := `"C:\Program Files\DB MCP Hub\db-mcp-hub.exe" --config "C:\Data Folder\config.json" --host 0.0.0.0 --port 18081 --no-browser`
	if got := buildAutostartCommand(exe, args); got != want {
		t.Fatalf("buildAutostartCommand() = %q, want %q", got, want)
	}
}

func TestPrepareAutostartArgs(t *testing.T) {
	args := []string{"--config", `data\config.json`, "--host", "127.0.0.1", "--port", "18081", "--no-browser", "-no-browser=false"}
	got := prepareAutostartArgs(args, `C:\Work`)
	want := []string{"--config", filepath.Join(`C:\Work`, `data\config.json`), "--host", "127.0.0.1", "--port", "18081", "--no-browser"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("prepareAutostartArgs() = %#v, want %#v", got, want)
	}
}
