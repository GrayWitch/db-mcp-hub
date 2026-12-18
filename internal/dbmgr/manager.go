package dbmgr

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"db-mcp-hub/internal/audit"
	"db-mcp-hub/internal/config"
	"db-mcp-hub/internal/guard"

	"github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "github.com/microsoft/go-mssqldb"
	go_ora "github.com/sijms/go-ora/v2"
	_ "modernc.org/sqlite"
)

const (
	driverOracle    = "oracle"
	driverPostgres  = "pgx"
	driverMySQL     = "mysql"
	driverSQLServer = "sqlserver"
	driverSQLite    = "sqlite"

	defaultMaxRows   = 200
	maxRowsHardLimit = 2000
	maxFieldBytes    = 4 * 1024
	maxResultBytes   = 256 * 1024

	connMaxIdleTime = 5 * time.Minute
	connMaxLifetime = 30 * time.Minute
)

type poolEntry struct {
	db          *sql.DB
	fingerprint string
}

// Manager 管理各数据源的连接池、查询执行与元数据检索。
type Manager struct {
	store   *config.Store
	auditor *audit.Logger

	mu    sync.Mutex
	pools map[string]*poolEntry
}

// NewManager 创建 Manager 实例。
func NewManager(store *config.Store, auditor *audit.Logger) *Manager {
	return &Manager{
		store:   store,
		auditor: auditor,
		pools:   make(map[string]*poolEntry),
	}
}

// Close 关闭所有缓存的连接池。
func (m *Manager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	var firstErr error
	for id, p := range m.pools {
		if err := p.db.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		delete(m.pools, id)
	}
	return firstErr
}

// CloseSource 关闭并移除指定数据源的连接池（用于配置变更或删除后的热更新）。
// 下次访问该数据源时会按最新配置重新建立连接池。
func (m *Manager) CloseSource(id string) error {
	id = strings.TrimSpace(id)
	m.mu.Lock()
	defer m.mu.Unlock()

	p, ok := m.pools[id]
	if !ok {
		return nil
	}
	delete(m.pools, id)
	return p.db.Close()
}

// ListEnabledSources 返回所有已启用的数据源（已脱敏，不包含密码明文）。
func (m *Manager) ListEnabledSources() []config.DataSourceConfig {
	if m == nil || m.store == nil {
		return []config.DataSourceConfig{}
	}
	all := m.store.ListSources(true)
	out := make([]config.DataSourceConfig, 0, len(all))
	for _, ds := range all {
		if ds.Enabled {
			out = append(out, ds)
		}
	}
	return out
}

// resolveSource 根据 sourceID 获取数据源；sourceID 为空时在仅有一个启用数据源时自动选用。
func (m *Manager) resolveSource(sourceID string) (config.DataSourceConfig, error) {
	if m == nil || m.store == nil {
		return config.DataSourceConfig{}, errors.New("配置存储未初始化")
	}
	sourceID = strings.TrimSpace(sourceID)
	if sourceID == "" {
		all := m.store.ListSources(false)
		enabled := make([]config.DataSourceConfig, 0, len(all))
		for _, ds := range all {
			if ds.Enabled {
				enabled = append(enabled, ds)
			}
		}
		switch len(enabled) {
		case 0:
			return config.DataSourceConfig{}, errors.New("没有已启用的数据源，请先在配置中添加并启用数据源")
		case 1:
			return enabled[0], nil
		default:
			ids := make([]string, 0, len(enabled))
			for _, ds := range enabled {
				ids = append(ids, ds.ID)
			}
			return config.DataSourceConfig{}, fmt.Errorf("存在多个已启用的数据源（%s），请明确指定 sourceId", strings.Join(ids, ", "))
		}
	}
	ds, ok := m.store.GetSource(sourceID)
	if !ok {
		return config.DataSourceConfig{}, fmt.Errorf("数据源 %q 不存在", sourceID)
	}
	if !ds.Enabled {
		return config.DataSourceConfig{}, fmt.Errorf("数据源 %q 未启用", sourceID)
	}
	return ds, nil
}

func timeoutDuration(ds config.DataSourceConfig) time.Duration {
	sec := ds.TimeoutSec
	if sec <= 0 {
		sec = 15
	}
	if sec > 120 {
		sec = 120
	}
	return time.Duration(sec) * time.Second
}

func poolFingerprint(ds config.DataSourceConfig) string {
	return strings.Join([]string{
		string(ds.Type),
		ds.Host,
		strconv.Itoa(ds.Port),
		ds.Database,
		ds.OracleMode,
		ds.Username,
		ds.Password,
		ds.SSLMode,
		ds.ExtraParams,
	}, "\x00")
}

func parseExtraParams(raw string) map[string]string {
	out := make(map[string]string)
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return out
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == '&' || r == ';' || r == '\n' || r == '\r'
	})
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k != "" {
			out[k] = v
		}
	}
	return out
}

// buildDSN 按数据库类型构造驱动名与 DSN。
func buildDSN(ds config.DataSourceConfig) (driver string, dsn string, err error) {
	extra := parseExtraParams(ds.ExtraParams)

	switch ds.Type {
	case config.DBOracle:
		if strings.TrimSpace(ds.Host) == "" {
			return "", "", errors.New("Oracle 数据源缺少主机地址")
		}
		if strings.TrimSpace(ds.Database) == "" {
			return "", "", errors.New("Oracle 数据源缺少 ServiceName/SID")
		}
		port := ds.Port
		if port <= 0 {
			port = 1521
		}
		opts := make(map[string]string, len(extra)+1)
		for k, v := range extra {
			opts[k] = v
		}
		if ds.OracleMode == "sid" {
			// go-ora 通过连接参数 SID 指定 SID 模式（优先于 URL path 中的 service name）。
			opts["SID"] = ds.Database
		}
		return driverOracle, go_ora.BuildUrl(ds.Host, port, ds.Database, ds.Username, ds.Password, opts), nil

	case config.DBPostgres:
		if strings.TrimSpace(ds.Host) == "" {
			return "", "", errors.New("PostgreSQL 数据源缺少主机地址")
		}
		port := ds.Port
		if port <= 0 {
			port = 5432
		}
		u := &url.URL{
			Scheme: "postgres",
			Host:   net.JoinHostPort(ds.Host, strconv.Itoa(port)),
			Path:   "/" + ds.Database,
		}
		if ds.Password != "" {
			u.User = url.UserPassword(ds.Username, ds.Password)
		} else if ds.Username != "" {
			u.User = url.User(ds.Username)
		}
		q := u.Query()
		sslMode := ds.SSLMode
		if sslMode == "" {
			sslMode = "disable"
		}
		q.Set("sslmode", sslMode)
		for k, v := range extra {
			q.Set(k, v)
		}
		u.RawQuery = q.Encode()
		return driverPostgres, u.String(), nil

	case config.DBMySQL:
		if strings.TrimSpace(ds.Host) == "" {
			return "", "", errors.New("MySQL 数据源缺少主机地址")
		}
		port := ds.Port
		if port <= 0 {
			port = 3306
		}
		cfg := mysql.NewConfig()
		cfg.User = ds.Username
		cfg.Passwd = ds.Password
		cfg.Net = "tcp"
		cfg.Addr = net.JoinHostPort(ds.Host, strconv.Itoa(port))
		cfg.DBName = ds.Database
		cfg.ParseTime = true
		cfg.Timeout = timeoutDuration(ds)
		if cfg.Params == nil {
			cfg.Params = make(map[string]string)
		}
		if ds.SSLMode != "" {
			switch strings.ToLower(ds.SSLMode) {
			case "disable", "disabled", "false":
				cfg.Params["tls"] = "false"
			case "require", "prefer", "true":
				cfg.Params["tls"] = "true"
			case "verify-ca", "verify-full":
				cfg.Params["tls"] = "true"
			default:
				cfg.Params["tls"] = ds.SSLMode
			}
		}
		for k, v := range extra {
			cfg.Params[k] = v
		}
		return driverMySQL, cfg.FormatDSN(), nil

	case config.DBSQLServer:
		if strings.TrimSpace(ds.Host) == "" {
			return "", "", errors.New("SQL Server 数据源缺少主机地址")
		}
		port := ds.Port
		if port <= 0 {
			port = 1433
		}
		u := &url.URL{
			Scheme: "sqlserver",
			Host:   net.JoinHostPort(ds.Host, strconv.Itoa(port)),
		}
		if ds.Password != "" {
			u.User = url.UserPassword(ds.Username, ds.Password)
		} else if ds.Username != "" {
			u.User = url.User(ds.Username)
		}
		q := u.Query()
		if ds.Database != "" {
			q.Set("database", ds.Database)
		}
		if ds.SSLMode != "" {
			switch strings.ToLower(ds.SSLMode) {
			case "disable", "disabled", "false":
				q.Set("encrypt", "disable")
			case "require", "prefer", "true", "verify-ca", "verify-full":
				q.Set("encrypt", "true")
			default:
				q.Set("encrypt", ds.SSLMode)
			}
		}
		for k, v := range extra {
			q.Set(k, v)
		}
		u.RawQuery = q.Encode()
		return driverSQLServer, u.String(), nil

	case config.DBSQLite:
		if strings.TrimSpace(ds.Database) == "" {
			return "", "", errors.New("SQLite 数据源缺少数据库文件路径")
		}
		dsn := ds.Database
		if len(extra) > 0 {
			vals := url.Values{}
			for k, v := range extra {
				vals.Set(k, v)
			}
			sep := "?"
			if strings.Contains(dsn, "?") {
				sep = "&"
			}
			dsn = dsn + sep + vals.Encode()
		}
		return driverSQLite, dsn, nil

	default:
		return "", "", fmt.Errorf("不支持的数据库类型: %q", ds.Type)
	}
}

