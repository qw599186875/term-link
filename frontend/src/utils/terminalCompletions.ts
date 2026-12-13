import type {model} from '../../wailsjs/go/models'
import {joinRemotePath} from '@/utils/remotePath'
import type {CommandTip} from '@/data/linuxCommands'
import {COMMAND_ARGS, type ArgTip} from '@/data/commandArgs'

/** 候选层条目: 命令提示、子命令/选项提示或路径提示。 */
export interface CompletionItem {
  kind: 'command' | 'arg' | 'path'
  /** 列表展示文本(目录带 /)。 */
  label: string
  /** 接受后替换当前 token 的文本。 */
  insert: string
  desc?: string
  /** 命令语法提示(仅命令候选)。 */
  usage?: string
  isDir?: boolean
  /** 历史命令: 接受时替换整行而不是当前 token。 */
  replaceAll?: boolean
}

/** 这些命令后面的第一个词仍视为「命令名」, 让 sudo/nohup 之后也能补全。 */
export const COMMAND_WRAPPERS = new Set([
  'sudo', 'doas', 'command', 'nohup', 'time', 'exec', 'env', 'watch', 'xargs'
])

/** 取输入行最后一个 token(空格分隔)与其前缀内容。 */
export function lastToken(line: string): { token: string; before: string } {
  const m = /(\S*)$/.exec(line || '')
  const token = m ? m[1] : ''
  return {token, before: (line || '').slice(0, (line || '').length - token.length)}
}

/** 是否处于命令位置: 行首, 或前面只有 sudo 等包装命令。 */
export function isCommandPosition(before: string): boolean {
  const words = (before || '').trim().split(/\s+/).filter(Boolean)
  if (!words.length) return true
  return words.every((w) => COMMAND_WRAPPERS.has(w))
}

/** 从已输入词中取真实命令名(跳过 sudo 等包装命令与选项)。 */
export function commandName(words: string[]): string {
  for (const w of words) {
    if (!w || w.startsWith('-') || COMMAND_WRAPPERS.has(w)) continue
    return w
  }
  return ''
}

/**
 * 模糊匹配评级: 0 前缀 / 1 词首 / 2 子序列 / 3 不匹配。
 * 忽略大小写; 词首指匹配首字符位于 `-_.` 或空白之后。
 * 词首判断优先从每个词首位置尝试, 避免被字符串中更早的同名字符带偏。
 */
export function fuzzyRank(name: string, query: string): number {
  const n = (name || '').toLowerCase()
  const q = (query || '').toLowerCase()
  if (!q) return 0
  if (n.startsWith(q)) return 0
  // 词首优先: 首字符落在词边界且后续能顺序匹配完
  for (let i = 0; i < n.length; i++) {
    if (n[i] !== q[0]) continue
    const boundary = i === 0 || /[\s\-_.]/.test(n[i - 1])
    if (boundary && subsequenceFrom(n, q, i)) return 1
  }
  return subsequenceFrom(n, q, 0) ? 2 : 3
}

/** 从 start 开始按顺序匹配 query 的全部字符。 */
function subsequenceFrom(name: string, query: string, start: number): boolean {
  let qi = 0
  for (let i = start; i < name.length && qi < query.length; i++) {
    if (name[i] === query[qi]) qi++
  }
  return qi === query.length
}

/**
 * 从 token 中截出真正的路径部分: 兼容 --file=/path、2>~/dir 等写法,
 * 只替换路径本身, 前缀(如 --file=)保持不变。
 */
export function pathSuffix(token: string): string | null {
  if (token.startsWith('/') || token === '~' || token.startsWith('~/')) return token
  const m = /[=>:]([/~].*)$/.exec(token)
  // http://x 这类 URL 不是远端路径, 不做目录补全
  if (m && !m[1].startsWith('//')) return m[1]
  return null
}

/**
 * 解析路径 token: 返回待列目录、名称前缀与替换基准。
 * 仅支持绝对路径与 ~ 开头 —— SFTP 的 "." 是登录目录而非 shell 当前目录, 相对路径会补错。
 */
export function parsePathToken(
  token: string, home: string
): { dir: string; prefix: string; base: string } | null {
  if (token.startsWith('/')) {
    const i = token.lastIndexOf('/')
    return {
      dir: token.slice(0, i) || '/',
      prefix: token.slice(i + 1),
      base: token.slice(0, i + 1)
    }
  }
  if (token === '~' || token.startsWith('~/')) {
    const rest = token.slice(1) // '' 或 '/a/b'
    const i = rest.lastIndexOf('/')
    const prefix = rest.slice(i + 1)
    const sub = rest.slice(0, i + 1) // '/' 或 '/a/'
    return {
      dir: joinRemotePath(home, sub || '/'),
      prefix,
      base: token === '~' ? '~/' : `~${sub}`
    }
  }
  return null
}

