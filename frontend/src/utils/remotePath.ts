/**
 * 远端 POSIX 路径工具(纯字符串处理, 不访问网络)。
 * SFTP 起始目录与终端路径补全共用, 避免两处各写一套拼接/规范化逻辑。
 */

/** 规范化远端路径: 折叠重复斜杠、解析 . 与 .., 去掉结尾斜杠(根目录除外)。 */
export function normalizeRemotePath(p: string): string {
  const raw = (p || '').trim()
  const abs = raw.startsWith('/')
  const out: string[] = []
  for (const seg of raw.split('/')) {
    if (!seg || seg === '.') continue
    if (seg === '..') {
      out.pop()
      continue
    }
    out.push(seg)
  }
  const body = out.join('/')
  return abs ? `/${body}` : body
}

/**
 * 以家目录为基准解析用户填写的路径: 支持 /abs、~、~/sub 与相对路径, 结果恒为绝对路径。
 * 家目录未知时传 '/' 作为基准。
 */
export function joinRemotePath(home: string, p: string): string {
  const raw = (p || '').trim()
  const base = normalizeRemotePath(home) || '/'
  if (!raw) return base
  if (raw === '~') return base
  if (raw.startsWith('~/')) return normalizeRemotePath(`${base}/${raw.slice(2)}`) || '/'
  if (raw.startsWith('/')) return normalizeRemotePath(raw) || '/'
  return normalizeRemotePath(`${base}/${raw}`) || '/'
}

/** 父目录(根目录返回 '/')。 */
export function remoteDirname(p: string): string {
  const n = normalizeRemotePath(p)
  const i = n.lastIndexOf('/')
  return i <= 0 ? '/' : n.slice(0, i)
}

/** 目录内条目的完整路径。 */
export function joinRemoteDir(dir: string, name: string): string {
  const d = normalizeRemotePath(dir) || '/'
  return d === '/' ? `/${name}` : `${d}/${name}`
}
