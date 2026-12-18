package config

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

type DBType string

const (
	DBOracle    DBType = "oracle"
	DBPostgres  DBType = "postgres"
	DBMySQL     DBType = "mysql"
	DBSQLServer DBType = "sqlserver"
	DBSQLite    DBType = "sqlite"
)

type AccessToken struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Hash       string   `json:"hash"`
	Token      string   `json:"token,omitempty"`
	SourceIDs  []string `json:"sourceIds,omitempty"`
	AllSources bool     `json:"allSources,omitempty"`
}

type ServerConfig struct {
	Host              string        `json:"host"`
	Port              int           `json:"port"`
	AuthToken         string        `json:"authToken,omitempty"`
	AdminUsername     string        `json:"adminUsername,omitempty"`
	AdminPasswordHash string        `json:"adminPasswordHash,omitempty"`
	Tokens            []AccessToken `json:"tokens,omitempty"`
	DenyAnonymous     bool          `json:"denyAnonymous,omitempty"`
}

func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (s ServerConfig) clone() ServerConfig {
	out := s
	if s.Tokens != nil {
		out.Tokens = make([]AccessToken, len(s.Tokens))
		for i, token := range s.Tokens {
			out.Tokens[i] = token
			if token.SourceIDs != nil {
				out.Tokens[i].SourceIDs = append([]string(nil), token.SourceIDs...)
			}
		}
	}
	return out
}

func (s ServerConfig) HasAuthToken() bool {
	return s.AuthToken != "" || len(s.Tokens) > 0
}

func (s ServerConfig) AnonymousAllowed() bool {
	return !s.HasAuthToken() && !s.DenyAnonymous
}

func constantTimeStringEqual(a, b string) bool {
	ha := sha256.Sum256([]byte(a))
	hb := sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(ha[:], hb[:]) == 1
}

func allowAllSources(string) bool {
	return true
}

func denyAllSources(string) bool {
	return false
}

func extractAuthorizationToken(header string) (string, bool) {
	const scheme = "Bearer"
	if len(header) <= len(scheme)+1 {
		return "", false
	}
	if !strings.EqualFold(header[:len(scheme)], scheme) || header[len(scheme)] != ' ' {
		return "", false
	}
	token := header[len(scheme)+1:]
	if token == "" || strings.IndexFunc(token, unicode.IsSpace) >= 0 {
		return "", false
	}
	return token, true
}

// Authorize validates the raw Authorization header and returns a source ID
// permission function together with whether authentication succeeded.
// Legacy AuthToken remains compatible and authorizes all sources.
func (s ServerConfig) Authorize(header string) (func(string) bool, bool) {
	if !s.HasAuthToken() {
		if s.DenyAnonymous {
			return nil, false
		}
		if header != "" {
			return nil, false
		}
		return allowAllSources, true
	}

	token, ok := extractAuthorizationToken(header)
	if !ok || token == "" {
		return nil, false
	}
	tokenHash := HashToken(token)

	legacyMatch := false
	if s.AuthToken != "" {
		legacyMatch = constantTimeStringEqual(tokenHash, HashToken(s.AuthToken))
	}

	var matched AccessToken
	matchedFound := false
	for i := range s.Tokens {
		candidate := s.Tokens[i]
		expectedHash := strings.ToLower(candidate.Hash)
		if expectedHash == "" && candidate.Token != "" {
			expectedHash = HashToken(candidate.Token)
		}
		eq := expectedHash != "" && constantTimeStringEqual(tokenHash, expectedHash)
		if eq && !matchedFound {
			matched = candidate
			matchedFound = true
		}
	}

	if legacyMatch {
		return allowAllSources, true
	}
	if !matchedFound {
		return nil, false
	}
	if matched.AllSources {
		return allowAllSources, true
	}
	if len(matched.SourceIDs) == 0 {
		return denyAllSources, true
	}

	allowed := make(map[string]struct{}, len(matched.SourceIDs))
	for _, id := range matched.SourceIDs {
		// Exact match only; do not trim or normalize whitespace.
		allowed[id] = struct{}{}
	}
	return func(sourceID string) bool {
		_, ok := allowed[sourceID]
		return ok
	}, true
}

type DataSourceConfig struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Type        DBType `json:"type"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Database    string `json:"database"`
	OracleMode  string `json:"oracleMode,omitempty"` // "service" (default) or "sid"
	Username    string `json:"username"`
	Password    string `json:"password,omitempty"`
	HasPassword bool   `json:"hasPassword,omitempty"`
	SSLMode     string `json:"sslMode,omitempty"`
	ExtraParams string `json:"extraParams,omitempty"`
	ReadOnly    bool   `json:"readOnly"`
	MaxRows     int    `json:"maxRows"`
	TimeoutSec  int    `json:"timeoutSec"`
	Enabled     bool   `json:"enabled"`
	Description string `json:"description,omitempty"`
}

type AppConfig struct {
	Version int                `json:"version"`
	Server  ServerConfig       `json:"server"`
	Sources []DataSourceConfig `json:"sources"`
}

var idRegexp = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]{0,63}$`)

