package dbmgr

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"db-mcp-hub/internal/audit"
	"db-mcp-hub/internal/config"
)

type testEnv struct {
	mgr     *Manager
	store   *config.Store
	auditor *audit.Logger
	ds      config.DataSourceConfig
	dbPath  string
}

func newSQLiteEnv(t *testing.T) *testEnv {
	t.Helper()

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test.db")
	seedSQLiteDB(t, dbPath)

	store, err := config.NewStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("config.NewStore: %v", err)
	}
	ds := config.DataSourceConfig{
		ID:          "local_sqlite",
		Name:        "Local SQLite",
		Type:        config.DBSQLite,
		Database:    dbPath,
		Enabled:     true,
		ReadOnly:    false,
		MaxRows:     200,
		TimeoutSec:  5,
		Description: "test sqlite",
	}
	saved, err := store.UpsertSource(ds, false)
	if err != nil {
		t.Fatalf("UpsertSource: %v", err)
	}
	auditor := audit.NewLogger(500)
	mgr := NewManager(store, auditor)
	t.Cleanup(func() { _ = mgr.Close() })

	return &testEnv{
		mgr:     mgr,
		store:   store,
		auditor: auditor,
		ds:      saved,
		dbPath:  dbPath,
	}
}

func seedSQLiteDB(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open sqlite seed db: %v", err)
	}
	defer db.Close()

	stmts := []string{
		`CREATE TABLE users (
			id INTEGER PRIMARY KEY,
			name TEXT NOT NULL,
			email TEXT DEFAULT 'none' UNIQUE,
			score REAL,
			avatar BLOB,
			note TEXT,
			created_at DATETIME
		)`,
		`CREATE INDEX idx_users_name ON users(name)`,
		`CREATE TABLE orders (
			id INTEGER PRIMARY KEY,
			user_id INTEGER NOT NULL,
			amount REAL
		)`,
		`CREATE INDEX idx_orders_user ON orders(user_id)`,
		`CREATE VIEW user_orders AS
		 SELECT u.id AS user_id, u.name, o.id AS order_id, o.amount
		 FROM users u JOIN orders o ON o.user_id = u.id`,
		`INSERT INTO users (id, name, email, score, avatar, note, created_at) VALUES
			(1, 'Alice', 'alice@example.com', 95.5, X'010241', NULL, '2024-01-02 03:04:05'),
			(2, 'Bob; DELETE', 'bob@example.com', NULL, NULL, 'note', '2024-02-03 04:05:06'),
			(3, 'Charlie', 'charlie@example.com', 88.0, X'62696E', 'text', '2024-03-04 05:06:07'),
			(4, 'Diana', 'diana@example.com', 70.0, NULL, NULL, '2024-04-05 06:07:08'),
			(5, 'Eve', 'eve@example.com', 60.0, NULL, NULL, '2024-05-06 07:08:09')`,
		`INSERT INTO orders (id, user_id, amount) VALUES
			(1, 1, 10.5),
			(2, 1, 20.0),
			(3, 3, 5.25)`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("seed exec %q: %v", stmt, err)
		}
	}
}

func seedSecondSQLiteDB(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open second sqlite seed db: %v", err)
	}
	defer db.Close()
	stmts := []string{
		`CREATE TABLE items (id INTEGER PRIMARY KEY, title TEXT NOT NULL)`,
		`INSERT INTO items (id, title) VALUES (1, 'new-db-item')`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("seed second exec %q: %v", stmt, err)
		}
	}
}

func asInt64(t *testing.T, v any) int64 {
	t.Helper()
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case int32:
		return int64(x)
	case float64:
		return int64(x)
	case json.Number:
		n, err := x.Int64()
		if err != nil {
			t.Fatalf("json.Number.Int64: %v", err)
		}
		return n
	default:
		t.Fatalf("unexpected integer type %T (%v)", v, v)
		return 0
	}
}

func latestAudit(t *testing.T, auditor *audit.Logger) audit.Entry {
	t.Helper()
	entries := auditor.List(1)
	if len(entries) != 1 {
		t.Fatalf("expected 1 audit entry, got %d", len(entries))
	}
	return entries[0]
}

