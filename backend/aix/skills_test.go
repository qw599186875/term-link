package aix

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuiltinSkills(t *testing.T) {
	skills := BuiltinSkills()
	if len(skills) != 5 {
		t.Fatalf("内置技能数量 = %d, want 5", len(skills))
	}
	wantIDs := []string{"disk-space", "log-triage", "network-diagnose", "security-baseline", "service-diagnose"}
	for i, want := range wantIDs {
		if skills[i].ID != want {
			t.Errorf("技能 %d 排序后 ID = %s, want %s", i, skills[i].ID, want)
		}
	}
	for _, s := range skills {
		if s.Name == "" || s.Name == s.ID {
			t.Errorf("技能 %s 缺少中文名称: %+v", s.ID, s)
		}
		if s.Description == "" {
			t.Errorf("技能 %s 缺少描述", s.ID)
		}
		if len(s.Instructions) < 100 {
			t.Errorf("技能 %s 步骤正文过短: %d", s.ID, len(s.Instructions))
		}
		if s.Source != SkillSourceBuiltin {
			t.Errorf("技能 %s 来源 = %s, want builtin", s.ID, s.Source)
		}
		if len(s.Triggers) == 0 {
			t.Errorf("技能 %s 缺少触发关键词", s.ID)
		}
	}

	catalog := SkillCatalogPrompt(skills)
	for _, s := range skills {
		if !strings.Contains(catalog, s.ID+" | "+s.Name) {
			t.Errorf("技能目录缺少 %s: %s", s.ID, catalog)
		}
	}
	if !strings.Contains(catalog, SkillToolName) {
		t.Errorf("技能目录未提示调用 %s", SkillToolName)
	}
	plain := SkillCatalogPromptFor(skills, false)
	if strings.Contains(plain, "调用 "+SkillToolName) {
		t.Errorf("无工具场景不应提示调用 %s: %s", SkillToolName, plain)
	}
	if !strings.Contains(plain, "无法调用工具") {
		t.Errorf("无工具场景应说明无法调用工具: %s", plain)
	}
	if got := SkillCatalogPrompt(nil); got != "" {
		t.Errorf("空技能目录应为空, got %q", got)
	}
}

func TestSkillLookupAndInstructions(t *testing.T) {
	skills := BuiltinSkills()
	sk, ok := SkillByID(skills, "  DISK-SPACE ")
	if !ok || sk.ID != "disk-space" {
		t.Fatalf("SkillByID 应忽略大小写与空白: ok=%v sk=%+v", ok, sk)
	}
	if _, ok := SkillByID(skills, "not-exist"); ok {
		t.Error("不存在的技能不应命中")
	}
	if _, ok := SkillByID(skills, "  "); ok {
		t.Error("空 ID 不应命中")
	}

	block := SkillInstructionsBlock([]Skill{sk})
	if !strings.Contains(block, "【已启用技能：磁盘空间排查与清理（disk-space）】") {
		t.Errorf("步骤块缺少技能标题: %s", block)
	}
	if !strings.Contains(block, sk.Instructions) {
		t.Error("步骤块应包含技能正文")
	}
	if got := SkillInstructionsBlock(nil); got != "" {
		t.Errorf("无技能时步骤块应为空, got %q", got)
	}

	msg := BuildSSHUserMessageWithSkills("磁盘满了", "root@h:~# ", []Skill{sk})
	if !strings.HasPrefix(msg, block) || !strings.Contains(msg, "【用户请求】\n磁盘满了") ||
		!strings.Contains(msg, "终端最近输出") {
		t.Errorf("带技能的用户消息拼接异常: %s", msg)
	}
	plain := BuildSSHUserMessage("你好", "")
	if got := BuildSSHUserMessageWithSkills("你好", "", nil); got != plain {
		t.Errorf("无技能时应等同 BuildSSHUserMessage, got %q want %q", got, plain)
	}
}