// TestConnection 使用给定配置测试数据库连通性，并采集服务器信息、当前 schema 与表数量。
func (m *Manager) TestConnection(ctx context.Context, ds config.DataSourceConfig) TestResult {
	start := time.Now()
	result := TestResult{}
	if ctx == nil {
		ctx = context.Background()
	}

	driver, dsn, err := buildDSN(ds)
	if err != nil {
		result.Error = err.Error()
		result.LatencyMs = time.Since(start).Milliseconds()
		return result
	}

	db, err := sql.Open(driver, dsn)
	if err != nil {
		result.Error = fmt.Sprintf("打开数据库失败: %v", err)
		result.LatencyMs = time.Since(start).Milliseconds()
		return result
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	pingCtx, cancel := context.WithTimeout(ctx, timeoutDuration(ds))
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		result.Error = err.Error()
		result.LatencyMs = time.Since(start).Milliseconds()
		return result
	}

	serverInfo, schema, tableCount := probeServer(pingCtx, db, ds)
	result.Success = true
	result.ServerInfo = serverInfo
	result.Schema = schema
	result.TableCount = tableCount
	result.LatencyMs = time.Since(start).Milliseconds()
	return result
}

func probeServer(ctx context.Context, db *sql.DB, ds config.DataSourceConfig) (serverInfo, schema string, tableCount int) {
	switch ds.Type {
	case config.DBOracle:
		serverInfo = queryScalarString(ctx, db, "SELECT banner FROM v$version WHERE ROWNUM = 1")
		if serverInfo == "" {
			serverInfo = queryScalarString(ctx, db, "SELECT version FROM v$instance")
		}
		schema = queryScalarString(ctx, db, "SELECT SYS_CONTEXT('USERENV','CURRENT_SCHEMA') FROM dual")
		tableCount = queryScalarInt(ctx, db, "SELECT COUNT(*) FROM user_tables")

	case config.DBPostgres:
		serverInfo = queryScalarString(ctx, db, "SELECT version()")
		schema = queryScalarString(ctx, db, "SELECT current_schema()")
		tableCount = queryScalarInt(ctx, db, "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = current_schema() AND table_type = 'BASE TABLE'")

	case config.DBMySQL:
		serverInfo = queryScalarString(ctx, db, "SELECT VERSION()")
		schema = queryScalarString(ctx, db, "SELECT DATABASE()")
		tableCount = queryScalarInt(ctx, db, "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = DATABASE() AND table_type = 'BASE TABLE'")

	case config.DBSQLServer:
		serverInfo = queryScalarString(ctx, db, "SELECT @@VERSION")
		schema = queryScalarString(ctx, db, "SELECT SCHEMA_NAME()")
		tableCount = queryScalarInt(ctx, db, "SELECT COUNT(*) FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA = SCHEMA_NAME() AND TABLE_TYPE = 'BASE TABLE'")

	case config.DBSQLite:
		version := queryScalarString(ctx, db, "SELECT sqlite_version()")
		if version != "" {
			serverInfo = "SQLite " + version
		}
		schema = "main"
		tableCount = queryScalarInt(ctx, db, "SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'")
	}
	return serverInfo, schema, tableCount
}

func queryScalarString(ctx context.Context, db *sql.DB, query string) string {
	var v sql.NullString
	if err := db.QueryRowContext(ctx, query).Scan(&v); err != nil || !v.Valid {
		return ""
	}
	return strings.TrimSpace(v.String)
}

func queryScalarInt(ctx context.Context, db *sql.DB, query string) int {
	var v sql.NullInt64
	if err := db.QueryRowContext(ctx, query).Scan(&v); err != nil || !v.Valid {
		return 0
	}
	return int(v.Int64)
}

// getPool 返回数据源对应的连接池；当连接相关配置发生变化时自动关闭旧池并重建（热更新）。
func (m *Manager) getPool(ds config.DataSourceConfig) (*sql.DB, error) {
	fp := poolFingerprint(ds)

	m.mu.Lock()
	defer m.mu.Unlock()

	if p, ok := m.pools[ds.ID]; ok {
		if p.fingerprint == fp {
			return p.db, nil
		}
		_ = p.db.Close()
		delete(m.pools, ds.ID)
	}

	driver, dsn, err := buildDSN(ds)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, fmt.Errorf("打开数据库连接失败: %w", err)
	}
	if ds.Type == config.DBSQLite {
		// SQLite 内存库依赖单连接；同时避免嵌套查询时占满连接池。
		db.SetMaxOpenConns(1)
	} else {
		db.SetMaxOpenConns(8)
		db.SetMaxIdleConns(4)
		db.SetConnMaxLifetime(connMaxLifetime)
		// 空闲连接超时后自动释放，避免长期占用数据库服务端连接。
		db.SetConnMaxIdleTime(connMaxIdleTime)
	}
	m.pools[ds.ID] = &poolEntry{db: db, fingerprint: fp}
	return db, nil
}

type rowsQueryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func beginReadOnlyTx(ctx context.Context, db *sql.DB, dbType config.DBType) (*sql.Tx, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err == nil {
		return tx, nil
	}
	// go-ora v2 与 go-mssqldb 不支持 driver.TxOptions.ReadOnly，回退为普通事务；
	// Oracle 额外尝试 SET TRANSACTION READ ONLY，查询结束由 defer Rollback 回滚。
	tx, err2 := db.BeginTx(ctx, nil)
	if err2 != nil {
		return nil, err2
	}
	if dbType == config.DBOracle {
		// 部分代理/版本可能不允许该语句，失败不影响只读 SQL 已通过 guard 校验的事实。
		_, _ = tx.ExecContext(ctx, "SET TRANSACTION READ ONLY")
	}
	return tx, nil
}

