/**
 * 终端输入提示(SSH 会话): 命令名补全 + 远端路径补全。
 *
 * 设计要点:
 * - 只跟踪用户键入(onData), 不解析回显; 一旦出现方向键/全屏程序/交互式补全等
 *   无法跟踪光标的情况就置为「不可信」并关闭候选, 避免补错位置。
 * - 路径补全走 SFTP 列目录(带 20s 缓存), 只支持绝对路径与 ~ 开头。
 * - 接受候选用原始写入把当前 token 的字符删掉再补全, 不经过宏录制。
 */
import {reactive, ref} from 'vue'
import {SftpHomeDir, SftpListDir} from '@/bridge'
import {BUILTIN_COMMANDS, type CommandTip} from '@/data/linuxCommands'
import {joinRemotePath} from '@/utils/remotePath'
import {
  isCommandPosition, lastToken, matchCommandTips, matchDirEntries, parsePathToken, pathSuffix,
  type CompletionItem
} from '@/utils/terminalCompletions'
import type {model} from '../../wailsjs/go/models'

/** 输入停顿多久后触发补全(毫秒)。 */
const DEBOUNCE_MS = 180
/** 目录/家目录缓存有效期(毫秒)。 */
const CACHE_TTL_MS = 20000
/** 候选数量上限。 */
const MAX_ITEMS = 8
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
}

export function useTerminalCompletions(opts: TerminalCompletionOptions) {
  const open = ref(false)
  const items = ref<CompletionItem[]>([])
  const active = ref(0)
  const anchor = reactive({x: 0, y: 0})
  /** 当前输入行(仅用户键入部分)与待替换 token。 */
  const line = ref('')
  const token = ref('')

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

  /** 记录真实键入: 维护输入行; 无法跟踪时置不可信。 */
  function noteInput(d: string) {
    if (!d) return
    if (d === '\r' || d === '\n') {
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

  async function run() {
    if (!trusted || !opts.canShow()) {
      close()
      return
    }
    const {token: tok, before} = lastToken(line.value)
    if (!tok) {
      close()
      return
    }
    // 路径: 绝对路径或 ~ 开头(输入 / 或 ~/ 即弹候选); 支持 --opt=/path 写法
    const ps = pathSuffix(tok)
    if (ps) {
      await runPath(ps)
      return
    }
    // 命令: 首词(或 sudo 等之后的首词)至少 2 个字符才弹, 避免每个字母都弹
    if (tok.length >= 2 && isCommandPosition(before)) {
      const tips = [...BUILTIN_COMMANDS, ...opts.customCommands()]
      show(matchCommandTips(tok, tips, MAX_ITEMS), tok)
      return
    }
    close()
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

  /** 接受候选: 删掉当前 token 再写入补全文本; 目录则继续列出下一级。 */
  function accept(index = active.value) {
    const it = items.value[index]
    if (!it) return
    const cur = token.value
    // 用退格逐字符删除(shell 行编辑按字符处理, 宽字符算 1 个)
    const backspaces = '\x7f'.repeat([...cur].length)
    opts.emitRaw(backspaces + it.insert)
    const idx = line.value.length - cur.length
    line.value = (idx >= 0 ? line.value.slice(0, idx) : '') + it.insert
    token.value = it.insert
    if (it.isDir) {
      active.value = 0
      items.value = []
      open.value = false
      schedule()
    } else {
      close()
    }
  }

  function dispose() {
    clearTimer()
    seq++
    dirCache.clear()
    open.value = false
  }

  return {
    open,
    items,
    active,
    anchor,
    noteInput,
    handleKey,
    setActive,
    accept,
    close,
    dispose
  }
}
