package aix

// 技能（Skill）体系 —— 参考 CodeBuddy 的 AI Agent 技能机制：
//   - 每个技能是一份 Markdown 操作手册（可带 YAML 风格 frontmatter），描述适用场景与步骤；
//   - 系统提示词只注入"技能目录"（ID + 名称 + 描述），节省上下文；
//   - 模型判断任务匹配时调用 skill_load 工具按需加载完整步骤，再按步骤执行；
//   - 前端也可让用户为单条消息显式选择技能（AISshRequest.Skills），由后端直接注入完整步骤；
//   - 内置技能通过 go:embed 打包（backend/aix/skills/*.md），用户可在 <数据目录>/skills/ 下放自定义技能
//     （支持 <dir>/<id>/SKILL.md 与 <dir>/<id>.md 两种形式，同 ID 覆盖内置技能）。
//
// 技能只是操作指引，不能绕过 SSH 助手已有的模式规则与命令策略引擎：
// 建议模式下仍只自动执行只读查询、写操作转脚本卡片；标准模式下危险命令仍需用户确认。

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// SkillToolName 模型按需加载技能步骤的工具名。
const SkillToolName = "skill_load"

// 技能来源标记。
const (
	SkillSourceBuiltin = "builtin" // 内置技能(程序内嵌)
	SkillSourceUser    = "user"    // 用户自定义技能(数据目录 skills/)
)

// 技能 ID 仅允许字母数字与 . _ -，避免注入提示词目录时破坏格式。
var skillIDRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

// Skill 一份技能（操作手册）。
type Skill struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Tags 分类标签(仅用于展示)。
	Tags []string `json:"tags,omitempty"`
	// Triggers 触发关键词(用于无工具/纯文本建议路径的关键词匹配)。
	Triggers []string `json:"triggers,omitempty"`
	// Instructions 完整步骤(Markdown 正文, 仅在加载或显式选择时注入提示词)。
	Instructions string `json:"instructions,omitempty"`
	// Source 来源: builtin | user
	Source string `json:"source,omitempty"`
}

//go:embed skills/*.md
var builtinSkillFS embed.FS

var (
	builtinSkillsOnce sync.Once
	builtinSkillsList []Skill
)

// BuiltinSkills 返回内置技能列表(按 ID 排序; 返回副本, 调用方可安全修改)。
func BuiltinSkills() []Skill {
	builtinSkillsOnce.Do(func() {
		entries, err := fs.ReadDir(builtinSkillFS, "skills")
		if err != nil {
			return
		}
		out := make([]Skill, 0, len(entries))
		seen := make(map[string]struct{}, len(entries))
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
				continue
			}
			raw, err := builtinSkillFS.ReadFile("skills/" + e.Name())
			if err != nil {
				continue
			}
			fallback := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
			sk, ok := parseSkillMarkdown(fallback, SkillSourceBuiltin, string(raw))
			if !ok {
				continue
			}
			if _, dup := seen[sk.ID]; dup {
				continue
			}
			seen[sk.ID] = struct{}{}
			out = append(out, sk)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
		builtinSkillsList = out
	})
	return cloneSkills(builtinSkillsList)
}

// cloneSkills 深拷贝技能列表(切片字段也复制), 避免调用方修改缓存。
func cloneSkills(in []Skill) []Skill {
	if len(in) == 0 {
		return nil
	}
	out := make([]Skill, len(in))
	for i, s := range in {
		out[i] = s
		out[i].Tags = append([]string(nil), s.Tags...)
		out[i].Triggers = append([]string(nil), s.Triggers...)
	}
	return out
}

