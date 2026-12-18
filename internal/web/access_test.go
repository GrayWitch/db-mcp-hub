package web_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"db-mcp-hub/internal/clientcfg"
	"db-mcp-hub/internal/config"
	"db-mcp-hub/internal/web"
)

const (
	testAdminUser   = "hubadmin_test"
	testAdminPass   = "Str0ng!Passw0rd#2025"
	testNewPass     = "An0ther!Str0ng#Pass2026"
	testWrongPass   = "Wrong!Passw0rd#0000"
	testLegacyToken = "legacy-mcp-token-for-test-9f3a"

	sourceAlpha = "src_alpha"
	sourceBeta  = "src_beta"
)

type testEnv struct {
	handler *web.Handler
	mux     *http.ServeMux
	store   *config.Store
	cfgPath string
	dir     string
}

type tokenView struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Token      string   `json:"token"`
	SourceIDs  []string `json:"sourceIds"`
	AllSources bool     `json:"allSources"`
	Legacy     bool     `json:"legacy"`
}

type tokenListResponse struct {
	Tokens    []tokenView `json:"tokens"`
	Anonymous bool        `json:"anonymous"`
}

type authStatusView struct {
	SetupRequired bool   `json:"setupRequired"`
	Authenticated bool   `json:"authenticated"`
	App           string `json:"app"`
	Instance      string `json:"instance"`
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	store, err := config.NewStore(cfgPath)
	if err != nil {
		t.Fatalf("create temp config store: %v", err)
	}

	// Existing compatibility tests intentionally exercise legacy anonymous access.
	// Fresh installs now default to denyAnonymous=true, so explicitly opt in here.
	if err := store.ModifyServer(func(srv *config.ServerConfig) error {
		srv.DenyAnonymous = false
		return nil
	}); err != nil {
		t.Fatalf("enable legacy anonymous mode for test: %v", err)
	}

	sourceFiles := []struct {
		id   string
		name string
		file string
	}{
		{id: sourceAlpha, name: "Alpha Test SQLite", file: "alpha.sqlite"},
		{id: sourceBeta, name: "Beta Test SQLite", file: "beta.sqlite"},
	}
	for _, sf := range sourceFiles {
		dbPath := filepath.Join(dir, sf.file)
		if err := os.WriteFile(dbPath, []byte{}, 0o600); err != nil {
			t.Fatalf("create test sqlite file: %v", err)
		}
		_, err := store.UpsertSource(config.DataSourceConfig{
			ID:         sf.id,
			Name:       sf.name,
			Type:       config.DBSQLite,
			Database:   dbPath,
			ReadOnly:   true,
			Enabled:    true,
			MaxRows:    50,
			TimeoutSec: 5,
		}, false)
		if err != nil {
			t.Fatalf("upsert test sqlite source: %v", err)
		}
	}

	h := &web.Handler{
		Version:    "test",
		MCPURL:     "http://127.0.0.1:29481/mcp",
		Store:      store,
		Installer:  &clientcfg.Installer{},
		ServerName: "db-mcp-hub",
		Instance:   "db-mcp-hub-test-instance-4f2c",
	}
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)

	return &testEnv{
		handler: h,
		mux:     mux,
		store:   store,
		cfgPath: cfgPath,
		dir:     dir,
	}
}

func startServer(t *testing.T, mux *http.ServeMux) (*httptest.Server, string) {
	t.Helper()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, srv.URL
}

func newJarClient(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("create cookie jar: %v", err)
	}
	return &http.Client{Jar: jar, Timeout: 5 * time.Second}
}

func newNoJarClient() *http.Client {
	return &http.Client{Timeout: 5 * time.Second}
}

func doJSON(t *testing.T, client *http.Client, method, rawURL string, body any, headers map[string]string) (int, []byte, http.Header) {
	t.Helper()

	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request body: %v", err)
		}
		reader = bytes.NewReader(b)
	}

	req, err := http.NewRequest(method, rawURL, reader)
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request %s %s failed: %v", method, rawURL, err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	return resp.StatusCode, data, resp.Header.Clone()
}

func decodeJSON(t *testing.T, data []byte, target any, context string) {
	t.Helper()
	if err := json.Unmarshal(data, target); err != nil {
		t.Fatalf("%s: invalid JSON: %v", context, err)
	}
}