func TestManagerListEnabledSources(t *testing.T) {
	env := newSQLiteEnv(t)

	// 添加一个禁用数据源和一个带密码的启用数据源，验证过滤与脱敏。
	disabled := env.ds
	disabled.ID = "disabled_sqlite"
	disabled.Name = "Disabled"
	disabled.Enabled = false
	if _, err := env.store.UpsertSource(disabled, false); err != nil {
		t.Fatalf("upsert disabled: %v", err)
	}
	withPass := env.ds
	withPass.ID = "with_pass"
	withPass.Name = "With Password"
	withPass.Password = "secret-value"
	if _, err := env.store.UpsertSource(withPass, false); err != nil {
		t.Fatalf("upsert with_pass: %v", err)
	}

	list := env.mgr.ListEnabledSources()
	if len(list) != 2 {
		t.Fatalf("ListEnabledSources len = %d, want 2", len(list))
	}
	for _, ds := range list {
		if !ds.Enabled {
			t.Fatalf("disabled source returned: %+v", ds)
		}
		if ds.ID == "with_pass" {
			if ds.Password != "" {
				t.Fatalf("password should be masked, got %q", ds.Password)
			}
			if !ds.HasPassword {
				t.Fatalf("HasPassword should be true for masked source")
			}
		}
		if ds.ID == "disabled_sqlite" {
			t.Fatalf("disabled source should not be listed")
		}
	}
}

func TestTestConnectionSQLite(t *testing.T) {
	env := newSQLiteEnv(t)

	res := env.mgr.TestConnection(context.Background(), env.ds)
	if !res.Success {
		t.Fatalf("TestConnection failed: %+v", res)
	}
	if res.Error != "" {
		t.Fatalf("unexpected error: %s", res.Error)
	}
	if !strings.Contains(res.ServerInfo, "SQLite") {
		t.Fatalf("ServerInfo = %q, want contains SQLite", res.ServerInfo)
	}
	if res.Schema != "main" {
		t.Fatalf("Schema = %q, want main", res.Schema)
	}
	if res.TableCount != 2 {
		t.Fatalf("TableCount = %d, want 2 (users, orders; views excluded)", res.TableCount)
	}
	if res.LatencyMs < 0 {
		t.Fatalf("LatencyMs = %d, want >= 0", res.LatencyMs)
	}
}

func TestTestConnectionUnsupportedType(t *testing.T) {
	env := newSQLiteEnv(t)

	ds := env.ds
	ds.Type = config.DBType("mongodb")
	res := env.mgr.TestConnection(context.Background(), ds)
	if res.Success {
		t.Fatalf("expected failure for unsupported type")
	}
	if res.Error == "" || !strings.Contains(res.Error, "不支持") {
		t.Fatalf("Error = %q, want contains 不支持", res.Error)
	}
}

