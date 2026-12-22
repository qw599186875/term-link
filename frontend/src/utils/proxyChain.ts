// 多级代理链工具: 有效链提取、链展示与自身/重复/循环校验。

/** 带代理配置的会话(表单或已保存会话均适用)。 */
export interface ProxyChainConfig {
  proxySessionId?: string
  /** 多级代理链(最外层 → 最内层)。 */
  proxyChain?: string[]
}

/** 会话树中的会话信息(用于展示名称/地址与构建引用图)。 */
export interface ProxyChainSession extends ProxyChainConfig {
  id: string
  name?: string
  host?: string
  port?: number
}

/** 有效代理链(最外层 → 最内层): 多级链非空时优先, 否则回退旧的单代理字段。 */
export function effectiveProxyChain(s?: ProxyChainConfig | null): string[] {
  if (!s) return []
  const chain = (s.proxyChain || []).map((x) => (x || '').trim()).filter(Boolean)
  if (chain.length) return chain
  return s.proxySessionId ? [s.proxySessionId] : []
}

/** 代理链显示文本, 如 “A → B”; withAddr=true 时附带地址 “A(host:port)”。 */
export function proxyChainLabel(
  chain: string[],
  lookup: (id: string) => ProxyChainSession | undefined,
  withAddr = false
): string {
  return chain
    .map((id) => {
      const s = lookup(id)
      if (!s) return id
      const name = s.name || id
      if (!withAddr || !s.host) return name
      return `${name}(${s.host}${s.port ? ':' + s.port : ''})`
    })
    .join(' → ')
}

/**
 * 校验当前会话的代理链:
 * - 禁止包含当前会话自身;
 * - 禁止重复项;
 * - 沿各会话配置的最内层代理递归解析时禁止成环(如 A → B → A)。
 * 返回空字符串表示通过; 否则返回含具体冲突路径的提示。
 */
export function validateProxyChain(
  currentId: string,
  chain: string[],
  sessions: ProxyChainSession[]
): string {
  const entries = chain.map((x) => (x || '').trim()).filter(Boolean)
  if (!entries.length) return ''
  const nameOf = (id: string): string => {
    if (currentId && id === currentId) {
      return sessions.find((s) => s.id === currentId)?.name || '当前会话'
    }
    return sessions.find((s) => s.id === id)?.name || id
  }
  const seen = new Set<string>()
  for (const id of entries) {
    if (currentId && id === currentId) return '代理链不能包含当前会话自身'
    if (seen.has(id)) return `代理链存在重复项「${nameOf(id)}」`
    seen.add(id)
  }
  // 最内层引用: 解析会话时真正先建立的代理是其有效链的最后一级。
  const upstreamOf = (id: string): string => {
    let up: string[] = []
    if (currentId && id === currentId) {
      up = entries
    } else {
      const s = sessions.find((x) => x.id === id)
      if (s) up = effectiveProxyChain(s)
    }
    for (let i = up.length - 1; i >= 0; i--) {
      const v = (up[i] || '').trim()
      if (v) return v
    }
    return ''
  }
  const state = new Map<string, 1 | 2>()
  const path: string[] = []
  const walk = (node: string): string => {
    state.set(node, 1)
    path.push(node)
    const next = upstreamOf(node)
    if (next) {
      const st = state.get(next)
      if (st === 1) {
        const idx = path.indexOf(next)
        const cycle = [...path.slice(idx), next].map(nameOf)
        return `代理链存在循环引用: ${cycle.join(' → ')}`
      }
      if (!st) {
        const err = walk(next)
        if (err) return err
      }
    }
    path.pop()
    state.set(node, 2)
    return ''
  }
  const starts = [currentId, ...entries].filter(Boolean)
  for (const start of starts) {
    if (state.get(start)) continue
    path.length = 0
    const err = walk(start)
    if (err) return err
  }
  return ''
}
