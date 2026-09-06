// 会话 -> 活跃连接 id 注册表(SSH pane 建立后注册; SFTP pane 依此取连接)。
// 使用 reactive(Map): 面板常驻挂载时 computed 仍能感知注册变化并自动重算。
import {reactive} from 'vue'

const map = reactive(new Map<string, string>())

export function setSessionConn(sessionId: string, connId: string) {
  map.set(sessionId, connId)
}

export function getSessionConn(sessionId: string): string | undefined {
  return map.get(sessionId)
}

export function dropSessionConn(sessionId: string) {
  map.delete(sessionId)
}
