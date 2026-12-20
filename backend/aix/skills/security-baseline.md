---
id: security-baseline
name: 主机安全基线只读巡检
description: 对 Linux 主机做只读安全基线检查（账号策略、SSH 配置、权限、暴露面、日志审计）并输出差距清单
tags: 安全, 等保, 基线, 加固, 巡检
triggers: 等保, 基线, 安全, 加固, 巡检, 合规, 安全检查
---

## 目标
在不修改目标主机的前提下，完成常见 Linux 安全基线项检查，输出“检查项 / 现状 / 是否合规 / 修复建议”清单。

## 检查项（全部只读）
1. 系统信息：`cat /etc/os-release`、`uname -r`、`date`、`uptime`。
2. 账号与口令策略：
   - 可登录账号：`awk -F: '($7!="/sbin/nologin" && $7!="/bin/false" && $7!="/usr/sbin/nologin"){print $1":"$3":"$6":"$7}' /etc/passwd`
   - 空口令账号：`awk -F: '($2==""){print $1}' /etc/shadow`（非 root 无权限时记录“无法检查”，不要尝试提权）。
   - UID 0 非 root 账号：`awk -F: '$3==0{print $1}' /etc/passwd`
   - 口令策略：`grep -E '^(PASS_MAX_DAYS|PASS_MIN_DAYS|PASS_MIN_LEN|PASS_WARN_AGE|ENCRYPT_METHOD)' /etc/login.defs`
   - PAM 复杂度：`grep -E 'pam_pwquality|pam_cracklib' /etc/pam.d/common-password /etc/pam.d/system-auth 2>/dev/null`
3. SSH 配置（只读查看，不修改）：`grep -Ei '^[^#]*(PermitRootLogin|PasswordAuthentication|PermitEmptyPasswords|MaxAuthTries|ClientAliveInterval|ClientAliveCountMax|Protocol|X11Forwarding|LogLevel)' /etc/ssh/sshd_config /etc/ssh/sshd_config.d/*.conf 2>/dev/null`
4. 文件与目录权限：
   - 关键文件：`ls -l /etc/passwd /etc/shadow /etc/group /etc/gshadow /etc/ssh/sshd_config`
   - 全局可写目录：`find / -xdev -type d -perm -0002 ! -type l -printf '%m %p\n' 2>/dev/null | head -20`
   - 无主文件：`find / -xdev \( -nouser -o -nogroup \) -printf '%p\n' 2>/dev/null | head -20`
5. 暴露面与访问控制：
   - 监听端口：`ss -lntup`
   - 自启服务：`systemctl list-unit-files --state=enabled --no-pager | head -40`
   - 防火墙：`systemctl is-active firewalld`、`firewall-cmd --state` 或 `ufw status`（按发行版选择）
   - SELinux/AppArmor：`getenforce` 或 `aa-status 2>/dev/null | head -10`
6. 日志审计与时间同步：`systemctl is-active rsyslog`、`systemctl is-active auditd`、`systemctl is-active chronyd`、`systemctl is-active systemd-timesyncd`。
7. 补丁状态（只读）：`rpm -q --last kernel | head -3` 或 `dpkg -l | grep -c '^ii'`（按发行版选择）。
8. 输出用 Markdown 表格：检查项 | 当前配置 | 判定（合规/不合规/无法检查） | 处置建议（具体配置项与修复命令）。修复命令只写在回复里，不要自动执行。

## 注意
- 本技能仅做只读巡检；任何加固变更必须列出影响并由用户确认后执行。
- 不输出 `/etc/shadow` 中的哈希内容，只汇报统计结果。
- 找不到的配置路径或命令记录“无法检查”，不要臆造结论；引用标准条款时不要编造条目号。
