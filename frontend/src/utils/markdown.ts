/**
 * Markdown 渲染管线。
 * 职责: markdown 源码 <-> 安全 HTML 的双向转换, 供笔记编辑器的
 * 源码 / 所见即所得(WYSIWYG) / 分屏预览三种模式共用。
 *
 * 组成:
 *   - marked(v18, 扩展 renderer): markdown -> HTML, 代码块注入 highlight.js 高亮;
 *   - highlight.js:               代码块语法着色;
 *   - DOMPurify:                  HTML 白名单清洗, 阻断 XSS;
 *   - Turndown:                   WYSIWYG 编辑后的 HTML -> markdown 源码(切回源码/保存时)。
 */
import {Marked} from 'marked'
import DOMPurify from 'dompurify'
import hljs from 'highlight.js/lib/common'
import TurndownService from 'turndown'
import {parseAiReply, prettyJsonText} from './replyFormat'

/* ---------- markdown -> HTML ---------- */

const md = new Marked({
  gfm: true,
  breaks: true
})

// 渲染代码块为 HTML: 识别语言用 highlight.js 着色, 未知名语言仅转义。
// language 为标记语言名(原样写入 class), jsonc 复用 json 语法高亮。
function renderCodeBlockHtml(text: string, lang?: string): string {
  const language = (lang || '').trim()
  const hlLang = language.toLowerCase() === 'jsonc' ? 'json' : language
  let html: string
  if (hlLang && hljs.getLanguage(hlLang)) {
    try {
      html = hljs.highlight(text, {language: hlLang, ignoreIllegals: true}).value
    } catch {
      html = escapeHtml(text)
    }
  } else {
    html = escapeHtml(text)
  }
  const cls = language ? ` class="language-${escapeAttr(language)}"` : ''
  return `<pre><code${cls}>${html}\n</code></pre>`
}

// 自定义代码块渲染: 识别语言用 highlight.js 着色, 未知名语言仅转义。
md.use({
  renderer: {
    code({text, lang}: {text: string; lang?: string}) {
      return renderCodeBlockHtml(text.replace(/\n$/, ''), lang)
    }
  }
})

