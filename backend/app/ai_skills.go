package app

import (
	"path/filepath"
	"strings"

	"termlink/backend/aix"
	"termlink/backend/model"
)

// ---- SSH AI 助手技能(操作手册) ----
// 技能来源: 程序内置(backend/aix/skills/*.md) + 数据目录 skills/ 下的用户自定义技能。
// 系统提示词只下发技能目录; 模型需要时调用 skill_load 加载完整步骤, 用户也可在前端为单条消息显式选择技能。

const (
	// maxSSHSelectedSkills 单条消息最多显式应用的技能数, 避免上下文过长。
	maxSSHSelectedSkills = 3
	// maxSSHAutoSkills 无连接纯文本建议路径最多自动匹配的技能数。
	maxSSHAutoSkills = 2
)

// aiSSHSkills 返回当前可用技能(内置 + <数据目录>/skills 下的用户技能; 同 ID 用户技能覆盖内置)。
func (a *App) aiSSHSkills() []aix.Skill {
	var user []aix.Skill
	if a.store != nil {
		if dir := strings.TrimSpace(a.store.DataDir()); dir != "" {
			user = aix.LoadUserSkills(filepath.Join(dir, "skills"))
		}
	}
	return aix.MergeSkills(user)
}

// AISkillsList 返回可用技能目录(供前端技能选择器展示; 不下发完整步骤文本)。
func (a *App) AISkillsList() []model.AISkillInfo {
	skills := a.aiSSHSkills()
	out := make([]model.AISkillInfo, 0, len(skills))
	for _, s := range skills {
		out = append(out, model.AISkillInfo{
			ID:          s.ID,
			Name:        s.Name,
			Description: s.Description,
			Tags:        append([]string(nil), s.Tags...),
			Source:      s.Source,
		})
	}
	return out
}

// resolveSSHSkills 按请求的技能 ID 列表查找技能: 去重、忽略未知 ID、限制数量。
func resolveSSHSkills(skills []aix.Skill, ids []string) []aix.Skill {
	if len(ids) == 0 {
		return nil
	}
	out := make([]aix.Skill, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		sk, ok := aix.SkillByID(skills, id)
		if !ok {
			continue
		}
		if _, dup := seen[sk.ID]; dup {
			continue
		}
		seen[sk.ID] = struct{}{}
		out = append(out, sk)
		if len(out) >= maxSSHSelectedSkills {
			break
		}
	}
	return out
}

// autoMatchSSHSkills 无连接纯文本建议路径(不能调用工具): 按触发关键词匹配最多 maxSSHAutoSkills 个技能。
func autoMatchSSHSkills(skills []aix.Skill, text string) []aix.Skill {
	matched := aix.MatchSkills(skills, text)
	if len(matched) > maxSSHAutoSkills {
		matched = matched[:maxSSHAutoSkills]
	}
	return matched
}
