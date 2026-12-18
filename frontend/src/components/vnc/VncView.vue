<script lang="ts" setup>
/**
 * 内置 VNC(RFB) 会话视图(REQ-05):
 * - 画布渲染: 后端解码后的 RGBA 矩形更新 → 离屏 canvas 合成 → 可见 canvas 局部 drawImage(双缓冲);
 * - 工具栏: 缩放(适应窗口/100%/自定义)、只读、画质/压缩等级、剪贴板、Ctrl+Alt+Del、Ctrl+Alt+Backspace、全屏、重连;
 * - 键鼠: KeyboardEvent.code → X11 keysym 映射(含修饰键), 鼠标左/中/右键与滚轮, 失焦自动释放防粘键;
 * - 剪贴板: 远端 ServerCutText ↔ 本机(自动同步 + 手动发送);
 * - 状态: 首次连接失败原位提示+重试, 断线覆盖层+重连, 关闭标签释放 VNC 连接。
 * 说明: 远程画面视图使用独立深色配色, 不跟随主题皮肤(与 SSH 终端同类处理)。
 */
import {computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch} from 'vue'
import {
  AlertTriangle, Bell, Clipboard, Copy, Loader2, Lock, Maximize2, Minimize2, Monitor, RefreshCw, Send, Unlock
} from 'lucide-vue-next'
import {useMessage} from 'naive-ui'
import {
  VncClipboard, VncConnect, VncDisconnect, VncKey, VncPointer, VncRefresh, VncSaveOptions, VncSetEncodings,
  VncSetReadOnly,
  onVncBell, onVncClipboard, onVncFrame, onVncStatus
} from '@/bridge'
import {useSessionStore} from '@/stores/session'
import {useTabStore} from '@/stores/tab'
import type {TabPane} from '@/stores/tab'
import {getTarget} from '@/utils/transient'
import {
  VNC_SCALE_MODES, buildVncRequest, levelOptions, normalizeVncOptions, parseVncOptions, toWireOptions,
  type VncOptions
} from '@/utils/vnc'
import {decodeBase64ToBytes} from '@/types/events'
import type {VncBellPayload, VncClipboardPayload, VncFramePayload, VncStatusPayload} from '@/types/events'
import {normalizeErrorReason} from '@/utils/opError'

const props = defineProps<{pane: TabPane; active?: boolean}>()

const sessionStore = useSessionStore()
const tabStore = useTabStore()
const message = useMessage()

const session = computed(() => sessionStore.sessionById(props.pane.sessionId || '') || null)
/** 快速连接(未持久化为会话)时读取临时目标参数 */
const target = getTarget(props.pane.sessionId || props.pane.id) || null
/** 标签级连接 id: 首次建连后保持不变, 重连复用同一 id */
const connId = computed(() => props.pane.connectionId || `vnc-${props.pane.id}`)
const hostLabel = computed(() => {
  const host = session.value?.host || target?.host || ''
  if (!host) return ''
  const port = Number(session.value?.port || target?.port || 5900)
  return `${host}:${port}`
})

// ---- 会话参数(初始取 extra["vnc"], 工具栏可临时调整并回写会话) ----
const opts = ref<VncOptions>(parseVncOptions(session.value?.extra?.['vnc']))
const scaleMode = ref<VncOptions['scaleMode']>(opts.value.scaleMode)
const customScale = ref(opts.value.customScale)
const readOnly = ref(opts.value.readOnly)
const clipboardSync = ref(opts.value.clipboardSync)
const quality = ref(opts.value.quality)
const compression = ref(opts.value.compression)

function currentOptions(): VncOptions {
  return normalizeVncOptions({
    ...opts.value,
    scaleMode: scaleMode.value,
    customScale: customScale.value,
    readOnly: readOnly.value,
    clipboardSync: clipboardSync.value,
    quality: quality.value,
    compression: compression.value
  })
}

let saveTimer: number | undefined
/** 将工具栏调整后的选项回写会话 extra["vnc"](防抖, 不涉及凭据) */
function persistOptions() {
  const s = session.value
  if (!s) return
  if (saveTimer) window.clearTimeout(saveTimer)
  saveTimer = window.setTimeout(() => {
    saveTimer = undefined
    const cur = currentOptions()
    opts.value = cur
    void VncSaveOptions(s.id, toWireOptions(cur)).catch(() => undefined)
  }, 400)
}

// ---- 连接状态 ----
const phase = ref<'connecting' | 'ready' | 'error'>('connecting')
const connecting = ref(false)
const errorMsg = ref('')
const linkDown = ref(false)
const downMsg = ref('')
const desktopName = ref('')
const remoteW = ref(0)
const remoteH = ref(0)

function setPaneStatus(status: TabPane['status']) {
  tabStore.patchPane(props.pane.id, {status})
}

// ---- 画布与缓冲区 ----
const rootRef = ref<HTMLElement | null>(null)
const viewportRef = ref<HTMLElement | null>(null)
const canvasRef = ref<HTMLCanvasElement | null>(null)
let offCanvas: HTMLCanvasElement | null = null
let viewCtx: CanvasRenderingContext2D | null = null
let offCtx: CanvasRenderingContext2D | null = null
let pendingFrames: VncFramePayload[] = []
let needRefresh = false

