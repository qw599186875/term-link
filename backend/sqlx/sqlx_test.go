package sqlx

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"

	"termlink/backend/model"
)

func TestParseConnConfigAndDSN(t *testing.T) {
	// MySQL: 默认端口/字符集/TLS 与 props JSON 合并。
	p, err := parseConnConfig(ConnectConfig{
		Protocol: "mysql",
		Host:     "db.local",
		Username: "root",
		Password: "p@ss",
		Extra:    map[string]string{"database": "app", "charset": "utf8mb4", "props": `{"tlsMode":"skip-verify","loc":"UTC"}`},
		Secrets:  map[string]string{"token": "s3"},
	})
	if err != nil {
		t.Fatalf("mysql 配置解析失败: %v", err)
	}
	if p.port != 3306 || p.database != "app" || p.charset != "utf8mb4" || p.tlsMode != "skip-verify" {
		t.Fatalf("mysql 参数解析异常: %+v", p)
	}
	dsn := buildDSN(p, "")
	cfg, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("mysql DSN 非法: %v (%s)", err, dsn)
	}
	if cfg.DBName != "app" || cfg.ParseTime != true || cfg.TLSConfig != "skip-verify" || cfg.Loc == nil || cfg.Loc.String() != "UTC" || cfg.Params["token"] != "s3" {
		t.Fatalf("mysql DSN 内容异常: %+v", cfg)
	}
	if cfg2, err := mysqldriver.ParseDSN(buildDSN(p, "other")); err != nil || cfg2.DBName != "other" {
		t.Fatalf("mysql 切换数据库 DSN 异常: %v %+v", err, cfg2)
	}

	// PostgreSQL: 默认端口与库名, schema 转为 search_path。
	p, err = parseConnConfig(ConnectConfig{
		Protocol: "postgresql", Host: "pg.local", Port: 15432, Username: "pg", Password: "secret",
		Extra: map[string]string{"schema": "sales", "sslmode": "disable"},
	})
	if err != nil {
		t.Fatalf("pg 配置解析失败: %v", err)
	}
	if p.database != "postgres" || p.sslMode != "disable" {
		t.Fatalf("pg 默认值异常: %+v", p)
	}
	u, err := url.Parse(buildDSN(p, "analytics"))
	if err != nil {
		t.Fatalf("pg DSN 非法: %v", err)
	}
	if u.Scheme != "postgres" || u.Path != "/analytics" || u.Query().Get("search_path") != "sales" || u.Query().Get("sslmode") != "disable" || u.Query().Get("connect_timeout") != "10" {
		t.Fatalf("pg DSN 异常: %s", u.String())
	}
	if u.User.Username() != "pg" {
		t.Fatalf("pg 用户名未编码")
	}
	if pw, _ := u.User.Password(); pw != "secret" {
		t.Fatalf("pg 密码未编码")
	}

	// SQL Server: 默认库 master, instance/encrypt/trustServerCertificate。
	p, err = parseConnConfig(ConnectConfig{
		Protocol: "sqlserver", Host: "ms.local", Username: "sa", Password: "P@ss",
		Extra: map[string]string{"instance": "SQLEXPRESS", "encrypt": "true"},
	})
	if err != nil {
		t.Fatalf("mssql 配置解析失败: %v", err)
	}
	u, err = url.Parse(buildDSN(p, ""))
	if err != nil {
		t.Fatalf("mssql DSN 非法: %v", err)
	}
	if u.Scheme != "sqlserver" || u.Path != "/SQLEXPRESS" || u.Query().Get("database") != "master" || u.Query().Get("encrypt") != "true" || u.Query().Get("TrustServerCertificate") != "true" {
		t.Fatalf("mssql DSN 异常: %s", u.String())
	}

	// Oracle: 服务名连接与 SID 连接。
	p, err = parseConnConfig(ConnectConfig{
		Protocol: "oracle", Host: "ora.local", Username: "system", Password: "oracle",
		Extra: map[string]string{"serviceName": "ORCLPDB1", "attach": "x"},
	})
	if err != nil {
		t.Fatalf("oracle 配置解析失败: %v", err)
	}
	u, err = url.Parse(buildDSN(p, ""))
	if err != nil {
		t.Fatalf("oracle DSN 非法: %v", err)
	}
	if u.Scheme != "oracle" || u.Path != "/ORCLPDB1" || u.Port() != "1521" {
		t.Fatalf("oracle 服务名 DSN 异常: %s", u.String())
	}
	p, err = parseConnConfig(ConnectConfig{Protocol: "oracle", Host: "ora.local", Extra: map[string]string{"connectType": "sid", "sid": "XE"}})
	if err != nil {
		t.Fatalf("oracle SID 配置解析失败: %v", err)
	}
	if !strings.Contains(buildDSN(p, ""), "SID=XE") {
		t.Fatalf("oracle SID DSN 缺少 SID: %s", buildDSN(p, ""))
	}
	if _, err := parseConnConfig(ConnectConfig{Protocol: "oracle", Host: "ora.local"}); err == nil {
		t.Fatal("oracle 未填服务名/SID 应报错")
	}
	if _, err := parseConnConfig(ConnectConfig{Protocol: "mysql", Extra: map[string]string{"tlsMode": "weird"}}); err == nil {
		t.Fatal("空主机会被先拦截或 TLS 模式校验")
	}
	if _, err := parseConnConfig(ConnectConfig{Protocol: "mysql", Host: "h", Extra: map[string]string{"tlsMode": "weird"}}); err == nil {
		t.Fatal("非法 tlsMode 应报错")
	}
	if _, err := parseConnConfig(ConnectConfig{Protocol: "mysql", Host: "h", Extra: map[string]string{"props": "{bad"}}); err == nil {
		t.Fatal("非法 props JSON 应报错")
	}
}

