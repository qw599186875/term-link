---
id: disk-space
name: 磁盘空间排查与清理
description: 定位磁盘分区或 inode 占满、目录占用过大等问题，给出只读依据与安全的清理方案
tags: 磁盘, 存储, 清理
triggers: 磁盘, 空间, 满了, 占用, inode, disk, df, 容量
---

## 目标
找出 Linux 服务器磁盘或 inode 占用异常的根因，并给出可验证、低风险的清理方案。

## 步骤
1. 确认整体占用：执行 `df -hT -x tmpfs -x devtmpfs` 与 `df -ih -x tmpfs -x devtmpfs`，找出使用率偏高（如 ≥80%）的挂载点与 inode 使用率偏高的分区，记录设备名与挂载目录。
2. 定位大目录（从挂载点开始逐层下钻）：`du -x -h --max-depth=1 <目录> 2>/dev/null | sort -hr | head -20`。不要直接对 `/` 做无深度限制的 du。
3. 定位大文件：对可疑目录执行 `find <目录> -xdev -type f -size +100M -printf '%s %p\n' 2>/dev/null | sort -nr | head -20`；必要时调整阈值（+500M / +1G）。
4. 检查常见“隐形”占用：
   - 已删除但仍被进程占用的文件：`lsof +L1 2>/dev/null | head -20`（无 lsof 时用 `ls -l /proc/*/fd 2>/dev/null | grep deleted | head`）。
   - 日志目录：`du -sh /var/log/* 2>/dev/null | sort -hr | head -15` 与 `journalctl --disk-usage`。
   - 包缓存：`du -sh /var/cache/apt /var/cache/dnf /var/cache/yum 2>/dev/null`。
   - 容器/核心转储：`docker system df 2>/dev/null`、`ls -lh /var/lib/systemd/coredump /var/crash 2>/dev/null | head`。
5. 判断可否清理：只清理明确的临时文件、已轮转旧日志、包缓存、core dump 等；不要动业务数据目录、数据库文件、`/boot`、`/etc`。
6. 给出结论：占用最高的前 3 个位置、根因（日志未轮转 / 大文件 / 已删除文件未释放 / inode 耗尽 / 快照等）与风险说明。
7. 如需要清理，给出最小化且可回退的命令脚本（说明每条的副作用，例如清包缓存用包管理器命令、轮转日志用 logrotate 或 journalctl 的保留策略）；建议模式下这类命令会生成脚本卡片由用户确认执行。

## 注意
- 不要擅自删除业务文件，不要用 `rm -rf` 清理目录；危险命令会被安全策略拦截。
- 输出中可能包含敏感路径，只汇报与容量相关的信息。
- 若磁盘占用高但 du/lsof 找不到原因，提示检查挂载点是否被覆盖挂载、文件系统保留块或容器 overlay 目录。
