package web

import (
	"embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"db-mcp-hub/internal/audit"
	"db-mcp-hub/internal/clientcfg"
	"db-mcp-hub/internal/config"
	"db-mcp-hub/internal/dbmgr"
)

//go:embed all:static
var staticFS embed.FS

type Handler struct {
	Version    string
	MCPURL     string
	Store      *config.Store
	Manager    *dbmgr.Manager
	Auditor    *audit.Logger
	Installer  *clientcfg.Installer
	ServerName string
	Instance   string

	authOnce sync.Once
	auth     *authState
}

const maxJSONBody = 1 << 20

func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	if h.ServerName == "" {
		h.ServerName = "db-mcp-hub"
	}
	h.ensureAuthState()

	// Public auth endpoints
	mux.HandleFunc("GET /api/auth/status", h.handleAuthStatus)
	mux.HandleFunc("POST /api/auth/setup", h.sameOrigin(h.handleAuthSetup))
	mux.HandleFunc("POST /api/auth/login", h.sameOrigin(h.handleAuthLogin))
	mux.HandleFunc("POST /api/auth/logout", h.sameOrigin(h.handleAuthLogout))
	mux.HandleFunc("POST /api/auth/password", h.protectedMutation(h.handleAuthPassword))

	// Protected management API
	mux.HandleFunc("GET /api/status", h.protected(h.handleStatus))

	mux.HandleFunc("GET /api/sources", h.protected(h.handleListSources))
	mux.HandleFunc("POST /api/sources", h.protectedMutation(h.handleCreateSource))
	mux.HandleFunc("PUT /api/sources/{id}", h.protectedMutation(h.handleUpdateSource))
	mux.HandleFunc("DELETE /api/sources/{id}", h.protectedMutation(h.handleDeleteSource))
	mux.HandleFunc("POST /api/sources/test", h.protectedMutation(h.handleTestSource))
	mux.HandleFunc("POST /api/sources/import-properties", h.protectedMutation(h.handleImportProperties))

	mux.HandleFunc("POST /api/query", h.protectedMutation(h.handleQuery))
	mux.HandleFunc("GET /api/objects", h.protected(h.handleObjects))

	mux.HandleFunc("GET /api/clients", h.protected(h.handleListClients))
	mux.HandleFunc("POST /api/clients/{id}/install", h.protectedMutation(h.handleInstallClient))
	mux.HandleFunc("POST /api/clients/{id}/uninstall", h.protectedMutation(h.handleUninstallClient))
	mux.HandleFunc("GET /api/clients/{id}/snippet", h.protected(h.handleClientSnippet))

	mux.HandleFunc("GET /api/logs", h.protected(h.handleListLogs))
	mux.HandleFunc("DELETE /api/logs", h.protectedMutation(h.handleClearLogs))
	mux.HandleFunc("PUT /api/settings", h.protectedMutation(h.handleUpdateSettings))

	mux.HandleFunc("GET /api/tokens", h.protected(h.handleListTokens))
	mux.HandleFunc("POST /api/tokens", h.protectedMutation(h.handleCreateToken))
	mux.HandleFunc("PUT /api/tokens/access", h.protectedMutation(h.handleUpdateTokenAccess))
	mux.HandleFunc("PUT /api/tokens/{id}", h.protectedMutation(h.handleUpdateToken))
	mux.HandleFunc("DELETE /api/tokens/{id}", h.protectedMutation(h.handleDeleteToken))

	// Any unknown /api route still requires web login.
	mux.HandleFunc("/api/", h.protected(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "接口不存在")
	}))

	sub, err := fs.Sub(staticFS, "static")
	if err == nil {
		fileServer := http.FileServer(http.FS(sub))
		mux.Handle("/", fileServer)
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, maxBytes int64, dst any) error {
	if r.Body == nil {
		return errors.New("请求体为空")
	}
	if maxBytes <= 0 {
		maxBytes = maxJSONBody
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("请求体包含多余内容")
		}
		return err
	}
	return nil
}

func decodeOptionalJSONBody(w http.ResponseWriter, r *http.Request, maxBytes int64, dst any) error {
	if r.Body == nil {
		return nil
	}
	if maxBytes <= 0 {
		maxBytes = maxJSONBody
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("请求体包含多余内容")
		}
		return err
	}
	return nil
}

func writeDecodeError(w http.ResponseWriter, err error) {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		writeError(w, http.StatusRequestEntityTooLarge, "请求体过大")
		return
	}
	writeError(w, http.StatusBadRequest, "请求 JSON 格式错误")
}

func (h *Handler) handleStatus(w http.ResponseWriter, r *http.Request) {
	cfg := h.Store.GetConfig()
	enabled := 0
	for _, s := range cfg.Sources {
		if s.Enabled {
			enabled++
		}
	}
	exePath, _ := os.Executable()
	writeJSON(w, http.StatusOK, map[string]any{
		"version":        h.Version,
		"os":             runtime.GOOS,
		"arch":           runtime.GOARCH,
		"mcpUrl":         h.MCPURL,
		"configPath":     h.Store.Path(),
		"executablePath": exePath,
		"server": map[string]any{
			"host":         cfg.Server.Host,
			"port":         cfg.Server.Port,
			"hasAuthToken": serverAuthRequired(cfg.Server),
		},
		"sourceCount":  len(cfg.Sources),
		"enabledCount": enabled,
	})
}

func (h *Handler) handleListSources(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"sources": h.Store.ListSources(true),
	})
}

