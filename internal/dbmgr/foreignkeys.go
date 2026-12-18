package dbmgr

import (
	"context"
	"database/sql"
	"strings"

	"db-mcp-hub/internal/config"
)

// populateForeignKeys 在 describe 成功后集中补充外键信息。
// 外键属于尽力而为的增强信息：权限、版本或方言差异导致的失败不会影响已有表结构返回。
func populateForeignKeys(ctx context.Context, db *sql.DB, ds config.DataSourceConfig, detail *TableDetail) {
	if detail == nil || db == nil || strings.TrimSpace(detail.Name) == "" {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return
	}
	fks, err := queryForeignKeys(ctx, db, ds, detail)
	if err != nil {
		return
	}
	detail.ForeignKeys = fks
}

func queryForeignKeys(ctx context.Context, db *sql.DB, ds config.DataSourceConfig, detail *TableDetail) ([]ForeignKeyInfo, error) {
	switch ds.Type {
	case config.DBOracle:
		const query = `SELECT c.constraint_name,
       cc.column_name,
       rc.owner,
       rc.table_name,
       rcc.column_name
FROM all_constraints c
JOIN all_cons_columns cc
  ON cc.owner = c.owner
 AND cc.constraint_name = c.constraint_name
JOIN all_constraints rc
  ON rc.owner = c.r_owner
 AND rc.constraint_name = c.r_constraint_name
JOIN all_cons_columns rcc
  ON rcc.owner = rc.owner
 AND rcc.constraint_name = rc.constraint_name
 AND rcc.position = cc.position
WHERE c.constraint_type = 'R'
  AND c.owner = :1
  AND c.table_name = :2
ORDER BY c.constraint_name, cc.position`
		return queryGroupedForeignKeys(ctx, db, query, detail.Schema, detail.Name)

	case config.DBPostgres:
		const query = `SELECT c.conname,
       a.attname,
       fn.nspname,
       fc.relname,
       fa.attname
FROM pg_constraint c
JOIN pg_class t ON t.oid = c.conrelid
JOIN pg_namespace n ON n.oid = t.relnamespace
JOIN LATERAL unnest(c.conkey) WITH ORDINALITY AS k(attnum, ord) ON true
JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = k.attnum
JOIN LATERAL unnest(c.confkey) WITH ORDINALITY AS fk(attnum, ord) ON fk.ord = k.ord
JOIN pg_attribute fa ON fa.attrelid = c.confrelid AND fa.attnum = fk.attnum
JOIN pg_class fc ON fc.oid = c.confrelid
JOIN pg_namespace fn ON fn.oid = fc.relnamespace
WHERE c.contype = 'f'
  AND n.nspname = $1
  AND t.relname = $2
ORDER BY c.conname, k.ord`
		return queryGroupedForeignKeys(ctx, db, query, detail.Schema, detail.Name)

	case config.DBMySQL:
		const query = `SELECT constraint_name,
       column_name,
       referenced_table_schema,
       referenced_table_name,
       referenced_column_name
FROM information_schema.key_column_usage
WHERE table_schema = ?
  AND table_name = ?
  AND referenced_table_name IS NOT NULL
ORDER BY constraint_name, ordinal_position`
		return queryGroupedForeignKeys(ctx, db, query, detail.Schema, detail.Name)

	case config.DBSQLServer:
		const query = `SELECT fk.name,
       pc.name,
       rs.name,
       rt.name,
       rc.name
FROM sys.foreign_keys fk
JOIN sys.foreign_key_columns fkc ON fkc.constraint_object_id = fk.object_id
JOIN sys.tables pt ON pt.object_id = fk.parent_object_id
JOIN sys.schemas ps ON ps.schema_id = pt.schema_id
JOIN sys.columns pc ON pc.object_id = fkc.parent_object_id AND pc.column_id = fkc.parent_column_id
JOIN sys.tables rt ON rt.object_id = fk.referenced_object_id
JOIN sys.schemas rs ON rs.schema_id = rt.schema_id
JOIN sys.columns rc ON rc.object_id = fkc.referenced_object_id AND rc.column_id = fkc.referenced_column_id
WHERE ps.name = @p1 AND pt.name = @p2
ORDER BY fk.name, fkc.constraint_column_id`
		return queryGroupedForeignKeys(ctx, db, query, detail.Schema, detail.Name)

	case config.DBSQLite:
		return querySQLiteForeignKeys(ctx, db, detail)

	default:
		return nil, nil
	}
}