// ExecuteQuery 执行一条 SQL 查询。只读数据源会先经过 guard.ValidateReadOnlySQL 校验，
// 并在只读事务中执行；结果最多读取 limit+1 行以判断是否截断。
func (m *Manager) ExecuteQuery(ctx context.Context, sourceID, rawSQL string, maxRowsOverride int, channel string) (*QueryResult, error) {
	start := time.Now()
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(rawSQL) == "" {
		err := errors.New("SQL 语句不能为空")
		m.recordAudit(channel, "execute_sql", sourceID, rawSQL, start, 0, "error", err)
		return nil, err
	}

	ds, err := m.resolveSource(sourceID)
	if err != nil {
		m.recordAudit(channel, "execute_sql", sourceID, rawSQL, start, 0, "error", err)
		return nil, err
	}

	sqlText := strings.TrimSpace(rawSQL)
	if ds.ReadOnly {
		cleaned, verr := guard.ValidateReadOnlySQL(rawSQL)
		if verr != nil {
			werr := fmt.Errorf("SQL 被只读保护拦截: %w", verr)
			m.recordAudit(channel, "execute_sql", ds.ID, rawSQL, start, 0, "blocked", werr)
			return nil, werr
		}
		sqlText = cleaned
	}

	// 数据源 MaxRows 是硬上限，maxRowsOverride 只能收紧不能突破。
	limit := ds.MaxRows
	if limit <= 0 {
		limit = defaultMaxRows
	}
	if limit > maxRowsHardLimit {
		limit = maxRowsHardLimit
	}
	if maxRowsOverride > 0 && maxRowsOverride < limit {
		limit = maxRowsOverride
	}

	ctx, cancel := context.WithTimeout(ctx, timeoutDuration(ds))
	defer cancel()

	db, err := m.getPool(ds)
	if err != nil {
		m.recordAudit(channel, "execute_sql", ds.ID, sqlText, start, 0, "error", err)
		return nil, err
	}

	var queryer rowsQueryer = db
	if ds.ReadOnly {
		tx, txErr := beginReadOnlyTx(ctx, db, ds.Type)
		if txErr != nil {
			werr := fmt.Errorf("开启只读事务失败: %w", txErr)
			m.recordAudit(channel, "execute_sql", ds.ID, sqlText, start, 0, "error", werr)
			return nil, werr
		}
		defer func() { _ = tx.Rollback() }()
		queryer = tx
	}

	rows, err := queryer.QueryContext(ctx, sqlText)
	if err != nil {
		werr := fmt.Errorf("执行查询失败: %w", err)
		m.recordAudit(channel, "execute_sql", ds.ID, sqlText, start, 0, "error", werr)
		return nil, werr
	}
	defer rows.Close()

	columns, err := rows.Columns()
	if err != nil {
		werr := fmt.Errorf("读取结果集列信息失败: %w", err)
		m.recordAudit(channel, "execute_sql", ds.ID, sqlText, start, 0, "error", werr)
		return nil, werr
	}
	if columns == nil {
		columns = []string{}
	}
	columns = uniqueColumnNames(columns)

	resultRows := make([]map[string]any, 0)
	truncated := false
	reasons := make([]string, 0, 2)
	addReason := func(reason string) {
		if reason == "" {
			return
		}
		for _, existing := range reasons {
			if existing == reason {
				return
			}
		}
		reasons = append(reasons, reason)
	}

	// 复用扫描缓冲，避免每行重复分配。
	values := make([]any, len(columns))
	targets := make([]any, len(columns))
	for i := range values {
		targets[i] = &values[i]
	}
	totalBytes := 0

	for rows.Next() {
		if len(resultRows) >= limit {
			truncated = true
			addReason(fmt.Sprintf("结果行数超过上限 %d，已截断", limit))
			break
		}
		for i := range values {
			values[i] = nil
		}
		if err := rows.Scan(targets...); err != nil {
			werr := fmt.Errorf("读取结果集失败: %w", err)
			m.recordAudit(channel, "execute_sql", ds.ID, sqlText, start, 0, "error", werr)
			return nil, werr
		}
		row := make(map[string]any, len(columns))
		for i, col := range columns {
			val := normalizeValue(values[i])
			if s, ok := val.(string); ok && len(s) > maxFieldBytes {
				val = truncateStringValue(s, maxFieldBytes)
				truncated = true
				addReason(fmt.Sprintf("字段值超过 %d 字节，已截断", maxFieldBytes))
			}
			row[col] = val
		}
		rowBytes, _ := json.Marshal(row)
		if totalBytes+len(rowBytes) > maxResultBytes {
			truncated = true
			addReason(fmt.Sprintf("返回结果超过 %d 字节，已截断", maxResultBytes))
			break
		}
		totalBytes += len(rowBytes)
		resultRows = append(resultRows, row)
	}
	if err := rows.Err(); err != nil {
		werr := fmt.Errorf("遍历结果集失败: %w", err)
		m.recordAudit(channel, "execute_sql", ds.ID, sqlText, start, 0, "error", werr)
		return nil, werr
	}

	result := &QueryResult{
		SourceID:         ds.ID,
		Columns:          columns,
		Rows:             resultRows,
		RowCount:         len(resultRows),
		Truncated:        truncated,
		TruncationReason: strings.Join(reasons, "；"),
		DurationMs:       time.Since(start).Milliseconds(),
	}
	m.recordAudit(channel, "execute_sql", ds.ID, sqlText, start, len(resultRows), "ok", nil)
	return result, nil
}

// uniqueColumnNames 为重复列名（含大小写别名冲突）生成唯一键，避免 row map 覆盖。
func uniqueColumnNames(columns []string) []string {
	if len(columns) == 0 {
		return []string{}
	}
	out := make([]string, len(columns))
	used := make(map[string]struct{}, len(columns))
	for i, col := range columns {
		name := col
		if name == "" {
			name = "column"
		}
		key := strings.ToLower(name)
		if _, exists := used[key]; !exists {
			out[i] = name
			used[key] = struct{}{}
			continue
		}
		for n := 2; ; n++ {
			candidate := fmt.Sprintf("%s_%d", name, n)
			candidateKey := strings.ToLower(candidate)
			if _, exists := used[candidateKey]; !exists {
				out[i] = candidate
				used[candidateKey] = struct{}{}
				break
			}
		}
	}
	return out
}

// truncateStringValue 将超长字符串截断到 maxBytes 内，并尽量保持 UTF-8 有效。
func truncateStringValue(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	const suffix = "...[truncated]"
	if maxBytes <= len(suffix) {
		cut := maxBytes
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		return s[:cut]
	}
	cut := maxBytes - len(suffix)
	for cut > 0 && cut < len(s) && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + suffix
}

// normalizeValue 将驱动返回值转换为可安全 json.Marshal 的值。
func normalizeValue(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case []byte:
		return string(x)
	case sql.RawBytes:
		return string(x)
	case time.Time:
		return x.Format(time.RFC3339Nano)
	case sql.NullString:
		if x.Valid {
			return x.String
		}
		return nil
	case sql.NullInt64:
		if x.Valid {
			return x.Int64
		}
		return nil
	case sql.NullInt32:
		if x.Valid {
			return x.Int32
		}
		return nil
	case sql.NullInt16:
		if x.Valid {
			return x.Int16
		}
		return nil
	case sql.NullByte:
		if x.Valid {
			return x.Byte
		}
		return nil
	case sql.NullFloat64:
		if x.Valid {
			return normalizeFloat(x.Float64)
		}
		return nil
	case sql.NullBool:
		if x.Valid {
			return x.Bool
		}
		return nil
	case sql.NullTime:
		if x.Valid {
			return x.Time.Format(time.RFC3339Nano)
		}
		return nil
	case float64:
		return normalizeFloat(x)
	case float32:
		return normalizeFloat(float64(x))
	case json.Number:
		return x.String()
	case string, bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return x
	default:
		// 未知类型：优先原样返回（可 json.Marshal），否则退化为字符串。
		if _, err := json.Marshal(x); err == nil {
			return x
		}
		return fmt.Sprint(x)
	}
}