func want2xx(t *testing.T, status int, context string) {
	t.Helper()
	if status < 200 || status >= 300 {
		t.Fatalf("%s: status=%d, want 2xx", context, status)
	}
}

func want4xx(t *testing.T, status int, context string) {
	t.Helper()
	if status < 400 || status >= 500 {
		t.Fatalf("%s: status=%d, want 4xx", context, status)
	}
}

func want401(t *testing.T, status int, context string) {
	t.Helper()
	if status != http.StatusUnauthorized {
		t.Fatalf("%s: status=%d, want 401", context, status)
	}
}

func getAuthStatus(t *testing.T, client *http.Client, base string) (authStatusView, []byte) {
	t.Helper()
	status, raw, _ := doJSON(t, client, http.MethodGet, base+"/api/auth/status", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /api/auth/status: status=%d, want 200", status)
	}
	var out authStatusView
	decodeJSON(t, raw, &out, "GET /api/auth/status")
	return out, raw
}

func getTokens(t *testing.T, client *http.Client, base string) (tokenListResponse, []byte) {
	t.Helper()
	status, raw, _ := doJSON(t, client, http.MethodGet, base+"/api/tokens", nil, nil)
	want2xx(t, status, "GET /api/tokens")
	var out tokenListResponse
	decodeJSON(t, raw, &out, "GET /api/tokens")
	return out, raw
}

func getHubStatus(t *testing.T, client *http.Client, base string) map[string]any {
	t.Helper()
	status, raw, _ := doJSON(t, client, http.MethodGet, base+"/api/status", nil, nil)
	want2xx(t, status, "GET /api/status")
	var out map[string]any
	decodeJSON(t, raw, &out, "GET /api/status")
	return out
}

func serverHasAuthToken(t *testing.T, client *http.Client, base string) bool {
	t.Helper()
	out := getHubStatus(t, client, base)
	serverObj, ok := out["server"].(map[string]any)
	if !ok {
		t.Fatalf("GET /api/status: missing server object")
	}
	v, ok := serverObj["hasAuthToken"].(bool)
	if !ok {
		t.Fatalf("GET /api/status: missing server.hasAuthToken boolean")
	}
	return v
}

func authorizedFor(env *testEnv, authHeader, sourceID string) bool {
	allow, ok := env.store.GetConfig().Server.Authorize(authHeader)
	if !ok || allow == nil {
		return false
	}
	return allow(sourceID)
}

