# TermLink

一款 **Go + Wails v3 + Vue 3** 实现的跨平台桌面运维终端（Windows / macOS / Linux），布局参照 MobaXterm：左侧会话树与功能导航，中间终端标签与分屏，右侧按需切到文件、监控或工具面板。数据目录沿用 `~/.termlink`，与旧版兼容。

## 重点功能

- **批量执行模式**：分屏窗口按 A / B / C / D 分组，同组输入同步执行、各组互不干扰，单窗口可「排除」，支持多重粘贴与 1 / 2 / 3 / 4 分屏预设。
- **监控中心**：性能、进程、端口、磁盘、网卡、防火墙、服务、Docker、系统信息 9 个页签，可切换为独立原生监控窗口。
- **代理浏览器**：浏览器流量走当前 SSH 会话，一键访问服务器侧私网页面（仅 Windows 拉起系统浏览器）。
- **插件中心**：支持 JS 脚本（内嵌 goja）、iframe 网页面板与 Go 原生插件；内置国密加解密工具（SM2 / SM3 / SM4）。
- **AI 接入**：接入 DeepSeek、通义千问、腾讯混元、智谱 GLM、Kimi、豆包、MiniMax、硅基流动、OpenAI、Azure OpenAI、Ollama 等厂商，也支持本地 AI Agent CLI；SSH 侧有 AI 助手（三档权限、流式输出、对话落盘），SQL 面板支持生成 / 优化 / 解释 SQL。
- **多连接**：SSH、SFTP、Telnet、串口、本地终端、RDP、FTP、VNC；MySQL / PostgreSQL / SQL Server / Oracle；Redis / MongoDB / Elasticsearch；MQTT / RabbitMQ / Kafka / RocketMQ / STOMP(ActiveMQ) / ZeroMQ。
- **自动提权**：非 root 账号可配置登录提权（sudo / su），覆盖终端、监控与 SFTP，密码经 stdin 传递。

## 功能说明

### 连接与终端
- **SSH**：密码 / 私钥 / 键盘交互认证，凭据库与按认证方式选择全局凭据，登录脚本（命令 / 宏 / 自定义脚本），断线重连，终端自适应，xterm.js，多账号会话切换，空闲保活；支持会话多级代理链（可拖拽排序与校验）。
- **SFTP**：右侧常驻文件面板（列宽可调、路径输入、收藏夹、上传下载、权限、重命名、软链接识别与跳转），独立 SFTP 会话，传输队列（进度 / 取消 / 历史），Windows 支持拖出下载。
- **其他协议**：Telnet、串口、本地终端（cmd / PowerShell / WSL / Cygwin）、FTP、RDP（cmdkey + mstsc，Windows）、内置 VNC（RFB 3.3/3.7/3.8）客户端。
- **会话管理**：会话树（多级文件夹 / 拖拽移入 / 收藏 / 导入导出 / 搜索）、多标签与水平 / 垂直分屏、快速连接、会话保存后自动连接。

### 数据连接
- **数据库工作台**：MySQL、PostgreSQL、SQL Server、Oracle，支持表浏览、查询与 AI SQL 助手。
- **NoSQL**：Redis（树形逻辑库与键目录、批量过滤操作、Hex / Base64 值查看）、MongoDB、Elasticsearch。
- **消息队列**：MQTT、RabbitMQ、Kafka、RocketMQ、STOMP、ZeroMQ 的发布 / 订阅 / 查看。

### 监控与运维工具
- **监控中心**：CPU / 内存 / 磁盘 / 网络 / 负载、进程（支持远端过滤与操作保护）、端口、网卡、防火墙（zone / 服务 / 端口 / 富规则）、systemd 服务（操作保护）、Docker（容器 / 镜像 / 重启策略与常用操作）、系统信息。
- **Docker / 防火墙管理**、**公钥一键部署**（先检查目标账号与 `authorized_keys` 再写入）。
- **SSH 隧道**：本地转发、远程转发、动态 SOCKS5、动态隧道 exec 转发模式（sshd 拒绝 direct-tcpip 时的兼容方案）。
- **网络工具箱**（Ping / Traceroute / Nslookup）与**内置服务器**（HTTP 静态、Iperf、Telnet、TFTP、FTP、Cron、SSH / SFTP）。

### 效率与扩展
- 命令库（按系统与组件分类）、宏录制与回放、登录脚本、Markdown 笔记（源码 / 预览分屏）、收藏工具栏、回收站。
- **插件中心**：
  - JS 脚本插件（内嵌 goja，`tl` SDK：注册方法、宿主能力、存储 / 剪贴板 / 会话封装与日志）；
  - iframe 网页面板插件（本地静态服务 + 消息桥 SDK）；
  - Go 原生插件（内置国密加解密面板：SM2 / SM3 / SM4、填充模式、SHA-224、Hex / Base64 / Base64 URL-safe，兼容 Xshell `.xsh` 启动方式）；
  - 插件可声明 `agentTools` 与 `capabilities` 能力包，供 SSH AI 助手按风险等级调用（危险操作二次确认）。
- **AI**：多厂商 Provider 预设（API Key 加密存储）、本地 Agent CLI（CodeBuddy、Qoder、DeepSeek Harness、Qwen Code、Kimi Code 等）、SSH AI 助手（只读 / 建议 / 标准三档权限，内置命令安全策略：deny / destructive / normal）、SQL 助手。

