package guard

import (
	"strings"
	"testing"
)

func TestValidateReadOnlySQL_ValidQueries(t *testing.T) {
	complexCTE := `WITH recent AS (
    SELECT u.id, u.name, u.created_at
    FROM users u
    WHERE u.created_at >= '2024-01-01'
)
SELECT r.id,
       TO_CHAR(r.created_at, 'YYYY-MM-DD HH24:MI:SS') AS created_text,
       NVL(r.name, 'UNKNOWN') AS display_name,
       DBMS_LOB.SUBSTR(d.content, 4000, 1) AS content_part
FROM recent r
JOIN orders o ON o.user_id = r.id
LEFT JOIN docs d ON d.user_id = r.id
WHERE o.status = 'PAID'
UNION ALL
SELECT r.id, 'N/A', 'N/A', 'N/A'
FROM recent r
WHERE NOT EXISTS (SELECT 1 FROM orders o2 WHERE o2.user_id = r.id)
ORDER BY id`

	cases := []struct {
		name string
		sql  string
		want string
	}{
		{
			name: "simple select",
			sql:  "SELECT 1",
			want: "SELECT 1",
		},
		{
			name: "lowercase select",
			sql:  "select * from users where id = 1",
			want: "select * from users where id = 1",
		},
		{
			name: "trailing semicolon",
			sql:  "SELECT 1;",
			want: "SELECT 1",
		},
		{
			name: "multiple trailing semicolons and whitespace",
			sql:  "  SELECT 1 ; ; ;  ",
			want: "SELECT 1",
		},
		{
			name: "trailing semicolon followed by line comment",
			sql:  "SELECT 1; -- done",
			want: "SELECT 1",
		},
		{
			name: "trailing semicolon followed by block comment",
			sql:  "SELECT 1; /* done */",
			want: "SELECT 1",
		},
		{
			name: "complex CTE JOIN UNION ALL with Oracle functions",
			sql:  complexCTE,
			want: complexCTE,
		},
		{
			name: "string containing write keywords and semicolons",
			sql:  "SELECT * FROM users WHERE name = 'DELETE FROM users; UPDATE users SET admin=1; DROP TABLE users'",
			want: "SELECT * FROM users WHERE name = 'DELETE FROM users; UPDATE users SET admin=1; DROP TABLE users'",
		},
		{
			name: "string with doubled single quote escape",
			sql:  "SELECT 'it''s ''DELETE'' and '';'' safe' AS msg FROM dual",
			want: "SELECT 'it''s ''DELETE'' and '';'' safe' AS msg FROM dual",
		},
		{
			name: "string containing comment markers",
			sql:  "SELECT '--' AS a, '/*' AS b, '*/' AS c FROM dual",
			want: "SELECT '--' AS a, '/*' AS b, '*/' AS c FROM dual",
		},
		{
			name: "semicolon inside string literal",
			sql:  "SELECT * FROM t WHERE x = 'a;b'",
			want: "SELECT * FROM t WHERE x = 'a;b'",
		},
		{
			name: "semicolon inside block comment",
			sql:  "SELECT 1 /* ; DROP TABLE t */",
			want: "SELECT 1",
		},
		{
			name: "semicolon and write keywords inside line comment",
			sql:  "SELECT 1 -- ; DELETE FROM t\nFROM dual",
			want: "SELECT 1  \nFROM dual",
		},
		{
			name: "double quoted identifiers with keywords",
			sql:  `SELECT "DELETE", "UPDATE" FROM "DROP"`,
			want: `SELECT "DELETE", "UPDATE" FROM "DROP"`,
		},
		{
			name: "double quoted identifier with doubled quote escape",
			sql:  `SELECT "a""DELETE""" FROM t`,
			want: `SELECT "a""DELETE""" FROM t`,
		},
		{
			name: "backtick identifiers with keywords",
			sql:  "SELECT `delete`, `update` FROM `drop`",
			want: "SELECT `delete`, `update` FROM `drop`",
		},
		{
			name: "backtick identifier with doubled backtick escape",
			sql:  "SELECT `a``delete``` FROM t",
			want: "SELECT `a``delete``` FROM t",
		},
		{
			name: "identifiers that merely contain keyword substrings",
			sql:  "SELECT created_at, updated_at, deleted_flag, insert_time, offset, setting, for_flag FROM t",
			want: "SELECT created_at, updated_at, deleted_flag, insert_time, offset, setting, for_flag FROM t",
		},
		{
			name: "Oracle functions and normal column aliases",
			sql:  "SELECT TO_CHAR(created_at, 'YYYY-MM-DD') AS formatted_date, NVL(name, 'x') AS name_alias, TRUNC(amount, 2) AS amt, DBMS_LOB.SUBSTR(clob_col, 4000, 1) AS clob_part FROM t",
			want: "SELECT TO_CHAR(created_at, 'YYYY-MM-DD') AS formatted_date, NVL(name, 'x') AS name_alias, TRUNC(amount, 2) AS amt, DBMS_LOB.SUBSTR(clob_col, 4000, 1) AS clob_part FROM t",
		},
		{
			name: "UNION ALL",
			sql:  "SELECT * FROM a UNION ALL SELECT * FROM b",
			want: "SELECT * FROM a UNION ALL SELECT * FROM b",
		},
		{
			name: "WITH simple",
			sql:  "WITH x AS (SELECT 1 AS n) SELECT n FROM x",
			want: "WITH x AS (SELECT 1 AS n) SELECT n FROM x",
		},
		{
			name: "EXPLAIN select",
			sql:  "EXPLAIN SELECT * FROM users",
			want: "EXPLAIN SELECT * FROM users",
		},
		{
			name: "EXPLAIN PLAN FOR select",
			sql:  "EXPLAIN PLAN FOR SELECT * FROM users WHERE id = 1",
			want: "EXPLAIN PLAN FOR SELECT * FROM users WHERE id = 1",
		},
		{
			name: "SHOW TABLES",
			sql:  "SHOW TABLES",
			want: "SHOW TABLES",
		},
		{
			name: "SHOW COLUMNS",
			sql:  "SHOW COLUMNS FROM users",
			want: "SHOW COLUMNS FROM users",
		},
		{
			name: "DESCRIBE table",
			sql:  "DESCRIBE users",
			want: "DESCRIBE users",
		},
		{
			name: "DESC table",
			sql:  "DESC users",
			want: "DESC users",
		},
		{
			name: "PRAGMA table_info",
			sql:  "PRAGMA table_info(users)",
			want: "PRAGMA table_info(users)",
		},
		{
			name: "PRAGMA table_info quoted argument",
			sql:  "PRAGMA table_info('users')",
			want: "PRAGMA table_info('users')",
		},
		{
			name: "PRAGMA schema qualified table_info",
			sql:  "PRAGMA main.table_info(users)",
			want: "PRAGMA main.table_info(users)",
		},
		{
			name: "PRAGMA index_list",
			sql:  "PRAGMA index_list('users')",
			want: "PRAGMA index_list('users')",
		},
		{
			name: "PRAGMA index_info",
			sql:  "PRAGMA index_info(idx_users_name)",
			want: "PRAGMA index_info(idx_users_name)",
		},
		{
			name: "PRAGMA database_list",
			sql:  "PRAGMA database_list",
			want: "PRAGMA database_list",
		},
		{
			name: "PRAGMA table_list",
			sql:  "PRAGMA table_list",
			want: "PRAGMA table_list",
		},
		{
			name: "SELECT INTO inside string literal",
			sql:  "SELECT 'SELECT * FROM t INTO OUTFILE' AS s",
			want: "SELECT 'SELECT * FROM t INTO OUTFILE' AS s",
		},
		{
			name: "SELECT with FOR keyword but not FOR UPDATE",
			sql:  "SELECT * FROM t WHERE for_flag = 1",
			want: "SELECT * FROM t WHERE for_flag = 1",
		},
		{
			name: "SELECT with string containing BEGIN",
			sql:  "SELECT * FROM t WHERE note = 'BEGIN'",
			want: "SELECT * FROM t WHERE note = 'BEGIN'",
		},
		{
			name: "block comment before leading keyword",
			sql:  "/* leading comment */ SELECT 1",
			want: "SELECT 1",
		},
		{
			name: "block comment between tokens",
			sql:  "SELECT/* c */1",
			want: "SELECT 1",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ValidateReadOnlySQL(tc.sql)
			if err != nil {
				t.Fatalf("ValidateReadOnlySQL(%q) unexpected error: %v", tc.sql, err)
			}
			if got != tc.want {
				t.Fatalf("ValidateReadOnlySQL(%q) cleaned = %q, want %q", tc.sql, got, tc.want)
			}
		})
	}
}

