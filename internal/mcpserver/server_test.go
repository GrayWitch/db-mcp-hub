package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"db-mcp-hub/internal/config"
	"db-mcp-hub/internal/dbmgr"
)

type queryCall struct {
	SourceID string
	RawSQL   string
	MaxRows  int
	Channel  string
}

type searchCall struct {
	SourceID  string
	Pattern   string
	TableName string
	Limit     int
	Channel   string
}

type mockExecutor struct {
	mu sync.Mutex

	sources []config.DataSourceConfig

	queryResult *dbmgr.QueryResult
	queryErr    error
	queryCalls  []queryCall

	searchResult *dbmgr.SearchResult
	searchErr    error
	searchCalls  []searchCall
}

func (m *mockExecutor) ListEnabledSources() []config.DataSourceConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]config.DataSourceConfig, len(m.sources))
	copy(out, m.sources)
	return out
}

func (m *mockExecutor) ExecuteQuery(_ context.Context, sourceID, rawSQL string, maxRowsOverride int, channel string) (*dbmgr.QueryResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.queryCalls = append(m.queryCalls, queryCall{
		SourceID: sourceID,
		RawSQL:   rawSQL,
		MaxRows:  maxRowsOverride,
		Channel:  channel,
	})
	if m.queryErr != nil {
		return nil, m.queryErr
	}
	return m.queryResult, nil
}

func (m *mockExecutor) SearchObjects(_ context.Context, sourceID, pattern, tableName string, limit int, channel string) (*dbmgr.SearchResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.searchCalls = append(m.searchCalls, searchCall{
		SourceID:  sourceID,
		Pattern:   pattern,
		TableName: tableName,
		Limit:     limit,
		Channel:   channel,
	})
	if m.searchErr != nil {
		return nil, m.searchErr
	}
	return m.searchResult, nil
}

func (m *mockExecutor) lastQueryCall() (queryCall, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.queryCalls) == 0 {
		return queryCall{}, false
	}
	return m.queryCalls[len(m.queryCalls)-1], true
}

func (m *mockExecutor) lastSearchCall() (searchCall, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.searchCalls) == 0 {
		return searchCall{}, false
	}
	return m.searchCalls[len(m.searchCalls)-1], true
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *rpcError       `json:"error"`
}

type toolCallResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	StructuredContent json.RawMessage `json:"structuredContent"`
	IsError           bool            `json:"isError"`
}

func postJSONRPC(t *testing.T, client *http.Client, endpoint, authHeader string, id int, method string, params any) (int, http.Header, []byte) {
	t.Helper()
	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
	}
	if params != nil {
		payload["params"] = params
	}
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal request %s: %v", method, err)
	}
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("create request %s: %v", method, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("post %s: %v", method, err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response %s: %v", method, err)
	}
	return resp.StatusCode, resp.Header, respBody
}

func mustRPC(t *testing.T, status int, body []byte) rpcResponse {
	t.Helper()
	if status != http.StatusOK {
		t.Fatalf("unexpected HTTP status %d, body: %s", status, string(body))
	}
	var rpc rpcResponse
	if err := json.Unmarshal(body, &rpc); err != nil {
		t.Fatalf("decode JSON-RPC response %s: %v", string(body), err)
	}
	if rpc.Error != nil {
		t.Fatalf("unexpected JSON-RPC error: code=%d message=%s", rpc.Error.Code, rpc.Error.Message)
	}
	if len(rpc.Result) == 0 || string(rpc.Result) == "null" {
		t.Fatalf("missing JSON-RPC result, body: %s", string(body))
	}
	return rpc
}

func initialize(t *testing.T, client *http.Client, endpoint, authHeader string, version string) rpcResponse {
	t.Helper()
	status, _, body := postJSONRPC(t, client, endpoint, authHeader, 1, "initialize", map[string]any{
		"protocolVersion": "2025-06-18",
		"capabilities":    map[string]any{},
		"clientInfo": map[string]any{
			"name":    "mcpserver-test",
			"version": "1.0.0",
		},
	})
	rpc := mustRPC(t, status, body)
	var res struct {
		ProtocolVersion string `json:"protocolVersion"`
		ServerInfo      struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
	}
	if err := json.Unmarshal(rpc.Result, &res); err != nil {
		t.Fatalf("decode initialize result: %v", err)
	}
	if res.ServerInfo.Name != serverName {
		t.Errorf("serverInfo.name = %q, want %q", res.ServerInfo.Name, serverName)
	}
	if res.ServerInfo.Version != version {
		t.Errorf("serverInfo.version = %q, want %q", res.ServerInfo.Version, version)
	}
	if res.ProtocolVersion == "" {
		t.Error("initialize result protocolVersion is empty")
	}
	return rpc
}