/** 画布尺寸(后端帧缓冲尺寸变化时重建离屏/可见缓冲区) */
function ensureBuffers(w: number, h: number) {
  remoteW.value = w
  remoteH.value = h
  const cv = canvasRef.value
  if (!cv) return
  if (cv.width !== w) cv.width = w
  if (cv.height !== h) cv.height = h
  viewCtx = cv.getContext('2d')
  if (!offCanvas) offCanvas = document.createElement('canvas')
  offCanvas.width = w
  offCanvas.height = h
  offCtx = offCanvas.getContext('2d')
  if (viewCtx) {
    viewCtx.fillStyle = '#000'
    viewCtx.fillRect(0, 0, w, h)
  }
  if (offCtx) {
    offCtx.fillStyle = '#000'
    offCtx.fillRect(0, 0, w, h)
  }
}

/** 应用一帧更新: 离屏 canvas 写矩形, 可见 canvas 局部 drawImage, 避免整屏重绘 */
function applyFrame(p: VncFramePayload) {
  // 画布 DOM 尚未就绪: 入队等待 nextTick 后重放
  if (!canvasRef.value) {
    queueFrame(p)
    void nextTick(flushPendingFrames)
    return
  }
  if (p.width !== remoteW.value || p.height !== remoteH.value || !viewCtx || !offCtx) {
    ensureBuffers(p.width, p.height)
  }
  const rects = p.rects || []
  if (!rects.length || !offCtx || !viewCtx || !offCanvas) return
  for (const r of rects) {
    if (r.w <= 0 || r.h <= 0) continue
    const size = r.w * r.h * 4
    let bytes: Uint8Array
    try {
      bytes = decodeBase64ToBytes(r.data)
    } catch {
      continue
    }
    if (bytes.length < size) continue
    // 拷贝为独立 Uint8ClampedArray, 避免共享缓冲区/字节偏移问题
    const pixels = new Uint8ClampedArray(size)
    pixels.set(bytes.subarray(0, size))
    const img = new ImageData(pixels, r.w, r.h)
    offCtx.putImageData(img, r.x, r.y)
    viewCtx.drawImage(offCanvas, r.x, r.y, r.w, r.h, r.x, r.y, r.w, r.h)
  }
}

/** 入队待应用帧; 队列过长时丢弃并标记需要整屏刷新(避免增量丢失导致花屏) */
function queueFrame(p: VncFramePayload) {
  if (pendingFrames.length >= 256) {
    pendingFrames = []
    needRefresh = true
    return
  }
  pendingFrames.push(p)
}

function flushPendingFrames() {
  if (!canvasRef.value) return
  if (needRefresh) {
    needRefresh = false
    pendingFrames = []
    if (phase.value === 'ready' && !linkDown.value) {
      void VncRefresh(connId.value).catch(() => undefined)
    }
    return
  }
  const list = pendingFrames
  pendingFrames = []
  for (const f of list) applyFrame(f)
}

// ---- 缩放/显示尺寸 ----
const viewportSize = reactive({w: 0, h: 0})
let ro: ResizeObserver | null = null

const scale = computed(() => {
  if (!remoteW.value || !remoteH.value) return 1
  if (scaleMode.value === 'actual') return 1
  if (scaleMode.value === 'custom') {
    const p = Number(customScale.value)
    const pct = Number.isFinite(p) && p > 0 ? p : 100
    return Math.max(0.25, Math.min(4, pct / 100))
  }
  const vw = viewportSize.w - 8
  const vh = viewportSize.h - 8
  if (vw <= 0 || vh <= 0) return 1
  return Math.min(vw / remoteW.value, vh / remoteH.value)
})
const displayW = computed(() => Math.max(1, Math.round(remoteW.value * scale.value)))
const displayH = computed(() => Math.max(1, Math.round(remoteH.value * scale.value)))

// ---- 事件订阅 ----
const unsubs: (() => void)[] = []
let disposed = false

function onStatus(p: VncStatusPayload) {
  if (p.connectionId !== connId.value) return
  if (p.status === 'connected') {
    if (p.desktopName) desktopName.value = p.desktopName
    if (phase.value === 'ready') {
      linkDown.value = false
      downMsg.value = ''
      setPaneStatus('connected')
    }
    return
  }
  // 首次建连失败由 connect() 的 catch 处理; 仅已就绪后的断线在此提示
  if (phase.value !== 'ready') return
  if (p.status === 'disconnected' || p.status === 'error') {
    linkDown.value = true
    downMsg.value = p.message || '连接已断开'
    setPaneStatus('disconnected')
    releaseAllInputs()
  }
}

function onFrame(p: VncFramePayload) {
  if (p.connectionId !== connId.value || phase.value === 'error') return
  // 建连完成前到达的帧(事件先于 VncConnect Promise 解析)入队, 就绪后按序补绘
  if (phase.value !== 'ready' || !canvasRef.value) {
    queueFrame(p)
    if (phase.value === 'ready') void nextTick(flushPendingFrames)
    return
  }
  applyFrame(p)
}

