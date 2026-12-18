package clientcfg

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func newTestInstaller(t *testing.T) *Installer {
	t.Helper()
	return &Installer{HomeDir: t.TempDir()}
}

func readJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 %s 失败: %v", path, err)
	}
	var obj map[string]any
	if err := json.Unmarshal(data, &obj); err != nil {
		t.Fatalf("解析 %s 失败: %v\n内容: %s", path, err, string(data))
	}
	return obj
}

func statusByID(t *testing.T, list []ClientStatus, id string) ClientStatus {
	t.Helper()
	for _, st := range list {
		if st.ID == id {
			return st
		}
	}
	t.Fatalf("未找到客户端 %s", id)
	return ClientStatus{}
}

func TestNewInstaller(t *testing.T) {
	in := NewInstaller()
	if in == nil {
		t.Fatal("NewInstaller() 返回 nil")
	}
	if h, err := os.UserHomeDir(); err == nil && in.HomeDir != h {
		t.Fatalf("HomeDir = %q, want %q", in.HomeDir, h)
	}
}

func TestDetectAllFreshHome(t *testing.T) {
	in := newTestInstaller(t)
	home := in.HomeDir

	statuses := in.DetectAll("")
	if len(statuses) != 4 {
		t.Fatalf("DetectAll 返回 %d 个客户端, want 4", len(statuses))
	}

	wantIDs := []string{"antigravity", "pi", "cursor", "claude_code"}
	for i, want := range wantIDs {
		if statuses[i].ID != want {
			t.Errorf("statuses[%d].ID = %q, want %q", i, statuses[i].ID, want)
		}
	}

	expected := map[string]string{
		"antigravity": filepath.Join(home, ".gemini", "config", "mcp_config.json"),
		"pi":          filepath.Join(home, ".pi", "agent", "mcp.json"),
		"cursor":      filepath.Join(home, ".cursor", "mcp.json"),
		"claude_code": filepath.Join(home, ".claude.json"),
	}

	for _, st := range statuses {
		if st.ConfigPath != expected[st.ID] {
			t.Errorf("%s ConfigPath = %q, want %q", st.ID, st.ConfigPath, expected[st.ID])
		}
		if st.Detected {
			t.Errorf("%s 应未检测到", st.ID)
		}
		if st.Configured {
			t.Errorf("%s 应未配置", st.ID)
		}
		if st.CurrentURL != "" {
			t.Errorf("%s CurrentURL = %q, want empty", st.ID, st.CurrentURL)
		}
		if st.Name == "" {
			t.Errorf("%s Name 不应为空", st.ID)
		}
	}

	// Detection must be read-only.
	for _, st := range statuses {
		if _, err := os.Stat(st.ConfigPath); !os.IsNotExist(err) {
			t.Errorf("检测不应创建配置文件 %s", st.ConfigPath)
		}
	}
}