func callTool(t *testing.T, client *http.Client, endpoint, authHeader string, id int, name string, arguments any) toolCallResult {
	t.Helper()
	params := map[string]any{"name": name}
	if arguments != nil {
		params["arguments"] = arguments
	}
	status, _, body := postJSONRPC(t, client, endpoint, authHeader, id, "tools/call", params)
	rpc := mustRPC(t, status, body)
	var res toolCallResult
	if err := json.Unmarshal(rpc.Result, &res); err != nil {
		t.Fatalf("decode tool result for %s: %v", name, err)
	}
	return res
}

func newTestSources() []config.DataSourceConfig {
	return []config.DataSourceConfig{
		{
			ID:          "ora1",
			Name:        "Oracle Prod",
			Type:        config.DBOracle,
			Host:        "secret-oracle-host.internal",
			Port:        1521,
			Database:    "ORCL",
			Username:    "secret_oracle_user",
			Password:    "super-secret-oracle-password",
			ReadOnly:    true,
			MaxRows:     200,
			TimeoutSec:  15,
			Enabled:     true,
			Description: "生产库只读连接",
		},
		{
			ID:       "pg1",
			Name:     "PostgreSQL Dev",
			Type:     config.DBPostgres,
			Host:     "secret-pg-host.internal",
			Port:     5432,
			Database: "mes_dev",
			Username: "secret_pg_user",
			Password: "super-secret-pg-password",
			ReadOnly: false,
			MaxRows:  500,
			Enabled:  true,
		},
	}
}

