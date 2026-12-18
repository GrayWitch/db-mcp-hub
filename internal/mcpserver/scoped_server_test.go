package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"db-mcp-hub/internal/config"
	"db-mcp-hub/internal/dbmgr"
)

type scopedTestExecutor struct {
	mu sync.Mutex

	sources     []config.DataSourceConfig
	queryCalls  []queryCall
	searchCalls []searchCall
}

func (e *scopedTestExecutor) ListEnabledSources() []config.DataSourceConfig {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]config.DataSourceConfig, len(e.sources))
	copy(out, e.sources)
	return out
}

func (e *scopedTestExecutor) ExecuteQuery(_ context.Context, sourceID, rawSQL string, maxRowsOverride int, channel string) (*dbmgr.QueryResult, error) {
	e.mu.Lock()
	e.queryCalls = append(e.queryCalls, queryCall{
		SourceID: sourceID,
		RawSQL:   rawSQL,
		MaxRows:  maxRowsOverride,
		Channel:  channel,
	})
	e.mu.Unlock()
	return &dbmgr.QueryResult{
		SourceID:   sourceID,
		Columns:    []string{"ID"},
		Rows:       []map[string]any{{"ID": sourceID}},
		RowCount:   1,
		Truncated:  false,
		DurationMs: 1,
	}, nil
}

func (e *scopedTestExecutor) SearchObjects(_ context.Context, sourceID, pattern, tableName string, limit int, channel string) (*dbmgr.SearchResult, error) {
	e.mu.Lock()
	e.searchCalls = append(e.searchCalls, searchCall{
		SourceID:  sourceID,
		Pattern:   pattern,
		TableName: tableName,
		Limit:     limit,
		Channel:   channel,
	})
	e.mu.Unlock()
	return &dbmgr.SearchResult{
		SourceID: sourceID,
		Mode:     "list",
		Objects: []dbmgr.ObjectItem{
			{Name: "OBJ_" + sourceID, Type: "TABLE"},
		},
		DurationMs: 1,
	}, nil
}

func (e *scopedTestExecutor) lastQueryCall() (queryCall, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.queryCalls) == 0 {
		return queryCall{}, false
	}
	return e.queryCalls[len(e.queryCalls)-1], true
}

func (e *scopedTestExecutor) lastSearchCall() (searchCall, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.searchCalls) == 0 {
		return searchCall{}, false
	}
	return e.searchCalls[len(e.searchCalls)-1], true
}

func (e *scopedTestExecutor) callCounts() (int, int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.queryCalls), len(e.searchCalls)
}

type dynamicAuthenticator struct {
	mu          sync.RWMutex
	tokens      map[string]map[string]bool
	seenHeaders []string
}

func newDynamicAuthenticator() *dynamicAuthenticator {
	return &dynamicAuthenticator{
		tokens: make(map[string]map[string]bool),
	}
}

func (a *dynamicAuthenticator) setToken(token string, allowed map[string]bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	copied := make(map[string]bool, len(allowed))
	for id, ok := range allowed {
		if ok {
			copied[id] = true
		}
	}
	a.tokens[token] = copied
}

func (a *dynamicAuthenticator) revoke(token string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.tokens, token)
}

func (a *dynamicAuthenticator) authorize(header string) (func(string) bool, bool) {
	a.mu.Lock()
	a.seenHeaders = append(a.seenHeaders, header)
	parts := strings.Fields(header)
	token := ""
	if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
		token = parts[1]
	}
	set, ok := a.tokens[token]
	if !ok || token == "" {
		a.mu.Unlock()
		return nil, false
	}
	copied := make(map[string]bool, len(set))
	for id, v := range set {
		if v {
			copied[id] = true
		}
	}
	a.mu.Unlock()

	allow := func(id string) bool {
		return copied[id]
	}
	return allow, true
}

func (a *dynamicAuthenticator) sawHeader(header string) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, seen := range a.seenHeaders {
		if seen == header {
			return true
		}
	}
	return false
}