func normalizeFloat(f float64) any {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return fmt.Sprint(f)
	}
	return f
}

// SearchObjects 检索数据库对象：tableName 为空时列出表/视图（mode=list），
// 否则描述指定表的列、主键、索引信息（mode=describe）。
func (m *Manager) SearchObjects(ctx context.Context, sourceID, pattern, tableName string, limit int, channel string) (*SearchResult, error) {
	start := time.Now()
	if ctx == nil {
		ctx = context.Background()
	}

	ds, err := m.resolveSource(sourceID)
	if err != nil {
		m.recordAudit(channel, "search_objects", sourceID, "", start, 0, "error", err)
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, timeoutDuration(ds))
	defer cancel()

	db, err := m.getPool(ds)
	if err != nil {
		m.recordAudit(channel, "search_objects", ds.ID, "", start, 0, "error", err)
		return nil, err
	}

	tableName = strings.TrimSpace(tableName)
	pattern = strings.TrimSpace(pattern)
	if limit <= 0 {
		limit = 100
	}
	if limit > 1000 {
		limit = 1000
	}

	if tableName != "" {
		detail, query, derr := describeTable(ctx, db, ds, tableName)
		if derr != nil {
			werr := fmt.Errorf("查询表结构失败: %w", derr)
			m.recordAudit(channel, "search_objects", ds.ID, query, start, 0, "error", werr)
			return nil, werr
		}
		if detail.Columns == nil {
			detail.Columns = []ColumnInfo{}
		}
		if detail.PrimaryKey == nil {
			detail.PrimaryKey = []string{}
		}
		if detail.Indexes == nil {
			detail.Indexes = []IndexInfo{}
		}
		populateForeignKeys(ctx, db, ds, detail)
		result := &SearchResult{
			SourceID:   ds.ID,
			Mode:       "describe",
			Detail:     detail,
			DurationMs: time.Since(start).Milliseconds(),
		}
		m.recordAudit(channel, "search_objects", ds.ID, query, start, len(detail.Columns), "ok", nil)
		return result, nil
	}

	objects, query, lerr := listObjects(ctx, db, ds, pattern, limit)
	if lerr != nil {
		werr := fmt.Errorf("查询数据对象失败: %w", lerr)
		m.recordAudit(channel, "search_objects", ds.ID, query, start, 0, "error", werr)
		return nil, werr
	}
	if objects == nil {
		objects = []ObjectItem{}
	}
	result := &SearchResult{
		SourceID:   ds.ID,
		Mode:       "list",
		Objects:    objects,
		DurationMs: time.Since(start).Milliseconds(),
	}
	m.recordAudit(channel, "search_objects", ds.ID, query, start, len(objects), "ok", nil)
	return result, nil
}

func (m *Manager) recordAudit(channel, tool, sourceID, sqlText string, start time.Time, rowCount int, status string, err error) {
	if m == nil || m.auditor == nil {
		return
	}
	entry := audit.Entry{
		Channel:    channel,
		Tool:       tool,
		SourceID:   sourceID,
		SQL:        sqlText,
		DurationMs: time.Since(start).Milliseconds(),
		RowCount:   rowCount,
		Status:     status,
	}
	if err != nil {
		entry.Error = err.Error()
	}
	m.auditor.Record(entry)
}

// ---------------------------------------------------------------------------
// 元数据检索：list / describe 分数据库方言实现
// ---------------------------------------------------------------------------

func buildLikePattern(pattern string) string {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return "%"
	}
	if strings.ContainsAny(pattern, "%_") {
		return pattern
	}
	return "%" + pattern + "%"
}

func describeTable(ctx context.Context, db *sql.DB, ds config.DataSourceConfig, tableName string) (*TableDetail, string, error) {
	switch ds.Type {
	case config.DBOracle:
		return describeOracle(ctx, db, ds, tableName)
	case config.DBPostgres:
		return describePostgres(ctx, db, tableName)
	case config.DBMySQL:
		return describeMySQL(ctx, db, tableName)
	case config.DBSQLServer:
		return describeSQLServer(ctx, db, tableName)
	case config.DBSQLite:
		return describeSQLite(ctx, db, tableName)
	default:
		return nil, "", fmt.Errorf("不支持的数据库类型: %q", ds.Type)
	}
}

func listObjects(ctx context.Context, db *sql.DB, ds config.DataSourceConfig, pattern string, limit int) ([]ObjectItem, string, error) {
	switch ds.Type {
	case config.DBOracle:
		return listOracle(ctx, db, pattern, limit)
	case config.DBPostgres:
		return listPostgres(ctx, db, pattern, limit)
	case config.DBMySQL:
		return listMySQL(ctx, db, pattern, limit)
	case config.DBSQLServer:
		return listSQLServer(ctx, db, pattern, limit)
	case config.DBSQLite:
		return listSQLite(ctx, db, pattern, limit)
	default:
		return nil, "", fmt.Errorf("不支持的数据库类型: %q", ds.Type)
	}
}