func DefaultConfig() AppConfig {
	return AppConfig{
		Version: 1,
		Server: ServerConfig{
			Host:          "127.0.0.1",
			Port:          29481,
			DenyAnonymous: true,
		},
		Sources: []DataSourceConfig{},
	}
}

func DefaultPortForType(t DBType) int {
	switch t {
	case DBOracle:
		return 1521
	case DBPostgres:
		return 5432
	case DBMySQL:
		return 3306
	case DBSQLServer:
		return 1433
	default:
		return 0
	}
}

func (ds *DataSourceConfig) NormalizeAndValidate() error {
	ds.ID = strings.TrimSpace(ds.ID)
	ds.Name = strings.TrimSpace(ds.Name)
	ds.Host = strings.TrimSpace(ds.Host)
	ds.Database = strings.TrimSpace(ds.Database)
	ds.Username = strings.TrimSpace(ds.Username)
	ds.SSLMode = strings.TrimSpace(ds.SSLMode)
	ds.ExtraParams = strings.TrimSpace(ds.ExtraParams)
	ds.Description = strings.TrimSpace(ds.Description)

	if !idRegexp.MatchString(ds.ID) {
		return fmt.Errorf("数据源 ID %q 不合法（需字母开头，仅含字母/数字/下划线/短横线，最长 64 字符）", ds.ID)
	}
	if ds.Name == "" {
		ds.Name = ds.ID
	}
	switch ds.Type {
	case DBOracle, DBPostgres, DBMySQL, DBSQLServer, DBSQLite:
	default:
		return fmt.Errorf("不支持的数据库类型: %q", ds.Type)
	}
	if ds.Type == DBSQLite {
		if ds.Database == "" {
			return errors.New("SQLite 必须填写数据库文件路径（或 :memory:）")
		}
	} else {
		if ds.Host == "" {
			return errors.New("主机地址不能为空")
		}
		if ds.Port <= 0 {
			ds.Port = DefaultPortForType(ds.Type)
		}
		if ds.Database == "" && ds.Type != DBMySQL {
			return errors.New("数据库名 / ServiceName 不能为空")
		}
	}
	if ds.Type == DBOracle {
		if ds.OracleMode != "sid" {
			ds.OracleMode = "service"
		}
	} else {
		ds.OracleMode = ""
	}
	if ds.MaxRows <= 0 {
		ds.MaxRows = 200
	}
	if ds.MaxRows > 2000 {
		ds.MaxRows = 2000
	}
	if ds.TimeoutSec <= 0 {
		ds.TimeoutSec = 15
	}
	if ds.TimeoutSec > 120 {
		ds.TimeoutSec = 120
	}
	return nil
}

func (ds DataSourceConfig) Masked() DataSourceConfig {
	out := ds
	out.HasPassword = ds.Password != ""
	out.Password = ""
	return out
}

type Store struct {
	mu   sync.RWMutex
	path string
	cfg  AppConfig
}

func NewStore(path string) (*Store, error) {
	s := &Store{
		path: path,
		cfg:  DefaultConfig(),
	}
	if err := s.Load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) Path() string {
	return s.path
}

func (s *Store) Load() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			s.cfg = DefaultConfig()
			return nil
		}
		return fmt.Errorf("读取配置失败: %w", err)
	}
	var cfg AppConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return fmt.Errorf("解析配置 JSON 失败: %w", err)
	}
	if cfg.Version == 0 {
		cfg.Version = 1
	}
	if cfg.Server.Host == "" {
		cfg.Server.Host = "127.0.0.1"
	}
	if cfg.Server.Port <= 0 {
		cfg.Server.Port = 29481
	}
	if cfg.Sources == nil {
		cfg.Sources = []DataSourceConfig{}
	}
	s.cfg = cfg
	return nil
}

func (s *Store) saveConfigLocked(cfg AppConfig) error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建配置目录失败: %w", err)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}

	tmpFile, err := os.CreateTemp(dir, filepath.Base(s.path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("创建临时配置失败: %w", err)
	}
	tmp := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmp)
		}
	}()

	if err := tmpFile.Chmod(0o600); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("设置临时配置权限失败: %w", err)
	}
	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("写入临时配置失败: %w", err)
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("同步临时配置失败: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("关闭临时配置失败: %w", err)
	}

	if err := os.Rename(tmp, s.path); err != nil {
		return fmt.Errorf("保存配置失败: %w", err)
	}
	cleanupTmp = false
	return nil
}

func (s *Store) saveLocked() error {
	return s.saveConfigLocked(s.cfg)
}