func callToolRaw(client *http.Client, endpoint, authHeader, name string, arguments any) (int, toolCallResult, []byte, error) {
	params := map[string]any{"name": name}
	if arguments != nil {
		params["arguments"] = arguments
	}
	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params":  params,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, toolCallResult{}, nil, err
	}
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, toolCallResult{}, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, toolCallResult{}, nil, err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, toolCallResult{}, nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, toolCallResult{}, respBody, nil
	}

	var rpc rpcResponse
	if err := json.Unmarshal(respBody, &rpc); err != nil {
		return resp.StatusCode, toolCallResult{}, respBody, err
	}
	if rpc.Error != nil {
		return resp.StatusCode, toolCallResult{}, respBody, fmt.Errorf("json-rpc error: %s", rpc.Error.Message)
	}
	var result toolCallResult
	if err := json.Unmarshal(rpc.Result, &result); err != nil {
		return resp.StatusCode, toolCallResult{}, respBody, err
	}
	return resp.StatusCode, result, respBody, nil
}

func decodeListSources(t *testing.T, res toolCallResult) ListSourcesOutput {
	t.Helper()
	var out ListSourcesOutput
	if err := json.Unmarshal(res.StructuredContent, &out); err != nil {
		t.Fatalf("decode list_sources output: %v, raw=%s", err, string(res.StructuredContent))
	}
	return out
}

func TestScopedHTTPListSourcesFiltersByToken(t *testing.T) {
	exec := &scopedTestExecutor{sources: newTestSources()}
	auth := newDynamicAuthenticator()
	auth.setToken("tok-ora", map[string]bool{"ora1": true})
	auth.setToken("tok-pg", map[string]bool{"pg1": true})
	auth.setToken("tok-none", map[string]bool{})

	ts := httptest.NewServer(NewScopedHTTPHandler(exec, "v1.0.0", auth.authorize))
	defer ts.Close()
	client := ts.Client()

	res := callTool(t, client, ts.URL, "Bearer tok-ora", 2, "list_sources", map[string]any{})
	if res.IsError {
		t.Fatalf("list_sources token ora failed: %s", res.text())
	}
	out := decodeListSources(t, res)
	if len(out.Sources) != 1 || out.Sources[0].ID != "ora1" {
		t.Fatalf("token ora sources = %+v, want only ora1", out.Sources)
	}

	res = callTool(t, client, ts.URL, "Bearer tok-pg", 3, "list_sources", map[string]any{})
	if res.IsError {
		t.Fatalf("list_sources token pg failed: %s", res.text())
	}
	out = decodeListSources(t, res)
	if len(out.Sources) != 1 || out.Sources[0].ID != "pg1" {
		t.Fatalf("token pg sources = %+v, want only pg1", out.Sources)
	}

	res = callTool(t, client, ts.URL, "Bearer tok-none", 4, "list_sources", map[string]any{})
	if res.IsError {
		t.Fatalf("list_sources token none failed: %s", res.text())
	}
	out = decodeListSources(t, res)
	if len(out.Sources) != 0 {
		t.Fatalf("token none sources = %+v, want empty", out.Sources)
	}

	status, _, body := postJSONRPC(t, client, ts.URL, "", 5, "tools/call", map[string]any{
		"name":      "list_sources",
		"arguments": map[string]any{},
	})
	if status != http.StatusUnauthorized {
		t.Fatalf("no authorization status = %d, want 401, body: %s", status, string(body))
	}

	status, _, body = postJSONRPC(t, client, ts.URL, "Bearer unknown", 6, "tools/call", map[string]any{
		"name":      "list_sources",
		"arguments": map[string]any{},
	})
	if status != http.StatusUnauthorized {
		t.Fatalf("unknown token status = %d, want 401, body: %s", status, string(body))
	}

	if !auth.sawHeader("Bearer tok-ora") {
		t.Error("authorize callback did not receive raw Authorization header")
	}
}

