import type {IDecoration, IMarker, Terminal} from '@xterm/xterm'
import {model} from '../../wailsjs/go/models'

export type HighlightRule = model.TerminalHighlightRule

/** 内置高亮规则(与后端 DefaultTerminalHighlights 保持一致)。 */
export const DEFAULT_HIGHLIGHT_RULES: HighlightRule[] = [
  new model.TerminalHighlightRule({
    id: 'builtin-error',
    pattern: '(?i)(exception|error|fatal|panic|traceback|fail(ed|ure)?|denied|refused|timed?[ _-]?out|abort(ed)?|deadlock|leak(ed|ing)?|out of memory|no space|disk full|permission denied|disconnect(ed)?|异常|错误|失败|超时|拒绝|锁定|崩溃|无法|不能)',
    regex: true,
    color: '#F87171',
    enabled: true
  }),
  new model.TerminalHighlightRule({
    id: 'builtin-warn',
    pattern: '(?i)(warn(ing)?|deprecated|retry(ing)?|slow|degraded|警告|重试|降级|缓慢)',
    regex: true,
    color: '#FBBF24',
    enabled: true
  }),
  new model.TerminalHighlightRule({
    id: 'builtin-info',
    pattern: '(?i)(info|notice|debug|trace|verbose)',
    regex: true,
    color: '#38BDF8',
    enabled: true
  }),
  new model.TerminalHighlightRule({
    id: 'builtin-success',
    pattern: '(?i)(success(ful(ly)?)?|succeed(ed)?|\\bok\\b|done\\b|成功|完成|正常)',
    regex: true,
    color: '#34D399',
    enabled: true
  }),
  new model.TerminalHighlightRule({
    id: 'builtin-credential',
    pattern: '(?i)(username|user(name)?|passwd|password|passphrase|pwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|credential|auth\\b|用户名|用户|密码|口令|密钥|凭据|账号|权限|授权)',
    regex: true,
    color: '#FB923C',
    enabled: true
  }),
  new model.TerminalHighlightRule({
    id: 'builtin-url',
    pattern: '(?i)(jdbc:[a-z0-9]+://|mongodb://|redis://|mysql://|postgres(ql)?://|https?://|ftp://|ssh://)',
    regex: true,
    color: '#22D3EE',
    enabled: true
  }),
  new model.TerminalHighlightRule({
    id: 'builtin-ip',
    pattern: '\\b(?:\\d{1,3}\\.){3}\\d{1,3}(?::\\d{1,5})?\\b',
    regex: true,
    color: '#C084FC',
    enabled: true
  })
]

/** 设置页可选高亮色(xterm decoration 仅支持 #RRGGBB)。 */
export const HIGHLIGHT_COLORS = [
  '#F87171', '#FB923C', '#FBBF24', '#34D399', '#38BDF8', '#22D3EE', '#60A5FA', '#C084FC', '#F472B6', '#E5E7EB'
]

/** 深拷贝内置规则, 避免设置页编辑污染常量。 */
export function cloneDefaultRules(): HighlightRule[] {
  return DEFAULT_HIGHLIGHT_RULES.map((r) => new model.TerminalHighlightRule({...r}))
}

/**
 * 同步内置规则: 追加缺失的内置 ID, 并用最新内置内容刷新同名内置规则(保留用户的启用/禁用状态),
 * 自定义规则原样保留。用于老配置升级后拿到更新过的关键字, 不必「恢复内置」丢掉自定义规则。
 */
export function syncDefaultRules(existing: HighlightRule[]): HighlightRule[] {
  const list = [...(existing || [])]
  const indexById = new Map<string, number>()
  list.forEach((r, i) => indexById.set(r.id, i))
  for (const d of DEFAULT_HIGHLIGHT_RULES) {
    const i = indexById.get(d.id)
    if (i === undefined) {
      list.push(new model.TerminalHighlightRule({...d}))
      continue
    }
    list[i] = new model.TerminalHighlightRule({...d, enabled: list[i].enabled !== false})
  }
  return list
}

/* ---------------- 输出高亮实现 ---------------- */

/** 单次回扫行数上限(仅最近内容着色, 切换规则时也只回扫这些行)。 */
const MAX_SCAN_LINES = 200
/** 单行最多着色处数(跨规则共享): 配置行可能同时有账号/密码/URL/IP, 放宽到 8。 */
const MAX_HITS_PER_LINE = 8

