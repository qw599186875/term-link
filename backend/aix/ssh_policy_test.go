package aix

import (
	"testing"

	"termlink/backend/model"
)

func TestDecideSSHCommandMatrix(t *testing.T) {
	cases := []struct {
		name       string
		mode       string
		command    string
		wantAction string
		wantRisk   string
	}{
		{name: "建议-只读自动", mode: model.AISshModeSuggest, command: "ls -la", wantAction: SSHDecisionAuto, wantRisk: model.AISshRiskNormal},
		{name: "建议-写操作转脚本", mode: model.AISshModeSuggest, command: "mkdir -p /tmp/ai-test", wantAction: SSHDecisionScript, wantRisk: model.AISshRiskWrite},
		{name: "建议-未知命令按写操作", mode: model.AISshModeSuggest, command: "some-unknown-tool --flag", wantAction: SSHDecisionScript, wantRisk: model.AISshRiskWrite},
		{name: "建议-硬性禁止拒绝", mode: model.AISshModeSuggest, command: "mkfs.ext4 /dev/sdb", wantAction: SSHDecisionDeny, wantRisk: model.AISshRiskDeny},
		{name: "标准-只读自动", mode: model.AISshModeStandard, command: "df -h", wantAction: SSHDecisionAuto, wantRisk: model.AISshRiskNormal},
		{name: "标准-写操作确认", mode: model.AISshModeStandard, command: "mkdir -p /tmp/ai-test", wantAction: SSHDecisionConfirm, wantRisk: model.AISshRiskWrite},
		{name: "标准-未知命令确认", mode: model.AISshModeStandard, command: "some-unknown-tool --flag", wantAction: SSHDecisionConfirm, wantRisk: model.AISshRiskWrite},
		{name: "标准-高危确认", mode: model.AISshModeStandard, command: "rm -rf /tmp/ai-test", wantAction: SSHDecisionConfirm, wantRisk: model.AISshRiskDestructive},
		{name: "标准-硬性禁止拒绝", mode: model.AISshModeStandard, command: "mkfs.ext4 /dev/sdb", wantAction: SSHDecisionDeny, wantRisk: model.AISshRiskDeny},
		{name: "全权限-只读自动", mode: model.AISshModeFull, command: "systemctl status nginx --no-pager", wantAction: SSHDecisionAuto, wantRisk: model.AISshRiskNormal},
		{name: "全权限-写操作自动", mode: model.AISshModeFull, command: "mkdir -p /tmp/ai-test", wantAction: SSHDecisionAuto, wantRisk: model.AISshRiskWrite},
		{name: "全权限-高危自动", mode: model.AISshModeFull, command: "rm -rf /tmp/ai-test", wantAction: SSHDecisionAuto, wantRisk: model.AISshRiskDestructive},
		{name: "全权限-硬性禁止确认", mode: model.AISshModeFull, command: "mkfs.ext4 /dev/sdb", wantAction: SSHDecisionConfirm, wantRisk: model.AISshRiskDeny},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := DecideSSHCommand(c.mode, c.command)
			if got.Action != c.wantAction || got.Risk != c.wantRisk {
				t.Fatalf("DecideSSHCommand(%s, %q) = {action:%s risk:%s reason:%s}, want {action:%s risk:%s}",
					c.mode, c.command, got.Action, got.Risk, got.Reason, c.wantAction, c.wantRisk)
			}
		})
	}
}

// 标准模式不能因未知/不可识别的命令而放行: 非只读一律要求确认。
func TestDecideSSHCommandFailSafe(t *testing.T) {
	for _, cmd := range []string{"mkdir /tmp/x", "echo hi > /tmp/a", "some-unknown-tool --flag", "find / -delete"} {
		d := DecideSSHCommand(model.AISshModeStandard, cmd)
		if d.Action == SSHDecisionAuto {
			t.Errorf("标准模式不应自动执行 %q: %+v", cmd, d)
		}
	}
}
