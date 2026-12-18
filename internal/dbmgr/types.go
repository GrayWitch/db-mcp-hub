package dbmgr

type TestResult struct {
	Success    bool   `json:"success"`
	LatencyMs  int64  `json:"latencyMs"`
	ServerInfo string `json:"serverInfo,omitempty"`
	Schema     string `json:"schema,omitempty"`
	TableCount int    `json:"tableCount,omitempty"`
	Error      string `json:"error,omitempty"`
}

type QueryResult struct {
	SourceID         string           `json:"sourceId"`
	Columns          []string         `json:"columns"`
	Rows             []map[string]any `json:"rows"`
	RowCount         int              `json:"rowCount"`
	Truncated        bool             `json:"truncated"`
	TruncationReason string           `json:"truncationReason,omitempty"`
	DurationMs       int64            `json:"durationMs"`
}

type ObjectItem struct {
	Schema  string `json:"schema,omitempty"`
	Name    string `json:"name"`
	Type    string `json:"type"` // TABLE, VIEW
	Comment string `json:"comment,omitempty"`
}

type ColumnInfo struct {
	Name         string `json:"name"`
	DataType     string `json:"dataType"`
	Nullable     bool   `json:"nullable"`
	IsPrimaryKey bool   `json:"isPrimaryKey"`
	DefaultValue string `json:"defaultValue,omitempty"`
	Comment      string `json:"comment,omitempty"`
}

type IndexInfo struct {
	Name    string   `json:"name"`
	Unique  bool     `json:"unique"`
	Columns []string `json:"columns"`
}

type ForeignKeyInfo struct {
	Columns           []string `json:"columns"`
	ReferencedSchema  string   `json:"referencedSchema,omitempty"`
	ReferencedTable   string   `json:"referencedTable"`
	ReferencedColumns []string `json:"referencedColumns"`
}

type TableDetail struct {
	Schema      string           `json:"schema,omitempty"`
	Name        string           `json:"name"`
	Type        string           `json:"type"`
	Comment     string           `json:"comment,omitempty"`
	Columns     []ColumnInfo     `json:"columns"`
	PrimaryKey  []string         `json:"primaryKey"`
	Indexes     []IndexInfo      `json:"indexes"`
	ForeignKeys []ForeignKeyInfo `json:"foreignKeys,omitempty"`
}

type SearchResult struct {
	SourceID   string       `json:"sourceId"`
	Mode       string       `json:"mode"` // "list" | "describe"
	Objects    []ObjectItem `json:"objects,omitempty"`
	Detail     *TableDetail `json:"detail,omitempty"`
	DurationMs int64        `json:"durationMs"`
}
