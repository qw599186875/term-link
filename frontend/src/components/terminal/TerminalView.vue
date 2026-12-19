<script lang="ts" setup>
import {computed, nextTick, onBeforeUnmount, onMounted, ref, watch} from 'vue'
import {Terminal} from '@xterm/xterm'
import {FitAddon} from '@xterm/addon-fit'
import {SearchAddon} from '@xterm/addon-search'
import {WebLinksAddon} from '@xterm/addon-web-links'
import {WebglAddon} from '@xterm/addon-webgl'
import '@xterm/xterm/css/xterm.css'
import {NButton, NInput, NModal, useMessage} from 'naive-ui'
import {
  Activity, ArrowDownToLine, ArrowLeftRight, CaseSensitive, ChevronDown, ChevronUp, ClipboardPaste, Copy, Eraser,
  Globe, KeyRound, LoaderCircle, PlugZap, RotateCw, Save, Search, TextSelect, X
} from 'lucide-vue-next'
import {useSessionStore} from '@/stores/session'
import {useTabStore} from '@/stores/tab'
import {useMacroStore} from '@/stores/macro'
import {useMonitorStore} from '@/stores/monitor'
import {useUiStore} from '@/stores/ui'
import type {TabPane} from '@/stores/tab'
import {getTarget} from '@/utils/transient'
import {stringToBase64} from '@/utils/binary'
import {formatLocalShort} from '@/utils/time'
import {hasOpenModal, isActiveTermPane, isTypingFocus, setActiveTermPane} from '@/utils/focusGuard'
import {findDecorations, resolveTerminalTheme, terminalThemeCssVars} from '@/theme/terminalThemes'
import {
  createTerminalHighlighter, highlightSignature
} from '@/utils/terminalHighlight'
import type {HighlightRule, TerminalHighlighter} from '@/utils/terminalHighlight'
import {dropSessionConn, setSessionConn} from '@/utils/sessionConn'
import {
  ClipboardGetText, ClipboardSetText,
  UpdateSession,
  LocalTermClose, LocalTermResize, LocalTermSpawn, LocalTermWrite,
  PickSaveFile, SaveTextFile,
  SshAuthRespond, SshConnect, SshDisconnect, SshElevate, SshOpenShell, SshResize, SshWrite,
  SerialClose, SerialConnect, SerialWrite,
  TelnetClose, TelnetConnect, TelnetWrite,
  onLocalTermData, onLocalTermStatus, onSerialData, onSshAuthRequest, onSshData, onSshShellReady,
  onSshStatus, onTelnetData
} from '@/bridge'
import {buildSSHRequest} from '@/utils/sshreq'
import {showOpError} from '@/utils/opError'
import {useLoginScripts} from '@/composables/useLoginScripts'
import {useTabClose} from '@/composables/useTabClose'
import {useHostKeyTrust} from '@/composables/useHostKeyTrust'
import type {AuthInfoPayload} from '@/types/events'
import SshSidePanel from '@/components/sidebar/SshSidePanel.vue'
import MiniMonitorBar from '@/components/monitor/MiniMonitorBar.vue'
import MonitorDetailDialog from '@/components/monitor/MonitorDetailDialog.vue'
import HostKeyTrustDialog from '@/components/common/HostKeyTrustDialog.vue'
import ModalFrame from '@/components/common/ModalFrame.vue'
import ContextMenu from '@/components/common/ContextMenu.vue'
import type {MenuItem} from '@/components/common/ContextMenu.vue'
import CompletionLayer from '@/components/terminal/CompletionLayer.vue'
import GhostSuggestion from '@/components/terminal/GhostSuggestion.vue'
import DeployKeyDialog from '@/components/terminal/DeployKeyDialog.vue'
import RzSzDialog from '@/components/terminal/RzSzDialog.vue'
import BrowserOpenDialog from '@/components/terminal/BrowserOpenDialog.vue'
import {useTerminalCompletions} from '@/composables/useTerminalCompletions'
import {useMultiExecStore} from '@/stores/multiExec'
import {useMultiPaste} from '@/composables/useMultiPaste'
import {bufferToText} from '@/utils/terminalBuffer'

const props = defineProps<{pane: TabPane; active: boolean; hideSidePanel?: boolean}>()

const sessionStore = useSessionStore()
const tabStore = useTabStore()
const macroRec = useMacroStore()
const monitorStore = useMonitorStore()
const ui = useUiStore()
const multi = useMultiExecStore()
const {pasteToGroup: pasteToMultiGroup} = useMultiPaste()
/** 监控采集间隔(秒), 取自全局设置, 仅用于按钮提示文案。 */
const monitorIntervalSecs = computed(() => Number(ui.settings?.monitorInterval) || 10)
const message = useMessage()
const {runLoginScripts} = useLoginScripts()
const {closeTab: closeTabWithConfirm} = useTabClose()

const host = ref<HTMLDivElement | null>(null)
const state = ref<'connecting' | 'connected' | 'disconnected' | 'error'>('connecting')
/** 停止原因与时间: 由 ssh-status 的断开/失败事件填充, 用于遮罩展示。 */
const stopReason = ref('')
const stoppedAt = ref('')
const authOpen = ref(false)
const authReq = ref<AuthInfoPayload | null>(null)
const authAnswers = ref<string[]>([])

/* 连接前补录登录密码: 会话未配置密码时仅用于本次连接, 不落盘。 */
const pwdPromptOpen = ref(false)
const pwdPromptValue = ref('')
/** 密码弹窗: 是否勾选"保存密码"(仅非全局密码场景可选)。 */
const pwdSaveWanted = ref(false)
/** 密码弹窗: 会话是否引用了全局密码凭据(全局密码不允许自动保存)。 */
const pwdGlobalHint = ref('')
/** 本次连接成功后是否要把输入密码写回会话(由 pwdSaveWanted 决定)。 */
let pendingSavePassword = ''
let pwdResolve: ((v: string | null) => void) | null = null

/** 取会话的全局密码提示: 配置了全局密码凭据时返回说明文案, 否则空串。 */
function globalPasswordHint(): string {
  const s = sessionStore.sessionById(groupId)
  if (s?.passwordCredentialId) return '当前会话使用全局密码凭据, 密码由凭据库统一管理, 不能自动保存到会话。'
  const globalId = useUiStore().settings?.sshPasswordCredentialId
  if (s && !s.password && !s.passwordCredentialId && globalId) {
    return '当前使用全局默认密码, 不能自动保存到会话。'
  }
  return ''
}

