package sqlx

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"termlink/backend/model"
)

// resolveMetaSchema 规范化元数据查询使用的 schema/owner。
func (c *Conn) resolveMetaSchema(database, schema string) string {
	switch c.dialect {
	case DialectMySQL:
		s := strings.TrimSpace(schema)
		if s == "" {
			s = strings.TrimSpace(database)
		}
		return s
	case DialectOracle:
		return c.oracleOwner(schema)
	case DialectPostgres:
		s := strings.TrimSpace(schema)
		if s == "" {
			s = "public"
		}
		return s
	case DialectSQLServer:
		s := strings.TrimSpace(schema)
		if s == "" {
			s = "dbo"
		}
		return s
	}
	return strings.TrimSpace(schema)
}

// GetTableMeta 读取表结构(列/主键/索引/触发器/DDL)。
func (c *Conn) GetTableMeta(database, schema, table string) (model.SqlTableMeta, error) {
	table = strings.TrimSpace(table)
	if table == "" {
		return model.SqlTableMeta{}, errors.New("表名不能为空")
	}
	db, err := c.dbFor(database)
	if err != nil {
		return model.SqlTableMeta{}, err
	}
	schemaName := c.resolveMetaSchema(database, schema)
	ctx, cancel := ctxTimeout(30, 30)
	defer cancel()
	cols, comment, err := c.tableColumns(ctx, db, schemaName, table)
	if err != nil {
		return model.SqlTableMeta{}, err
	}
	if len(cols) == 0 {
		return model.SqlTableMeta{}, fmt.Errorf("未找到表 %s 或无权访问", table)
	}
	indexes, pks, err := c.tableIndexes(ctx, db, schemaName, table)
	if err != nil {
		return model.SqlTableMeta{}, err
	}
	if len(pks) == 0 {
		for _, idx := range indexes {
			if idx.Primary && len(idx.Columns) > 0 {
				pks = idx.Columns
				break
			}
		}
	}
	triggers, _ := c.tableTriggers(ctx, db, schemaName, table)
	if len(pks) > 0 {
		pkSet := make(map[string]bool, len(pks))
		for _, k := range pks {
			pkSet[strings.ToLower(k)] = true
		}
		for i := range cols {
			if pkSet[strings.ToLower(cols[i].Name)] {
				cols[i].IsPrimaryKey = true
			}
		}
	}
	ddl := c.tableDDL(ctx, db, schemaName, table, cols, pks)
	return model.SqlTableMeta{
		Database:    database,
		Schema:      schemaName,
		Table:       table,
		Comment:     comment,
		Columns:     cols,
		PrimaryKeys: pks,
		Indexes:     indexes,
		Triggers:    triggers,
		DDL:         ddl,
	}, nil
}