func TestDialectHelpers(t *testing.T) {
	if got := DialectMySQL.quoteIdent("a`b"); got != "`a``b`" {
		t.Fatalf("mysql 标识符引用错误: %s", got)
	}
	if got := DialectSQLServer.quoteIdent("a]b"); got != "[a]]b]" {
		t.Fatalf("mssql 标识符引用错误: %s", got)
	}
	if got := DialectPostgres.quoteIdent(`a"b`); got != `"a""b"` {
		t.Fatalf("pg 标识符引用错误: %s", got)
	}
	if DialectMySQL.placeholder(2) != "?" || DialectPostgres.placeholder(2) != "$2" ||
		DialectSQLServer.placeholder(3) != "@p3" || DialectOracle.placeholder(1) != ":1" {
		t.Fatal("占位符生成错误")
	}
	if ref := DialectMySQL.tableRef("db", "db", "t"); ref != "`db`.`t`" {
		t.Fatalf("mysql 表引用错误: %s", ref)
	}
	if ref := DialectPostgres.tableRef("db", "public", "t"); ref != `"public"."t"` {
		t.Fatalf("pg 表引用错误: %s", ref)
	}
	if ref := DialectOracle.tableRef("", "scott", "t"); ref != `"SCOTT"."t"` {
		t.Fatalf("oracle 表引用错误: %s", ref)
	}

	cells := []model.SqlCell{{Value: "O'Brien"}, {IsNull: true}, {Value: "x"}}
	if got := DialectMySQL.renderSQL("UPDATE t SET a = ?, b = ?, c = ? WHERE `id` = ?", []model.SqlCell{{Value: "O'k"}, {IsNull: true}}); got != "UPDATE t SET a = 'O''k', b = NULL, c = ? WHERE `id` = ?" {
		t.Fatalf("mysql SQL 预览替换错误: %s", got)
	}
	if got := DialectPostgres.renderSQL("UPDATE t SET a = $1, b = $2 WHERE id = $1", []model.SqlCell{{Value: "v"}, {IsNull: true}}); got != "UPDATE t SET a = 'v', b = NULL WHERE id = 'v'" {
		t.Fatalf("pg SQL 预览替换错误: %s", got)
	}
	if got := DialectSQLServer.renderSQL("UPDATE t SET a = @p2 WHERE id = @p1", cells[:2]); got != "UPDATE t SET a = NULL WHERE id = N'O''Brien'" {
		t.Fatalf("mssql SQL 预览替换错误: %s", got)
	}
	if got := DialectOracle.renderSQL("DELETE FROM t WHERE id = :1", cells[2:]); got != "DELETE FROM t WHERE id = 'x'" {
		t.Fatalf("oracle SQL 预览替换错误: %s", got)
	}
}