interface CompiledRule {
  re: RegExp | null
  literal: string
  color: string
}

interface LineDecor {
  text: string
  marker: IMarker | null
  decos: IDecoration[]
}

export interface TerminalHighlighter {
  /** 规则/开关变化后调用: 清掉旧着色并按新规则回扫最近内容。 */
  refresh(): void
  dispose(): void
}

/** 规则集合签名: 变化时才重编译/回扫, 供 watch 比较。 */
export function highlightSignature(enabled: boolean, rules: HighlightRule[]): string {
  if (!enabled) return 'off'
  return rules
    .map((r) => `${r.id}:${r.enabled ? 1 : 0}:${r.regex ? 1 : 0}:${r.pattern}:${r.color}`)
    .join('|')
}

/**
 * 把 Go 风格正则转换为 JS 可用形式。
 * 内置规则沿用了 Go 的行内忽略大小写写法 `(?i)...`, 而 JS 的 RegExp 不支持行内标志
 * (会抛 Invalid group), 这里把开头的 (?i)/(?m)/(?s) 拆成等价的 flags。
 */
export function toJsRegex(pattern: string): { source: string; flags: string } {
  let source = (pattern || '').trim()
  const flags = new Set<string>(['g'])
  let m: RegExpExecArray | null
  while ((m = /^\(\?([ims]+)\)/.exec(source)) !== null) {
    for (const f of m[1]) flags.add(f)
    source = source.slice(m[0].length)
  }
  return {source, flags: [...flags].join('')}
}

/**
 * 校验正则规则: 返回错误说明(空串表示通过)。
 * 行内标志只允许出现在开头(转换后仍残留说明写法不合法)。
 */
export function validateRegexRule(pattern: string): string {
  const p = (pattern || '').trim()
  if (!p) return ''
  const {source, flags} = toJsRegex(p)
  if (/\(\?[ims-]+[:)]/.test(source)) return '行内标志(?i)/(?m)/(?s)只能写在表达式开头'
  try {
    new RegExp(source, flags)
    return ''
  } catch (e) {
    return (e as Error)?.message || String(e)
  }
}