function askPassword(): Promise<string | null> {
  pwdPromptValue.value = ''
  pwdSaveWanted.value = false
  pwdGlobalHint.value = globalPasswordHint()
  pwdPromptOpen.value = true
  return new Promise((resolve) => {
    pwdResolve = resolve
  })
}
function submitPwdPrompt() {
  if (!pwdPromptValue.value) return
  pwdPromptOpen.value = false
  // 有全局密码提示时不允许保存(禁用勾选框, 此处再兜底一次)
  pendingSavePassword = pwdSaveWanted.value && !pwdGlobalHint.value ? pwdPromptValue.value : ''
  pwdResolve?.(pwdPromptValue.value)
  pwdResolve = null
}
function cancelPwdPrompt() {
  pwdPromptOpen.value = false
  pendingSavePassword = ''
  pwdResolve?.(null)
  pwdResolve = null
}

/** 连接成功后把临时输入的密码写回会话(用户勾选了"保存密码"时)。 */
async function persistPendingPassword() {
  if (!pendingSavePassword) return
  const pwd = pendingSavePassword
  pendingSavePassword = ''
  const s = sessionStore.sessionById(groupId)
  if (!s) return
  try {
    await UpdateSession({...s, password: pwd, authMethod: 'password'})
    await sessionStore.refreshSessions()
    message.success('密码已保存到会话')
  } catch (e) {
    showOpError('保存密码失败', e)
  }
}

/* 主机密钥指纹确认(首次连接 TOFU): 信任后自动重连本窗格。 */
const {
  visible: hostKeyOpen,
  busy: hostKeyBusy,
  state: hostKeyState,
  openFromPayload: promptHostKey,
  trust: trustHostKey
} = useHostKeyTrust()

let term: Terminal | null = null
let highlighter: TerminalHighlighter | null = null
let offCompScroll: { dispose(): void } | null = null
let fit: FitAddon
let disposed = false
let shellOpened = false
const offs: (() => void)[] = []

const connId = props.pane.id
const groupId = props.pane.sessionId || connId

/* ---- 终端右键菜单 / 查找条 ---- */
const menuRef = ref<InstanceType<typeof ContextMenu> | null>(null)
let searchAddon: SearchAddon | null = null
const findOpen = ref(false)
const findQuery = ref('')
const findCaseSensitive = ref(false)
/** 当前匹配序号(-1 表示超出高亮上限)与总数。 */
const findIndex = ref(0)
const findTotal = ref(0)
const findInputRef = ref<HTMLInputElement | null>(null)
/** 终端配色方案(全局设置, 独立于应用皮肤)。 */
const termTheme = computed(() => resolveTerminalTheme(ui.settings?.terminalTheme))

/** 把主题六色写为全局 CSS 变量: 终端内元素与窗格占位(TabArea)同步换色。 */
function applyTermThemeVars(t: ReturnType<typeof resolveTerminalTheme>) {
  const vars = terminalThemeCssVars(t)
  for (const [k, v] of Object.entries(vars)) {
    document.documentElement.style.setProperty(k, v)
  }
}

function engine(): 'ssh' | 'telnet' | 'serial' | 'local' {
  if (props.pane.kind === 'local') return 'local'
  if (props.pane.protocol === 'telnet') return 'telnet'
  if (props.pane.protocol === 'serial') return 'serial'
  return 'ssh'
}

/** 终端内指针按下: 记录最近交互窗格, 多窗口模式下同时更新同步焦点。 */
function onPanePointerDown() {
  setActiveTermPane(connId)
  multi.setFocused(connId)
}

function patchStatus(s: typeof state.value) {
  tabStore.patchPane(connId, {status: s})
}

function writeToTerm(data: string) {
  const bytes = base64ToU8(data)
  term?.write(bytes)
}

function base64ToU8(b64: string): Uint8Array {
  const bin = atob(b64)
  const out = new Uint8Array(bin.length)
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i)
  return out
}

function sendInput(d: string) {
  macroRec.capture(d)
  noteInput(d)
  sendRaw(d)
  // 多窗口批量执行: 当前窗口的原始输入转发到同组未排除窗口
  if (multi.active) multi.setFocused(connId)
  multi.dispatchInput(connId, d)
  // 输入后光标右移, 触发内联建议重新定位
  ghostTick.value++
}

/** 原始写入(不经过宏录制): 输入提示接受候选时使用。 */
function sendRaw(d: string) {
  // Wails v3 绑定以 base64 字符串传输 []byte 参数
  const data = stringToBase64(d)
  if (engine() === 'local') void LocalTermWrite(connId, data)
  else if (engine() === 'telnet') void TelnetWrite(connId, data)
  else if (engine() === 'serial') void SerialWrite(connId, data)
  else void SshWrite(connId, data)
}

/** 取终端最近输出文本(供右侧 AI 助手作为上下文): 最多 120 行、6000 字符。 */
function getTerminalContext(): string {
  const text = bufferToText(term?.buffer.active)
  if (!text) return ''
  const lines = text.split('\n')
  const recent = lines.length > 120 ? lines.slice(-120).join('\n') : text
  const cleaned = recent.replace(/\u0000/g, '').trim()
  return cleaned.length > 6000 ? cleaned.slice(-6000) : cleaned
}

/** 聚焦终端(右侧 AI 助手把命令填入终端后调用, 方便用户直接按回车执行)。 */
function focusTerminal() {
  term?.focus()
}

/* ---- 输入提示(命令补全 + 远端路径补全) ---- */
/** 提权自动输入密码期间禁用补全, 避免打断密码序列。 */
let elevateBusy = false
const {
  open: compOpen,
  items: compItems,
  active: compActive,
  anchor: compAnchor,
  ghost: compGhost,
  noteInput,
  handleKey: handleCompKey,
  setActive: setCompActive,
  accept: acceptCompletion,
  acceptGhost,
  runManual: runCompletionManual,
  refreshGhost,
  close: closeCompletion,
  dispose: disposeCompletion
} = useTerminalCompletions({
  connId: () => connId,
  canShow: () => {
    if (!ui.settings?.terminalCompletionEnabled) return false
    if (engine() !== 'ssh' || state.value !== 'connected') return false
    // 后台标签不弹; 焦点不在本终端(已点到别处)也不弹
    if (!props.active) return false
    if (document.activeElement !== term?.textarea) return false
    if (elevateBusy) return false
    if (hasOpenModal() || findOpen.value || authOpen.value || pwdPromptOpen.value || hostKeyOpen.value) return false
    // 全屏程序(vi/less)不提示
    return Boolean(term && term.buffer.active.type === 'normal')
  },
  emitRaw: sendRaw,
  customCommands: () => ui.settings?.terminalCustomCommands || [],
  inlineEnabled: () => ui.settings?.terminalInlineSuggestion !== false,
  anchor: () => {
    const el = term?.textarea
    if (!el) return {x: 40, y: 120}
    const r = el.getBoundingClientRect()
    return {x: r.left, y: r.top + r.height}
  }
})

