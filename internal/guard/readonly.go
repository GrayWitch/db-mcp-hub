package guard

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// 允许作为单条只读语句开头的关键字。
var allowedLeadingKeywords = map[string]bool{
	"SELECT":   true,
	"WITH":     true,
	"EXPLAIN":  true,
	"SHOW":     true,
	"DESCRIBE": true,
	"DESC":     true,
	"PRAGMA":   true,
}

var (
	leadingWordRe = regexp.MustCompile(`^([A-Za-z]+)`)

	// SQLite 只读 PRAGMA 白名单（允许 main.table_info 之类的 schema 前缀）。
	pragmaReadOnlyRe = regexp.MustCompile(`(?i)^PRAGMA\s+(?:[A-Za-z_][A-Za-z0-9_]*\s*\.\s*)?(table_info|index_list|index_info|database_list|table_list)\b`)

	// 写操作 / 危险关键字。注意在屏蔽了字符串、引号标识符和注释后的 SQL 上匹配，
	// 并使用 \b 避免误伤 updated_at、created_at、offset、deleted_flag 等标识符。
	forbiddenKeywordRe = regexp.MustCompile(`(?i)\b(?:INSERT|UPDATE|DELETE|MERGE|DROP|ALTER|TRUNCATE|CREATE|GRANT|REVOKE|REPLACE|CALL|EXEC|EXECUTE|BEGIN|DECLARE|COMMIT|ROLLBACK|SAVEPOINT|LOCK|SET|COPY|ATTACH|DETACH|VACUUM|REINDEX|INTO\s+OUTFILE|INTO\s+DUMPFILE)\b`)

	forUpdateRe  = regexp.MustCompile(`(?i)\bFOR\s+UPDATE\b`)
	selectIntoRe = regexp.MustCompile(`(?is)\bSELECT\b.*\bINTO\b`)
)

// ValidateReadOnlySQL 对输入的 SQL 进行只读安全校验。
//
// 它逐字符扫描 SQL，剥离单行注释（--）、块注释（/* */）、单引号字符串（支持 '' 转义）、
// 双引号标识符和反引号标识符；在“屏蔽字面量/注释”后的文本上做关键字与多语句检测，
// 因此不会误伤字符串、注释或带引号标识符中的关键字，也不会把正常函数/列别名
// （如 TO_CHAR、NVL、DBMS_LOB.SUBSTR、updated_at、offset）误判为写操作。
//
// 返回值 cleanedSQL 为去掉注释、首尾空白以及末尾单个/多个分号后的可执行 SQL。
func ValidateReadOnlySQL(rawSQL string) (cleanedSQL string, err error) {
	if strings.TrimSpace(rawSQL) == "" {
		return "", errors.New("SQL 语句为空")
	}

	cleaned, masked, scanErr := scanAndMaskSQL(rawSQL)
	if scanErr != nil {
		return "", scanErr
	}

	// 去掉末尾空白和单个/多个分号（注释已在扫描阶段移除）。
	cleaned = strings.TrimSpace(strings.TrimRight(cleaned, "; \t\r\n"))
	masked = strings.TrimSpace(strings.TrimRight(masked, "; \t\r\n"))

	if masked == "" {
		return "", errors.New("SQL 语句为空（仅包含注释或分号）")
	}

	// 在屏蔽字面量/注释后的 SQL 中仍出现分号，说明存在多语句。
	if strings.Contains(masked, ";") {
		return "", errors.New("禁止一次执行多条 SQL 语句（检测到语句分隔分号）")
	}

	// 首关键字校验。
	m := leadingWordRe.FindStringSubmatch(masked)
	if m == nil {
		return "", errors.New("无法识别的 SQL 语句（只允许只读查询）")
	}
	leading := strings.ToUpper(m[1])
	if !allowedLeadingKeywords[leading] {
		return "", fmt.Errorf("不允许的 SQL 语句类型 %s（只允许 SELECT/WITH/EXPLAIN/SHOW/DESCRIBE/DESC/PRAGMA 只读查询）", leading)
	}

	// SQLite PRAGMA 仅允许只读白名单，拒绝赋值形式（PRAGMA x = y）。
	if leading == "PRAGMA" {
		if strings.Contains(masked, "=") {
			return "", errors.New("禁止执行赋值型 PRAGMA（PRAGMA name = value）")
		}
		if !pragmaReadOnlyRe.MatchString(masked) {
			return "", errors.New("仅允许只读 PRAGMA：table_info、index_list、index_info、database_list、table_list")
		}
	}

	// 写操作 / 危险关键字拦截。先给出更精确的子句错误信息，再匹配通用关键字。
	if forUpdateRe.MatchString(masked) {
		return "", errors.New("SQL 包含被禁止的加锁子句: FOR UPDATE")
	}
	if selectIntoRe.MatchString(masked) {
		return "", errors.New("SQL 包含被禁止的 SELECT ... INTO 语句")
	}
	if kw := forbiddenKeywordRe.FindString(masked); kw != "" {
		return "", fmt.Errorf("SQL 包含被禁止的写操作或危险关键字: %s", strings.ToUpper(strings.Join(strings.Fields(kw), " ")))
	}

	return cleaned, nil
}

