# TermLink Go 版架构说明

> 本文档随里程碑演进持续更新。当前状态: M1 后端地基完成。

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
│   └── app/                 # Wails 绑定门面(App), 聚合各服务
│       (后续: sshx/transfer/terminal/proto/monitor/netsvc/server/...)
├── frontend/                # Vue3 前端(见 docs/frontend 里程碑文档)
└── docs/                    # 需求/架构/迁移对照/验收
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
