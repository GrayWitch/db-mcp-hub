// Package mcpserver 暴露面向 AI 客户端的 MCP 工具，用于发现数据源、检索数据库对象和执行 SQL。
package mcpserver

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"db-mcp-hub/internal/config"
	"db-mcp-hub/internal/dbmgr"
)

const (
	serverName = "db-mcp-hub"

	defaultSearchLimit = 50
	maxSearchLimit     = 500

	mcpChannel = "mcp"
)

const (
	toolDescriptionListSources = "列出当前访问凭证可访问且已启用的数据库数据源摘要（id、name、type、database、readOnly、maxRows、description）。先调用本工具获取 sourceId，再调用 search_objects 或 execute_sql；不会返回主机、端口、账号或密码。"
	toolDescriptionSearch      = "在授权数据源中搜索表/视图（使用 pattern）或查看表结构（使用 tableName）。sourceId 通常来自 list_sources；仅当可访问数据源恰好一个时可省略。返回对象清单或表的完整结构（列、类型、可空、主键、索引、注释）。"
	toolDescriptionExecuteSQL  = "在授权数据源上执行 SQL 查询。sourceId 通常来自 list_sources；仅当可访问数据源恰好一个时可省略。只读数据源会强制只读保护，并受数据源行数上限与查询超时限制。"
)

// DBExecutor 抽象数据库管理与执行能力，便于与 dbmgr.Manager 解耦并在测试中替换。
type DBExecutor interface {
	ListEnabledSources() []config.DataSourceConfig
	ExecuteQuery(ctx context.Context, sourceID, rawSQL string, maxRowsOverride int, channel string) (*dbmgr.QueryResult, error)
	SearchObjects(ctx context.Context, sourceID, pattern, tableName string, limit int, channel string) (*dbmgr.SearchResult, error)
}

// ListSourcesInput 为 list_sources 的入参。
type ListSourcesInput struct {
	Compact bool `json:"compact,omitempty" jsonschema:"可选；为 true 时附带紧凑文本摘要，结构化字段保持完整（默认 false）"`
}

// SourceSummary 是暴露给 MCP 客户端的数据源摘要，刻意不包含主机、端口、用户名、密码等敏感信息。
type SourceSummary struct {
	ID          string `json:"id" jsonschema:"数据源唯一标识，可用于其他工具的参数"`
	Name        string `json:"name" jsonschema:"数据源显示名称"`
	Type        string `json:"type" jsonschema:"数据库类型，例如 oracle、postgres、mysql、sqlserver 或 sqlite"`
	Database    string `json:"database" jsonschema:"数据库名 / ServiceName / SQLite 文件路径"`
	ReadOnly    bool   `json:"readOnly" jsonschema:"是否已启用强制只读保护"`
	MaxRows     int    `json:"maxRows" jsonschema:"该数据源单次查询允许返回的最大行数"`
	Description string `json:"description,omitempty" jsonschema:"数据源用途说明"`
}

// ListSourcesOutput 为 list_sources 的返回结构。
type ListSourcesOutput struct {
	Sources []SourceSummary `json:"sources" jsonschema:"当前可访问且已启用的数据源清单"`
}

// SearchObjectsInput 为 search_objects 的入参。
type SearchObjectsInput struct {
	SourceID  string `json:"sourceId,omitempty" jsonschema:"数据源 ID；通常来自 list_sources，仅当可访问数据源恰好一个时可省略，由服务端补全"`
	Pattern   string `json:"pattern,omitempty" jsonschema:"可选，表名/视图名模糊过滤关键字（不区分大小写）"`
	TableName string `json:"tableName,omitempty" jsonschema:"可选，精确表名；填写后返回该表的完整结构（列、主键、索引、注释）"`
	Limit     int    `json:"limit,omitempty" jsonschema:"可选，返回对象数量上限；默认 50，最大 500"`
	Compact   bool   `json:"compact,omitempty" jsonschema:"可选；为 true 时附带紧凑文本摘要，结构化字段保持完整（默认 false）"`
}

