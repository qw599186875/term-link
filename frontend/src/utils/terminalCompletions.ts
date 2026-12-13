import type {model} from '../../wailsjs/go/models'
import {joinRemotePath} from '@/utils/remotePath'
import type {CommandTip} from '@/data/linuxCommands'

/** 候选层条目: 命令提示或路径提示。 */
export interface CompletionItem {
  kind: 'command' | 'path'
  /** 列表展示文本(目录带 /)。 */
  label: string
  /** 接受后替换当前 token 的文本。 */
  insert: string
  desc?: string
  /** 命令语法提示(仅命令候选)。 */
  usage?: string
  isDir?: boolean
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

/** 命令前缀匹配: 内置在前、自定义在后, 同名去重后按名称排序。 */
export function matchCommandTips(prefix: string, tips: CommandTip[], limit = 8): CompletionItem[] {
  const seen = new Set<string>()
  const out: CommandTip[] = []
  for (const t of tips) {
    const name = (t?.name || '').trim()
    if (!name || seen.has(name) || !name.startsWith(prefix)) continue
    seen.add(name)
    out.push({name, usage: (t.usage || '').trim() || name, desc: (t.desc || '').trim()})
  }
  out.sort((a, b) => a.name.localeCompare(b.name))
  return out.slice(0, limit).map((t) => ({
    kind: 'command' as const,
    label: t.name,
    insert: t.name,
    desc: t.desc,
    usage: t.usage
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