func TestScopedHTTPEmptySourceOnlyResolvesSingleVisibleSource(t *testing.T) {
	exec := &scopedTestExecutor{sources: newTestSources()}
	auth := newDynamicAuthenticator()
	auth.setToken("tok-single", map[string]bool{"ora1": true})
	auth.setToken("tok-multi", map[string]bool{"ora1": true, "pg1": true})
	auth.setToken("tok-none", map[string]bool{})

	ts := httptest.NewServer(NewScopedHTTPHandler(exec, "v1.0.0", auth.authorize))
	defer ts.Close()
	client := ts.Client()

	res := callTool(t, client, ts.URL, "Bearer tok-single", 2, "search_objects", map[string]any{
		"pattern": "any",
	})
	if res.IsError {
		t.Fatalf("single visible search with empty sourceId failed: %s", res.text())
	}
	var searchOut dbmgr.SearchResult
	if err := json.Unmarshal(res.StructuredContent, &searchOut); err != nil {
		t.Fatalf("decode search output: %v", err)
	}
	if searchOut.SourceID != "ora1" {
		t.Errorf("single visible search sourceId = %q, want ora1", searchOut.SourceID)
	}
	call, ok := exec.lastSearchCall()
	if !ok {
		t.Fatal("SearchObjects was not called")
	}
	if call.SourceID != "ora1" {
		t.Errorf("SearchObjects received sourceId %q, want ora1", call.SourceID)
	}

	res = callTool(t, client, ts.URL, "Bearer tok-single", 3, "execute_sql", map[string]any{
		"sql": "SELECT 1",
	})
	if res.IsError {
		t.Fatalf("single visible execute with empty sourceId failed: %s", res.text())
	}
	var queryOut dbmgr.QueryResult
	if err := json.Unmarshal(res.StructuredContent, &queryOut); err != nil {
		t.Fatalf("decode query output: %v", err)
	}
	if queryOut.SourceID != "ora1" {
		t.Errorf("single visible execute sourceId = %q, want ora1", queryOut.SourceID)
	}
	qcall, ok := exec.lastQueryCall()
	if !ok {
		t.Fatal("ExecuteQuery was not called")
	}
	if qcall.SourceID != "ora1" {
		t.Errorf("ExecuteQuery received sourceId %q, want ora1", qcall.SourceID)
	}

	// 空 sourceId 补全后，maxRows 校验也必须基于实际可见数据源上限。
	beforeQuery, beforeSearch := exec.callCounts()
	res = callTool(t, client, ts.URL, "Bearer tok-single", 4, "execute_sql", map[string]any{
		"sql":     "SELECT 1",
		"maxRows": 201,
	})
	if !res.IsError {
		t.Fatalf("expected maxRows error against ora1 limit, got: %s", res.text())
	}
	afterQuery, afterSearch := exec.callCounts()
	if afterQuery != beforeQuery || afterSearch != beforeSearch {
		t.Error("executor should not be called when maxRows exceeds resolved source limit")
	}

	beforeQuery, beforeSearch = exec.callCounts()
	res = callTool(t, client, ts.URL, "Bearer tok-multi", 5, "search_objects", map[string]any{
		"pattern": "any",
	})
	if !res.IsError {
		t.Fatalf("multi visible search with empty sourceId should fail, got: %s", res.text())
	}
	if !strings.Contains(res.text(), "多个") {
		t.Errorf("unexpected multi visible search error: %s", res.text())
	}
	res = callTool(t, client, ts.URL, "Bearer tok-multi", 6, "execute_sql", map[string]any{
		"sql": "SELECT 1",
	})
	if !res.IsError {
		t.Fatalf("multi visible execute with empty sourceId should fail, got: %s", res.text())
	}
	if !strings.Contains(res.text(), "多个") {
		t.Errorf("unexpected multi visible execute error: %s", res.text())
	}
	afterQuery, afterSearch = exec.callCounts()
	if afterQuery != beforeQuery || afterSearch != beforeSearch {
		t.Error("executor should not be called when empty sourceId cannot be resolved uniquely")
	}

	res = callTool(t, client, ts.URL, "Bearer tok-multi", 7, "search_objects", map[string]any{
		"sourceId": "pg1",
		"pattern":  "any",
	})
	if res.IsError {
		t.Fatalf("multi visible explicit allowed source failed: %s", res.text())
	}
	call, _ = exec.lastSearchCall()
	if call.SourceID != "pg1" {
		t.Errorf("explicit multi source call sourceId = %q, want pg1", call.SourceID)
	}

	beforeQuery, beforeSearch = exec.callCounts()
	res = callTool(t, client, ts.URL, "Bearer tok-none", 8, "search_objects", map[string]any{
		"pattern": "any",
	})
	if !res.IsError {
		t.Fatalf("no visible sources search should fail, got: %s", res.text())
	}
	res = callTool(t, client, ts.URL, "Bearer tok-none", 9, "execute_sql", map[string]any{
		"sql": "SELECT 1",
	})
	if !res.IsError {
		t.Fatalf("no visible sources execute should fail, got: %s", res.text())
	}
	afterQuery, afterSearch = exec.callCounts()
	if afterQuery != beforeQuery || afterSearch != beforeSearch {
		t.Error("executor should not be called when no sources are visible")
	}
}

