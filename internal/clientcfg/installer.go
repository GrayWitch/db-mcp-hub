package clientcfg

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// DefaultServerName is the MCP server key written into client configs.
	DefaultServerName = "db-mcp-hub"
)

// ClientStatus describes the detection and configuration state of an AI client.
type ClientStatus struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	ConfigPath string `json:"configPath"`
	Detected   bool   `json:"detected"`
	Configured bool   `json:"configured"`
	CurrentURL string `json:"currentUrl,omitempty"`
}

// Installer performs client MCP configuration relative to HomeDir.
type Installer struct {
	HomeDir string
}

type clientDef struct {
	ID         string
	Name       string
	ConfigRel  string
	DetectDirs []string
}

var clientDefs = []clientDef{
	{
		ID:         "antigravity",
		Name:       "Antigravity",
		ConfigRel:  filepath.Join(".gemini", "config", "mcp_config.json"),
		DetectDirs: []string{".gemini"},
	},
	{
		ID:         "pi",
		Name:       "Pi",
		ConfigRel:  filepath.Join(".pi", "agent", "mcp.json"),
		DetectDirs: []string{".pi"},
	},
	{
		ID:         "cursor",
		Name:       "Cursor",
		ConfigRel:  filepath.Join(".cursor", "mcp.json"),
		DetectDirs: []string{".cursor"},
	},
	{
		ID:         "claude_code",
		Name:       "Claude Code",
		ConfigRel:  ".claude.json",
		DetectDirs: []string{".claude"},
	},
}

// NewInstaller creates an Installer rooted at the current OS user's home directory.
func NewInstaller() *Installer {
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}
	return &Installer{HomeDir: home}
}

func (in *Installer) homeDir() string {
	if in != nil && in.HomeDir != "" {
		return in.HomeDir
	}
	if h, err := os.UserHomeDir(); err == nil {
		return h
	}
	return ""
}

func normalizeClientID(clientID string) string {
	return strings.ToLower(strings.TrimSpace(clientID))
}

func findClient(clientID string) (clientDef, error) {
	id := normalizeClientID(clientID)
	for _, def := range clientDefs {
		if def.ID == id {
			return def, nil
		}
	}
	return clientDef{}, fmt.Errorf("不支持的客户端: %q", clientID)
}

func (in *Installer) configPath(def clientDef) string {
	return filepath.Join(in.homeDir(), def.ConfigRel)
}

func normalizeServerName(serverName string) string {
	serverName = strings.TrimSpace(serverName)
	if serverName == "" {
		return DefaultServerName
	}
	return serverName
}

// DetectAll inspects every supported client without modifying any files.
func (in *Installer) DetectAll(serverName string) []ClientStatus {
	serverName = normalizeServerName(serverName)
	out := make([]ClientStatus, 0, len(clientDefs))
	for _, def := range clientDefs {
		out = append(out, in.inspectClient(def, serverName))
	}
	return out
}

func (in *Installer) inspectClient(def clientDef, serverName string) ClientStatus {
	cfgPath := in.configPath(def)

	st := ClientStatus{
		ID:         def.ID,
		Name:       def.Name,
		ConfigPath: cfgPath,
	}

	// Detected: either the config file exists or one of the client's directories exists.
	if info, err := os.Stat(cfgPath); err == nil && !info.IsDir() {
		st.Detected = true
	}
	if !st.Detected {
		for _, rel := range def.DetectDirs {
			if info, err := os.Stat(filepath.Join(in.homeDir(), rel)); err == nil && info.IsDir() {
				st.Detected = true
				break
			}
		}
	}

	if obj, exists, _, err := readJSONObject(cfgPath); err == nil && exists {
		if servers, ok := asObject(obj["mcpServers"]); ok {
			if entry, ok := asObject(servers[serverName]); ok {
				st.Configured = true
				if u, ok := entry["url"].(string); ok {
					st.CurrentURL = u
				}
			}
		}
	}

	return st
}

// InstallMCP writes/updates the db-mcp-hub server entry in the client's config file.
// Existing JSON fields and other MCP servers are preserved. Invalid JSON is never overwritten.
func (in *Installer) InstallMCP(clientID, serverName, mcpURL, authToken string) (ClientStatus, error) {
	def, err := findClient(clientID)
	if err != nil {
		return ClientStatus{}, err
	}
	serverName = normalizeServerName(serverName)
	mcpURL = strings.TrimSpace(mcpURL)
	if mcpURL == "" {
		return ClientStatus{}, errors.New("MCP URL 不能为空")
	}
	authToken = strings.TrimSpace(authToken)

	cfgPath := in.configPath(def)
	obj, existed, raw, err := readJSONObject(cfgPath)
	if err != nil {
		return ClientStatus{}, err
	}

	servers, err := ensureObjectField(obj, "mcpServers")
	if err != nil {
		return ClientStatus{}, fmt.Errorf("配置文件 %s 的 mcpServers 字段无效: %w", cfgPath, err)
	}
	servers[serverName] = buildServerEntry(def.ID, mcpURL, authToken)

	// Back up the original non-empty config before writing anything.
	if existed && len(bytes.TrimSpace(raw)) > 0 {
		if err := writeBackup(cfgPath, raw); err != nil {
			return ClientStatus{}, err
		}
	}

	if err := writeJSONAtomic(cfgPath, obj); err != nil {
		return ClientStatus{}, err
	}

	return in.inspectClient(def, serverName), nil
}

