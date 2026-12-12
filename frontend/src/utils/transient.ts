// 临时连接目标注册表(快速连接等未持久化为会话的连接)。M4 连接引擎读取。
export interface ConnTarget {
  protocol: string
  host: string
  port: number
  username: string
  password?: string
  authMethod?: string
  privateKey?: string
  passphrase?: string
  passwordCredentialId?: string
  privateKeyCredentialId?: string
}

const map = new Map<string, ConnTarget>()

export function registerTarget(id: string, t: ConnTarget) {
  map.set(id, t)
}

export function getTarget(id: string): ConnTarget | undefined {
  return map.get(id)
}

export function unregisterTarget(id: string) {
  map.delete(id)
}