func scanObjectItems(rows *sql.Rows) ([]ObjectItem, error) {
	items := make([]ObjectItem, 0)
	for rows.Next() {
		var schema, name, objType, comment sql.NullString
		if err := rows.Scan(&schema, &name, &objType, &comment); err != nil {
			return nil, err
		}
		items = append(items, ObjectItem{
			Schema:  schema.String,
			Name:    name.String,
			Type:    strings.ToUpper(objType.String),
			Comment: comment.String,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}

// ---- SQLite ----

func listSQLite(ctx context.Context, db *sql.DB, pattern string, limit int) ([]ObjectItem, string, error) {
	like := buildLikePattern(pattern)
	query := `SELECT 'main' AS schema_name,
       name,
       CASE WHEN type = 'view' THEN 'VIEW' ELSE 'TABLE' END AS object_type,
       CAST(NULL AS TEXT) AS object_comment
FROM sqlite_master
WHERE type IN ('table', 'view')
  AND name NOT LIKE 'sqlite_%'
  AND LOWER(name) LIKE LOWER(?)
ORDER BY name
LIMIT ?`
	rows, err := db.QueryContext(ctx, query, like, limit)
	if err != nil {
		return nil, query, err
	}
	defer rows.Close()
	items, err := scanObjectItems(rows)
	if err != nil {
		return nil, query, err
	}
	return items, query, nil
}

func describeSQLite(ctx context.Context, db *sql.DB, tableName string) (*TableDetail, string, error) {
	lookup := `SELECT type, name FROM sqlite_master WHERE type IN ('table', 'view') AND LOWER(name) = LOWER(?) LIMIT 1`
	var objType, actualName string
	err := db.QueryRowContext(ctx, lookup, tableName).Scan(&objType, &actualName)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, lookup, fmt.Errorf("表或视图 %q 不存在", tableName)
	}
	if err != nil {
		return nil, lookup, err
	}

	detail := &TableDetail{
		Schema:     "main",
		Name:       actualName,
		Type:       strings.ToUpper(objType),
		Columns:    []ColumnInfo{},
		PrimaryKey: []string{},
		Indexes:    []IndexInfo{},
	}

	colQuery := `SELECT name, type, "notnull", dflt_value, pk FROM pragma_table_info(?) ORDER BY cid`
	colRows, err := db.QueryContext(ctx, colQuery, actualName)
	if err != nil {
		return nil, colQuery, err
	}
	type pkCol struct {
		name  string
		order int64
	}
	pks := make([]pkCol, 0)
	for colRows.Next() {
		var name, dataType string
		var notNull int64
		var dflt sql.NullString
		var pk int64
		if err := colRows.Scan(&name, &dataType, &notNull, &dflt, &pk); err != nil {
			colRows.Close()
			return nil, colQuery, err
		}
		col := ColumnInfo{
			Name:         name,
			DataType:     dataType,
			Nullable:     notNull == 0 && pk == 0,
			IsPrimaryKey: pk > 0,
		}
		if dflt.Valid {
			col.DefaultValue = dflt.String
		}
		detail.Columns = append(detail.Columns, col)
		if pk > 0 {
			pks = append(pks, pkCol{name: name, order: pk})
		}
	}
	if err := colRows.Err(); err != nil {
		colRows.Close()
		return nil, colQuery, err
	}
	colRows.Close()

	sort.Slice(pks, func(i, j int) bool { return pks[i].order < pks[j].order })
	for _, p := range pks {
		detail.PrimaryKey = append(detail.PrimaryKey, p.name)
	}

	// 先收集索引列表并关闭结果集，再逐个查询索引列（SQLite 连接池为单连接，不能嵌套查询）。
	idxQuery := `SELECT name, "unique" FROM pragma_index_list(?) ORDER BY seq`
	idxRows, err := db.QueryContext(ctx, idxQuery, actualName)
	if err != nil {
		return nil, idxQuery, err
	}
	type idxMeta struct {
		name   string
		unique bool
	}
	metas := make([]idxMeta, 0)
	for idxRows.Next() {
		var name string
		var unique int64
		if err := idxRows.Scan(&name, &unique); err != nil {
			idxRows.Close()
			return nil, idxQuery, err
		}
		metas = append(metas, idxMeta{name: name, unique: unique != 0})
	}
	if err := idxRows.Err(); err != nil {
		idxRows.Close()
		return nil, idxQuery, err
	}
	idxRows.Close()

	for _, meta := range metas {
		infoQuery := `SELECT name FROM pragma_index_info(?) ORDER BY seqno`
		infoRows, err := db.QueryContext(ctx, infoQuery, meta.name)
		if err != nil {
			return nil, infoQuery, err
		}
		cols := make([]string, 0)
		for infoRows.Next() {
			var colName sql.NullString
			if err := infoRows.Scan(&colName); err != nil {
				infoRows.Close()
				return nil, infoQuery, err
			}
			if colName.Valid {
				cols = append(cols, colName.String)
			}
		}
		if err := infoRows.Err(); err != nil {
			infoRows.Close()
			return nil, infoQuery, err
		}
		infoRows.Close()
		detail.Indexes = append(detail.Indexes, IndexInfo{
			Name:    meta.name,
			Unique:  meta.unique,
			Columns: cols,
		})
	}

	return detail, colQuery, nil
}

// ---- Oracle ----

func listOracle(ctx context.Context, db *sql.DB, pattern string, limit int) ([]ObjectItem, string, error) {
	like := buildLikePattern(pattern)
	query := `SELECT schema_name, object_name, object_type, object_comment FROM (
    SELECT schema_name, object_name, object_type, object_comment FROM (
        SELECT USER AS schema_name,
               t.table_name AS object_name,
               'TABLE' AS object_type,
               tc.comments AS object_comment
        FROM user_tables t
        LEFT JOIN user_tab_comments tc
          ON tc.table_name = t.table_name AND tc.table_type = 'TABLE'
        WHERE UPPER(t.table_name) LIKE UPPER(:1)
        UNION ALL
        SELECT USER AS schema_name,
               v.view_name AS object_name,
               'VIEW' AS object_type,
               vc.comments AS object_comment
        FROM user_views v
        LEFT JOIN user_tab_comments vc
          ON vc.table_name = v.view_name AND vc.table_type = 'VIEW'
        WHERE UPPER(v.view_name) LIKE UPPER(:2)
    )
    ORDER BY object_name
) WHERE ROWNUM <= :3`
	rows, err := db.QueryContext(ctx, query, like, like, limit)
	if err != nil {
		return nil, query, err
	}
	defer rows.Close()
	items, err := scanObjectItems(rows)
	if err != nil {
		return nil, query, err
	}
	return items, query, nil
}

func describeOracle(ctx context.Context, db *sql.DB, ds config.DataSourceConfig, tableName string) (*TableDetail, string, error) {
	lookup := `SELECT 'TABLE' AS object_type, t.table_name AS object_name, tc.comments AS object_comment
FROM user_tables t
LEFT JOIN user_tab_comments tc ON tc.table_name = t.table_name AND tc.table_type = 'TABLE'
WHERE t.table_name = UPPER(:1)
UNION ALL
SELECT 'VIEW' AS object_type, v.view_name AS object_name, vc.comments AS object_comment
FROM user_views v
LEFT JOIN user_tab_comments vc ON vc.table_name = v.view_name AND vc.table_type = 'VIEW'
WHERE v.view_name = UPPER(:2)`
	var objType, actualName string
	var comment sql.NullString
	err := db.QueryRowContext(ctx, lookup, tableName, tableName).Scan(&objType, &actualName, &comment)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, lookup, fmt.Errorf("表或视图 %q 不存在", tableName)
	}
	if err != nil {
		return nil, lookup, err
	}

	detail := &TableDetail{
		Schema:     strings.ToUpper(ds.Username),
		Name:       actualName,
		Type:       strings.ToUpper(objType),
		Comment:    comment.String,
		Columns:    []ColumnInfo{},
		PrimaryKey: []string{},
		Indexes:    []IndexInfo{},
	}

	colQuery := `SELECT c.column_name, c.data_type, c.data_length, c.data_precision, c.data_scale,
       c.nullable, c.data_default, cc.comments
FROM user_tab_columns c
LEFT JOIN user_col_comments cc
  ON cc.table_name = c.table_name AND cc.column_name = c.column_name
WHERE c.table_name = :1
ORDER BY c.column_id`
	colRows, err := db.QueryContext(ctx, colQuery, actualName)
	if err != nil {
		return nil, colQuery, err
	}
	for colRows.Next() {
		var name, dataType, nullable string
		var dataLength, dataPrecision, dataScale sql.NullInt64
		var dataDefault, colComment sql.NullString
		if err := colRows.Scan(&name, &dataType, &dataLength, &dataPrecision, &dataScale, &nullable, &dataDefault, &colComment); err != nil {
			colRows.Close()
			return nil, colQuery, err
		}
		col := ColumnInfo{
			Name:         name,
			DataType:     formatOracleType(dataType, dataLength, dataPrecision, dataScale),
			Nullable:     strings.EqualFold(nullable, "Y"),
			IsPrimaryKey: false,
		}
		if dataDefault.Valid {
			col.DefaultValue = dataDefault.String
		}
		if colComment.Valid {
			col.Comment = colComment.String
		}
		detail.Columns = append(detail.Columns, col)
	}
	if err := colRows.Err(); err != nil {
		colRows.Close()
		return nil, colQuery, err
	}
	colRows.Close()

	pkQuery := `SELECT cc.column_name
FROM user_constraints c
JOIN user_cons_columns cc
  ON c.constraint_name = cc.constraint_name AND c.table_name = cc.table_name
WHERE c.table_name = :1 AND c.constraint_type = 'P'
ORDER BY cc.position`
	pkRows, err := db.QueryContext(ctx, pkQuery, actualName)
	if err != nil {
		return nil, pkQuery, err
	}
	for pkRows.Next() {
		var name string
		if err := pkRows.Scan(&name); err != nil {
			pkRows.Close()
			return nil, pkQuery, err
		}
		detail.PrimaryKey = append(detail.PrimaryKey, name)
	}
	if err := pkRows.Err(); err != nil {
		pkRows.Close()
		return nil, pkQuery, err
	}
	pkRows.Close()
	markPrimaryKeyColumns(detail)

	idxQuery := `SELECT i.index_name, i.uniqueness, ic.column_name
FROM user_indexes i
JOIN user_ind_columns ic
  ON i.index_name = ic.index_name AND i.table_name = ic.table_name
WHERE i.table_name = :1
ORDER BY i.index_name, ic.column_position`
	idxRows, err := db.QueryContext(ctx, idxQuery, actualName)
	if err != nil {
		return nil, idxQuery, err
	}
	detail.Indexes, err = scanGroupedIndexes(idxRows)
	if err != nil {
		idxRows.Close()
		return nil, idxQuery, err
	}
	idxRows.Close()

	return detail, colQuery, nil
}

func formatOracleType(dataType string, length, precision, scale sql.NullInt64) string {
	switch strings.ToUpper(dataType) {
	case "CHAR", "VARCHAR2", "NCHAR", "NVARCHAR2":
		if length.Valid && length.Int64 > 0 {
			return fmt.Sprintf("%s(%d)", dataType, length.Int64)
		}
	case "NUMBER", "NUMERIC", "DECIMAL":
		if precision.Valid && precision.Int64 > 0 {
			if scale.Valid && scale.Int64 != 0 {
				return fmt.Sprintf("%s(%d,%d)", dataType, precision.Int64, scale.Int64)
			}
			return fmt.Sprintf("%s(%d)", dataType, precision.Int64)
		}
	}
	return dataType
}

// ---- PostgreSQL ----

func listPostgres(ctx context.Context, db *sql.DB, pattern string, limit int) ([]ObjectItem, string, error) {
	like := buildLikePattern(pattern)
	query := `SELECT t.table_schema,
       t.table_name,
       CASE WHEN t.table_type = 'VIEW' THEN 'VIEW' ELSE 'TABLE' END AS object_type,
       obj_description((quote_ident(t.table_schema) || '.' || quote_ident(t.table_name))::regclass, 'pg_class') AS object_comment
FROM information_schema.tables t
WHERE t.table_schema NOT IN ('pg_catalog', 'information_schema')
  AND t.table_type IN ('BASE TABLE', 'VIEW')
  AND t.table_name ILIKE $1
ORDER BY t.table_schema, t.table_name
LIMIT $2`
	rows, err := db.QueryContext(ctx, query, like, limit)
	if err != nil {
		return nil, query, err
	}
	defer rows.Close()
	items, err := scanObjectItems(rows)
	if err != nil {
		return nil, query, err
	}
	return items, query, nil
}

func describePostgres(ctx context.Context, db *sql.DB, tableName string) (*TableDetail, string, error) {
	lookup := `SELECT t.table_schema,
       CASE WHEN t.table_type = 'VIEW' THEN 'VIEW' ELSE 'TABLE' END AS object_type,
       t.table_name,
       obj_description((quote_ident(t.table_schema) || '.' || quote_ident(t.table_name))::regclass, 'pg_class') AS object_comment
FROM information_schema.tables t
WHERE t.table_schema = current_schema()
  AND t.table_name = $1
  AND t.table_type IN ('BASE TABLE', 'VIEW')`
	var schema, objType, actualName string
	var comment sql.NullString
	err := db.QueryRowContext(ctx, lookup, tableName).Scan(&schema, &objType, &actualName, &comment)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, lookup, fmt.Errorf("表或视图 %q 不存在", tableName)
	}
	if err != nil {
		return nil, lookup, err
	}

	detail := &TableDetail{
		Schema:     schema,
		Name:       actualName,
		Type:       strings.ToUpper(objType),
		Comment:    comment.String,
		Columns:    []ColumnInfo{},
		PrimaryKey: []string{},
		Indexes:    []IndexInfo{},
	}

	colQuery := `SELECT column_name, data_type, character_maximum_length, numeric_precision, numeric_scale,
       is_nullable, column_default,
       col_description((quote_ident(table_schema) || '.' || quote_ident(table_name))::regclass, ordinal_position)
FROM information_schema.columns
WHERE table_schema = $1 AND table_name = $2
ORDER BY ordinal_position`
	colRows, err := db.QueryContext(ctx, colQuery, schema, actualName)
	if err != nil {
		return nil, colQuery, err
	}
	for colRows.Next() {
		var name, dataType, isNullable string
		var charMax, numPrec, numScale sql.NullInt64
		var colDefault, colComment sql.NullString
		if err := colRows.Scan(&name, &dataType, &charMax, &numPrec, &numScale, &isNullable, &colDefault, &colComment); err != nil {
			colRows.Close()
			return nil, colQuery, err
		}
		col := ColumnInfo{
			Name:     name,
			DataType: formatPostgresType(dataType, charMax, numPrec, numScale),
			Nullable: strings.EqualFold(isNullable, "YES"),
		}
		if colDefault.Valid {
			col.DefaultValue = colDefault.String
		}
		if colComment.Valid {
			col.Comment = colComment.String
		}
		detail.Columns = append(detail.Columns, col)
	}
	if err := colRows.Err(); err != nil {
		colRows.Close()
		return nil, colQuery, err
	}
	colRows.Close()

	pkQuery := `SELECT kcu.column_name
FROM information_schema.table_constraints tc
JOIN information_schema.key_column_usage kcu
  ON tc.constraint_name = kcu.constraint_name
 AND tc.table_schema = kcu.table_schema
 AND tc.table_name = kcu.table_name
WHERE tc.table_schema = $1
  AND tc.table_name = $2
  AND tc.constraint_type = 'PRIMARY KEY'
ORDER BY kcu.ordinal_position`
	pkRows, err := db.QueryContext(ctx, pkQuery, schema, actualName)
	if err != nil {
		return nil, pkQuery, err
	}
	for pkRows.Next() {
		var name string
		if err := pkRows.Scan(&name); err != nil {
			pkRows.Close()
			return nil, pkQuery, err
		}
		detail.PrimaryKey = append(detail.PrimaryKey, name)
	}
	if err := pkRows.Err(); err != nil {
		pkRows.Close()
		return nil, pkQuery, err
	}
	pkRows.Close()
	markPrimaryKeyColumns(detail)

	idxQuery := `SELECT indexname, indexdef
FROM pg_indexes
WHERE schemaname = $1 AND tablename = $2
ORDER BY indexname`
	idxRows, err := db.QueryContext(ctx, idxQuery, schema, actualName)
	if err != nil {
		return nil, idxQuery, err
	}
	for idxRows.Next() {
		var name, def string
		if err := idxRows.Scan(&name, &def); err != nil {
			idxRows.Close()
			return nil, idxQuery, err
		}
		unique, cols := parsePostgresIndexDef(def)
		detail.Indexes = append(detail.Indexes, IndexInfo{Name: name, Unique: unique, Columns: cols})
	}
	if err := idxRows.Err(); err != nil {
		idxRows.Close()
		return nil, idxQuery, err
	}
	idxRows.Close()

	return detail, colQuery, nil
}

