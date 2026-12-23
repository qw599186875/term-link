// 后端推送事件契约(与 backend/events 对齐)。
export const EVT = {
  sshStatus: 'ssh-status',
  sshData: 'ssh-data',
  sshAuthRequest: 'ssh-auth-info-request',
  sshShellReady: 'ssh-shell-ready',
  sshProgress: 'ssh-progress',
  transferProgress: 'transfer-progress',
  localTermData: 'local-term-data',
  localTermStatus: 'local-term-status',
  telnetData: 'telnet-data',
  telnetStatus: 'telnet-status',
  serialData: 'serial-data',
  serialStatus: 'serial-status',
  monitorData: 'monitor-data',
  serverLog: 'server-log',
  sftpEditStatus: 'sftp-edit-status',
  editorCloseRequest: 'editor-close-request',
  filesDropped: 'tl-files-dropped',
  mqMessage: 'mq-message',
  dockerExecData: 'docker-exec-data',
  dockerExecExit: 'docker-exec-exit',
  dockerLogData: 'docker-log-data',
  dockerLogExit: 'docker-log-exit',
  vncStatus: 'vnc-status',
  vncFrame: 'vnc-frame',
  vncClipboard: 'vnc-clipboard',
  vncBell: 'vnc-bell',
  pluginStatus: 'plugin-status',
  updateProgress: 'update-progress',
  xshellOpen: 'xshell-open',
  aiSshStream: 'ai-ssh-stream',
  monitorWindowClosed: 'monitor-window-closed'
} as const

export interface MonitorWindowClosedPayload {
  connId: string
  window?: string
}

export interface AuthPromptItem {
  prompt: string
  echo: boolean
}

export interface SshStatusPayload {
  connectionId: string
  sessionId: string
  status: 'connecting' | 'connected' | 'disconnected' | 'error'
  message?: string
  /** 断开/失败时间(RFC3339), 仅 disconnected/error 时存在。 */
  disconnectedAt?: string
  /** 主机密钥校验失败时附加(仅 error): 供前端弹窗展示指纹并决定是否信任。 */
  hostKeyHost?: string
  hostKeyFingerprint?: string
  hostKeyType?: string
  /** true 表示该主机已在 known_hosts 中但密钥不同(高风险, 不提供一键信任)。 */
  hostKeyChanged?: boolean
  /** 认证阶段失败(缺少凭据/私钥不可用/密码错误等), 前端弹密码框引导重新输入或切换账号。 */
  authFailed?: boolean
}

export interface SshProgressPayload {
  connectionId: string
  sessionId: string
  /** 阶段: prepare/auth/tcp/proxy/handshake/connected/ready/elevate */
  stage: string
  message: string
  /** false 表示该阶段失败/中止 */
  ok: boolean
}

export interface SshShellReadyPayload {
  connectionId: string
  sessionId: string
}

export interface TerminalDataPayload {
  connectionId: string
  sessionId: string
  /** base64 编码的原始字节 */
  data: string
}

export interface AuthInfoPayload {
  requestId: string
  name: string
  instructions: string
  prompts: AuthPromptItem[]
}

export interface TransferProgressPayload {
  id: string
  name: string
  sessionId: string
  serverIp: string
  direction: 'upload' | 'download'
  localPath: string
  remotePath: string
  progress: number
  sentBytes: number
  totalBytes: number
  status: string
  error?: string
  /** 任务类型: file 单文件 / dirDownload 整目录下载(旧后端无此字段)。 */
  kind?: string
  /** 整目录下载的已完成条目数与总条目数。 */
  itemsDone?: number
  itemsTotal?: number
  /** 整目录下载当前正在传输的相对路径。 */
  currentFile?: string
}

export interface LocalTermDataPayload {
  terminalId: string
  data: string
}

export interface LocalTermStatusPayload {
  terminalId: string
  status: 'started' | 'exited' | 'error'
  message?: string
  exitCode?: number
}

export interface TelnetDataPayload {
  sessionId: string
  data: string
}

export interface TelnetStatusPayload {
  sessionId: string
  status: string
  message?: string
}

export type SerialDataPayload = TelnetDataPayload
export type SerialStatusPayload = TelnetStatusPayload