// ExecuteSQLInput 为 execute_sql 的入参。
type ExecuteSQLInput struct {
	SourceID string `json:"sourceId,omitempty" jsonschema:"数据源 ID；通常来自 list_sources，仅当可访问数据源恰好一个时可省略，由服务端补全"`
	SQL      string `json:"sql" jsonschema:"要执行的 SQL 查询语句（必填）"`
	MaxRows  int    `json:"maxRows,omitempty" jsonschema:"可选，本次查询最大返回行数；不能超过数据源自身上限，留空使用数据源默认上限"`
	Compact  bool   `json:"compact,omitempty" jsonschema:"可选；为 true 时附带紧凑文本摘要，结构化字段保持完整（默认 false）"`
}

// NewServer 创建并注册 list_sources、search_objects、execute_sql 三个 MCP 工具。
// 该服务保留完整本机可信权限，供 Stdio 和旧 HTTP 兼容入口使用。
func NewServer(exec DBExecutor, version string) *mcp.Server {
	if strings.TrimSpace(version) == "" {
		version = "dev"
	}
	srv := mcp.NewServer(&mcp.Implementation{
		Name:    serverName,
		Version: version,
	}, nil)

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "list_sources",
		Description: toolDescriptionListSources,
	}, handleListSources(exec))

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "search_objects",
		Description: toolDescriptionSearch,
	}, handleSearchObjects(exec))

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "execute_sql",
		Description: toolDescriptionExecuteSQL,
	}, handleExecuteSQL(exec))

	return srv
}

func sourceSummary(src config.DataSourceConfig) SourceSummary {
	return SourceSummary{
		ID:          src.ID,
		Name:        src.Name,
		Type:        string(src.Type),
		Database:    src.Database,
		ReadOnly:    src.ReadOnly,
		MaxRows:     src.MaxRows,
		Description: src.Description,
	}
}

func handleListSources(exec DBExecutor) mcp.ToolHandlerFor[ListSourcesInput, any] {
	return func(_ context.Context, _ *mcp.CallToolRequest, in ListSourcesInput) (*mcp.CallToolResult, any, error) {
		if exec == nil {
			return nil, nil, errors.New("数据库执行器未初始化")
		}
		sources := exec.ListEnabledSources()
		out := ListSourcesOutput{
			Sources: make([]SourceSummary, 0, len(sources)),
		}
		for _, src := range sources {
			out.Sources = append(out.Sources, sourceSummary(src))
		}
		if in.Compact {
			return compactCallResult(fmt.Sprintf("可访问数据源 %d 个", len(out.Sources)), out), out, nil
		}
		return nil, out, nil
	}
}

func handleSearchObjects(exec DBExecutor) mcp.ToolHandlerFor[SearchObjectsInput, any] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in SearchObjectsInput) (*mcp.CallToolResult, any, error) {
		if exec == nil {
			return nil, nil, errors.New("数据库执行器未初始化")
		}
		limit := in.Limit
		if limit <= 0 {
			limit = defaultSearchLimit
		}
		if limit > maxSearchLimit {
			limit = maxSearchLimit
		}

		res, err := exec.SearchObjects(ctx, in.SourceID, in.Pattern, in.TableName, limit, mcpChannel)
		if err != nil {
			return nil, nil, err
		}
		if res == nil {
			return nil, nil, errors.New("搜索对象未返回结果")
		}
		if in.Compact {
			sourceID := res.SourceID
			if sourceID == "" {
				sourceID = in.SourceID
			}
			summary := fmt.Sprintf("source=%s mode=%s objects=%d", sourceID, res.Mode, len(res.Objects))
			if res.Detail != nil {
				summary += fmt.Sprintf(" table=%s columns=%d", res.Detail.Name, len(res.Detail.Columns))
			}
			return compactCallResult(summary, res), res, nil
		}
		return nil, res, nil
	}
}