func TestExecuteQuerySuccess(t *testing.T) {
	env := newSQLiteEnv(t)

	res, err := env.mgr.ExecuteQuery(context.Background(), env.ds.ID,
		"SELECT id, name, email, score, avatar, note, created_at FROM users ORDER BY id", 0, "mcp")
	if err != nil {
		t.Fatalf("ExecuteQuery: %v", err)
	}
	if res.SourceID != env.ds.ID {
		t.Fatalf("SourceID = %q, want %q", res.SourceID, env.ds.ID)
	}
	wantCols := []string{"id", "name", "email", "score", "avatar", "note", "created_at"}
	if len(res.Columns) != len(wantCols) {
		t.Fatalf("Columns = %v, want %v", res.Columns, wantCols)
	}
	for i, c := range wantCols {
		if res.Columns[i] != c {
			t.Fatalf("Columns[%d] = %q, want %q", i, res.Columns[i], c)
		}
	}
	if res.RowCount != 5 || len(res.Rows) != 5 {
		t.Fatalf("RowCount = %d len(Rows)=%d, want 5", res.RowCount, len(res.Rows))
	}
	if res.Truncated {
		t.Fatalf("Truncated should be false")
	}
	if res.DurationMs < 0 {
		t.Fatalf("DurationMs = %d", res.DurationMs)
	}

	row0 := res.Rows[0]
	if got := asInt64(t, row0["id"]); got != 1 {
		t.Fatalf("row0 id = %d, want 1", got)
	}
	if row0["name"] != "Alice" {
		t.Fatalf("row0 name = %v", row0["name"])
	}
	if score, ok := row0["score"].(float64); !ok || score != 95.5 {
		t.Fatalf("row0 score = %#v, want 95.5", row0["score"])
	}
	if avatar, ok := row0["avatar"].(string); !ok || avatar != "\x01\x02A" {
		t.Fatalf("row0 avatar = %#v, want string bytes", row0["avatar"])
	}
	if row0["note"] != nil {
		t.Fatalf("row0 note = %#v, want nil", row0["note"])
	}
	if ts, ok := row0["created_at"].(string); !ok || ts == "" {
		t.Fatalf("row0 created_at = %#v, want non-empty string", row0["created_at"])
	}

	row1 := res.Rows[1]
	if row1["name"] != "Bob; DELETE" {
		t.Fatalf("row1 name = %#v", row1["name"])
	}
	if row1["score"] != nil || row1["avatar"] != nil {
		t.Fatalf("row1 null fields not nil: score=%#v avatar=%#v", row1["score"], row1["avatar"])
	}

	// 所有值都必须可安全 json.Marshal。
	if _, err := json.Marshal(res); err != nil {
		t.Fatalf("json.Marshal(QueryResult): %v", err)
	}
	if _, err := json.Marshal(res.Rows); err != nil {
		t.Fatalf("json.Marshal(Rows): %v", err)
	}

	entry := latestAudit(t, env.auditor)
	if entry.Tool != "execute_sql" || entry.Status != "ok" {
		t.Fatalf("audit entry = %+v", entry)
	}
	if entry.Channel != "mcp" || entry.SourceID != env.ds.ID || entry.RowCount != 5 {
		t.Fatalf("audit entry fields = %+v", entry)
	}
	if entry.SQL == "" || entry.DurationMs < 0 {
		t.Fatalf("audit entry SQL/duration = %+v", entry)
	}
}

func TestExecuteQueryComplexSQL(t *testing.T) {
	env := newSQLiteEnv(t)

	sqlText := `WITH totals AS (
		SELECT u.id, u.name, COALESCE(SUM(o.amount), 0) AS total
		FROM users u
		LEFT JOIN orders o ON o.user_id = u.id
		GROUP BY u.id, u.name
	)
	SELECT id, name, total FROM totals
	UNION ALL
	SELECT 0 AS id, 'TOTAL' AS name, (SELECT COALESCE(SUM(amount), 0) FROM orders) AS total
	ORDER BY id`

	res, err := env.mgr.ExecuteQuery(context.Background(), env.ds.ID, sqlText, 0, "ui")
	if err != nil {
		t.Fatalf("ExecuteQuery complex: %v", err)
	}
	if res.RowCount != 6 {
		t.Fatalf("RowCount = %d, want 6", res.RowCount)
	}
	last := res.Rows[0]
	if last["name"] != "TOTAL" {
		t.Fatalf("first row name = %v, want TOTAL", last["name"])
	}
	if total, ok := last["total"].(float64); !ok || total != 35.75 {
		t.Fatalf("first row total = %#v, want 35.75", last["total"])
	}
}

func TestExecuteQueryAutoSelectSourceAndErrors(t *testing.T) {
	env := newSQLiteEnv(t)

	// 仅一个启用数据源时，sourceID 为空可自动选用。
	res, err := env.mgr.ExecuteQuery(context.Background(), "", "SELECT 1 AS n", 0, "mcp")
	if err != nil {
		t.Fatalf("auto select single source: %v", err)
	}
	if res.SourceID != env.ds.ID || res.RowCount != 1 {
		t.Fatalf("unexpected result: %+v", res)
	}

	// 不存在的 sourceID。
	if _, err := env.mgr.ExecuteQuery(context.Background(), "no_such_source", "SELECT 1", 0, "mcp"); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("expected not-exist error, got %v", err)
	}

	// 禁用数据源。
	disabled := env.ds
	disabled.ID = "disabled_sqlite"
	disabled.Enabled = false
	if _, err := env.store.UpsertSource(disabled, false); err != nil {
		t.Fatalf("upsert disabled: %v", err)
	}
	if _, err := env.mgr.ExecuteQuery(context.Background(), disabled.ID, "SELECT 1", 0, "mcp"); err == nil || !strings.Contains(err.Error(), "未启用") {
		t.Fatalf("expected disabled error, got %v", err)
	}

	// 多个启用数据源时，sourceID 为空必须报错并提示明确指定 sourceId。
	second := env.ds
	second.ID = "second_sqlite"
	second.Name = "Second SQLite"
	if _, err := env.store.UpsertSource(second, false); err != nil {
		t.Fatalf("upsert second: %v", err)
	}
	if _, err := env.mgr.ExecuteQuery(context.Background(), "", "SELECT 1", 0, "mcp"); err == nil || !strings.Contains(err.Error(), "sourceId") {
		t.Fatalf("expected sourceId error, got %v", err)
	}
}