const remoteClip = ref('')
const clipFlash = ref(false)
let clipFlashTimer: number | undefined

function onRemoteClipboard(p: VncClipboardPayload) {
  if (p.connectionId !== connId.value) return
  remoteClip.value = p.text
  clipFlash.value = true
  if (clipFlashTimer) window.clearTimeout(clipFlashTimer)
  clipFlashTimer = window.setTimeout(() => { clipFlash.value = false }, 1500)
  if (clipboardSync.value && p.text) {
    void navigator.clipboard?.writeText?.(p.text).catch(() => undefined)
  }
}

const bellActive = ref(false)
let bellTimer: number | undefined

function onBell(p: VncBellPayload) {
  if (p.connectionId !== connId.value) return
  bellActive.value = true
  if (bellTimer) window.clearTimeout(bellTimer)
  bellTimer = window.setTimeout(() => { bellActive.value = false }, 1200)
  beep()
}

/** 远端响铃: 用 WebAudio 播一声短提示音(失败静默) */
function beep() {
  try {
    const Ctx = window.AudioContext
    if (!Ctx) return
    const ctx = new Ctx()
    const osc = ctx.createOscillator()
    const gain = ctx.createGain()
    osc.frequency.value = 880
    gain.gain.value = 0.05
    osc.connect(gain)
    gain.connect(ctx.destination)
    osc.start()
    osc.stop(ctx.currentTime + 0.12)
    window.setTimeout(() => { void ctx.close().catch(() => undefined) }, 300)
  } catch {
    // 忽略音频不可用
  }
}

// ---- 建连/重连 ----
async function connect() {
  if (connecting.value || disposed) return
  const s = session.value
  if (!s && !target) {
    phase.value = 'error'
    errorMsg.value = '会话不存在或已删除'
    setPaneStatus('error')
    return
  }
  connecting.value = true
  errorMsg.value = ''
  if (phase.value !== 'ready') phase.value = 'connecting'
  setPaneStatus('connecting')
  try {
    const req = buildVncRequest(s, target, currentOptions())
    await VncConnect(connId.value, s?.id || '', req)
    if (disposed) return
    phase.value = 'ready'
    linkDown.value = false
    downMsg.value = ''
    setPaneStatus('connected')
    await nextTick()
    flushPendingFrames()
    canvasRef.value?.focus()
  } catch (e) {
    if (disposed) return
    const msg = normalizeErrorReason(e)
    if (phase.value === 'ready') {
      linkDown.value = true
      downMsg.value = msg
      setPaneStatus('disconnected')
    } else {
      phase.value = 'error'
      errorMsg.value = msg
      setPaneStatus('error')
    }
  } finally {
    connecting.value = false
  }
}

// ---- 输入发送 ----
function canInput(): boolean {
  return !readOnly.value && phase.value === 'ready' && !linkDown.value
}

function sendPointer(mask: number, x: number, y: number) {
  if (!canInput()) return
  void VncPointer(connId.value, mask, x, y).catch(() => undefined)
}

function sendKey(keysym: number, down: boolean) {
  if (!keysym || !canInput()) return
  void VncKey(connId.value, keysym, down).catch(() => undefined)
}

/** 顺序发送组合键(按下正序 → 抬起逆序) */
async function sendCombo(syms: number[]) {
  if (!canInput()) return
  for (const ks of syms) {
    try {
      await VncKey(connId.value, ks, true)
    } catch {
      return
    }
  }
  for (const ks of [...syms].reverse()) {
    try {
      await VncKey(connId.value, ks, false)
    } catch {
      return
    }
  }
}

// ---- 键盘映射: KeyboardEvent.code → X11 keysym ----
const KEYMAP: Record<string, number> = (() => {
  const m: Record<string, number> = {
    Backquote: 0x60,
    Minus: 0x2d,
    Equal: 0x3d,
    BracketLeft: 0x5b,
    BracketRight: 0x5d,
    Backslash: 0x5c,
    Semicolon: 0x3b,
    Quote: 0x27,
    Comma: 0x2c,
    Period: 0x2e,
    Slash: 0x2f,
    Space: 0x20,
    Enter: 0xff0d,
    Backspace: 0xff08,
    Tab: 0xff09,
    Escape: 0xff1b,
    Insert: 0xff63,
    Delete: 0xffff,
    Home: 0xff50,
    End: 0xff57,
    PageUp: 0xff55,
    PageDown: 0xff56,
    ArrowLeft: 0xff51,
    ArrowUp: 0xff52,
    ArrowRight: 0xff53,
    ArrowDown: 0xff54,
    ShiftLeft: 0xffe1,
    ShiftRight: 0xffe1,
    ControlLeft: 0xffe3,
    ControlRight: 0xffe3,
    AltLeft: 0xffe9,
    AltRight: 0xffe9,
    MetaLeft: 0xffeb,
    MetaRight: 0xffeb,
    CapsLock: 0xffe5,
    NumLock: 0xff7f,
    ScrollLock: 0xff14,
    PrintScreen: 0xff61,
    Pause: 0xff13,
    ContextMenu: 0xff67,
    Numpad0: 0xffb0,
    Numpad1: 0xffb1,
    Numpad2: 0xffb2,
    Numpad3: 0xffb3,
    Numpad4: 0xffb4,
    Numpad5: 0xffb5,
    Numpad6: 0xffb6,
    Numpad7: 0xffb7,
    Numpad8: 0xffb8,
    Numpad9: 0xffb9,
    NumpadMultiply: 0xffaa,
    NumpadAdd: 0xffab,
    NumpadSeparator: 0xffac,
    NumpadSubtract: 0xffad,
    NumpadDecimal: 0xffae,
    NumpadDivide: 0xffaf,
    NumpadEnter: 0xff8d
  }
  for (let i = 0; i < 26; i++) m[`Key${String.fromCharCode(65 + i)}`] = 0x61 + i
  for (let i = 0; i < 10; i++) m[`Digit${i}`] = 0x30 + i
  for (let i = 1; i <= 12; i++) m[`F${i}`] = 0xffbe + (i - 1)
  return m
})()