// scanAndMaskSQL 逐字符扫描 SQL，返回：
//   - cleaned: 移除注释后的 SQL（保留字符串/引号标识符内容）
//   - masked:  移除注释并把字符串/引号标识符替换为空格后的 SQL，用于关键字和分号检测
//
// 扫描器能识别：-- 单行注释、/* */ 块注释、'...' 字符串（'' 转义）、"..." 双引号标识符
// （"" 转义）、`...` 反引号标识符（`` 转义）。未闭合的注释/字符串会返回明确错误。
func scanAndMaskSQL(raw string) (cleaned string, masked string, err error) {
	var cb, mb strings.Builder
	cb.Grow(len(raw))
	mb.Grow(len(raw))

	n := len(raw)
	for i := 0; i < n; {
		c := raw[i]

		switch {
		case c == '-' && i+1 < n && raw[i+1] == '-':
			// 单行注释：跳到行尾（保留换行符，避免把两行拼接成一行）。
			i += 2
			for i < n && raw[i] != '\n' && raw[i] != '\r' {
				i++
			}
			cb.WriteByte(' ')
			mb.WriteByte(' ')
			if i < n {
				if raw[i] == '\r' && i+1 < n && raw[i+1] == '\n' {
					cb.WriteString("\r\n")
					mb.WriteString("\r\n")
					i += 2
				} else {
					cb.WriteByte(raw[i])
					mb.WriteByte(raw[i])
					i++
				}
			}

		case c == '/' && i+1 < n && raw[i+1] == '*':
			// 块注释：不支持嵌套（与主流数据库一致）。
			i += 2
			closed := false
			for i+1 < n {
				if raw[i] == '*' && raw[i+1] == '/' {
					i += 2
					closed = true
					break
				}
				i++
			}
			if !closed {
				return "", "", errors.New("SQL 语法错误：未闭合的块注释 /* ... */")
			}
			// 用一个空格占位，避免前后 token 粘连。
			cb.WriteByte(' ')
			mb.WriteByte(' ')

		case c == '\'':
			lit, next, ok := scanQuoted(raw, i, '\'')
			if !ok {
				return "", "", errors.New("SQL 语法错误：未闭合的单引号字符串字面量")
			}
			cb.WriteString(lit)
			// 字符串字面量在 masked 中整体替换为空格，避免关键字被误判。
			mb.WriteByte(' ')
			i = next

		case c == '"':
			lit, next, ok := scanQuoted(raw, i, '"')
			if !ok {
				return "", "", errors.New("SQL 语法错误：未闭合的双引号标识符")
			}
			cb.WriteString(lit)
			mb.WriteByte(' ')
			i = next

		case c == '`':
			lit, next, ok := scanQuoted(raw, i, '`')
			if !ok {
				return "", "", errors.New("SQL 语法错误：未闭合的反引号标识符")
			}
			cb.WriteString(lit)
			mb.WriteByte(' ')
			i = next

		default:
			cb.WriteByte(c)
			mb.WriteByte(c)
			i++
		}
	}

	return cb.String(), mb.String(), nil
}

// scanQuoted 从 raw[start]（必须是 quote 字符）开始扫描一个带引号的片段，
// 支持双写 quote 作为转义（如 ''、""、``）。返回片段原文、结束后下标及是否闭合。
func scanQuoted(raw string, start int, quote byte) (string, int, bool) {
	n := len(raw)
	i := start + 1
	for i < n {
		if raw[i] == quote {
			if i+1 < n && raw[i+1] == quote {
				i += 2
				continue
			}
			i++
			return raw[start:i], i, true
		}
		i++
	}
	return "", start, false
}
