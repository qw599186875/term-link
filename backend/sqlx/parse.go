package sqlx

import (
	"strings"
)

// SplitStatements 将 SQL 脚本拆分为独立语句。
// 处理单/双引号、反引号、方括号、行注释/块注释、PostgreSQL 美元引用与 Oracle PL/SQL 块。
func SplitStatements(script string, d Dialect) []string {
	var out []string
	var b strings.Builder
	n := len(script)
	i := 0
	inSingle, inDouble, inBacktick, inBracket := false, false, false, false
	lineComment, blockComment := false, false
	dollarTag := ""
	lineHasToken := false

	// Oracle PL/SQL 块跟踪。
	plsql := false
	plsqlClosed := false
	beginDepth := 0
	stmtFirstWord := ""
	seenCreate := false
	packageCounted := false

	flush := func() {
		s := strings.TrimSpace(b.String())
		if s != "" {
			out = append(out, s)
		}
		b.Reset()
		plsql = false
		plsqlClosed = false
		beginDepth = 0
		stmtFirstWord = ""
		seenCreate = false
		packageCounted = false
		lineHasToken = false
	}

	for i < n {
		c := script[i]

		if dollarTag != "" {
			if strings.HasPrefix(script[i:], dollarTag) {
				b.WriteString(dollarTag)
				i += len(dollarTag)
				dollarTag = ""
				lineHasToken = true
				continue
			}
			if c == '\n' {
				lineHasToken = false
			} else if c != ' ' && c != '\t' && c != '\r' {
				lineHasToken = true
			}
			b.WriteByte(c)
			i++
			continue
		}

		if inSingle {
			b.WriteByte(c)
			if c == '\n' {
				lineHasToken = false
			} else {
				lineHasToken = true
			}
			if c == '\\' && d == DialectMySQL && i+1 < n {
				b.WriteByte(script[i+1])
				i += 2
				continue
			}
			if c == '\'' {
				if i+1 < n && script[i+1] == '\'' {
					b.WriteByte('\'')
					i += 2
					continue
				}
				inSingle = false
			}
			i++
			continue
		}

		if inDouble {
			b.WriteByte(c)
			if c == '\n' {
				lineHasToken = false
			} else {
				lineHasToken = true
			}
			if c == '"' {
				if i+1 < n && script[i+1] == '"' {
					b.WriteByte('"')
					i += 2
					continue
				}
				inDouble = false
			}
			i++
			continue
		}

		if inBacktick {
			b.WriteByte(c)
			if c == '`' {
				if i+1 < n && script[i+1] == '`' {
					b.WriteByte('`')
					i += 2
					continue
				}
				inBacktick = false
			}
			i++
			continue
		}

		if inBracket {
			b.WriteByte(c)
			if c == ']' {
				if i+1 < n && script[i+1] == ']' {
					b.WriteByte(']')
					i += 2
					continue
				}
				inBracket = false
			}
			i++
			continue
		}

		if lineComment {
			b.WriteByte(c)
			if c == '\n' {
				lineComment = false
				lineHasToken = false
			}
			i++
			continue
		}

		if blockComment {
			b.WriteByte(c)
			if c == '*' && i+1 < n && script[i+1] == '/' {
				b.WriteByte('/')
				i += 2
				blockComment = false
				lineHasToken = true
				continue
			}
			if c == '\n' {
				lineHasToken = false
			}
			i++
			continue
		}

		// 常规区域。
		if c == '-' && i+1 < n && script[i+1] == '-' {
			lineComment = true
			b.WriteString("--")
			i += 2
			lineHasToken = true
			continue
		}
		if c == '#' && d == DialectMySQL {
			lineComment = true
			b.WriteByte('#')
			i++
			lineHasToken = true
			continue
		}
		if c == '/' && i+1 < n && script[i+1] == '*' {
			blockComment = true
			b.WriteString("/*")
			i += 2
			lineHasToken = true
			continue
		}
		if c == '/' && d == DialectOracle && !lineHasToken && restOfLineBlank(script, i+1) {
			// SQL*Plus 独立的 "/" 行作为语句终止符。
			flush()
			i = skipToLineEnd(script, i)
			continue
		}
		if c == '\'' {
			inSingle = true
			b.WriteByte(c)
			i++
			lineHasToken = true
			continue
		}
		if c == '"' {
			inDouble = true
			b.WriteByte(c)
			i++
			lineHasToken = true
			continue
		}
		if c == '`' && d == DialectMySQL {
			inBacktick = true
			b.WriteByte(c)
			i++
			lineHasToken = true
			continue
		}
		if c == '[' && d == DialectSQLServer {
			inBracket = true
			b.WriteByte(c)
			i++
			lineHasToken = true
			continue
		}
		if c == '$' && d == DialectPostgres {
			if tag, next, ok := parseDollarTag(script, i); ok {
				dollarTag = tag
				b.WriteString(tag)
				i = next
				lineHasToken = true
				continue
			}
		}
		if c == ';' {
			if d == DialectOracle && plsql && !plsqlClosed {
				b.WriteByte(c)
				lineHasToken = true
				i++
				continue
			}
			b.WriteByte(c)
			i++
			flush()
			continue
		}
		if c == '\n' {
			b.WriteByte(c)
			lineHasToken = false
			i++
			continue
		}
		if c == ' ' || c == '\t' || c == '\r' {
			b.WriteByte(c)
			i++
			continue
		}

		// Oracle: 读取完整单词以跟踪 PL/SQL 块边界。
		if d == DialectOracle && isIdentStart(c) {
			start := i
			for i < n && isIdentPart(script[i]) {
				i++
			}
			word := script[start:i]
			upper := strings.ToUpper(word)
			b.WriteString(word)
			lineHasToken = true
			if stmtFirstWord == "" {
				stmtFirstWord = upper
				if upper == "BEGIN" || upper == "DECLARE" {
					plsql = true
				}
				if upper == "CREATE" {
					seenCreate = true
				}
				if upper == "BEGIN" {
					beginDepth++
				}
				continue
			}
			switch upper {
			case "CREATE":
				seenCreate = true
			case "BEGIN":
				plsql = true
				beginDepth++
			case "DECLARE":
				plsql = true
			case "CASE":
				beginDepth++
			case "PACKAGE":
				if seenCreate {
					plsql = true
					if !packageCounted {
						packageCounted = true
						beginDepth++ // 包外层块, 由最终 END 关闭
					}
				}
			case "PROCEDURE", "FUNCTION", "TRIGGER":
				if seenCreate {
					plsql = true
				}
			case "END":
				nextWord := peekNextWord(script, i)
				if nextWord != "IF" && nextWord != "LOOP" {
					if beginDepth > 0 {
						beginDepth--
						if beginDepth == 0 {
							plsqlClosed = true
						}
					} else if plsql {
						plsqlClosed = true
					}
				}
			}
			continue
		}

		b.WriteByte(c)
		lineHasToken = true
		i++
	}
	flush()
	return out
}

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9') || c == '$' || c == '#'
}