function keysymFor(e: KeyboardEvent): number {
  const byCode = KEYMAP[e.code]
  if (byCode) return byCode
  // 兜底: 可打印 ASCII 直接取字符码点(IME/非常规按键)
  if (e.key && e.key.length === 1) {
    const cp = e.key.codePointAt(0) || 0
    if (cp >= 0x20 && cp < 0x7f) return cp
  }
  return 0
}

/** 已按下按键: code → keysym(用于失焦释放与抬起配对) */
const pressed = new Map<string, number>()

function onKeyDown(e: KeyboardEvent) {
  if (!canInput()) return
  if (e.isComposing) return
  // 保留浏览器开发者工具快捷键, 便于排查
  if (e.key === 'F12' || (e.ctrlKey && e.shiftKey && (e.code === 'KeyI' || e.code === 'KeyJ'))) return
  const ks = keysymFor(e)
  if (!ks) return
  e.preventDefault()
  e.stopPropagation()
  if (e.repeat) {
    // 模拟自动重复: 先抬起再按下
    sendKey(ks, false)
    sendKey(ks, true)
    return
  }
  pressed.set(e.code, ks)
  sendKey(ks, true)
}

function onKeyUp(e: KeyboardEvent) {
  const ks = pressed.get(e.code) || keysymFor(e)
  if (!ks) return
  if (pressed.has(e.code)) {
    pressed.delete(e.code)
    e.preventDefault()
    sendKey(ks, false)
  }
}

/** 释放所有已按下的键与鼠标按钮(失焦/断线时调用, 防止远端粘键) */
function releaseAllInputs() {
  for (const [code, ks] of pressed) {
    pressed.delete(code)
    if (phase.value === 'ready' && !linkDown.value) {
      void VncKey(connId.value, ks, false).catch(() => undefined)
    }
  }
  if (mouseMask.value !== 0) {
    mouseMask.value = 0
    if (phase.value === 'ready' && !linkDown.value) {
      void VncPointer(connId.value, 0, lastPointer.x, lastPointer.y).catch(() => undefined)
    }
  }
  if (pointerRaf) {
    cancelAnimationFrame(pointerRaf)
    pointerRaf = 0
  }
}

// ---- 鼠标 ----
const mouseMask = ref(0)
const lastPointer = {x: 0, y: 0}
let pointerRaf = 0

function pointerCoords(e: MouseEvent): [number, number] {
  const cv = canvasRef.value
  if (!cv || !remoteW.value || !remoteH.value) return [0, 0]
  const rect = cv.getBoundingClientRect()
  const x = Math.floor(((e.clientX - rect.left) / Math.max(1, rect.width)) * remoteW.value)
  const y = Math.floor(((e.clientY - rect.top) / Math.max(1, rect.height)) * remoteH.value)
  return [
    Math.max(0, Math.min(remoteW.value - 1, x)),
    Math.max(0, Math.min(remoteH.value - 1, y))
  ]
}

function onMouseMove(e: MouseEvent) {
  if (!canInput()) return
  const [x, y] = pointerCoords(e)
  lastPointer.x = x
  lastPointer.y = y
  if (pointerRaf) return
  // 合并到下一帧发送, 避免高频 mousemove 堆积
  pointerRaf = requestAnimationFrame(() => {
    pointerRaf = 0
    sendPointer(mouseMask.value, lastPointer.x, lastPointer.y)
  })
}

function buttonBit(button: number): number {
  if (button === 0) return 1
  if (button === 1) return 2
  if (button === 2) return 4
  return 0
}

function onMouseDown(e: MouseEvent) {
  if (!canInput()) return
  e.preventDefault()
  canvasRef.value?.focus()
  const bit = buttonBit(e.button)
  if (!bit) return
  mouseMask.value |= bit
  const [x, y] = pointerCoords(e)
  lastPointer.x = x
  lastPointer.y = y
  sendPointer(mouseMask.value, x, y)
}