func queryGroupedForeignKeys(ctx context.Context, db *sql.DB, query string, args ...any) ([]ForeignKeyInfo, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	fks := make([]ForeignKeyInfo, 0)
	positions := make(map[string]int)
	for rows.Next() {
		var constraint, column, refSchema, refTable, refColumn sql.NullString
		if err := rows.Scan(&constraint, &column, &refSchema, &refTable, &refColumn); err != nil {
			return nil, err
		}
		key := constraint.String
		pos, ok := positions[key]
		if !ok {
			pos = len(fks)
			positions[key] = pos
			fks = append(fks, ForeignKeyInfo{
				Columns:           []string{},
				ReferencedColumns: []string{},
			})
		}
		fk := &fks[pos]
		fk.Columns = append(fk.Columns, column.String)
		if refSchema.Valid && refSchema.String != "" {
			fk.ReferencedSchema = refSchema.String
		}
		if refTable.Valid && refTable.String != "" {
			fk.ReferencedTable = refTable.String
		}
		if refColumn.Valid && refColumn.String != "" {
			fk.ReferencedColumns = append(fk.ReferencedColumns, refColumn.String)
		} else {
			fk.ReferencedColumns = append(fk.ReferencedColumns, "")
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return fks, nil
}

// querySQLiteForeignKeys 使用只读表值 pragma 参数化查询外键。
// SQLite 连接池为单连接，必须先关闭外键列表结果集，再按需查询父表主键，禁止嵌套查询。
func querySQLiteForeignKeys(ctx context.Context, db *sql.DB, detail *TableDetail) ([]ForeignKeyInfo, error) {
	const listQuery = `SELECT id, seq, "table", "from", "to" FROM pragma_foreign_key_list(?) ORDER BY id, seq`
	rows, err := db.QueryContext(ctx, listQuery, detail.Name)
	if err != nil {
		return nil, err
	}

	type sqliteFKRow struct {
		id    int64
		seq   int64
		table string
		from  string
		to    sql.NullString
	}
	raw := make([]sqliteFKRow, 0)
	for rows.Next() {
		var r sqliteFKRow
		if err := rows.Scan(&r.id, &r.seq, &r.table, &r.from, &r.to); err != nil {
			rows.Close()
			return nil, err
		}
		raw = append(raw, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	type sqliteFKGroup struct {
		id      int64
		table   string
		columns []string
		refs    []sql.NullString
	}
	groups := make([]sqliteFKGroup, 0)
	groupIndex := make(map[int64]int)
	for _, r := range raw {
		pos, ok := groupIndex[r.id]
		if !ok {
			pos = len(groups)
			groupIndex[r.id] = pos
			groups = append(groups, sqliteFKGroup{id: r.id, table: r.table})
		}
		groups[pos].columns = append(groups[pos].columns, r.from)
		groups[pos].refs = append(groups[pos].refs, r.to)
	}

	out := make([]ForeignKeyInfo, 0, len(groups))
	for _, g := range groups {
		needParentPK := false
		for _, ref := range g.refs {
			if !ref.Valid || strings.TrimSpace(ref.String) == "" {
				needParentPK = true
				break
			}
		}
		var parentPK []string
		if needParentPK {
			parentPK = querySQLitePrimaryKeyColumns(ctx, db, g.table)
		}
		refCols := make([]string, len(g.refs))
		for i, ref := range g.refs {
			if ref.Valid && strings.TrimSpace(ref.String) != "" {
				refCols[i] = ref.String
			} else if i < len(parentPK) {
				refCols[i] = parentPK[i]
			}
		}
		out = append(out, ForeignKeyInfo{
			Columns:           g.columns,
			ReferencedSchema:  detail.Schema,
			ReferencedTable:   g.table,
			ReferencedColumns: refCols,
		})
	}
	return out, nil
}

func querySQLitePrimaryKeyColumns(ctx context.Context, db *sql.DB, tableName string) []string {
	const query = `SELECT name FROM pragma_table_info(?) WHERE pk > 0 ORDER BY pk`
	rows, err := db.QueryContext(ctx, query, tableName)
	if err != nil {
		return nil
	}
	defer rows.Close()
	cols := make([]string, 0)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil
		}
		cols = append(cols, name)
	}
	if err := rows.Err(); err != nil {
		return nil
	}
	return cols
}