// parseDollarTag 尝试解析 PostgreSQL 美元引用起始标签($$ 或 $tag$)。
func parseDollarTag(script string, start int) (tag string, next int, ok bool) {
	n := len(script)
	if start >= n || script[start] != '$' {
		return "", start, false
	}
	j := start + 1
	if j < n && script[j] == '$' {
		return "$$", j + 1, true
	}
	if j >= n || !isIdentStart(script[j]) {
		return "", start, false
	}
	for j < n && j-start <= 64 {
		if script[j] == '$' {
			return script[start : j+1], j + 1, true
		}
		if !isIdentPart(script[j]) {
			return "", start, false
		}
		j++
	}
	return "", start, false
}

// restOfLineBlank 判断从 pos 到行尾是否只有空白字符。
func restOfLineBlank(script string, pos int) bool {
	for i := pos; i < len(script); i++ {
		c := script[i]
		if c == '\n' {
			return true
		}
		if c != ' ' && c != '\t' && c != '\r' {
			return false
		}
	}
	return true
}

func skipToLineEnd(script string, pos int) int {
	for i := pos; i < len(script); i++ {
		if script[i] == '\n' {
			return i
		}
	}
	return len(script)
}

// peekNextWord 跳过空白后读取下一个标识符(大写), 用于识别 END IF / END LOOP。
func peekNextWord(script string, pos int) string {
	n := len(script)
	i := pos
	for i < n && (script[i] == ' ' || script[i] == '\t' || script[i] == '\r' || script[i] == '\n') {
		i++
	}
	if i >= n || !isIdentStart(script[i]) {
		return ""
	}
	start := i
	for i < n && isIdentPart(script[i]) {
		i++
	}
	return strings.ToUpper(script[start:i])
}