function onMouseUp(e: MouseEvent) {
  const bit = buttonBit(e.button)
  if (!bit) return
  if (mouseMask.value & bit) {
    mouseMask.value &= ~bit
    const [x, y] = pointerCoords(e)
    lastPointer.x = x
    lastPointer.y = y
    sendPointer(mouseMask.value, x, y)
  }
}

function onWheel(e: WheelEvent) {
  if (!canInput()) return
  e.preventDefault()
  if (!e.deltaY) return
  const [x, y] = pointerCoords(e)
  lastPointer.x = x
  lastPointer.y = y
  // bit3 = 滚轮下(按钮5), bit4 = 滚轮上(按钮4); 发送按下+抬起
  const bit = e.deltaY < 0 ? 16 : 8
  sendPointer(mouseMask.value | bit, x, y)
  sendPointer(mouseMask.value, x, y)
}

// ---- 工具栏操作 ----
function onReadOnlyToggle() {
  readOnly.value = !readOnly.value
  if (readOnly.value) releaseAllInputs()
  // 运行时同步到后端(只读时后端也会拒绝鼠标/键盘/剪贴板发送)
  if (phase.value === 'ready' && !linkDown.value) {
    void VncSetReadOnly(connId.value, readOnly.value).catch(() => undefined)
  }
  persistOptions()
}

function onScaleModeChange() {
  persistOptions()
}

function onCustomScaleChange() {
  const n = Number(customScale.value)
  if (!Number.isFinite(n)) customScale.value = 100
  else customScale.value = Math.max(25, Math.min(400, Math.round(n)))
  persistOptions()
}

async function applyEncodingChange() {
  persistOptions()
  if (phase.value !== 'ready' || linkDown.value) return
  try {
    await VncSetEncodings(connId.value, quality.value, compression.value)
  } catch (e) {
    message.warning(`调整画质/压缩失败: ${normalizeErrorReason(e)}`)
  }
}

function onClipboardSyncChange() {
  persistOptions()
}

// ---- 剪贴板面板 ----
const clipOpen = ref(false)
const clipText = ref('')
const clipBusy = ref(false)

async function readLocalClipboard(): Promise<string> {
  try {
    if (!navigator.clipboard?.readText) throw new Error('当前环境不支持读取剪贴板')
    clipText.value = await navigator.clipboard.readText()
    return clipText.value
  } catch (e) {
    message.warning(`读取本机剪贴板失败(${normalizeErrorReason(e)}), 请手动粘贴到文本框`)
    return ''
  }
}

async function sendClipboard() {
  if (readOnly.value) {
    message.warning('只读模式下已禁用剪贴板发送')
    return
  }
  if (phase.value !== 'ready' || linkDown.value) {
    message.warning('连接未就绪')
    return
  }
  const text = clipText.value
  if (!text) {
    message.info('剪贴板内容为空')
    return
  }
  clipBusy.value = true
  try {
    await VncClipboard(connId.value, text)
    message.success('已发送到远端剪贴板')
  } catch (e) {
    message.error(`发送剪贴板失败: ${normalizeErrorReason(e)}`)
  } finally {
    clipBusy.value = false
  }
}

async function syncLocalToRemote() {
  if (readOnly.value) {
    message.warning('只读模式下已禁用剪贴板发送')
    return
  }
  const text = await readLocalClipboard()
  if (!text) return
  if (phase.value !== 'ready' || linkDown.value) {
    message.warning('连接未就绪')
    return
  }
  clipBusy.value = true
  try {
    await VncClipboard(connId.value, text)
    message.success('已将本机剪贴板发送到远端')
  } catch (e) {
    message.error(`发送剪贴板失败: ${normalizeErrorReason(e)}`)
  } finally {
    clipBusy.value = false
  }
}

async function copyRemoteClipboard() {
  if (!remoteClip.value) return
  try {
    if (!navigator.clipboard?.writeText) throw new Error('当前环境不支持写入剪贴板')
    await navigator.clipboard.writeText(remoteClip.value)
    message.success('已复制远端剪贴板内容')
  } catch (e) {
    message.warning(`复制失败(${normalizeErrorReason(e)}), 可在「填入下方」后手动复制`)
  }
}

function pasteRemoteToInput() {
  clipText.value = remoteClip.value
}

// ---- 全屏 ----
const isFullscreen = ref(false)

function onFullscreenChange() {
  isFullscreen.value = !!rootRef.value && document.fullscreenElement === rootRef.value
  if (isFullscreen.value) void nextTick(() => canvasRef.value?.focus())
}

function toggleFullscreen() {
  if (document.fullscreenElement) {
    void document.exitFullscreen().catch(() => undefined)
    return
  }
  const el = rootRef.value
  if (!el) return
  void el.requestFullscreen().catch((e) => message.warning(`进入全屏失败: ${normalizeErrorReason(e)}`))
}

// ---- 生命周期 ----
function onWindowBlur() {
  releaseAllInputs()
}

