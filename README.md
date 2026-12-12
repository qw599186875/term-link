# TermLink

基于 **Go + Wails v2 + Vue 3** 重新实现的桌面运维终端（Windows 优先、架构预留跨平台）。
功能对照原版 TermLink（Tauri2+Rust+React）重构，数据目录沿用并兼容旧版 `~/.termlink`。

## 功能现状

### 已实现
- **会话管理**：会话树（多级文件夹/拖拽移入/收藏/导入导出/搜索）、六类协议编辑、快速连接、多标签 + 分屏（水平/垂直）、批量执行
- **连接协议**：
  - SSH：密码/私钥/键盘交互认证、凭据库与按认证方式选择全局凭据、登录脚本（命令/宏/自定义脚本）、断线重连(R)、终端自适应、xterm.js(WebGL/链接)
  - SFTP：文件管理面板（列宽可调/路径输入/收藏夹/上传下载/权限/重命名/软链接识别与跳转）+ 独立 SFTP 会话（无终端）+ 传输队列（进度/取消/历史）
  - Telnet / 串口 / 本地终端（cmd/powershell/WSL/Cygwin）
  - FTP：内置 FTP 客户端（浏览/上传/下载/增删改）
  - RDP：cmdkey + mstsc 拉起系统远程桌面（Windows）
- **数据工具**（左侧四标签 + 顶部收藏工具栏）：命令库、宏（录制→回放）、笔记（Markdown 编辑）、收藏（按类型下拉/拖拽排序）
- **工具**：SSH 隧道（本地转发/动态 SOCKS5，复用 SSH 会话）、远程监控（CPU/内存/磁盘/网络/负载/进程/systemd 服务）、网络工具（Ping/Traceroute/Nslookup）、内置服务器（HTTP 静态/iperf/Telnet 调试）
- **设置**：全局设置（SSH 默认认证方式/默认凭据/保活、终端字体、监控阈值）、密钥管理（生成/导入/部署/复制）、数据目录迁移、关于
- **安全**：主密码（AES-GCM+PBKDF2）启用/修改/移除、全屏锁门、记住密码自动解锁、忘记密码恢复、SSH 客户端指纹伪装、凭据加密存储、退出确认
- **数据兼容**：启动自动迁移旧版 `favorites.json` 等至新结构；域级/全量 JSON 导入导出

### 待办/未实现（见 docs/问题/待办.md）
VNC 客户端、内置 FTP/TFTP/NFS/SSH/VNC/Cron 服务器运行时、SOCKS 分流规则 UI、监控数据校准、SSO、托盘/自启、指纹伪装设置页、凭据擦除入口、NSIS 安装包。

## 技术栈

- 后端：Go + Wails v2（WebView2）、golang.org/x/crypto/ssh、pkg/sftp（SFTP）
- 前端：Vue 3 + TypeScript + Vite、Naive UI、Pinia、Tailwind CSS、xterm.js
- 结构：`backend/` 各协议/服务包由 `backend/app` 聚合为 Wails 绑定；`frontend/src` stores/bridge/views/components

## 开发与构建

```bash
# 依赖安装（首次）
cd frontend && npm install
go mod download

# 实时开发（前端热更 + Go 绑定）
wails dev

# 生产构建（产物 build/bin/TermLink.exe）
wails build

# 后端单元测试
go test ./backend/...
```

## 数据与安全说明

- 数据目录：默认 `~/.termlink/`（可用设置切换）；JSON 持久化，字段 camelCase，兼容旧版目录。
- 主密码启用后会话敏感字段加密保存；忘记密码可在锁屏页"重置并解除锁定"（已加密字段将不可恢复）。
- 密钥、跳板、隧道等均本地保存，不做云上传。

## 相关文档

- `docs/architecture.md` 架构说明
- `docs/migration/contract.md` 原版迁移契约
- `docs/验收清单.md` 功能验收清单
- `docs/问题/待办.md` 迭代中延后的待办
