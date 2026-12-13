/**
 * 终端输入提示(SSH 会话): 命令名/历史/子命令/选项补全 + 远端路径补全 + 行尾内联建议。
 *
 * 设计要点:
 * - 只跟踪用户键入(onData), 不解析回显; 一旦出现方向键/全屏程序/交互式补全等
 *   无法跟踪光标的情况就置为「不可信」并关闭候选, 避免补错位置。
 * - 路径补全走 SFTP 列目录(带 20s 缓存), 只支持绝对路径与 ~ 开头。
 * - 接受候选用原始写入把当前 token 的字符删掉再补全; 历史整行候选替换整行。
 * - 内联建议只在命令位置、行尾且候选层未打开时给出命令名后缀, → 接受。
 */
import {reactive, ref} from 'vue'
import {SftpHomeDir, SftpListDir} from '@/bridge'
import {BUILTIN_COMMANDS, type CommandTip} from '@/data/linuxCommands'
import {joinRemotePath} from '@/utils/remotePath'
import {loadCommandHistory, recordCommandHistory} from '@/utils/cmdHistory'
import {
  COMMAND_WRAPPERS, commandName, isCommandPosition, lastToken, matchArgTips, matchCommandTips,
  matchDirEntries, matchHistoryTips, parsePathToken, pathSuffix,
  type CompletionItem
} from '@/utils/terminalCompletions'
import type {model} from '../../wailsjs/go/models'

/** 输入停顿多久后触发补全(毫秒)。 */
const DEBOUNCE_MS = 180
/** 目录/家目录缓存有效期(毫秒)。 */
const CACHE_TTL_MS = 20000
/** 候选数量上限。 */
const MAX_ITEMS = 8
/** 历史候选占用的最大条数(其余名额留给命令库)。 */
const MAX_HISTORY_ITEMS = 3
/** 目录缓存条目上限, 超出直接清空(简单可靠, 数据可重取)。 */
const MAX_CACHE_ENTRIES = 100

export interface TerminalCompletionOptions {
  /** 当前 SSH 连接 id。 */
  connId: () => string
  /** 是否允许弹候选(前台标签/已连接/无弹窗等统一守卫)。 */
  canShow: () => boolean
  /** 原始写入(绕过宏录制)。 */
  emitRaw: (data: string) => void
  /** 自定义命令(来自全局设置), 与内置库合并。 */
  customCommands: () => CommandTip[]
  /** 候选层锚点(视口坐标): 终端光标位置。 */
  anchor: () => { x: number; y: number }
  /** 是否启用行尾内联建议(设置项)。 */
  inlineEnabled?: () => boolean
}

