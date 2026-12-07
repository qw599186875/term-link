// 后端推送事件契约(与 backend/events 对齐)。
export const EVT = {
  sshStatus: 'ssh-status',
  sshData: 'ssh-data',
  sshAuthRequest: 'ssh-auth-info-request',
  sshShellReady: 'ssh-shell-ready',
  transferProgress: 'transfer-progress',
  localTermData: 'local-term-data',
  localTermStatus: 'local-term-status',
  telnetData: 'telnet-data',
  telnetStatus: 'telnet-status',
  serialData: 'serial-data',
  serialStatus: 'serial-status',
  monitorData: 'monitor-data',
  serverLog: 'server-log'
} as const

export interface AuthPromptItem {
  prompt: string
  echo: boolean
}

export interface SshStatusPayload {
  connectionId: string
  sessionId: string
  status: 'connecting' | 'connected' | 'disconnected' | 'error'
  message?: string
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

/** base64 -> Uint8Array(用于 xterm.write)。 */
export function decodeBase64ToBytes(b64: string): Uint8Array {
  const bin = atob(b64)
  const bytes = new Uint8Array(bin.length)
  for (let i = 0; i < bin.length; i++) {
    bytes[i] = bin.charCodeAt(i)
  }
  return bytes
}