func (s *Store) GetConfig() AppConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := s.cfg
	out.Server = s.cfg.Server.clone()
	out.Sources = make([]DataSourceConfig, len(s.cfg.Sources))
	copy(out.Sources, s.cfg.Sources)
	return out
}

func (s *Store) ListSources(masked bool) []DataSourceConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]DataSourceConfig, len(s.cfg.Sources))
	for i, src := range s.cfg.Sources {
		if masked {
			out[i] = src.Masked()
		} else {
			out[i] = src
		}
	}
	return out
}

func (s *Store) GetSource(id string) (DataSourceConfig, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, src := range s.cfg.Sources {
		if src.ID == id {
			return src, true
		}
	}
	return DataSourceConfig{}, false
}

// UpsertSource adds or updates a data source. When updating an existing source and
// preservePassword is true with empty ds.Password, the existing password is retained.
func (s *Store) UpsertSource(ds DataSourceConfig, preservePassword bool) (DataSourceConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	next := s.cfg
	next.Server = s.cfg.Server.clone()
	next.Sources = make([]DataSourceConfig, len(s.cfg.Sources))
	copy(next.Sources, s.cfg.Sources)

	idx := -1
	for i, cur := range next.Sources {
		if cur.ID == ds.ID {
			idx = i
			break
		}
	}
	if idx >= 0 && preservePassword && ds.Password == "" {
		ds.Password = next.Sources[idx].Password
	}
	if err := ds.NormalizeAndValidate(); err != nil {
		return DataSourceConfig{}, err
	}
	ds.HasPassword = ds.Password != ""
	if idx >= 0 {
		next.Sources[idx] = ds
	} else {
		next.Sources = append(next.Sources, ds)
	}
	if err := s.saveConfigLocked(next); err != nil {
		return DataSourceConfig{}, err
	}
	s.cfg = next
	return ds, nil
}

func (s *Store) DeleteSource(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	next := s.cfg
	next.Server = s.cfg.Server.clone()
	next.Sources = make([]DataSourceConfig, len(s.cfg.Sources))
	copy(next.Sources, s.cfg.Sources)

	idx := -1
	for i, cur := range next.Sources {
		if cur.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false, nil
	}
	next.Sources = append(next.Sources[:idx], next.Sources[idx+1:]...)
	for i := range next.Server.Tokens {
		token := &next.Server.Tokens[i]
		if len(token.SourceIDs) == 0 {
			continue
		}
		cleaned := make([]string, 0, len(token.SourceIDs))
		for _, sourceID := range token.SourceIDs {
			if sourceID != id {
				cleaned = append(cleaned, sourceID)
			}
		}
		if len(cleaned) == 0 {
			cleaned = nil
		}
		token.SourceIDs = cleaned
	}
	if err := s.saveConfigLocked(next); err != nil {
		return false, err
	}
	s.cfg = next
	return true, nil
}