watch(() => props.active, (v) => {
  if (v && phase.value === 'ready' && !linkDown.value) {
    void nextTick(() => canvasRef.value?.focus())
  }
})

onMounted(() => {
  unsubs.push(
    onVncStatus(onStatus),
    onVncFrame(onFrame),
    onVncClipboard(onRemoteClipboard),
    onVncBell(onBell)
  )
  if (viewportRef.value) {
    viewportSize.w = viewportRef.value.clientWidth
    viewportSize.h = viewportRef.value.clientHeight
    ro = new ResizeObserver((entries) => {
      const r = entries[0]?.contentRect
      if (r) {
        viewportSize.w = r.width
        viewportSize.h = r.height
      }
    })
    ro.observe(viewportRef.value)
  }
  document.addEventListener('fullscreenchange', onFullscreenChange)
  window.addEventListener('mouseup', onMouseUp)
  window.addEventListener('blur', onWindowBlur)
  void connect()
})

onBeforeUnmount(() => {
  disposed = true
  if (saveTimer) window.clearTimeout(saveTimer)
  if (clipFlashTimer) window.clearTimeout(clipFlashTimer)
  if (bellTimer) window.clearTimeout(bellTimer)
  if (pointerRaf) cancelAnimationFrame(pointerRaf)
  for (const off of unsubs) {
    try {
      off()
    } catch {
      // 忽略取消订阅异常
    }
  }
  unsubs.length = 0
  ro?.disconnect()
  ro = null
  document.removeEventListener('fullscreenchange', onFullscreenChange)
  window.removeEventListener('mouseup', onMouseUp)
  window.removeEventListener('blur', onWindowBlur)
  // 关闭标签(或切换视图)时释放后端 VNC 连接, 避免残留
  void VncDisconnect(connId.value).catch(() => undefined)
})
</script>