func TestSplitStatements(t *testing.T) {
	mysqlScript := `
-- 查询一
SELECT 1; /* 注释; */ SELECT 'a;b' AS v;
# mysql 行注释;
INSERT INTO t VALUES (1, 'x;y', "z;w");
`
	got := SplitStatements(mysqlScript, DialectMySQL)
	if len(got) != 3 {
		t.Fatalf("mysql 拆分数量错误: %d %#v", len(got), got)
	}
	if !strings.HasPrefix(got[0], "-- 查询一") || !strings.Contains(got[1], "'a;b'") || !strings.Contains(got[2], `"z;w"`) {
		t.Fatalf("mysql 拆分内容错误: %#v", got)
	}

	pgScript := `SELECT $$a;b$$;
CREATE FUNCTION f() RETURNS int AS $body$ BEGIN RETURN 1; END; $body$ LANGUAGE plpgsql;
SELECT 2;`
	got = SplitStatements(pgScript, DialectPostgres)
	if len(got) != 3 {
		t.Fatalf("pg 拆分数量错误: %d %#v", len(got), got)
	}
	if !strings.Contains(got[1], "RETURN 1; END;") {
		t.Fatalf("pg 美元引用块被错误拆分: %#v", got)
	}

	mssqlScript := "SELECT [a;b] FROM t;\nUPDATE t SET x = 1;"
	got = SplitStatements(mssqlScript, DialectSQLServer)
	if len(got) != 2 {
		t.Fatalf("mssql 拆分数量错误: %d %#v", len(got), got)
	}

	oracleScript := `CREATE OR REPLACE PROCEDURE p IS
BEGIN
  IF 1 = 1 THEN
    UPDATE t SET x = 1;
  END IF;
  SELECT CASE WHEN 1 = 1 THEN 1 ELSE 2 END INTO v FROM dual;
END p;
/
SELECT 1 FROM dual;`
	got = SplitStatements(oracleScript, DialectOracle)
	if len(got) != 2 {
		t.Fatalf("oracle PL/SQL 拆分数量错误: %d %#v", len(got), got)
	}
	if !strings.Contains(got[0], "END IF;") || !strings.Contains(got[0], "FROM dual;") || !strings.HasPrefix(got[1], "SELECT 1") {
		t.Fatalf("oracle PL/SQL 拆分内容错误: %#v", got)
	}
}

func TestClassifyStatement(t *testing.T) {
	cases := []struct {
		sql  string
		kind string
		kw   string
	}{
		{"  -- 注释\n SELECT * FROM t", "query", "SELECT"},
		{"/* c */ WITH x AS (SELECT 1) SELECT * FROM x", "query", "SELECT"},
		{"WITH x AS (SELECT 1) UPDATE t SET a = 1", "write", "UPDATE"},
		{"WITH x AS (DELETE FROM t RETURNING *) SELECT * FROM x", "query", "SELECT"},
		{"insert into t values (1)", "write", "INSERT"},
		{"CREATE TABLE t(id int)", "ddl", "CREATE"},
		{"SHOW TABLES", "query", "SHOW"},
		{"EXPLAIN SELECT 1", "query", "EXPLAIN"},
		{"BEGIN", "other", "BEGIN"},
		{"(SELECT 1) UNION (SELECT 2)", "query", "SELECT"},
		{"CALL proc()", "write", "CALL"},
		{"DROP VIEW v", "ddl", "DROP"},
	}
	for _, c := range cases {
		kind, kw := ClassifyStatement(c.sql)
		if kind != c.kind || kw != c.kw {
			t.Errorf("ClassifyStatement(%q) = (%s,%s), want (%s,%s)", c.sql, kind, kw, c.kind, c.kw)
		}
	}
}

