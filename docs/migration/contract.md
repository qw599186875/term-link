# 迁移对照契约(原版 TermLink → TermLink Go)

> 依据对原项目 nextterm-rust-react(仅只读) 的代码级提取整理。
> Go 实现以本契约为基线; 若与源码冲突以本文件修订为准。

## 1. 实体 JSON 字段(已实现于 backend/model, camelCase)

| 文件 | 实体 | 要点 |
| --- | --- | --- |
| sessions.json | SessionConfig | id,name,protocol(ssh/rdp/vnc/telnet/serial/ftp),host,port,username,authMethod(password/publickey/keyboard-interactive),password,privateKey,passphrase,parentFolderId,folderPath,sortOrder,tagColor,enableX11,keepAliveInterval(默认30),proxySessionId,createdAt,updatedAt |
| folders.json | SessionFolder | id,name,parentFolderId,folderPath,sortOrder |
| settings.json | AppSettings(单对象) | theme(dark),fontSize(14),language(zh-CN),editorPath,monitorInterval(5),cpuAlertThreshold(80),memoryAlertThreshold(85),x11Enabled,x11VcxsrvPath,masterPasswordEnabled,rememberMasterPassword,passwordSavePolicy(ask),proxyTimeout(60),clientFingerprint(xshell),customClientBanner |
| commands.json | Command(命令库) | id,name,command,note,folderPath,sortOrder,createdAt; 空文件夹清单存 command_folders.json([]string 完整路径) |
| macros.json | MacroRecord | id,name,note,events[{keyChar,delayMs}],folderPath,sortOrder(int64),createdAt,updatedAt; macro_folders.json 同 |
| notes.json | NoteRecord | id,title,content(Markdown),folderPath,sortOrder(int64),createdAt,updatedAt; note_folders.json 同 |
| starred.json | Favorite | id,type(session/command/macro/note),refId,createdAt; 去重键 type+refId |
| tunnels.json | TunnelConfig | tunnelType(local/remote/dynamic),sshSessionId,localHost(127.0.0.1),localPort,remoteHost,remotePort,autoStart,autoReconnect,reconnectInterval(10),active,proxyRules[{id,name,application,scope(Go 版扩展: 范围表达式, 如 `10.0.2.1:10022;192.168.5.0/24;*.corp`),targetHost,targetPort(兼容旧字段, scope 为空时生效),action(proxy/direct),sortOrder}],proxyDefaultAction,sortOrder,时间戳 |
| servers.json | ServerConfig(9 固定: tftp/ftp/http/ssh/telnet/nfs/vnc/cron/iperf) | 端口 69/21/8080/22/23/2049/5900/0/5201; 单 struct 覆盖各协议特有字段 |
| transfer_history.json | TransferHistoryEntry | sessionId,serverIp,fileName,remotePath,localPath,direction,fileSize,status,error,createdAt; 上限 200, 最新在前 |
| crypto.json | crypto.Meta | salt(base64 32B),verifyToken,version=1,remember,rememberToken,deviceSalt |
| config.json(固定目录) | 仅 dataDir | 固定于 ~/.termlink, 不随数据目录迁移 |

> RDP/VNC/Serial/FTP 协议特有参数不入 sessions.json, 连接时经独立 Options 传入(后端无持久化)。
> 旧版前端占位(mock)不落盘: SFTP 书签/快速连接历史/串口模板 → Go 版将实现落盘(更合理)。

## 2. 加密契约(crypto 兼容)

- PBKDF2-HMAC-SHA256, iterations=600000, salt=32B(base64), key=32B
- AES-256-GCM, nonce=12B, 字段密文 = base64(nonce||ciphertext)
- VerifyToken 明文 = "TERMLINK_MASTER_KEY_VERIFY_V1"
- remember_token = base64(nonce || GCM(固定盐派生key, REMEMBER_VERIFY(32B)||masterPassword))
  固定盐派生: PBKDF2(password=RememberSalt 常量, salt=random device_salt 32B)

## 3. 事件契约(backend/events)

| 事件 | 负载关键字段 |
| --- | --- |
| ssh-status | connectionId,sessionId,status(connecting/connected/disconnected/error),message,disconnectedAt(RFC3339, 断开/失败时间) |
| ssh-data | connectionId,sessionId,data(base64→Uint8Array) |
| ssh-auth-info-request | requestId,name,instructions,prompts[{prompt,echo}] |
| transfer-progress | id,name,sessionId,serverIp,direction,localPath,remotePath,progress,sentBytes,totalBytes,status(pending/inProgress/completed/failed/cancelled/paused),error |
| local-term-data / local-term-status | terminalId,data / terminalId,status(started/exited/error),message,exitCode |
| telnet-data / telnet-status | sessionId,data / sessionId,status(connected/disconnected/error) |
| serial-data / serial-status | 同 telnet |
| monitor-data | MonitorSnapshot(见 backend/model/monitor.go) |
| server-log | serverId,level(info/warn/error),message,timestamp |

## 4. 命令面速查(Go 绑定对应)

store/settings/dataDir → Get/Add/Update/Delete Sessions Folders Settings; SetDataDir
commands/macros/notes/favorites → 各 List/Add/Update/Delete + Folder(Add/Rename/Delete)
tunnels → CRUD + Reorder; servers → List/Save; transfer-history → List/Clear
crypto → Status/Setup/Unlock/Lock/ChangePassword/Remove/Verify/Remember/Forget/AutoUnlock
export/import all → sessions+folders+settings
(SSH/SFTP/Keys/Proxy/Transfer/LocalTerm/Monitor/Net/RDP/VNC/FTP/Serial/Telnet/Server 命令族于 M4~M9 按原 lib.rs 逐个对齐)

## 5. 向后兼容要点

- 默认数据目录 ~/.termlink(与旧版相同); config.json.dataDir 控制迁移
- keys.json + keys/ 目录固定在 ~/.termlink/keys(不随 dataDir)
- 旧 favorites.json → 启动合并迁移 commands.json 并归档 .v1-imported
- 字段默认容忍: Go 反序列化缺失字段 → 零值; 避免旧数据解析失败