/** 行尾内联建议的光标像素位置(xterm 没有公开坐标 API, 用单元格尺寸换算)。 */
const ghostTick = ref(0)
const ghostPos = computed(() => {
  void ghostTick.value
  if (!compGhost.value || !term || !host.value) return null
  const screen = host.value.querySelector('.xterm-screen') as HTMLElement | null
  if (!screen) return null
  const rect = screen.getBoundingClientRect()
  if (!rect.width || !rect.height) return null
  const cellW = rect.width / Math.max(1, term.cols)
  const cellH = rect.height / Math.max(1, term.rows)
  const b = term.buffer.active
  const row = b.cursorY - b.viewportY
  if (row < 0 || row >= term.rows) return null
  return {x: rect.left + b.cursorX * cellW, y: rect.top + row * cellH, height: cellH}
})

/** 终端失焦或窗口变化时收起候选层与内联建议。 */
function onCompBlur() {
  closeCompletion()
  refreshGhost()
}

function doResize(cols: number, rows: number) {
  if (engine() === 'local') void LocalTermResize(connId, cols, rows)
  else if (engine() === 'ssh') {
    void SshResize(connId, cols, rows)
    if (state.value === 'connected' && !shellOpened) {
      shellOpened = true
      void SshOpenShell(connId, cols, rows)
    }
  }
}

function fitNow() {
  if (!term || !host.value) return
  try {
    fit.fit()
  } catch {
    return
  }
}

function currentDim() {
  return term ? {cols: term.cols, rows: term.rows} : {cols: 80, rows: 24}
}

function sshRequest() {
  const s = sessionStore.sessionById(groupId)
  if (s) return buildSSHRequest(s)
  const t = getTarget(groupId)
  if (!t) return null
  return buildSSHRequest({
    id: connId,
    host: t.host,
    port: t.port,
    username: t.username,
    password: t.password || '',
    authMethod: t.authMethod || 'password',
    privateKey: t.privateKey || '',
    passphrase: t.passphrase || '',
    passwordCredentialId: t.passwordCredentialId,
    privateKeyCredentialId: t.privateKeyCredentialId
  })
}

function serialOpt() {
  const s = sessionStore.sessionById(groupId)
  const e = s?.extra || {}
  return {
    port: e['portName'] || 'COM1',
    baudRate: Number(e['baudRate'] || 115200),
    dataBits: Number(e['dataBits'] || 8),
    parity: e['parity'] || 'none',
    stopBits: e['stopBits'] || '1',
    flowControl: e['flowControl'] || 'none'
  }
}

async function start() {
  patchStatus('connecting')
  if (engine() === 'local') {
    const {cols, rows} = currentDim()
    try {
      await LocalTermSpawn(connId, {shell: props.pane.shell || 'cmd', distro: props.pane.distro, cols, rows})
    } catch (e) {
      // 启动失败(如未安装 Git Bash / ConPTY 不可用): 切到错误遮罩展示原因
      state.value = 'error'
      stopReason.value = String((e as Error)?.message || e || '本地终端启动失败')
      stoppedAt.value = new Date().toISOString()
      patchStatus('error')
    }
    return
  }
  if (engine() === 'telnet') {
    const s = sessionStore.sessionById(groupId)
    const host = s?.host || ''
    await TelnetConnect(connId, host, s?.port || 23)
    return
  }
  if (engine() === 'serial') {
    await SerialConnect(connId, serialOpt())
    return
  }
  const req = sshRequest()
  if (!req) {
    state.value = 'error'
    stopReason.value = '无法解析连接目标(会话不存在)'
    patchStatus('error')
    return
  }
  // 会话未配置密码: 先提示输入, 避免直接以 [none] 认证失败。
  if (req.authMethod === 'password' && !req.password) {
    const pwd = await askPassword()
    if (!pwd) {
      state.value = 'error'
      stopReason.value = '未配置登录密码, 已取消输入'
      stoppedAt.value = new Date().toISOString()
      patchStatus('error')
      return
    }
    req.password = pwd
  }
  await SshConnect(connId, groupId, req)
}

function subscribe() {
  if (engine() === 'local') {
    offs.push(onLocalTermStatus((p) => {
      if (p.terminalId !== connId) return
      if (p.status === 'started') {
        state.value = 'connected'
        stopReason.value = ''
        stoppedAt.value = ''
        patchStatus('connected')
        void nextTick(() => {
          if (props.active) fitNow()
          const d = currentDim()
          doResize(d.cols, d.rows)
        })
      } else if (p.status === 'error') {
        state.value = 'error'
        stopReason.value = p.message || '本地终端启动失败'
        stoppedAt.value = new Date().toISOString()
        patchStatus('error')
      } else if (p.status === 'exited') {
        state.value = 'disconnected'
        stopReason.value = p.message || (p.exitCode ? `进程已退出(退出码 ${p.exitCode})` : '进程已退出')
        stoppedAt.value = new Date().toISOString()
        patchStatus('disconnected')
      }
    }))
    offs.push(onLocalTermData((p) => {
      if (p.terminalId !== connId) return
      // 兜底: 首帧输出先于 started 事件到达时也解除连接遮罩
      if (state.value === 'connecting') {
        state.value = 'connected'
        patchStatus('connected')
      }
      writeToTerm(p.data)
    }))
    return
  }
  if (engine() === 'telnet') {
    offs.push(onTelnetData((p) => {
      if (p.sessionId === connId) writeToTerm(p.data)
    }))
    return
  }
  if (engine() === 'serial') {
    offs.push(onSerialData((p) => {
      if (p.sessionId === connId) writeToTerm(p.data)
    }))
    return
  }
  offs.push(onSshData((p) => {
    if (p.connectionId === connId) writeToTerm(p.data)
  }))
  offs.push(onSshShellReady((p) => {
    if (p.connectionId === connId) void afterShellReady()
  }))
  offs.push(onSshStatus((p) => {
    if (p.connectionId !== connId) return
    if (p.status === 'connected') {
      state.value = 'connected'
      stopReason.value = ''
      stoppedAt.value = ''
      patchStatus('connected')
      // 连接成功后才落盘用户勾选保存的密码(2026-12-19 需求)
      void persistPendingPassword()
      setSessionConn(groupId, connId)
      const d = currentDim()
      if (!shellOpened) {
        shellOpened = true
        void SshOpenShell(connId, d.cols, d.rows)
      }
    } else if (p.status === 'error') {
      state.value = 'error'
      stopReason.value = p.message || '连接失败'
      stoppedAt.value = p.disconnectedAt || ''
      patchStatus('error')
      // 主机密钥校验失败(未知主机/密钥变更): 弹指纹确认, 信任后自动重连本窗格。
      promptHostKey(p, retry)
    } else if (p.status === 'disconnected') {
      state.value = 'disconnected'
      stopReason.value = p.message || '连接已断开'
      stoppedAt.value = p.disconnectedAt || ''
      patchStatus('disconnected')
    }
  }))
  offs.push(onSshAuthRequest((p) => {
    if (p.name === connId) {
      authReq.value = p
      authAnswers.value = p.prompts.map(() => '')
      authOpen.value = true
    }
  }))
}

