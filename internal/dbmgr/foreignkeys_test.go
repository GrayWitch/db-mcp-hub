package dbmgr

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"db-mcp-hub/internal/audit"
	"db-mcp-hub/internal/config"
)

func seedForeignKeysSQLite(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open sqlite seed db: %v", err)
	}
	stmts := []string{
		`CREATE TABLE parents (
			tenant_id INTEGER NOT NULL,
			parent_id INTEGER NOT NULL,
			name TEXT,
			PRIMARY KEY (tenant_id, parent_id)
		)`,
		`CREATE TABLE categories (
			id INTEGER PRIMARY KEY,
			name TEXT
		)`,
		`CREATE TABLE children (
			id INTEGER PRIMARY KEY,
			category_id INTEGER,
			tenant_id INTEGER NOT NULL,
			parent_id INTEGER NOT NULL,
			FOREIGN KEY (category_id) REFERENCES categories(id),
			FOREIGN KEY (tenant_id, parent_id) REFERENCES parents(tenant_id, parent_id)
		)`,
		`CREATE TABLE implicit_children (
			id INTEGER PRIMARY KEY,
			tenant_id INTEGER NOT NULL,
			parent_id INTEGER NOT NULL,
			FOREIGN KEY (tenant_id, parent_id) REFERENCES parents
		)`,
		`CREATE VIEW child_view AS SELECT id, category_id FROM children`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			_ = db.Close()
			t.Fatalf("seed exec %q: %v", stmt, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close sqlite seed db: %v", err)
	}
}

func newForeignKeysEnv(t *testing.T) (*Manager, string) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "fk.db")
	seedForeignKeysSQLite(t, dbPath)

	store, err := config.NewStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("config.NewStore: %v", err)
	}
	ds := config.DataSourceConfig{
		ID:         "fk_sqlite",
		Name:       "FK SQLite",
		Type:       config.DBSQLite,
		Database:   dbPath,
		Enabled:    true,
		MaxRows:    200,
		TimeoutSec: 5,
	}
	saved, err := store.UpsertSource(ds, false)
	if err != nil {
		t.Fatalf("UpsertSource: %v", err)
	}
	mgr := NewManager(store, audit.NewLogger(200))
	t.Cleanup(func() { _ = mgr.Close() })
	return mgr, saved.ID
}

func sameStringSlice(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestSearchObjectsDescribeSQLiteForeignKeys(t *testing.T) {
	mgr, sourceID := newForeignKeysEnv(t)
	ctx := context.Background()

	res, err := mgr.SearchObjects(ctx, sourceID, "", "children", 0, "mcp")
	if err != nil {
		t.Fatalf("describe children: %v", err)
	}
	if res.Detail == nil {
		t.Fatalf("detail is nil")
	}
	if len(res.Detail.Columns) != 4 {
		t.Fatalf("children columns len = %d, want 4", len(res.Detail.Columns))
	}
	if len(res.Detail.ForeignKeys) != 2 {
		t.Fatalf("children foreignKeys = %+v, want 2", res.Detail.ForeignKeys)
	}

	var composite, single *ForeignKeyInfo
	for i := range res.Detail.ForeignKeys {
		fk := &res.Detail.ForeignKeys[i]
		switch fk.ReferencedTable {
		case "parents":
			composite = fk
		case "categories":
			single = fk
		}
	}
	if single == nil {
		t.Fatalf("missing categories foreign key in %+v", res.Detail.ForeignKeys)
	}
	if single.ReferencedSchema != "main" {
		t.Fatalf("single referencedSchema = %q, want main", single.ReferencedSchema)
	}
	if !sameStringSlice(single.Columns, []string{"category_id"}) {
		t.Fatalf("single columns = %v, want [category_id]", single.Columns)
	}
	if !sameStringSlice(single.ReferencedColumns, []string{"id"}) {
		t.Fatalf("single referencedColumns = %v, want [id]", single.ReferencedColumns)
	}

	if composite == nil {
		t.Fatalf("missing parents foreign key in %+v", res.Detail.ForeignKeys)
	}
	if composite.ReferencedSchema != "main" {
		t.Fatalf("composite referencedSchema = %q, want main", composite.ReferencedSchema)
	}
	if !sameStringSlice(composite.Columns, []string{"tenant_id", "parent_id"}) {
		t.Fatalf("composite columns = %v, want [tenant_id parent_id]", composite.Columns)
	}
	if !sameStringSlice(composite.ReferencedColumns, []string{"tenant_id", "parent_id"}) {
		t.Fatalf("composite referencedColumns = %v, want [tenant_id parent_id]", composite.ReferencedColumns)
	}

	// 省略引用列的复合外键应解析父表复合主键顺序，且不能因 SQLite 单连接嵌套查询而失败。
	res, err = mgr.SearchObjects(ctx, sourceID, "", "implicit_children", 0, "mcp")
	if err != nil {
		t.Fatalf("describe implicit_children: %v", err)
	}
	if res.Detail == nil || len(res.Detail.ForeignKeys) != 1 {
		t.Fatalf("implicit_children detail = %+v", res.Detail)
	}
	implicit := res.Detail.ForeignKeys[0]
	if implicit.ReferencedTable != "parents" {
		t.Fatalf("implicit referencedTable = %q, want parents", implicit.ReferencedTable)
	}
	if !sameStringSlice(implicit.Columns, []string{"tenant_id", "parent_id"}) {
		t.Fatalf("implicit columns = %v", implicit.Columns)
	}
	if !sameStringSlice(implicit.ReferencedColumns, []string{"tenant_id", "parent_id"}) {
		t.Fatalf("implicit referencedColumns = %v, want parents PK order", implicit.ReferencedColumns)
	}

	// 视图无外键，描述功能仍应正常返回。
	res, err = mgr.SearchObjects(ctx, sourceID, "", "child_view", 0, "mcp")
	if err != nil {
		t.Fatalf("describe child_view: %v", err)
	}
	if res.Detail == nil || res.Detail.Type != "VIEW" {
		t.Fatalf("child_view detail = %+v", res.Detail)
	}
	if len(res.Detail.ForeignKeys) != 0 {
		t.Fatalf("view foreignKeys = %+v, want empty", res.Detail.ForeignKeys)
	}
}