func formatPostgresType(dataType string, charMax, numPrec, numScale sql.NullInt64) string {
	switch strings.ToLower(dataType) {
	case "character varying", "character", "bit", "bit varying":
		if charMax.Valid && charMax.Int64 > 0 {
			return fmt.Sprintf("%s(%d)", dataType, charMax.Int64)
		}
	case "numeric", "decimal":
		if numPrec.Valid && numPrec.Int64 > 0 {
			if numScale.Valid {
				return fmt.Sprintf("%s(%d,%d)", dataType, numPrec.Int64, numScale.Int64)
			}
			return fmt.Sprintf("%s(%d)", dataType, numPrec.Int64)
		}
	}
	return dataType
}

func parsePostgresIndexDef(def string) (unique bool, cols []string) {
	cols = []string{}
	upper := strings.ToUpper(def)
	unique = strings.Contains(upper, "UNIQUE INDEX")
	start := strings.Index(def, "(")
	end := strings.LastIndex(def, ")")
	if start < 0 || end <= start {
		return unique, cols
	}
	inner := def[start+1 : end]
	for _, rawPart := range splitTopLevelComma(inner) {
		part := strings.TrimSpace(rawPart)
		if part == "" {
			continue
		}
		partUpper := strings.ToUpper(part)
		for _, suffix := range []string{" NULLS FIRST", " NULLS LAST", " DESC", " ASC"} {
			if strings.HasSuffix(partUpper, suffix) {
				part = strings.TrimSpace(part[:len(part)-len(suffix)])
				partUpper = strings.ToUpper(part)
			}
		}
		if len(part) >= 2 && strings.HasPrefix(part, `"`) && strings.HasSuffix(part, `"`) {
			part = strings.ReplaceAll(part[1:len(part)-1], `""`, `"`)
		} else if idx := strings.Index(part, " "); idx > 0 {
			// 去掉 opclass 等后缀（如 col text_pattern_ops）。
			part = part[:idx]
		}
		if part != "" {
			cols = append(cols, part)
		}
	}
	return unique, cols
}

