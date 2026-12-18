package dbmgr

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"testing"
)

func TestExecuteQueryDuplicateColumnNames(t *testing.T) {
	env := newSQLiteEnv(t)
	ctx := context.Background()

	res, err := env.mgr.ExecuteQuery(ctx, env.ds.ID, "SELECT id, name AS id FROM users WHERE id = 1", 0, "mcp")
	if err != nil {
		t.Fatalf("duplicate column query: %v", err)
	}
	if len(res.Columns) != 2 || res.Columns[0] != "id" || res.Columns[1] != "id_2" {
		t.Fatalf("Columns = %v, want [id id_2]", res.Columns)
	}
	if res.RowCount != 1 || len(res.Rows) != 1 {
		t.Fatalf("RowCount=%d len(Rows)=%d, want 1", res.RowCount, len(res.Rows))
	}
	row := res.Rows[0]
	if len(row) != 2 {
		t.Fatalf("row len = %d, want 2: %+v", len(row), row)
	}
	if asInt64(t, row["id"]) != 1 || row["id_2"] != "Alice" {
		t.Fatalf("duplicate row = %+v, want id=1 name=Alice", row)
	}

	res, err = env.mgr.ExecuteQuery(ctx, env.ds.ID, "SELECT id AS x, name AS X FROM users WHERE id = 1", 0, "mcp")
	if err != nil {
		t.Fatalf("case duplicate column query: %v", err)
	}
	if len(res.Columns) != 2 || res.Columns[0] != "x" || res.Columns[1] != "X_2" {
		t.Fatalf("Columns = %v, want [x X_2]", res.Columns)
	}
	row = res.Rows[0]
	if len(row) != 2 || asInt64(t, row["x"]) != 1 || row["X_2"] != "Alice" {
		t.Fatalf("case duplicate row = %+v", row)
	}

	res, err = env.mgr.ExecuteQuery(ctx, env.ds.ID, "SELECT id AS y, name AS y, email AS y FROM users WHERE id = 1", 0, "mcp")
	if err != nil {
		t.Fatalf("triple duplicate column query: %v", err)
	}
	if len(res.Columns) != 3 || res.Columns[0] != "y" || res.Columns[1] != "y_2" || res.Columns[2] != "y_3" {
		t.Fatalf("Columns = %v, want [y y_2 y_3]", res.Columns)
	}
	if len(res.Rows[0]) != 3 {
		t.Fatalf("triple duplicate row len = %d, want 3: %+v", len(res.Rows[0]), res.Rows[0])
	}
	if asInt64(t, res.Rows[0]["y"]) != 1 || res.Rows[0]["y_2"] != "Alice" || res.Rows[0]["y_3"] != "alice@example.com" {
		t.Fatalf("triple duplicate row = %+v", res.Rows[0])
	}
}

func TestExecuteQueryFieldTruncation(t *testing.T) {
	env := newSQLiteEnv(t)
	big := strings.Repeat("x", maxFieldBytes+100)

	res, err := env.mgr.ExecuteQuery(context.Background(), env.ds.ID,
		"SELECT id, '"+big+"' AS big FROM users WHERE id = 1", 0, "mcp")
	if err != nil {
		t.Fatalf("field truncation query: %v", err)
	}
	if !res.Truncated {
		t.Fatalf("Truncated = false, want true")
	}
	if !strings.Contains(res.TruncationReason, "字段") {
		t.Fatalf("TruncationReason = %q, want contains 字段", res.TruncationReason)
	}
	got, ok := res.Rows[0]["big"].(string)
	if !ok {
		t.Fatalf("big value type = %T, want string", res.Rows[0]["big"])
	}
	if len(got) > maxFieldBytes {
		t.Fatalf("truncated field len = %d, want <= %d", len(got), maxFieldBytes)
	}
	if !strings.Contains(got, "[truncated]") {
		t.Fatalf("truncated field = %q, want truncation marker", got)
	}
}