func TestValidateReadOnlySQL_CommentStripping(t *testing.T) {
	t.Run("line comment with dangerous keywords", func(t *testing.T) {
		sql := "SELECT * FROM users -- DELETE FROM users; DROP TABLE users\nWHERE id = 1"
		got, err := ValidateReadOnlySQL(sql)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		upper := strings.ToUpper(got)
		if strings.Contains(upper, "DELETE") || strings.Contains(upper, "DROP") {
			t.Fatalf("cleaned SQL should not contain comment content, got %q", got)
		}
		if !strings.Contains(got, "WHERE id = 1") {
			t.Fatalf("cleaned SQL lost real statement part: %q", got)
		}
	})

	t.Run("block comment with dangerous keywords", func(t *testing.T) {
		sql := "SELECT /* UPDATE users SET admin=1; DELETE FROM users */ * FROM users"
		got, err := ValidateReadOnlySQL(sql)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		upper := strings.ToUpper(got)
		if strings.Contains(upper, "UPDATE") || strings.Contains(upper, "DELETE") || strings.Contains(got, "/*") {
			t.Fatalf("cleaned SQL should not contain comment content, got %q", got)
		}
		if !strings.Contains(got, "* FROM users") {
			t.Fatalf("cleaned SQL lost real statement part: %q", got)
		}
	})

	t.Run("string is preserved while comments are removed", func(t *testing.T) {
		sql := "SELECT '-- not a comment /* x */' AS a -- real comment"
		got, err := ValidateReadOnlySQL(sql)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := "SELECT '-- not a comment /* x */' AS a"
		if got != want {
			t.Fatalf("cleaned = %q, want %q", got, want)
		}
	})
}