func splitTopLevelComma(s string) []string {
	parts := make([]string, 0)
	depth := 0
	start := 0
	inQuote := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '"' {
			inQuote = !inQuote
			continue
		}
		if inQuote {
			continue
		}
		switch c {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				parts = append(parts, s[start:i])
				start = i + 1
			}
		}
	}
	parts = append(parts, s[start:])
	return parts
}

// ---- MySQL ----

func listMySQL(ctx context.Context, db *sql.DB, pattern string, limit int) ([]ObjectItem, string, error) {
	like := buildLikePattern(pattern)
	query := `SELECT table_schema,
       table_name,
       CASE WHEN table_type = 'VIEW' THEN 'VIEW' ELSE 'TABLE' END AS object_type,
       table_comment
FROM information_schema.tables
WHERE table_schema = DATABASE()
  AND table_type IN ('BASE TABLE', 'VIEW')
  AND LOWER(table_name) LIKE LOWER(?)
ORDER BY table_name
LIMIT ?`
	rows, err := db.QueryContext(ctx, query, like, limit)
	if err != nil {
		return nil, query, err
	}
	defer rows.Close()
	items, err := scanObjectItems(rows)
	if err != nil {
		return nil, query, err
	}
	return items, query, nil
}

func describeMySQL(ctx context.Context, db *sql.DB, tableName string) (*TableDetail, string, error) {
	lookup := `SELECT table_schema,
       CASE WHEN table_type = 'VIEW' THEN 'VIEW' ELSE 'TABLE' END AS object_type,
       table_name,
       table_comment
FROM information_schema.tables
WHERE table_schema = DATABASE() AND table_name = ?`
	var schema, objType, actualName string
	var comment sql.NullString
	err := db.QueryRowContext(ctx, lookup, tableName).Scan(&schema, &objType, &actualName, &comment)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, lookup, fmt.Errorf("表或视图 %q 不存在", tableName)
	}
	if err != nil {
		return nil, lookup, err
	}

	detail := &TableDetail{
		Schema:     schema,
		Name:       actualName,
		Type:       strings.ToUpper(objType),
		Comment:    comment.String,
		Columns:    []ColumnInfo{},
		PrimaryKey: []string{},
		Indexes:    []IndexInfo{},
	}

	colQuery := `SELECT column_name, column_type, is_nullable, column_default, column_comment, column_key
FROM information_schema.columns
WHERE table_schema = ? AND table_name = ?
ORDER BY ordinal_position`
	colRows, err := db.QueryContext(ctx, colQuery, schema, actualName)
	if err != nil {
		return nil, colQuery, err
	}
	for colRows.Next() {
		var name, columnType, isNullable string
		var colDefault, colComment, colKey sql.NullString
		if err := colRows.Scan(&name, &columnType, &isNullable, &colDefault, &colComment, &colKey); err != nil {
			colRows.Close()
			return nil, colQuery, err
		}
		col := ColumnInfo{
			Name:         name,
			DataType:     columnType,
			Nullable:     strings.EqualFold(isNullable, "YES"),
			IsPrimaryKey: strings.EqualFold(colKey.String, "PRI"),
		}
		if colDefault.Valid {
			col.DefaultValue = colDefault.String
		}
		if colComment.Valid {
			col.Comment = colComment.String
		}
		detail.Columns = append(detail.Columns, col)
	}
	if err := colRows.Err(); err != nil {
		colRows.Close()
		return nil, colQuery, err
	}
	colRows.Close()

	pkQuery := `SELECT column_name
FROM information_schema.key_column_usage
WHERE table_schema = ? AND table_name = ? AND constraint_name = 'PRIMARY'
ORDER BY ordinal_position`
	pkRows, err := db.QueryContext(ctx, pkQuery, schema, actualName)
	if err != nil {
		return nil, pkQuery, err
	}
	for pkRows.Next() {
		var name string
		if err := pkRows.Scan(&name); err != nil {
			pkRows.Close()
			return nil, pkQuery, err
		}
		detail.PrimaryKey = append(detail.PrimaryKey, name)
	}
	if err := pkRows.Err(); err != nil {
		pkRows.Close()
		return nil, pkQuery, err
	}
	pkRows.Close()
	markPrimaryKeyColumns(detail)

	idxQuery := `SELECT index_name, CASE WHEN non_unique = 0 THEN 1 ELSE 0 END AS is_unique, column_name
FROM information_schema.statistics
WHERE table_schema = ? AND table_name = ?
ORDER BY index_name, seq_in_index`
	idxRows, err := db.QueryContext(ctx, idxQuery, schema, actualName)
	if err != nil {
		return nil, idxQuery, err
	}
	detail.Indexes, err = scanGroupedIndexes(idxRows)
	if err != nil {
		idxRows.Close()
		return nil, idxQuery, err
	}
	idxRows.Close()

	return detail, colQuery, nil
}

// ---- SQL Server ----

func listSQLServer(ctx context.Context, db *sql.DB, pattern string, limit int) ([]ObjectItem, string, error) {
	like := buildLikePattern(pattern)
	query := `SELECT TOP (@p2) TABLE_SCHEMA,
       TABLE_NAME,
       CASE WHEN TABLE_TYPE = 'VIEW' THEN 'VIEW' ELSE 'TABLE' END AS object_type,
       CAST(NULL AS NVARCHAR(MAX)) AS object_comment
FROM INFORMATION_SCHEMA.TABLES
WHERE TABLE_SCHEMA = SCHEMA_NAME()
  AND TABLE_TYPE IN ('BASE TABLE', 'VIEW')
  AND LOWER(TABLE_NAME) LIKE LOWER(@p1)
ORDER BY TABLE_NAME`
	rows, err := db.QueryContext(ctx, query, like, limit)
	if err != nil {
		return nil, query, err
	}
	defer rows.Close()
	items, err := scanObjectItems(rows)
	if err != nil {
		return nil, query, err
	}
	return items, query, nil
}