// tableColumns 读取表的列元数据与表注释。
func (c *Conn) tableColumns(ctx context.Context, db *sql.DB, schema, table string) ([]model.SqlColumn, string, error) {
	var cols []model.SqlColumn
	comment := ""
	switch c.dialect {
	case DialectMySQL:
		rows, err := db.QueryContext(ctx, "SELECT COLUMN_NAME, COLUMN_TYPE, IS_NULLABLE, COLUMN_DEFAULT, COLUMN_KEY, COLUMN_COMMENT, EXTRA FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? ORDER BY ORDINAL_POSITION", schema, table)
		if err != nil {
			return nil, "", err
		}
		for rows.Next() {
			var name, colType, nullable, key string
			var def, cmt, extra sql.NullString
			if err := rows.Scan(&name, &colType, &nullable, &def, &key, &cmt, &extra); err != nil {
				_ = rows.Close()
				return nil, "", err
			}
			cols = append(cols, model.SqlColumn{
				Name:          name,
				DataType:      colType,
				Nullable:      nullable == "YES",
				DefaultValue:  def.String,
				IsPrimaryKey:  key == "PRI",
				AutoIncrement: strings.Contains(strings.ToLower(extra.String), "auto_increment"),
				Comment:       cmt.String,
				Extra:         extra.String,
				Ordinal:       len(cols) + 1,
			})
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return nil, "", err
		}
		var cmt sql.NullString
		if e := db.QueryRowContext(ctx, "SELECT TABLE_COMMENT FROM information_schema.TABLES WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?", schema, table).Scan(&cmt); e == nil {
			comment = cmt.String
		}
		return cols, comment, nil

	case DialectPostgres:
		rows, err := db.QueryContext(ctx, "SELECT column_name, data_type, is_nullable, COALESCE(column_default,''), COALESCE(is_identity,'NO'), COALESCE(character_maximum_length,0), COALESCE(numeric_precision,0), COALESCE(numeric_scale,0) FROM information_schema.columns WHERE table_schema = $1 AND table_name = $2 ORDER BY ordinal_position", schema, table)
		if err != nil {
			return nil, "", err
		}
		for rows.Next() {
			var name, dataType, nullable, def, isIdentity string
			var maxLen, precision, scale int64
			if err := rows.Scan(&name, &dataType, &nullable, &def, &isIdentity, &maxLen, &precision, &scale); err != nil {
				_ = rows.Close()
				return nil, "", err
			}
			lowDef := strings.ToLower(strings.TrimSpace(def))
			cols = append(cols, model.SqlColumn{
				Name:          name,
				DataType:      formatPgType(dataType, maxLen, precision, scale),
				Nullable:      nullable == "YES",
				DefaultValue:  def,
				AutoIncrement: isIdentity == "YES" || strings.HasPrefix(lowDef, "nextval("),
				Ordinal:       len(cols) + 1,
			})
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return nil, "", err
		}
		var cmt sql.NullString
		if e := db.QueryRowContext(ctx, "SELECT COALESCE(obj_description(c.oid), '') FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = $1 AND c.relname = $2", schema, table).Scan(&cmt); e == nil {
			comment = cmt.String
		}
		return cols, comment, nil

	case DialectSQLServer:
		rows, err := db.QueryContext(ctx, "SELECT c.name, TYPE_NAME(c.user_type_id), c.is_nullable, dc.definition, c.is_identity, COALESCE(c.max_length,0), COALESCE(c.precision,0), COALESCE(c.scale,0), CAST(ep.value AS NVARCHAR(MAX)) FROM sys.columns c JOIN sys.objects t ON t.object_id = c.object_id JOIN sys.schemas s ON s.schema_id = t.schema_id LEFT JOIN sys.default_constraints dc ON dc.parent_object_id = c.object_id AND dc.parent_column_id = c.column_id LEFT JOIN sys.extended_properties ep ON ep.major_id = c.object_id AND ep.minor_id = c.column_id AND ep.name = 'MS_Description' WHERE s.name = @p1 AND t.name = @p2 AND t.type IN ('U','V') ORDER BY c.column_id", schema, table)
		if err != nil {
			return nil, "", err
		}
		for rows.Next() {
			var name, typeName string
			var nullable, isIdentity bool
			var def, cmt sql.NullString
			var maxLen, precision, scale int64
			if err := rows.Scan(&name, &typeName, &nullable, &def, &isIdentity, &maxLen, &precision, &scale, &cmt); err != nil {
				_ = rows.Close()
				return nil, "", err
			}
			extra := ""
			if isIdentity {
				extra = "IDENTITY"
			}
			cols = append(cols, model.SqlColumn{
				Name:          name,
				DataType:      formatMSSQLType(typeName, maxLen, precision, scale),
				Nullable:      nullable,
				DefaultValue:  strings.TrimSpace(def.String),
				AutoIncrement: isIdentity,
				Comment:       cmt.String,
				Extra:         extra,
				Ordinal:       len(cols) + 1,
			})
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return nil, "", err
		}
		var cmt sql.NullString
		if e := db.QueryRowContext(ctx, "SELECT CAST(ep.value AS NVARCHAR(MAX)) FROM sys.extended_properties ep JOIN sys.objects t ON t.object_id = ep.major_id JOIN sys.schemas s ON s.schema_id = t.schema_id WHERE ep.minor_id = 0 AND ep.name = 'MS_Description' AND s.name = @p1 AND t.name = @p2", schema, table).Scan(&cmt); e == nil {
			comment = cmt.String
		}
		return cols, comment, nil

	case DialectOracle:
		rows, err := db.QueryContext(ctx, "SELECT c.column_name, c.data_type, c.data_length, c.data_precision, c.data_scale, c.nullable, c.data_default, cc.comments FROM all_tab_columns c LEFT JOIN all_col_comments cc ON cc.owner = c.owner AND cc.table_name = c.table_name AND cc.column_name = c.column_name WHERE c.owner = :1 AND c.table_name = :2 ORDER BY c.column_id", schema, table)
		if err != nil {
			return nil, "", err
		}
		for rows.Next() {
			var name, dataType, nullable string
			var length int64
			var precision, scale sql.NullInt64
			var def, cmt sql.NullString
			if err := rows.Scan(&name, &dataType, &length, &precision, &scale, &nullable, &def, &cmt); err != nil {
				_ = rows.Close()
				return nil, "", err
			}
			cols = append(cols, model.SqlColumn{
				Name:         name,
				DataType:     formatOracleType(dataType, length, precision, scale),
				Nullable:     nullable == "Y",
				DefaultValue: strings.TrimSpace(def.String),
				Comment:      cmt.String,
				Ordinal:      len(cols) + 1,
			})
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return nil, "", err
		}
		// Oracle 12c+ 标识列(identities)。
		if idRows, e := db.QueryContext(ctx, "SELECT column_name FROM all_tab_identity_cols WHERE owner = :1 AND table_name = :2", schema, table); e == nil {
			idSet := make(map[string]bool)
			for idRows.Next() {
				var cn string
				if idRows.Scan(&cn) == nil {
					idSet[strings.ToUpper(cn)] = true
				}
			}
			_ = idRows.Close()
			for i := range cols {
				if idSet[strings.ToUpper(cols[i].Name)] {
					cols[i].AutoIncrement = true
				}
			}
		}
		var cmt sql.NullString
		if e := db.QueryRowContext(ctx, "SELECT comments FROM all_tab_comments WHERE owner = :1 AND table_name = :2", schema, table).Scan(&cmt); e == nil {
			comment = cmt.String
		}
		return cols, comment, nil
	}
	return nil, "", errors.New("不支持的数据库类型")
}

