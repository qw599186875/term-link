package sqlx

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"termlink/backend/model"
)

// isGeneratedColumn 判断列是否为数据库生成列(不可写)。
func isGeneratedColumn(c model.SqlColumn) bool {
	if c.AutoIncrement {
		return true
	}
	extra := strings.ToUpper(c.Extra)
	if strings.Contains(extra, "VIRTUAL GENERATED") || strings.Contains(extra, "STORED GENERATED") {
		return true
	}
	if strings.Contains(extra, "IDENTITY") {
		return true
	}
	return false
}

// columnEditable 列是否允许可视化编辑。
func columnEditable(c model.SqlColumn) bool {
	return !isGeneratedColumn(c) && !isBinaryType(c.DataType)
}

// TableBrowse 分页浏览表数据(含列元信息/主键/可编辑标记/总数)。
func (c *Conn) TableBrowse(req model.SqlTableDataRequest) (*model.SqlTableDataResult, error) {
	table := strings.TrimSpace(req.Table)
	if table == "" {
		return nil, errors.New("表名不能为空")
	}
	page := req.Page
	if page <= 0 {
		page = 1
	}
	pageSize := req.PageSize
	if pageSize <= 0 {
		pageSize = 50
	}
	if pageSize > 500 {
		pageSize = 500
	}
	started := time.Now()
	db, err := c.dbFor(req.Database)
	if err != nil {
		return nil, err
	}
	schemaName := c.resolveMetaSchema(req.Database, req.Schema)
	ctx, cancel := ctxTimeout(req.TimeoutSecs, 60)
	defer cancel()

	cols, _, err := c.tableColumns(ctx, db, schemaName, table)
	if err != nil {
		return nil, err
	}
	if len(cols) == 0 {
		return nil, fmt.Errorf("未找到表 %s 或无权访问", table)
	}
	indexes, pks, err := c.tableIndexes(ctx, db, schemaName, table)
	if err != nil {
		return nil, err
	}
	keyColumns := detectKeyColumns(cols, indexes, pks)
	editable := len(keyColumns) > 0
	readonlyReason := ""
	if !editable {
		readonlyReason = "该表没有主键或非空唯一索引，为避免误更新多行，数据仅支持只读浏览"
	}
	ref := c.dialect.tableRef(req.Database, schemaName, table)

	whereClause := ""
	if w := strings.TrimSpace(req.Where); w != "" {
		whereClause = " WHERE (" + w + ")"
	}
	var total int64
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+ref+whereClause).Scan(&total); err != nil {
		return nil, fmt.Errorf("统计行数失败: %w", err)
	}
	orderClause := ""
	orderCol := ""
	if ob := strings.TrimSpace(req.OrderBy); ob != "" {
		var found *model.SqlColumn
		for i := range cols {
			if strings.EqualFold(cols[i].Name, ob) {
				found = &cols[i]
				break
			}
		}
		if found == nil {
			return nil, fmt.Errorf("排序字段不存在: %s", ob)
		}
		orderCol = found.Name
		dir := "ASC"
		if strings.EqualFold(strings.TrimSpace(req.OrderDir), "desc") {
			dir = "DESC"
		}
		orderClause = " ORDER BY " + c.dialect.quoteIdent(orderCol) + " " + dir
	}
	offset := (page - 1) * pageSize
	var pageSQL string
	switch c.dialect {
	case DialectMySQL, DialectPostgres:
		pageSQL = fmt.Sprintf(" LIMIT %d OFFSET %d", pageSize, offset)
	case DialectSQLServer:
		if orderClause == "" {
			orderClause = " ORDER BY (SELECT NULL)"
		}
		pageSQL = fmt.Sprintf(" OFFSET %d ROWS FETCH NEXT %d ROWS ONLY", offset, pageSize)
	case DialectOracle:
		pageSQL = fmt.Sprintf(" OFFSET %d ROWS FETCH NEXT %d ROWS ONLY", offset, pageSize)
	}

	query := "SELECT * FROM " + ref + whereClause + orderClause + pageSQL
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	rcols, data, _, err := scanRows(rows, 0)
	if err != nil {
		return nil, err
	}
	metaByName := make(map[string]model.SqlColumn, len(cols))
	for _, col := range cols {
		metaByName[strings.ToLower(col.Name)] = col
	}
	pkSet := make(map[string]bool, len(pks))
	for _, pk := range pks {
		pkSet[strings.ToLower(pk)] = true
	}
	for i := range rcols {
		meta, ok := metaByName[strings.ToLower(rcols[i].Name)]
		if !ok {
			continue
		}
		rcols[i].DataType = meta.DataType
		rcols[i].Nullable = meta.Nullable
		rcols[i].IsPrimaryKey = pkSet[strings.ToLower(meta.Name)]
		rcols[i].AutoIncrement = isGeneratedColumn(meta)
		rcols[i].Editable = columnEditable(meta)
	}
	if data == nil {
		data = [][]model.SqlCell{}
	}
	return &model.SqlTableDataResult{
		Database:       req.Database,
		Schema:         schemaName,
		Table:          table,
		Columns:        rcols,
		Rows:           data,
		PrimaryKeys:    pks,
		KeyColumns:     keyColumns,
		Editable:       editable,
		ReadonlyReason: readonlyReason,
		Total:          total,
		Page:           page,
		PageSize:       pageSize,
		ElapsedMs:      time.Since(started).Milliseconds(),
	}, nil
}