func TestDetectKeyColumns(t *testing.T) {
	cols := []model.SqlColumn{
		{Name: "id", Nullable: false},
		{Name: "code", Nullable: false},
		{Name: "email", Nullable: true},
	}
	if got := detectKeyColumns(cols, []model.SqlIndex{{Name: "uk", Unique: true, Columns: []string{"code"}}}, []string{"id"}); len(got) != 1 || got[0] != "id" {
		t.Fatalf("应优先主键: %#v", got)
	}
	if got := detectKeyColumns(cols, []model.SqlIndex{{Name: "uk", Unique: true, Columns: []string{"code"}}}, nil); len(got) != 1 || got[0] != "code" {
		t.Fatalf("应回退非空唯一索引: %#v", got)
	}
	if got := detectKeyColumns(cols, []model.SqlIndex{{Name: "uk", Unique: true, Columns: []string{"email"}}}, nil); len(got) != 0 {
		t.Fatalf("可空唯一索引不应作为键: %#v", got)
	}
	if got := detectKeyColumns(cols, []model.SqlIndex{{Name: "idx", Unique: false, Columns: []string{"code"}}}, nil); len(got) != 0 {
		t.Fatalf("非唯一索引不应作为键: %#v", got)
	}
	if got := detectKeyColumns(cols, []model.SqlIndex{{Name: "uk", Unique: true, Columns: []string{"missing"}}}, nil); len(got) != 0 {
		t.Fatalf("未知列唯一索引不应作为键: %#v", got)
	}
}

func TestBuildTableChangeStmtAndPreview(t *testing.T) {
	cols := []model.SqlColumn{
		{Name: "id", DataType: "int", Nullable: false, AutoIncrement: true, IsPrimaryKey: true},
		{Name: "name", DataType: "varchar(50)", Nullable: false},
		{Name: "note", DataType: "text", Nullable: true},
		{Name: "blob_col", DataType: "blob", Nullable: true},
	}
	keys := cols[:1]
	ref := "`db`.`users`"

	// 新增: 自增列 NULL 跳过, 普通列参数化。
	st, err := buildTableChangeStmt(DialectMySQL, ref, cols, keys, model.SqlRowChange{
		Action: "insert",
		Values: map[string]model.SqlCell{
			"id":   {IsNull: true},
			"name": {Value: "O'Neil"},
			"note": {IsNull: true},
		},
	}, 1)
	if err != nil {
		t.Fatalf("构造插入语句失败: %v", err)
	}
	if st.sql != "INSERT INTO `db`.`users` (`name`, `note`) VALUES (?, ?)" {
		t.Fatalf("插入 SQL 错误: %s", st.sql)
	}
	if len(st.args) != 2 || st.args[0] != "O'Neil" || st.args[1] != nil {
		t.Fatalf("插入参数错误: %#v", st.args)
	}
	if strings.Contains(st.sql, "id") {
		t.Fatalf("自增列 NULL 应跳过: %s", st.sql)
	}

	// 修改: 值与键都参数化; 预览转义单引号。
	st, err = buildTableChangeStmt(DialectMySQL, ref, cols, keys, model.SqlRowChange{
		Action: "update",
		Key:    map[string]model.SqlCell{"id": {Value: "5"}},
		Values: map[string]model.SqlCell{"name": {Value: "O'Neil"}},
	}, 2)
	if err != nil {
		t.Fatalf("构造更新语句失败: %v", err)
	}
	if st.sql != "UPDATE `db`.`users` SET `name` = ? WHERE `id` = ?" {
		t.Fatalf("更新 SQL 错误: %s", st.sql)
	}
	c := &Conn{dialect: DialectMySQL}
	preview, shown := c.renderPreview([]preparedStmt{st})
	if !strings.Contains(preview, "UPDATE `db`.`users` SET `name` = 'O''Neil' WHERE `id` = '5';") {
		t.Fatalf("预览 SQL 错误: %s", preview)
	}
	if len(shown) != 1 || shown[0].Action != "update" {
		t.Fatalf("预览语句列表错误: %#v", shown)
	}

	// 删除: PostgreSQL 占位符。
	st, err = buildTableChangeStmt(DialectPostgres, `"public"."users"`, cols, keys, model.SqlRowChange{
		Action: "delete",
		Key:    map[string]model.SqlCell{"id": {Value: "9"}},
	}, 3)
	if err != nil || st.sql != `DELETE FROM "public"."users" WHERE "id" = $1` {
		t.Fatalf("删除 SQL 错误: %v %s", err, st.sql)
	}

	// 缺少键值应拒绝。
	if _, err := buildTableChangeStmt(DialectMySQL, ref, cols, keys, model.SqlRowChange{Action: "update", Values: map[string]model.SqlCell{"name": {Value: "x"}}}, 1); err == nil {
		t.Fatal("缺少键值应报错")
	}
	if _, err := buildTableChangeStmt(DialectMySQL, ref, cols, keys, model.SqlRowChange{Action: "delete", Key: map[string]model.SqlCell{"id": {IsNull: true}}}, 1); err == nil {
		t.Fatal("键值为 NULL 应报错")
	}
	// 无主键/唯一键应拒绝。
	if _, err := buildTableChangeStmt(DialectMySQL, ref, cols, nil, model.SqlRowChange{Action: "delete", Key: map[string]model.SqlCell{"id": {Value: "1"}}}, 1); err == nil {
		t.Fatal("无键列应拒绝修改")
	}
	// 二进制/自增列不允许显式修改。
	if _, err := buildTableChangeStmt(DialectMySQL, ref, cols, keys, model.SqlRowChange{Action: "update", Key: map[string]model.SqlCell{"id": {Value: "1"}}, Values: map[string]model.SqlCell{"blob_col": {Value: "x"}}}, 1); err == nil {
		t.Fatal("二进制列应拒绝修改")
	}
	if _, err := buildTableChangeStmt(DialectMySQL, ref, cols, keys, model.SqlRowChange{Action: "update", Key: map[string]model.SqlCell{"id": {Value: "1"}}, Values: map[string]model.SqlCell{"missing": {Value: "x"}}}, 1); err == nil {
		t.Fatal("未知列应报错")
	}
	if _, err := buildTableChangeStmt(DialectMySQL, ref, cols, keys, model.SqlRowChange{Action: "upsert"}, 1); err == nil {
		t.Fatal("不支持的 action 应报错")
	}
}

