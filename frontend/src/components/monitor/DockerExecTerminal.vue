<script lang="ts" setup>
/**
 * 容器交互终端(Docker 命令子页签):
 * - 点击「进入容器终端」后由后端在已连接的 SSH 通道上执行 `docker exec -it` 打开 PTY;
 * - xterm.js 负责本地终端渲染: 输出经 docker-exec-data 事件流式写入, 输入经 DockerExecWrite 发送;
 * - 支持窗口尺寸同步、重新连接、断开、清屏; 组件卸载/切换子页签时自动关闭远端会话;
 * - 使用独立终端配色(与 SSH 终端一致, 不跟随应用皮肤)。
 */
import {computed, nextTick, onBeforeUnmount, onMounted, ref, watch} from 'vue'
import {Terminal} from '@xterm/xterm'
import {FitAddon} from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import {Eraser, RotateCw, X} from 'lucide-vue-next'
import {
  DockerExecClose, DockerExecOpen, DockerExecResize, DockerExecWrite,
  onDockerExecData, onDockerExecExit
} from '@/bridge'
import type {DockerStreamDataPayload, DockerStreamExitPayload} from '@/types/events'
import {decodeBase64ToBytes} from '@/types/events'
import {useUiStore} from '@/stores/ui'
import {resolveTerminalTheme} from '@/theme/terminalThemes'
import {stringToBase64} from '@/utils/binary'

const props = defineProps<{
  connId: string
  containerId: string
  shell: string
  containerName?: string
}>()
const emit = defineEmits<{exit: []}>()

const ui = useUiStore()
const host = ref<HTMLDivElement | null>(null)
const status = ref<'idle' | 'connecting' | 'connected' | 'exited' | 'error'>('idle')
const statusText = ref('')
const sessionId = ref('')

let term: Terminal | null = null
let fit: FitAddon | null = null
let ro: ResizeObserver | null = null
let inputSub: {dispose(): void} | null = null
const offs: (() => void)[] = []
/** 打开请求返回前已到达的输出/结束事件(按 sessionId 暂存, 避免丢失首屏提示符) */
const earlyData = new Map<string, Uint8Array[]>()
const earlyExit = new Map<string, DockerStreamExitPayload>()
let disposed = false
/** 连接序号: 快速切换容器/重连时丢弃旧请求的迟到结果 */
let connectSeq = 0

const statusLabel = computed(() => {
  switch (status.value) {
    case 'connecting': return '连接中…'
    case 'connected': return '已连接'
    case 'exited': return '已结束'
    case 'error': return '异常'
    default: return '未连接'
  }
})

const statusClass = computed(() => {
  switch (status.value) {
    case 'connected': return 'bg-success/15 text-success'
    case 'connecting': return 'bg-primary/15 text-primary'
    case 'exited': return 'bg-line/50 text-text-dim'
    case 'error': return 'bg-danger/15 text-danger'
    default: return 'bg-line/50 text-text-dim'
  }
})

/** 终端配色跟随终端主题设置(独立于应用皮肤)。 */
function termTheme() {
  return resolveTerminalTheme(ui.settings?.terminalTheme)
}

/** 创建 xterm 实例并绑定输入/尺寸变化(幂等)。 */
function ensureTerm() {
  if (term || !host.value) return
  term = new Terminal({
    fontFamily: 'Consolas, "Cascadia Mono", "Courier New", monospace',
    fontSize: 13,
    cursorBlink: true,
    scrollback: 5000,
    theme: termTheme().ansi
  })
  fit = new FitAddon()
  term.loadAddon(fit)
  term.open(host.value)
  inputSub = term.onData((d: string) => {
    if (!sessionId.value || status.value !== 'connected') return
    void DockerExecWrite(sessionId.value, stringToBase64(d))
  })
}

/** 适配容器尺寸并同步远端 PTY 行列。 */
function fitNow(syncRemote = true) {
  if (!term || !host.value) return
  const r = host.value.getBoundingClientRect()
  if (r.width < 20 || r.height < 20) return
  try {
    fit?.fit()
  } catch {
    return
  }
  if (syncRemote && sessionId.value && status.value === 'connected') {
    void DockerExecResize(sessionId.value, term.cols, term.rows)
  }
}

function applyExit(p: DockerStreamExitPayload) {
  sessionId.value = ''
  if (p.status === 'closed') {
    status.value = 'exited'
    statusText.value = p.message || '已断开'
  } else if (p.status === 'error') {
    status.value = 'error'
    statusText.value = p.message || '容器终端异常结束'
  } else {
    status.value = 'exited'
    const code = p.exitCode ? `退出码 ${p.exitCode}` : ''
    statusText.value = ['会话已结束', code, p.message].filter(Boolean).join(' · ')
  }
  term?.write(`\r\n\x1b[33m[${statusText.value}]\x1b[0m\r\n`)
  emit('exit')
}

function handleData(p: DockerStreamDataPayload) {
  const bytes = decodeBase64ToBytes(p.data)
  if (p.sessionId === sessionId.value) {
    term?.write(bytes)
    return
  }
  if (status.value === 'connecting') {
    const arr = earlyData.get(p.sessionId) || []
    arr.push(bytes)
    earlyData.set(p.sessionId, arr)
  }
}

function handleExit(p: DockerStreamExitPayload) {
  if (p.sessionId === sessionId.value) {
    applyExit(p)
    return
  }
  if (status.value === 'connecting') earlyExit.set(p.sessionId, p)
}

