package sqlx

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"termlink/backend/model"
)

// normalizeObjectType 归一化对象类型名。
func normalizeObjectType(v string) string {
	t := strings.ToLower(strings.TrimSpace(v))
	t = strings.TrimSuffix(t, "s")
	switch t {
	case "table", "view", "function", "procedure", "trigger", "event":
		return t
	}
	return ""
}

// oracleOwner 规范化 Oracle schema(owner)。
func (c *Conn) oracleOwner(schema string) string {
	s := strings.ToUpper(strings.TrimSpace(schema))
	if s != "" {
		return s
	}
	if c.oracleSchema != "" {
		return c.oracleSchema
	}
	return strings.ToUpper(strings.TrimSpace(c.params.username))
}

// mysqlSchema 确定 MySQL 数据库/schema 名。
func (c *Conn) mysqlSchema(database, schema string) (string, error) {
	name := strings.TrimSpace(schema)
	if name == "" {
		name = strings.TrimSpace(database)
	}
	if name == "" {
		return "", errors.New("请先选择数据库")
	}
	return name, nil
}

// ListDatabases 列出数据库。
func (c *Conn) ListDatabases() ([]model.SqlDatabase, error) {
	ctx, cancel := ctxTimeout(30, 30)
	defer cancel()
	switch c.dialect {
	case DialectMySQL:
		rows, err := c.base.QueryContext(ctx, "SELECT SCHEMA_NAME, DEFAULT_CHARACTER_SET_NAME, DEFAULT_COLLATION_NAME FROM information_schema.SCHEMATA ORDER BY SCHEMA_NAME")
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		var out []model.SqlDatabase
		for rows.Next() {
			var d model.SqlDatabase
			var cs, col sql.NullString
			if err := rows.Scan(&d.Name, &cs, &col); err != nil {
				return nil, err
			}
			d.Charset = cs.String
			d.Collation = col.String
			out = append(out, d)
		}
		return out, rows.Err()
	case DialectPostgres:
		rows, err := c.base.QueryContext(ctx, "SELECT datname FROM pg_database WHERE datistemplate = false ORDER BY datname")
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		var out []model.SqlDatabase
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				return nil, err
			}
			out = append(out, model.SqlDatabase{Name: name})
		}
		return out, rows.Err()
	case DialectSQLServer:
		rows, err := c.base.QueryContext(ctx, "SELECT name FROM sys.databases WHERE state = 0 ORDER BY name")
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		var out []model.SqlDatabase
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				return nil, err
			}
			out = append(out, model.SqlDatabase{Name: name})
		}
		return out, rows.Err()
	case DialectOracle:
		name := c.params.oracleServiceLabel()
		if c.oracleSchema != "" {
			return []model.SqlDatabase{{Name: name, Comment: "当前用户: " + c.oracleSchema}}, nil
		}
		return []model.SqlDatabase{{Name: name}}, nil
	}
	return nil, errors.New("不支持的数据库类型")
}

// ListSchemas 列出指定数据库的模式。
func (c *Conn) ListSchemas(database string) ([]model.SqlSchema, error) {
	ctx, cancel := ctxTimeout(30, 30)
	defer cancel()
	switch c.dialect {
	case DialectMySQL:
		if db := strings.TrimSpace(database); db != "" {
			return []model.SqlSchema{{Name: db}}, nil
		}
		rows, err := c.base.QueryContext(ctx, "SELECT SCHEMA_NAME FROM information_schema.SCHEMATA ORDER BY SCHEMA_NAME")
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		var out []model.SqlSchema
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				return nil, err
			}
			out = append(out, model.SqlSchema{Name: name})
		}
		return out, rows.Err()
	case DialectPostgres:
		db, err := c.dbFor(database)
		if err != nil {
			return nil, err
		}
		rows, err := db.QueryContext(ctx, "SELECT schema_name FROM information_schema.schemata WHERE schema_name NOT LIKE 'pg\\_%' AND schema_name <> 'information_schema' ORDER BY schema_name")
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		var out []model.SqlSchema
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				return nil, err
			}
			out = append(out, model.SqlSchema{Name: name})
		}
		return out, rows.Err()
	case DialectSQLServer:
		db, err := c.dbFor(database)
		if err != nil {
			return nil, err
		}
		rows, err := db.QueryContext(ctx, "SELECT name FROM sys.schemas WHERE name NOT IN ('sys','INFORMATION_SCHEMA') ORDER BY name")
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		var out []model.SqlSchema
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				return nil, err
			}
			out = append(out, model.SqlSchema{Name: name})
		}
		return out, rows.Err()
	case DialectOracle:
		rows, err := c.base.QueryContext(ctx, "SELECT username FROM all_users ORDER BY username")
		if err != nil {
			// 权限不足时回退为当前用户。
			if owner := c.oracleOwner(""); owner != "" {
				return []model.SqlSchema{{Name: owner}}, nil
			}
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		var out []model.SqlSchema
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				return nil, err
			}
			out = append(out, model.SqlSchema{Name: name})
		}
		return out, rows.Err()
	}
	return nil, errors.New("不支持的数据库类型")
}