func TestUnauthenticatedAPIRoutesAndInitialAnonymousCompat(t *testing.T) {
	env := newTestEnv(t)
	_, base := startServer(t, env.mux)
	anon := newNoJarClient()

	as, raw, _ := func() (authStatusView, []byte, int) {
		status, body, _ := doJSON(t, anon, http.MethodGet, base+"/api/auth/status", nil, nil)
		var v authStatusView
		decodeJSON(t, body, &v, "GET /api/auth/status")
		return v, body, status
	}()
	if as.SetupRequired != true || as.Authenticated != false {
		t.Fatalf("initial auth status: setupRequired=%v authenticated=%v, want true/false", as.SetupRequired, as.Authenticated)
	}
	if as.App != "db-mcp-hub" {
		t.Fatalf("auth status app=%q, want db-mcp-hub", as.App)
	}
	if as.Instance != env.handler.Instance {
		t.Fatalf("auth status instance=%q, want %q", as.Instance, env.handler.Instance)
	}
	if strings.Contains(string(raw), testAdminPass) {
		t.Fatalf("public auth status leaked password")
	}

	if !authorizedFor(env, "", sourceAlpha) {
		t.Fatalf("legacy no-token configuration should default to anonymous access")
	}

	before, err := os.ReadFile(env.cfgPath)
	if err != nil {
		t.Fatalf("read config before unauthenticated calls: %v", err)
	}
	dangerDB := filepath.Join(env.dir, "should-not-exist.sqlite")
	sourceBody := map[string]any{
		"id":       sourceAlpha,
		"name":     "Unauth Should Not Save",
		"type":     "sqlite",
		"database": dangerDB,
		"enabled":  true,
	}

	type routeCase struct {
		method string
		path   string
		body   any
	}
	routes := []routeCase{
		{http.MethodGet, "/api/status", nil},
		{http.MethodGet, "/api/sources", nil},
		{http.MethodPost, "/api/sources", sourceBody},
		{http.MethodPut, "/api/sources/" + sourceAlpha, sourceBody},
		{http.MethodDelete, "/api/sources/" + sourceAlpha, nil},
		{http.MethodPost, "/api/sources/test", map[string]any{"id": sourceAlpha}},
		{http.MethodPost, "/api/sources/import-properties", map[string]any{"content": "spring.datasource.url=jdbc:sqlite:" + dangerDB}},
		{http.MethodPost, "/api/query", map[string]any{"sourceId": sourceAlpha, "sql": "SELECT 1"}},
		{http.MethodGet, "/api/objects?sourceId=" + sourceAlpha, nil},
		{http.MethodGet, "/api/clients", nil},
		{http.MethodPost, "/api/clients/claude/install", map[string]any{"token": "should-not-use", "serverName": "test"}},
		{http.MethodPost, "/api/clients/claude/uninstall", map[string]any{"serverName": "test"}},
		{http.MethodGet, "/api/clients/claude/snippet", nil},
		{http.MethodGet, "/api/logs?limit=5", nil},
		{http.MethodDelete, "/api/logs", nil},
		{http.MethodPut, "/api/settings", map[string]any{"host": "0.0.0.0", "port": 19999}},
		{http.MethodGet, "/api/tokens", nil},
		{http.MethodPost, "/api/tokens", map[string]any{"name": "unauth-token", "allSources": true}},
		{http.MethodPut, "/api/tokens/tok_missing", map[string]any{"name": "x", "allSources": true}},
		{http.MethodDelete, "/api/tokens/tok_missing", nil},
		{http.MethodPut, "/api/tokens/access", map[string]any{"anonymous": true}},
		{http.MethodPost, "/api/auth/password", map[string]any{"oldPassword": testAdminPass, "newPassword": testNewPass}},
	}

	for _, rc := range routes {
		status, _, _ := doJSON(t, anon, rc.method, base+rc.path, rc.body, nil)
		want401(t, status, rc.method+" "+rc.path)
	}

	after, err := os.ReadFile(env.cfgPath)
	if err != nil {
		t.Fatalf("read config after unauthenticated calls: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("unauthenticated API requests modified config file")
	}
	if env.store.GetConfig().Server.Port != 29481 {
		t.Fatalf("unauthenticated settings change persisted")
	}
	if _, err := os.Stat(dangerDB); !os.IsNotExist(err) {
		t.Fatalf("unauthenticated request created a database file")
	}
}

func TestAuthLifecycleCrossSiteAndTokenManagement(t *testing.T) {
	env := newTestEnv(t)
	_, base := startServer(t, env.mux)
	anon := newNoJarClient()
	crossHeaders := map[string]string{
		"Origin":         "https://evil.example",
		"Sec-Fetch-Site": "cross-site",
	}

	creds := map[string]any{
		"username": testAdminUser,
		"password": testAdminPass,
	}

	adminClient := newJarClient(t)
	as, _ := getAuthStatus(t, anon, base)
	if !as.SetupRequired {
		t.Fatalf("fresh config should require setup")
	}

	status, _, _ := doJSON(t, adminClient, http.MethodPost, base+"/api/auth/setup", creds, crossHeaders)
	want4xx(t, status, "cross-site auth setup")
	as, _ = getAuthStatus(t, anon, base)
	if !as.SetupRequired {
		t.Fatalf("cross-site setup must not create an account")
	}

	remotePayload, err := json.Marshal(creds)
	if err != nil {
		t.Fatalf("marshal remote setup payload: %v", err)
	}
	remoteReq, err := http.NewRequest(http.MethodPost, base+"/api/auth/setup", bytes.NewReader(remotePayload))
	if err != nil {
		t.Fatalf("create remote setup request: %v", err)
	}
	remoteReq.RemoteAddr = "203.0.113.25:43120"
	remoteReq.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	env.mux.ServeHTTP(rec, remoteReq)
	want4xx(t, rec.Code, "remote auth setup")
	as, _ = getAuthStatus(t, anon, base)
	if !as.SetupRequired {
		t.Fatalf("remote setup must not create an account")
	}

	status, _, _ = doJSON(t, adminClient, http.MethodPost, base+"/api/auth/setup", creds, nil)
	want2xx(t, status, "local auth setup")
	as, raw := getAuthStatus(t, adminClient, base)
	if as.SetupRequired || !as.Authenticated {
		t.Fatalf("after setup auth status: setupRequired=%v authenticated=%v, want false/true", as.SetupRequired, as.Authenticated)
	}
	if strings.Contains(string(raw), testAdminPass) {
		t.Fatalf("auth status leaked password after setup")
	}

	initialTokens, _ := getTokens(t, adminClient, base)
	if !initialTokens.Anonymous || len(initialTokens.Tokens) != 0 {
		t.Fatalf("fresh no-token config should be anonymous with no tokens")
	}

	loginClient := newJarClient(t)
	status, _, _ = doJSON(t, loginClient, http.MethodPost, base+"/api/auth/login", map[string]any{
		"username": testAdminUser,
		"password": testWrongPass,
	}, nil)
	want4xx(t, status, "login with wrong password")
	as, _ = getAuthStatus(t, loginClient, base)
	if as.Authenticated {
		t.Fatalf("failed login must not authenticate")
	}

	status, _, _ = doJSON(t, loginClient, http.MethodPost, base+"/api/auth/login", creds, nil)
	want2xx(t, status, "login with correct password")
	as, _ = getAuthStatus(t, loginClient, base)
	if !as.Authenticated {
		t.Fatalf("successful login should authenticate")
	}

	beforePort := env.store.GetConfig().Server.Port
	status, _, _ = doJSON(t, loginClient, http.MethodPut, base+"/api/settings", map[string]any{
		"host": "127.0.0.1",
		"port": beforePort + 7,
	}, crossHeaders)
	want4xx(t, status, "cross-site settings update")
	if env.store.GetConfig().Server.Port != beforePort {
		t.Fatalf("cross-site settings update modified config")
	}

	beforeList, _ := getTokens(t, loginClient, base)
	status, _, _ = doJSON(t, loginClient, http.MethodPost, base+"/api/tokens", map[string]any{
		"name":       "cross-site-token",
		"sourceIds":  []string{sourceAlpha},
		"allSources": false,
	}, crossHeaders)
	want4xx(t, status, "cross-site token creation")
	afterList, _ := getTokens(t, loginClient, base)
	if len(afterList.Tokens) != len(beforeList.Tokens) {
		t.Fatalf("cross-site token creation changed token list")
	}

	hubStatus := getHubStatus(t, loginClient, base)
	if hubStatus["mcpUrl"] != env.handler.MCPURL {
		t.Fatalf("GET /api/status mcpUrl=%v, want %q", hubStatus["mcpUrl"], env.handler.MCPURL)
	}
	if hubStatus["configPath"] != env.cfgPath {
		t.Fatalf("GET /api/status configPath=%v, want %q", hubStatus["configPath"], env.cfgPath)
	}
	if _, ok := hubStatus["executablePath"]; !ok {
		t.Fatalf("GET /api/status missing executablePath")
	}
	if serverHasAuthToken(t, loginClient, base) {
		t.Fatalf("initial anonymous mode should not report hasAuthToken")
	}

	status, createRaw, _ := doJSON(t, loginClient, http.MethodPost, base+"/api/tokens", map[string]any{
		"name":       "ci-readonly-alpha",
		"sourceIds":  []string{sourceAlpha},
		"allSources": false,
	}, nil)
	want2xx(t, status, "create token")
	var created struct {
		Token string `json:"token"`
		ID    string `json:"id"`
	}
	decodeJSON(t, createRaw, &created, "create token")
	if created.Token == "" || created.ID == "" {
		t.Fatalf("create token returned empty token or id")
	}
	if strings.Contains(string(createRaw), testAdminPass) {
		t.Fatalf("create token response leaked password")
	}

	if !authorizedFor(env, "Bearer "+created.Token, sourceAlpha) {
		t.Fatalf("new token should allow its selected source")
	}
	if authorizedFor(env, "Bearer "+created.Token, sourceBeta) {
		t.Fatalf("restricted token must not allow another source")
	}
	if authorizedFor(env, "", sourceAlpha) {
		t.Fatalf("creating a token must force anonymous access off")
	}
	if authorizedFor(env, "Bearer wrong-token", sourceAlpha) {
		t.Fatalf("wrong MCP token must be rejected")
	}
	if !serverHasAuthToken(t, loginClient, base) {
		t.Fatalf("token mode should report server.hasAuthToken=true")
	}

	list, _ := getTokens(t, loginClient, base)
	if list.Anonymous {
		t.Fatalf("anonymous must be false when a token exists")
	}
	if len(list.Tokens) != 1 {
		t.Fatalf("token list length=%d, want 1", len(list.Tokens))
	}
	tv := list.Tokens[0]
	if tv.ID != created.ID || tv.Name != "ci-readonly-alpha" || tv.Token != created.Token || tv.AllSources || tv.Legacy {
		t.Fatalf("unexpected token metadata: %+v", tv)
	}
	if len(tv.SourceIDs) != 1 || tv.SourceIDs[0] != sourceAlpha {
		t.Fatalf("token sourceIds=%v, want [%s]", tv.SourceIDs, sourceAlpha)
	}

	status, _, _ = doJSON(t, loginClient, http.MethodPut, base+"/api/tokens/"+url.PathEscape(created.ID), map[string]any{
		"name":       "ci-readonly-beta",
		"sourceIds":  []string{sourceBeta},
		"allSources": false,
	}, nil)
	want2xx(t, status, "update token range")
	if authorizedFor(env, "Bearer "+created.Token, sourceAlpha) {
		t.Fatalf("updated token must no longer allow alpha")
	}
	if !authorizedFor(env, "Bearer "+created.Token, sourceBeta) {
		t.Fatalf("updated token should allow beta")
	}

	status, _, _ = doJSON(t, loginClient, http.MethodPut, base+"/api/tokens/"+url.PathEscape(created.ID), map[string]any{
		"name":       "ci-all-sources",
		"sourceIds":  []string{},
		"allSources": true,
	}, nil)
	want2xx(t, status, "update token to all sources")
	if !authorizedFor(env, "Bearer "+created.Token, sourceAlpha) || !authorizedFor(env, "Bearer "+created.Token, sourceBeta) {
		t.Fatalf("all-sources token should allow both databases")
	}
	listAfterUpdate, _ := getTokens(t, loginClient, base)
	if len(listAfterUpdate.Tokens) != 1 || listAfterUpdate.Tokens[0].Token != created.Token {
		t.Fatalf("GET /api/tokens should keep viewable token after update, got %+v", listAfterUpdate.Tokens)
	}

	status, _, _ = doJSON(t, loginClient, http.MethodPut, base+"/api/tokens/access", map[string]any{
		"anonymous": true,
	}, nil)
	if status >= 500 {
		t.Fatalf("attempting anonymous with token present returned status=%d", status)
	}
	list, _ = getTokens(t, loginClient, base)
	if list.Anonymous {
		t.Fatalf("anonymous must be forced off while a token exists")
	}
	if authorizedFor(env, "", sourceAlpha) {
		t.Fatalf("anonymous request must remain rejected while a token exists")
	}

	status, _, _ = doJSON(t, loginClient, http.MethodPut, base+"/api/settings", map[string]any{
		"host":          "127.0.0.1",
		"port":          18082,
		"authToken":     "evil-token-should-not-apply",
		"keepAuthToken": false,
	}, nil)
	want2xx(t, status, "update settings host/port")
	cfg := env.store.GetConfig()
	if cfg.Server.Port != 18082 {
		t.Fatalf("settings did not update port: got %d", cfg.Server.Port)
	}
	if !authorizedFor(env, "Bearer "+created.Token, sourceAlpha) {
		t.Fatalf("settings update must not disturb managed MCP tokens")
	}
	if authorizedFor(env, "Bearer evil-token-should-not-apply", sourceAlpha) {
		t.Fatalf("settings must not install authToken from request body")
	}
	list, _ = getTokens(t, loginClient, base)
	if list.Anonymous || len(list.Tokens) != 1 || list.Tokens[0].Token != created.Token {
		t.Fatalf("settings update changed token state: %+v", list)
	}

	status, snippetRaw, _ := doJSON(t, loginClient, http.MethodGet, base+"/api/clients/claude_code/snippet", nil, nil)
	want2xx(t, status, "GET client snippet")
	if !strings.Contains(string(snippetRaw), "YOUR_MCP_TOKEN") {
		t.Fatalf("client snippet should contain YOUR_MCP_TOKEN placeholder")
	}
	if strings.Contains(string(snippetRaw), created.Token) {
		t.Fatalf("client snippet leaked token plaintext")
	}
	if strings.Contains(string(snippetRaw), testAdminPass) {
		t.Fatalf("client snippet leaked admin password")
	}

	status, _, _ = doJSON(t, loginClient, http.MethodDelete, base+"/api/tokens/"+url.PathEscape(created.ID), nil, nil)
	want2xx(t, status, "delete last token")
	if authorizedFor(env, "Bearer "+created.Token, sourceAlpha) {
		t.Fatalf("deleted token must be rejected")
	}
	if authorizedFor(env, "", sourceAlpha) {
		t.Fatalf("anonymous must remain off after deleting the last token")
	}
	list, _ = getTokens(t, loginClient, base)
	if list.Anonymous || len(list.Tokens) != 0 {
		t.Fatalf("after deleting last token: anonymous=%v tokens=%d, want false/0", list.Anonymous, len(list.Tokens))
	}
	if !serverHasAuthToken(t, loginClient, base) {
		t.Fatalf("with no tokens and anonymous off, hasAuthToken should be true")
	}

	status, _, _ = doJSON(t, loginClient, http.MethodPut, base+"/api/tokens/access", map[string]any{
		"anonymous": true,
	}, nil)
	want2xx(t, status, "explicitly enable anonymous with no tokens")
	list, _ = getTokens(t, loginClient, base)
	if !list.Anonymous || len(list.Tokens) != 0 {
		t.Fatalf("explicit anonymous enable failed")
	}
	if !authorizedFor(env, "", sourceAlpha) || !authorizedFor(env, "", sourceBeta) {
		t.Fatalf("explicit anonymous mode should allow no-token access")
	}
	if serverHasAuthToken(t, loginClient, base) {
		t.Fatalf("explicit anonymous mode should report hasAuthToken=false")
	}

	status, _, _ = doJSON(t, loginClient, http.MethodPut, base+"/api/tokens/access", map[string]any{
		"anonymous": false,
	}, nil)
	want2xx(t, status, "explicitly disable anonymous")
	if authorizedFor(env, "", sourceAlpha) {
		t.Fatalf("anonymous should be rejected after explicit disable")
	}
	if !serverHasAuthToken(t, loginClient, base) {
		t.Fatalf("anonymous disabled should report hasAuthToken=true")
	}

	status, _, _ = doJSON(t, loginClient, http.MethodPost, base+"/api/auth/password", map[string]any{
		"oldPassword": testWrongPass,
		"newPassword": testNewPass,
	}, nil)
	want4xx(t, status, "change password with wrong old password")
	status, _, _ = doJSON(t, loginClient, http.MethodGet, base+"/api/tokens", nil, nil)
	want2xx(t, status, "session should remain valid after failed password change")

	status, _, _ = doJSON(t, loginClient, http.MethodPost, base+"/api/auth/password", map[string]any{
		"oldPassword": testAdminPass,
		"newPassword": testNewPass,
	}, nil)
	want2xx(t, status, "change password")
	status, _, _ = doJSON(t, loginClient, http.MethodGet, base+"/api/tokens", nil, nil)
	want401(t, status, "password change must log out current session")
	as, _ = getAuthStatus(t, loginClient, base)
	if as.Authenticated {
		t.Fatalf("password change must clear authenticated state")
	}

	oldClient := newJarClient(t)
	status, _, _ = doJSON(t, oldClient, http.MethodPost, base+"/api/auth/login", creds, nil)
	want4xx(t, status, "login with old password after change")

	newCreds := map[string]any{
		"username": testAdminUser,
		"password": testNewPass,
	}
	newClient := newJarClient(t)
	status, _, _ = doJSON(t, newClient, http.MethodPost, base+"/api/auth/login", newCreds, nil)
	want2xx(t, status, "login with new password")
	status, _, _ = doJSON(t, newClient, http.MethodGet, base+"/api/tokens", nil, nil)
	want2xx(t, status, "GET /api/tokens after new-password login")

	status, _, _ = doJSON(t, newClient, http.MethodPost, base+"/api/auth/logout", nil, nil)
	want2xx(t, status, "logout")
	status, _, _ = doJSON(t, newClient, http.MethodGet, base+"/api/tokens", nil, nil)
	want401(t, status, "logout must invalidate session")
	as, _ = getAuthStatus(t, newClient, base)
	if as.Authenticated {
		t.Fatalf("logout must clear authenticated state")
	}
}

func TestLegacySingleTokenCompatAndRevoke(t *testing.T) {
	env := newTestEnv(t)
	_, base := startServer(t, env.mux)

	if err := env.store.ModifyServer(func(srv *config.ServerConfig) error {
		srv.AuthToken = testLegacyToken
		return nil
	}); err != nil {
		t.Fatalf("install legacy authToken in temp config: %v", err)
	}

	if !authorizedFor(env, "Bearer "+testLegacyToken, sourceAlpha) ||
		!authorizedFor(env, "Bearer "+testLegacyToken, sourceBeta) {
		t.Fatalf("legacy single token should authorize all sources")
	}
	if authorizedFor(env, "", sourceAlpha) {
		t.Fatalf("legacy single-token config must not be anonymous")
	}

	client := newJarClient(t)
	creds := map[string]any{
		"username": testAdminUser,
		"password": testAdminPass,
	}

	status, _, _ := doJSON(t, client, http.MethodPost, base+"/api/auth/setup", creds, nil)
	want2xx(t, status, "legacy-env auth setup")
	status, _, _ = doJSON(t, client, http.MethodPost, base+"/api/auth/login", creds, nil)
	want2xx(t, status, "legacy-env auth login")

	list, _ := getTokens(t, client, base)
	if list.Anonymous {
		t.Fatalf("legacy single-token config should not be anonymous")
	}
	if len(list.Tokens) != 1 {
		t.Fatalf("legacy config should expose exactly one compatible token, got %d", len(list.Tokens))
	}
	legacy := list.Tokens[0]
	if !legacy.Legacy || !legacy.AllSources || legacy.ID == "" || legacy.Token != testLegacyToken {
		t.Fatalf("legacy token metadata invalid: %+v", legacy)
	}
	if !serverHasAuthToken(t, client, base) {
		t.Fatalf("legacy token mode should report hasAuthToken=true")
	}

	status, _, _ = doJSON(t, client, http.MethodDelete, base+"/api/tokens/"+url.PathEscape(legacy.ID), nil, nil)
	want2xx(t, status, "revoke legacy token")
	if authorizedFor(env, "Bearer "+testLegacyToken, sourceAlpha) {
		t.Fatalf("revoked legacy token must be rejected")
	}
	if authorizedFor(env, "", sourceAlpha) {
		t.Fatalf("anonymous must remain off after revoking last legacy token")
	}
	list, _ = getTokens(t, client, base)
	if list.Anonymous || len(list.Tokens) != 0 {
		t.Fatalf("legacy token revoke should leave anonymous=false and no tokens")
	}
	if !serverHasAuthToken(t, client, base) {
		t.Fatalf("after legacy revoke with anonymous off, hasAuthToken should be true")
	}

	status, _, _ = doJSON(t, client, http.MethodPut, base+"/api/tokens/access", map[string]any{
		"anonymous": true,
	}, nil)
	want2xx(t, status, "explicit anonymous enable after legacy revoke")
	if !authorizedFor(env, "", sourceAlpha) || !authorizedFor(env, "", sourceBeta) {
		t.Fatalf("explicit anonymous mode should allow access after legacy revoke")
	}
	if authorizedFor(env, "Bearer "+testLegacyToken, sourceAlpha) {
		t.Fatalf("revoked legacy token must stay rejected after enabling anonymous")
	}
}