func handleExecuteSQL(exec DBExecutor) mcp.ToolHandlerFor[ExecuteSQLInput, any] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in ExecuteSQLInput) (*mcp.CallToolResult, any, error) {
		if exec == nil {
			return nil, nil, errors.New("数据库执行器未初始化")
		}
		if strings.TrimSpace(in.SQL) == "" {
			return nil, nil, errors.New("SQL 语句不能为空")
		}
		if in.MaxRows < 0 {
			return nil, nil, errors.New("maxRows 不能为负数")
		}
		if in.MaxRows > 0 {
			if src, ok := resolveSource(exec.ListEnabledSources(), in.SourceID); ok && src.MaxRows > 0 && in.MaxRows > src.MaxRows {
				return nil, nil, fmt.Errorf("maxRows %d 超过数据源 %q 的最大行数限制 %d", in.MaxRows, src.ID, src.MaxRows)
			}
		}

		res, err := exec.ExecuteQuery(ctx, in.SourceID, in.SQL, in.MaxRows, mcpChannel)
		if err != nil {
			return nil, nil, err
		}
		if res == nil {
			return nil, nil, errors.New("SQL 查询未返回结果")
		}
		if in.Compact {
			summary := fmt.Sprintf("source=%s rows=%d truncated=%t durationMs=%d", res.SourceID, res.RowCount, res.Truncated, res.DurationMs)
			return compactCallResult(summary, res), res, nil
		}
		return nil, res, nil
	}
}

// resolveSource 在给定数据源清单中定位目标数据源；sourceID 为空时仅在单库场景下自动选用。
func resolveSource(sources []config.DataSourceConfig, sourceID string) (config.DataSourceConfig, bool) {
	if sourceID != "" {
		for _, src := range sources {
			if src.ID == sourceID {
				return src, true
			}
		}
		return config.DataSourceConfig{}, false
	}
	if len(sources) == 1 {
		return sources[0], true
	}
	return config.DataSourceConfig{}, false
}

// NewHTTPHandler 构建 Streamable HTTP MCP 入口；配置 authToken 时校验 Bearer 令牌。
// 该函数保留旧行为，不按数据源范围过滤；需要按令牌授权范围隔离时使用 NewScopedHTTPHandler。
func NewHTTPHandler(exec DBExecutor, version string, authToken string) http.Handler {
	srv := NewServer(exec, version)
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return srv
	}, &mcp.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
	})

	if authToken == "" {
		return mcpHandler
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !hasValidBearerToken(r.Header.Get("Authorization"), authToken) {
			writeUnauthorized(w)
			return
		}
		mcpHandler.ServeHTTP(w, r)
	})
}

// NewScopedHTTPHandler 构建按请求鉴权并限制数据源范围的 Streamable HTTP MCP 入口。
// authorize 接收原始 Authorization 头，返回本请求可访问 sourceID 的判定函数以及是否认证成功。
func NewScopedHTTPHandler(exec DBExecutor, version string, authorize func(string) (func(string) bool, bool)) http.Handler {
	if authorize == nil {
		authorize = func(string) (func(string) bool, bool) {
			return nil, false
		}
	}

	mcpHandler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		allow := denyAllSources
		if r != nil {
			if sc, ok := r.Context().Value(scopedRequestContextKey{}).(scopedRequestAccess); ok && sc.allow != nil {
				allow = sc.allow
			}
		}
		return newScopedServer(exec, version, allow)
	}, &mcp.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		allow, ok := authorize(r.Header.Get("Authorization"))
		if !ok {
			writeUnauthorized(w)
			return
		}
		if allow == nil {
			allow = denyAllSources
		}
		ctx := context.WithValue(r.Context(), scopedRequestContextKey{}, scopedRequestAccess{allow: allow})
		mcpHandler.ServeHTTP(w, r.WithContext(ctx))
	})
}

type scopedRequestContextKey struct{}

type scopedRequestAccess struct {
	allow func(string) bool
}

func denyAllSources(string) bool {
	return false
}

func newScopedServer(exec DBExecutor, version string, allow func(string) bool) *mcp.Server {
	if strings.TrimSpace(version) == "" {
		version = "dev"
	}
	if allow == nil {
		allow = denyAllSources
	}
	if exec == nil {
		return NewServer(nil, version)
	}
	return NewServer(&scopedDBExecutor{exec: exec, allow: allow}, version)
}