func TestExecuteQueryReadOnlyGuard(t *testing.T) {
	env := newSQLiteEnv(t)

	ro := env.ds
	ro.ReadOnly = true
	if _, err := env.store.UpsertSource(ro, false); err != nil {
		t.Fatalf("enable readOnly: %v", err)
	}

	// 写操作应被拦截，并记录 blocked 审计日志。
	blockedSQL := "DELETE FROM users WHERE id = 1"
	res, err := env.mgr.ExecuteQuery(context.Background(), env.ds.ID, blockedSQL, 0, "mcp")
	if err == nil {
		t.Fatalf("expected read-only block error, got result %+v", res)
	}
	if res != nil {
		t.Fatalf("expected nil result on block, got %+v", res)
	}
	if !strings.Contains(err.Error(), "只读") {
		t.Fatalf("error = %q, want contains 只读", err.Error())
	}
	entry := latestAudit(t, env.auditor)
	if entry.Status != "blocked" {
		t.Fatalf("audit status = %q, want blocked", entry.Status)
	}
	if entry.Tool != "execute_sql" || entry.RowCount != 0 || entry.Error == "" {
		t.Fatalf("blocked audit entry = %+v", entry)
	}
	if !strings.Contains(entry.SQL, "DELETE FROM users") {
		t.Fatalf("audit SQL = %q, want blocked SQL recorded", entry.SQL)
	}

	// 其他危险形式也应拦截。
	for _, sqlText := range []string{
		"UPDATE users SET name = 'x' WHERE id = 1",
		"SELECT * FROM users FOR UPDATE",
		"SELECT 1; DELETE FROM users",
		"PRAGMA journal_mode = WAL",
		"INSERT INTO users (name) VALUES ('x')",
	} {
		if _, err := env.mgr.ExecuteQuery(context.Background(), env.ds.ID, sqlText, 0, "mcp"); err == nil {
			t.Fatalf("expected block for %q", sqlText)
		}
	}

	// 只读数据源仍应允许正常查询，包括字符串/注释中出现写关键字。
	res, err = env.mgr.ExecuteQuery(context.Background(), env.ds.ID,
		"/* comment DELETE */ SELECT COUNT(*) AS c FROM users WHERE name <> 'DELETE FROM users' -- tail", 0, "ui")
	if err != nil {
		t.Fatalf("read-only select failed: %v", err)
	}
	if res.RowCount != 1 || asInt64(t, res.Rows[0]["c"]) != 5 {
		t.Fatalf("read-only count result = %+v", res.Rows)
	}
	entry = latestAudit(t, env.auditor)
	if entry.Status != "ok" || entry.Channel != "ui" {
		t.Fatalf("read-only ok audit entry = %+v", entry)
	}

	// 数据未被修改。
	res, err = env.mgr.ExecuteQuery(context.Background(), env.ds.ID, "SELECT COUNT(*) AS c FROM users", 0, "mcp")
	if err != nil {
		t.Fatalf("count after blocked: %v", err)
	}
	if asInt64(t, res.Rows[0]["c"]) != 5 {
		t.Fatalf("users count changed after blocked write")
	}
}

