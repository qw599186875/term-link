<script lang="ts" setup>
import {computed, nextTick, onBeforeUnmount, onMounted, ref, watch} from 'vue'
import {Terminal} from '@xterm/xterm'
import {FitAddon} from '@xterm/addon-fit'
import {WebLinksAddon} from '@xterm/addon-web-links'
import {WebglAddon} from '@xterm/addon-webgl'
import '@xterm/xterm/css/xterm.css'
import {NButton, NInput, NModal, useMessage} from 'naive-ui'
import {Activity, LoaderCircle, PlugZap, Save, X} from 'lucide-vue-next'
import {useSessionStore} from '@/stores/session'
import {useTabStore} from '@/stores/tab'
import {useMacroStore} from '@/stores/macro'
import {useMonitorStore} from '@/stores/monitor'
import type {TabPane} from '@/stores/tab'
import {getTarget} from '@/utils/transient'
import {dropSessionConn, setSessionConn} from '@/utils/sessionConn'
import {
  LocalTermClose, LocalTermResize, LocalTermSpawn, LocalTermWrite,
  PickSaveFile, SaveTextFile,
  SshAuthRespond, SshConnect, SshDisconnect, SshOpenShell, SshResize, SshWrite,
  SerialClose, SerialConnect, SerialWrite,
  TelnetClose, TelnetConnect, TelnetWrite,
  onLocalTermData, onSerialData, onSshAuthRequest, onSshData, onSshShellReady,
  onSshStatus, onTelnetData
} from '@/bridge'
import {buildSSHRequest} from '@/utils/sshreq'
import {useLoginScripts} from '@/composables/useLoginScripts'
import type {AuthInfoPayload} from '@/types/events'
import SshSidePanel from '@/components/sidebar/SshSidePanel.vue'
import MiniMonitorBar from '@/components/monitor/MiniMonitorBar.vue'
import MonitorDetailDialog from '@/components/monitor/MonitorDetailDialog.vue'

const props = defineProps<{pane: TabPane; active: boolean}>()

const sessionStore = useSessionStore()
const tabStore = useTabStore()
const macroRec = useMacroStore()
const monitorStore = useMonitorStore()
const message = useMessage()
const {runLoginScripts} = useLoginScripts()

const host = ref<HTMLDivElement | null>(null)
const state = ref<'connecting' | 'connected' | 'disconnected' | 'error'>('connecting')
const errText = ref('')
const authOpen = ref(false)
const authReq = ref<AuthInfoPayload | null>(null)
const authAnswers = ref<string[]>([])

let term: Terminal | null = null
let fit: FitAddon
let disposed = false
let shellOpened = false
const offs: (() => void)[] = []

const connId = props.pane.id
const groupId = props.pane.sessionId || connId

const encoder = new TextEncoder()

function engine(): 'ssh' | 'telnet' | 'serial' | 'local' {
  if (props.pane.kind === 'local') return 'local'
  if (props.pane.protocol === 'telnet') return 'telnet'
  if (props.pane.protocol === 'serial') return 'serial'
  return 'ssh'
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
  const data: number[] = Array.from(encoder.encode(d))
  if (engine() === 'local') void LocalTermWrite(connId, data)
  else if (engine() === 'telnet') void TelnetWrite(connId, data)
  else if (engine() === 'serial') void SerialWrite(connId, data)
  else void SshWrite(connId, data)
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
    authMethod: 'password',
    privateKey: '',
    passphrase: ''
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
    await LocalTermSpawn(connId, {shell: props.pane.shell || 'cmd', distro: props.pane.distro, cols, rows})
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
    errText.value = '无法解析连接目标(会话不存在)'
    patchStatus('error')
    return
  }
  await SshConnect(connId, groupId, req)
}