// scopedDBExecutor 将当前请求的授权范围收窄后交给统一的工具实现。
// 工具层只看到过滤后的数据源，无权来源不会触达底层执行器。
type scopedDBExecutor struct {
	exec  DBExecutor
	allow func(string) bool
}

func (s *scopedDBExecutor) ListEnabledSources() []config.DataSourceConfig {
	if s == nil || s.exec == nil {
		return nil
	}
	return visibleSources(s.exec, s.allow)
}

func (s *scopedDBExecutor) ExecuteQuery(ctx context.Context, sourceID, rawSQL string, maxRowsOverride int, channel string) (*dbmgr.QueryResult, error) {
	if s == nil || s.exec == nil {
		return nil, errors.New("数据库执行器未初始化")
	}
	src, err := resolveScopedSource(s.exec, s.allow, sourceID)
	if err != nil {
		return nil, err
	}
	return s.exec.ExecuteQuery(ctx, src.ID, rawSQL, maxRowsOverride, channel)
}

func (s *scopedDBExecutor) SearchObjects(ctx context.Context, sourceID, pattern, tableName string, limit int, channel string) (*dbmgr.SearchResult, error) {
	if s == nil || s.exec == nil {
		return nil, errors.New("数据库执行器未初始化")
	}
	src, err := resolveScopedSource(s.exec, s.allow, sourceID)
	if err != nil {
		return nil, err
	}
	return s.exec.SearchObjects(ctx, src.ID, pattern, tableName, limit, channel)
}

func visibleSources(exec DBExecutor, allow func(string) bool) []config.DataSourceConfig {
	if exec == nil || allow == nil {
		return nil
	}
	all := exec.ListEnabledSources()
	out := make([]config.DataSourceConfig, 0, len(all))
	for _, src := range all {
		if allow(src.ID) {
			out = append(out, src)
		}
	}
	return out
}

// resolveScopedSource 只在当前凭证可见且启用的数据源中解析目标源。
// 空 sourceId 仅在可见源恰好一个时补全；任何非空但空白或带空白的 sourceId 均被拒绝。
// 对“存在但无权访问”和“不存在”的 sourceId 返回相同错误，避免泄露源是否存在。
func resolveScopedSource(exec DBExecutor, allow func(string) bool, rawSourceID string) (config.DataSourceConfig, error) {
	if rawSourceID != "" {
		trimmed := strings.TrimSpace(rawSourceID)
		if trimmed == "" || trimmed != rawSourceID {
			return config.DataSourceConfig{}, errors.New("来源标识无效")
		}
	}

	visible := visibleSources(exec, allow)
	if rawSourceID == "" {
		switch len(visible) {
		case 1:
			return visible[0], nil
		case 0:
			return config.DataSourceConfig{}, errors.New("当前访问凭证没有可访问的数据源")
		default:
			return config.DataSourceConfig{}, errors.New("存在多个可访问的数据源，请先调用 list_sources 并指定 sourceId")
		}
	}

	for _, src := range visible {
		if src.ID == rawSourceID {
			return src, nil
		}
	}
	return config.DataSourceConfig{}, errors.New("数据源不存在或无权访问")
}

func compactCallResult(summary string, structured any) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{Text: summary},
		},
		StructuredContent: structured,
	}
}

func hasValidBearerToken(headerValue, expected string) bool {
	parts := strings.Fields(headerValue)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(parts[1]), []byte(expected)) == 1
}

func writeUnauthorized(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusUnauthorized)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"error":   "unauthorized",
		"message": "missing or invalid Authorization bearer token",
	})
}

// RunStdio 在标准输入输出上运行 MCP 服务。Stdio 保持本机可信权限。
func RunStdio(ctx context.Context, exec DBExecutor, version string) error {
	srv := NewServer(exec, version)
	return srv.Run(ctx, &mcp.StdioTransport{})
}