func TestValidateReadOnlySQL_BlockedWrites(t *testing.T) {
	cases := []struct {
		name string
		sql  string
	}{
		{"INSERT", "INSERT INTO users (name) VALUES ('a')"},
		{"INSERT with lowercase", "insert into users values (1)"},
		{"UPDATE", "UPDATE users SET name = 'x' WHERE id = 1"},
		{"DELETE", "DELETE FROM users WHERE id = 1"},
		{"MERGE", "MERGE INTO target t USING source s ON (t.id = s.id) WHEN MATCHED THEN UPDATE SET t.v = s.v"},
		{"DROP TABLE", "DROP TABLE users"},
		{"ALTER TABLE", "ALTER TABLE users ADD COLUMN age NUMBER"},
		{"TRUNCATE", "TRUNCATE TABLE users"},
		{"CREATE TABLE", "CREATE TABLE t (id INT)"},
		{"CREATE OR REPLACE VIEW", "CREATE OR REPLACE VIEW v AS SELECT 1 FROM dual"},
		{"GRANT", "GRANT SELECT ON users TO app"},
		{"REVOKE", "REVOKE SELECT ON users FROM app"},
		{"REPLACE INTO", "REPLACE INTO users (id) VALUES (1)"},
		{"CALL", "CALL refresh_stats()"},
		{"EXEC", "EXEC sp_helpdb"},
		{"EXECUTE", "EXECUTE immediate 'SELECT 1'"},
		{"BEGIN", "BEGIN TRANSACTION"},
		{"DECLARE", "DECLARE x NUMBER"},
		{"COMMIT", "COMMIT"},
		{"ROLLBACK", "ROLLBACK"},
		{"SAVEPOINT", "SAVEPOINT sp1"},
		{"LOCK TABLE", "LOCK TABLE users IN EXCLUSIVE MODE"},
		{"SET autocommit", "SET autocommit = 1"},
		{"SET variable", "SET @x = 1"},
		{"COPY", "COPY users FROM '/tmp/users.csv'"},
		{"ATTACH", "ATTACH DATABASE '/tmp/x.db' AS x"},
		{"DETACH", "DETACH DATABASE x"},
		{"VACUUM", "VACUUM"},
		{"REINDEX", "REINDEX TABLE users"},
		{"FOR UPDATE", "SELECT * FROM users WHERE id = 1 FOR UPDATE"},
		{"FOR UPDATE NOWAIT", "SELECT * FROM users WHERE id = 1 FOR UPDATE NOWAIT"},
		{"FOR UPDATE multiline", "SELECT * FROM users\nFOR\nUPDATE"},
		{"FOR UPDATE with comment between", "SELECT * FROM users FOR /* lock */ UPDATE"},
		{"FOR UPDATE OF", "SELECT * FROM users FOR UPDATE OF users SKIP LOCKED"},
		{"SELECT INTO", "SELECT * INTO new_users FROM users"},
		{"SELECT INTO in CTE", "WITH x AS (SELECT 1 AS n) SELECT * INTO new_t FROM x"},
		{"SELECT INTO OUTFILE", "SELECT * FROM users INTO OUTFILE '/tmp/users.txt'"},
		{"SELECT INTO DUMPFILE", "SELECT * FROM users INTO DUMPFILE '/tmp/users.bin'"},
		{"SELECT INTO OUTFILE with fields", "SELECT id, name FROM users INTO OUTFILE '/tmp/u.csv' FIELDS TERMINATED BY ','"},
		{"data-modifying CTE", "WITH deleted AS (DELETE FROM users RETURNING *) SELECT * FROM deleted"},
		{"EXPLAIN DELETE", "EXPLAIN DELETE FROM users"},
		{"EXPLAIN ANALYZE UPDATE", "EXPLAIN ANALYZE UPDATE users SET name = 'x'"},
		{"PRAGMA assignment journal_mode", "PRAGMA journal_mode = WAL"},
		{"PRAGMA assignment foreign_keys", "PRAGMA foreign_keys = OFF"},
		{"PRAGMA assignment writable_schema", "PRAGMA writable_schema = ON"},
		{"PRAGMA assignment user_version", "PRAGMA user_version = 1"},
		{"PRAGMA not in whitelist", "PRAGMA journal_mode"},
		{"PRAGMA table_info assignment", "PRAGMA table_info = 1"},
		{"PRAGMA with write keyword", "PRAGMA table_info(users) UPDATE"},
		{"block comment hiding write keyword", "SELECT /* DELETE FROM users */ 1; DELETE FROM users"},
		{"write keyword after comment", "SELECT 1 /* c */ DELETE FROM users"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := ValidateReadOnlySQL(tc.sql); err == nil {
				t.Fatalf("ValidateReadOnlySQL(%q) expected error, got cleaned=%q", tc.sql, got)
			}
		})
	}
}