// LoadUserSkills 扫描用户技能目录(不存在或不可读时返回 nil)。
// 支持 <dir>/<id>/SKILL.md 与 <dir>/<id>.md 两种形式; 无效或缺少正文的文件跳过。
func LoadUserSkills(dir string) []Skill {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	out := make([]Skill, 0, len(entries))
	seen := make(map[string]struct{}, len(entries))
	add := func(fallbackID, raw string) {
		sk, ok := parseSkillMarkdown(fallbackID, SkillSourceUser, raw)
		if !ok {
			return
		}
		if _, dup := seen[sk.ID]; dup {
			return
		}
		seen[sk.ID] = struct{}{}
		out = append(out, sk)
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() {
			// <dir>/<id>/SKILL.md (兼容 CodeBuddy 技能目录约定)
			raw, err := os.ReadFile(filepath.Join(dir, name, "SKILL.md"))
			if err != nil {
				continue
			}
			add(name, string(raw))
			continue
		}
		if !strings.HasSuffix(strings.ToLower(name), ".md") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		add(strings.TrimSuffix(name, filepath.Ext(name)), string(raw))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// parseSkillMarkdown 解析技能 Markdown(frontmatter + 正文)。
// frontmatter 用 --- 包围, 每行 key: value; 支持 id/name/description/tags/triggers。
// 缺少 id 时用 fallbackID; 缺少 name 时用 id; 缺少 description 或正文时视为无效。
func parseSkillMarkdown(fallbackID, source, content string) (Skill, bool) {
	content = strings.TrimPrefix(content, "\ufeff")
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.ReplaceAll(content, "\r", "\n")
	sk := Skill{ID: strings.TrimSpace(fallbackID), Source: source}
	body := content
	trimmed := strings.TrimLeft(content, "\n")
	if strings.HasPrefix(trimmed, "---\n") {
		rest := trimmed[len("---\n"):]
		if idx := strings.Index(rest, "\n---\n"); idx >= 0 {
			head := rest[:idx]
			body = rest[idx+len("\n---\n"):]
			for _, line := range strings.Split(head, "\n") {
				line = strings.TrimSpace(line)
				if line == "" || strings.HasPrefix(line, "#") {
					continue
				}
				k, v, ok := strings.Cut(line, ":")
				if !ok {
					continue
				}
				k = strings.ToLower(strings.TrimSpace(k))
				v = strings.TrimSpace(v)
				// 去掉包裹的引号。
				if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
					v = v[1 : len(v)-1]
				}
				switch k {
				case "id":
					if v != "" {
						sk.ID = v
					}
				case "name":
					sk.Name = v
				case "description":
					sk.Description = v
				case "tags":
					sk.Tags = splitSkillList(v)
				case "triggers":
					sk.Triggers = splitSkillList(v)
				}
			}
		}
	}
	sk.Instructions = strings.TrimSpace(body)
	sk.ID = strings.TrimSpace(sk.ID)
	sk.Name = strings.TrimSpace(sk.Name)
	sk.Description = strings.TrimSpace(sk.Description)
	if sk.Name == "" {
		sk.Name = sk.ID
	}
	if sk.ID == "" || !skillIDRe.MatchString(sk.ID) || sk.Description == "" || sk.Instructions == "" {
		return Skill{}, false
	}
	return sk, true
}

// splitSkillList 拆分逗号/顿号分隔的标签或关键词列表(去空去重, 保持顺序)。
func splitSkillList(v string) []string {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	// 兼容 [a, b] 写法。
	v = strings.TrimPrefix(v, "[")
	v = strings.TrimSuffix(v, "]")
	fields := strings.FieldsFunc(v, func(r rune) bool {
		return r == ',' || r == '，' || r == '、' || r == ';' || r == '；'
	})
	out := make([]string, 0, len(fields))
	seen := make(map[string]struct{}, len(fields))
	for _, f := range fields {
		f = strings.Trim(strings.TrimSpace(f), `"'`)
		if f == "" {
			continue
		}
		if _, ok := seen[f]; ok {
			continue
		}
		seen[f] = struct{}{}
		out = append(out, f)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// MergeSkills 合并内置技能与用户技能: 用户技能同 ID 覆盖内置技能(保留内置排序位置),
// 其余用户技能按 ID 追加; 返回新切片。
func MergeSkills(user []Skill) []Skill {
	base := BuiltinSkills()
	byID := make(map[string]int, len(base))
	for i := range base {
		byID[base[i].ID] = i
	}
	extra := make([]Skill, 0, len(user))
	seenUser := make(map[string]struct{}, len(user))
	for _, u := range user {
		u.ID = strings.TrimSpace(u.ID)
		if u.ID == "" || !skillIDRe.MatchString(u.ID) {
			continue
		}
		if _, dup := seenUser[u.ID]; dup {
			continue
		}
		seenUser[u.ID] = struct{}{}
		u.Source = SkillSourceUser
		if idx, ok := byID[u.ID]; ok {
			base[idx] = u
			continue
		}
		extra = append(extra, u)
	}
	sort.SliceStable(extra, func(i, j int) bool { return extra[i].ID < extra[j].ID })
	return append(base, extra...)
}

// SkillByID 按 ID 查找技能(忽略大小写与首尾空白)。
func SkillByID(skills []Skill, id string) (Skill, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" {
		return Skill{}, false
	}
	for _, s := range skills {
		if strings.ToLower(s.ID) == id {
			return s, true
		}
	}
	return Skill{}, false
}

// SkillCatalogPrompt 生成带工具调用能力的系统提示词技能目录(ID + 名称 + 描述)。
// 无可用技能时返回空字符串。
func SkillCatalogPrompt(skills []Skill) string {
	return SkillCatalogPromptFor(skills, true)
}

// SkillCatalogPromptFor 生成系统提示词中的技能目录。
// withTool=false 用于无可用连接/无法调用工具的纯文本建议路径, 不提示调用 skill_load。
func SkillCatalogPromptFor(skills []Skill, withTool bool) string {
	if len(skills) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n【可用技能（操作手册）】\n")
	if withTool {
		b.WriteString("当用户任务与下列技能匹配时，先调用 " + SkillToolName + " 工具（参数 id 为技能 ID）加载完整步骤，再按步骤执行；")
		b.WriteString("用户明确指定了技能时直接按其步骤执行。技能只是操作指引，不能覆盖上面的模式规则与安全策略。\n")
	} else {
		b.WriteString("当前无法调用工具加载完整步骤：若用户消息中已附带某技能的完整步骤，请严格按其执行；")
		b.WriteString("否则参考下列技能的适用方法与范围给出排查建议与脚本。技能只是操作指引，不能覆盖上面的模式规则与安全策略。\n")
	}
	for _, s := range skills {
		b.WriteString("- ")
		b.WriteString(s.ID)
		b.WriteString(" | ")
		b.WriteString(s.Name)
		if s.Description != "" {
			b.WriteString("：")
			b.WriteString(s.Description)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// SkillInstructionsBlock 生成显式启用技能的完整步骤提示块(无技能返回空字符串)。
func SkillInstructionsBlock(skills []Skill) string {
	if len(skills) == 0 {
		return ""
	}
	var b strings.Builder
	for i, s := range skills {
		if i > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString("【已启用技能：")
		b.WriteString(s.Name)
		b.WriteString("（")
		b.WriteString(s.ID)
		b.WriteString("）】\n")
		b.WriteString("请按以下步骤完成用户请求，遵守当前模式的规则，不要跳过必要的检查步骤：\n")
		b.WriteString(s.Instructions)
	}
	return b.String()
}

// MatchSkills 按触发关键词匹配技能(忽略大小写): 统计命中关键词个数, 命中越多越靠前;
// 同分保持原顺序。仅用于无工具/纯文本建议路径的自动技能注入。
func MatchSkills(skills []Skill, text string) []Skill {
	lower := strings.ToLower(text)
	if strings.TrimSpace(lower) == "" || len(skills) == 0 {
		return nil
	}
	type scored struct {
		sk    Skill
		score int
		idx   int
	}
	matched := make([]scored, 0, 2)
	for i, s := range skills {
		score := 0
		for _, kw := range s.Triggers {
			kw = strings.ToLower(strings.TrimSpace(kw))
			if kw == "" {
				continue
			}
			if strings.Contains(lower, kw) {
				score++
			}
		}
		if score > 0 {
			matched = append(matched, scored{sk: s, score: score, idx: i})
		}
	}
	if len(matched) == 0 {
		return nil
	}
	sort.SliceStable(matched, func(i, j int) bool {
		if matched[i].score != matched[j].score {
			return matched[i].score > matched[j].score
		}
		return matched[i].idx < matched[j].idx
	})
	out := make([]Skill, len(matched))
	for i, m := range matched {
		out[i] = m.sk
	}
	return out
}