// tableIndexes 读取索引与主键列(按表列顺序返回主键)。
func (c *Conn) tableIndexes(ctx context.Context, db *sql.DB, schema, table string) ([]model.SqlIndex, []string, error) {
	var indexes []model.SqlIndex
	var pks []string
	switch c.dialect {
	case DialectMySQL:
		rows, err := db.QueryContext(ctx, "SELECT INDEX_NAME, NON_UNIQUE, COLUMN_NAME, INDEX_TYPE FROM information_schema.STATISTICS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? ORDER BY INDEX_NAME, SEQ_IN_INDEX", schema, table)
		if err != nil {
			return nil, nil, err
		}
		defer func() { _ = rows.Close() }()
		idxMap := map[string]int{}
		for rows.Next() {
			var name, col, idxType string
			var nonUnique int64
			if err := rows.Scan(&name, &nonUnique, &col, &idxType); err != nil {
				return nil, nil, err
			}
			pos, ok := idxMap[name]
			if !ok {
				pos = len(indexes)
				idxMap[name] = pos
				indexes = append(indexes, model.SqlIndex{Name: name, Unique: nonUnique == 0, Primary: name == "PRIMARY", Type: idxType})
			}
			indexes[pos].Columns = append(indexes[pos].Columns, col)
		}
		if err := rows.Err(); err != nil {
			return nil, nil, err
		}
		for _, idx := range indexes {
			if idx.Primary {
				pks = append([]string(nil), idx.Columns...)
				break
			}
		}
		return indexes, pks, nil

	case DialectPostgres:
		rows, err := db.QueryContext(ctx, "SELECT i.relname, ix.indisunique, ix.indisprimary, pg_get_indexdef(ix.indexrelid, k.n, true) FROM pg_class t JOIN pg_namespace n ON n.oid = t.relnamespace JOIN pg_index ix ON ix.indrelid = t.oid JOIN pg_class i ON i.oid = ix.indexrelid CROSS JOIN LATERAL (SELECT generate_series(1, ix.indnatts) AS n) k WHERE n.nspname = $1 AND t.relname = $2 ORDER BY i.relname, k.n", schema, table)
		if err != nil {
			return nil, nil, err
		}
		defer func() { _ = rows.Close() }()
		idxMap := map[string]int{}
		for rows.Next() {
			var name, col string
			var unique, primary bool
			if err := rows.Scan(&name, &unique, &primary, &col); err != nil {
				return nil, nil, err
			}
			pos, ok := idxMap[name]
			if !ok {
				pos = len(indexes)
				idxMap[name] = pos
				indexes = append(indexes, model.SqlIndex{Name: name, Unique: unique, Primary: primary, Type: "BTREE"})
			}
			indexes[pos].Columns = append(indexes[pos].Columns, col)
		}
		if err := rows.Err(); err != nil {
			return nil, nil, err
		}
		for _, idx := range indexes {
			if idx.Primary {
				pks = append([]string(nil), idx.Columns...)
				break
			}
		}
		return indexes, pks, nil

	case DialectSQLServer:
		rows, err := db.QueryContext(ctx, "SELECT i.name, i.is_unique, i.is_primary_key, COALESCE(i.type_desc,''), c.name FROM sys.indexes i JOIN sys.index_columns ic ON ic.object_id = i.object_id AND ic.index_id = i.index_id JOIN sys.columns c ON c.object_id = ic.object_id AND c.column_id = ic.column_id JOIN sys.objects t ON t.object_id = i.object_id JOIN sys.schemas s ON s.schema_id = t.schema_id WHERE s.name = @p1 AND t.name = @p2 AND i.type > 0 ORDER BY i.name, ic.key_ordinal", schema, table)
		if err != nil {
			return nil, nil, err
		}
		defer func() { _ = rows.Close() }()
		idxMap := map[string]int{}
		for rows.Next() {
			var name, idxType, col string
			var unique, primary bool
			if err := rows.Scan(&name, &unique, &primary, &idxType, &col); err != nil {
				return nil, nil, err
			}
			pos, ok := idxMap[name]
			if !ok {
				pos = len(indexes)
				idxMap[name] = pos
				indexes = append(indexes, model.SqlIndex{Name: name, Unique: unique, Primary: primary, Type: idxType})
			}
			indexes[pos].Columns = append(indexes[pos].Columns, col)
		}
		if err := rows.Err(); err != nil {
			return nil, nil, err
		}
		for _, idx := range indexes {
			if idx.Primary {
				pks = append([]string(nil), idx.Columns...)
				break
			}
		}
		return indexes, pks, nil

	case DialectOracle:
		rows, err := db.QueryContext(ctx, "SELECT i.index_name, i.uniqueness, i.index_type, ic.column_name FROM all_indexes i JOIN all_ind_columns ic ON ic.index_owner = i.owner AND ic.index_name = i.index_name WHERE i.table_owner = :1 AND i.table_name = :2 ORDER BY i.index_name, ic.column_position", schema, table)
		if err != nil {
			return nil, nil, err
		}
		defer func() { _ = rows.Close() }()
		primaryNames := map[string]bool{}
		if pkRows, e := db.QueryContext(ctx, "SELECT index_name FROM all_constraints WHERE constraint_type = 'P' AND owner = :1 AND table_name = :2", schema, table); e == nil {
			for pkRows.Next() {
				var idxName sql.NullString
				if pkRows.Scan(&idxName) == nil && idxName.Valid {
					primaryNames[strings.ToUpper(idxName.String)] = true
				}
			}
			_ = pkRows.Close()
		}
		idxMap := map[string]int{}
		for rows.Next() {
			var name, uniqueness, idxType, col string
			if err := rows.Scan(&name, &uniqueness, &idxType, &col); err != nil {
				return nil, nil, err
			}
			pos, ok := idxMap[name]
			if !ok {
				pos = len(indexes)
				idxMap[name] = pos
				indexes = append(indexes, model.SqlIndex{Name: name, Unique: uniqueness == "UNIQUE", Primary: primaryNames[strings.ToUpper(name)], Type: idxType})
			}
			indexes[pos].Columns = append(indexes[pos].Columns, col)
		}
		if err := rows.Err(); err != nil {
			return nil, nil, err
		}
		for _, idx := range indexes {
			if idx.Primary {
				pks = append([]string(nil), idx.Columns...)
				break
			}
		}
		return indexes, pks, nil
	}
	return nil, nil, errors.New("不支持的数据库类型")
}

