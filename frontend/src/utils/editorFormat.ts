// 内置编辑器格式化工具(无额外依赖): JSON 精确格式化 + 大括号/标签缩进格式化。
import type {LangId} from './editorLang'

export interface FormatResult {
  ok: boolean
  text: string
  error?: string
}

/** 保留原文件换行风格: 统一用 \n 格式化后再转换。 */
function applyEol(text: string, eol: '\n' | '\r\n'): string {
  return eol === '\r\n' ? text.replace(/\n/g, '\r\n') : text
}

/** JSON 格式化: 解析失败不修改原文, 返回明确错误。 */
export function formatJson(src: string): FormatResult {
  const eol = src.includes('\r\n') ? '\r\n' : '\n'
  const raw = src.replace(/^\uFEFF/, '').replace(/\r\n/g, '\n')
  if (!raw.trim()) return {ok: true, text: src}
  try {
    const out = JSON.stringify(JSON.parse(raw), null, 2)
    return {ok: true, text: applyEol(out, eol)}
  } catch (e) {
    return {ok: false, text: src, error: 'JSON 语法错误: ' + (e instanceof Error ? e.message : String(e))}
  }
}

/** 通用的括号缩进格式化: 保留字符串、注释内容, 按 { } [ ] 调整缩进。 */
export function formatBraces(src: string): FormatResult {
  const eol = src.includes('\r\n') ? '\r\n' : '\n'
  const input = src.replace(/\r\n/g, '\n')
  const lines = input.split('\n')
  const out: string[] = []
  let indent = 0
  const indentUnit = '  '
  for (const rawLine of lines) {
    const line = rawLine.replace(/\s+$/, '')
    const trimmed = line.trim()
    if (!trimmed) {
      if (out.length && out[out.length - 1] !== '') out.push('')
      continue
    }
    // 关闭括号开头的行先减少缩进
    const leadingClose = (trimmed.match(/^[}\])]+/) || [''])[0].length
    let depth = Math.max(0, indent - leadingClose)
    out.push(indentUnit.repeat(depth) + trimmed)
    // 扫描该行括号变化, 忽略字符串与单行注释
    let quote = ''
    let esc = false
    for (let i = 0; i < trimmed.length; i++) {
      const ch = trimmed[i]
      if (quote) {
        if (esc) esc = false
        else if (ch === '\\') esc = true
        else if (ch === quote) quote = ''
        continue
      }
      if (ch === '"' || ch === "'" || ch === '`') {
        quote = ch
        continue
      }
      if (ch === '/' && trimmed[i + 1] === '/') break
      if (ch === '#' && (i === 0 || /\s/.test(trimmed[i - 1]))) break
      if (ch === '{' || ch === '[' || ch === '(') depth++
      else if (ch === '}' || ch === ']' || ch === ')') depth = Math.max(0, depth - 1)
    }
    indent = depth
  }
  return {ok: true, text: applyEol(out.join('\n'), eol)}
}

/** HTML/XML 标签缩进格式化: 简单按开闭标签换行缩进。 */
export function formatMarkup(src: string): FormatResult {
  const eol = src.includes('\r\n') ? '\r\n' : '\n'
  const compact = src.replace(/\r\n/g, '\n').replace(/>\s+</g, '>\n<')
  const voidTags = new Set(['area', 'base', 'br', 'col', 'embed', 'hr', 'img', 'input', 'link', 'meta', 'param', 'source', 'track', 'wbr', '!doctype'])
  const out: string[] = []
  let depth = 0
  for (const raw of compact.split('\n')) {
    const line = raw.trim()
    if (!line) continue
    const closeOnly = /^<\/[^>]+>/.test(line)
    const selfClose = /\/>$/.test(line) || /^<[^>]+>$/.test(line) && (() => {
      const m = line.match(/^<([a-zA-Z!][\w:-]*)/)
      return !!m && voidTags.has(m[1].toLowerCase())
    })()
    if (closeOnly) depth = Math.max(0, depth - 1)
    out.push('  '.repeat(depth) + line)
    if (!closeOnly && !selfClose && /^<[^/!][^>]*>$/.test(line)) depth++
  }
  return {ok: true, text: applyEol(out.join('\n'), eol)}
}

/** 按语言选择格式化策略; 纯文本不支持格式化。 */
export function formatContent(src: string, lang: LangId): FormatResult {
  if (lang === 'json') return formatJson(src)
  if (lang === 'html') return formatMarkup(src)
  if (lang === 'css' || lang === 'javascript' || lang === 'typescript' || lang === 'python' ||
    lang === 'yaml' || lang === 'ini' || lang === 'nginx' || lang === 'shell') {
    return formatBraces(src)
  }
  if (lang === 'markdown' || lang === 'text') {
    return {ok: false, text: src, error: '当前语言不支持格式化'}
  }
  return {ok: true, text: formatBraces(src).text}
}