function escapeHtml(s: string): string {
  return s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
}
function escapeAttr(s: string): string {
  return s.replace(/&/g, '&amp;').replace(/"/g, '&quot;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
}

/**
 * markdown 源码 -> 安全可展示 HTML。
 * 顺序: marked 渲染(含代码高亮) -> DOMPurify 清洗, 确保渲染结果无毒。
 */
export function mdToHtml(src: string): string {
  const raw = md.parse(src || '', {async: false}) as string
  return DOMPurify.sanitize(raw)
}

/* ---------- 对话消息渲染(带缓存) ---------- */

const mdRenderCache = new Map<string, string>()

/**
 * markdown 源码 -> 安全 HTML(带缓存)。
 * 供 AI 对话消息使用: 同一内容重复渲染直接命中缓存, 避免视图更新时重复解析与代码高亮。
 */
export function mdToHtmlCached(src: string): string {
  const key = src || ''
  const hit = mdRenderCache.get(key)
  if (hit !== undefined) return hit
  let html: string
  try {
    html = mdToHtml(key)
  } catch {
    // 极端解析失败时退化为转义纯文本, 保证内容可读且不注入 HTML。
    html = escapeHtml(key).replace(/\n/g, '<br>')
  }
  if (mdRenderCache.size >= 200) mdRenderCache.clear()
  mdRenderCache.set(key, html)
  return html
}

/* ---------- AI 回复渲染(JSON / Markdown 自动识别) ---------- */

// AI 对话专用 Marked 实例: 在通用规则之上, 对 ```json / ```jsonc 围栏内容
// 做缩进美化(模型常把压缩成一行的 JSON 放进代码块, 直接展示很难读)。
const aiMd = new Marked({
  gfm: true,
  breaks: true
})
aiMd.use({
  renderer: {
    code({text, lang}: {text: string; lang?: string}) {
      const language = (lang || '').trim().toLowerCase()
      let body = text.replace(/\n$/, '')
      if (language === 'json' || language === 'jsonc') {
        const pretty = prettyJsonText(body)
        if (pretty !== null) body = pretty
      }
      return renderCodeBlockHtml(body, lang)
    }
  }
})

const aiReplyCache = new Map<string, string>()

/**
 * AI 对话回复 -> 安全 HTML(带缓存), 自动识别 JSON 与 Markdown:
 * - 纯 JSON、```json 围栏、常见 {"content":"..."} 包装对象 -> 解包或格式化为 JSON 代码块展示;
 * - Markdown 按原样渲染, 其中 ```json 代码块自动缩进美化。
 * 供 SSH / SQL 助手的模型回复气泡使用; 链接点击仍由调用方拦截。
 */
export function aiReplyToHtmlCached(src: string): string {
  const key = src || ''
  const hit = aiReplyCache.get(key)
  if (hit !== undefined) return hit
  let html: string
  try {
    const parsed = parseAiReply(key)
    if (parsed.kind === 'json') {
      html = DOMPurify.sanitize(renderCodeBlockHtml(parsed.pretty, 'json'))
    } else {
      const raw = aiMd.parse(parsed.text || '', {async: false}) as string
      html = DOMPurify.sanitize(raw)
    }
  } catch {
    // 极端解析失败时退化为转义纯文本, 保证内容可读且不注入 HTML。
    html = escapeHtml(key).replace(/\n/g, '<br>')
  }
  if (aiReplyCache.size >= 200) aiReplyCache.clear()
  aiReplyCache.set(key, html)
  return html
}

/* ---------- HTML -> markdown ---------- */

const turndown = new TurndownService({
  headingStyle: 'atx',
  codeBlockStyle: 'fenced',
  fence: '```',
  emDelimiter: '*',
  bulletListMarker: '-',
  hr: '---'
})

// GFM 删除线(所见即所得工具栏常用)
turndown.addRule('strikethrough', {
  filter: (node) => {
    const n = node.nodeName.toLowerCase()
    return n === 'del' || n === 's' || n === 'strike'
  },
  replacement: (content) => '~~' + content + '~~'
})

// GFM 表格: markdown 表格透传为 markdown 语法表格(保留文字内容)。
// 高亮后的单元格 span 会被 textContent 拍平, 避免把着色类带进源码。
turndown.addRule('table', {
  filter: 'table',
  replacement(_content, node) {
    const table = node as HTMLTableElement
    const rows = Array.from(table.rows)
    if (!rows.length) return ''
    const cellText = (td: HTMLTableCellElement) =>
      (td.textContent || '').replace(/\|/g, '\\|').replace(/\n+/g, ' ').trim()
    const rowText = (tr: HTMLTableRowElement) =>
      '| ' + Array.from(tr.cells).map(cellText).join(' | ') + ' |'
    const head = rows[0]
    const sep = '| ' + Array.from(head.cells).map(() => '---').join(' | ') + ' |'
    const body = rows.slice(1).map(rowText).join('\n')
    return '\n\n' + rowText(head) + '\n' + sep + (body ? '\n' + body : '') + '\n'
  }
})

// WYSIWYG 高亮后的 pre>code 视为围栏代码块(language-* 提取语言)
turndown.addRule('highlightedCode', {
  filter: (node) => node.nodeName === 'CODE' && !!node.parentElement && node.parentElement.nodeName === 'PRE',
  replacement: (_content, node) => {
    const code = node as HTMLElement
    const lang = (code.className || '').match(/language-([\w-]+)/)?.[1] || ''
    const text = (code.textContent || '').replace(/\n$/, '')
    return '```' + lang + '\n' + text + '\n```\n\n'
  }
})

/**
 * WYSIWYG 编辑产生的 HTML -> markdown 源码。
 * 供切回源码/分屏模式、或保存前从 contenteditable 内容同步时调用。
 */
export function htmlToMd(html: string): string {
  return turndown.turndown(html || '')
}