func (h *Handler) handleCreateSource(w http.ResponseWriter, r *http.Request) {
	var ds config.DataSourceConfig
	if err := decodeJSONBody(w, r, maxJSONBody, &ds); err != nil {
		writeDecodeError(w, err)
		return
	}
	saved, err := h.Store.UpsertSource(ds, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	h.Manager.CloseSource(saved.ID)
	writeJSON(w, http.StatusOK, map[string]any{"source": saved.Masked()})
}

func (h *Handler) handleUpdateSource(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var ds config.DataSourceConfig
	if err := decodeJSONBody(w, r, maxJSONBody, &ds); err != nil {
		writeDecodeError(w, err)
		return
	}
	if ds.ID == "" {
		ds.ID = id
	}
	if ds.ID != id {
		writeError(w, http.StatusBadRequest, "路径 ID 与请求体 ID 不一致")
		return
	}
	saved, err := h.Store.UpsertSource(ds, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	h.Manager.CloseSource(saved.ID)
	writeJSON(w, http.StatusOK, map[string]any{"source": saved.Masked()})
}

func (h *Handler) handleDeleteSource(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	deleted, err := h.Store.DeleteSource(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !deleted {
		writeError(w, http.StatusNotFound, "数据源不存在: "+id)
		return
	}
	h.Manager.CloseSource(id)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (h *Handler) handleTestSource(w http.ResponseWriter, r *http.Request) {
	var ds config.DataSourceConfig
	if err := decodeJSONBody(w, r, maxJSONBody, &ds); err != nil {
		writeDecodeError(w, err)
		return
	}
	if ds.Password == "" && ds.ID != "" {
		if existing, ok := h.Store.GetSource(ds.ID); ok {
			ds.Password = existing.Password
		}
	}
	if err := ds.NormalizeAndValidate(); err != nil {
		writeJSON(w, http.StatusOK, dbmgr.TestResult{Success: false, Error: err.Error()})
		return
	}
	res := h.Manager.TestConnection(r.Context(), ds)
	writeJSON(w, http.StatusOK, res)
}

func (h *Handler) handleImportProperties(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Content string `json:"content"`
	}
	if err := decodeJSONBody(w, r, maxJSONBody, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	ds, err := config.ParseJavaProperties(req.Content)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"source": ds})
}

func (h *Handler) handleQuery(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SourceID string `json:"sourceId"`
		SQL      string `json:"sql"`
		MaxRows  int    `json:"maxRows"`
	}
	if err := decodeJSONBody(w, r, maxJSONBody, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	res, err := h.Manager.ExecuteQuery(r.Context(), req.SourceID, req.SQL, req.MaxRows, "ui")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *Handler) handleObjects(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	sourceID := q.Get("sourceId")
	pattern := q.Get("pattern")
	tableName := q.Get("table")
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		limit = 100
	}
	res, err := h.Manager.SearchObjects(r.Context(), sourceID, pattern, tableName, limit, "ui")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *Handler) handleListClients(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"clients": h.Installer.DetectAll(h.ServerName),
		"mcpUrl":  h.MCPURL,
	})
}

func (h *Handler) handleInstallClient(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		ServerName string `json:"serverName"`
		Token      string `json:"token"`
	}
	if err := decodeOptionalJSONBody(w, r, maxJSONBody, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	srvName := strings.TrimSpace(req.ServerName)
	if srvName == "" {
		srvName = h.ServerName
	}

	cfg := h.Store.GetConfig()
	authToken := ""
	if serverAuthRequired(cfg.Server) {
		provided := strings.TrimSpace(req.Token)
		if provided == "" {
			writeError(w, http.StatusBadRequest, "当前已启用访问控制，请提供有效的 MCP Token")
			return
		}
		if _, ok := cfg.Server.Authorize("Bearer " + provided); !ok {
			writeError(w, http.StatusBadRequest, "MCP Token 无效")
			return
		}
		authToken = provided
	}

	status, err := h.Installer.InstallMCP(id, srvName, h.MCPURL, authToken)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"client": status})
}

func (h *Handler) handleUninstallClient(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		ServerName string `json:"serverName"`
	}
	if err := decodeOptionalJSONBody(w, r, maxJSONBody, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	srvName := strings.TrimSpace(req.ServerName)
	if srvName == "" {
		srvName = h.ServerName
	}
	status, err := h.Installer.UninstallMCP(id, srvName)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"client": status})
}

func (h *Handler) handleClientSnippet(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cfg := h.Store.GetConfig()
	placeholder := ""
	if serverAuthRequired(cfg.Server) {
		placeholder = tokenPlaceholder
	}
	snippet := h.Installer.GenerateSnippet(id, h.ServerName, h.MCPURL, placeholder)
	writeJSON(w, http.StatusOK, map[string]any{"snippet": snippet})
}

func (h *Handler) handleListLogs(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 100
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"logs": h.Auditor.List(limit),
	})
}

func (h *Handler) handleClearLogs(w http.ResponseWriter, r *http.Request) {
	h.Auditor.Clear()
	writeJSON(w, http.StatusOK, map[string]any{"cleared": true})
}

func (h *Handler) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Host string `json:"host"`
		Port int    `json:"port"`
	}
	if err := decodeJSONBody(w, r, 16<<10, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	host := strings.TrimSpace(req.Host)
	if host == "" {
		host = "127.0.0.1"
	}
	if req.Port <= 0 || req.Port > 65535 {
		writeError(w, http.StatusBadRequest, "端口必须在 1-65535 之间")
		return
	}

	err := h.Store.ModifyServer(func(s *config.ServerConfig) error {
		s.Host = host
		s.Port = req.Port
		return nil
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"server": map[string]any{
			"host": host,
			"port": req.Port,
		},
		"restartRequired": true,
	})
}