func TestHTTPInitializeAndToolsList(t *testing.T) {
	mock := &mockExecutor{sources: newTestSources()}
	ts := httptest.NewServer(NewHTTPHandler(mock, "v1.2.3", ""))
	defer ts.Close()

	client := ts.Client()
	initialize(t, client, ts.URL, "", "v1.2.3")

	status, _, body := postJSONRPC(t, client, ts.URL, "", 2, "tools/list", map[string]any{})
	rpc := mustRPC(t, status, body)

	var listRes struct {
		Tools []struct {
			Name        string         `json:"name"`
			Description string         `json:"description"`
			InputSchema map[string]any `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(rpc.Result, &listRes); err != nil {
		t.Fatalf("decode tools/list result: %v", err)
	}
	if len(listRes.Tools) != 3 {
		t.Fatalf("tools/list returned %d tools, want 3", len(listRes.Tools))
	}

	tools := make(map[string]struct {
		Description string
		Schema      map[string]any
	}, len(listRes.Tools))
	for _, tool := range listRes.Tools {
		if tool.Name == "" || tool.Description == "" {
			t.Errorf("tool %q has empty name or description", tool.Name)
		}
		tools[tool.Name] = struct {
			Description string
			Schema      map[string]any
		}{Description: tool.Description, Schema: tool.InputSchema}
	}
	for _, want := range []string{"list_sources", "search_objects", "execute_sql"} {
		if _, ok := tools[want]; !ok {
			t.Errorf("tools/list missing tool %q", want)
		}
	}

	checkProperties := func(toolName string, wantProps ...string) map[string]any {
		t.Helper()
		tool, ok := tools[toolName]
		if !ok {
			t.Fatalf("missing tool %q", toolName)
		}
		props, ok := tool.Schema["properties"].(map[string]any)
		if !ok {
			t.Fatalf("tool %q inputSchema has no properties: %#v", toolName, tool.Schema)
		}
		for _, prop := range wantProps {
			raw, ok := props[prop]
			if !ok {
				t.Errorf("tool %q inputSchema missing property %q", toolName, prop)
				continue
			}
			propSchema, ok := raw.(map[string]any)
			if !ok {
				t.Errorf("tool %q property %q schema has unexpected type %T", toolName, prop, raw)
				continue
			}
			desc, _ := propSchema["description"].(string)
			if strings.TrimSpace(desc) == "" {
				t.Errorf("tool %q property %q missing description", toolName, prop)
			}
		}
		return props
	}

	checkProperties("search_objects", "sourceId", "pattern", "tableName", "limit")
	execProps := checkProperties("execute_sql", "sourceId", "sql", "maxRows")
	sqlSchema, _ := execProps["sql"].(map[string]any)
	if sqlSchema == nil {
		t.Fatalf("execute_sql sql property is not an object schema")
	}
	if sqlSchema["type"] != "string" {
		t.Errorf("execute_sql sql property type = %v, want string", sqlSchema["type"])
	}
	required, _ := tools["execute_sql"].Schema["required"].([]any)
	foundSQLRequired := false
	for _, r := range required {
		if r == "sql" {
			foundSQLRequired = true
			break
		}
	}
	if !foundSQLRequired {
		t.Errorf("execute_sql inputSchema required = %v, want to contain sql", required)
	}
}

func TestToolListSources(t *testing.T) {
	mock := &mockExecutor{sources: newTestSources()}
	ts := httptest.NewServer(NewHTTPHandler(mock, "v1.0.0", ""))
	defer ts.Close()

	client := ts.Client()
	initialize(t, client, ts.URL, "", "v1.0.0")

	res := callTool(t, client, ts.URL, "", 2, "list_sources", map[string]any{})
	if res.IsError {
		t.Fatalf("list_sources returned tool error: %s", res.text())
	}

	var out ListSourcesOutput
	if err := json.Unmarshal(res.StructuredContent, &out); err != nil {
		t.Fatalf("decode list_sources structured content: %v", err)
	}
	if len(out.Sources) != 2 {
		t.Fatalf("list_sources returned %d sources, want 2", len(out.Sources))
	}
	first := out.Sources[0]
	if first.ID != "ora1" || first.Name != "Oracle Prod" || first.Type != string(config.DBOracle) {
		t.Errorf("unexpected first source summary: %+v", first)
	}
	if first.Database != "ORCL" || !first.ReadOnly || first.MaxRows != 200 || first.Description != "生产库只读连接" {
		t.Errorf("unexpected first source details: %+v", first)
	}
	second := out.Sources[1]
	if second.ID != "pg1" || second.ReadOnly || second.MaxRows != 500 {
		t.Errorf("unexpected second source summary: %+v", second)
	}

	raw := string(res.StructuredContent)
	for _, secret := range []string{
		"secret-oracle-host.internal",
		"secret-pg-host.internal",
		"secret_oracle_user",
		"secret_pg_user",
		"super-secret-oracle-password",
		"super-secret-pg-password",
	} {
		if strings.Contains(raw, secret) {
			t.Errorf("list_sources leaked sensitive value %q in %s", secret, raw)
		}
	}

	var rawMap map[string]any
	if err := json.Unmarshal(res.StructuredContent, &rawMap); err != nil {
		t.Fatalf("decode raw list_sources output: %v", err)
	}
	sourcesRaw, _ := rawMap["sources"].([]any)
	if len(sourcesRaw) == 0 {
		t.Fatalf("list_sources output missing sources array: %s", raw)
	}
	firstRaw, _ := sourcesRaw[0].(map[string]any)
	for _, forbiddenKey := range []string{"host", "port", "username", "password", "hasPassword"} {
		if _, exists := firstRaw[forbiddenKey]; exists {
			t.Errorf("list_sources output must not contain key %q: %s", forbiddenKey, raw)
		}
	}
}

func TestToolSearchObjectsListAndDescribe(t *testing.T) {
	mock := &mockExecutor{
		sources: newTestSources(),
		searchResult: &dbmgr.SearchResult{
			SourceID: "ora1",
			Mode:     "list",
			Objects: []dbmgr.ObjectItem{
				{Schema: "APP", Name: "USERS", Type: "TABLE", Comment: "用户表"},
				{Schema: "APP", Name: "USER_VIEW", Type: "VIEW", Comment: "用户视图"},
			},
			DurationMs: 12,
		},
	}
	ts := httptest.NewServer(NewHTTPHandler(mock, "v1.0.0", ""))
	defer ts.Close()
	client := ts.Client()

	res := callTool(t, client, ts.URL, "", 2, "search_objects", map[string]any{
		"sourceId": "ora1",
		"pattern":  "user",
		"limit":    10,
	})
	if res.IsError {
		t.Fatalf("search_objects returned tool error: %s", res.text())
	}
	var listOut dbmgr.SearchResult
	if err := json.Unmarshal(res.StructuredContent, &listOut); err != nil {
		t.Fatalf("decode search_objects structured content: %v", err)
	}
	if listOut.Mode != "list" || len(listOut.Objects) != 2 || listOut.Objects[0].Name != "USERS" {
		t.Errorf("unexpected search list result: %+v", listOut)
	}
	call, ok := mock.lastSearchCall()
	if !ok {
		t.Fatal("mock SearchObjects was not called")
	}
	if call.SourceID != "ora1" || call.Pattern != "user" || call.TableName != "" || call.Limit != 10 || call.Channel != mcpChannel {
		t.Errorf("unexpected SearchObjects call: %+v", call)
	}

	// 默认 limit 为 50，超限时收敛到 500。
	callTool(t, client, ts.URL, "", 3, "search_objects", map[string]any{"pattern": "user"})
	call, _ = mock.lastSearchCall()
	if call.Limit != 50 {
		t.Errorf("default search limit = %d, want 50", call.Limit)
	}

	callTool(t, client, ts.URL, "", 4, "search_objects", map[string]any{"pattern": "user", "limit": 9999})
	call, _ = mock.lastSearchCall()
	if call.Limit != 500 {
		t.Errorf("capped search limit = %d, want 500", call.Limit)
	}

	// 描述表结构
	mock.searchResult = &dbmgr.SearchResult{
		SourceID: "ora1",
		Mode:     "describe",
		Detail: &dbmgr.TableDetail{
			Schema:  "APP",
			Name:    "USERS",
			Type:    "TABLE",
			Comment: "用户表",
			Columns: []dbmgr.ColumnInfo{
				{Name: "ID", DataType: "NUMBER", Nullable: false, IsPrimaryKey: true, Comment: "主键"},
				{Name: "NAME", DataType: "VARCHAR2(100)", Nullable: true},
			},
			PrimaryKey: []string{"ID"},
			Indexes: []dbmgr.IndexInfo{
				{Name: "PK_USERS", Unique: true, Columns: []string{"ID"}},
			},
		},
		DurationMs: 8,
	}
	res = callTool(t, client, ts.URL, "", 5, "search_objects", map[string]any{
		"sourceId":  "ora1",
		"tableName": "USERS",
	})
	if res.IsError {
		t.Fatalf("search_objects describe returned tool error: %s", res.text())
	}
	var detailOut dbmgr.SearchResult
	if err := json.Unmarshal(res.StructuredContent, &detailOut); err != nil {
		t.Fatalf("decode describe structured content: %v", err)
	}
	if detailOut.Mode != "describe" || detailOut.Detail == nil || detailOut.Detail.Name != "USERS" {
		t.Fatalf("unexpected describe result: %+v", detailOut)
	}
	if len(detailOut.Detail.Columns) != 2 || !detailOut.Detail.Columns[0].IsPrimaryKey {
		t.Errorf("unexpected describe columns: %+v", detailOut.Detail.Columns)
	}
	if len(detailOut.Detail.PrimaryKey) != 1 || detailOut.Detail.PrimaryKey[0] != "ID" {
		t.Errorf("unexpected describe primary key: %+v", detailOut.Detail.PrimaryKey)
	}
	if len(detailOut.Detail.Indexes) != 1 || detailOut.Detail.Indexes[0].Name != "PK_USERS" {
		t.Errorf("unexpected describe indexes: %+v", detailOut.Detail.Indexes)
	}
	call, _ = mock.lastSearchCall()
	if call.SourceID != "ora1" || call.TableName != "USERS" || call.Pattern != "" || call.Limit != 50 || call.Channel != mcpChannel {
		t.Errorf("unexpected describe call: %+v", call)
	}
}

func TestToolExecuteSQL(t *testing.T) {
	mock := &mockExecutor{
		sources: newTestSources(),
		queryResult: &dbmgr.QueryResult{
			SourceID: "ora1",
			Columns:  []string{"ID", "NAME"},
			Rows: []map[string]any{
				{"ID": 1, "NAME": "alice"},
				{"ID": 2, "NAME": "bob"},
			},
			RowCount:   2,
			Truncated:  false,
			DurationMs: 7,
		},
	}
	ts := httptest.NewServer(NewHTTPHandler(mock, "v1.0.0", ""))
	defer ts.Close()
	client := ts.Client()

	sql := "SELECT ID, NAME FROM USERS"
	res := callTool(t, client, ts.URL, "", 2, "execute_sql", map[string]any{
		"sourceId": "ora1",
		"sql":      sql,
		"maxRows":  50,
	})
	if res.IsError {
		t.Fatalf("execute_sql returned tool error: %s", res.text())
	}
	var queryOut dbmgr.QueryResult
	if err := json.Unmarshal(res.StructuredContent, &queryOut); err != nil {
		t.Fatalf("decode execute_sql structured content: %v", err)
	}
	if queryOut.SourceID != "ora1" || queryOut.RowCount != 2 || len(queryOut.Rows) != 2 {
		t.Errorf("unexpected query result: %+v", queryOut)
	}
	if queryOut.Columns[0] != "ID" || queryOut.Columns[1] != "NAME" {
		t.Errorf("unexpected query columns: %+v", queryOut.Columns)
	}
	call, ok := mock.lastQueryCall()
	if !ok {
		t.Fatal("mock ExecuteQuery was not called")
	}
	if call.SourceID != "ora1" || call.RawSQL != sql || call.MaxRows != 50 || call.Channel != mcpChannel {
		t.Errorf("unexpected ExecuteQuery call: %+v", call)
	}

	// maxRows 超过数据源自身上限（ora1 为 200）时应在调用执行器前拒绝。
	beforeCalls := len(mock.queryCalls)
	res = callTool(t, client, ts.URL, "", 3, "execute_sql", map[string]any{
		"sourceId": "ora1",
		"sql":      sql,
		"maxRows":  500,
	})
	if !res.IsError {
		t.Fatalf("expected tool error when maxRows exceeds source limit, got: %s", res.text())
	}
	if !strings.Contains(res.text(), "超过") && !strings.Contains(res.text(), "最大行数") {
		t.Errorf("unexpected maxRows error message: %s", res.text())
	}
	if len(mock.queryCalls) != beforeCalls {
		t.Errorf("executor should not be called when maxRows exceeds source limit")
	}

	// 单库场景下省略 sourceId 仍可自动选用该库进行上限校验。
	single := &mockExecutor{
		sources: []config.DataSourceConfig{{ID: "only", MaxRows: 100}},
		queryResult: &dbmgr.QueryResult{
			SourceID: "only",
			Columns:  []string{"X"},
			Rows:     []map[string]any{{"X": 1}},
			RowCount: 1,
		},
	}
	singleTS := httptest.NewServer(NewHTTPHandler(single, "v1.0.0", ""))
	defer singleTS.Close()
	singleClient := singleTS.Client()

	res = callTool(t, singleClient, singleTS.URL, "", 2, "execute_sql", map[string]any{
		"sql":     "SELECT 1 AS X",
		"maxRows": 100,
	})
	if res.IsError {
		t.Fatalf("execute_sql single-source call returned tool error: %s", res.text())
	}
	call, ok = single.lastQueryCall()
	if !ok {
		t.Fatal("single mock ExecuteQuery was not called")
	}
	if call.SourceID != "" || call.MaxRows != 100 || call.Channel != mcpChannel {
		t.Errorf("unexpected single-source ExecuteQuery call: %+v", call)
	}

	res = callTool(t, singleClient, singleTS.URL, "", 3, "execute_sql", map[string]any{
		"sql":     "SELECT 1 AS X",
		"maxRows": 101,
	})
	if !res.IsError {
		t.Fatalf("expected tool error for single-source maxRows over limit, got: %s", res.text())
	}

	// 空 SQL 在处理器中被拒绝。
	res = callTool(t, client, ts.URL, "", 4, "execute_sql", map[string]any{
		"sourceId": "ora1",
		"sql":      "   ",
	})
	if !res.IsError {
		t.Fatalf("expected tool error for blank SQL, got: %s", res.text())
	}
	if !strings.Contains(res.text(), "SQL") {
		t.Errorf("unexpected blank SQL error message: %s", res.text())
	}

	// 缺少必填 SQL 时由输入 schema 校验拦截。
	res = callTool(t, client, ts.URL, "", 5, "execute_sql", map[string]any{
		"sourceId": "ora1",
	})
	if !res.IsError {
		t.Fatalf("expected tool error when sql is missing, got: %s", res.text())
	}

	// 执行器错误作为工具错误返回。
	mock.queryErr = errors.New("执行失败: 连接超时")
	res = callTool(t, client, ts.URL, "", 6, "execute_sql", map[string]any{
		"sourceId": "ora1",
		"sql":      "SELECT 1",
	})
	if !res.IsError {
		t.Fatalf("expected tool error from executor, got: %s", res.text())
	}
	if !strings.Contains(res.text(), "连接超时") {
		t.Errorf("unexpected executor error message: %s", res.text())
	}
}

func TestSearchObjectsExecutorError(t *testing.T) {
	mock := &mockExecutor{
		sources:   newTestSources(),
		searchErr: errors.New("未找到表 USERS"),
	}
	ts := httptest.NewServer(NewHTTPHandler(mock, "v1.0.0", ""))
	defer ts.Close()

	res := callTool(t, ts.Client(), ts.URL, "", 2, "search_objects", map[string]any{"tableName": "USERS"})
	if !res.IsError {
		t.Fatalf("expected tool error from search executor, got: %s", res.text())
	}
	if !strings.Contains(res.text(), "未找到表") {
		t.Errorf("unexpected search error message: %s", res.text())
	}
}

func TestHTTPAuthToken(t *testing.T) {
	const token = "test-secret-token"
	mock := &mockExecutor{sources: newTestSources()}
	ts := httptest.NewServer(NewHTTPHandler(mock, "v9.9.9", token))
	defer ts.Close()
	client := ts.Client()

	t.Run("missing authorization header", func(t *testing.T) {
		status, header, body := postJSONRPC(t, client, ts.URL, "", 1, "initialize", map[string]any{
			"protocolVersion": "2025-06-18",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "test", "version": "1.0.0"},
		})
		if status != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401, body: %s", status, string(body))
		}
		if ct := header.Get("Content-Type"); !strings.Contains(ct, "application/json") {
			t.Errorf("Content-Type = %q, want application/json", ct)
		}
		var payload map[string]any
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("401 body is not valid JSON (%v): %s", err, string(body))
		}
		if payload["error"] != "unauthorized" {
			t.Errorf("401 body error = %v, want unauthorized", payload["error"])
		}
	})

	t.Run("wrong token", func(t *testing.T) {
		status, _, body := postJSONRPC(t, client, ts.URL, "Bearer wrong-token", 1, "initialize", map[string]any{})
		if status != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401, body: %s", status, string(body))
		}
		if !strings.Contains(string(body), "unauthorized") {
			t.Errorf("unexpected 401 body: %s", string(body))
		}
	})

	t.Run("missing bearer scheme", func(t *testing.T) {
		status, _, body := postJSONRPC(t, client, ts.URL, token, 1, "initialize", map[string]any{})
		if status != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401, body: %s", status, string(body))
		}
	})

	t.Run("valid token allows initialize and tool calls", func(t *testing.T) {
		authHeader := "Bearer " + token
		initialize(t, client, ts.URL, authHeader, "v9.9.9")

		status, _, body := postJSONRPC(t, client, ts.URL, authHeader, 2, "tools/list", map[string]any{})
		rpc := mustRPC(t, status, body)
		if !strings.Contains(string(rpc.Result), "list_sources") {
			t.Errorf("tools/list result missing list_sources: %s", string(rpc.Result))
		}

		res := callTool(t, client, ts.URL, authHeader, 3, "list_sources", map[string]any{})
		if res.IsError {
			t.Fatalf("list_sources returned tool error with valid token: %s", res.text())
		}
		var out ListSourcesOutput
		if err := json.Unmarshal(res.StructuredContent, &out); err != nil {
			t.Fatalf("decode list_sources output: %v", err)
		}
		if len(out.Sources) != 2 {
			t.Errorf("list_sources returned %d sources, want 2", len(out.Sources))
		}
	})

	t.Run("no token configured allows public access", func(t *testing.T) {
		publicTS := httptest.NewServer(NewHTTPHandler(mock, "v9.9.9", ""))
		defer publicTS.Close()
		status, _, body := postJSONRPC(t, publicTS.Client(), publicTS.URL, "", 1, "initialize", map[string]any{
			"protocolVersion": "2025-06-18",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "test", "version": "1.0.0"},
		})
		if status != http.StatusOK {
			t.Fatalf("status = %d, want 200, body: %s", status, string(body))
		}
		mustRPC(t, status, body)
	})
}

func (r toolCallResult) text() string {
	if len(r.Content) == 0 {
		return ""
	}
	return r.Content[0].Text
}
