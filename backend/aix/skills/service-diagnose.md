---
id: service-diagnose
name: 服务异常排查
description: 排查 systemd 服务启动失败、频繁重启、端口未监听等问题，定位原因并给出处理建议
tags: 服务, systemd, 进程, 运维
triggers: 服务, systemctl, 启动, 失败, 重启, 挂了, 停止, 进程
---

## 目标
确认目标服务当前状态与失败原因，给出最小改动的修复或交接方案。

## 步骤
1. 确认服务名与状态：`systemctl status --no-pager <服务名>`；若报错不认识服务名，先执行 `cat /etc/os-release` 与 `systemctl list-units --type=service --no-pager | head -40` 确认正确的单元名。
2. 查看最近日志：`journalctl -u <服务名> -n 100 --no-pager`；关注报错关键字（Failed、error、Permission denied、Address already in use、timeout、OOM）。
3. 检查是否反复重启：`systemctl show <服务名> -p NRestarts,ExecMainStatus,ActiveEnterTimestamp,MainPID`；必要时查看最近 30 分钟日志 `journalctl -u <服务名> --since '30 minutes ago' --no-pager | tail -80`。
4. 核对启动配置：`systemctl cat <服务名>` 查看 ExecStart、User、WorkingDirectory、EnvironmentFile；只读取与报错相关的配置键，不要全量倾倒可能含敏感信息的配置。
5. 检查依赖与资源：
   - 端口是否被占用或未监听：`ss -lntp | grep <端口>`（未知端口时先从配置确认）。
   - 磁盘与内存是否耗尽：`df -h`、`free -m`。
   - 进程是否存在：`ps -ef | grep <关键字> | grep -v grep`。
6. 归纳根因（配置错误 / 端口冲突 / 权限问题 / 依赖服务未启动 / 磁盘满 / 程序崩溃），并给出关键日志证据。
7. 给出修复方式：优先列出能确认问题的只读检查；需要重启服务、修改配置或权限的，列出具体命令与影响范围，建议模式下由用户确认后执行。
8. 修复后的验证命令：`systemctl is-active <服务名>`、`systemctl status --no-pager <服务名>`、端口监听检查。

## 注意
- 重启 sshd、网络、防火墙等关键服务可能导致当前连接中断，必须明确提示风险。
- 不要修改未确认的配置文件，不要以 `kill -9` 作为首选方案。
- 没有实际看到的输出不要编造，无法判断时先补充只读检查。