// tableTriggers 读取表上的触发器。
func (c *Conn) tableTriggers(ctx context.Context, db *sql.DB, schema, table string) ([]model.SqlTrigger, error) {
	var out []model.SqlTrigger
	switch c.dialect {
	case DialectMySQL:
		rows, err := db.QueryContext(ctx, "SELECT TRIGGER_NAME, EVENT_MANIPULATION, ACTION_TIMING FROM information_schema.TRIGGERS WHERE EVENT_OBJECT_SCHEMA = ? AND EVENT_OBJECT_TABLE = ? ORDER BY TRIGGER_NAME", schema, table)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var t model.SqlTrigger
			var ev, timing sql.NullString
			if err := rows.Scan(&t.Name, &ev, &timing); err != nil {
				return nil, err
			}
			t.Event, t.Timing, t.Table = ev.String, timing.String, table
			out = append(out, t)
		}
		return out, rows.Err()
	case DialectPostgres:
		rows, err := db.QueryContext(ctx, "SELECT trigger_name, event_manipulation, action_timing FROM information_schema.triggers WHERE event_object_schema = $1 AND event_object_table = $2 ORDER BY trigger_name, event_manipulation", schema, table)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var t model.SqlTrigger
			var ev, timing sql.NullString
			if err := rows.Scan(&t.Name, &ev, &timing); err != nil {
				return nil, err
			}
			t.Event, t.Timing, t.Table = ev.String, timing.String, table
			out = append(out, t)
		}
		return out, rows.Err()
	case DialectSQLServer:
		rows, err := db.QueryContext(ctx, "SELECT tr.name, CASE WHEN tr.is_instead_of_trigger = 1 THEN 'INSTEAD OF' ELSE 'AFTER' END FROM sys.triggers tr JOIN sys.objects t ON t.object_id = tr.parent_id JOIN sys.schemas s ON s.schema_id = t.schema_id WHERE s.name = @p1 AND t.name = @p2 ORDER BY tr.name", schema, table)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var t model.SqlTrigger
			var timing sql.NullString
			if err := rows.Scan(&t.Name, &timing); err != nil {
				return nil, err
			}
			t.Timing, t.Table = timing.String, table
			out = append(out, t)
		}
		return out, rows.Err()
	case DialectOracle:
		rows, err := db.QueryContext(ctx, "SELECT trigger_name, triggering_event, trigger_type FROM all_triggers WHERE owner = :1 AND table_name = :2 ORDER BY trigger_name", schema, table)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var t model.SqlTrigger
			var ev, timing sql.NullString
			if err := rows.Scan(&t.Name, &ev, &timing); err != nil {
				return nil, err
			}
			t.Event, t.Timing, t.Table = ev.String, timing.String, table
			out = append(out, t)
		}
		return out, rows.Err()
	}
	return nil, nil
}