function compileRules(rules: HighlightRule[]): CompiledRule[] {
  const out: CompiledRule[] = []
  for (const r of rules) {
    if (!r || r.enabled === false) continue
    const pattern = (r.pattern || '').trim()
    const color = (r.color || '').trim()
    // xterm decoration 前景色仅支持 #RRGGBB
    if (!pattern || !/^#[0-9a-fA-F]{6}$/.test(color)) continue
    if (r.regex) {
      try {
        const {source, flags} = toJsRegex(pattern)
        out.push({re: new RegExp(source, flags), literal: '', color})
      } catch {
        /* 非法正则跳过: 保存时已拦截, 这里兜底防止旧配置导致崩溃 */
      }
    } else {
      out.push({re: null, literal: pattern.toLowerCase(), color})
    }
  }
  return out
}

/** 单行匹配: 返回 [起始列, 宽度, 颜色], 同起始位置保留先命中的规则。 */
function findMatches(text: string, rules: CompiledRule[]): { x: number; width: number; color: string }[] {
  const hits: { x: number; width: number; color: string }[] = []
  const seenX = new Set<number>()
  for (const r of rules) {
    if (hits.length >= MAX_HITS_PER_LINE) break
    if (r.re) {
      r.re.lastIndex = 0
      let m: RegExpExecArray | null
      while (hits.length < MAX_HITS_PER_LINE && (m = r.re.exec(text)) !== null) {
        if (m[0].length === 0) {
          r.re.lastIndex++ // 零宽匹配防死循环
          continue
        }
        if (!seenX.has(m.index)) {
          hits.push({x: m.index, width: m[0].length, color: r.color})
          seenX.add(m.index)
        }
      }
    } else if (r.literal) {
      const lower = text.toLowerCase()
      let from = 0
      while (hits.length < MAX_HITS_PER_LINE) {
        const idx = lower.indexOf(r.literal, from)
        if (idx < 0) break
        if (!seenX.has(idx)) {
          hits.push({x: idx, width: r.literal.length, color: r.color})
          seenX.add(idx)
        }
        from = idx + r.literal.length
      }
    }
  }
  return hits
}

/**
 * 终端输出高亮(MobaXterm 式): 按规则给匹配文本着色。
 * 只处理 normal buffer(不打扰 vim/less 等全屏程序), 只回扫最近 MAX_SCAN_LINES 行。
 */
export function createTerminalHighlighter(term: Terminal, getRules: () => HighlightRule[]): TerminalHighlighter {
  let rules = compileRules(getRules())
  let ruleKey = highlightSignature(true, getRules())
  const cache = new Map<number, LineDecor>()
  let raf = 0
  let disposed = false
  /** 装饰 API 不可用(未开启 allowProposedApi 等)时置位, 之后不再尝试。 */
  let apiBroken = false

  function syncRules() {
    const next = highlightSignature(true, getRules())
    if (next !== ruleKey) {
      ruleKey = next
      rules = compileRules(getRules())
      clearAll()
    }
  }

  /** 释放一行的着色与 marker(marker 会随滚动裁剪自动失效, 这里做主动回收)。 */
  function dropDecos(entry: LineDecor) {
    for (const d of entry.decos) {
      if (!d.isDisposed) d.dispose()
    }
    entry.decos.length = 0
    if (entry.marker && !entry.marker.isDisposed) entry.marker.dispose()
    entry.marker = null
  }

  function clearAll() {
    for (const entry of cache.values()) dropDecos(entry)
    cache.clear()
  }

  function scan() {
    raf = 0
    if (disposed || apiBroken || !term.element) return
    syncRules()
    const buf = term.buffer.active
    // 全屏程序(alternate buffer)不参与着色; 回到 normal 后由后续写入重新触发
    if (buf.type !== 'normal' || !rules.length) return

    const end = buf.baseY + buf.cursorY
    // 回滚裁剪/清屏会让同一绝对行号的内容整体变化: 首行文本不符即重建缓存
    const firstKey = cache.keys().next()
    if (!firstKey.done) {
      const line = buf.getLine(firstKey.value)
      const text = line ? line.translateToString(true) : ''
      if (text !== cache.get(firstKey.value)?.text) clearAll()
    }

    const start = Math.max(0, end - MAX_SCAN_LINES + 1)
    // 滚出扫描窗口的行: 释放 marker/decoration, 避免长会话累积
    for (const key of cache.keys()) {
      if (key < start) {
        dropDecos(cache.get(key)!)
        cache.delete(key)
      }
    }

    for (let i = start; i <= end; i++) {
      const line = buf.getLine(i)
      const text = line ? line.translateToString(true) : ''
      const cached = cache.get(i)
      if (cached) {
        // 内容未变(或只是光标移动)则跳过; 内容被原地改写(进度条 \r)则重新着色
        if (cached.text === text) continue
        dropDecos(cached)
        cache.delete(i)
      }
      if (!text) continue
      const hits = findMatches(text, rules)
      if (!hits.length) {
        cache.set(i, {text, marker: null, decos: []})
        continue
      }
      // marker 以光标行为基准(写入后光标通常位于最后一行)
      let marker: IMarker | null = null
      const decos: IDecoration[] = []
      try {
        marker = term.registerMarker(i - end)
        if (!marker) continue
        for (const h of hits) {
          const x = Math.min(h.x, Math.max(0, term.cols - 1))
          const d = term.registerDecoration({
            marker,
            x,
            width: Math.max(1, Math.min(h.width, term.cols - x)),
            foregroundColor: h.color,
            layer: 'top'
          })
          if (d) decos.push(d)
        }
      } catch (e) {
        // 装饰 API 不可用(xterm 6 需 allowProposedApi): 停用高亮并提示一次, 避免每次写入都抛错
        if (!apiBroken) {
          apiBroken = true
          console.warn('[terminalHighlight] 终端装饰 API 不可用, 已停用输出高亮:', e)
        }
        marker?.dispose()
        for (const d of decos) {
          if (!d.isDisposed) d.dispose()
        }
        clearAll()
        return
      }
      if (!decos.length) {
        marker.dispose()
        continue
      }
      cache.set(i, {text, marker, decos})
    }
  }

  function schedule() {
    if (disposed || raf) return
    // 合并同一帧内的多次写入, 避免日志滚动时反复全量扫描
    raf = requestAnimationFrame(scan)
  }

  const writeSub = term.onWriteParsed(schedule)

  return {
    refresh() {
      if (disposed) return
      ruleKey = highlightSignature(true, getRules())
      rules = compileRules(getRules())
      clearAll()
      schedule()
    },
    dispose() {
      disposed = true
      writeSub.dispose()
      if (raf) cancelAnimationFrame(raf)
      raf = 0
      clearAll()
    }
  }
}