func describeSQLServer(ctx context.Context, db *sql.DB, tableName string) (*TableDetail, string, error) {
	lookup := `SELECT TABLE_SCHEMA,
       CASE WHEN TABLE_TYPE = 'VIEW' THEN 'VIEW' ELSE 'TABLE' END AS object_type,
       TABLE_NAME
FROM INFORMATION_SCHEMA.TABLES
WHERE TABLE_SCHEMA = SCHEMA_NAME() AND TABLE_NAME = @p1`
	var schema, objType, actualName string
	err := db.QueryRowContext(ctx, lookup, tableName).Scan(&schema, &objType, &actualName)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, lookup, fmt.Errorf("表或视图 %q 不存在", tableName)
	}
	if err != nil {
		return nil, lookup, err
	}

	detail := &TableDetail{
		Schema:     schema,
		Name:       actualName,
		Type:       strings.ToUpper(objType),
		Columns:    []ColumnInfo{},
		PrimaryKey: []string{},
		Indexes:    []IndexInfo{},
	}

	// 表注释（扩展属性 MS_Description），失败或不存在时忽略。
	commentQuery := `SELECT CAST(ep.value AS NVARCHAR(MAX))
FROM sys.extended_properties ep
WHERE ep.major_id = OBJECT_ID(QUOTENAME(SCHEMA_NAME()) + '.' + QUOTENAME(@p1))
  AND ep.minor_id = 0
  AND ep.name = 'MS_Description'`
	var tableComment sql.NullString
	if err := db.QueryRowContext(ctx, commentQuery, actualName).Scan(&tableComment); err == nil && tableComment.Valid {
		detail.Comment = tableComment.String
	}

	colQuery := `SELECT c.name,
       t.name AS data_type,
       c.max_length,
       c.precision,
       c.scale,
       c.is_nullable,
       dc.definition,
       CAST(ep.value AS NVARCHAR(MAX)) AS column_comment
FROM sys.columns c
JOIN sys.types t ON c.user_type_id = t.user_type_id
LEFT JOIN sys.default_constraints dc
  ON dc.parent_object_id = c.object_id AND dc.parent_column_id = c.column_id
LEFT JOIN sys.extended_properties ep
  ON ep.major_id = c.object_id AND ep.minor_id = c.column_id AND ep.name = 'MS_Description'
WHERE c.object_id = OBJECT_ID(QUOTENAME(SCHEMA_NAME()) + '.' + QUOTENAME(@p1))
ORDER BY c.column_id`
	colRows, err := db.QueryContext(ctx, colQuery, actualName)
	if err != nil {
		return nil, colQuery, err
	}
	for colRows.Next() {
		var name, dataType string
		var maxLength, precision, scale int64
		var isNullable bool
		var colDefault, colComment sql.NullString
		if err := colRows.Scan(&name, &dataType, &maxLength, &precision, &scale, &isNullable, &colDefault, &colComment); err != nil {
			colRows.Close()
			return nil, colQuery, err
		}
		col := ColumnInfo{
			Name:     name,
			DataType: formatSQLServerType(dataType, maxLength, precision, scale),
			Nullable: isNullable,
		}
		if colDefault.Valid {
			col.DefaultValue = colDefault.String
		}
		if colComment.Valid {
			col.Comment = colComment.String
		}
		detail.Columns = append(detail.Columns, col)
	}
	if err := colRows.Err(); err != nil {
		colRows.Close()
		return nil, colQuery, err
	}
	colRows.Close()

	pkQuery := `SELECT col.name
FROM sys.indexes i
JOIN sys.index_columns ic ON i.object_id = ic.object_id AND i.index_id = ic.index_id
JOIN sys.columns col ON ic.object_id = col.object_id AND ic.column_id = col.column_id
WHERE i.object_id = OBJECT_ID(QUOTENAME(SCHEMA_NAME()) + '.' + QUOTENAME(@p1))
  AND i.is_primary_key = 1
ORDER BY ic.key_ordinal`
	pkRows, err := db.QueryContext(ctx, pkQuery, actualName)
	if err != nil {
		return nil, pkQuery, err
	}
	for pkRows.Next() {
		var name string
		if err := pkRows.Scan(&name); err != nil {
			pkRows.Close()
			return nil, pkQuery, err
		}
		detail.PrimaryKey = append(detail.PrimaryKey, name)
	}
	if err := pkRows.Err(); err != nil {
		pkRows.Close()
		return nil, pkQuery, err
	}
	pkRows.Close()
	markPrimaryKeyColumns(detail)

	idxQuery := `SELECT i.name, i.is_unique, col.name
FROM sys.indexes i
JOIN sys.index_columns ic
  ON i.object_id = ic.object_id AND i.index_id = ic.index_id AND ic.is_included_column = 0
JOIN sys.columns col ON ic.object_id = col.object_id AND ic.column_id = col.column_id
WHERE i.object_id = OBJECT_ID(QUOTENAME(SCHEMA_NAME()) + '.' + QUOTENAME(@p1))
  AND i.name IS NOT NULL
  AND i.type > 0
ORDER BY i.name, ic.key_ordinal`
	idxRows, err := db.QueryContext(ctx, idxQuery, actualName)
	if err != nil {
		return nil, idxQuery, err
	}
	detail.Indexes, err = scanGroupedIndexes(idxRows)
	if err != nil {
		idxRows.Close()
		return nil, idxQuery, err
	}
	idxRows.Close()

	return detail, colQuery, nil
}

func formatSQLServerType(dataType string, maxLength, precision, scale int64) string {
	switch strings.ToLower(dataType) {
	case "varchar", "char", "varbinary", "binary":
		if maxLength == -1 {
			return dataType + "(max)"
		}
		if maxLength > 0 {
			return fmt.Sprintf("%s(%d)", dataType, maxLength)
		}
	case "nvarchar", "nchar":
		if maxLength == -1 {
			return dataType + "(max)"
		}
		if maxLength > 0 {
			return fmt.Sprintf("%s(%d)", dataType, maxLength/2)
		}
	case "decimal", "numeric":
		if precision > 0 {
			return fmt.Sprintf("%s(%d,%d)", dataType, precision, scale)
		}
	}
	return dataType
}

// markPrimaryKeyColumns 根据 detail.PrimaryKey 回填列的 IsPrimaryKey 标记。
func markPrimaryKeyColumns(detail *TableDetail) {
	if detail == nil || len(detail.PrimaryKey) == 0 {
		return
	}
	pkSet := make(map[string]bool, len(detail.PrimaryKey))
	for _, name := range detail.PrimaryKey {
		pkSet[strings.ToUpper(name)] = true
	}
	for i := range detail.Columns {
		if pkSet[strings.ToUpper(detail.Columns[i].Name)] {
			detail.Columns[i].IsPrimaryKey = true
		}
	}
}

// scanGroupedIndexes 读取 (index_name, unique_flag, column_name) 三列结果并按索引名分组。
// unique_flag 支持 bool / int64 / sql.NullBool 等驱动返回类型。
func scanGroupedIndexes(rows *sql.Rows) ([]IndexInfo, error) {
	indexes := make([]IndexInfo, 0)
	indexPos := make(map[string]int)

	for rows.Next() {
		var indexName string
		var uniqueVal any
		var columnName sql.NullString
		if err := rows.Scan(&indexName, &uniqueVal, &columnName); err != nil {
			return nil, err
		}
		unique := toBool(uniqueVal)

		pos, ok := indexPos[indexName]
		if !ok {
			pos = len(indexes)
			indexPos[indexName] = pos
			indexes = append(indexes, IndexInfo{Name: indexName, Unique: unique, Columns: []string{}})
		}
		if unique {
			indexes[pos].Unique = true
		}
		if columnName.Valid && columnName.String != "" {
			indexes[pos].Columns = append(indexes[pos].Columns, columnName.String)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return indexes, nil
}

func toBool(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case int64:
		return x != 0
	case int32:
		return x != 0
	case int:
		return x != 0
	case uint64:
		return x != 0
	case []byte:
		s := strings.ToLower(strings.TrimSpace(string(x)))
		return s == "1" || s == "t" || s == "true" || s == "y" || s == "yes" || s == "unique"
	case string:
		s := strings.ToLower(strings.TrimSpace(x))
		return s == "1" || s == "t" || s == "true" || s == "y" || s == "yes" || s == "unique"
	case sql.NullBool:
		return x.Valid && x.Bool
	case sql.NullInt64:
		return x.Valid && x.Int64 != 0
	default:
		return false
	}
}