// ListObjects 列出指定模式下的某种对象。
func (c *Conn) ListObjects(database, schema, objectType string) (model.SqlObjectList, error) {
	typ := normalizeObjectType(objectType)
	if typ == "" {
		return model.SqlObjectList{Supported: false, Message: fmt.Sprintf("不支持的对象类型: %s", objectType)}, nil
	}
	ctx, cancel := ctxTimeout(30, 30)
	defer cancel()
	switch c.dialect {
	case DialectMySQL:
		dbName, err := c.mysqlSchema(database, schema)
		if err != nil {
			return model.SqlObjectList{}, err
		}
		return c.mysqlListObjects(ctx, dbName, typ)
	case DialectPostgres:
		return c.pgListObjects(ctx, database, schema, typ)
	case DialectSQLServer:
		return c.mssqlListObjects(ctx, database, schema, typ)
	case DialectOracle:
		return c.oracleListObjects(ctx, schema, typ)
	}
	return model.SqlObjectList{Supported: false, Message: "不支持的数据库类型"}, nil
}

func (c *Conn) mysqlListObjects(ctx context.Context, dbName, typ string) (model.SqlObjectList, error) {
	res := model.SqlObjectList{Supported: true}
	var (
		rows *sql.Rows
		err  error
	)
	switch typ {
	case "table":
		rows, err = c.base.QueryContext(ctx, "SELECT TABLE_NAME, TABLE_COMMENT FROM information_schema.TABLES WHERE TABLE_SCHEMA = ? AND TABLE_TYPE = 'BASE TABLE' ORDER BY TABLE_NAME", dbName)
	case "view":
		rows, err = c.base.QueryContext(ctx, "SELECT TABLE_NAME FROM information_schema.VIEWS WHERE TABLE_SCHEMA = ? ORDER BY TABLE_NAME", dbName)
	case "function", "procedure":
		rows, err = c.base.QueryContext(ctx, "SELECT ROUTINE_NAME, ROUTINE_COMMENT FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA = ? AND ROUTINE_TYPE = ? ORDER BY ROUTINE_NAME", dbName, strings.ToUpper(typ))
	case "trigger":
		rows, err = c.base.QueryContext(ctx, "SELECT TRIGGER_NAME, EVENT_MANIPULATION, ACTION_TIMING, EVENT_OBJECT_TABLE FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA = ? ORDER BY TRIGGER_NAME", dbName)
	case "event":
		rows, err = c.base.QueryContext(ctx, "SELECT EVENT_NAME, STATUS, EVENT_TYPE FROM information_schema.EVENTS WHERE EVENT_SCHEMA = ? ORDER BY EVENT_NAME", dbName)
	default:
		return res, nil
	}
	if err != nil {
		return res, err
	}
	defer func() { _ = rows.Close() }()
	cols, _ := rows.Columns()
	for rows.Next() {
		vals := make([]sql.NullString, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return res, err
		}
		obj := model.SqlObject{Type: typ, Database: dbName, Schema: dbName, Name: vals[0].String}
		switch typ {
		case "table":
			if len(vals) > 1 {
				obj.Comment = vals[1].String
			}
		case "function", "procedure":
			if len(vals) > 1 {
				obj.Comment = vals[1].String
			}
		case "trigger":
			var parts []string
			if len(vals) > 1 && vals[1].String != "" {
				parts = append(parts, vals[1].String)
			}
			if len(vals) > 2 && vals[2].String != "" {
				parts = append(parts, vals[2].String)
			}
			if len(vals) > 3 && vals[3].String != "" {
				parts = append(parts, "ON "+vals[3].String)
			}
			obj.Extra = strings.Join(parts, " ")
		case "event":
			if len(vals) > 1 {
				obj.Extra = strings.TrimSpace(vals[1].String + " " + vals[2].String)
			}
		}
		res.Objects = append(res.Objects, obj)
	}
	return res, rows.Err()
}