/** 本机编辑器编辑会话状态(与后端 model.SftpEditSession 对应)。 */
export interface SftpEditSessionPayload {
  id: string
  connId: string
  sessionId?: string
  remotePath: string
  localPath: string
  status: 'editing' | 'syncing' | 'synced' | 'conflict' | 'failed'
  error?: string
  remoteModified?: string
  size: number
  localModified?: string
  lastSync?: string
  bom?: boolean
  crlf?: boolean
}

/** 消息队列订阅收到的消息(与后端 model.MqMessage 对应)。 */
export interface MqMessagePayload {
  id: string
  connectionId?: string
  subscriptionId?: string
  protocol?: string
  destination: string
  body: string
  bodyEncoding?: string
  size: number
  truncated?: boolean
  contentType?: string
  headers?: Record<string, string | undefined>
  properties?: Record<string, string | undefined>
  timestamp?: string
  partition?: number
  offset?: number
  qos?: number
  retain?: boolean
  deliveryTag?: number
  frames?: string[]
  redelivered?: boolean
}

/** base64 -> Uint8Array(用于 xterm.write)。 */
export function decodeBase64ToBytes(b64: string): Uint8Array {
  const bin = atob(b64)
  const bytes = new Uint8Array(bin.length)
  for (let i = 0; i < bin.length; i++) {
    bytes[i] = bin.charCodeAt(i)
  }
  return bytes
}

/** docker exec 交互终端 / docker logs -f 流式输出负载(与后端 events.DockerStreamDataPayload 对应)。 */
export interface DockerStreamDataPayload {
  sessionId: string
  /** base64 编码的原始字节 */
  data: string
}

/** docker exec 交互终端 / docker logs -f 结束负载。status: exited | error | closed */
export interface DockerStreamExitPayload {
  sessionId: string
  status: 'exited' | 'error' | 'closed' | string
  exitCode?: number
  message?: string
}

/** VNC 单个矩形像素更新(与后端 events.VncRect 对应, data 为 base64 RGBA)。 */
export interface VncRectPayload {
  x: number
  y: number
  w: number
  h: number
  /** base64 编码的 RGBA 像素(w*h*4 字节) */
  data: string
}

/** VNC 帧更新(与后端 events.VncFramePayload 对应)。 */
export interface VncFramePayload {
  connectionId: string
  sessionId?: string
  width: number
  height: number
  /** 可空: 仅表示桌面尺寸变化 */
  rects?: VncRectPayload[]
}

/** VNC 连接状态(与后端 events.VncStatusPayload 对应)。 */
export interface VncStatusPayload {
  connectionId: string
  sessionId?: string
  status: 'connecting' | 'connected' | 'disconnected' | 'error' | string
  message?: string
  desktopName?: string
}

/** VNC 远端剪贴板文本(与后端 events.VncClipboardPayload 对应)。 */
export interface VncClipboardPayload {
  connectionId: string
  sessionId?: string
  text: string
}

/** VNC 远端响铃(与后端 events.VncBellPayload 对应)。 */
export interface VncBellPayload {
  connectionId: string
  sessionId?: string
}

/** 插件状态变化负载(与后端 model.PluginStatusPayload 对应)。 */
export interface PluginStatusPayload {
  id: string
  status: 'stopped' | 'running' | 'pending' | 'error' | string
  error?: string
}

/** 更新包下载进度负载(与后端 events.UpdateProgressPayload 对应)。 */
export interface UpdateProgressPayload {
  downloaded: number
  /** 服务端未返回 Content-Length 时为 -1。 */
  total: number
  /** 0-100, 总大小未知时为 0。 */
  percent: number
}

/** SSH AI 助手流式过程事件(与后端 model.AISshStreamPayload 对应)。 */
export interface AISshStreamPayload {
  sessionKey: string
  taskId?: string
  runId?: string
  seq: number
  round?: number
  kind: 'round_start' | 'text_delta' | 'step_upsert' | 'pending' | string
  channel?: 'answer' | 'reasoning' | 'progress' | string
  delta?: string
  step?: {
    id?: string
    kind?: string
    skillId?: string
    pluginId?: string
    pluginName?: string
    toolName?: string
    capabilityId?: string
    capabilityName?: string
    preview?: boolean
    command: string
    risk?: string
    readOnly?: boolean
    status: string
    output?: string
    error?: string
    durationMs?: number
  }
  pending?: {
    kind?: string
    command: string
    reason?: string
    risk?: string
    mode?: string
  }
}
