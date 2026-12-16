package sqlx

import (
	"context"
	"errors"
	"fmt"
	"time"

	"termlink/backend/model"
)

// ExecuteQuery 执行 SQL 脚本(多语句)。
// 含写/DDL 且未带 ConfirmWrite 时返回 NeedsConfirm 与待确认预览, 不执行任何语句。
func (c *Conn) ExecuteQuery(req model.SqlQueryRequest) (*model.SqlQueryResult, error) {
	script := req.SQL
	if len(trimSpace(script)) == 0 {
		return nil, errors.New("SQL 不能为空")
	}
	maxRows := req.MaxRows
	if maxRows <= 0 {
		maxRows = 500
	}
	if maxRows > 5000 {
		maxRows = 5000
	}
	stmts := SplitStatements(script, c.dialect)
	if len(stmts) == 0 {
		return nil, errors.New("未解析到有效 SQL 语句")
	}
	type item struct {
		stmt    string
		kind    string
		keyword string
	}
	items := make([]item, 0, len(stmts))
	for _, s := range stmts {
		k, kw := ClassifyStatement(s)
		items = append(items, item{stmt: s, kind: k, keyword: kw})
	}
	startAll := time.Now()

	if !req.ConfirmWrite {
		needs := false
		pending := make([]model.SqlStatementResult, 0, len(items))
		var previews []string
		for i, it := range items {
			if it.kind == "write" || it.kind == "ddl" {
				needs = true
				label := "写操作"
				if it.kind == "ddl" {
					label = "DDL"
				}
				previews = append(previews, fmt.Sprintf("-- %d. [%s %s]\n%s;", i+1, label, it.keyword, trimRightSemicolon(it.stmt)))
			}
			pending = append(pending, model.SqlStatementResult{
				Statement: it.stmt,
				Kind:      it.kind,
				Message:   "待确认执行",
			})
		}
		if needs {
			return &model.SqlQueryResult{
				NeedsConfirm: true,
				Preview:      joinWithBlankLine(previews),
				Results:      pending,
				ElapsedMs:    time.Since(startAll).Milliseconds(),
			}, nil
		}
	}

	db, err := c.dbFor(req.Database)
	if err != nil {
		return nil, err
	}
	timeout := req.TimeoutSecs
	if timeout <= 0 {
		timeout = 60
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout)*time.Second)
	defer cancel()
	clearCancel := c.setCancel(cancel)
	defer clearCancel()

	result := &model.SqlQueryResult{}
	for i, it := range items {
		sr := model.SqlStatementResult{Statement: it.stmt, Kind: it.kind}
		started := time.Now()
		if it.kind == "query" {
			rows, qerr := db.QueryContext(ctx, it.stmt)
			if qerr != nil {
				return nil, wrapQueryErr(ctx, i+1, "执行", qerr)
			}
			cols, data, truncated, serr := scanRows(rows, maxRows)
			if serr != nil {
				return nil, wrapQueryErr(ctx, i+1, "读取结果", serr)
			}
			sr.Columns = cols
			sr.Rows = data
			sr.RowCount = len(data)
			sr.Truncated = truncated
			sr.Message = fmt.Sprintf("返回 %d 行", len(data))
			if truncated {
				sr.Message = fmt.Sprintf("返回 %d 行(已截断至最大 %d 行)", len(data), maxRows)
			}
		} else {
			res, eerr := db.ExecContext(ctx, it.stmt)
			if eerr != nil {
				return nil, wrapQueryErr(ctx, i+1, "执行", eerr)
			}
			affected, _ := res.RowsAffected()
			sr.AffectedRows = affected
			sr.Message = fmt.Sprintf("影响 %d 行", affected)
		}
		sr.ElapsedMs = time.Since(started).Milliseconds()
		result.Results = append(result.Results, sr)
	}
	result.ElapsedMs = time.Since(startAll).Milliseconds()
	return result, nil
}

func wrapQueryErr(ctx context.Context, idx int, verb string, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
		return fmt.Errorf("第 %d 条语句已取消", idx)
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("第 %d 条语句执行超时: %w", idx, err)
	}
	return fmt.Errorf("第 %d 条语句%s失败: %w", idx, verb, err)
}

func trimSpace(s string) string {
	start := 0
	for start < len(s) && (s[start] == ' ' || s[start] == '\t' || s[start] == '\n' || s[start] == '\r') {
		start++
	}
	end := len(s)
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\n' || s[end-1] == '\r') {
		end--
	}
	return s[start:end]
}

func trimRightSemicolon(s string) string {
	s = trimSpace(s)
	for len(s) > 0 && s[len(s)-1] == ';' {
		s = s[:len(s)-1]
	}
	return s
}

func joinWithBlankLine(parts []string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += "\n\n"
		}
		out += p
	}
	return out
}