async function submitAuth() {
  const req = authReq.value
  if (!req) return
  await SshAuthRespond(req.requestId, authAnswers.value)
  authOpen.value = false
  authReq.value = null
}

function cancelAuth() {
  const req = authReq.value
  if (req) void SshAuthRespond(req.requestId, req.prompts.map(() => ''))
  authOpen.value = false
  authReq.value = null
}

async function shutdown() {
  for (const off of offs) off()
  offs.length = 0
  dropSessionConn(groupId)
  if (engine() === 'local') await LocalTermClose(connId)
  else if (engine() === 'telnet') await TelnetClose(connId)
  else if (engine() === 'serial') await SerialClose(connId)
  else await SshDisconnect(connId)
  disposed = true
}

/**
 * 交互 shell 就绪后的初始化: 先按会话配置尝试提权(sudo/su), 再执行登录脚本。
 * 提权会向终端写入密码序列, 因此必须在登录脚本之前完成, 避免脚本输出干扰密码输入。
 */
async function afterShellReady() {
  // 提权会向终端写入密码: 期间关闭输入提示, 避免候选层抢输入
  elevateBusy = true
  try {
    const r = await SshElevate(connId)
    const msg = String(r?.message || '').trim()
    if (msg) {
      if (r?.ok) message.success(msg)
      else message.warning(msg)
    }
  } catch (e) {
    console.error('提权执行失败', e)
    message.error('提权执行失败, 请查看日志')
  } finally {
    elevateBusy = false
  }
  void runLoginScripts(props.pane, groupId)
}

/* ---- 键盘快捷键 / 跨组件自动重连事件 ---- */
function closeTab() {
  const k = tabStore.tabs.find((t) => t.panes.some((p) => p.id === connId))?.key || ''
  if (k) closeTabWithConfirm(k)
}