func TestExecuteQueryMaxRows(t *testing.T) {
	env := newSQLiteEnv(t)
	ctx := context.Background()

	// maxRowsOverride=2 应截断为 2 行且 Truncated=true。
	res, err := env.mgr.ExecuteQuery(ctx, env.ds.ID, "SELECT id FROM users ORDER BY id", 2, "mcp")
	if err != nil {
		t.Fatalf("override 2: %v", err)
	}
	if res.RowCount != 2 || len(res.Rows) != 2 {
		t.Fatalf("RowCount = %d, want 2", res.RowCount)
	}
	if !res.Truncated {
		t.Fatalf("Truncated = false, want true")
	}
	if asInt64(t, res.Rows[0]["id"]) != 1 || asInt64(t, res.Rows[1]["id"]) != 2 {
		t.Fatalf("unexpected ids: %+v", res.Rows)
	}

	// maxRowsOverride=5 恰好等于总行数，不应标记截断。
	res, err = env.mgr.ExecuteQuery(ctx, env.ds.ID, "SELECT id FROM users ORDER BY id", 5, "mcp")
	if err != nil {
		t.Fatalf("override 5: %v", err)
	}
	if res.RowCount != 5 || res.Truncated {
		t.Fatalf("RowCount=%d Truncated=%v, want 5/false", res.RowCount, res.Truncated)
	}

	// maxRowsOverride=10 大于总行数，不应截断。
	res, err = env.mgr.ExecuteQuery(ctx, env.ds.ID, "SELECT id FROM users ORDER BY id", 10, "mcp")
	if err != nil {
		t.Fatalf("override 10: %v", err)
	}
	if res.RowCount != 5 || res.Truncated {
		t.Fatalf("RowCount=%d Truncated=%v, want 5/false", res.RowCount, res.Truncated)
	}

	// 未提供 override 时使用数据源 MaxRows。
	small := env.ds
	small.MaxRows = 3
	if _, err := env.store.UpsertSource(small, false); err != nil {
		t.Fatalf("set MaxRows=3: %v", err)
	}
	res, err = env.mgr.ExecuteQuery(ctx, env.ds.ID, "SELECT id FROM users ORDER BY id", 0, "mcp")
	if err != nil {
		t.Fatalf("ds maxRows 3: %v", err)
	}
	if res.RowCount != 3 || !res.Truncated {
		t.Fatalf("RowCount=%d Truncated=%v, want 3/true", res.RowCount, res.Truncated)
	}

	// override 大于数据源 MaxRows 时仍受数据源硬上限约束。
	res, err = env.mgr.ExecuteQuery(ctx, env.ds.ID, "SELECT id FROM users ORDER BY id", 4, "mcp")
	if err != nil {
		t.Fatalf("override 4 with ds max 3: %v", err)
	}
	if res.RowCount != 3 || !res.Truncated {
		t.Fatalf("RowCount=%d Truncated=%v, want 3/true", res.RowCount, res.Truncated)
	}
	if !strings.Contains(res.TruncationReason, "行数") {
		t.Fatalf("TruncationReason = %q, want contains 行数", res.TruncationReason)
	}
}

func TestExecuteQueryErrorsAndCanceledContext(t *testing.T) {
	env := newSQLiteEnv(t)
	ctx := context.Background()

	// 不存在的表：返回错误并记录 error 审计日志。
	if _, err := env.mgr.ExecuteQuery(ctx, env.ds.ID, "SELECT * FROM no_such_table", 0, "mcp"); err == nil {
		t.Fatalf("expected error for missing table")
	}
	entry := latestAudit(t, env.auditor)
	if entry.Status != "error" || entry.Error == "" || entry.Tool != "execute_sql" {
		t.Fatalf("error audit entry = %+v", entry)
	}

	// 空 SQL。
	if _, err := env.mgr.ExecuteQuery(ctx, env.ds.ID, "   ", 0, "mcp"); err == nil {
		t.Fatalf("expected error for empty SQL")
	}

	// 已取消的 context。
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := env.mgr.ExecuteQuery(canceled, env.ds.ID, "SELECT 1", 0, "mcp"); err == nil {
		t.Fatalf("expected error for canceled context")
	}
}