function subscribe() {
  if (engine() === 'local') {
    offs.push(onLocalTermData((p) => {
      if (p.terminalId === connId) writeToTerm(p.data)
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
    if (p.connectionId === connId) void runLoginScripts(props.pane, groupId)
  }))
  offs.push(onSshStatus((p) => {
    if (p.connectionId !== connId) return
    if (p.status === 'connected') {
      state.value = 'connected'
      patchStatus('connected')
      setSessionConn(groupId, connId)
      const d = currentDim()
      if (!shellOpened) {
        shellOpened = true
        void SshOpenShell(connId, d.cols, d.rows)
      }
    } else if (p.status === 'error') {
      state.value = 'error'
      errText.value = p.message || '连接失败'
      patchStatus('error')
    } else if (p.status === 'disconnected') {
      state.value = 'disconnected'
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

/* ---- 键盘快捷键 / 跨组件自动重连事件 ---- */
function closeTab() {
  const k = tabStore.tabs.find((t) => t.panes.some((p) => p.id === connId))?.key || ''
  if (k) tabStore.closeTab(k)
}

/** 保存 xterm scrollback 全部文本到本地文件(停止态 S 键/按钮共用)。 */
async function saveOutput() {
  const buf = term?.buffer.active
  if (!buf) return
  const lines: string[] = []
  for (let i = 0; i < buf.length; i++) {
    lines.push(buf.getLine(i)?.translateToString(true) || '')
  }
  const text = lines.join('\n')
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

function onKeyDown(ev: KeyboardEvent) {
  // 停止态: R 重连, S 保存输出, Enter 关闭标签 (避免与正常输入冲突)
  if (state.value !== 'error' && state.value !== 'disconnected') return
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
  errText.value = ''
  void start()
}

/* ---- 会话监控(仅 SSH 连接可开启, 默认关闭) ---- */
const detailOpen = ref(false)
const isSshSession = computed(() => engine() === 'ssh' && props.pane.kind === 'session')
const isConnected = computed(() => state.value === 'connected')
const monitorEntry = computed(() => monitorStore.states[connId])
const monitorOn = computed(() => !!monitorEntry.value?.enabled)
const canStartMonitor = computed(() => isSshSession.value && isConnected.value)

/** 开启监控: 初始化采样槽并立即采样(前台时)。 */
function enableMonitor() {
  monitorStore.openMonitor(connId, groupId)
  monitorStore.setEnabled(connId, true)
  monitorStore.setVisible(connId, props.active)
}

/** 关闭监控并收起详情(断开由 watch 统一停止)。 */
function disableMonitor() {
  monitorStore.setEnabled(connId, false)
  detailOpen.value = false
}

watch(
  () => state.value,
  (s) => {
    if (engine() !== 'ssh') return
    if (s === 'connected') {
      // 建立采样槽(不自动开启), 恢复可见性状态
      monitorStore.openMonitor(connId, groupId)
      monitorStore.setVisible(connId, props.active)
    } else {
      // 断开/失败: 停止轮询并释放, 收起详情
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

onMounted(async () => {
  term = new Terminal({
    cursorBlink: true,
    fontFamily: "'Cascadia Mono','Consolas','Courier New',monospace",
    fontSize: 13,
    lineHeight: 1.1,
    scrollback: 8000,
    convertEol: false,
    theme: {
      background: '#070A0E',
      foreground: '#DCE3EF',
      cursor: '#2DD4BF',
      selectionBackground: '#3D8BFF55'
    }
  })
  fit = new FitAddon()
  term.loadAddon(fit)
  term.loadAddon(new WebLinksAddon())
  try {
    const gl = new WebglAddon()
    term.loadAddon(gl)
  } catch {
    /* WebGL 不可用则自动回退 canvas */
  }
  term.open(host.value!)
  fitNow()
  subscribe()
  term.onData(sendInput)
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
  void shutdown()
  term?.dispose()
  term = null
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
  <div class="relative flex h-full w-full flex-col overflow-hidden bg-[#070A0E]">
    <div class="relative flex min-h-0 flex-1 flex-row overflow-hidden">
      <!-- 终端主体 -->
      <div class="relative min-w-0 flex-1">
        <div ref="host" class="absolute inset-0"/>
        <!-- 监控开关(SSH 已连接时右上角常驻, 点击在 开/关 间切换) -->
        <button
          v-if="canStartMonitor"
          class="absolute right-2 top-2 z-20 flex items-center gap-1 rounded-full border px-2 py-0.5 text-[10px] shadow transition"
          :class="monitorOn
            ? 'border-primary/70 bg-primary/25 text-primary hover:bg-danger/20 hover:text-danger'
            : 'border-primary/40 bg-primary/15 text-primary hover:bg-primary/25'"
          :title="monitorOn ? '关闭会话监控' : '开启会话监控(每 3s 采集, 简版条显示在底部)'"
          @click="monitorOn ? disableMonitor() : enableMonitor()"
        >
          <Activity :size="11"/> {{ monitorOn ? '监控中' : '监控' }}
        </button>
      <!-- 连接中遮罩 -->
      <div
        v-if="state === 'connecting'"
        class="pointer-events-none absolute inset-0 flex flex-col items-center justify-center gap-2 bg-black/40"
      >
        <LoaderCircle :size="26" class="tl-spin text-primary"/>
        <div class="text-xs text-text-sub">正在连接 {{ pane.title }} …</div>
      </div>
      <!-- 停止态遮罩: MobaXterm 风格提示 + 快捷键 -->
      <div
        v-else-if="state === 'error' || state === 'disconnected'"
        class="absolute inset-0 flex flex-col items-center justify-center gap-2.5 bg-black/70"
      >
        <div class="flex items-center gap-2">
          <span class="h-2 w-2 rounded-full bg-danger"/>
          <span class="text-[15px] font-semibold text-text-main">会话已停止</span>
        </div>
        <div class="max-w-[80%] truncate text-xs text-text-sub">
          {{ state === 'error' ? (errText || '连接失败') : '连接已断开' }}
        </div>
        <div class="flex flex-col items-center gap-0.5 text-[11px] text-text-dim">
          <span>按 <kbd class="rounded border border-line bg-white/5 px-1">回车</kbd> 退出选项卡</span>
          <span>按 <kbd class="rounded border border-line bg-white/5 px-1">R</kbd> 重启会话</span>
          <span>按 <kbd class="rounded border border-line bg-white/5 px-1">S</kbd> 将终端输出保存到文件</span>
        </div>
        <div class="mt-1 flex gap-2">
          <button
            class="flex items-center gap-1.5 rounded-md bg-primary px-3 py-1.5 text-xs text-white hover:bg-primary/85"
            @click="retry"
          >
            <PlugZap :size="13"/> 重新连接
          </button>
          <button
            class="flex items-center gap-1.5 rounded-md border border-line bg-white/5 px-3 py-1.5 text-xs text-text-sub hover:text-text-main"
            @click="saveOutput"
          >
            <Save :size="13"/> 保存输出
          </button>
          <button
            class="flex items-center gap-1.5 rounded-md border border-line bg-white/5 px-3 py-1.5 text-xs text-text-sub hover:text-text-main"
            @click="closeTab"
          >
            <X :size="13"/> 关闭
          </button>
        </div>
      </div>
    </div>

      <!-- 右侧分栏(SFTP/AI) — 仅 SSH 显示 -->
      <SshSidePanel v-if="engine() === 'ssh'" :session-id="groupId"/>
    </div>

    <!-- 底部简版监控条(仅 SSH 开启后显示) -->
    <MiniMonitorBar
      v-if="monitorOn && monitorEntry"
      :conn-id="connId"
      :label="pane.title"
      @detail="detailOpen = true"
      @close="disableMonitor"
    />

    <!-- 监控详情(点底部条打开; 也可从「工具→远程监控」入口打开选择模式) -->
    <MonitorDetailDialog v-model:show="detailOpen" :conn-id="connId" :session-id="groupId" :title="pane.title"/>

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