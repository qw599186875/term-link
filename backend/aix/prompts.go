package aix

import (
	"regexp"
	"strings"

	"termlink/backend/model"
)

// SQLAssistInput SQL 助手提示词输入。
type SQLAssistInput struct {
	Action     string // generate | optimize | explain
	Prompt     string // 生成模式: 自然语言需求
	SQL        string // 优化/解释模式: 待处理 SQL
	ErrorText  string // 最近一次执行报错(可选)
	Dialect    string // 数据库方言, 如 mysql / postgresql / oracle / sqlserver
	Database   string
	Schema     string
	SchemaText string // 库表结构 DDL 文本(可选)
}

// dialectLabel 返回方言展示名。
func dialectLabel(d string) string {
	switch strings.ToLower(strings.TrimSpace(d)) {
	case "mysql", "mariadb":
		return "MySQL"
	case "postgresql", "postgres":
		return "PostgreSQL"
	case "oracle":
		return "Oracle"
	case "sqlserver", "mssql":
		return "SQL Server"
	case "":
		return "通用 SQL"
	default:
		return d
	}
}

// BuildSQLMessages 构建 SQL 助手的 system + user 消息。
func BuildSQLMessages(in SQLAssistInput) []ChatMessage {
	dialect := dialectLabel(in.Dialect)
	system := strings.Join([]string{
		"你是一名资深数据库工程师, 擅长编写与优化 SQL。",
		"请严格遵守以下要求:",
		"1. 只输出与当前任务相关的 SQL 与必要的中文说明, 不要寒暄, 不要重复用户的问题。",
		"2. 需要给出 SQL 时, 必须放在 ```sql 代码块中; 说明文字放在代码块前后。",
		"3. 严格使用指定方言的语法(" + dialect + "), 不要臆造不存在的表名、字段名或函数;",
		"   如果缺少必要信息, 请在说明中明确指出还需要哪些信息, 不要编造。",
		"4. 优先给出一个可直接执行的方案; 如有备选方案, 在说明中简要提及即可。",
		"5. 你只提供 SQL 建议, 不会也不应声称已经执行了语句。",
	}, "\n")

	var b strings.Builder
	b.WriteString("数据库方言: ")
	b.WriteString(dialect)
	b.WriteString("\n")
	if in.Database != "" {
		b.WriteString("当前数据库: ")
		b.WriteString(in.Database)
		b.WriteString("\n")
	}
	if in.Schema != "" {
		b.WriteString("当前 Schema: ")
		b.WriteString(in.Schema)
		b.WriteString("\n")
	}
	if strings.TrimSpace(in.SchemaText) != "" {
		b.WriteString("\n【库表结构】\n")
		b.WriteString(strings.TrimSpace(in.SchemaText))
		b.WriteString("\n")
	} else {
		b.WriteString("\n【库表结构】\n(未提供表结构; 请尽量使用需求中提到的表名, 并在缺少字段信息时说明假设)\n")
	}
	if strings.TrimSpace(in.ErrorText) != "" {
		b.WriteString("\n【最近一次执行报错】\n")
		b.WriteString(truncateRunes(strings.TrimSpace(in.ErrorText), 1500))
		b.WriteString("\n")
	}

	switch in.Action {
	case model.AISqlActionOptimize:
		b.WriteString("\n【待优化 SQL】\n```sql\n")
		b.WriteString(strings.TrimSpace(in.SQL))
		b.WriteString("\n```\n")
		b.WriteString("\n请分析该 SQL 的正确性与性能问题, 用简洁条目列出优化点, 然后给出优化后的完整 SQL(放在 ```sql 代码块中)。")
	case model.AISqlActionExplain:
		b.WriteString("\n【待解释 SQL】\n```sql\n")
		b.WriteString(strings.TrimSpace(in.SQL))
		b.WriteString("\n```\n")
		b.WriteString("\n请解释该 SQL 的作用、执行逻辑(可按子句分段说明)与潜在风险; 如发现问题, 给出修改建议即可。")
	default: // generate
		b.WriteString("\n【需求】\n")
		b.WriteString(strings.TrimSpace(in.Prompt))
		b.WriteString("\n\n请根据需求生成 SQL, 放在 ```sql 代码块中, 并简要说明关键设计(如索引利用、分页、NULL 处理)。")
	}

	return []ChatMessage{
		{Role: "system", Content: system},
		{Role: "user", Content: b.String()},
	}
}

// sqlFenceLang SQL 相关代码块语言标记。
var sqlFenceLangs = map[string]struct{}{
	"sql": {}, "mysql": {}, "mariadb": {}, "postgresql": {}, "postgres": {},
	"plsql": {}, "oracle": {}, "tsql": {}, "mssql": {}, "sqlite": {}, "sqlserver": {},
}

// sqlLeadingRe 判断代码块内容是否像 SQL(无语言标记时兜底)。
var sqlLeadingRe = regexp.MustCompile(`(?i)^\s*(select|with|insert|update|delete|merge|create|alter|drop|truncate|show|explain|describe|desc|use|set|grant|revoke|call|pragma)\b`)

// fenceRe 匹配 markdown 代码块(非贪婪, 跨行)。
var fenceRe = regexp.MustCompile("(?s)```([A-Za-z0-9_+-]*)[ \t]*\r?\n(.*?)```")

// ExtractSQL 从模型回复中提取 SQL。
// 优先取最后一个语言标记为 sql/空 的代码块; 无匹配时检查最后一个代码块内容是否像 SQL。
// 没有可用 SQL 时返回空字符串(调用方只展示说明文本)。
func ExtractSQL(content string) string {
	matches := fenceRe.FindAllStringSubmatch(content, -1)
	if len(matches) == 0 {
		return ""
	}
	pick := ""
	for _, m := range matches {
		lang := strings.ToLower(strings.TrimSpace(m[1]))
		code := strings.TrimSpace(m[2])
		if code == "" {
			continue
		}
		if lang == "" {
			// 无语言标记的代码块仅在内容像 SQL 时采用, 避免把示例输出当成 SQL。
			if sqlLeadingRe.MatchString(code) {
				pick = code
			}
			continue
		}
		if _, ok := sqlFenceLangs[lang]; ok {
			pick = code
		}
	}
	if pick != "" {
		return pick
	}
	// 无语言标记或非 sql 标记: 检查最后一个代码块是否以 SQL 关键字开头。
	last := strings.TrimSpace(matches[len(matches)-1][2])
	if last != "" && sqlLeadingRe.MatchString(last) {
		return last
	}
	return ""
}
