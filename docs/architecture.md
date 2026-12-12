# TermLink Go 版架构说明

> 本文档随里程碑演进持续更新。当前状态: M0–M10 主体完成, M11 测试/文档进行中。

## 1. 技术栈

| 层 | 选型 |
| --- | --- |
| 桌面壳 | Wails v2 (WebView2 + Go)，无边框自绘标题栏(后续里程碑开启) |
| 后端 | Go (module `termlink`)，目录 `backend/` |
| 前端 | Vue 3 + TypeScript + Vite + Naive UI + Pinia，目录 `frontend/` |
| 终端 | @xterm/xterm + addon-fit/web-links/webgl |
| 协议 | x/crypto/ssh + pkg/sftp; 自研 telnet/ftp/vnc; Windows ConPTY 本地终端 |

## 2. 目录结构

```
nextterm-go/
├── main.go                  # Wails 入口(根, 受 internal 规则限制不引入 internal 包)
├── wails.json / go.mod
├── backend/
│   ├── model/               # 持久化实体与事件负载 (camelCase JSON, 兼容旧版 ~/.termlink)
│   ├── store/               # DataStore: 内存集合 + JSON 原子落盘 + dataDir + V1 迁移
│   ├── crypto/              # 主密码锁: PBKDF2-HMAC-SHA256(600k) + AES-256-GCM
│   ├── events/              # 事件名常量 + payload + Emitter 接口
│   ├── sshx/                # SSH/SFTP 连接管理(事件流/认证/exec/sftp-only)
│   ├── telnetx serialx      # Telnet / 串口网络会话
│   ├── localterm            # 本地终端 cmd/powershell/wsl(Cygwin 支撑, windows)
│   ├── transfer/            # 并发传输队列(SFTP 上传下载/续传/取消)
│   ├── keysx/               # SSH 密钥对管理与部署
│   ├── monitor/             # 远程监控采样(经 SSH exec 解析 /proc 等)
│   ├── tunnelx/             # SSH 隧道: 本地转发 + 动态 SOCKS5(复用会话)
│   ├── ftpx/                # FTP 客户端(标准库, 含内存假服务器测试)
│   ├── rdpx/                # RDP(mstsc+cmdkey, windows; 其他平台占位)
│   ├── cygwinx/             # Cygwin/MSYS 探测
│   ├── serversx/            # 内置服务器运行时(HTTP/iperf/Telnet)
│   └── app/                 # Wails 绑定门面(App), 聚合各服务与编排
├── frontend/                # Vue3 前端(见 README)
│   └── src/{components,stores,utils,bridge,views,types}
└── docs/                    # 架构/迁移对照/验收清单/问题与待办
```

## 3. 分层职责

- **model**: 实体 JSON 契约唯一来源。序列化 tag 与旧版 TermLink(~/.termlink) 对齐以保证旧数据可解析; 新增/改名语义见 store 迁移。
- **store**: 内存态 + 写穿(原子 tmp+rename)。`config.json`(固定于 `~/.termlink`) 记录 `dataDir`; 业务文件位于数据目录。首启注入默认 servers(9) 与 demo 命令; 检测旧版 `favorites.json` 自动合并迁移。
- **crypto**: 与旧版算法一致(PBKDF2 600k + AES-256-GCM + nonce12), 可解密存量加密字段; 内存密钥解锁态持有, Lock 清零。
- **events**: 后端→前端推送。生产 Emitter 由 App.Emit 经 Wails runtime 实现, 测试可注入。
- **app**: 供 Wails Bind 的门面方法(前端 bridge 经 wailsjs 调用), 承担加密字段解/加密、收藏联动等跨域编排。

## 4. 数据流(以 SSH 会话为例, M4 落地)

点击会话 → bridge.sshConnect(sessionId, auth) → app.ConnectionManager 建连 → 读循环 → Emit("ssh-data", payload{connectionId, sessionId, data}) → 前端 xterm 写; 键盘 onData → bridge.sshWrite → channel。resize/状态/二次认证同通道。

## 5. 跨平台策略

