// SSH 会话断开类错误的统一判定与重连派发。
// SFTP 面板与远程编辑器共用, 避免断开后各组件文案/行为不一致。

/** 错误是否属于"SSH 连接已断开"类(后端 sshx 文案或常见网络中断信息)。 */
export function isSessionClosedError(e: unknown): boolean {
  const msg = String(e).toLowerCase()
  return /sshx:.*(连接不存在|连接不可用|尚未建立连接|连接未启用)|channel\s*closed|ssh.*(closed|disconnected|terminated|reset|not connected)|broken\s*pipe|connection\s*reset|remote\s*closed|EOF/.test(msg)
}

export interface SshReconnectDetail {
  sessionId: string
  connId?: string
  /** 触发重连的动作名, 仅用于日志/提示。 */
  action?: string
}

/** 派发统一重连事件: TerminalView 监听后复用原 pane 的会话配置重建连接。 */
export function requestSshReconnect(detail: SshReconnectDetail): void {
  window.dispatchEvent(new CustomEvent('tl-ssh-reconnect', {detail}))
}