// preparedStmt 准备执行的参数化语句。
type preparedStmt struct {
	action string
	sql    string
	args   []any
	cells  []model.SqlCell
}

// prepareTableChanges 校验变更并构造参数化语句。
func (c *Conn) prepareTableChanges(database, schema, table string, changes []model.SqlRowChange) ([]preparedStmt, error) {
	table = strings.TrimSpace(table)
	if table == "" {
		return nil, errors.New("表名不能为空")
	}
	if len(changes) == 0 {
		return nil, errors.New("没有待提交的变更")
	}
	db, err := c.dbFor(database)
	if err != nil {
		return nil, err
	}
	schemaName := c.resolveMetaSchema(database, schema)
	ctx, cancel := ctxTimeout(30, 30)
	defer cancel()
	cols, _, err := c.tableColumns(ctx, db, schemaName, table)
	if err != nil {
		return nil, err
	}
	if len(cols) == 0 {
		return nil, fmt.Errorf("未找到表 %s 或无权访问", table)
	}
	indexes, pks, err := c.tableIndexes(ctx, db, schemaName, table)
	if err != nil {
		return nil, err
	}
	keyColumns := detectKeyColumns(cols, indexes, pks)
	if len(keyColumns) == 0 {
		return nil, errors.New("该表没有主键或非空唯一索引，禁止可视化修改数据")
	}
	colByName := make(map[string]model.SqlColumn, len(cols))
	for _, col := range cols {
		colByName[col.Name] = col
	}
	// 主键/唯一键列大小写以元数据为准。
	keyCols := make([]model.SqlColumn, 0, len(keyColumns))
	for _, k := range keyColumns {
		col, ok := colByName[k]
		if !ok {
			for _, cand := range cols {
				if strings.EqualFold(cand.Name, k) {
					col, ok = cand, true
					break
				}
			}
		}
		if !ok {
			return nil, fmt.Errorf("键列不存在: %s", k)
		}
		keyCols = append(keyCols, col)
	}
	ref := c.dialect.tableRef(database, schemaName, table)

	out := make([]preparedStmt, 0, len(changes))
	for i, ch := range changes {
		st, buildErr := buildTableChangeStmt(c.dialect, ref, cols, keyCols, ch, i+1)
		if buildErr != nil {
			return nil, buildErr
		}
		out = append(out, st)
	}
	return out, nil
}