func TestDetectExistingClients(t *testing.T) {
	in := newTestInstaller(t)
	home := in.HomeDir

	// Cursor detected by directory only.
	if err := os.MkdirAll(filepath.Join(home, ".cursor"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Claude detected by config file only.
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Antigravity config with existing hub entry.
	agPath := filepath.Join(home, ".gemini", "config", "mcp_config.json")
	if err := os.MkdirAll(filepath.Dir(agPath), 0o755); err != nil {
		t.Fatal(err)
	}
	agContent := `{"mcpServers":{"db-mcp-hub":{"url":"http://127.0.0.1:18080/mcp"}}}`
	if err := os.WriteFile(agPath, []byte(agContent), 0o600); err != nil {
		t.Fatal(err)
	}

	statuses := in.DetectAll("db-mcp-hub")

	cursor := statusByID(t, statuses, "cursor")
	if !cursor.Detected || cursor.Configured {
		t.Errorf("cursor 状态 = %+v, want Detected=true Configured=false", cursor)
	}

	claude := statusByID(t, statuses, "claude_code")
	if !claude.Detected || claude.Configured {
		t.Errorf("claude_code 状态 = %+v, want Detected=true Configured=false", claude)
	}

	ag := statusByID(t, statuses, "antigravity")
	if !ag.Detected || !ag.Configured {
		t.Errorf("antigravity 状态 = %+v, want Detected=true Configured=true", ag)
	}
	if ag.CurrentURL != "http://127.0.0.1:18080/mcp" {
		t.Errorf("antigravity CurrentURL = %q", ag.CurrentURL)
	}

	pi := statusByID(t, statuses, "pi")
	if pi.Detected || pi.Configured {
		t.Errorf("pi 状态 = %+v, want 未检测/未配置", pi)
	}

	// Custom server name lookup.
	piPath := filepath.Join(home, ".pi", "agent", "mcp.json")
	if err := os.MkdirAll(filepath.Dir(piPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(piPath, []byte(`{"mcpServers":{"custom":{"url":"http://x/mcp"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	statuses = in.DetectAll("custom")
	pi = statusByID(t, statuses, "pi")
	if !pi.Configured || pi.CurrentURL != "http://x/mcp" {
		t.Errorf("pi(custom) 状态 = %+v", pi)
	}
	if statusByID(t, statuses, "antigravity").Configured {
		t.Error("antigravity 不应匹配 custom server")
	}
}

func TestInstallMCPAntigravityAndBackup(t *testing.T) {
	in := newTestInstaller(t)
	const url1 = "http://127.0.0.1:18080/mcp"
	const url2 = "http://127.0.0.1:19090/mcp"

	st, err := in.InstallMCP("antigravity", "", url1, " secret-token ")
	if err != nil {
		t.Fatalf("InstallMCP 失败: %v", err)
	}
	if !st.Detected || !st.Configured || st.CurrentURL != url1 {
		t.Fatalf("安装后状态 = %+v", st)
	}

	cfgPath := filepath.Join(in.HomeDir, ".gemini", "config", "mcp_config.json")
	obj := readJSON(t, cfgPath)
	servers, ok := obj["mcpServers"].(map[string]any)
	if !ok {
		t.Fatalf("缺少 mcpServers: %#v", obj)
	}
	entry, ok := servers["db-mcp-hub"].(map[string]any)
	if !ok {
		t.Fatalf("缺少 db-mcp-hub 配置: %#v", servers)
	}
	if entry["url"] != url1 {
		t.Errorf("url = %v, want %s", entry["url"], url1)
	}
	headers, ok := entry["headers"].(map[string]any)
	if !ok || headers["Authorization"] != "Bearer secret-token" {
		t.Errorf("headers = %#v, want Bearer secret-token (trimmed)", entry["headers"])
	}
	if _, hasType := entry["type"]; hasType {
		t.Errorf("antigravity 不应写 type 字段: %#v", entry)
	}
	if _, hasExposure := entry["exposure"]; hasExposure {
		t.Errorf("antigravity 不应写 exposure 字段: %#v", entry)
	}

	// First write on a fresh file must not create a backup or temp residue.
	if _, err := os.Stat(cfgPath + ".bak"); !os.IsNotExist(err) {
		t.Errorf("首次写入不应产生 .bak")
	}
	if _, err := os.Stat(cfgPath + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("不应残留 .tmp")
	}
	firstRaw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	// Re-install without token: headers removed, URL updated, backup holds previous content.
	st2, err := in.InstallMCP("antigravity", "db-mcp-hub", url2, "")
	if err != nil {
		t.Fatalf("二次 InstallMCP 失败: %v", err)
	}
	if !st2.Configured || st2.CurrentURL != url2 {
		t.Fatalf("二次安装状态 = %+v", st2)
	}
	obj2 := readJSON(t, cfgPath)
	servers2 := obj2["mcpServers"].(map[string]any)
	entry2 := servers2["db-mcp-hub"].(map[string]any)
	if entry2["url"] != url2 {
		t.Errorf("url = %v, want %s", entry2["url"], url2)
	}
	if _, hasHeaders := entry2["headers"]; hasHeaders {
		t.Errorf("无 token 时不应保留 headers: %#v", entry2)
	}

	bakRaw, err := os.ReadFile(cfgPath + ".bak")
	if err != nil {
		t.Fatalf("应生成备份文件: %v", err)
	}
	if !bytes.Equal(bakRaw, firstRaw) {
		t.Errorf("备份内容与旧配置不一致\nbak=%s\nold=%s", bakRaw, firstRaw)
	}
	if _, err := os.Stat(cfgPath + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("不应残留 .tmp")
	}
}

func TestInstallMCPPreservesPiAndOtherServers(t *testing.T) {
	in := newTestInstaller(t)
	piPath := filepath.Join(in.HomeDir, ".pi", "agent", "mcp.json")
	if err := os.MkdirAll(filepath.Dir(piPath), 0o755); err != nil {
		t.Fatal(err)
	}
	original := `{
  "theme": "dark",
  "mcpServers": {
    "playwright": {
      "command": "npx",
      "args": ["@playwright/mcp"]
    }
  }
}`
	if err := os.WriteFile(piPath, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}

	const mcpURL = "http://127.0.0.1:18080/mcp"
	st, err := in.InstallMCP("pi", "", mcpURL, "tok")
	if err != nil {
		t.Fatalf("InstallMCP(pi) 失败: %v", err)
	}
	if !st.Detected || !st.Configured || st.CurrentURL != mcpURL {
		t.Fatalf("pi 状态 = %+v", st)
	}

	obj := readJSON(t, piPath)
	if obj["theme"] != "dark" {
		t.Errorf("顶层字段 theme 被破坏: %#v", obj)
	}
	servers := obj["mcpServers"].(map[string]any)
	pw, ok := servers["playwright"].(map[string]any)
	if !ok {
		t.Fatalf("playwright 配置丢失: %#v", servers)
	}
	if pw["command"] != "npx" {
		t.Errorf("playwright.command = %v", pw["command"])
	}
	args, ok := pw["args"].([]any)
	if !ok || len(args) != 1 || args[0] != "@playwright/mcp" {
		t.Errorf("playwright.args = %#v", pw["args"])
	}

	hub, ok := servers["db-mcp-hub"].(map[string]any)
	if !ok {
		t.Fatalf("缺少 db-mcp-hub: %#v", servers)
	}
	if hub["url"] != mcpURL || hub["exposure"] != "direct" {
		t.Errorf("pi hub 配置 = %#v", hub)
	}
	headers, ok := hub["headers"].(map[string]any)
	if !ok || headers["Authorization"] != "Bearer tok" {
		t.Errorf("pi hub headers = %#v", hub["headers"])
	}

	bak, err := os.ReadFile(piPath + ".bak")
	if err != nil {
		t.Fatalf("应生成 .bak: %v", err)
	}
	if string(bak) != original {
		t.Errorf("备份内容应与原文件一致")
	}
}

func TestInstallMCPCursorAndClaudeCodePreserveFields(t *testing.T) {
	in := newTestInstaller(t)
	const mcpURL = "http://127.0.0.1:18080/mcp"

	// Cursor with existing other server.
	cursorPath := filepath.Join(in.HomeDir, ".cursor", "mcp.json")
	if err := os.MkdirAll(filepath.Dir(cursorPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cursorPath, []byte(`{"disabled":false,"mcpServers":{"other":{"url":"http://other/mcp"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cst, err := in.InstallMCP("cursor", "", mcpURL, "")
	if err != nil {
		t.Fatalf("InstallMCP(cursor) 失败: %v", err)
	}
	if !cst.Detected || !cst.Configured || cst.CurrentURL != mcpURL {
		t.Fatalf("cursor 状态 = %+v", cst)
	}
	cobj := readJSON(t, cursorPath)
	cservers := cobj["mcpServers"].(map[string]any)
	if cobj["disabled"] != false {
		t.Errorf("cursor 顶层字段被破坏: %#v", cobj)
	}
	if _, ok := cservers["other"]; !ok {
		t.Errorf("cursor 其它 MCP 服务器丢失: %#v", cservers)
	}
	chub := cservers["db-mcp-hub"].(map[string]any)
	if chub["url"] != mcpURL {
		t.Errorf("cursor hub url = %v", chub["url"])
	}
	if len(chub) != 1 {
		t.Errorf("cursor 无 token 时 entry 应只包含 url, got %#v", chub)
	}

	// Claude Code with top-level fields and existing servers.
	claudePath := filepath.Join(in.HomeDir, ".claude.json")
	claudeOriginal := `{
  "numStartups": 42,
  "projects": {"/tmp/proj": {"allowedTools": []}},
  "mcpServers": {
    "legacy": {"type": "stdio", "command": "legacy-mcp"}
  }
}`
	if err := os.WriteFile(claudePath, []byte(claudeOriginal), 0o600); err != nil {
		t.Fatal(err)
	}
	clst, err := in.InstallMCP("claude_code", "db-mcp-hub", mcpURL, "")
	if err != nil {
		t.Fatalf("InstallMCP(claude_code) 失败: %v", err)
	}
	if !clst.Detected || !clst.Configured || clst.CurrentURL != mcpURL {
		t.Fatalf("claude_code 状态 = %+v", clst)
	}
	lobj := readJSON(t, claudePath)
	if lobj["numStartups"] != float64(42) {
		t.Errorf("claude numStartups 被破坏: %#v", lobj["numStartups"])
	}
	projects, ok := lobj["projects"].(map[string]any)
	if !ok {
		t.Fatalf("claude projects 被破坏: %#v", lobj["projects"])
	}
	if _, ok := projects["/tmp/proj"]; !ok {
		t.Errorf("claude projects 内容丢失: %#v", projects)
	}
	lservers := lobj["mcpServers"].(map[string]any)
	if _, ok := lservers["legacy"]; !ok {
		t.Errorf("claude 其它服务器丢失: %#v", lservers)
	}
	lhub := lservers["db-mcp-hub"].(map[string]any)
	if lhub["type"] != "http" || lhub["url"] != mcpURL {
		t.Errorf("claude hub 配置 = %#v", lhub)
	}
	if len(lhub) != 2 {
		t.Errorf("claude 无 token entry 应只有 type/url, got %#v", lhub)
	}
}

func TestInstallMCPInvalidJSONProtection(t *testing.T) {
	cases := []struct {
		name    string
		content string
	}{
		{"truncated_json", `{"mcpServers": {"db-mcp-hub": {`},
		{"not_json", `this is not json`},
		{"top_level_array", `[1, 2, 3]`},
		{"trailing_garbage", `{"mcpServers": {}} trailing`},
		{"mcpServers_wrong_type", `{"mcpServers": ["not-an-object"]}`},
	}

	clients := []string{"antigravity", "pi", "cursor", "claude_code"}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, clientID := range clients {
				in := newTestInstaller(t)
				def, err := findClient(clientID)
				if err != nil {
					t.Fatal(err)
				}
				cfgPath := in.configPath(def)
				if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(cfgPath, []byte(tc.content), 0o600); err != nil {
					t.Fatal(err)
				}

				if _, err := in.InstallMCP(clientID, "db-mcp-hub", "http://127.0.0.1:18080/mcp", "tok"); err == nil {
					t.Errorf("%s: 损坏 JSON 应返回错误", clientID)
				}

				got, err := os.ReadFile(cfgPath)
				if err != nil {
					t.Fatal(err)
				}
				if string(got) != tc.content {
					t.Errorf("%s: 损坏配置文件被修改!\nwant=%s\ngot=%s", clientID, tc.content, got)
				}
				if _, err := os.Stat(cfgPath + ".bak"); !os.IsNotExist(err) {
					t.Errorf("%s: 损坏 JSON 不应生成备份，更不应写入", clientID)
				}
				if _, err := os.Stat(cfgPath + ".tmp"); !os.IsNotExist(err) {
					t.Errorf("%s: 不应残留 .tmp", clientID)
				}
			}
		})
	}
}

func TestInstallMCPEmptyFileInitializesObject(t *testing.T) {
	in := newTestInstaller(t)
	cfgPath := filepath.Join(in.HomeDir, ".cursor", "mcp.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte("  \n\t "), 0o600); err != nil {
		t.Fatal(err)
	}

	st, err := in.InstallMCP("cursor", "", "http://127.0.0.1:18080/mcp", "")
	if err != nil {
		t.Fatalf("空文件应可初始化: %v", err)
	}
	if !st.Configured {
		t.Errorf("空文件初始化后应配置成功: %+v", st)
	}
	if _, err := os.Stat(cfgPath + ".bak"); !os.IsNotExist(err) {
		t.Errorf("空文件不应生成备份")
	}
	obj := readJSON(t, cfgPath)
	if _, ok := obj["mcpServers"].(map[string]any); !ok {
		t.Errorf("写入结果缺少 mcpServers: %#v", obj)
	}
}

func TestUninstallMCP(t *testing.T) {
	in := newTestInstaller(t)
	const mcpURL = "http://127.0.0.1:18080/mcp"

	// Pi: preserve other servers and top-level fields.
	piPath := filepath.Join(in.HomeDir, ".pi", "agent", "mcp.json")
	if err := os.MkdirAll(filepath.Dir(piPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(piPath, []byte(`{"theme":"light","mcpServers":{"playwright":{"command":"npx"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := in.InstallMCP("pi", "", mcpURL, "tok"); err != nil {
		t.Fatalf("InstallMCP(pi): %v", err)
	}
	beforeUninstall, err := os.ReadFile(piPath)
	if err != nil {
		t.Fatal(err)
	}

	st, err := in.UninstallMCP("pi", "")
	if err != nil {
		t.Fatalf("UninstallMCP(pi): %v", err)
	}
	if st.Configured || st.CurrentURL != "" {
		t.Errorf("卸载后状态 = %+v, want Configured=false", st)
	}
	obj := readJSON(t, piPath)
	if obj["theme"] != "light" {
		t.Errorf("顶层字段丢失: %#v", obj)
	}
	servers := obj["mcpServers"].(map[string]any)
	if _, exists := servers["db-mcp-hub"]; exists {
		t.Errorf("db-mcp-hub 未被移除: %#v", servers)
	}
	if _, exists := servers["playwright"]; !exists {
		t.Errorf("playwright 被误删: %#v", servers)
	}
	bak, err := os.ReadFile(piPath + ".bak")
	if err != nil {
		t.Fatalf("卸载应生成备份: %v", err)
	}
	if !bytes.Equal(bak, beforeUninstall) {
		t.Errorf("卸载备份内容不正确")
	}

	// Uninstalling a non-existent server must be idempotent and not rewrite the file.
	afterUninstall, err := os.ReadFile(piPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := in.UninstallMCP("pi", "does-not-exist"); err != nil {
		t.Fatalf("重复卸载不存在的服务器应无错: %v", err)
	}
	afterSecond, err := os.ReadFile(piPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(afterUninstall, afterSecond) {
		t.Errorf("卸载不存在的服务器不应修改文件")
	}

	// Claude Code: preserve large config.
	claudePath := filepath.Join(in.HomeDir, ".claude.json")
	if err := os.WriteFile(claudePath, []byte(`{"numStartups":7,"mcpServers":{"x":{"type":"stdio","command":"x"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := in.InstallMCP("claude_code", "", mcpURL, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := in.UninstallMCP("claude_code", ""); err != nil {
		t.Fatal(err)
	}
	lobj := readJSON(t, claudePath)
	if lobj["numStartups"] != float64(7) {
		t.Errorf("claude numStartups 丢失: %#v", lobj)
	}
	lservers := lobj["mcpServers"].(map[string]any)
	if _, exists := lservers["db-mcp-hub"]; exists {
		t.Errorf("claude db-mcp-hub 未移除")
	}
	if _, exists := lservers["x"]; !exists {
		t.Errorf("claude 其它服务器被误删")
	}

	// Missing config: idempotent, no file should be created.
	agPath := filepath.Join(in.HomeDir, ".gemini", "config", "mcp_config.json")
	if _, err := in.UninstallMCP("antigravity", ""); err != nil {
		t.Fatalf("缺失配置文件卸载应无错: %v", err)
	}
	if _, err := os.Stat(agPath); !os.IsNotExist(err) {
		t.Errorf("卸载不应创建配置文件")
	}
}

func TestUninstallMCPInvalidJSONProtection(t *testing.T) {
	in := newTestInstaller(t)
	cfgPath := filepath.Join(in.HomeDir, ".cursor", "mcp.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	broken := `{"mcpServers": `
	if err := os.WriteFile(cfgPath, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := in.UninstallMCP("cursor", ""); err == nil {
		t.Fatal("损坏 JSON 卸载应报错")
	}
	got, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != broken {
		t.Errorf("损坏 JSON 不应被修改")
	}
}

func TestUnknownClientErrors(t *testing.T) {
	in := newTestInstaller(t)

	if _, err := in.InstallMCP("unknown", "", "http://127.0.0.1:18080/mcp", ""); err == nil {
		t.Error("InstallMCP 未知客户端应报错")
	}
	if _, err := in.UninstallMCP("unknown", ""); err == nil {
		t.Error("UninstallMCP 未知客户端应报错")
	}
	if snippet := in.GenerateSnippet("unknown", "", "http://127.0.0.1:18080/mcp", ""); snippet != "" {
		t.Errorf("GenerateSnippet 未知客户端应返回空字符串, got %q", snippet)
	}
	if _, err := in.InstallMCP("cursor", "", "   ", ""); err == nil {
		t.Error("空 MCP URL 应报错")
	}
}

func TestGenerateSnippet(t *testing.T) {
	in := newTestInstaller(t)
	const mcpURL = "http://127.0.0.1:18080/mcp"

	clients := []string{"antigravity", "pi", "cursor", "claude_code"}
	for _, clientID := range clients {
		t.Run(clientID, func(t *testing.T) {
			snippet := in.GenerateSnippet(clientID, "", mcpURL, "secret")
			if snippet == "" {
				t.Fatal("GenerateSnippet 返回空")
			}
			if !strings.Contains(snippet, "\n") || !strings.Contains(snippet, "  ") {
				t.Errorf("片段应格式化美观: %q", snippet)
			}
			if !json.Valid([]byte(snippet)) {
				t.Fatalf("片段不是合法 JSON: %s", snippet)
			}
			var obj map[string]any
			if err := json.Unmarshal([]byte(snippet), &obj); err != nil {
				t.Fatal(err)
			}
			servers, ok := obj["mcpServers"].(map[string]any)
			if !ok {
				t.Fatalf("缺少 mcpServers: %s", snippet)
			}
			entry, ok := servers["db-mcp-hub"].(map[string]any)
			if !ok {
				t.Fatalf("缺少 db-mcp-hub: %s", snippet)
			}
			if entry["url"] != mcpURL {
				t.Errorf("url = %v", entry["url"])
			}
			switch clientID {
			case "antigravity":
				if _, ok := entry["type"]; ok {
					t.Errorf("antigravity 不应有 type")
				}
				if _, ok := entry["exposure"]; ok {
					t.Errorf("antigravity 不应有 exposure")
				}
			case "pi":
				if entry["exposure"] != "direct" {
					t.Errorf("pi exposure = %v", entry["exposure"])
				}
			case "cursor":
				if _, ok := entry["type"]; ok {
					t.Errorf("cursor 不应有 type")
				}
			case "claude_code":
				if entry["type"] != "http" {
					t.Errorf("claude_code type = %v", entry["type"])
				}
			}
			headers, ok := entry["headers"].(map[string]any)
			if !ok || headers["Authorization"] != "Bearer secret" {
				t.Errorf("headers = %#v", entry["headers"])
			}

			// Without token, no headers.
			plain := in.GenerateSnippet(clientID, "custom-name", mcpURL, "")
			var pobj map[string]any
			if err := json.Unmarshal([]byte(plain), &pobj); err != nil {
				t.Fatalf("无 token 片段非法: %v", err)
			}
			pentry := pobj["mcpServers"].(map[string]any)["custom-name"].(map[string]any)
			if pentry["url"] != mcpURL {
				t.Errorf("plain url = %v", pentry["url"])
			}
			if _, ok := pentry["headers"]; ok {
				t.Errorf("无 token 不应有 headers: %#v", pentry)
			}
			if reflect.DeepEqual(pentry["headers"], map[string]any{}) {
				t.Errorf("无 token 不应有空 headers")
			}
		})
	}
}

func TestInstalledConfigIsStableAndReadable(t *testing.T) {
	in := newTestInstaller(t)
	const mcpURL = "http://127.0.0.1:18080/mcp"

	// Installing twice with identical arguments should keep valid JSON with a single entry.
	for i := 0; i < 2; i++ {
		if _, err := in.InstallMCP("antigravity", "", mcpURL, ""); err != nil {
			t.Fatalf("第 %d 次安装失败: %v", i+1, err)
		}
	}
	cfgPath := filepath.Join(in.HomeDir, ".gemini", "config", "mcp_config.json")
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(".tmp")) {
		t.Errorf("配置内容异常: %s", data)
	}
	obj := readJSON(t, cfgPath)
	servers := obj["mcpServers"].(map[string]any)
	if len(servers) != 1 {
		t.Errorf("应只有一个 server 条目, got %#v", servers)
	}
}