// tableDDL 返回建表/对象 DDL; 元数据不足时生成可读的重建语句。
func (c *Conn) tableDDL(ctx context.Context, db *sql.DB, schema, table string, cols []model.SqlColumn, pks []string) string {
	switch c.dialect {
	case DialectMySQL:
		ref := c.dialect.quoteIdent(schema) + "." + c.dialect.quoteIdent(table)
		if ddl, err := firstRowLastCol(ctx, db, "SHOW CREATE TABLE "+ref); err == nil && ddl != "" {
			return ddl
		}
	case DialectSQLServer:
		var def sql.NullString
		if err := db.QueryRowContext(ctx, "SELECT m.definition FROM sys.sql_modules m JOIN sys.objects o ON o.object_id = m.object_id JOIN sys.schemas s ON s.schema_id = o.schema_id WHERE s.name = @p1 AND o.name = @p2", schema, table).Scan(&def); err == nil && def.String != "" {
			return def.String
		}
	}
	return syntheticDDL(c.dialect, schema, table, cols, pks)
}

// syntheticDDL 根据列/主键元数据生成可读的 CREATE TABLE 语句。
func syntheticDDL(d Dialect, schema, table string, cols []model.SqlColumn, pks []string) string {
	ref := d.tableRef("", schema, table)
	lines := make([]string, 0, len(cols)+1)
	for _, col := range cols {
		line := "  " + d.quoteIdent(col.Name) + " " + col.DataType
		if !col.Nullable {
			line += " NOT NULL"
		}
		if col.DefaultValue != "" {
			line += " DEFAULT " + col.DefaultValue
		}
		lines = append(lines, line)
	}
	if len(pks) > 0 {
		quoted := make([]string, 0, len(pks))
		for _, k := range pks {
			quoted = append(quoted, d.quoteIdent(k))
		}
		lines = append(lines, "  PRIMARY KEY ("+strings.Join(quoted, ", ")+")")
	}
	return "CREATE TABLE " + ref + " (\n" + strings.Join(lines, ",\n") + "\n);"
}