// stripLeadingComments 去除语句开头的空白与注释。
func stripLeadingComments(stmt string) string {
	n := len(stmt)
	i := 0
	for i < n {
		c := stmt[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			i++
			continue
		}
		if c == '-' && i+1 < n && stmt[i+1] == '-' {
			i += 2
			for i < n && stmt[i] != '\n' {
				i++
			}
			continue
		}
		if c == '#' {
			i++
			for i < n && stmt[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < n && stmt[i+1] == '*' {
			i += 2
			for i+1 < n && !(stmt[i] == '*' && stmt[i+1] == '/') {
				i++
			}
			if i+1 < n {
				i += 2
			} else {
				i = n
			}
			continue
		}
		break
	}
	return stmt[i:]
}

// readWord 读取字符串开头的标识符(大写); 返回单词与剩余位置。
func readWord(s string, pos int) (string, int) {
	n := len(s)
	i := pos
	for i < n && (s[i] == ' ' || s[i] == '\t' || s[i] == '\r' || s[i] == '\n') {
		i++
	}
	start := i
	for i < n && isIdentPart(s[i]) {
		i++
	}
	return strings.ToUpper(s[start:i]), i
}

// ClassifyStatement 按语句首个顶层关键字分类: query(只读)/write/ddl/other。
func ClassifyStatement(stmt string) (kind string, keyword string) {
	s := stripLeadingComments(stmt)
	// 跳过语句开头多余的左括号(如 (SELECT ...))。
	for len(s) > 0 && (s[0] == '(' || s[0] == ' ' || s[0] == '\t' || s[0] == '\n' || s[0] == '\r') {
		s = s[1:]
	}
	first, pos := readWord(s, 0)
	if first == "" {
		return "other", ""
	}
	if first == "WITH" {
		// 扫描顶层(括号深度 0)的 DML 关键字, 判断 CTE 后是查询还是写操作。
		depth := 0
		n := len(s)
		i := pos
		inSingle, inDouble := false, false
		lineComment, blockComment := false, false
		for i < n {
			c := s[i]
			if lineComment {
				if c == '\n' {
					lineComment = false
				}
				i++
				continue
			}
			if blockComment {
				if c == '*' && i+1 < n && s[i+1] == '/' {
					blockComment = false
					i += 2
					continue
				}
				i++
				continue
			}
			if inSingle {
				if c == '\'' {
					if i+1 < n && s[i+1] == '\'' {
						i += 2
						continue
					}
					inSingle = false
				}
				i++
				continue
			}
			if inDouble {
				if c == '"' {
					if i+1 < n && s[i+1] == '"' {
						i += 2
						continue
					}
					inDouble = false
				}
				i++
				continue
			}
			switch {
			case c == '-' && i+1 < n && s[i+1] == '-':
				lineComment = true
				i += 2
			case c == '/' && i+1 < n && s[i+1] == '*':
				blockComment = true
				i += 2
			case c == '\'':
				inSingle = true
				i++
			case c == '"':
				inDouble = true
				i++
			case c == '(':
				depth++
				i++
			case c == ')':
				if depth > 0 {
					depth--
				}
				i++
			case depth == 0 && isIdentStart(c):
				word, next := readWord(s, i)
				i = next
				switch word {
				case "SELECT":
					return "query", word
				case "INSERT", "UPDATE", "DELETE", "MERGE":
					return "write", word
				}
			default:
				i++
			}
		}
		return "other", first
	}
	switch first {
	case "SELECT", "SHOW", "DESCRIBE", "DESC", "EXPLAIN", "USE", "PRAGMA", "VALUES", "TABLE", "HELP":
		return "query", first
	case "INSERT", "UPDATE", "DELETE", "REPLACE", "MERGE", "UPSERT", "CALL", "EXEC", "EXECUTE":
		return "write", first
	case "CREATE", "ALTER", "DROP", "TRUNCATE", "RENAME", "COMMENT", "GRANT", "REVOKE":
		return "ddl", first
	}
	return "other", first
}