func (c *Conn) pgListObjects(ctx context.Context, database, schema, typ string) (model.SqlObjectList, error) {
	res := model.SqlObjectList{Supported: true}
	if typ == "event" {
		return model.SqlObjectList{Supported: false, Message: "PostgreSQL 不支持事件(event)对象"}, nil
	}
	db, err := c.dbFor(database)
	if err != nil {
		return res, err
	}
	var query string
	args := []any{schema}
	switch typ {
	case "table":
		query = "SELECT table_name FROM information_schema.tables WHERE table_schema = $1 AND table_type = 'BASE TABLE' ORDER BY table_name"
	case "view":
		query = "SELECT table_name FROM information_schema.views WHERE table_schema = $1 ORDER BY table_name"
	case "function":
		query = "SELECT DISTINCT routine_name FROM information_schema.routines WHERE routine_schema = $1 AND routine_type = 'FUNCTION' ORDER BY routine_name"
	case "procedure":
		query = "SELECT DISTINCT routine_name FROM information_schema.routines WHERE routine_schema = $1 AND routine_type = 'PROCEDURE' ORDER BY routine_name"
	case "trigger":
		query = "SELECT DISTINCT trigger_name, event_manipulation, event_object_table FROM information_schema.triggers WHERE trigger_schema = $1 ORDER BY trigger_name"
	}
	if query == "" {
		return res, nil
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return res, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name string
		obj := model.SqlObject{Type: typ, Database: database, Schema: schema}
		if typ == "trigger" {
			var ev, tbl sql.NullString
			if err := rows.Scan(&name, &ev, &tbl); err != nil {
				return res, err
			}
			obj.Extra = strings.TrimSpace(ev.String + " ON " + tbl.String)
		} else {
			if err := rows.Scan(&name); err != nil {
				return res, err
			}
		}
		obj.Name = name
		res.Objects = append(res.Objects, obj)
	}
	return res, rows.Err()
}

func (c *Conn) mssqlListObjects(ctx context.Context, database, schema, typ string) (model.SqlObjectList, error) {
	res := model.SqlObjectList{Supported: true}
	if typ == "event" {
		return model.SqlObjectList{Supported: false, Message: "SQL Server 不支持事件(event)对象"}, nil
	}
	db, err := c.dbFor(database)
	if err != nil {
		return res, err
	}
	var query string
	switch typ {
	case "table":
		query = "SELECT t.name, CAST(ep.value AS NVARCHAR(MAX)) FROM sys.tables t JOIN sys.schemas s ON s.schema_id = t.schema_id LEFT JOIN sys.extended_properties ep ON ep.major_id = t.object_id AND ep.minor_id = 0 AND ep.name = 'MS_Description' WHERE s.name = @p1 ORDER BY t.name"
	case "view":
		query = "SELECT v.name, CAST(ep.value AS NVARCHAR(MAX)) FROM sys.views v JOIN sys.schemas s ON s.schema_id = v.schema_id LEFT JOIN sys.extended_properties ep ON ep.major_id = v.object_id AND ep.minor_id = 0 AND ep.name = 'MS_Description' WHERE s.name = @p1 ORDER BY v.name"
	case "function":
		query = "SELECT o.name FROM sys.objects o JOIN sys.schemas s ON s.schema_id = o.schema_id WHERE s.name = @p1 AND o.type IN ('FN','IF','TF','FS','FT') ORDER BY o.name"
	case "procedure":
		query = "SELECT o.name FROM sys.objects o JOIN sys.schemas s ON s.schema_id = o.schema_id WHERE s.name = @p1 AND o.type IN ('P','PC') ORDER BY o.name"
	case "trigger":
		query = "SELECT tr.name, OBJECT_NAME(tr.parent_id) FROM sys.triggers tr JOIN sys.tables t ON t.object_id = tr.parent_id JOIN sys.schemas s ON s.schema_id = t.schema_id WHERE s.name = @p1 ORDER BY tr.name"
	}
	if query == "" {
		return res, nil
	}
	rows, err := db.QueryContext(ctx, query, schema)
	if err != nil {
		return res, err
	}
	defer func() { _ = rows.Close() }()
	cols, _ := rows.Columns()
	for rows.Next() {
		vals := make([]sql.NullString, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return res, err
		}
		obj := model.SqlObject{Type: typ, Database: database, Schema: schema, Name: vals[0].String}
		if len(vals) > 1 && typ != "trigger" {
			obj.Comment = vals[1].String
		}
		if len(vals) > 1 && typ == "trigger" && vals[1].String != "" {
			obj.Extra = "ON " + vals[1].String
		}
		res.Objects = append(res.Objects, obj)
	}
	return res, rows.Err()
}