// buildTableChangeStmt 由单行变更构造参数化 SQL(纯函数, 便于单测覆盖)。
func buildTableChangeStmt(d Dialect, ref string, cols []model.SqlColumn, keyCols []model.SqlColumn, ch model.SqlRowChange, idx int) (preparedStmt, error) {
	if len(keyCols) == 0 {
		return preparedStmt{}, errors.New("该表没有主键或非空唯一索引，禁止可视化修改数据")
	}
	colByName := make(map[string]model.SqlColumn, len(cols))
	for _, col := range cols {
		colByName[col.Name] = col
	}
	for k := range ch.Values {
		if _, ok := colByName[k]; !ok {
			return preparedStmt{}, fmt.Errorf("第 %d 条变更: 未知列 %s", idx, k)
		}
	}
	validateKey := func() error {
		if len(ch.Key) == 0 {
			return fmt.Errorf("第 %d 条变更: 缺少主键/唯一键值", idx)
		}
		for k := range ch.Key {
			if _, ok := colByName[k]; !ok {
				return fmt.Errorf("第 %d 条变更: 主键/唯一键包含未知列 %s", idx, k)
			}
		}
		for _, kc := range keyCols {
			cell, ok := ch.Key[kc.Name]
			if !ok {
				return fmt.Errorf("第 %d 条变更: 缺少键列 %s", idx, kc.Name)
			}
			if cell.IsNull {
				return fmt.Errorf("第 %d 条变更: 键列 %s 不能为 NULL", idx, kc.Name)
			}
		}
		return nil
	}

	action := strings.ToLower(strings.TrimSpace(ch.Action))
	switch action {
	case "insert":
		if len(ch.Values) == 0 {
			return preparedStmt{}, fmt.Errorf("第 %d 条变更: 插入行没有列值", idx)
		}
		var names []string
		var args []any
		var cells []model.SqlCell
		for _, col := range cols {
			cell, ok := ch.Values[col.Name]
			if !ok {
				continue
			}
			if isGeneratedColumn(col) && cell.IsNull {
				continue // 自增/生成列未填时由数据库生成
			}
			if !columnEditable(col) {
				return preparedStmt{}, fmt.Errorf("第 %d 条变更: 列 %s 为自动生成或二进制列，不允许写入", idx, col.Name)
			}
			names = append(names, d.quoteIdent(col.Name))
			args = append(args, cellToArg(cell))
			cells = append(cells, cell)
		}
		if len(names) == 0 {
			return preparedStmt{}, fmt.Errorf("第 %d 条变更: 插入行没有可写入的列", idx)
		}
		phs := make([]string, len(names))
		for j := range names {
			phs[j] = d.placeholder(j + 1)
		}
		sqlText := "INSERT INTO " + ref + " (" + strings.Join(names, ", ") + ") VALUES (" + strings.Join(phs, ", ") + ")"
		return preparedStmt{action: action, sql: sqlText, args: args, cells: cells}, nil

	case "update":
		if err := validateKey(); err != nil {
			return preparedStmt{}, err
		}
		if len(ch.Values) == 0 {
			return preparedStmt{}, fmt.Errorf("第 %d 条变更: 更新行没有修改列", idx)
		}
		var sets []string
		var args []any
		var cells []model.SqlCell
		n := 1
		for _, col := range cols {
			cell, ok := ch.Values[col.Name]
			if !ok {
				continue
			}
			if !columnEditable(col) {
				return preparedStmt{}, fmt.Errorf("第 %d 条变更: 列 %s 为自动生成或二进制列，不允许修改", idx, col.Name)
			}
			sets = append(sets, d.quoteIdent(col.Name)+" = "+d.placeholder(n))
			args = append(args, cellToArg(cell))
			cells = append(cells, cell)
			n++
		}
		if len(sets) == 0 {
			return preparedStmt{}, fmt.Errorf("第 %d 条变更: 更新行没有可修改的列", idx)
		}
		var conds []string
		for _, kc := range keyCols {
			cell := ch.Key[kc.Name]
			conds = append(conds, d.quoteIdent(kc.Name)+" = "+d.placeholder(n))
			args = append(args, cellToArg(cell))
			cells = append(cells, cell)
			n++
		}
		sqlText := "UPDATE " + ref + " SET " + strings.Join(sets, ", ") + " WHERE " + strings.Join(conds, " AND ")
		return preparedStmt{action: action, sql: sqlText, args: args, cells: cells}, nil

	case "delete":
		if err := validateKey(); err != nil {
			return preparedStmt{}, err
		}
		var conds []string
		var args []any
		var cells []model.SqlCell
		for j, kc := range keyCols {
			cell := ch.Key[kc.Name]
			conds = append(conds, d.quoteIdent(kc.Name)+" = "+d.placeholder(j+1))
			args = append(args, cellToArg(cell))
			cells = append(cells, cell)
		}
		sqlText := "DELETE FROM " + ref + " WHERE " + strings.Join(conds, " AND ")
		return preparedStmt{action: action, sql: sqlText, args: args, cells: cells}, nil
	}
	return preparedStmt{}, fmt.Errorf("第 %d 条变更: 不支持的操作 %s", idx, ch.Action)
}