<template>
  <div ref="rootRef" class="relative flex h-full min-h-0 w-full flex-col bg-[#0A0E13] text-[#D6DEE8]">
    <!-- 顶部工具栏(独立深色风格, 不跟随主题皮肤) -->
    <div class="flex h-9 shrink-0 items-center gap-2 border-b border-white/10 bg-[#111821] px-2 text-[11px]">
      <span class="flex shrink-0 items-center gap-1.5 font-medium text-[#E6EDF5]">
        <Monitor :size="13" class="text-[#FBBF24]"/>
        <span class="max-w-[180px] truncate">{{ session?.name || 'VNC' }}</span>
      </span>
      <span v-if="hostLabel" class="shrink-0 text-[#7D8B9C]">{{ hostLabel }}</span>
      <span
        v-if="phase === 'ready' && remoteW"
        class="shrink-0 rounded bg-white/5 px-1.5 py-0.5 text-[10px] text-[#9FB0C4]"
        :title="desktopName || '远端桌面'"
      >{{ remoteW }}×{{ remoteH }}<template v-if="desktopName"> · {{ desktopName }}</template></span>
      <span v-if="linkDown" class="shrink-0 rounded bg-[#FBBF24]/15 px-1.5 py-0.5 text-[10px] text-[#FBBF24]">已断开</span>
      <span v-else-if="readOnly" class="flex shrink-0 items-center gap-0.5 rounded bg-[#FBBF24]/15 px-1.5 py-0.5 text-[10px] text-[#FBBF24]">
        <Lock :size="10"/>只读
      </span>
      <Bell v-if="bellActive" :size="12" class="shrink-0 animate-pulse text-[#FBBF24]" title="远端响铃"/>

      <div class="ml-auto flex min-w-0 items-center gap-1.5 overflow-x-auto">
        <select
          v-model="scaleMode"
          class="h-6 shrink-0 rounded border border-white/10 bg-[#0B121A] px-1 text-[11px] text-[#C9D6E5] outline-none"
          title="缩放模式"
          @change="onScaleModeChange"
        >
          <option v-for="m in VNC_SCALE_MODES" :key="m.value" :value="m.value">{{ m.label }}</option>
        </select>
        <input
          v-if="scaleMode === 'custom'"
          v-model.number="customScale"
          type="number"
          min="25"
          max="400"
          step="5"
          class="h-6 w-[54px] shrink-0 rounded border border-white/10 bg-[#0B121A] px-1 text-[11px] text-[#C9D6E5] outline-none"
          title="自定义缩放比例(%)"
          @change="onCustomScaleChange"
        />

        <button
          class="tb-btn"
          :class="readOnly ? 'tb-btn-on' : ''"
          :title="readOnly ? '只读模式已开启(点击关闭)' : '开启只读模式(禁止键鼠与剪贴板发送)'"
          @click="onReadOnlyToggle"
        >
          <Lock v-if="readOnly" :size="12"/><Unlock v-else :size="12"/>只读
        </button>

        <label class="flex shrink-0 items-center gap-1 text-[#7D8B9C]">画质
          <select
            v-model.number="quality"
            class="h-6 rounded border border-white/10 bg-[#0B121A] px-1 text-[11px] text-[#C9D6E5] outline-none"
            title="Tight 画质等级(默认=服务端决定; 越低越省流量)"
            @change="applyEncodingChange"
          >
            <option v-for="o in levelOptions(9)" :key="o.value" :value="o.value">{{ o.label }}</option>
          </select>
        </label>
        <label class="flex shrink-0 items-center gap-1 text-[#7D8B9C]">压缩
          <select
            v-model.number="compression"
            class="h-6 rounded border border-white/10 bg-[#0B121A] px-1 text-[11px] text-[#C9D6E5] outline-none"
            title="Tight 压缩等级(默认=服务端决定)"
            @change="applyEncodingChange"
          >
            <option v-for="o in levelOptions(9)" :key="o.value" :value="o.value">{{ o.label }}</option>
          </select>
        </label>

        <button
          class="tb-btn relative"
          :class="clipOpen ? 'tb-btn-on' : ''"
          title="剪贴板面板"
          @click="clipOpen = !clipOpen"
        >
          <Clipboard :size="12"/>剪贴板
          <span v-if="clipFlash" class="absolute -right-0.5 -top-0.5 h-1.5 w-1.5 rounded-full bg-[#FBBF24]"></span>
        </button>

        <button class="tb-btn" title="发送 Ctrl+Alt+Del" @click="sendCombo([0xFFE3, 0xFFE9, 0xFFFF])">Ctrl+Alt+Del</button>
        <button class="tb-btn" title="发送 Ctrl+Alt+Backspace" @click="sendCombo([0xFFE3, 0xFFE9, 0xFF08])">Ctrl+Alt+⌫</button>

        <button class="tb-btn" :title="isFullscreen ? '退出全屏' : '全屏'" @click="toggleFullscreen">
          <Minimize2 v-if="isFullscreen" :size="12"/><Maximize2 v-else :size="12"/>
        </button>
        <button class="tb-btn" title="重新连接" :disabled="connecting" @click="connect">
          <Loader2 v-if="connecting" :size="12" class="animate-spin"/><RefreshCw v-else :size="12"/>
        </button>
      </div>
    </div>

    <!-- 画面区域 -->
    <div ref="viewportRef" class="relative min-h-0 flex-1 overflow-hidden bg-[#05080C]">
      <!-- 已就绪: 画布(可滚动) -->
      <div
        v-if="phase === 'ready'"
        class="h-full w-full overflow-auto"
        @contextmenu.prevent
      >
        <div class="flex min-h-full min-w-full items-center justify-center p-1">
          <div class="shrink-0 bg-black" :style="{width: displayW + 'px', height: displayH + 'px'}">
            <canvas
              ref="canvasRef"
              tabindex="0"
              class="block h-full w-full select-none outline-none"
              style="cursor: default"
              @keydown="onKeyDown"
              @keyup="onKeyUp"
              @blur="releaseAllInputs"
              @mousemove="onMouseMove"
              @mousedown="onMouseDown"
              @wheel.prevent="onWheel"
              @contextmenu.prevent
              @dragstart.prevent
            ></canvas>
          </div>
        </div>
      </div>

      <!-- 首次连接中 -->
      <div
        v-if="phase === 'connecting'"
        class="absolute inset-0 flex flex-col items-center justify-center gap-2.5 p-6 text-center"
      >
        <Loader2 :size="30" class="animate-spin text-[#FBBF24]"/>
        <div class="text-xs text-[#D6DEE8]">正在连接 VNC…</div>
        <div class="flex items-center gap-1 text-[11px] text-[#7D8B9C]">
          <Monitor :size="11"/>{{ session?.name || 'VNC' }}<span v-if="hostLabel"> · {{ hostLabel }}</span>
        </div>
      </div>

      <!-- 首次连接失败: 原位错误面板 + 重试 -->
      <div
        v-else-if="phase === 'error'"
        class="absolute inset-0 flex flex-col items-center justify-center gap-2.5 p-6 text-center"
      >
        <AlertTriangle :size="32" class="text-danger"/>
        <div class="text-xs font-semibold text-[#E6EDF5]">VNC 连接失败</div>
        <div class="flex items-center gap-1 text-[11px] text-[#7D8B9C]">
          <Monitor :size="11"/>{{ session?.name || 'VNC' }}<span v-if="hostLabel"> · {{ hostLabel }}</span>
        </div>
        <div class="max-h-[160px] w-full max-w-[560px] overflow-auto whitespace-pre-wrap break-all rounded border border-danger/40 bg-danger/10 px-2.5 py-1.5 text-left text-[11px] leading-relaxed text-danger">
          {{ errorMsg || '未知错误' }}
        </div>
        <button
          class="mt-1 flex h-7 items-center gap-1 rounded bg-[#FBBF24] px-3 text-xs font-medium text-[#1A1300] hover:opacity-90 disabled:opacity-50"
          :disabled="connecting"
          @click="connect"
        >
          <Loader2 v-if="connecting" :size="12" class="animate-spin"/><RefreshCw v-else :size="12"/>重试连接
        </button>
      </div>

      <!-- 断线覆盖层(已就绪后连接中断, 保留画布内容) -->
      <div
        v-if="phase === 'ready' && linkDown"
        class="absolute inset-0 z-20 flex flex-col items-center justify-center gap-2.5 bg-[#05080C]/85 p-6 text-center backdrop-blur-sm"
      >
        <AlertTriangle :size="30" class="text-[#FBBF24]"/>
        <div class="text-xs font-semibold text-[#E6EDF5]">VNC 连接已断开</div>
        <div class="max-h-[120px] w-full max-w-[520px] overflow-auto whitespace-pre-wrap break-all rounded border border-[#FBBF24]/40 bg-[#FBBF24]/10 px-2.5 py-1.5 text-left text-[11px] leading-relaxed text-[#FBBF24]">
          {{ downMsg || '连接已中断' }}
        </div>
        <button
          class="mt-1 flex h-7 items-center gap-1 rounded bg-[#FBBF24] px-3 text-xs font-medium text-[#1A1300] hover:opacity-90 disabled:opacity-50"
          :disabled="connecting"
          @click="connect"
        >
          <Loader2 v-if="connecting" :size="12" class="animate-spin"/><RefreshCw v-else :size="12"/>重连
        </button>
      </div>

      <!-- 剪贴板面板 -->
      <div
        v-if="clipOpen"
        class="absolute right-2 top-2 z-30 flex w-[300px] max-w-[90%] flex-col gap-2 rounded-md border border-white/10 bg-[#111821] p-2.5 text-[11px] shadow-2xl"
      >
        <div class="flex items-center justify-between">
          <span class="flex items-center gap-1 font-medium text-[#E6EDF5]"><Clipboard :size="12"/>剪贴板</span>
          <button class="text-[#7D8B9C] hover:text-[#E6EDF5]" title="关闭" @click="clipOpen = false">✕</button>
        </div>
        <div>
          <div class="mb-1 flex items-center justify-between text-[10px] text-[#7D8B9C]">
            <span>远端剪贴板</span>
            <span class="flex items-center gap-2">
              <button class="text-[#9FB0C4] hover:text-[#E6EDF5] disabled:opacity-40" :disabled="!remoteClip" @click="copyRemoteClipboard">
                <Copy :size="10" class="mr-0.5 inline"/>复制
              </button>
              <button class="text-[#9FB0C4] hover:text-[#E6EDF5] disabled:opacity-40" :disabled="!remoteClip" @click="pasteRemoteToInput">填入下方</button>
            </span>
          </div>
          <div class="max-h-[72px] min-h-[28px] overflow-auto whitespace-pre-wrap break-all rounded border border-white/10 bg-[#0B121A] px-1.5 py-1 text-[#C9D6E5]">{{ remoteClip || '(空)' }}</div>
        </div>
        <div>
          <div class="mb-1 flex items-center justify-between text-[10px] text-[#7D8B9C]">
            <span>发送到远端</span>
            <button class="flex items-center gap-0.5 text-[#9FB0C4] hover:text-[#E6EDF5]" @click="syncLocalToRemote">
              <Clipboard :size="10"/>同步本机剪贴板
            </button>
          </div>
          <textarea
            v-model="clipText"
            rows="3"
            class="w-full resize-y rounded border border-white/10 bg-[#0B121A] px-1.5 py-1 text-[11px] text-[#C9D6E5] outline-none focus:border-[#FBBF24]/60"
            placeholder="输入或粘贴要发送到远端的文本…"
          ></textarea>
          <div class="mt-1 flex items-center justify-between">
            <label class="flex items-center gap-1 text-[10px] text-[#9FB0C4]" title="远端剪贴板变化时自动写入本机剪贴板">
              <input v-model="clipboardSync" type="checkbox" class="accent-[#FBBF24]" @change="onClipboardSyncChange"/>自动同步远端→本机
            </label>
            <button
              class="flex h-6 items-center gap-1 rounded bg-[#FBBF24] px-2 text-[11px] font-medium text-[#1A1300] hover:opacity-90 disabled:opacity-50"
              :disabled="clipBusy || !clipText"
              @click="sendClipboard"
            >
              <Loader2 v-if="clipBusy" :size="11" class="animate-spin"/><Send v-else :size="11"/>发送
            </button>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
/* 工具栏按钮(独立深色配色, 固定色值不随主题切换) */
.tb-btn {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  height: 24px;
  padding: 0 6px;
  border-radius: 4px;
  border: 1px solid rgba(255, 255, 255, 0.1);
  background: rgba(255, 255, 255, 0.03);
  color: #b7c5d6;
  font-size: 11px;
  white-space: nowrap;
  cursor: pointer;
  transition: background 0.15s, color 0.15s, border-color 0.15s;
}
.tb-btn:hover {
  background: rgba(255, 255, 255, 0.08);
  color: #eef4fb;
}
.tb-btn:disabled {
  opacity: 0.5;
  cursor: default;
}
.tb-btn-on {
  border-color: rgba(251, 191, 36, 0.55);
  background: rgba(251, 191, 36, 0.14);
  color: #fbbf24;
}
</style>