func TestSearchObjectsList(t *testing.T) {
	env := newSQLiteEnv(t)
	ctx := context.Background()

	res, err := env.mgr.SearchObjects(ctx, env.ds.ID, "", "", 100, "ui")
	if err != nil {
		t.Fatalf("SearchObjects list: %v", err)
	}
	if res.Mode != "list" {
		t.Fatalf("Mode = %q, want list", res.Mode)
	}
	if res.SourceID != env.ds.ID || res.Detail != nil {
		t.Fatalf("unexpected result: %+v", res)
	}
	if len(res.Objects) != 3 {
		t.Fatalf("Objects len = %d, want 3 (users, orders, user_orders): %+v", len(res.Objects), res.Objects)
	}
	byName := make(map[string]ObjectItem, len(res.Objects))
	for _, obj := range res.Objects {
		byName[obj.Name] = obj
	}
	if obj, ok := byName["users"]; !ok || obj.Type != "TABLE" {
		t.Fatalf("users object = %+v", byName["users"])
	}
	if obj, ok := byName["orders"]; !ok || obj.Type != "TABLE" {
		t.Fatalf("orders object = %+v", byName["orders"])
	}
	if obj, ok := byName["user_orders"]; !ok || obj.Type != "VIEW" {
		t.Fatalf("user_orders object = %+v", byName["user_orders"])
	}

	// 大小写不敏感的模糊匹配。
	res, err = env.mgr.SearchObjects(ctx, env.ds.ID, "USER", "", 100, "mcp")
	if err != nil {
		t.Fatalf("SearchObjects pattern USER: %v", err)
	}
	if len(res.Objects) != 2 {
		t.Fatalf("pattern USER objects = %+v, want users and user_orders", res.Objects)
	}

	res, err = env.mgr.SearchObjects(ctx, env.ds.ID, "order", "", 100, "mcp")
	if err != nil {
		t.Fatalf("SearchObjects pattern order: %v", err)
	}
	if len(res.Objects) != 2 {
		t.Fatalf("pattern order objects = %+v, want orders and user_orders", res.Objects)
	}

	res, err = env.mgr.SearchObjects(ctx, env.ds.ID, "USERS", "", 100, "mcp")
	if err != nil {
		t.Fatalf("SearchObjects pattern USERS: %v", err)
	}
	if len(res.Objects) != 1 || res.Objects[0].Name != "users" {
		t.Fatalf("pattern USERS objects = %+v", res.Objects)
	}

	// 通配符模式直接使用。
	res, err = env.mgr.SearchObjects(ctx, env.ds.ID, "user%", "", 100, "mcp")
	if err != nil {
		t.Fatalf("SearchObjects pattern user%%: %v", err)
	}
	if len(res.Objects) != 2 {
		t.Fatalf("pattern user%% objects = %+v, want 2", res.Objects)
	}

	// limit 限制。
	res, err = env.mgr.SearchObjects(ctx, env.ds.ID, "", "", 1, "mcp")
	if err != nil {
		t.Fatalf("SearchObjects limit 1: %v", err)
	}
	if len(res.Objects) != 1 {
		t.Fatalf("limit 1 objects len = %d, want 1", len(res.Objects))
	}

	// 默认 limit（0 -> 100）仍返回全部 3 个对象。
	res, err = env.mgr.SearchObjects(ctx, env.ds.ID, "", "", 0, "mcp")
	if err != nil {
		t.Fatalf("SearchObjects default limit: %v", err)
	}
	if len(res.Objects) != 3 {
		t.Fatalf("default limit objects len = %d, want 3", len(res.Objects))
	}

	entry := latestAudit(t, env.auditor)
	if entry.Tool != "search_objects" || entry.Status != "ok" || entry.RowCount != 3 {
		t.Fatalf("list audit entry = %+v", entry)
	}
}