func TestScopedHTTPRejectsUnauthorizedAndBlankWithoutLeak(t *testing.T) {
	exec := &scopedTestExecutor{sources: newTestSources()}
	auth := newDynamicAuthenticator()
	auth.setToken("tok-ora", map[string]bool{"ora1": true})

	ts := httptest.NewServer(NewScopedHTTPHandler(exec, "v1.0.0", auth.authorize))
	defer ts.Close()
	client := ts.Client()

	beforeQuery, beforeSearch := exec.callCounts()

	forbiddenSearch := callTool(t, client, ts.URL, "Bearer tok-ora", 2, "search_objects", map[string]any{
		"sourceId": "pg1",
		"pattern":  "any",
	})
	missingSearch := callTool(t, client, ts.URL, "Bearer tok-ora", 3, "search_objects", map[string]any{
		"sourceId": "does-not-exist",
		"pattern":  "any",
	})
	if !forbiddenSearch.IsError || !missingSearch.IsError {
		t.Fatalf("unauthorized or missing source should both error: forbidden=%q missing=%q", forbiddenSearch.text(), missingSearch.text())
	}
	if forbiddenSearch.text() != missingSearch.text() {
		t.Errorf("source existence leak: forbidden=%q missing=%q", forbiddenSearch.text(), missingSearch.text())
	}
	if !strings.Contains(forbiddenSearch.text(), "不存在或无权访问") {
		t.Errorf("unexpected forbidden source error: %s", forbiddenSearch.text())
	}

	forbiddenExec := callTool(t, client, ts.URL, "Bearer tok-ora", 4, "execute_sql", map[string]any{
		"sourceId": "pg1",
		"sql":      "SELECT 1",
	})
	missingExec := callTool(t, client, ts.URL, "Bearer tok-ora", 5, "execute_sql", map[string]any{
		"sourceId": "does-not-exist",
		"sql":      "SELECT 1",
	})
	if !forbiddenExec.IsError || !missingExec.IsError {
		t.Fatalf("unauthorized or missing execute source should both error: forbidden=%q missing=%q", forbiddenExec.text(), missingExec.text())
	}
	if forbiddenExec.text() != missingExec.text() {
		t.Errorf("execute source existence leak: forbidden=%q missing=%q", forbiddenExec.text(), missingExec.text())
	}

	blankSearch := callTool(t, client, ts.URL, "Bearer tok-ora", 6, "search_objects", map[string]any{
		"sourceId": "   ",
		"pattern":  "any",
	})
	if !blankSearch.IsError {
		t.Fatalf("blank sourceId search should fail, got: %s", blankSearch.text())
	}
	blankExec := callTool(t, client, ts.URL, "Bearer tok-ora", 7, "execute_sql", map[string]any{
		"sourceId": "\t\n",
		"sql":      "SELECT 1",
	})
	if !blankExec.IsError {
		t.Fatalf("blank sourceId execute should fail, got: %s", blankExec.text())
	}
	paddedSearch := callTool(t, client, ts.URL, "Bearer tok-ora", 8, "search_objects", map[string]any{
		"sourceId": " ora1 ",
		"pattern":  "any",
	})
	if !paddedSearch.IsError {
		t.Fatalf("padded sourceId search should fail, got: %s", paddedSearch.text())
	}

	afterQuery, afterSearch := exec.callCounts()
	if afterQuery != beforeQuery || afterSearch != beforeSearch {
		t.Errorf("executor must not be called for forbidden/blank source; query %d->%d search %d->%d", beforeQuery, afterQuery, beforeSearch, afterSearch)
	}
}