/** 命令匹配: 前缀优先, 其次词首/子序列模糊匹配; 内置与自定义合并后按名称去重。 */
export function matchCommandTips(prefix: string, tips: CommandTip[], limit = 8): CompletionItem[] {
  const seen = new Set<string>()
  const scored: { tip: CommandTip; rank: number; gap: number }[] = []
  for (const t of tips) {
    const name = (t?.name || '').trim()
    if (!name || seen.has(name)) continue
    const rank = fuzzyRank(name, prefix)
    if (rank > 2) continue
    seen.add(name)
    scored.push({
      tip: {name, usage: (t.usage || '').trim() || name, desc: (t.desc || '').trim()},
      rank,
      gap: Math.abs(name.length - prefix.length)
    })
  }
  scored.sort((a, b) => a.rank - b.rank || a.gap - b.gap || a.tip.name.localeCompare(b.tip.name))
  return scored.slice(0, limit).map(({tip}) => ({
    kind: 'command' as const,
    label: tip.name,
    insert: tip.name,
    desc: tip.desc,
    usage: tip.usage
  }))
}

/**
 * 历史命令候选: 整行前缀匹配优先, 其次首词模糊匹配; 接受时替换整行。
 * 保持最近执行的顺序, 避免历史把命令候选挤出列表。
 */
export function matchHistoryTips(prefix: string, history: string[], limit = 3): CompletionItem[] {
  const q = (prefix || '').toLowerCase()
  const exact: string[] = []
  const fuzzy: string[] = []
  for (const line of history) {
    if (exact.length + fuzzy.length >= limit * 4) break
    const lower = line.toLowerCase()
    if (!q || lower.startsWith(q)) {
      exact.push(line)
      continue
    }
    // 输入不含空格时才用首词模糊匹配, 避免多词输入引入噪音
    if (!q.includes(' ') && fuzzyRank(line.trim().split(/\s+/)[0] || '', q) <= 2) fuzzy.push(line)
  }
  return [...exact, ...fuzzy].slice(0, limit).map((line) => ({
    kind: 'command' as const,
    label: line,
    insert: line,
    desc: '历史命令',
    usage: line,
    replaceAll: true
  }))
}

/**
 * 子命令/选项候选: token 以 - 开头时给选项(任意位置), 否则仅在命令后第一个词给子命令。
 * allowSubcommands 由调用方按已输入词数判断。
 */
export function matchArgTips(
  command: string, token: string, allowSubcommands: boolean, limit = 8
): CompletionItem[] {
  const table: ArgTip[] | undefined = COMMAND_ARGS[command]
  if (!table) return []
  const wantOption = (token || '').startsWith('-')
  if (!wantOption && !allowSubcommands) return []
  const scored: { tip: ArgTip; rank: number; gap: number }[] = []
  for (const tip of table) {
    if (tip.name.startsWith('-') !== wantOption) continue
    const rank = fuzzyRank(tip.name, token)
    if (rank > 2) continue
    scored.push({tip, rank, gap: Math.abs(tip.name.length - token.length)})
  }
  scored.sort((a, b) => a.rank - b.rank || a.gap - b.gap || a.tip.name.localeCompare(b.tip.name))
  return scored.slice(0, limit).map(({tip}) => ({
    kind: 'arg' as const,
    label: tip.name,
    insert: tip.name,
    // usage 留空让候选层底部回退显示说明文字
    desc: tip.desc,
    usage: ''
  }))
}

/** 目录是否可进入: 真实目录或指向目录的软链接(断链除外)。 */
export function entryIsDir(e: model.FileEntry): boolean {
  return Boolean(e.isDir || (e.isSymlink && e.linkIsDir && !e.linkBroken))
}

/** 文件名中的 shell 特殊字符用反斜杠转义, 避免补全后命令被拆分。 */
function escapeName(name: string): string {
  return name.replace(/([ \t"'\\$`!*?()[\]{}&;|<>#~=])/g, '\\$1')
}

/** 路径候选: 名称前缀过滤, 目录优先, 目录补 '/' 便于继续下一级。 */
export function matchDirEntries(
  entries: model.FileEntry[], prefix: string, base: string, limit = 8
): CompletionItem[] {
  return entries
    .filter((e) => e?.name && e.name !== '.' && e.name !== '..' && e.name.startsWith(prefix))
    .sort((a, b) => {
      const da = entryIsDir(a) ? 0 : 1
      const db = entryIsDir(b) ? 0 : 1
      return da !== db ? da - db : a.name.localeCompare(b.name)
    })
    .slice(0, limit)
    .map((e) => {
      const isDir = entryIsDir(e)
      return {
        kind: 'path' as const,
        label: isDir ? `${e.name}/` : e.name,
        insert: `${base}${escapeName(e.name)}${isDir ? '/' : ''}`,
        desc: isDir ? '目录' : (e.permissions || '文件'),
        isDir
      }
    })
}