/** 关闭当前远端终端会话(不清理终端显示)。 */
function closeSession() {
  if (!sessionId.value) return
  const sid = sessionId.value
  sessionId.value = ''
  void DockerExecClose(sid).catch(() => { /* 会话可能已自然结束 */ })
}

/** 断开当前会话并保留终端内容。 */
function disconnect() {
  if (!sessionId.value) return
  closeSession()
  status.value = 'exited'
  statusText.value = '已断开'
  term?.write('\r\n\x1b[33m[已断开]\x1b[0m\r\n')
}

/** 清空本地终端显示与滚动缓冲。 */
function clearTerm() {
  term?.clear()
}

/** 进入容器终端(重建会话): 先关闭旧会话, 再执行 docker exec -it。 */
async function connect() {
  earlyData.clear()
  earlyExit.clear()
  const seq = ++connectSeq
  if (!props.connId || !props.containerId) {
    status.value = 'idle'
    statusText.value = '请先选择目标容器'
    return
  }
  closeSession()
  await nextTick()
  ensureTerm()
  if (!term || seq !== connectSeq) return
  fitNow(false)
  status.value = 'connecting'
  statusText.value = `正在进入 ${props.containerName || props.containerId} (${props.shell})…`
  try {
    const sid = await DockerExecOpen(props.connId, props.containerId, props.shell, term.cols, term.rows)
    if (disposed || seq !== connectSeq || !sid) {
      // 组件已卸载或已发起新的连接请求: 立即清理迟到的会话
      if (sid) void DockerExecClose(sid).catch(() => {})
      return
    }
    sessionId.value = sid
    const ex = earlyExit.get(sid)
    if (ex) {
      earlyExit.delete(sid)
      earlyData.delete(sid)
      status.value = 'connected'
      applyExit(ex)
      return
    }
    status.value = 'connected'
    statusText.value = props.containerName || props.containerId
    const pending = earlyData.get(sid)
    if (pending?.length) {
      for (const b of pending) term.write(b)
      earlyData.delete(sid)
    }
    fitNow(true)
    term.focus()
  } catch (e) {
    if (disposed) return
    status.value = 'error'
    statusText.value = String((e as Error)?.message || e || '进入容器终端失败')
    term.write(`\r\n\x1b[31m[进入容器终端失败] ${statusText.value}\x1b[0m\r\n`)
  }
}

onMounted(async () => {
  offs.push(onDockerExecData(handleData))
  offs.push(onDockerExecExit(handleExit))
  await nextTick()
  ensureTerm()
  if (host.value && typeof ResizeObserver !== 'undefined') {
    ro = new ResizeObserver(() => fitNow(true))
    ro.observe(host.value)
  }
  void connect()
})

watch(() => [props.containerId, props.shell] as const, (v, o) => {
  if (v[0] === o?.[0] && v[1] === o?.[1]) return
  void connect()
})

watch(() => ui.settings?.terminalTheme, () => {
  if (term) term.options.theme = termTheme().ansi
})

onBeforeUnmount(() => {
  disposed = true
  for (const off of offs) off()
  offs.length = 0
  ro?.disconnect()
  ro = null
  closeSession()
  inputSub?.dispose()
  inputSub = null
  term?.dispose()
  term = null
  fit = null
  earlyData.clear()
  earlyExit.clear()
})
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <!-- 顶部状态与操作 -->
    <div class="mb-1.5 flex shrink-0 flex-wrap items-center gap-1.5 text-[10px] text-text-dim">
      <span>容器</span>
      <span class="max-w-[200px] truncate font-semibold text-text-main" :title="props.containerId">{{ props.containerName || props.containerId }}</span>
      <span class="rounded px-1" :class="statusClass">{{ statusLabel }}</span>
      <span v-if="statusText" class="max-w-[360px] truncate" :title="statusText">{{ statusText }}</span>
      <div class="ml-auto flex items-center gap-1">
        <button
          class="flex items-center gap-0.5 rounded border border-primary/50 bg-primary/15 px-1.5 py-0.5 text-[10px] text-primary hover:bg-primary/25 disabled:opacity-40"
          :disabled="status === 'connecting'"
          title="重新进入容器终端(docker exec -it)"
          @click="connect"
        ><RotateCw :size="10" :class="status === 'connecting' ? 'animate-spin' : ''"/> 重新连接</button>
        <button
          class="flex items-center gap-0.5 rounded border border-line px-1.5 py-0.5 text-[10px] text-text-sub hover:bg-white/5 hover:text-text-main disabled:opacity-40"
          :disabled="!sessionId"
          title="断开当前容器终端会话"
          @click="disconnect"
        ><X :size="10"/> 断开</button>
        <button
          class="flex items-center gap-0.5 rounded border border-line px-1.5 py-0.5 text-[10px] text-text-sub hover:bg-white/5 hover:text-text-main"
          title="清空本地终端的显示与滚动缓冲"
          @click="clearTerm"
        ><Eraser :size="10"/> 清屏</button>
      </div>
    </div>

    <!-- 终端显示区 -->
    <div
      ref="host"
      class="min-h-0 flex-1 overflow-hidden rounded border border-line bg-canvas p-1"
    />

    <div class="mt-1 shrink-0 truncate text-[10px] text-text-dim">
      等效命令: <span class="font-mono">docker exec -it -e TERM=xterm-256color '{{ props.containerId }}' '{{ props.shell }}'</span>
      · 关闭本页签/弹窗会自动结束容器终端会话
    </div>
  </div>
</template>