export function useTerminalCompletions(opts: TerminalCompletionOptions) {
  const open = ref(false)
  const items = ref<CompletionItem[]>([])
  const active = ref(0)
  const anchor = reactive({x: 0, y: 0})
  /** 当前输入行(仅用户键入部分)与待替换 token。 */
  const line = ref('')
  const token = ref('')
  /** 命令历史(最近执行在前)。 */
  const history = ref<string[]>(loadCommandHistory())
  /** 行尾内联建议后缀(空串表示不显示)。 */
  const ghost = ref('')

  let trusted = true
  let timer: ReturnType<typeof setTimeout> | null = null
  /** 请求序号: 异步返回时丢弃过期结果。 */
  let seq = 0

  const dirCache = new Map<string, { at: number; entries: model.FileEntry[] }>()
  let homeCache = {at: 0, conn: '', dir: ''}

  function clearTimer() {
    if (timer) {
      clearTimeout(timer)
      timer = null
    }
  }

  function close() {
    clearTimer()
    seq++
    open.value = false
    items.value = []
    active.value = 0
    token.value = ''
    ghost.value = ''
  }

  function resetLine() {
    line.value = ''
    trusted = true
  }

  function schedule() {
    clearTimer()
    timer = setTimeout(() => {
      timer = null
      void run()
    }, DEBOUNCE_MS)
  }

  /** 重新计算行尾内联建议(候选层打开/输入不可信/终端不可用时清空)。 */
  function refreshGhost() {
    ghost.value = ''
    if (!trusted || open.value) return
    if (!opts.inlineEnabled?.()) return
    // 后台标签/失焦/弹窗/断开时 canShow 为 false, 保证幽灵文本不会残留
    if (!opts.canShow()) return
    const {token: tok, before} = lastToken(line.value)
    if (!tok || tok.startsWith('-')) return
    if (!isCommandPosition(before)) return
    const lower = tok.toLowerCase()
    let best = ''
    for (const t of [...BUILTIN_COMMANDS, ...opts.customCommands()]) {
      const name = (t.name || '').trim()
      if (!name || name.length <= tok.length) continue
      if (!name.toLowerCase().startsWith(lower)) continue
      if (!best || name.length < best.length) best = name
    }
    if (best) ghost.value = best.slice(tok.length)
  }

  /** 记录真实键入: 维护输入行; 无法跟踪时置不可信。 */
  function noteInput(d: string) {
    if (!d) return
    if (d === '\r' || d === '\n') {
      // shell 习惯: 空格开头的命令不记历史(常见于带密码的临时命令)
      if (trusted && line.value.trim()) history.value = recordCommandHistory(line.value)
      resetLine()
      close()
      return
    }
    // Ctrl+C / Ctrl+U / Ctrl+W: shell 行编辑被清空或截断, 直接重置
    if (d === '\x03' || d === '\x15' || d === '\x17') {
      resetLine()
      close()
      return
    }
    // 已不可信(方向键/全屏程序/Tab 后): 不再跟踪, 等 Enter/Ctrl+C 重置
    if (!trusted) return
    if (d === '\x7f' || d === '\b') {
      line.value = line.value.slice(0, -1)
      schedule()
      refreshGhost()
      return
    }
    // 方向键/功能键等 ESC 序列: 光标位置无法跟踪, 不再补全
    if (d.includes('\x1b')) {
      trusted = false
      close()
      return
    }
    // 其它控制字符(Tab 交给 shell 补全、Ctrl+X 等): 行内容已不可预测
    // eslint-disable-next-line no-control-regex
    if (/[\x00-\x1f\x7f]/.test(d)) {
      trusted = false
      close()
      return
    }
    line.value += d
    schedule()
    refreshGhost()
  }

  async function getHome(cid: string): Promise<string> {
    if (homeCache.conn === cid && homeCache.dir && Date.now() - homeCache.at < CACHE_TTL_MS) {
      return homeCache.dir
    }
    const dir = await SftpHomeDir(cid).catch(() => '')
    if (dir) homeCache = {at: Date.now(), conn: cid, dir}
    return dir
  }

  async function listDir(cid: string, dir: string, my: number): Promise<model.FileEntry[]> {
    const key = `${cid}\u0000${dir}`
    const hit = dirCache.get(key)
    if (hit && Date.now() - hit.at < CACHE_TTL_MS) return hit.entries
    const entries = await SftpListDir(cid, dir).catch(() => [] as model.FileEntry[])
    if (my !== seq) return []
    if (dirCache.size > MAX_CACHE_ENTRIES) dirCache.clear()
    dirCache.set(key, {at: Date.now(), entries})
    return entries
  }

  function show(list: CompletionItem[], tok: string) {
    if (!list.length) {
      close()
      return
    }
    items.value = list
    token.value = tok
    active.value = 0
    ghost.value = ''
    const p = opts.anchor()
    anchor.x = p.x
    anchor.y = p.y
    open.value = true
  }

  async function runPath(tok: string) {
    const cid = opts.connId()
    if (!cid) return close()
    const my = ++seq
    const home = await getHome(cid)
    if (my !== seq) return
    if (!home) return close()
    const q = parsePathToken(tok, home)
    if (!q) return close()
    const entries = await listDir(cid, q.dir, my)
    if (my !== seq) return
    show(matchDirEntries(entries, q.prefix, q.base, MAX_ITEMS), tok)
  }

  /** manual=true 由 Ctrl+Space 触发: 允许空 token, 直接列出历史/命令或子命令。 */
  async function run(manual = false) {
    if (!trusted || !opts.canShow()) {
      close()
      return
    }
    const {token: tok, before} = lastToken(line.value)
    // 路径: 绝对路径或 ~ 开头(输入 / 或 ~/ 即弹候选); 支持 --opt=/path 写法
    const ps = pathSuffix(tok)
    if (ps) {
      await runPath(ps)
      return
    }
    // 命令位置: 历史整行候选在前, 命令库按模糊匹配补足
    if (isCommandPosition(before)) {
      if (!manual && tok.length < 2) {
        close()
        return
      }
      const tips = [...BUILTIN_COMMANDS, ...opts.customCommands()]
      const hist = matchHistoryTips(tok, history.value, MAX_HISTORY_ITEMS)
      const cmds = matchCommandTips(tok, tips, MAX_ITEMS - hist.length)
      show([...hist, ...cmds].slice(0, MAX_ITEMS), tok)
      return
    }
    // 子命令/选项: 首词是已知命令时提示(第三词起只提示 - 开头的选项)
    const words = before.trim().split(/\s+/).filter(Boolean)
    const cmd = commandName(words)
    if (!cmd) {
      close()
      return
    }
    const allowSub = words.filter((w) => !COMMAND_WRAPPERS.has(w)).length <= 1
    if (!manual && tok.length < 1) {
      close()
      return
    }
    show(matchArgTips(cmd, tok, allowSub, MAX_ITEMS), tok)
  }

  /** Ctrl+Space 手动触发(空 token 也能列出候选)。 */
  function runManual() {
    if (!trusted || !opts.canShow()) return
    void run(true)
  }

  /** 键盘导航(仅在候选层打开时由 onTermKey 调用)。 */
  function handleKey(ev: KeyboardEvent): boolean {
    if (!open.value || !items.value.length) return false
    switch (ev.key) {
      case 'ArrowDown':
      case 'ArrowUp': {
        ev.preventDefault()
        const n = items.value.length
        active.value = (active.value + (ev.key === 'ArrowDown' ? 1 : -1) + n) % n
        return true
      }
      case 'Tab':
      case 'ArrowRight':
        ev.preventDefault()
        accept()
        return true
      case 'Escape':
        ev.preventDefault()
        close()
        return true
      default:
        return false
    }
  }

  function setActive(i: number) {
    if (i >= 0 && i < items.value.length) active.value = i
  }

  /** 接受候选: 删掉当前 token(或整行)再写入补全文本; 目录则继续列出下一级。 */
  function accept(index = active.value) {
    const it = items.value[index]
    if (!it) return
    const cur = token.value
    if (it.replaceAll) {
      // 历史命令: 清空整行后插入完整命令行
      const backspaces = '\x7f'.repeat([...line.value].length)
      opts.emitRaw(backspaces + it.insert)
      line.value = it.insert
    } else {
      // 用退格逐字符删除(shell 行编辑按字符处理, 宽字符算 1 个)
      const backspaces = '\x7f'.repeat([...cur].length)
      opts.emitRaw(backspaces + it.insert)
      const idx = line.value.length - cur.length
      line.value = (idx >= 0 ? line.value.slice(0, idx) : '') + it.insert
      token.value = it.insert
    }
    if (it.isDir) {
      active.value = 0
      items.value = []
      open.value = false
      schedule()
    } else {
      close()
    }
    refreshGhost()
  }

  /** 接受内联建议(→): 写入后缀并收起候选层; 无建议时返回 false 交给 shell。 */
  function acceptGhost(): boolean {
    const suffix = ghost.value
    if (!suffix) return false
    ghost.value = ''
    opts.emitRaw(suffix)
    line.value += suffix
    close()
    return true
  }

  function dispose() {
    clearTimer()
    seq++
    dirCache.clear()
    open.value = false
    ghost.value = ''
  }

  return {
    open,
    items,
    active,
    anchor,
    ghost,
    noteInput,
    handleKey,
    setActive,
    accept,
    acceptGhost,
    runManual,
    refreshGhost,
    close,
    dispose
  }
}