### 安全
- 主密码采用 AES-GCM + PBKDF2，凭据、密钥、会话等敏感字段加密后保存在本机 `~/.termlink`，不上传。
- 全屏锁门、记住密码自动解锁、忘记密码恢复流程、SSH 客户端指纹伪装、退出确认。
- SSH 提权密码经 stdin 传递，不出现在命令行与进程参数中。

### 在线更新
- 「帮助 → 检查更新…」：检查 → 展示版本与更新说明 → 应用内下载（带进度）→ 二次确认后拉起安装程序并退出。
- 更新源优先 Gitee Release，失败自动回退 GitHub Release；自动安装仅 Windows。

## 技术栈

- 后端：Go 1.26 + Wails v3（`github.com/wailsapp/wails/v3`）
- 前端：Vue 3 + TypeScript + Vite、Naive UI、Pinia、Tailwind CSS、xterm.js、CodeMirror
- 结构：`backend/` 按协议 / 服务分包，由 `backend/app` 聚合为 Wails 绑定；`frontend/src` 为 stores / bridge / views / components

## 开发与构建

```bash
# 依赖安装（首次）
cd frontend && npm install
go mod download

# 实时开发（前端热更 + Go 绑定）
wails3 dev

# 分平台打包（产物在 bin/）
wails3 task windows:package VERSION=0.1.1   # Windows: NSIS 安装包 + 便携版 zip
wails3 task darwin:package  VERSION=0.1.1   # macOS: TermLink.app（需在 macOS 上执行）
wails3 task linux:build     VERSION=0.1.1   # Linux: 可执行文件
wails3 task linux:create:deb VERSION=0.1.1  # Linux: .deb 包（需 GTK4 + WebKitGTK 6.0 开发包）

# 注意：wails3 dev 会用开发构建覆盖 bin/TermLink.exe（不带 -H windowsgui，会多一个控制台窗口），
# 发布前必须重新执行上面的打包命令，不要直接分发 bin/ 下的旧 exe。

# 版本号同步（发布前，更新 config.yml / info.json / Info.plist / nfpm.yaml）
python scripts/bump_version.py 0.1.1

# 后端单元测试
go test ./backend/...
```

### 三端自动构建（GitHub Actions）

推送 `v*` 标签或手动触发 `.github/workflows/release.yml`，由 GitHub 托管 runner 并行构建 Windows / macOS (arm64) / Linux 产物并发布 GitHub Release；若仓库配置了 `GITEE_TOKEN` 密钥，还会调用 `scripts/release_gitee.py` 把同一批产物同步到 Gitee Release。

| 平台 | 产物 |
|---|---|
| Windows x64 | `TermLink-<v>-win-x64-setup.exe`、`TermLink-<v>-win-x64-portable.zip` |
| macOS 12+ (Apple Silicon) | `TermLink-<v>-macos-arm64.zip`（内含 `TermLink.app`，ad-hoc 签名，首次打开需右键 → 打开） |
| Linux x64 (Ubuntu 24.04+) | `TermLink-<v>-linux-x64.deb`、`TermLink-<v>-linux-x64.tar.gz`（需 GTK4 + WebKitGTK 6.0） |

发布说明放在 `.github/release-notes/v<版本>.md`，CI 会作为 Release 正文。

**发布新版本步骤：**

1. `python scripts/bump_version.py 0.1.2`，同步更新 `.github/release-notes/v0.1.2.md` 与 README 变更说明，提交并推送到 Gitee `wails3` 与 GitHub `main`。
2. 打标签并推动：`git tag v0.1.2 && git push origin v0.1.2 && git push github v0.1.2`。
3. 等 GitHub Actions 跑完三端构建与发布；若 Gitee 同步步骤超时，本地执行
   `python scripts/release_gitee.py --version 0.1.2 --files "bin/release/TermLink-0.1.2-win-x64-setup.exe,..." --notes-file .github/release-notes/v0.1.2.md --replace` 补传。

## 平台差异

- **Windows x64**：功能完整（含本地终端、代理浏览器、RDP、拖出下载、自动安装更新）。
- **macOS / Linux**：SSH / SFTP / 数据库 / 监控 / 插件 / AI 等核心功能一致；本地终端、代理浏览器、RDP、拖出下载、自动安装更新暂未实现（以 Windows 为准）。
- 非 Windows 平台需系统自带 GTK4 + WebKitGTK 6.0（Ubuntu 24.04 自带）；macOS 最低 12.0。

## 下载

- Gitee Releases：<https://gitee.com/juede/term-link/releases>
- GitHub Releases：<https://github.com/qw599186875/term-link/releases>

## 数据与安全说明

- 数据目录：默认 `~/.termlink/`（可在设置中切换）；JSON 持久化，字段 camelCase，兼容旧版目录。
- 主密码启用后会话敏感字段加密保存；忘记密码可在锁屏页「重置并解除锁定」（已加密字段将不可恢复）。
- 密钥、跳板、隧道等均本地保存，不做云上传。

## 仓库结构

- `backend/` Go 后端（按功能分包，`backend/app` 为 Wails 绑定门面）
- `frontend/` Vue 3 前端
- `build/` Wails v3 三端构建配置与资源（Windows NSIS、macOS Info.plist、Linux nfpm 等）
- `scripts/` 发布脚本（`bump_version.py` 版本同步、`release_gitee.py` Gitee Release 发布 / 同步）
- `site/` 官网静态页源文件
- `third_party/zmodem/` 内嵌的 ZMODEM 协议库（上游仓库已下线，通过 `go.mod` 的 `replace` 引用）
- `.github/workflows/release.yml` 三端构建与发布流水线