func TestParseSkillMarkdown(t *testing.T) {
	raw := "\ufeff---\r\nid: demo-skill\r\nname: \"演示技能\"\r\ndescription: 用于测试\r\ntags: [a, b, a]\r\ntriggers: 磁盘， 清理、disk\r\n---\r\n\r\n## 步骤\r\n1. 执行检查\r\n"
	sk, ok := parseSkillMarkdown("fallback", SkillSourceUser, raw)
	if !ok {
		t.Fatal("合法技能应解析成功")
	}
	if sk.ID != "demo-skill" || sk.Name != "演示技能" || sk.Description != "用于测试" {
		t.Errorf("字段解析错误: %+v", sk)
	}
	if sk.Source != SkillSourceUser {
		t.Errorf("source = %s", sk.Source)
	}
	if strings.Join(sk.Tags, ",") != "a,b" {
		t.Errorf("tags 去重解析错误: %v", sk.Tags)
	}
	if strings.Join(sk.Triggers, ",") != "磁盘,清理,disk" {
		t.Errorf("triggers 解析错误: %v", sk.Triggers)
	}
	if !strings.Contains(sk.Instructions, "## 步骤") || strings.HasPrefix(sk.Instructions, "---") {
		t.Errorf("正文解析错误: %q", sk.Instructions)
	}

	// 缺少 id 时使用兜底 ID; 缺少 name 时用 id。
	fallback, ok := parseSkillMarkdown("my-skill", SkillSourceUser, "---\ndescription: 描述\n---\n正文内容")
	if !ok || fallback.ID != "my-skill" || fallback.Name != "my-skill" {
		t.Errorf("兜底解析失败: ok=%v sk=%+v", ok, fallback)
	}

	invalid := map[string]string{
		"缺少描述": "---\nid: x\nname: X\n---\n正文",
		"缺少正文": "---\nid: x\nname: X\ndescription: D\n---\n   ",
		"非法ID": "---\nid: bad id!\nname: X\ndescription: D\n---\n正文",
		"非法ID2": "---\nid: ../evil\nname: X\ndescription: D\n---\n正文",
	}
	for name, content := range invalid {
		if sk, ok := parseSkillMarkdown("ok-id", SkillSourceUser, content); ok {
			t.Errorf("%s 应判定无效, got %+v", name, sk)
		}
	}
}