func TestToCell(t *testing.T) {
	if c := toCell(nil); !c.IsNull {
		t.Fatal("nil 应标记 NULL")
	}
	if c := toCell([]byte("hello")); c.IsNull || c.IsBinary || c.Value != "hello" {
		t.Fatalf("文本字节转换错误: %+v", c)
	}
	bin := toCell([]byte{0x00, 0x01, 0xff})
	if !bin.IsBinary || bin.Value == "" {
		t.Fatalf("二进制应 base64 标记: %+v", bin)
	}
	tm := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if c := toCell(tm); c.Value != "2026-01-02 03:04:05" {
		t.Fatalf("时间格式错误: %+v", c)
	}
	if c := toCell(int64(42)); c.Value != "42" {
		t.Fatalf("整数转换错误: %+v", c)
	}
	long := strings.Repeat("a", maxCellBytes+10)
	if c := toCell(long); !c.Truncated || len(c.Value) > maxCellBytes {
		t.Fatalf("超长文本未截断: truncated=%v len=%d", c.Truncated, len(c.Value))
	}
}

func TestParsePropsJSON(t *testing.T) {
	m, err := parsePropsJSON(`{"s":"x","n":12,"b":true,"o":{"a":1},"nil":null}`)
	if err != nil {
		t.Fatal(err)
	}
	if m["s"] != "x" || m["n"] != "12" || m["b"] != "true" || m["nil"] != "" || !strings.Contains(m["o"], `"a":1`) {
		raw, _ := json.Marshal(m)
		t.Fatalf("props 解析异常: %s", raw)
	}
	if _, err := parsePropsJSON("[]"); err == nil {
		t.Fatal("非对象 JSON 应报错")
	}
}