func (c *Conn) oracleListObjects(ctx context.Context, schema, typ string) (model.SqlObjectList, error) {
	res := model.SqlObjectList{Supported: true}
	if typ == "event" {
		return model.SqlObjectList{Supported: false, Message: "Oracle 不支持事件(event)对象"}, nil
	}
	owner := c.oracleOwner(schema)
	if owner == "" {
		return model.SqlObjectList{Supported: false, Message: "无法确定 Oracle 当前模式"}, nil
	}
	var query string
	switch typ {
	case "table":
		query = "SELECT table_name FROM all_tables WHERE owner = :1 ORDER BY table_name"
	case "view":
		query = "SELECT view_name FROM all_views WHERE owner = :1 ORDER BY view_name"
	case "function":
		query = "SELECT object_name FROM all_objects WHERE owner = :1 AND object_type = 'FUNCTION' ORDER BY object_name"
	case "procedure":
		query = "SELECT object_name FROM all_objects WHERE owner = :1 AND object_type = 'PROCEDURE' ORDER BY object_name"
	case "trigger":
		query = "SELECT trigger_name, triggering_event, table_name FROM all_triggers WHERE owner = :1 ORDER BY trigger_name"
	}
	if query == "" {
		return res, nil
	}
	rows, err := c.base.QueryContext(ctx, query, owner)
	if err != nil {
		return res, err
	}
	defer func() { _ = rows.Close() }()
	cols, _ := rows.Columns()
	isTrigger := typ == "trigger"
	for rows.Next() {
		vals := make([]sql.NullString, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return res, err
		}
		obj := model.SqlObject{Type: typ, Schema: owner, Database: "", Name: vals[0].String}
		if len(vals) > 1 {
			if isTrigger {
				obj.Extra = strings.TrimSpace(vals[1].String + " ON " + vals[2].String)
			} else {
				obj.Comment = vals[1].String
			}
		}
		res.Objects = append(res.Objects, obj)
	}
	return res, rows.Err()
}

