<script lang="ts" setup>
import {nextTick, onBeforeUnmount, onMounted, ref, watch} from 'vue'
import {Terminal} from '@xterm/xterm'
import {FitAddon} from '@xterm/addon-fit'
import {WebLinksAddon} from '@xterm/addon-web-links'
import {WebglAddon} from '@xterm/addon-webgl'
import '@xterm/xterm/css/xterm.css'
import {NButton, NInput, NModal} from 'naive-ui'
import {LoaderCircle, PlugZap, X} from 'lucide-vue-next'
import {useSessionStore} from '@/stores/session'
import {useTabStore} from '@/stores/tab'
import {useMacroStore} from '@/stores/macro'
import {useUiStore} from '@/stores/ui'
import {resolveClientVersion} from '@/utils/fingerprint'
import type {TabPane} from '@/stores/tab'
import {getTarget} from '@/utils/transient'
import {dropSessionConn, setSessionConn} from '@/utils/sessionConn'
import {
  LocalTermClose, LocalTermResize, LocalTermSpawn, LocalTermWrite,
  SshAuthRespond, SshConnect, SshDisconnect, SshOpenShell, SshResize, SshWrite,
  SerialClose, SerialConnect, SerialWrite,
  TelnetClose, TelnetConnect, TelnetWrite,
  onLocalTermData, onSerialData, onSshAuthRequest, onSshData, onSshStatus,
  onTelnetData
} from '@/bridge'
import type {AuthInfoPayload} from '@/types/events'
import SshSidePanel from '@/components/sidebar/SshSidePanel.vue'

const props = defineProps<{pane: TabPane; active: boolean}>()

const sessionStore = useSessionStore()
const tabStore = useTabStore()
const macroRec = useMacroStore()
const uiStore = useUiStore()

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
  const t = getTarget(groupId)
  const base = s ?? (t ? {
    host: t.host, port: t.port, username: t.username, password: t.password || '',
    authMethod: 'password', privateKey: '', passphrase: ''
  } : null)
  if (!base) return null
  return {
    host: base.host,
    port: base.port,
    username: base.username,
    authMethod: s?.authMethod || base.authMethod || 'password',
    password: s?.password || base.password || '',
    privateKey: s?.privateKey || '',
    passphrase: s?.passphrase || '',
    timeoutSecs: 15,
    keepAliveSecs: s?.keepAliveInterval || 30,
    clientVersion: resolveClientVersion(uiStore.settings),
    proxySessionId: s?.proxySessionId || ''
  }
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

function retry() {
  shellOpened = false
  state.value = 'connecting'
  errText.value = ''
  void start()
}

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
  await start()
})

onBeforeUnmount(() => {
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
  <div class="relative flex h-full w-full overflow-hidden bg-[#070A0E]">
    <!-- 终端主体 -->
    <div class="relative min-w-0 flex-1">
      <div ref="host" class="absolute inset-0"/>
      <!-- 连接中遮罩 -->
      <div
        v-if="state === 'connecting'"
        class="pointer-events-none absolute inset-0 flex flex-col items-center justify-center gap-2 bg-black/40"
      >
        <LoaderCircle :size="26" class="tl-spin text-primary"/>
        <div class="text-xs text-text-sub">正在连接 {{ pane.title }} …</div>
      </div>
      <!-- 错误遮罩 -->
      <div
        v-else-if="state === 'error' || state === 'disconnected'"
        class="absolute inset-0 flex flex-col items-center justify-center gap-3 bg-black/60"
      >
        <div class="text-sm" :class="state === 'error' ? 'text-danger' : 'text-warn'">
          {{ state === 'error' ? (errText || '连接失败') : '连接已断开' }}
        </div>
        <div class="flex gap-2">
          <button
            class="flex items-center gap-1.5 rounded-md bg-primary px-3 py-1.5 text-xs text-white hover:bg-primary/85"
            @click="retry"
          >
            <PlugZap :size="13"/> 重新连接
          </button>
          <button
            class="flex items-center gap-1.5 rounded-md border border-line bg-white/5 px-3 py-1.5 text-xs text-text-sub hover:text-text-main"
            @click="tabStore.closeTab(tabStore.tabs.find(t => t.panes.some(p => p.id === pane.id))?.key || '')"
          >
            <X :size="13"/> 关闭
          </button>
        </div>
      </div>
    </div>

    <!-- 右侧分栏(SFTP/AI) — 仅当 SSH 且已建立连接或串口本地终端时显示 -->
    <SshSidePanel v-if="engine() === 'ssh'" :session-id="groupId"/>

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