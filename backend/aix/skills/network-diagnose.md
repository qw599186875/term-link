---
id: network-diagnose
name: 网络与端口连通性排查
description: 排查主机网络不通、端口无法访问、DNS 解析异常、监听地址错误等问题
tags: 网络, 端口, DNS, 防火墙
triggers: 网络, 端口, 不通, 连不上, ping, dns, 防火墙, 访问不了, 监听
---

## 目标
按“本机地址 → 路由/网关 → 端口监听 → 防火墙 → 外部连通/DNS”的顺序定位网络问题。

## 步骤
1. 查看网卡与地址：`ip -br addr`（老系统用 `ifconfig -a`）；确认目标网卡处于 UP 且地址正确。
2. 查看路由与默认网关：`ip route`；用 `ping -c 3 <网关IP>` 验证网关可达（必须带 `-c`，不要持续 ping）。
3. 检查端口监听：`ss -lntp`（必要时 `ss -lnup`），确认服务监听在 `0.0.0.0`、`::` 或预期地址与端口，而不是只监听 `127.0.0.1`。
4. 检查本机防火墙规则（只读查看）：`systemctl is-active firewalld`、`firewall-cmd --list-all`；或 `ufw status verbose`；或 `iptables -S` / `nft list ruleset`。
5. 检查 hosts 与 DNS：`cat /etc/hosts`、`cat /etc/resolv.conf`；用 `getent hosts <域名>`、`dig <域名> +short` 验证解析。
6. 连通性测试：
   - 主机层：`ping -c 3 <对端IP>`。
   - HTTP/HTTPS 服务：`curl -sS -I --max-time 5 http://<主机>:<端口>`（只看响应头，不下载内容）。
   - 非 HTTP 端口若需探测，说明需要用户确认后执行端口探测命令，不要擅自安装 nc/telnet。
7. 若在容器或云环境：查看 `ip route` 网桥、`docker ps`；提示检查安全组、网络 ACL 或宿主机转发规则。
8. 汇总结论：哪一层失败（地址、路由、监听、防火墙、DNS、对端），给出证据与建议修复（放行端口、改监听地址、配置 DNS 等）；写操作命令由用户确认后执行。

## 注意
- `ping` 不带 `-c` 会持续运行，禁止执行；探测超时控制在 3–5 秒。
- 不要直接清空防火墙规则或关闭防火墙，修改前必须说明风险。
- 输出中不要泄露密码、密钥或完整内网拓扑等敏感信息。