func TestExecuteQueryResponseByteTruncation(t *testing.T) {
	env := newSQLiteEnv(t)
	db, err := sql.Open("sqlite", env.dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if _, err := db.Exec(`CREATE TABLE big_rows (id INTEGER PRIMARY KEY, big1 TEXT, big2 TEXT)`); err != nil {
		_ = db.Close()
		t.Fatalf("create big_rows: %v", err)
	}
	tx, err := db.Begin()
	if err != nil {
		_ = db.Close()
		t.Fatalf("begin: %v", err)
	}
	stmt, err := tx.Prepare(`INSERT INTO big_rows (id, big1, big2) VALUES (?, ?, ?)`)
	if err != nil {
		_ = tx.Rollback()
		_ = db.Close()
		t.Fatalf("prepare: %v", err)
	}
	value := strings.Repeat("y", maxFieldBytes+512)
	for i := 1; i <= 40; i++ {
		if _, err := stmt.Exec(i, value, value); err != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			_ = db.Close()
			t.Fatalf("insert big_rows %d: %v", i, err)
		}
	}
	if err := stmt.Close(); err != nil {
		_ = tx.Rollback()
		_ = db.Close()
		t.Fatalf("close stmt: %v", err)
	}
	if err := tx.Commit(); err != nil {
		_ = db.Close()
		t.Fatalf("commit: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close setup db: %v", err)
	}

	res, err := env.mgr.ExecuteQuery(context.Background(), env.ds.ID,
		"SELECT id, big1, big2 FROM big_rows ORDER BY id", 0, "mcp")
	if err != nil {
		t.Fatalf("response byte truncation query: %v", err)
	}
	if !res.Truncated {
		t.Fatalf("Truncated = false, want true")
	}
	if res.RowCount == 0 || res.RowCount >= 40 {
		t.Fatalf("RowCount = %d, want partial rows", res.RowCount)
	}
	if !strings.Contains(res.TruncationReason, "返回结果") {
		t.Fatalf("TruncationReason = %q, want contains 返回结果", res.TruncationReason)
	}
}

func TestExecuteQueryFirstRowResponseByteLimit(t *testing.T) {
	env := newSQLiteEnv(t)
	var sb strings.Builder
	sb.WriteString("SELECT 1 AS c0")
	value := strings.Repeat("z", 3000)
	for i := 1; i <= 100; i++ {
		sb.WriteString(", '")
		sb.WriteString(value)
		sb.WriteString("' AS c")
		sb.WriteString(strconv.Itoa(i))
	}

	res, err := env.mgr.ExecuteQuery(context.Background(), env.ds.ID, sb.String(), 0, "mcp")
	if err != nil {
		t.Fatalf("wide first row query: %v", err)
	}
	if !res.Truncated {
		t.Fatalf("Truncated = false, want true")
	}
	if res.RowCount != 0 || len(res.Rows) != 0 {
		t.Fatalf("RowCount=%d len(Rows)=%d, want 0 for over-limit first row", res.RowCount, len(res.Rows))
	}
	if !strings.Contains(res.TruncationReason, "返回结果") {
		t.Fatalf("TruncationReason = %q, want contains 返回结果", res.TruncationReason)
	}
}

func TestExecuteQueryHardRowLimit(t *testing.T) {
	env := newSQLiteEnv(t)
	db, err := sql.Open("sqlite", env.dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if _, err := db.Exec(`CREATE TABLE many_rows (id INTEGER PRIMARY KEY)`); err != nil {
		_ = db.Close()
		t.Fatalf("create many_rows: %v", err)
	}
	tx, err := db.Begin()
	if err != nil {
		_ = db.Close()
		t.Fatalf("begin: %v", err)
	}
	stmt, err := tx.Prepare(`INSERT INTO many_rows (id) VALUES (?)`)
	if err != nil {
		_ = tx.Rollback()
		_ = db.Close()
		t.Fatalf("prepare: %v", err)
	}
	for i := 1; i <= maxRowsHardLimit+10; i++ {
		if _, err := stmt.Exec(i); err != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			_ = db.Close()
			t.Fatalf("insert many_rows %d: %v", i, err)
		}
	}
	if err := stmt.Close(); err != nil {
		_ = tx.Rollback()
		_ = db.Close()
		t.Fatalf("close stmt: %v", err)
	}
	if err := tx.Commit(); err != nil {
		_ = db.Close()
		t.Fatalf("commit: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close setup db: %v", err)
	}

	ds := env.ds
	ds.MaxRows = 5000
	if _, err := env.store.UpsertSource(ds, false); err != nil {
		t.Fatalf("upsert ds maxRows 5000: %v", err)
	}

	res, err := env.mgr.ExecuteQuery(context.Background(), env.ds.ID,
		"SELECT id FROM many_rows ORDER BY id", maxRowsHardLimit+1000, "mcp")
	if err != nil {
		t.Fatalf("hard row limit query: %v", err)
	}
	if res.RowCount != maxRowsHardLimit || !res.Truncated {
		t.Fatalf("RowCount=%d Truncated=%v, want %d/true", res.RowCount, res.Truncated, maxRowsHardLimit)
	}
	if !strings.Contains(res.TruncationReason, "行数") {
		t.Fatalf("TruncationReason = %q, want contains 行数", res.TruncationReason)
	}
}