// UninstallMCP removes the server entry from the client's config while preserving everything else.
func (in *Installer) UninstallMCP(clientID, serverName string) (ClientStatus, error) {
	def, err := findClient(clientID)
	if err != nil {
		return ClientStatus{}, err
	}
	serverName = normalizeServerName(serverName)

	cfgPath := in.configPath(def)
	obj, existed, raw, err := readJSONObject(cfgPath)
	if err != nil {
		return ClientStatus{}, err
	}
	if !existed {
		return in.inspectClient(def, serverName), nil
	}

	servers, ok := asObject(obj["mcpServers"])
	if !ok {
		// No mcpServers object -> nothing to remove.
		return in.inspectClient(def, serverName), nil
	}
	if _, present := servers[serverName]; !present {
		return in.inspectClient(def, serverName), nil
	}
	delete(servers, serverName)

	if len(bytes.TrimSpace(raw)) > 0 {
		if err := writeBackup(cfgPath, raw); err != nil {
			return ClientStatus{}, err
		}
	}
	if err := writeJSONAtomic(cfgPath, obj); err != nil {
		return ClientStatus{}, err
	}
	return in.inspectClient(def, serverName), nil
}

// GenerateSnippet returns a copy-paste friendly JSON fragment for the given client.
func (in *Installer) GenerateSnippet(clientID, serverName, mcpURL, authToken string) string {
	def, err := findClient(clientID)
	if err != nil {
		return ""
	}
	serverName = normalizeServerName(serverName)
	mcpURL = strings.TrimSpace(mcpURL)
	authToken = strings.TrimSpace(authToken)

	fragment := map[string]any{
		"mcpServers": map[string]any{
			serverName: buildServerEntry(def.ID, mcpURL, authToken),
		},
	}
	data, err := json.MarshalIndent(fragment, "", "  ")
	if err != nil {
		return ""
	}
	return string(data) + "\n"
}

func buildServerEntry(clientID, mcpURL, authToken string) map[string]any {
	entry := map[string]any{
		"url": mcpURL,
	}
	switch clientID {
	case "pi":
		entry["exposure"] = "direct"
	case "claude_code":
		entry["type"] = "http"
	}
	if authToken != "" {
		entry["headers"] = map[string]any{
			"Authorization": "Bearer " + authToken,
		}
	}
	return entry
}

// readJSONObject safely loads a JSON object from path.
// Missing or empty files yield an empty map. Malformed JSON returns an error.
func readJSONObject(path string) (map[string]any, bool, []byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]any{}, false, nil, nil
		}
		return nil, false, nil, fmt.Errorf("读取配置文件 %s 失败: %w", path, err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]any{}, true, data, nil
	}

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, true, data, fmt.Errorf("配置文件 %s 不是合法的 JSON，已拒绝覆盖: %w", path, err)
	}
	// Reject trailing junk after the first JSON value.
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, true, data, fmt.Errorf("配置文件 %s 含有多余内容，不是合法的 JSON，已拒绝覆盖", path)
	}
	if v == nil {
		return map[string]any{}, true, data, nil
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, true, data, fmt.Errorf("配置文件 %s 顶层必须是 JSON 对象，已拒绝覆盖", path)
	}
	return obj, true, data, nil
}

func asObject(v any) (map[string]any, bool) {
	m, ok := v.(map[string]any)
	return m, ok
}

func ensureObjectField(obj map[string]any, key string) (map[string]any, error) {
	v, present := obj[key]
	if !present || v == nil {
		m := map[string]any{}
		obj[key] = m
		return m, nil
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("字段必须是 JSON 对象")
	}
	return m, nil
}

func writeBackup(path string, raw []byte) error {
	if err := os.WriteFile(path+".bak", raw, 0o644); err != nil {
		if errors.Is(err, os.ErrPermission) {
			// Fallback to system temp dir when local HIPS/antivirus blocks creating .bak in user dot-dirs.
			fallbackDir := filepath.Join(os.TempDir(), "db-mcp-hub-backups")
			if mkErr := os.MkdirAll(fallbackDir, 0o755); mkErr == nil {
				fallbackPath := filepath.Join(fallbackDir, fmt.Sprintf("%s-%s.bak", filepath.Base(path), time.Now().Format("20060102-150405")))
				if fbErr := os.WriteFile(fallbackPath, raw, 0o644); fbErr == nil {
					return nil
				}
			}
		}
		return fmt.Errorf("备份配置文件失败: %w", err)
	}
	return nil
}

func writeJSONAtomic(path string, obj map[string]any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return formatWritePermError("创建配置目录失败", dir, err)
	}
	data, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化配置失败: %w", err)
	}
	data = append(data, '\n')

	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		if errors.Is(err, os.ErrPermission) {
			// Fallback to direct write if HIPS blocks creating .tmp files in protected user folders.
			if directErr := os.WriteFile(path, data, 0o644); directErr == nil {
				return nil
			} else {
				return formatWritePermError("写入配置文件失败", path, directErr)
			}
		}
		return fmt.Errorf("写入临时配置文件失败: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		// Windows cannot always overwrite an existing file via rename.
		if directErr := os.WriteFile(path, data, 0o644); directErr == nil {
			_ = os.Remove(tmp)
			return nil
		}
		_ = os.Remove(path)
		if err2 := os.Rename(tmp, path); err2 != nil {
			_ = os.Remove(tmp)
			return formatWritePermError("写入配置文件失败", path, err2)
		}
	}
	return nil
}

func formatWritePermError(prefix, target string, err error) error {
	if errors.Is(err, os.ErrPermission) {
		return fmt.Errorf("%s: 无权写入 %s（%v）。这通常是因为本机安全软件（如火绒 HIPS / Windows Defender）拦截了未签名程序修改用户配置目录，请在安全软件日志中放行 db-mcp-hub.exe 后重试，或点击「查看 JSON」手动复制到该文件", prefix, target, err)
	}
	return fmt.Errorf("%s: %w", prefix, err)
}