/** 保存 xterm scrollback 全部文本到本地文件(停止态 S 键/按钮/右键菜单共用)。 */
async function saveOutput() {
  const text = bufferToText(term?.buffer.active)
  if (!text.trim()) {
    message.warning('终端没有可保存的输出')
    return
  }
  const safe = props.pane.title.replace(/[\\/:*?"<>|]/g, '_')
  const path = await PickSaveFile('保存终端输出', `${safe}.txt`)
  if (!path) return
  let ok = true
  await SaveTextFile(path, text).catch((e) => {
    console.error('保存终端输出失败', e)
    ok = false
  })
  if (ok) message.success('终端输出已保存')
}

/* ---- 右键菜单动作: 剪贴板 / 全选 / 清屏 / 滚动 ---- */
async function copySelection() {
  const sel = term?.getSelection() || ''
  if (!sel) {
    message.warning('未选中内容')
    return
  }
  try {
    await ClipboardSetText(sel)
    message.success('已复制')
  } catch (e) {
    message.error(String(e))
  }
}

async function copyAll() {
  // 去掉缓冲区顶部的空白行(终端未滚动时 buffer 会包含大量空行)
  const text = bufferToText(term?.buffer.active).replace(/^(?:[ \t]*\n)+/, '')
  if (!text.trim()) {
    message.warning('终端没有可复制的内容')
    return
  }
  try {
    await ClipboardSetText(text)
    message.success('已复制全部输出')
  } catch (e) {
    message.error(String(e))
  }
}

async function pasteClipboard() {
  try {
    const text = await ClipboardGetText()
    if (!text) {
      message.warning('剪贴板为空')
      return
    }
    term?.paste(text)
    // 右键菜单关闭/粘贴后主动回焦, 避免用户需要再点一次终端才能继续输入
    term?.focus()
  } catch (e) {
    message.error(String(e))
  }
}

/* ---- 查找条 ---- */
function searchOptions(incremental: boolean) {
  return {
    caseSensitive: findCaseSensitive.value,
    incremental,
    decorations: findDecorations(termTheme.value)
  }
}

/** 输入变化时增量查找(向前), 空查询清掉高亮。 */
function runFind(incremental: boolean) {
  if (!searchAddon) return
  const q = findQuery.value
  if (!q) {
    searchAddon.clearDecorations()
    findIndex.value = 0
    findTotal.value = 0
    return
  }
  searchAddon.findNext(q, searchOptions(incremental))
}

function goNextMatch() {
  if (!searchAddon || !findQuery.value) return
  searchAddon.findNext(findQuery.value, searchOptions(false))
}

function goPrevMatch() {
  if (!searchAddon || !findQuery.value) return
  searchAddon.findPrevious(findQuery.value, searchOptions(false))
}

/** 查找框按键: Enter 下一个 / Shift+Enter 上一个 / Esc 关闭。 */
function onFindKey(ev: KeyboardEvent) {
  if (ev.key === 'Escape') {
    ev.preventDefault()
    closeFind()
    return
  }
  if (ev.key === 'Enter') {
    ev.preventDefault()
    if (ev.shiftKey) goPrevMatch()
    else goNextMatch()
  }
}

function openFind() {
  findOpen.value = true
  void nextTick(() => {
    findInputRef.value?.focus()
    findInputRef.value?.select()
    if (findQuery.value) runFind(false)
  })
}

function closeFind() {
  findOpen.value = false
  searchAddon?.clearDecorations()
  findIndex.value = 0
  findTotal.value = 0
  term?.focus()
}

watch(findQuery, () => {
  if (findOpen.value) runFind(true)
})

watch(findCaseSensitive, () => {
  if (findOpen.value) runFind(false)
})

/* ---- 终端右键菜单 ---- */
/** 切分菜单: 剪贴板 / 查找 / 显示 / 保存 / 连接与标签。 */
function openTermMenu(ev: MouseEvent) {
  const target = ev.target
  if (target instanceof Element) {
    // 终端内一律走自定义菜单(避免命中 xterm 内部隐藏 textarea 而误判为输入区)
    const inXterm = target.closest('.xterm') !== null
    // 非终端输入区(查找框等)保留系统原生菜单
    if (!inXterm && target.closest('input, textarea, [contenteditable="true"]')) return
    // 右键终端时先把焦点交还 xterm: 菜单项点击后键盘输入仍能直达终端
    if (inXterm && term && document.activeElement !== term.textarea) term.focus()
  }
  ev.preventDefault()
  const stopped = state.value === 'error' || state.value === 'disconnected'
  const items: MenuItem[] = [
    {
      label: '复制', icon: Copy, shortcut: 'Ctrl+Shift+C',
      disabled: !term?.hasSelection(), onClick: () => void copySelection()
    },
    {label: '复制全部输出', icon: Copy, onClick: () => void copyAll()},
    {label: '粘贴', icon: ClipboardPaste, shortcut: 'Ctrl+Shift+V', onClick: () => void pasteClipboard()},
    {label: '全选', icon: TextSelect, onClick: () => term?.selectAll()},
    {divider: true},
    {label: '查找…', icon: Search, shortcut: 'Ctrl+Shift+F', onClick: openFind},
    {divider: true},
    {
      label: '清屏（仅清本地回滚）', icon: Eraser,
      onClick: () => {
        term?.clear()
        term?.scrollToBottom()
      }
    },
    {label: '滚动到底部', icon: ArrowDownToLine, onClick: () => term?.scrollToBottom()},
    {divider: true},
    {label: '保存输出到文件…', icon: Save, onClick: () => void saveOutput()}
  ]
  if (canStartMonitor.value) {
    items.push(
      {divider: true},
      {label: 'rz/sz 文件传输…', icon: ArrowLeftRight, onClick: () => { rzszOpen.value = true }},
      {label: '部署公钥到服务器…', icon: KeyRound, onClick: () => { deployKeyOpen.value = true }},
      {label: '打开代理浏览器…', icon: Globe, onClick: () => { browserOpen.value = true }}
    )
  }
  if (multi.active) {
    items.push(
      {divider: true},
      {
        label: '多重粘贴到同组窗口',
        icon: ClipboardPaste,
        shortcut: 'Ctrl+Shift+Insert',
        onClick: () => {
          multi.setFocused(connId)
          void pasteToMultiGroup()
        }
      },
      {label: '退出多窗口批量执行', icon: X, onClick: () => multi.exit()}
    )
  }
  if (stopped) {
    items.push({divider: true}, {label: '重新连接', icon: RotateCw, onClick: () => void retry()})
  }
  items.push({divider: true}, {label: '关闭标签', icon: X, danger: true, onClick: closeTab})
  void menuRef.value?.show(ev, items)
}

/** Ctrl+Shift+C/V/F: 复制选区 / 粘贴 / 查找; Ctrl+Space 手动触发候选; → 接受内联建议。 */
function onTermKey(ev: KeyboardEvent): boolean {
  // 候选层打开时: ↑↓ 选择, Tab/→ 接受, Esc 关闭(Enter 不拦截, 照常执行命令)
  if (ev.type === 'keydown' && handleCompKey(ev)) return false
  // Ctrl+Space: 空行也能列出历史/命令或子命令
  if (ev.type === 'keydown' && ev.ctrlKey && !ev.shiftKey && !ev.altKey
    && (ev.code === 'Space' || ev.key === ' ')) {
    ev.preventDefault()
    runCompletionManual()
    return false
  }
  // → 接受行尾内联建议; 无建议时保持 shell 光标右移
  if (ev.type === 'keydown' && ev.key === 'ArrowRight' && !ev.shiftKey && !ev.ctrlKey && !ev.altKey) {
    if (acceptGhost()) {
      ev.preventDefault()
      return false
    }
  }
  if (ev.type === 'keydown' && ev.ctrlKey && ev.shiftKey && !ev.altKey
    && (ev.code === 'Insert' || ev.key === 'Insert')) {
    if (multi.active) {
      ev.preventDefault()
      multi.setFocused(connId)
      void pasteToMultiGroup()
      return false
    }
  }
  if (ev.type !== 'keydown' || !ev.ctrlKey || !ev.shiftKey || ev.altKey) return true
  if (ev.code === 'KeyC') {
    ev.preventDefault()
    void copySelection()
    return false
  }
  if (ev.code === 'KeyV') {
    ev.preventDefault()
    void pasteClipboard()
    return false
  }
  if (ev.code === 'KeyF') {
    ev.preventDefault()
    openFind()
    return false
  }
  return true
}

function onKeyDown(ev: KeyboardEvent) {
  // 停止态: R 重连, S 保存输出, Enter 关闭标签。
  // 守卫: 输入框/弹窗内不响应(如在会话编辑页输入密码), 分屏时只响应最近交互的窗格。
  if (state.value !== 'error' && state.value !== 'disconnected') return
  if (!props.active) return
  if (ev.defaultPrevented || ev.isComposing || ev.repeat) return
  if (ev.ctrlKey || ev.metaKey || ev.altKey) return
  if (isTypingFocus(ev.target) || hasOpenModal()) return
  if (!host.value?.contains(document.activeElement) && !isActiveTermPane(connId)) return
  if (ev.key === 'r' || ev.key === 'R') {
    ev.preventDefault()
    void retry()
  } else if (ev.key === 's' || ev.key === 'S') {
    ev.preventDefault()
    void saveOutput()
  } else if (ev.key === 'Enter') {
    ev.preventDefault()
    closeTab()
  }
}

function onReconnectEvent(ev: Event) {
  // 来自 SFTP 等子组件: 检测到 SSH 会话已断开, 触发自动重连
  const d = (ev as CustomEvent<{sessionId?: string; connId?: string}>).detail || {}
  if (d.connId && d.connId !== connId) return
  if (state.value === 'connected' || state.value === 'connecting') return
  void retry()
}

function retry() {
  shellOpened = false
  state.value = 'connecting'
  stopReason.value = ''
  stoppedAt.value = ''
  void start()
}

/** 复制断开/失败详情(提示文字此前不可选中, 便于反馈问题)。 */
async function copyStopReason() {
  const status = state.value === 'error' ? '连接失败' : '连接已断开'
  const lines = [
    `会话: ${props.pane.title}`,
    `状态: ${status}`,
    `原因: ${stopReason.value || '未知'}`,
    `断开时间: ${stoppedAt.value ? formatLocalShort(stoppedAt.value) : '—'}`
  ]
  try {
    await ClipboardSetText(lines.join('\n'))
    message.success('已复制断开详情')
  } catch (e) {
    message.error(String(e))
  }
}

/* ---- 会话监控(仅 SSH 连接可开启, 默认关闭) ---- */
/** 监控详情弹出窗口(点击底部简版监控条打开; 也可从「工具→远程监控」入口打开选择模式) */
const detailOpen = ref(false)
const deployKeyOpen = ref(false)
const rzszOpen = ref(false)
/** SSH 代理浏览器启动确认弹窗 */
const browserOpen = ref(false)
const isSshSession = computed(() => engine() === 'ssh' && props.pane.kind === 'session')
const isConnected = computed(() => state.value === 'connected')
const monitorEntry = computed(() => monitorStore.states[connId])
const monitorOn = computed(() => !!monitorEntry.value?.enabled)
const canStartMonitor = computed(() => isSshSession.value && isConnected.value)

/** 开启监控: 初始化采样槽并立即采样(前台时), 底部出现简版监控条。 */
function enableMonitor() {
  monitorStore.openMonitor(connId, groupId)
  monitorStore.setEnabled(connId, true)
  monitorStore.setVisible(connId, props.active)
}

/** 关闭监控并收起详情弹窗(断开由 watch 统一停止)。 */
function disableMonitor() {
  monitorStore.setEnabled(connId, false)
  detailOpen.value = false
}

// 监控被关闭(如底部条关闭/状态重置)时同步收起详情弹窗
watch(
  () => monitorOn.value,
  (on) => {
    if (!on) detailOpen.value = false
  }
)

watch(
  () => state.value,
  (s) => {
    // 停止态把快捷键归属切到本窗格(分屏时后停止的窗格优先响应 R/S/回车)
    if (s === 'error' || s === 'disconnected') setActiveTermPane(connId)
    if (engine() !== 'ssh') return
    if (s === 'connected') {
      // 建立采样槽(不自动开启), 恢复可见性状态
      monitorStore.openMonitor(connId, groupId)
      monitorStore.setVisible(connId, props.active)
    } else {
      // 断开/失败: 停止轮询并释放, 收起详情弹窗
      monitorStore.stopMonitor(connId)
      detailOpen.value = false
    }
  }
)

watch(
  () => props.active,
  (v) => {
    // 标签切换前台/后台: 后台暂停轮询, 回前台继续
    monitorStore.setVisible(connId, v)
  }
)

// 终端配色热切换: 已打开的终端立即换色, 窗格占位与查找高亮同步
watch(termTheme, (t) => {
  if (term) term.options.theme = t.ansi
  applyTermThemeVars(t)
  if (findOpen.value && findQuery.value) runFind(false)
}, {immediate: true})

/** 当前生效的高亮规则: 总开关关闭时返回空数组(等同不着色)。 */
function currentHighlightRules(): HighlightRule[] {
  if (!ui.settings?.terminalHighlightEnabled) return []
  return ui.settings?.terminalHighlights || []
}

// 高亮规则/开关变化: 按新规则回扫最近内容重新着色
watch(
  () => highlightSignature(!!ui.settings?.terminalHighlightEnabled, ui.settings?.terminalHighlights || []),
  () => highlighter?.refresh()
)

// 输入提示: 切后台、弹窗/查找打开、连接断开、关闭总开关时立即收起候选;
// 内联建议开关变化时同步刷新。
watch(
  () => [
    props.active, findOpen.value, authOpen.value, pwdPromptOpen.value, hostKeyOpen.value,
    state.value, ui.settings?.terminalCompletionEnabled, ui.settings?.terminalInlineSuggestion
  ],
  () => {
    if (!props.active || findOpen.value || authOpen.value || pwdPromptOpen.value || hostKeyOpen.value
      || state.value !== 'connected' || !ui.settings?.terminalCompletionEnabled) {
      closeCompletion()
    }
    refreshGhost()
  }
)

onMounted(async () => {
  term = new Terminal({
    // 输出高亮用到 registerMarker/registerDecoration(xterm 6 归为 proposed API),
    // 不开该选项会直接抛错, 关键字着色与查找装饰都会失效。
    allowProposedApi: true,
    cursorBlink: true,
    fontFamily: "'Cascadia Mono','Consolas','Courier New',monospace",
    fontSize: 13,
    lineHeight: 1.1,
    scrollback: 8000,
    convertEol: false,
    theme: termTheme.value.ansi
  })
  fit = new FitAddon()
  term.loadAddon(fit)
  term.loadAddon(new WebLinksAddon())
  searchAddon = new SearchAddon()
  term.loadAddon(searchAddon)
  const resultsSub = searchAddon.onDidChangeResults(({resultIndex, resultCount}) => {
    findIndex.value = resultIndex
    findTotal.value = resultCount
  })
  offs.push(() => resultsSub.dispose())
  try {
    const gl = new WebglAddon()
    term.loadAddon(gl)
  } catch {
    /* WebGL 不可用则自动回退 canvas */
  }
  term.open(host.value!)
  // 光标移动(输入/回显/换行)后重新定位行尾内联建议
  const cursorSub = term.onCursorMove(() => {
    ghostTick.value++
  })
  offs.push(() => cursorSub.dispose())
  // 输出高亮(MobaXterm 式关键字/正则着色): 只扫最近内容, 不影响全屏程序
  highlighter = createTerminalHighlighter(term, currentHighlightRules)
  fitNow()
  subscribe()
  term.onData(sendInput)
  // 右键菜单快捷键: 仅接管 Ctrl+Shift+C/V/F, 其余交还 xterm 默认处理
  term.attachCustomKeyEventHandler(onTermKey)
  // 滚动会移动提示锚点, 直接收起候选
  offCompScroll = term.onScroll(() => closeCompletion())
  // 失焦/窗口尺寸变化时收起候选层(候选层用 mousedown.prevent 不会抢走焦点)
  term.textarea?.addEventListener('blur', onCompBlur)
  window.addEventListener('resize', onCompBlur)
  // 全局键盘: R 重连 / Enter 关卡 (仅在错误/断开遮罩生效时)
  window.addEventListener('keydown', onKeyDown)
  // 子组件(SSHPanel/SftpPanel)检测到连接已断开时派发, 本组件统一重连
  window.addEventListener('tl-ssh-reconnect', onReconnectEvent as EventListener)
  await start()
})

onBeforeUnmount(() => {
  monitorStore.stopMonitor(connId)
  window.removeEventListener('keydown', onKeyDown)
  window.removeEventListener('tl-ssh-reconnect', onReconnectEvent as EventListener)
  pwdResolve?.(null)
  pwdResolve = null
  void shutdown()
  offCompScroll?.dispose()
  offCompScroll = null
  term?.textarea?.removeEventListener('blur', onCompBlur)
  window.removeEventListener('resize', onCompBlur)
  disposeCompletion()
  highlighter?.dispose()
  highlighter = null
  term?.dispose()
  term = null
  searchAddon = null
})

watch(
  () => [props.active, props.pane.title],
  async () => {
    await nextTick()
    if (!props.active) return
    fitNow()
    if (state.value === 'connected') {
      const d = currentDim()
      doResize(d.cols, d.rows)
    }
  }
)

if (typeof ResizeObserver !== 'undefined') {
  let raf = 0
  const ro = new ResizeObserver(() => {
    cancelAnimationFrame(raf)
    raf = requestAnimationFrame(() => {
      if (!props.active || !term) return
      const before = {cols: term.cols, rows: term.rows}
      fitNow()
      const after = {cols: term.cols, rows: term.rows}
      if (before.cols !== after.cols || before.rows !== after.rows) {
        if (state.value === 'connected') doResize(after.cols, after.rows)
      }
    })
  })
  onMounted(() => host.value && ro.observe(host.value))
  onBeforeUnmount(() => ro.disconnect())
}
</script>

<template>
  <!-- 纵向: 上(终端+右侧栏) + 下(可选的简版监控条), 监控条挤压终端高度由 ResizeObserver 自动 fit -->
  <div
    class="relative flex h-full w-full flex-col overflow-hidden bg-term-bg"
    @pointerdown.capture="onPanePointerDown"
  >
    <div class="relative flex min-h-0 flex-1 flex-row overflow-hidden">
      <!-- 终端主体 -->
      <div class="relative min-w-0 flex-1" @contextmenu="openTermMenu">
        <div ref="host" class="absolute inset-0"/>
        <!-- SSH 已连接时右上角常驻操作: 文件传输 / 部署公钥 / 监控开关 / 代理浏览器 -->
        <div v-if="canStartMonitor" class="absolute right-2 top-2 z-20 flex items-center gap-1">
          <button
            class="flex items-center gap-1 rounded-full border border-primary/40 bg-primary/15 px-2 py-0.5 text-[10px] text-primary shadow transition hover:bg-primary/25"
            title="rz 上传 / sz 下载(原生 ZMODEM 优先, 自动回退 SFTP)"
            @click="rzszOpen = true"
          >
            <ArrowLeftRight :size="11"/> 传输
          </button>
          <button
            class="flex items-center gap-1 rounded-full border border-primary/40 bg-primary/15 px-2 py-0.5 text-[10px] text-primary shadow transition hover:bg-primary/25"
            title="部署托管公钥到当前服务器 ~/.ssh/authorized_keys"
            @click="deployKeyOpen = true"
          >
            <KeyRound :size="11"/> 部署公钥
          </button>
          <button
            class="flex items-center gap-1 rounded-full border px-2 py-0.5 text-[10px] shadow transition"
            :class="monitorOn
              ? 'border-primary/70 bg-primary/25 text-primary hover:bg-danger/20 hover:text-danger'
              : 'border-primary/40 bg-primary/15 text-primary hover:bg-primary/25'"
            :title="monitorOn ? '关闭会话监控' : `开启会话监控(每 ${monitorIntervalSecs}s 采集, 简版条显示在底部)`"
            @click="monitorOn ? disableMonitor() : enableMonitor()"
          >
            <Activity :size="11"/> {{ monitorOn ? '监控中' : '监控' }}
          </button>
          <button
            class="flex items-center gap-1 rounded-full border border-primary/40 bg-primary/15 px-2 py-0.5 text-[10px] text-primary shadow transition hover:bg-primary/25"
            title="通过当前 SSH 会话打开系统浏览器(全部流量经服务器代理)"
            @click="browserOpen = true"
          >
            <Globe :size="11"/> 浏览器
          </button>
        </div>
        <!-- 查找条(Ctrl+Shift+F): 终端固定深色, 不随皮肤; 有监控按钮时下移避让 -->
        <div
          v-if="findOpen"
          class="absolute right-2 z-40 flex items-center gap-1 rounded-md border border-term-border bg-term-panel px-1.5 py-1 shadow-lg shadow-black/40"
          :class="canStartMonitor ? 'top-10' : 'top-2'"
        >
          <input
            ref="findInputRef"
            v-model="findQuery"
            class="h-6 w-[180px] rounded border border-term-border bg-term-bg px-2 text-xs text-term-text outline-none placeholder:text-term-dim focus:border-term-accent/60"
            placeholder="在终端中查找…"
            @keydown="onFindKey"
          >
          <span class="w-12 shrink-0 text-center text-[10px] text-term-dim">
            {{ findTotal ? `${Math.max(1, findIndex + 1)}/${findTotal}` : (findQuery ? '0/0' : '') }}
          </span>
          <button
            type="button"
            class="flex h-5 w-5 shrink-0 items-center justify-center rounded text-term-dim hover:bg-white/10 hover:text-term-text"
            title="上一个 (Shift+Enter)"
            @click="goPrevMatch"
          >
            <ChevronUp :size="13"/>
          </button>
          <button
            type="button"
            class="flex h-5 w-5 shrink-0 items-center justify-center rounded text-term-dim hover:bg-white/10 hover:text-term-text"
            title="下一个 (Enter)"
            @click="goNextMatch"
          >
            <ChevronDown :size="13"/>
          </button>
          <button
            type="button"
            class="flex h-5 w-5 shrink-0 items-center justify-center rounded hover:bg-white/10"
            :class="findCaseSensitive ? 'text-term-accent' : 'text-term-dim hover:text-term-text'"
            title="区分大小写"
            @click="findCaseSensitive = !findCaseSensitive"
          >
            <CaseSensitive :size="13"/>
          </button>
          <button
            type="button"
            class="flex h-5 w-5 shrink-0 items-center justify-center rounded text-term-dim hover:bg-white/10 hover:text-term-text"
            title="关闭 (Esc)"
            @click="closeFind"
          >
            <X :size="13"/>
          </button>
        </div>
      <!-- 连接中遮罩 -->
      <div
        v-if="state === 'connecting'"
        class="pointer-events-none absolute inset-0 z-20 flex flex-col items-center justify-center gap-2 bg-black/40"
      >
        <LoaderCircle :size="26" class="tl-spin text-primary"/>
        <div class="text-xs text-text-sub">正在连接 {{ pane.title }} …</div>
      </div>
      <!-- 停止态遮罩: MobaXterm 风格提示 + 快捷键 -->
      <div
        v-else-if="state === 'error' || state === 'disconnected'"
        class="absolute inset-0 z-30 flex flex-col items-center justify-center gap-2.5 bg-black/70"
      >
        <div class="flex items-center gap-2">
          <span class="h-2 w-2 rounded-full bg-danger"/>
          <span class="text-[15px] font-semibold text-text-main">会话已停止</span>
        </div>
        <div class="flex max-h-24 w-[80%] items-start justify-center overflow-auto">
          <div class="select-text whitespace-pre-wrap break-all text-center text-xs leading-5 text-text-sub">
            {{ state === 'error' ? (stopReason || '连接失败') : (stopReason || '连接已断开') }}
          </div>
        </div>
        <div class="text-[11px] text-text-dim">
          断开时间 {{ stoppedAt ? formatLocalShort(stoppedAt) : '—' }}
        </div>
        <div class="flex flex-col items-center gap-0.5 text-[11px] text-text-dim">
          <span>按 <kbd class="rounded border border-line bg-white/5 px-1">回车</kbd> 退出选项卡</span>
          <span>按 <kbd class="rounded border border-line bg-white/5 px-1">R</kbd> 重启会话</span>
          <span>按 <kbd class="rounded border border-line bg-white/5 px-1">S</kbd> 将终端输出保存到文件</span>
        </div>
        <div class="mt-1 flex flex-wrap justify-center gap-2">
          <button
            type="button"
            class="flex items-center gap-1.5 rounded-md bg-primary px-3 py-1.5 text-xs text-white hover:bg-primary/85"
            @click.stop="retry"
          >
            <PlugZap :size="13"/> 重新连接
          </button>
          <button
            type="button"
            class="flex items-center gap-1.5 rounded-md border border-line bg-white/5 px-3 py-1.5 text-xs text-text-sub hover:text-text-main"
            @click.stop="saveOutput"
          >
            <Save :size="13"/> 保存输出
          </button>
          <button
            type="button"
            class="flex items-center gap-1.5 rounded-md border border-line bg-white/5 px-3 py-1.5 text-xs text-text-sub hover:text-text-main"
            title="复制失败原因与断开时间"
            @click.stop="copyStopReason"
          >
            <Copy :size="13"/> 复制原因
          </button>
          <button
            type="button"
            class="flex items-center gap-1.5 rounded-md border border-line bg-white/5 px-3 py-1.5 text-xs text-text-sub hover:text-text-main"
            @click.stop="closeTab"
          >
            <X :size="13"/> 关闭
          </button>
        </div>
      </div>
    </div>

      <!-- 右侧分栏(SFTP/映射/快速/AI) — 仅 SSH 显示 -->
      <SshSidePanel
        v-show="engine() === 'ssh' && !props.hideSidePanel"
        :session-id="groupId"
        :conn-id="connId"
        :get-terminal-context="getTerminalContext"
        :focus-terminal="focusTerminal"
      />
    </div>

    <!-- 底部简版监控条(仅 SSH 开启后显示) -->
    <MiniMonitorBar
      v-if="monitorOn && monitorEntry"
      :conn-id="connId"
      :label="pane.title"
      @detail="detailOpen = true"
      @close="disableMonitor"
    />

    <!-- 监控详情弹窗(点击底部简版监控条打开; 也可从「工具→远程监控」入口打开选择模式) -->
    <MonitorDetailDialog v-model:show="detailOpen" :conn-id="connId" :session-id="groupId" :title="pane.title"/>

    <!-- 部署公钥到服务器(检查存在性/确认覆盖) -->
    <DeployKeyDialog
      v-model:show="deployKeyOpen"
      :connection-id="connId"
      :target-label="pane.title"
    />

    <!-- rz/sz 文件传输(原生 ZMODEM 优先, 回退 SFTP) -->
    <RzSzDialog
      v-model:show="rzszOpen"
      :connection-id="connId"
      :target-label="pane.title"
    />

    <!-- 代理浏览器(确认后拉起系统浏览器独立窗口, 流量经当前 SSH 会话代理) -->
    <BrowserOpenDialog
      v-model:show="browserOpen"
      :session-id="groupId"
      :target-label="pane.title"
    />

    <!-- 连接前补录密码(仅本次连接, 不落盘); 关闭弹窗等同取消, 避免连接一直等待 -->
    <ModalFrame
      :show="pwdPromptOpen"
      title="需要登录密码"
      :width="380"
      max-height="40vh"
      @update:show="(v: boolean) => { if (!v) cancelPwdPrompt() }"
    >
      <div class="text-[11px] leading-5 text-text-dim">会话未配置密码，请输入登录密码。</div>
      <NInput
        v-model:value="pwdPromptValue"
        type="password"
        show-password-on="click"
        placeholder="登录密码"
        class="mt-2"
        autofocus
        @keydown.enter="submitPwdPrompt"
      />
      <label
        v-if="!pwdGlobalHint"
        class="mt-2 flex cursor-pointer items-center gap-1.5 text-[11px] text-text-sub"
      >
        <input v-model="pwdSaveWanted" type="checkbox" class="accent-primary"/>
        保存密码到会话（下次连接自动使用）
      </label>
      <div
        v-else
        class="mt-2 rounded border border-warn/40 bg-warn/10 px-2 py-1 text-[11px] leading-4 text-warn"
      >{{ pwdGlobalHint }}</div>
      <template #footer>
        <NButton size="small" @click="cancelPwdPrompt">取消</NButton>
        <NButton size="small" type="primary" :disabled="!pwdPromptValue" @click="submitPwdPrompt">连接</NButton>
      </template>
    </ModalFrame>

    <!-- 认证交互弹窗 -->
    <n-modal
      v-model:show="authOpen"
      preset="card"
      title="认证请求"
      style="width: 420px"
      :bordered="false"
      @update:show="cancelAuth"
    >
      <div v-if="authReq" class="flex flex-col gap-3">
        <div v-if="authReq.instructions" class="text-xs leading-5 text-text-sub">{{ authReq.instructions }}</div>
        <label v-for="(p, i) in authReq.prompts" :key="i" class="block">
          <span class="mb-1 block text-xs text-text-dim">{{ p.prompt }}</span>
          <n-input
            v-model:value="authAnswers[i]"
            :type="p.echo ? 'text' : 'password'"
            size="small"
            @keydown.enter="submitAuth"
          />
        </label>
      </div>
      <template #footer>
        <div class="flex justify-end gap-2">
          <n-button size="small" @click="cancelAuth">取消</n-button>
          <n-button size="small" type="primary" @click="submitAuth">确认</n-button>
        </div>
      </template>
    </n-modal>

    <!-- 主机密钥指纹确认(首次信任 / 密钥变更拒绝) -->
    <HostKeyTrustDialog
      v-model:show="hostKeyOpen"
      :host="hostKeyState?.host || ''"
      :fingerprint="hostKeyState?.fingerprint || ''"
      :key-type="hostKeyState?.keyType || ''"
      :changed="!!hostKeyState?.changed"
      :busy="hostKeyBusy"
      @trust="trustHostKey"
    />

    <!-- 行尾内联建议(灰色补全后缀, → 接受) -->
    <GhostSuggestion
      v-if="ghostPos"
      :text="compGhost"
      :x="ghostPos.x"
      :y="ghostPos.y"
      :height="ghostPos.height"
    />

    <!-- 命令/路径输入提示(Teleport 到 body, 跟随终端光标定位) -->
    <CompletionLayer
      :show="compOpen"
      :x="compAnchor.x"
      :y="compAnchor.y"
      :items="compItems"
      :active="compActive"
      @pick="acceptCompletion"
      @hover="setCompActive"
    />

    <!-- 终端右键菜单(与其他右键菜单统一样式) -->
    <ContextMenu ref="menuRef"/>
  </div>
</template>

<style scoped>
.tl-spin {
  animation: tl-rot 1s linear infinite;
}
@keyframes tl-rot {
  to {
    transform: rotate(360deg);
  }
}
</style>