func TestSearchObjectsDescribe(t *testing.T) {
	env := newSQLiteEnv(t)
	ctx := context.Background()

	res, err := env.mgr.SearchObjects(ctx, env.ds.ID, "", "users", 0, "mcp")
	if err != nil {
		t.Fatalf("SearchObjects describe users: %v", err)
	}
	if res.Mode != "describe" {
		t.Fatalf("Mode = %q, want describe", res.Mode)
	}
	if res.Detail == nil {
		t.Fatalf("Detail is nil")
	}
	detail := res.Detail
	if detail.Schema != "main" || detail.Name != "users" || detail.Type != "TABLE" {
		t.Fatalf("detail header = %+v", detail)
	}
	if len(detail.Columns) != 7 {
		t.Fatalf("columns len = %d, want 7: %+v", len(detail.Columns), detail.Columns)
	}
	colByName := make(map[string]ColumnInfo, len(detail.Columns))
	for _, c := range detail.Columns {
		colByName[c.Name] = c
	}
	idCol, ok := colByName["id"]
	if !ok {
		t.Fatalf("missing id column")
	}
	if !idCol.IsPrimaryKey || idCol.Nullable {
		t.Fatalf("id column = %+v, want PK and not nullable", idCol)
	}
	nameCol := colByName["name"]
	if nameCol.Nullable || nameCol.DataType != "TEXT" || nameCol.IsPrimaryKey {
		t.Fatalf("name column = %+v", nameCol)
	}
	emailCol := colByName["email"]
	if !emailCol.Nullable {
		t.Fatalf("email column should be nullable: %+v", emailCol)
	}
	if !strings.Contains(emailCol.DefaultValue, "none") {
		t.Fatalf("email default = %q, want contains none", emailCol.DefaultValue)
	}
	scoreCol := colByName["score"]
	if scoreCol.DataType != "REAL" || !scoreCol.Nullable {
		t.Fatalf("score column = %+v", scoreCol)
	}

	if len(detail.PrimaryKey) != 1 || detail.PrimaryKey[0] != "id" {
		t.Fatalf("PrimaryKey = %v, want [id]", detail.PrimaryKey)
	}

	foundUniqueEmail := false
	foundNameIndex := false
	for _, idx := range detail.Indexes {
		if idx.Unique && len(idx.Columns) == 1 && idx.Columns[0] == "email" {
			foundUniqueEmail = true
		}
		if idx.Name == "idx_users_name" && !idx.Unique && len(idx.Columns) == 1 && idx.Columns[0] == "name" {
			foundNameIndex = true
		}
	}
	if !foundUniqueEmail {
		t.Fatalf("unique email index not found in %+v", detail.Indexes)
	}
	if !foundNameIndex {
		t.Fatalf("idx_users_name not found in %+v", detail.Indexes)
	}

	// 大小写不敏感描述，返回实际对象名。
	res, err = env.mgr.SearchObjects(ctx, env.ds.ID, "", "USERS", 0, "mcp")
	if err != nil {
		t.Fatalf("describe USERS: %v", err)
	}
	if res.Detail == nil || res.Detail.Name != "users" {
		t.Fatalf("describe USERS detail = %+v", res.Detail)
	}

	// 描述带普通索引的表。
	res, err = env.mgr.SearchObjects(ctx, env.ds.ID, "", "orders", 0, "mcp")
	if err != nil {
		t.Fatalf("describe orders: %v", err)
	}
	detail = res.Detail
	if len(detail.Columns) != 3 {
		t.Fatalf("orders columns = %+v", detail.Columns)
	}
	if len(detail.PrimaryKey) != 1 || detail.PrimaryKey[0] != "id" {
		t.Fatalf("orders PrimaryKey = %v", detail.PrimaryKey)
	}
	foundOrderIndex := false
	for _, idx := range detail.Indexes {
		if idx.Name == "idx_orders_user" && !idx.Unique && len(idx.Columns) == 1 && idx.Columns[0] == "user_id" {
			foundOrderIndex = true
		}
	}
	if !foundOrderIndex {
		t.Fatalf("idx_orders_user not found in %+v", detail.Indexes)
	}

	// 描述视图。
	res, err = env.mgr.SearchObjects(ctx, env.ds.ID, "", "user_orders", 0, "mcp")
	if err != nil {
		t.Fatalf("describe view: %v", err)
	}
	detail = res.Detail
	if detail.Type != "VIEW" || detail.Name != "user_orders" {
		t.Fatalf("view detail header = %+v", detail)
	}
	if len(detail.Columns) != 4 {
		t.Fatalf("view columns = %+v, want 4", detail.Columns)
	}
	if len(detail.PrimaryKey) != 0 || len(detail.Indexes) != 0 {
		t.Fatalf("view PK/indexes should be empty: pk=%v idx=%v", detail.PrimaryKey, detail.Indexes)
	}

	entry := latestAudit(t, env.auditor)
	if entry.Tool != "search_objects" || entry.Status != "ok" || entry.RowCount != 4 {
		t.Fatalf("describe audit entry = %+v", entry)
	}

	// 描述不存在的表。
	if _, err := env.mgr.SearchObjects(ctx, env.ds.ID, "", "no_such_table", 0, "mcp"); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("expected not-exist error, got %v", err)
	}
	entry = latestAudit(t, env.auditor)
	if entry.Status != "error" || entry.Error == "" {
		t.Fatalf("describe error audit entry = %+v", entry)
	}
}