// detectKeyColumns 返回可唯一标识行的列集合: 优先主键, 其次全列非空的唯一索引。
func detectKeyColumns(cols []model.SqlColumn, indexes []model.SqlIndex, pks []string) []string {
	if len(pks) > 0 {
		return append([]string(nil), pks...)
	}
	colNullable := make(map[string]bool, len(cols))
	colExists := make(map[string]bool, len(cols))
	for _, c := range cols {
		key := strings.ToLower(c.Name)
		colExists[key] = true
		colNullable[key] = c.Nullable
	}
	for _, idx := range indexes {
		if !idx.Unique || idx.Primary || len(idx.Columns) == 0 {
			continue
		}
		ok := true
		for _, c := range idx.Columns {
			key := strings.ToLower(c)
			if !colExists[key] || colNullable[key] {
				ok = false
				break
			}
		}
		if ok {
			return append([]string(nil), idx.Columns...)
		}
	}
	return nil
}

func formatPgType(dataType string, maxLen, precision, scale int64) string {
	low := strings.ToLower(dataType)
	switch {
	case strings.Contains(low, "character") || low == "char" || low == "varchar" || low == "bpchar":
		if maxLen > 0 {
			return fmt.Sprintf("%s(%d)", dataType, maxLen)
		}
	case low == "numeric" || low == "decimal":
		if precision > 0 {
			return fmt.Sprintf("%s(%d,%d)", dataType, precision, scale)
		}
	}
	return dataType
}

func formatMSSQLType(name string, maxLen, precision, scale int64) string {
	low := strings.ToLower(name)
	switch low {
	case "varchar", "char", "varbinary", "binary":
		if maxLen == -1 {
			return name + "(max)"
		}
		if maxLen > 0 {
			return fmt.Sprintf("%s(%d)", name, maxLen)
		}
	case "nvarchar", "nchar":
		if maxLen == -1 {
			return name + "(max)"
		}
		if maxLen > 0 {
			return fmt.Sprintf("%s(%d)", name, maxLen/2)
		}
	case "decimal", "numeric":
		if precision > 0 {
			return fmt.Sprintf("%s(%d,%d)", name, precision, scale)
		}
	case "datetime2", "time", "datetimeoffset":
		if scale > 0 {
			return fmt.Sprintf("%s(%d)", name, scale)
		}
	}
	return name
}

func formatOracleType(dataType string, length int64, precision, scale sql.NullInt64) string {
	switch strings.ToUpper(dataType) {
	case "VARCHAR2", "CHAR", "NVARCHAR2", "NCHAR", "RAW":
		if length > 0 {
			return fmt.Sprintf("%s(%d)", dataType, length)
		}
	case "NUMBER":
		if precision.Valid {
			if scale.Valid {
				return fmt.Sprintf("%s(%d,%d)", dataType, precision.Int64, scale.Int64)
			}
			return fmt.Sprintf("%s(%d)", dataType, precision.Int64)
		}
	}
	return dataType
}