func verifyScopedTokenFlow(client *http.Client, endpoint, authHeader, expected string) error {
	status, res, body, err := callToolRaw(client, endpoint, authHeader, "list_sources", map[string]any{})
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("list_sources status=%d body=%s", status, string(body))
	}
	if res.IsError {
		return fmt.Errorf("list_sources tool error: %s", res.text())
	}
	var listOut ListSourcesOutput
	if err := json.Unmarshal(res.StructuredContent, &listOut); err != nil {
		return fmt.Errorf("decode list sources: %w", err)
	}
	if len(listOut.Sources) != 1 || listOut.Sources[0].ID != expected {
		return fmt.Errorf("list sources = %+v, want only %s", listOut.Sources, expected)
	}

	status, res, body, err = callToolRaw(client, endpoint, authHeader, "search_objects", map[string]any{
		"pattern": "any",
	})
	if err != nil {
		return err
	}
	if status != http.StatusOK || res.IsError {
		return fmt.Errorf("search status=%d body=%s text=%s", status, string(body), res.text())
	}
	var searchOut dbmgr.SearchResult
	if err := json.Unmarshal(res.StructuredContent, &searchOut); err != nil {
		return fmt.Errorf("decode search result: %w", err)
	}
	if searchOut.SourceID != expected {
		return fmt.Errorf("search result sourceId=%q, want %q", searchOut.SourceID, expected)
	}

	status, res, body, err = callToolRaw(client, endpoint, authHeader, "execute_sql", map[string]any{
		"sql": "SELECT 1",
	})
	if err != nil {
		return err
	}
	if status != http.StatusOK || res.IsError {
		return fmt.Errorf("execute status=%d body=%s text=%s", status, string(body), res.text())
	}
	var queryOut dbmgr.QueryResult
	if err := json.Unmarshal(res.StructuredContent, &queryOut); err != nil {
		return fmt.Errorf("decode query result: %w", err)
	}
	if queryOut.SourceID != expected {
		return fmt.Errorf("query result sourceId=%q, want %q", queryOut.SourceID, expected)
	}
	return nil
}

func TestScopedHTTPConcurrentIsolation(t *testing.T) {
	exec := &scopedTestExecutor{sources: newTestSources()}
	auth := newDynamicAuthenticator()
	auth.setToken("tok-a", map[string]bool{"ora1": true})
	auth.setToken("tok-b", map[string]bool{"pg1": true})

	ts := httptest.NewServer(NewScopedHTTPHandler(exec, "v1.0.0", auth.authorize))
	defer ts.Close()
	client := ts.Client()

	var wg sync.WaitGroup
	errCh := make(chan error, 80)
	const rounds = 20
	for i := 0; i < rounds; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if err := verifyScopedTokenFlow(client, ts.URL, "Bearer tok-a", "ora1"); err != nil {
				errCh <- fmt.Errorf("token a: %w", err)
			}
		}()
		go func() {
			defer wg.Done()
			if err := verifyScopedTokenFlow(client, ts.URL, "Bearer tok-b", "pg1"); err != nil {
				errCh <- fmt.Errorf("token b: %w", err)
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}

	exec.mu.Lock()
	defer exec.mu.Unlock()
	if len(exec.searchCalls) != rounds*2 {
		t.Errorf("search call count = %d, want %d", len(exec.searchCalls), rounds*2)
	}
	if len(exec.queryCalls) != rounds*2 {
		t.Errorf("query call count = %d, want %d", len(exec.queryCalls), rounds*2)
	}
	for _, call := range exec.searchCalls {
		if call.SourceID != "ora1" && call.SourceID != "pg1" {
			t.Errorf("search call escaped scope: %+v", call)
		}
		if call.Channel != mcpChannel {
			t.Errorf("search call channel = %q, want %q", call.Channel, mcpChannel)
		}
	}
	for _, call := range exec.queryCalls {
		if call.SourceID != "ora1" && call.SourceID != "pg1" {
			t.Errorf("query call escaped scope: %+v", call)
		}
		if call.Channel != mcpChannel {
			t.Errorf("query call channel = %q, want %q", call.Channel, mcpChannel)
		}
	}
}