// renderPreview 生成可读 SQL 预览与语句列表。
func (c *Conn) renderPreview(stmts []preparedStmt) (string, []model.SqlPreviewStatement) {
	out := make([]model.SqlPreviewStatement, 0, len(stmts))
	parts := make([]string, 0, len(stmts))
	actionLabel := func(a string) string {
		switch a {
		case "insert":
			return "新增"
		case "update":
			return "修改"
		case "delete":
			return "删除"
		}
		return a
	}
	for i, st := range stmts {
		shown := c.dialect.renderSQL(st.sql, st.cells)
		args := make([]string, len(st.cells))
		for j, cell := range st.cells {
			if cell.IsNull {
				args[j] = "NULL"
			} else {
				args[j] = cell.Value
			}
		}
		out = append(out, model.SqlPreviewStatement{Action: st.action, SQL: shown, Args: args})
		parts = append(parts, fmt.Sprintf("-- %d. %s\n%s;", i+1, actionLabel(st.action), shown))
	}
	return strings.Join(parts, "\n\n"), out
}

// PreviewTableChanges 生成表格变更的 SQL 预览(不执行)。
func (c *Conn) PreviewTableChanges(req model.SqlTableChangeRequest) (*model.SqlTableChangeResult, error) {
	stmts, err := c.prepareTableChanges(req.Database, req.Schema, req.Table, req.Changes)
	if err != nil {
		return nil, err
	}
	preview, shown := c.renderPreview(stmts)
	return &model.SqlTableChangeResult{
		Preview:    preview,
		Statements: shown,
		Message:    fmt.Sprintf("共 %d 条变更", len(stmts)),
	}, nil
}

// ApplyTableChanges 在事务内参数化执行表格变更, 影响行数不符时整体回滚。
func (c *Conn) ApplyTableChanges(req model.SqlTableChangeRequest) (*model.SqlTableChangeResult, error) {
	stmts, err := c.prepareTableChanges(req.Database, req.Schema, req.Table, req.Changes)
	if err != nil {
		return nil, err
	}
	db, err := c.dbFor(req.Database)
	if err != nil {
		return nil, err
	}
	ctx, cancel := ctxTimeout(req.TimeoutSecs, 60)
	defer cancel()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("开启事务失败: %w", err)
	}
	var total int64
	for i, st := range stmts {
		res, execErr := tx.ExecContext(ctx, st.sql, st.args...)
		if execErr != nil {
			_ = tx.Rollback()
			return nil, fmt.Errorf("第 %d 条变更执行失败(已回滚): %w", i+1, execErr)
		}
		affected, _ := res.RowsAffected()
		switch st.action {
		case "update", "delete":
			if affected != 1 {
				_ = tx.Rollback()
				return nil, fmt.Errorf("第 %d 条%s影响 %d 行(期望 1 行), 数据可能已变化, 已回滚", i+1, map[string]string{"update": "修改", "delete": "删除"}[st.action], affected)
			}
		case "insert":
			if affected < 1 {
				_ = tx.Rollback()
				return nil, fmt.Errorf("第 %d 条新增未生效(影响 0 行), 已回滚", i+1)
			}
		}
		total += affected
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交事务失败: %w", err)
	}
	preview, shown := c.renderPreview(stmts)
	return &model.SqlTableChangeResult{
		Preview:      preview,
		Statements:   shown,
		AffectedRows: total,
		Applied:      true,
		Message:      fmt.Sprintf("已应用 %d 条变更, 影响 %d 行", len(stmts), total),
	}, nil
}
