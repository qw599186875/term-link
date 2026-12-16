package model

// SqlConnectRequest 数据库连接/测试请求。
// SessionID 非空时(实际连接)由后端按会话解析凭据; 测试连接(草稿)由前端传入完整参数。
type SqlConnectRequest struct {
	SessionID    string            `json:"sessionId,omitempty"`
	Protocol     string            `json:"protocol"`
	Host         string            `json:"host"`
	Port         uint16            `json:"port"`
	Username     string            `json:"username"`
	Password     string            `json:"password,omitempty"`
	Extra        map[string]string `json:"extra,omitempty"`
	ExtraSecrets map[string]string `json:"extraSecrets,omitempty"`
	TimeoutSecs  int               `json:"timeoutSecs,omitempty"`
}

// SqlTestResult 数据库连接测试结果(步骤与 SSH 测试保持同一展示结构)。
type SqlTestResult struct {
	OK            bool           `json:"ok"`
	Steps         []TestConnStep `json:"steps,omitempty"`
	ServerVersion string         `json:"serverVersion,omitempty"`
	DurationMs    int64          `json:"durationMs"`
	Message       string         `json:"message,omitempty"`
}

// SqlDatabase 数据库(或实例内的数据库列表项)。
type SqlDatabase struct {
	Name      string `json:"name"`
	Charset   string `json:"charset,omitempty"`
	Collation string `json:"collation,omitempty"`
	Comment   string `json:"comment,omitempty"`
}

// SqlSchema 模式(schema / owner)。
type SqlSchema struct {
	Name string `json:"name"`
}

// SqlObject 数据库对象(table/view/function/procedure/trigger/event)。
type SqlObject struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Schema   string `json:"schema,omitempty"`
	Database string `json:"database,omitempty"`
	Comment  string `json:"comment,omitempty"`
	Extra    string `json:"extra,omitempty"`
}

// SqlObjectList 对象列表结果; Supported=false 表示当前数据库不支持该对象类型。
type SqlObjectList struct {
	Objects   []SqlObject `json:"objects"`
	Supported bool        `json:"supported"`
	Message   string      `json:"message,omitempty"`
}

// SqlColumn 表/视图列元数据。
type SqlColumn struct {
	Name          string `json:"name"`
	DataType      string `json:"dataType"`
	Nullable      bool   `json:"nullable"`
	DefaultValue  string `json:"defaultValue,omitempty"`
	IsPrimaryKey  bool   `json:"isPrimaryKey,omitempty"`
	AutoIncrement bool   `json:"autoIncrement,omitempty"`
	Comment       string `json:"comment,omitempty"`
	Extra         string `json:"extra,omitempty"`
	Ordinal       int    `json:"ordinal"`
}

// SqlIndex 索引元数据。
type SqlIndex struct {
	Name    string   `json:"name"`
	Columns []string `json:"columns"`
	Unique  bool     `json:"unique,omitempty"`
	Primary bool     `json:"primary,omitempty"`
	Type    string   `json:"type,omitempty"`
}

// SqlTrigger 触发器元数据。
type SqlTrigger struct {
	Name   string `json:"name"`
	Event  string `json:"event,omitempty"`
	Timing string `json:"timing,omitempty"`
	Table  string `json:"table,omitempty"`
}

// SqlTableMeta 表结构详情。
type SqlTableMeta struct {
	Database    string       `json:"database,omitempty"`
	Schema      string       `json:"schema,omitempty"`
	Table       string       `json:"table"`
	Comment     string       `json:"comment,omitempty"`
	Columns     []SqlColumn  `json:"columns"`
	PrimaryKeys []string     `json:"primaryKeys,omitempty"`
	Indexes     []SqlIndex   `json:"indexes,omitempty"`
	Triggers    []SqlTrigger `json:"triggers,omitempty"`
	DDL         string       `json:"ddl,omitempty"`
}

// SqlObjectDefinition 视图/函数/存储过程/触发器/事件的定义文本。
type SqlObjectDefinition struct {
	Database   string `json:"database,omitempty"`
	Schema     string `json:"schema,omitempty"`
	Name       string `json:"name"`
	Type       string `json:"type"`
	Definition string `json:"definition,omitempty"`
	Supported  bool   `json:"supported"`
	Message    string `json:"message,omitempty"`
}

// SqlQueryRequest SQL 编辑器执行请求。
type SqlQueryRequest struct {
	Database     string `json:"database,omitempty"`
	SQL          string `json:"sql"`
	MaxRows      int    `json:"maxRows,omitempty"`
	ConfirmWrite bool   `json:"confirmWrite,omitempty"`
	TimeoutSecs  int    `json:"timeoutSecs,omitempty"`
}

