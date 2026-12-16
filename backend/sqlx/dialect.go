package sqlx

import (
	"fmt"
	"regexp"
	"strings"

	"termlink/backend/model"
)

// Dialect 数据库方言。
type Dialect string

const (
	DialectMySQL     Dialect = "mysql"
	DialectPostgres  Dialect = "postgresql"
	DialectSQLServer Dialect = "sqlserver"
	DialectOracle    Dialect = "oracle"
)

// dialectOf 将协议标识映射为方言。
func dialectOf(protocol string) (Dialect, error) {
	switch strings.ToLower(strings.TrimSpace(protocol)) {
	case "mysql":
		return DialectMySQL, nil
	case "postgresql", "postgres", "pgsql":
		return DialectPostgres, nil
	case "sqlserver", "mssql":
		return DialectSQLServer, nil
	case "oracle":
		return DialectOracle, nil
	}
	return "", fmt.Errorf("不支持的数据库协议: %s", protocol)
}

// defaultPort 各数据库默认端口。
func (d Dialect) defaultPort() uint16 {
	switch d {
	case DialectMySQL:
		return 3306
	case DialectPostgres:
		return 5432
	case DialectSQLServer:
		return 1433
	case DialectOracle:
		return 1521
	}
	return 0
}

// driverName 对应 database/sql 注册的驱动名。
func (d Dialect) driverName() string {
	switch d {
	case DialectMySQL:
		return "mysql"
	case DialectPostgres:
		return "pgx"
	case DialectSQLServer:
		return "sqlserver"
	case DialectOracle:
		return "oracle"
	}
	return ""
}

// quoteIdent 引用标识符, 防止注入并兼容关键字/特殊字符。
func (d Dialect) quoteIdent(name string) string {
	switch d {
	case DialectMySQL:
		return "`" + strings.ReplaceAll(name, "`", "``") + "`"
	case DialectSQLServer:
		return "[" + strings.ReplaceAll(name, "]", "]]") + "]"
	default:
		return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
	}
}

// placeholder 生成第 n 个(从 1 开始)参数占位符。
func (d Dialect) placeholder(n int) string {
	switch d {
	case DialectMySQL:
		return "?"
	case DialectPostgres:
		return fmt.Sprintf("$%d", n)
	case DialectSQLServer:
		return fmt.Sprintf("@p%d", n)
	case DialectOracle:
		return fmt.Sprintf(":%d", n)
	}
	return "?"
}

// tableRef 生成表引用(带 schema/owner; MySQL 直接以连接库为上下文)。
func (d Dialect) tableRef(database, schema, table string) string {
	switch d {
	case DialectMySQL:
		dbName := strings.TrimSpace(schema)
		if dbName == "" {
			dbName = strings.TrimSpace(database)
		}
		if dbName != "" {
			return d.quoteIdent(dbName) + "." + d.quoteIdent(table)
		}
		return d.quoteIdent(table)
	case DialectOracle:
		if strings.TrimSpace(schema) != "" {
			return d.quoteIdent(strings.ToUpper(strings.TrimSpace(schema))) + "." + d.quoteIdent(table)
		}
		return d.quoteIdent(table)
	default:
		if strings.TrimSpace(schema) != "" {
			return d.quoteIdent(schema) + "." + d.quoteIdent(table)
		}
		return d.quoteIdent(table)
	}
}

// literal 将单元格格式化为可读 SQL 字面量(仅用于预览展示, 执行一律参数化)。
func (d Dialect) literal(cell model.SqlCell) string {
	if cell.IsNull {
		return "NULL"
	}
	escaped := strings.ReplaceAll(cell.Value, "'", "''")
	if d == DialectSQLServer {
		return "N'" + escaped + "'"
	}
	return "'" + escaped + "'"
}

var (
	rePgPlaceholder        = regexp.MustCompile(`\$(\d+)`)
	reSQLServerPlaceholder = regexp.MustCompile(`@p(\d+)`)
	reOraclePlaceholder    = regexp.MustCompile(`:(\d+)`)
)

// renderSQL 用参数值替换 SQL 占位符(仅用于预览展示)。
func (d Dialect) renderSQL(query string, cells []model.SqlCell) string {
	if len(cells) == 0 {
		return query
	}
	lit := func(n int) string {
		if n >= 1 && n <= len(cells) {
			return d.literal(cells[n-1])
		}
		return "NULL"
	}
	switch d {
	case DialectMySQL:
		var b strings.Builder
		idx := 0
		for _, ch := range query {
			if ch == '?' && idx < len(cells) {
				b.WriteString(lit(idx + 1))
				idx++
			} else {
				b.WriteRune(ch)
			}
		}
		return b.String()
	case DialectPostgres:
		return rePgPlaceholder.ReplaceAllStringFunc(query, func(m string) string {
			var n int
			_, _ = fmt.Sscanf(m[1:], "%d", &n)
			return lit(n)
		})
	case DialectSQLServer:
		return reSQLServerPlaceholder.ReplaceAllStringFunc(query, func(m string) string {
			var n int
			_, _ = fmt.Sscanf(m[2:], "%d", &n)
			return lit(n)
		})
	case DialectOracle:
		return reOraclePlaceholder.ReplaceAllStringFunc(query, func(m string) string {
			var n int
			_, _ = fmt.Sscanf(m[1:], "%d", &n)
			return lit(n)
		})
	}
	return query
}

// isBinaryType 判断列类型是否为二进制/大对象(可视化编辑只读)。
func isBinaryType(dataType string) bool {
	t := strings.ToLower(dataType)
	for _, kw := range []string{"blob", "binary", "bytea", "image", "raw", "bfile", "long raw"} {
		if strings.Contains(t, kw) {
			return true
		}
	}
	return false
}