// GetObjectDefinition 获取视图/函数/存储过程/触发器/事件的定义文本。
func (c *Conn) GetObjectDefinition(database, schema, objectType, name string) (model.SqlObjectDefinition, error) {
	typ := normalizeObjectType(objectType)
	out := model.SqlObjectDefinition{Database: database, Schema: schema, Name: name, Type: typ}
	if typ == "" || name == "" {
		return out, errors.New("对象类型或名称无效")
	}
	ctx, cancel := ctxTimeout(30, 30)
	defer cancel()

	switch c.dialect {
	case DialectMySQL:
		dbName, err := c.mysqlSchema(database, schema)
		if err != nil {
			return out, err
		}
		out.Schema = dbName
		ref := c.dialect.quoteIdent(dbName) + "." + c.dialect.quoteIdent(name)
		switch typ {
		case "view":
			def, err := firstRowLastCol(ctx, c.base, "SHOW CREATE VIEW "+ref)
			if err != nil {
				return out, err
			}
			out.Definition, out.Supported = def, true
			return out, nil
		case "function":
			def, err := firstRowLastCol(ctx, c.base, "SHOW CREATE FUNCTION "+ref)
			if err != nil {
				return out, err
			}
			out.Definition, out.Supported = def, true
			return out, nil
		case "procedure":
			def, err := firstRowLastCol(ctx, c.base, "SHOW CREATE PROCEDURE "+ref)
			if err != nil {
				return out, err
			}
			out.Definition, out.Supported = def, true
			return out, nil
		case "trigger":
			def, err := firstRowLastCol(ctx, c.base, "SHOW CREATE TRIGGER "+ref)
			if err != nil {
				return out, err
			}
			out.Definition, out.Supported = def, true
			return out, nil
		case "event":
			var body sql.NullString
			err := c.base.QueryRowContext(ctx, "SELECT event_definition FROM information_schema.EVENTS WHERE event_schema = ? AND event_name = ?", dbName, name).Scan(&body)
			if err != nil {
				return out, err
			}
			out.Definition, out.Supported = body.String, true
			return out, nil
		}
	case DialectPostgres:
		db, err := c.dbFor(database)
		if err != nil {
			return out, err
		}
		schemaName := strings.TrimSpace(schema)
		if schemaName == "" {
			schemaName = "public"
		}
		switch typ {
		case "view":
			reg := c.dialect.quoteIdent(schemaName) + "." + c.dialect.quoteIdent(name)
			var def sql.NullString
			if err := db.QueryRowContext(ctx, "SELECT pg_get_viewdef($1::regclass, true)", reg).Scan(&def); err != nil {
				return out, err
			}
			out.Definition, out.Supported = def.String, true
			return out, nil
		case "function", "procedure":
			var def sql.NullString
			err := db.QueryRowContext(ctx, "SELECT pg_get_functiondef(p.oid) FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace WHERE n.nspname = $1 AND p.proname = $2 ORDER BY p.pronargs DESC LIMIT 1", schemaName, name).Scan(&def)
			if err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					out.Supported = false
					out.Message = "未找到函数定义"
					return out, nil
				}
				return out, err
			}
			out.Definition, out.Supported = def.String, true
			return out, nil
		case "trigger":
			var def sql.NullString
			err := db.QueryRowContext(ctx, "SELECT pg_get_triggerdef(t.oid) FROM pg_trigger t JOIN pg_class cl ON cl.oid = t.tgrelid JOIN pg_namespace n ON n.oid = cl.relnamespace WHERE n.nspname = $1 AND t.tgname = $2 AND NOT t.tgisinternal LIMIT 1", schemaName, name).Scan(&def)
			if err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					out.Supported = false
					out.Message = "未找到触发器定义"
					return out, nil
				}
				return out, err
			}
			out.Definition, out.Supported = def.String, true
			return out, nil
		case "event":
			out.Supported = false
			out.Message = "PostgreSQL 不支持事件(event)对象"
			return out, nil
		}
	case DialectSQLServer:
		db, err := c.dbFor(database)
		if err != nil {
			return out, err
		}
		if typ == "event" {
			out.Supported = false
			out.Message = "SQL Server 不支持事件(event)对象"
			return out, nil
		}
		var def sql.NullString
		err = db.QueryRowContext(ctx, "SELECT m.definition FROM sys.sql_modules m JOIN sys.objects o ON o.object_id = m.object_id JOIN sys.schemas s ON s.schema_id = o.schema_id WHERE s.name = @p1 AND o.name = @p2", schema, name).Scan(&def)
		if (err != nil || !def.Valid) && typ == "trigger" {
			err = db.QueryRowContext(ctx, "SELECT OBJECT_DEFINITION(tr.object_id) FROM sys.triggers tr JOIN sys.objects t ON t.object_id = tr.parent_id JOIN sys.schemas s ON s.schema_id = t.schema_id WHERE s.name = @p1 AND tr.name = @p2", schema, name).Scan(&def)
		}
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				out.Supported = false
				out.Message = "未找到对象定义"
				return out, nil
			}
			return out, err
		}
		out.Definition, out.Supported = def.String, true
		return out, nil
	case DialectOracle:
		if typ == "event" {
			out.Supported = false
			out.Message = "Oracle 不支持事件(event)对象"
			return out, nil
		}
		owner := c.oracleOwner(schema)
		out.Schema = owner
		switch typ {
		case "view":
			var def sql.NullString
			if err := c.base.QueryRowContext(ctx, "SELECT text FROM all_views WHERE owner = :1 AND view_name = :2", owner, name).Scan(&def); err != nil {
				return out, err
			}
			out.Definition, out.Supported = def.String, true
			return out, nil
		case "function", "procedure":
			rows, err := c.base.QueryContext(ctx, "SELECT text FROM all_source WHERE owner = :1 AND name = :2 ORDER BY type, line", owner, name)
			if err != nil {
				return out, err
			}
			defer func() { _ = rows.Close() }()
			var sb strings.Builder
			for rows.Next() {
				var line sql.NullString
				if err := rows.Scan(&line); err != nil {
					return out, err
				}
				sb.WriteString(line.String)
			}
			if err := rows.Err(); err != nil {
				return out, err
			}
			if sb.Len() == 0 {
				out.Supported = false
				out.Message = "未找到对象定义"
				return out, nil
			}
			out.Definition, out.Supported = sb.String(), true
			return out, nil
		case "trigger":
			var body sql.NullString
			if err := c.base.QueryRowContext(ctx, "SELECT trigger_body FROM all_triggers WHERE owner = :1 AND trigger_name = :2", owner, name).Scan(&body); err != nil {
				return out, err
			}
			out.Definition, out.Supported = body.String, true
			return out, nil
		}
	}
	return out, errors.New("不支持的数据库类型")
}

// firstRowLastCol 执行返回结果的语句并取第一行最后一列(用于 SHOW CREATE)。
func firstRowLastCol(ctx context.Context, db *sql.DB, query string) (string, error) {
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return "", err
	}
	defer func() { _ = rows.Close() }()
	cols, err := rows.Columns()
	if err != nil {
		return "", err
	}
	if len(cols) == 0 {
		return "", errors.New("查询无返回列")
	}
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return "", err
		}
		return "", sql.ErrNoRows
	}
	vals := make([]sql.NullString, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := rows.Scan(ptrs...); err != nil {
		return "", err
	}
	return vals[len(cols)-1].String, rows.Err()
}