// SqlResultColumn 结果集列信息。
type SqlResultColumn struct {
	Name          string `json:"name"`
	DataType      string `json:"dataType,omitempty"`
	IsPrimaryKey  bool   `json:"isPrimaryKey,omitempty"`
	AutoIncrement bool   `json:"autoIncrement,omitempty"`
	Editable      bool   `json:"editable,omitempty"`
	Nullable      bool   `json:"nullable,omitempty"`
}

// SqlCell 结果单元格; IsNull 表示 SQL NULL, IsBinary 表示二进制以 base64 展示。
type SqlCell struct {
	Value     string `json:"value"`
	IsNull    bool   `json:"isNull,omitempty"`
	IsBinary  bool   `json:"isBinary,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

// SqlStatementResult 单条语句执行结果。
type SqlStatementResult struct {
	Statement    string            `json:"statement"`
	Kind         string            `json:"kind"` // query|write|ddl|other
	Columns      []SqlResultColumn `json:"columns,omitempty"`
	Rows         [][]SqlCell       `json:"rows,omitempty"`
	RowCount     int               `json:"rowCount"`
	Truncated    bool              `json:"truncated,omitempty"`
	AffectedRows int64             `json:"affectedRows,omitempty"`
	ElapsedMs    int64             `json:"elapsedMs"`
	Message      string            `json:"message,omitempty"`
}

// SqlQueryResult 多语句执行结果; NeedsConfirm=true 时未执行, Preview 为待确认的写/DDL 语句。
type SqlQueryResult struct {
	Results      []SqlStatementResult `json:"results,omitempty"`
	NeedsConfirm bool                 `json:"needsConfirm,omitempty"`
	Preview      string               `json:"preview,omitempty"`
	ElapsedMs    int64                `json:"elapsedMs"`
}

// SqlTableDataRequest 表数据分页浏览请求。
type SqlTableDataRequest struct {
	Database    string `json:"database,omitempty"`
	Schema      string `json:"schema,omitempty"`
	Table       string `json:"table"`
	Page        int    `json:"page,omitempty"`
	PageSize    int    `json:"pageSize,omitempty"`
	Where       string `json:"where,omitempty"`
	OrderBy     string `json:"orderBy,omitempty"`
	OrderDir    string `json:"orderDir,omitempty"`
	TimeoutSecs int    `json:"timeoutSecs,omitempty"`
}

// SqlTableDataResult 表数据分页结果。
type SqlTableDataResult struct {
	Database       string            `json:"database,omitempty"`
	Schema         string            `json:"schema,omitempty"`
	Table          string            `json:"table"`
	Columns        []SqlResultColumn `json:"columns"`
	Rows           [][]SqlCell       `json:"rows"`
	PrimaryKeys    []string          `json:"primaryKeys,omitempty"`
	KeyColumns     []string          `json:"keyColumns,omitempty"`
	Editable       bool              `json:"editable"`
	ReadonlyReason string            `json:"readonlyReason,omitempty"`
	Total          int64             `json:"total"`
	Page           int               `json:"page"`
	PageSize       int               `json:"pageSize"`
	ElapsedMs      int64             `json:"elapsedMs"`
}

// SqlRowChange 表格可视化编辑的单行变更(insert/update/delete)。
type SqlRowChange struct {
	Action string             `json:"action"`
	Key    map[string]SqlCell `json:"key,omitempty"`
	Values map[string]SqlCell `json:"values,omitempty"`
}

// SqlPreviewStatement 预览/执行的单条 SQL 与参数展示值。
type SqlPreviewStatement struct {
	Action string   `json:"action"`
	SQL    string   `json:"sql"`
	Args   []string `json:"args,omitempty"`
}

// SqlTableChangeRequest 表格数据提交请求(需先预览确认, 再以 Apply=确认提交时由前端重新发送 Changes)。
type SqlTableChangeRequest struct {
	Database    string         `json:"database,omitempty"`
	Schema      string         `json:"schema,omitempty"`
	Table       string         `json:"table"`
	Changes     []SqlRowChange `json:"changes"`
	TimeoutSecs int            `json:"timeoutSecs,omitempty"`
}

// SqlTableChangeResult 表格数据变更预览或应用结果。
type SqlTableChangeResult struct {
	Preview      string                `json:"preview"`
	Statements   []SqlPreviewStatement `json:"statements"`
	AffectedRows int64                 `json:"affectedRows,omitempty"`
	Applied      bool                  `json:"applied,omitempty"`
	Message      string                `json:"message,omitempty"`
}