协议层(ssh/telnet/ftp/serial)纯 Go 跨平台; Windows 专有(mstsc/cmdkey/ConPTY/串口/Cygwin)以 `_windows.go` / `_unix.go` 文件与能力探测隔离。

## 6. 设计决策记录(ADR 摘要)

- **D1** 包不放 `internal/`: Wails 要求 main 位于 module 根, Go internal 规则阻止根 main 引用 `backend/internal/*`, 因此改为 `backend/<pkg>`。
- **D2** 命令库文件名 `favorites.json` → `commands.json`(语义改名), 启动自动迁移旧文件(合并而非覆盖 demo)。
- **D3** 敏感字段仍以 `password/privateKey/passphrase` 字符串存储(与旧版同结构): 未启用主密码为明文, 启用后 `base64(nonce||AES-GCM)`。
- **D4** 时间字段使用 ISO8601 字符串(与旧版一致, 避免时区解析差异)。
- **D5** 会话双击按协议分发: `PaneView` 统一路由 term(ssh/telnet/serial/local)/sftp/ftp/rdp/外部位, 杜绝"误当 SSH"。
- **D6** 独立 SFTP/隧道/监控等复用 sshx 已建客户端(按 connID/记录 id 提供), 不重复拨号。
- **D7** 前端派生状态必须基于响应式容器(reactive(Map)/pinia), 避免常驻面板 computed 失效。
- **D8** SSH 凭据解析顺序固定为: 会话明文 > 会话引用的全局凭据 > 全局设置默认凭据; 认证方式只解析对应类型, 密码/私钥不混用。
- **D9** SFTP 目录项按 `Lstat` 判定链接(不跟随), 软链接用 `ReadLink` 解析相对目标, `Stat` 跟随判断目标类型; 删除链接只删链接本身, 防止递归删除目标目录。
- **D10** 登录脚本支持 `command | macro | inline` 三种类型; inline 内容随会话持久化, 连接后逐行发送。
- **D11** 自动提权分 `sudo` / `su`: sudo 用登录账号密码(`-S` 走 stdin)覆盖终端/监控/SFTP, 其中 SFTP 通过 `sudo sftp-server` + `NewClientPipe` 启动, 失败记录原因并回退普通权限; su 只发送终端切换序列, 需目标用户密码且无法自动校验。
- **D12** 快速处理面板按会话存于 `SessionConfig.quickItems/quickFolders`, 写入走专用接口 `UpdateSessionQuick`(只改这两个字段), 避免整体回写会话时对凭据重复加密。

## 7. 已实现模块总览(前端入口)
| 能力 | 入口 | 后端包 |
| --- | --- | --- |
| 会话/命令/宏/笔记树 | 左侧四标签 + 收藏工具栏 | store |
| SSH/Telnet/串口/本地终端 | 菜单栏/标签 PaneView→TerminalView | sshx/telnetx/serialx/localterm |
| SFTP(含直连/分屏/软链接) | SFTP 面板 | sshx.SftpListDir… |
| SFTP 整目录下载 / 权限归属 / 快速删除 | SFTP 右键 + 传输队列 | transfer + sshx(SftpWalkFiles/SftpChmodEx/SftpChownEx/SftpDeleteFast) |
| 快速处理面板(每会话) | 右侧「快速」标签 | store(UpdateSessionQuick) |
| SSH 自动提权(sudo/su) | 会话编辑 → 登录后自动提权 | sshx.ElevateShell |
| FTP / RDP | PaneView→FtpView/RdpView | ftpx/rdpx |
| 传输队列 | SFTP 底部队列/抽屉 | transfer |
| 隧道管理 | 工具→SSH 隧道 | tunnelx |
| 远程监控 / 网络工具 | 工具→远程监控/网络工具 | monitor / app(nettools) |
| 内置服务器 | 工具→内置服务器 | serversx |
| 凭据库 / 登录脚本 | 工具→凭据管理; 会话编辑 | crypto / store |
| 全局设置 / 密钥管理 / 数据目录 | 设置菜单(可拖动弹窗) | store / keysx |
| 主密码锁/指纹伪装 | 设置菜单 + CryptoGate | crypto / app |
