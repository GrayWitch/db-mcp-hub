package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"
)

func TestIsRunningHub(t *testing.T) {
	for _, tc := range []struct {
		name, path, app string
		want            bool
	}{
		{"same instance", "config.json", "db-mcp-hub", true},
		{"different config", "other.json", "db-mcp-hub", false},
		{"unrelated service", "config.json", "other-service", false},
		{"plain HTTP 200", "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/auth/status" {
					http.NotFound(w, r)
					return
				}
				if tc.path == "" {
					w.Write([]byte("OK"))
					return
				}
				json.NewEncoder(w).Encode(map[string]string{
					"app":      tc.app,
					"instance": instanceFingerprint("http://"+r.Host, tc.path),
				})
			}))
			defer srv.Close()
			if got := isRunningHub(srv.URL, "config.json"); got != tc.want {
				t.Fatalf("isRunningHub = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestValidateBrowserURL(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		wantErr   bool
	}{
		{"http ok", "http://127.0.0.1:29481", false},
		{"https ok", "https://example.com/path", false},
		{"missing host", "http:///nohost", true},
		{"control char", "http://127.0.0.1/\n", true},
		{"not http", "file:///tmp/a", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateBrowserURL(tc.raw); (err != nil) != tc.wantErr {
				t.Fatalf("validateBrowserURL(%q) error = %v, wantErr %v", tc.raw, err, tc.wantErr)
			}
		})
	}
}

func TestShouldAutoOpenBrowser(t *testing.T) {
	if shouldAutoOpenBrowser(runOptions{noBrowser: true, openBrowser: true, tray: true}) {
		t.Fatal("--no-browser should take precedence")
	}
	if !shouldAutoOpenBrowser(runOptions{tray: false}) {
		t.Fatal("non-tray mode should auto open")
	}
	if !shouldAutoOpenBrowser(runOptions{openBrowser: true, tray: true}) {
		t.Fatal("--open-browser should open in tray mode")
	}
	if runtime.GOOS == "windows" && shouldAutoOpenBrowser(runOptions{tray: true}) {
		t.Fatal("Windows tray mode should stay in tray by default")
	}
}