func TestCloseSourceAndHotUpdate(t *testing.T) {
	env := newSQLiteEnv(t)
	ctx := context.Background()

	// 建立连接池并正常查询。
	res, err := env.mgr.ExecuteQuery(ctx, env.ds.ID, "SELECT COUNT(*) AS c FROM users", 0, "mcp")
	if err != nil {
		t.Fatalf("initial query: %v", err)
	}
	if asInt64(t, res.Rows[0]["c"]) != 5 {
		t.Fatalf("initial count = %v", res.Rows[0]["c"])
	}

	// CloseSource 关闭连接池后，再次查询应按同一配置重建连接池。
	if err := env.mgr.CloseSource(env.ds.ID); err != nil {
		t.Fatalf("CloseSource: %v", err)
	}
	if err := env.mgr.CloseSource(env.ds.ID); err != nil {
		t.Fatalf("CloseSource second time: %v", err)
	}
	if err := env.mgr.CloseSource("unknown_source"); err != nil {
		t.Fatalf("CloseSource unknown: %v", err)
	}
	res, err = env.mgr.ExecuteQuery(ctx, env.ds.ID, "SELECT COUNT(*) AS c FROM users", 0, "mcp")
	if err != nil {
		t.Fatalf("query after CloseSource: %v", err)
	}
	if asInt64(t, res.Rows[0]["c"]) != 5 {
		t.Fatalf("count after CloseSource = %v", res.Rows[0]["c"])
	}

	// 热更新：将同一数据源切换到另一个 SQLite 文件，无需重启 Manager。
	newDBPath := filepath.Join(t.TempDir(), "other.db")
	seedSecondSQLiteDB(t, newDBPath)

	// 更新前 items 表不存在。
	if _, err := env.mgr.ExecuteQuery(ctx, env.ds.ID, "SELECT title FROM items", 0, "mcp"); err == nil {
		t.Fatalf("expected items table missing before hot update")
	}

	updated := env.ds
	updated.Database = newDBPath
	if _, err := env.store.UpsertSource(updated, false); err != nil {
		t.Fatalf("hot update source: %v", err)
	}
	res, err = env.mgr.ExecuteQuery(ctx, env.ds.ID, "SELECT title FROM items", 0, "mcp")
	if err != nil {
		t.Fatalf("query after hot update: %v", err)
	}
	if res.RowCount != 1 || res.Rows[0]["title"] != "new-db-item" {
		t.Fatalf("hot update result = %+v", res.Rows)
	}

	// 旧数据库表已不再可见。
	if _, err := env.mgr.ExecuteQuery(ctx, env.ds.ID, "SELECT COUNT(*) FROM users", 0, "mcp"); err == nil {
		t.Fatalf("expected users table missing after hot update")
	}

	// Close 关闭所有连接池，之后仍可按配置重新打开。
	if err := env.mgr.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	res, err = env.mgr.ExecuteQuery(ctx, env.ds.ID, "SELECT title FROM items", 0, "mcp")
	if err != nil {
		t.Fatalf("query after Close: %v", err)
	}
	if res.Rows[0]["title"] != "new-db-item" {
		t.Fatalf("after Close result = %+v", res.Rows)
	}
	if err := env.mgr.Close(); err != nil {
		t.Fatalf("Close second time: %v", err)
	}
}

func TestSearchObjectsAutoSelectAndErrors(t *testing.T) {
	env := newSQLiteEnv(t)
	ctx := context.Background()

	// 仅一个启用数据源时自动选用。
	res, err := env.mgr.SearchObjects(ctx, "", "", "", 100, "mcp")
	if err != nil {
		t.Fatalf("auto select search: %v", err)
	}
	if res.SourceID != env.ds.ID || len(res.Objects) != 3 {
		t.Fatalf("auto select search result = %+v", res)
	}

	// 多个启用数据源时需明确指定。
	second := env.ds
	second.ID = "second_sqlite"
	second.Name = "Second"
	if _, err := env.store.UpsertSource(second, false); err != nil {
		t.Fatalf("upsert second: %v", err)
	}
	if _, err := env.mgr.SearchObjects(ctx, "", "", "", 100, "mcp"); err == nil || !strings.Contains(err.Error(), "sourceId") {
		t.Fatalf("expected sourceId error, got %v", err)
	}
}