func TestValidateReadOnlySQL_MultiStatement(t *testing.T) {
	cases := []struct {
		name string
		sql  string
	}{
		{"two selects", "SELECT 1; SELECT 2"},
		{"select then drop", "SELECT * FROM users; DROP TABLE users"},
		{"select then delete without space", "SELECT 1;DELETE FROM users"},
		{"select then insert after comment", "SELECT 1 /* c */; INSERT INTO users VALUES (1)"},
		{"leading semicolon", "; SELECT 1"},
		{"two statements with newline", "SELECT 1;\nSELECT 2"},
		{"pragma then drop", "PRAGMA table_info(users); DROP TABLE users"},
		{"with then select two statements", "WITH x AS (SELECT 1) SELECT * FROM x; SELECT 2"},
		{"nested internal semicolon", "SELECT 1; SELECT 'a;b'"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := ValidateReadOnlySQL(tc.sql); err == nil {
				t.Fatalf("ValidateReadOnlySQL(%q) expected error, got cleaned=%q", tc.sql, got)
			}
		})
	}
}

func TestValidateReadOnlySQL_EmptyAndMalformed(t *testing.T) {
	cases := []struct {
		name string
		sql  string
	}{
		{"empty", ""},
		{"spaces only", "   \t\n  "},
		{"only line comment", "-- just a comment"},
		{"only block comment", "/* just a comment */"},
		{"only semicolon", ";"},
		{"only semicolons", ";;;"},
		{"only comments and semicolon", "/* c */ ; -- c"},
		{"unterminated single quote", "SELECT 'abc"},
		{"unterminated single quote with escape", "SELECT 'abc''"},
		{"unterminated double quote", `SELECT "abc FROM t`},
		{"unterminated backtick", "SELECT `abc FROM t"},
		{"unterminated block comment", "SELECT 1 /* abc"},
		{"starts with parenthesis", "(SELECT 1) UNION ALL (SELECT 2)"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := ValidateReadOnlySQL(tc.sql); err == nil {
				t.Fatalf("ValidateReadOnlySQL(%q) expected error, got cleaned=%q", tc.sql, got)
			}
		})
	}
}

func TestValidateReadOnlySQL_ErrorMessagesAreClear(t *testing.T) {
	cases := []struct {
		name       string
		sql        string
		wantSubstr string
	}{
		{"empty", "   ", "为空"},
		{"multi statement", "SELECT 1; SELECT 2", "多条"},
		{"for update", "SELECT * FROM t FOR UPDATE", "FOR UPDATE"},
		{"select into", "SELECT * INTO t2 FROM t", "INTO"},
		{"write keyword", "DELETE FROM t", "DELETE"},
		{"pragma assignment", "PRAGMA journal_mode = WAL", "PRAGMA"},
		{"pragma whitelist", "PRAGMA foreign_keys", "只读 PRAGMA"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ValidateReadOnlySQL(tc.sql)
			if err == nil {
				t.Fatalf("expected error for %q", tc.sql)
			}
			if !strings.Contains(err.Error(), tc.wantSubstr) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantSubstr)
			}
		})
	}
}
