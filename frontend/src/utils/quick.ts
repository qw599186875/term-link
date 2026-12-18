// 快速连接输入解析与本地历史(localStorage, 与协议一致最多 50 条)。
export interface QuickTarget {
  protocol: string
  username: string
  host: string
  port: number
  raw: string
}

const KEY = 'tl.quick-history'

/** 解析 ssh://user@host:port / user@host / host:port 等形态。 */
export function parseQuick(input: string): QuickTarget | null {
  const raw = input.trim()
  if (!raw) return null
  const schemeRe =
    /^(ssh|sftp|telnet|rdp|vnc|ftp):\/\/(?:([^@/:\s]+)@)?([^@/:\s]+)(?::(\d{1,5}))?$/i
  const bareRe =
    /^(?:([^@:\s]+)@)?([^@/:\s]+)(?::(\d{1,5}))?$/

  let m = raw.match(schemeRe)
  let protocol = ''
  if (m) {
    protocol = m[1].toLowerCase()
  } else {
    m = raw.match(bareRe)
    if (!m) return null
    protocol = 'ssh'
  }
  const username = m[2] || ''
  const host = m[3]
  const portText = m[4]
  const port = portText ? Number(portText) : defaultPort(protocol)
  return {protocol, username, host, port, raw}
}

export function defaultPort(protocol: string): number {
  const map: Record<string, number> = {
    ssh: 22, sftp: 22, telnet: 23, rdp: 3389, vnc: 5900, ftp: 21
  }
  return map[protocol] || 22
}

export function formatQuick(t: QuickTarget): string {
  const user = t.username ? `${t.username}@` : ''
  return `${t.protocol}://${user}${t.host}:${t.port}`
}

export function listHistory(): QuickTarget[] {
  try {
    const list = JSON.parse(localStorage.getItem(KEY) || '[]') as QuickTarget[]
    return list
  } catch {
    return []
  }
}

export function addHistory(t: QuickTarget) {
  const list = listHistory().filter((x) => x.raw !== t.raw)
  list.unshift(t)
  localStorage.setItem(KEY, JSON.stringify(list.slice(0, 50)))
}

export function removeHistory(raw: string) {
  localStorage.setItem(
    KEY,
    JSON.stringify(listHistory().filter((x) => x.raw !== raw))
  )
}

export function clearHistory() {
  localStorage.removeItem(KEY)
}