func TestLoadUserSkills(t *testing.T) {
	dir := t.TempDir()
	// 目录形式 <dir>/<id>/SKILL.md
	if err := os.MkdirAll(filepath.Join(dir, "custom-dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	dirSkill := "---\nname: 目录技能\ndescription: 目录形式技能\ntriggers: 自定义\n---\n## 步骤\n目录形式正文"
	if err := os.WriteFile(filepath.Join(dir, "custom-dir", "SKILL.md"), []byte(dirSkill), 0o644); err != nil {
		t.Fatal(err)
	}
	// 文件形式 <dir>/<id>.md，且覆盖内置 disk-space
	override := "---\nid: disk-space\nname: 自定义磁盘技能\ndescription: 覆盖内置\ntriggers: 磁盘\n---\n自定义正文"
	if err := os.WriteFile(filepath.Join(dir, "disk-space.md"), []byte(override), 0o644); err != nil {
		t.Fatal(err)
	}
	// 无效文件应被跳过
	if err := os.WriteFile(filepath.Join(dir, "broken.md"), []byte("not a skill"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "readme.txt"), []byte("ignored"), 0o644); err != nil {
		t.Fatal(err)
	}

	user := LoadUserSkills(dir)
	if len(user) != 2 {
		t.Fatalf("用户技能数量 = %d, want 2: %+v", len(user), user)
	}
	if user[0].ID != "custom-dir" || user[0].Name != "目录技能" || user[0].Source != SkillSourceUser {
		t.Errorf("目录技能解析错误: %+v", user[0])
	}
	if user[1].ID != "disk-space" || user[1].Name != "自定义磁盘技能" {
		t.Errorf("文件技能解析错误: %+v", user[1])
	}
	if got := LoadUserSkills(filepath.Join(dir, "not-exist")); got != nil {
		t.Errorf("不存在的目录应返回 nil, got %+v", got)
	}
	if got := LoadUserSkills("  "); got != nil {
		t.Errorf("空目录应返回 nil, got %+v", got)
	}

	merged := MergeSkills(user)
	var diskSkill Skill
	for _, s := range merged {
		if s.ID == "disk-space" {
			diskSkill = s
		}
	}
	if diskSkill.Name != "自定义磁盘技能" || diskSkill.Source != SkillSourceUser || !strings.Contains(diskSkill.Instructions, "自定义正文") {
		t.Errorf("用户技能应覆盖同 ID 内置技能: %+v", diskSkill)
	}
	if len(merged) != 6 {
		t.Errorf("合并后技能数 = %d, want 6", len(merged))
	}
	// 覆盖内置的技能保留原排序位置, 额外用户技能按 ID 追加在末尾。
	if merged[0].ID != "disk-space" || merged[0].Name != "自定义磁盘技能" {
		t.Errorf("覆盖内置技能应保留原位置: %+v", merged[0])
	}
	if merged[len(merged)-1].ID != "custom-dir" {
		t.Errorf("额外用户技能应追加在末尾: %+v", merged)
	}
}

func TestMatchSkills(t *testing.T) {
	skills := BuiltinSkills()
	matched := MatchSkills(skills, "服务器磁盘空间满了，帮我看看")
	if len(matched) == 0 || matched[0].ID != "disk-space" {
		t.Fatalf("应优先匹配磁盘技能: %+v", matched)
	}
	// 既命中磁盘又命中安全（“巡检”）时按命中关键词数量排序。
	multi := MatchSkills(skills, "帮我做安全巡检，顺便看下磁盘空间")
	if len(multi) == 0 {
		t.Fatal("应匹配到技能")
	}
	if multi[0].ID != "security-baseline" && multi[0].ID != "disk-space" {
		t.Errorf("意外匹配结果: %+v", multi)
	}
	if got := MatchSkills(skills, "随便聊聊天气"); len(got) != 0 {
		t.Errorf("无关文本不应匹配技能: %+v", got)
	}
	if got := MatchSkills(skills, "   "); len(got) != 0 {
		t.Errorf("空文本不应匹配技能: %+v", got)
	}
	if got := MatchSkills(nil, "磁盘"); len(got) != 0 {
		t.Errorf("空技能列表不应匹配: %+v", got)
	}
	// 大小写不敏感
	ci := MatchSkills([]Skill{{ID: "x", Name: "X", Description: "d", Triggers: []string{"MySQL"}}}, "检查 mysql 状态")
	if len(ci) != 1 || ci[0].ID != "x" {
		t.Errorf("关键词匹配应忽略大小写: %+v", ci)
	}
}

func TestSSHToolsIncludesSkillLoad(t *testing.T) {
	tools := SSHTools()
	if len(tools) != 2 {
		t.Fatalf("工具数量 = %d, want 2", len(tools))
	}
	byName := map[string]Tool{}
	for _, tool := range tools {
		byName[tool.Function.Name] = tool
	}
	if _, ok := byName[SSHExecToolName]; !ok {
		t.Fatal("缺少 ssh_exec 工具")
	}
	sk, ok := byName[SkillToolName]
	if !ok {
		t.Fatal("缺少 skill_load 工具")
	}
	if !strings.Contains(sk.Function.Description, "技能") {
		t.Errorf("skill_load 描述异常: %s", sk.Function.Description)
	}
	var schema map[string]any
	if err := json.Unmarshal(sk.Function.Parameters, &schema); err != nil {
		t.Fatalf("skill_load 参数 Schema 不是合法 JSON: %v", err)
	}
	if schema["required"] == nil {
		t.Errorf("skill_load Schema 缺少 required: %s", sk.Function.Parameters)
	}
}