func (s *Store) ModifyServer(fn func(*ServerConfig) error) error {
	if fn == nil {
		return errors.New("服务器配置修改回调不能为空")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	next := s.cfg
	next.Server = s.cfg.Server.clone()
	if err := fn(&next.Server); err != nil {
		return err
	}
	if next.Server.Host == "" {
		next.Server.Host = "127.0.0.1"
	}
	if next.Server.Port <= 0 || next.Server.Port > 65535 {
		return errors.New("端口必须在 1-65535 之间")
	}
	if err := s.saveConfigLocked(next); err != nil {
		return err
	}
	s.cfg = next
	return nil
}

func (s *Store) UpdateServer(srv ServerConfig) error {
	if srv.Host == "" {
		srv.Host = "127.0.0.1"
	}
	if srv.Port <= 0 || srv.Port > 65535 {
		return errors.New("端口必须在 1-65535 之间")
	}
	return s.ModifyServer(func(cur *ServerConfig) error {
		cur.Host = srv.Host
		cur.Port = srv.Port
		return nil
	})
}

// ParseJavaProperties extracts a DataSourceConfig from Spring application*.properties text.
func ParseJavaProperties(content string) (DataSourceConfig, error) {
	kv := make(map[string]string)
	for _, rawLine := range strings.Split(content, "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(rawLine, "\r"))
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "!") {
			continue
		}
		sep := strings.IndexAny(line, "=:")
		if sep <= 0 {
			continue
		}
		k := strings.TrimSpace(line[:sep])
		v := strings.TrimSpace(line[sep+1:])
		kv[k] = v
	}

	jdbcURL := firstNonEmpty(
		kv["spring.datasource.hikari.jdbc-url"],
		kv["spring.datasource.url"],
		kv["jdbc.url"],
	)
	username := firstNonEmpty(
		kv["spring.datasource.hikari.username"],
		kv["spring.datasource.username"],
		kv["jdbc.username"],
	)
	password := firstNonEmpty(
		kv["spring.datasource.hikari.password"],
		kv["spring.datasource.password"],
		kv["jdbc.password"],
	)
	if jdbcURL == "" {
		return DataSourceConfig{}, errors.New("未找到有效的 JDBC URL（如 spring.datasource.hikari.jdbc-url 或 spring.datasource.url）")
	}

	ds := DataSourceConfig{
		Username:   username,
		Password:   password,
		ReadOnly:   true,
		MaxRows:    200,
		TimeoutSec: 15,
		Enabled:    true,
	}

	switch {
	case strings.HasPrefix(jdbcURL, "jdbc:oracle:thin:@"):
		ds.Type = DBOracle
		rest := strings.TrimPrefix(jdbcURL, "jdbc:oracle:thin:@")
		rest = strings.TrimPrefix(rest, "//")
		// Formats: host:port/service OR host:port:sid
		if slashIdx := strings.Index(rest, "/"); slashIdx > 0 {
			hostPort := rest[:slashIdx]
			ds.Database = rest[slashIdx+1:]
			ds.OracleMode = "service"
			ds.Host, ds.Port = splitHostPortDefault(hostPort, 1521)
		} else {
			parts := strings.Split(rest, ":")
			if len(parts) == 3 {
				ds.Host = parts[0]
				if p, err := strconv.Atoi(parts[1]); err == nil {
					ds.Port = p
				} else {
					ds.Port = 1521
				}
				ds.Database = parts[2]
				ds.OracleMode = "sid"
			} else {
				return DataSourceConfig{}, fmt.Errorf("无法解析 Oracle JDBC URL: %s", jdbcURL)
			}
		}
		ds.ID = sanitizeID("oracle_" + ds.Database)
		ds.Name = fmt.Sprintf("Oracle (%s)", ds.Database)

	case strings.HasPrefix(jdbcURL, "jdbc:postgresql://"):
		ds.Type = DBPostgres
		u, err := url.Parse(strings.TrimPrefix(jdbcURL, "jdbc:"))
		if err != nil {
			return DataSourceConfig{}, err
		}
		ds.Host, ds.Port = splitHostPortDefault(u.Host, 5432)
		ds.Database = strings.TrimPrefix(u.Path, "/")
		ds.SSLMode = "disable"
		ds.ID = sanitizeID("pg_" + ds.Database)
		ds.Name = fmt.Sprintf("PostgreSQL (%s)", ds.Database)

	case strings.HasPrefix(jdbcURL, "jdbc:mysql://"), strings.HasPrefix(jdbcURL, "jdbc:mariadb://"):
		ds.Type = DBMySQL
		trimmed := strings.TrimPrefix(strings.TrimPrefix(jdbcURL, "jdbc:mysql://"), "jdbc:mariadb://")
		u, err := url.Parse("mysql://" + trimmed)
		if err != nil {
			return DataSourceConfig{}, err
		}
		ds.Host, ds.Port = splitHostPortDefault(u.Host, 3306)
		ds.Database = strings.TrimPrefix(u.Path, "/")
		ds.ID = sanitizeID("mysql_" + ds.Database)
		ds.Name = fmt.Sprintf("MySQL (%s)", ds.Database)

	case strings.HasPrefix(jdbcURL, "jdbc:sqlserver://"):
		ds.Type = DBSQLServer
		rest := strings.TrimPrefix(jdbcURL, "jdbc:sqlserver://")
		segs := strings.Split(rest, ";")
		ds.Host, ds.Port = splitHostPortDefault(segs[0], 1433)
		for _, seg := range segs[1:] {
			kvPair := strings.SplitN(seg, "=", 2)
			if len(kvPair) == 2 && strings.EqualFold(strings.TrimSpace(kvPair[0]), "databaseName") {
				ds.Database = strings.TrimSpace(kvPair[1])
			}
		}
		ds.ID = sanitizeID("mssql_" + ds.Database)
		ds.Name = fmt.Sprintf("SQL Server (%s)", ds.Database)

	default:
		return DataSourceConfig{}, fmt.Errorf("暂不支持自动解析的 JDBC URL: %s", jdbcURL)
	}

	return ds, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func splitHostPortDefault(hp string, defPort int) (string, int) {
	hp = strings.TrimSpace(hp)
	if idx := strings.LastIndex(hp, ":"); idx > 0 {
		p, err := strconv.Atoi(hp[idx+1:])
		if err == nil && p > 0 {
			return hp[:idx], p
		}
	}
	return hp, defPort
}

func sanitizeID(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	res := strings.Trim(b.String(), "_-")
	if res == "" || (res[0] >= '0' && res[0] <= '9') {
		res = "db_" + res
	}
	if len(res) > 48 {
		res = res[:48]
	}
	return res
}