func TestScopedHTTPAuthPerRequestRevocationAndScopeUpdate(t *testing.T) {
	exec := &scopedTestExecutor{sources: newTestSources()}
	auth := newDynamicAuthenticator()
	auth.setToken("tok", map[string]bool{"ora1": true, "pg1": true})

	ts := httptest.NewServer(NewScopedHTTPHandler(exec, "v1.0.0", auth.authorize))
	defer ts.Close()
	client := ts.Client()

	res := callTool(t, client, ts.URL, "Bearer tok", 2, "list_sources", map[string]any{})
	if res.IsError {
		t.Fatalf("initial list failed: %s", res.text())
	}
	if out := decodeListSources(t, res); len(out.Sources) != 2 {
		t.Fatalf("initial sources = %+v, want 2", out.Sources)
	}

	// 缩小范围后，下一个请求立即生效。
	auth.setToken("tok", map[string]bool{"pg1": true})
	res = callTool(t, client, ts.URL, "Bearer tok", 3, "list_sources", map[string]any{})
	if res.IsError {
		t.Fatalf("updated scope list failed: %s", res.text())
	}
	out := decodeListSources(t, res)
	if len(out.Sources) != 1 || out.Sources[0].ID != "pg1" {
		t.Fatalf("updated sources = %+v, want only pg1", out.Sources)
	}

	// 撤销令牌后，下一个请求立即认证失败。
	auth.revoke("tok")
	status, _, body := postJSONRPC(t, client, ts.URL, "Bearer tok", 4, "tools/call", map[string]any{
		"name":      "list_sources",
		"arguments": map[string]any{},
	})
	if status != http.StatusUnauthorized {
		t.Fatalf("revoked token status = %d, want 401, body: %s", status, string(body))
	}
	if !strings.Contains(string(body), "unauthorized") {
		t.Errorf("unexpected revoked token body: %s", string(body))
	}

	// 重新授予空权限仍视为已认证，但看不到任何数据源。
	auth.setToken("tok", map[string]bool{})
	res = callTool(t, client, ts.URL, "Bearer tok", 5, "list_sources", map[string]any{})
	if res.IsError {
		t.Fatalf("empty scope authenticated list failed: %s", res.text())
	}
	if out := decodeListSources(t, res); len(out.Sources) != 0 {
		t.Fatalf("empty scope sources = %+v, want empty", out.Sources)
	}
}

func TestScopedHTTPCompactKeepsStructuredFields(t *testing.T) {
	exec := &scopedTestExecutor{sources: newTestSources()}
	auth := newDynamicAuthenticator()
	auth.setToken("tok-ora", map[string]bool{"ora1": true})

	ts := httptest.NewServer(NewScopedHTTPHandler(exec, "v1.0.0", auth.authorize))
	defer ts.Close()
	client := ts.Client()

	res := callTool(t, client, ts.URL, "Bearer tok-ora", 2, "execute_sql", map[string]any{
		"sql":     "SELECT 1",
		"compact": true,
	})
	if res.IsError {
		t.Fatalf("compact execute_sql failed: %s", res.text())
	}
	if len(res.Content) == 0 || !strings.Contains(res.text(), "rows=1") {
		t.Errorf("compact result missing summary content: %+v", res.Content)
	}
	var out dbmgr.QueryResult
	if err := json.Unmarshal(res.StructuredContent, &out); err != nil {
		t.Fatalf("compact result structuredContent invalid: %v, raw=%s", err, string(res.StructuredContent))
	}
	if out.SourceID != "ora1" || out.RowCount != 1 || len(out.Columns) == 0 || len(out.Rows) == 0 {
		t.Errorf("compact result lost structured fields: %+v raw=%s", out, string(res.StructuredContent))
	}

	// 默认不启用 compact，保持原返回兼容。
	res = callTool(t, client, ts.URL, "Bearer tok-ora", 3, "search_objects", map[string]any{
		"pattern": "any",
	})
	if res.IsError {
		t.Fatalf("default search_objects failed: %s", res.text())
	}
	if len(res.Content) == 0 {
		t.Errorf("default mode should include SDK generated JSON content: %+v", res.Content)
	} else if !json.Valid([]byte(res.text())) {
		t.Errorf("default mode content should be valid JSON, got: %q", res.text())
	} else {
		var textOut dbmgr.SearchResult
		if err := json.Unmarshal([]byte(res.text()), &textOut); err != nil {
			t.Errorf("default mode content JSON invalid: %v, raw=%q", err, res.text())
		} else if textOut.SourceID != "ora1" {
			t.Errorf("default mode content sourceId = %q, want ora1", textOut.SourceID)
		}
	}
	var searchOut dbmgr.SearchResult
	if err := json.Unmarshal(res.StructuredContent, &searchOut); err != nil {
		t.Fatalf("default structuredContent invalid: %v", err)
	}
	if searchOut.SourceID != "ora1" {
		t.Errorf("default search sourceId = %q, want ora1", searchOut.SourceID)
	}
}
