<script lang="ts" setup>
// ZeroMQ 专用工作台: 本地端点管理(随会话 Extra 持久化)、多帧发送/REQ 请求应答、订阅接收(SUB/PULL/DEALER/PAIR/REP)。
import {computed, onBeforeUnmount, onMounted, reactive, ref} from 'vue'
import {NButton, NInput, NSelect, NSwitch, useMessage} from 'naive-ui'
import {Activity, Copy, Download, Pencil, Plus, RefreshCw, SendHorizontal, Trash2, X} from 'lucide-vue-next'
import ConfirmDialog from '@/components/data/common/ConfirmDialog.vue'
import ModalFrame from '@/components/common/ModalFrame.vue'
import {model} from '@/bridge/models'
import type {MqMessagePayload} from '@/types/events'
import {
  ClipboardSetText, MqClearMessages, MqMessages, MqStartSubscribe, MqStopSubscription, MqSubscriptions,
  MqZmqDeleteEndpoint, MqZmqEndpoints, MqZmqSaveEndpoint, MqZmqSend, onMqMessage, PickSaveFile, SaveTextFile
} from '@/bridge'

const props = defineProps<{
  connectionId: string
  sessionId: string
  connected: boolean
  active: boolean
}>()

const message = useMessage()

const ALL_MODES = ['pub', 'sub', 'push', 'pull', 'req', 'rep', 'dealer', 'router', 'pair']
const SEND_MODES = ['pub', 'push', 'dealer', 'pair', 'req', 'router']
const RECV_MODES = ['sub', 'pull', 'dealer', 'pair', 'rep', 'router']
const modeOptions = [
  {label: 'PUB 发布', value: 'pub'},
  {label: 'SUB 订阅', value: 'sub'},
  {label: 'PUSH 推送', value: 'push'},
  {label: 'PULL 拉取', value: 'pull'},
  {label: 'REQ 请求', value: 'req'},
  {label: 'REP 应答', value: 'rep'},
  {label: 'DEALER 异步请求', value: 'dealer'},
  {label: 'ROUTER 路由', value: 'router'},
  {label: 'PAIR 点对点', value: 'pair'}
]

const numInputClass = 'h-7 w-full rounded border border-line bg-canvas px-2 text-[12px] text-text-main outline-none placeholder:text-text-dim focus:border-primary/50'

function errText(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
}
function fmtTime(ts?: string): string {
  if (!ts) return '-'
  const t = ts.replace('T', ' ')
  return t.length > 23 ? t.slice(0, 23) : t
}
function fmtBytes(n?: number): string {
  if (!n || n < 0) return '0 B'
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${(n / 1024 / 1024).toFixed(1)} MB`
}

function utf8Len(s: string): number {
  return new TextEncoder().encode(s).length
}

/* ---------------- 端点管理 ---------------- */

const endpoints = ref<model.MqZmqEndpoint[]>([])
const endpointsLoading = ref(false)
const selectedEpName = ref('')
const selectedEp = computed(() => endpoints.value.find((e) => e.name === selectedEpName.value) || null)

const sendCapable = computed(() => endpoints.value.filter((e) => SEND_MODES.includes((e.mode || '').toLowerCase())))
const recvCapable = computed(() => endpoints.value.filter((e) => RECV_MODES.includes((e.mode || '').toLowerCase())))

async function loadEndpoints(silent = false) {
  if (!props.connected) return
  endpointsLoading.value = true
  try {
    const list = await MqZmqEndpoints(props.connectionId)
    endpoints.value = list || []
    if (selectedEpName.value && !endpoints.value.some((e) => e.name === selectedEpName.value)) {
      selectedEpName.value = ''
    }
    if (!sendForm.endpoint || !sendCapable.value.some((e) => e.name === sendForm.endpoint)) {
      sendForm.endpoint = sendCapable.value[0]?.name || ''
    }
    if (!recvForm.endpoint || !recvCapable.value.some((e) => e.name === recvForm.endpoint)) {
      recvForm.endpoint = recvCapable.value[0]?.name || ''
    }
  } catch (e) {
    if (!silent) message.warning('加载端点失败: ' + errText(e))
  } finally {
    endpointsLoading.value = false
  }
}

const epDialog = reactive({
  show: false,
  dialogMode: 'create' as 'create' | 'update',
  name: '',
  endpoint: '',
  mode: 'pub',
  bind: false
})
const epSaving = ref(false)

function openCreateEp() {
  epDialog.dialogMode = 'create'
  epDialog.name = ''
  epDialog.endpoint = 'tcp://127.0.0.1:5555'
  epDialog.mode = 'pub'
  epDialog.bind = false
  epDialog.show = true
}

function openEditEp() {
  const ep = selectedEp.value
  if (!ep) return
  epDialog.dialogMode = 'update'
  epDialog.name = ep.name
  epDialog.endpoint = ep.endpoint
  epDialog.mode = (ep.mode || 'pub').toLowerCase()
  epDialog.bind = !!ep.bind
  epDialog.show = true
}

async function submitEp() {
  const name = epDialog.name.trim()
  const endpoint = epDialog.endpoint.trim()
  if (!name) {
    message.warning('请输入端点名称')
    return
  }
  if (!endpoint) {
    message.warning('请输入端点地址')
    return
  }
  if (!endpoint.startsWith('tcp://') && !endpoint.startsWith('ipc://') && !endpoint.startsWith('inproc://')) {
    message.warning('端点地址需以 tcp://、ipc:// 或 inproc:// 开头')
    return
  }
  if (!ALL_MODES.includes(epDialog.mode)) {
    message.warning('不支持的 ZeroMQ 模式')
    return
  }
  epSaving.value = true
  try {
    await MqZmqSaveEndpoint(
      props.connectionId,
      props.sessionId,
      new model.MqZmqEndpoint({name, endpoint, mode: epDialog.mode, bind: epDialog.bind})
    )
    message.success(epDialog.dialogMode === 'create' ? `端点「${name}」已添加` : `端点「${name}」已保存`)
    if (!props.sessionId) message.warning('当前会话未保存，端点仅本次运行有效')
    epDialog.show = false
    await loadEndpoints(true)
    selectedEpName.value = name
  } catch (e) {
    message.error(errText(e))
  } finally {
    epSaving.value = false
  }
}

const epDeleteConfirm = reactive({show: false, target: null as model.MqZmqEndpoint | null, busy: false})
function requestDeleteEp() {
  if (!selectedEp.value) return
  epDeleteConfirm.target = selectedEp.value
  epDeleteConfirm.show = true
}
async function doDeleteEp() {
  const ep = epDeleteConfirm.target
  if (!ep) return
  epDeleteConfirm.busy = true
  try {
    await MqZmqDeleteEndpoint(props.connectionId, props.sessionId, ep.name)
    message.success(`端点「${ep.name}」已删除`)
    epDeleteConfirm.show = false
    await loadEndpoints(true)
  } catch (e) {
    message.error(errText(e))
  } finally {
    epDeleteConfirm.busy = false
  }
}

/* ---------------- 发送/请求应答 ---------------- */

const activeTab = ref<'send' | 'subscribe'>('send')
const sendForm = reactive({
  endpoint: '',
  frames: [''] as string[],
  timeoutMs: 0
})
const sending = ref(false)
const sendResult = ref<model.MqZmqSendResult | null>(null)
const sendError = ref('')
const pendingSend = reactive({
  show: false,
  endpoint: '',
  frames: [] as string[],
  timeoutMs: 0
})
const sendEndpoint = computed(() => endpoints.value.find((e) => e.name === sendForm.endpoint) || null)
const sendMode = computed(() => (sendEndpoint.value?.mode || '').toLowerCase())

function addFrame() {
  sendForm.frames.push('')
}
function removeFrame(idx: number) {
  if (sendForm.frames.length <= 1) {
    sendForm.frames[0] = ''
    return
  }
  sendForm.frames.splice(idx, 1)
}

function requestSend() {
  if (!sendForm.endpoint) {
    message.warning('请先选择发送型端点(若无请在左侧新建)')
    return
  }
  const ep = sendEndpoint.value
  if (!ep) {
    message.warning('所选端点不存在')
    return
  }
  const timeout = Number(sendForm.timeoutMs)
  if (!Number.isFinite(timeout) || timeout < 0 || timeout > 600000) {
    message.warning('超时需在 0-600000 ms 之间(0 表示默认)')
    return
  }
  const frames = sendForm.frames.length > 0 ? [...sendForm.frames] : ['']
  pendingSend.endpoint = ep.name
  pendingSend.frames = frames
  pendingSend.timeoutMs = timeout > 0 ? Math.trunc(timeout) : 0
  pendingSend.show = true
}

async function doSend() {
  pendingSend.show = false
  sending.value = true
  sendError.value = ''
  sendResult.value = null
  try {
    const res = await MqZmqSend(
      props.connectionId,
      new model.MqZmqSendRequest({
        endpoint: pendingSend.endpoint,
        frames: pendingSend.frames,
        timeoutMs: pendingSend.timeoutMs > 0 ? pendingSend.timeoutMs : undefined
      })
    )
    sendResult.value = res
    message.success('已发送')
  } catch (e) {
    sendError.value = errText(e)
    message.error('发送失败: ' + sendError.value)
  } finally {
    sending.value = false
  }
}

/* ---------------- 订阅接收 ---------------- */

const recvForm = reactive({
  endpoint: '',
  filter: '',
  maxBuffer: 200
})
const recvEndpoint = computed(() => endpoints.value.find((e) => e.name === recvForm.endpoint) || null)
const recvMode = computed(() => (recvEndpoint.value?.mode || '').toLowerCase())

const subscriptions = ref<model.MqSubscriptionInfo[]>([])
const selectedSubId = ref('')
const currentSub = computed(() => subscriptions.value.find((s) => s.subscriptionId === selectedSubId.value) || null)
const messages = ref<MqMessagePayload[]>([])
const displayMessages = computed(() => [...messages.value].reverse())
const selectedMsgId = ref('')
const currentMsg = computed(() => messages.value.find((m) => m.id === selectedMsgId.value) || null)
const startingSub = ref(false)

async function loadSubscriptions(silent = true) {
  if (!props.connected) return
  try {
    const list = await MqSubscriptions(props.connectionId)
    subscriptions.value = list || []
    if (selectedSubId.value && !subscriptions.value.some((s) => s.subscriptionId === selectedSubId.value)) {
      selectedSubId.value = ''
      messages.value = []
      selectedMsgId.value = ''
    }
  } catch (e) {
    if (!silent) message.warning(errText(e))
  }
}

async function loadSubMessages(subId: string) {
  if (!subId) return
  try {
    const list = await MqMessages(props.connectionId, subId)
    if (selectedSubId.value === subId) {
      messages.value = (list || []).map((m) => ({...m})) as MqMessagePayload[]
    }
  } catch (e) {
    message.warning('读取订阅消息失败: ' + errText(e))
  }
}

function selectSubscription(sub: model.MqSubscriptionInfo) {
  selectedSubId.value = sub.subscriptionId
  selectedMsgId.value = ''
  messages.value = []
  void loadSubMessages(sub.subscriptionId)
}

async function startRecv() {
  if (!recvForm.endpoint) {
    message.warning('请先选择接收型端点(SUB/PULL/DEALER/PAIR/REP/ROUTER)')
    return
  }
  const mb = Number(recvForm.maxBuffer)
  if (!Number.isInteger(mb) || mb < 1 || mb > 2000) {
    message.warning('消息缓冲上限需为 1-2000 的整数')
    return
  }
  const ep = recvEndpoint.value
  if (!ep) {
    message.warning('所选端点不存在')
    return
  }
  const mode = (ep.mode || '').toLowerCase()
  let filter = ''
  if (mode === 'sub' || mode === 'rep') filter = recvForm.filter
  startingSub.value = true
  try {
    const handle = await MqStartSubscribe(
      props.connectionId,
      new model.MqSubscribeRequest({
        target: ep.name,
        mode,
        autoAck: true,
        filter,
        partition: -1,
        maxBuffer: Math.trunc(mb)
      })
    )
    message.success('订阅已启动')
    await loadSubscriptions()
    if (handle) {
      const sub = subscriptions.value.find((s) => s.subscriptionId === handle.subscriptionId)
        || new model.MqSubscriptionInfo({
          subscriptionId: handle.subscriptionId,
          target: handle.target,
          mode: handle.mode,
          active: true,
          received: 0,
          buffered: 0,
          startedAt: handle.startedAt
        })
      if (!subscriptions.value.some((s) => s.subscriptionId === sub.subscriptionId)) {
        subscriptions.value = [sub, ...subscriptions.value]
      }
      selectSubscription(sub)
    }
  } catch (e) {
    message.error('启动订阅失败: ' + errText(e))
  } finally {
    startingSub.value = false
  }
}

const stopConfirm = reactive({show: false, sub: null as model.MqSubscriptionInfo | null, busy: false})
function requestStopSub(sub: model.MqSubscriptionInfo) {
  stopConfirm.sub = sub
  stopConfirm.show = true
}
async function doStopSub() {
  const sub = stopConfirm.sub
  if (!sub) return
  stopConfirm.busy = true
  try {
    await MqStopSubscription(props.connectionId, sub.subscriptionId)
    message.success(`订阅「${sub.target}」已停止`)
    stopConfirm.show = false
    if (selectedSubId.value === sub.subscriptionId) {
      selectedSubId.value = ''
      messages.value = []
      selectedMsgId.value = ''
    }
    await loadSubscriptions()
  } catch (e) {
    message.error(errText(e))
  } finally {
    stopConfirm.busy = false
  }
}

const clearConfirm = reactive({show: false, busy: false})
function requestClear() {
  if (!selectedSubId.value) return
  clearConfirm.show = true
}
async function doClear() {
  const subId = selectedSubId.value
  if (!subId) return
  clearConfirm.busy = true
  try {
    await MqClearMessages(props.connectionId, subId)
    messages.value = []
    selectedMsgId.value = ''
    clearConfirm.show = false
    await loadSubscriptions()
  } catch (e) {
    message.error(errText(e))
  } finally {
    clearConfirm.busy = false
  }
}

let offMq: (() => void) | null = null
function onIncoming(p: MqMessagePayload) {
  if (!p || p.connectionId !== props.connectionId) return
  const sid = p.subscriptionId || ''
  if (!sid) return
  const sub = subscriptions.value.find((s) => s.subscriptionId === sid)
  if (sub) {
    sub.received = (sub.received || 0) + 1
    sub.buffered = Math.min(sub.maxBuffer || 200, (sub.buffered || 0) + 1)
  }
  if (sid !== selectedSubId.value) return
  const next = [...messages.value, p]
  messages.value = next.length > 2000 ? next.slice(next.length - 2000) : next
}

function frameText(m: MqMessagePayload): string {
  if (m.frames && m.frames.length) return m.frames.join('\n')
  return m.body || ''
}
function previewFrames(m: MqMessagePayload): string {
  const frames = m.frames && m.frames.length ? m.frames : [m.body || '']
  const s = frames.map((f) => (f || '').replace(/\s+/g, ' ')).join(' | ')
  return s.length > 120 ? s.slice(0, 120) + '…' : s || '(空帧)'
}

async function copyMsg(msg: MqMessagePayload) {
  try {
    await ClipboardSetText(frameText(msg))
    message.success('帧数据已复制')
  } catch (e) {
    message.error('复制失败: ' + errText(e))
  }
}
async function downloadMsg(msg: MqMessagePayload) {
  try {
    const path = await PickSaveFile('保存 ZeroMQ 消息帧', `zmq-message-${Date.now()}.txt`)
    if (!path) return
    await SaveTextFile(path, frameText(msg))
    message.success('帧数据已保存')
  } catch (e) {
    message.error('保存失败: ' + errText(e))
  }
}

defineExpose({
  refresh: () => {
    void loadEndpoints(true)
    void loadSubscriptions()
    if (selectedSubId.value) void loadSubMessages(selectedSubId.value)
  }
})

onMounted(() => {
  offMq = onMqMessage(onIncoming)
  void loadEndpoints(true)
  void loadSubscriptions()
})

onBeforeUnmount(() => {
  if (offMq) {
    offMq()
    offMq = null
  }
})
</script>

<template>
  <div class="flex min-h-0 flex-1 overflow-hidden">
    <!-- 左侧: 端点管理 -->
    <aside class="flex w-[250px] shrink-0 flex-col border-r border-line bg-raised/20">
      <div class="flex h-8 shrink-0 items-center gap-1.5 border-b border-line/70 px-2 text-[11px]">
        <span class="font-semibold text-text-sub">端点管理</span>
        <span class="rounded bg-raised px-1 text-[10px] text-text-dim">{{ endpoints.length }}</span>
        <button class="ml-auto rounded p-0.5 text-text-dim hover:bg-raised hover:text-text-main" :class="endpointsLoading ? 'animate-spin' : ''" title="刷新端点" @click="loadEndpoints()">
          <RefreshCw :size="12"/>
        </button>
      </div>
      <div class="flex shrink-0 items-center gap-1 border-b border-line/60 px-1.5 py-1">
        <NButton size="tiny" type="primary" @click="openCreateEp">
          <template #icon><Plus :size="11"/></template>
          新建端点
        </NButton>
        <NButton size="tiny" :disabled="!selectedEp" @click="openEditEp">
          <template #icon><Pencil :size="10"/></template>
          修改
        </NButton>
        <NButton size="tiny" :disabled="!selectedEp" @click="requestDeleteEp">
          <template #icon><Trash2 :size="10"/></template>
          删除
        </NButton>
      </div>
      <div class="min-h-0 flex-1 overflow-y-auto p-1.5">
        <button
          v-for="ep in endpoints"
          :key="ep.name"
          class="mb-1 block w-full rounded border px-1.5 py-1 text-left transition-colors"
          :class="selectedEpName === ep.name ? 'border-primary/60 bg-primary/10' : 'border-transparent hover:border-line hover:bg-raised/60'"
          @click="selectedEpName = ep.name"
        >
          <div class="flex items-center gap-1">
            <span class="min-w-0 flex-1 truncate text-[11px] font-semibold text-text-main" :title="ep.name">{{ ep.name }}</span>
            <span class="shrink-0 rounded bg-raised px-1 font-mono text-[9px] text-primary">{{ (ep.mode || '').toUpperCase() }}</span>
            <span class="shrink-0 rounded bg-raised px-1 text-[9px] text-text-dim">{{ ep.bind ? 'BIND' : 'DIAL' }}</span>
          </div>
          <div class="mt-0.5 truncate font-mono text-[10px] text-text-sub" :title="ep.endpoint">{{ ep.endpoint }}</div>
        </button>
        <div v-if="!endpointsLoading && endpoints.length === 0" class="px-1 py-2 text-[10px] leading-4 text-text-dim">
          暂无端点，点击「新建端点」添加本地 ZeroMQ 端点。
        </div>
      </div>
      <div class="shrink-0 border-t border-line/60 p-1.5 text-[10px] leading-4 text-text-dim">
        ZeroMQ 无集中 Broker; 端点为本地配置并随会话 Extra 保存。支持模式: PUB/SUB/PUSH/PULL/REQ/REP/DEALER/ROUTER/PAIR。
        PUB/PUSH 绑定后单次发送会短暂等待(150ms)以提高可达性。
      </div>
    </aside>

    <!-- 右侧主区 -->
    <section class="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
      <div class="flex h-8 shrink-0 items-center gap-1 border-b border-line bg-raised/30 px-2 text-[11px]">
        <button
          class="rounded px-2 py-0.5 transition-colors"
          :class="activeTab === 'send' ? 'bg-primary/15 font-semibold text-primary' : 'text-text-sub hover:bg-raised hover:text-text-main'"
          @click="activeTab = 'send'"
        >
          发送 / 请求应答
        </button>
        <button
          class="rounded px-2 py-0.5 transition-colors"
          :class="activeTab === 'subscribe' ? 'bg-primary/15 font-semibold text-primary' : 'text-text-sub hover:bg-raised hover:text-text-main'"
          @click="activeTab = 'subscribe'"
        >
          订阅接收
          <span v-if="subscriptions.length" class="ml-0.5 rounded bg-raised px-1 text-[10px] text-text-dim">{{ subscriptions.length }}</span>
        </button>
        <span class="ml-auto text-[10px] text-text-dim">ZeroMQ</span>
      </div>

      <!-- 发送/请求应答 -->
      <div v-if="activeTab === 'send'" class="min-h-0 flex-1 overflow-y-auto p-2.5">
        <div class="space-y-2">
          <div class="grid grid-cols-4 gap-2">
            <label class="col-span-2 min-w-0">
              <span class="text-[10px] text-text-dim">发送端点(仅 PUB/PUSH/DEALER/PAIR/REQ/ROUTER)</span>
              <NSelect
                v-model:value="sendForm.endpoint"
                :options="sendCapable.map((e) => ({label: `${e.name} (${(e.mode || '').toUpperCase()} ${e.endpoint})`, value: e.name}))"
                size="small"
                placeholder="请选择端点"
              />
            </label>
            <label class="min-w-0">
              <span class="text-[10px] text-text-dim">超时(ms, 0=默认)</span>
              <input v-model.number="sendForm.timeoutMs" type="number" min="0" max="600000" step="500" :class="numInputClass" placeholder="0"/>
            </label>
            <div class="flex items-end pb-0.5">
              <span v-if="sendEndpoint" class="truncate font-mono text-[10px] text-text-dim" :title="sendEndpoint.endpoint">
                {{ sendEndpoint.bind ? 'BIND' : 'DIAL' }} {{ sendEndpoint.endpoint }}
              </span>
            </div>
          </div>

          <div>
            <div class="mb-1 flex items-center gap-2">
              <span class="text-[10px] text-text-dim">消息帧({{ sendForm.frames.length }} 帧){{ sendMode === 'req' ? ' · REQ 将等待 REP 应答(单帧/多帧均可)' : '' }}</span>
              <NButton size="tiny" @click="addFrame">
                <template #icon><Plus :size="10"/></template>
                添加帧
              </NButton>
            </div>
            <div v-for="(_, idx) in sendForm.frames" :key="`fr-${idx}`" class="mb-1.5">
              <div class="mb-0.5 flex items-center gap-1 text-[10px] text-text-dim">
                <span>帧 #{{ idx + 1 }}</span>
                <button class="ml-auto rounded p-0.5 text-text-dim hover:text-danger" title="移除该帧" @click="removeFrame(idx)">
                  <X :size="11"/>
                </button>
              </div>
              <textarea
                v-model="sendForm.frames[idx]"
                spellcheck="false"
                rows="3"
                class="w-full resize-y rounded border border-line bg-canvas p-2 font-mono text-[11px] leading-4 text-text-main outline-none placeholder:text-text-dim focus:border-primary/50"
                :placeholder="`第 ${idx + 1} 帧内容(支持任意文本)`"
              />
            </div>
          </div>

          <div class="flex items-center gap-2">
            <NButton size="small" type="primary" :loading="sending" @click="requestSend">
              <template #icon><SendHorizontal :size="12"/></template>
              {{ sendMode === 'req' ? '发送并等待应答 (REQ)' : '发送消息帧' }}
            </NButton>
            <span class="text-[10px] text-text-dim">DEALER/PAIR/ROUTER 可发送或订阅接收; SUB/PULL/REP 为接收型</span>
          </div>

          <div v-if="sendError" class="rounded border border-danger/40 bg-danger/10 p-2 text-[11px] leading-4 break-all text-danger">
            发送失败: {{ sendError }}
          </div>
          <div v-if="sendResult" class="rounded border border-success/40 bg-success/10 p-2 text-[11px] leading-5 text-text-sub">
            <div class="font-semibold text-success">操作成功</div>
            <div class="text-[10px]">耗时: <span class="font-mono text-text-main">{{ sendResult.elapsedMs }} ms</span></div>
            <div v-if="sendResult.detail" class="text-[10px] break-all">详情: {{ sendResult.detail }}</div>
            <div v-if="sendResult.replyFrames && sendResult.replyFrames.length" class="mt-1">
              <div class="text-[10px] font-semibold text-text-dim">应答帧({{ sendResult.replyFrames.length }} 帧)</div>
              <pre v-for="(f, idx) in sendResult.replyFrames" :key="`rp-${idx}`" class="mt-1 rounded border border-line bg-canvas p-1.5 font-mono text-[11px] whitespace-pre-wrap break-all text-text-main">#{{ idx + 1 }}: {{ f || '(空帧)' }}</pre>
            </div>
          </div>
        </div>
      </div>

      <!-- 订阅接收 -->
      <div v-else-if="activeTab === 'subscribe'" class="flex min-h-0 flex-1 flex-col overflow-hidden">
        <div class="shrink-0 border-b border-line bg-raised/25 p-2">
          <div class="grid grid-cols-4 gap-2">
            <label class="col-span-2 min-w-0">
              <span class="text-[10px] text-text-dim">接收端点(SUB/PULL/DEALER/PAIR/REP/ROUTER)</span>
              <NSelect
                v-model:value="recvForm.endpoint"
                :options="recvCapable.map((e) => ({label: `${e.name} (${(e.mode || '').toUpperCase()} ${e.endpoint})`, value: e.name}))"
                size="small"
                placeholder="请选择端点"
              />
            </label>
            <label class="min-w-0">
              <span class="text-[10px] text-text-dim">{{ recvMode === 'sub' ? '订阅前缀(逗号分隔, 留空全部)' : (recvMode === 'rep' ? '自动回复内容(留空回复空帧)' : '过滤/回复(当前模式不使用)') }}</span>
              <NInput
                v-model:value="recvForm.filter"
                size="small"
                :disabled="recvMode !== 'sub' && recvMode !== 'rep'"
                :placeholder="recvMode === 'sub' ? '如 topic. , 留空接收全部' : (recvMode === 'rep' ? '可选, 自动回复内容' : '-')"
              />
            </label>
            <label class="min-w-0">
              <span class="text-[10px] text-text-dim">缓冲上限(MaxBuffer)</span>
              <input v-model.number="recvForm.maxBuffer" type="number" min="1" max="2000" step="10" :class="numInputClass" placeholder="200"/>
            </label>
          </div>
          <div class="mt-1.5 flex items-center gap-2">
            <NButton size="small" type="primary" :loading="startingSub" @click="startRecv">
              <template #icon><Activity :size="12"/></template>
              启动订阅
            </NButton>
            <span v-if="recvMode === 'rep'" class="text-[10px] text-text-dim">REP 模式每收到一条请求将自动回复上方内容(留空为空帧)以维持应答状态机</span>
            <span v-else-if="recvMode === 'sub'" class="text-[10px] text-text-dim">SUB 需连接 PUB 端且前缀匹配; 单次发送 PUB 绑定端点已内置 150ms 等待</span>
          </div>
        </div>

        <div class="flex min-h-0 flex-1 overflow-hidden">
          <div class="flex w-[220px] shrink-0 flex-col border-r border-line">
            <div class="flex h-7 shrink-0 items-center gap-1 border-b border-line/70 px-2 text-[11px]">
              <span class="font-semibold text-text-sub">活跃订阅</span>
              <span class="rounded bg-raised px-1 text-[10px] text-text-dim">{{ subscriptions.length }}</span>
              <button class="ml-auto rounded p-0.5 text-text-dim hover:bg-raised hover:text-text-main" title="刷新订阅列表" @click="loadSubscriptions(false)">
                <RefreshCw :size="11"/>
              </button>
            </div>
            <div class="min-h-0 flex-1 overflow-y-auto p-1">
              <div
                v-for="s in subscriptions"
                :key="s.subscriptionId"
                class="mb-1 cursor-pointer rounded border px-1.5 py-1 transition-colors"
                :class="selectedSubId === s.subscriptionId ? 'border-primary/60 bg-primary/10' : 'border-transparent hover:border-line hover:bg-raised/60'"
                @click="selectSubscription(s)"
              >
                <div class="flex items-center gap-1">
                  <span class="h-1.5 w-1.5 shrink-0 rounded-full" :class="s.active ? 'bg-success' : 'bg-text-dim'"/>
                  <span class="min-w-0 flex-1 truncate font-mono text-[11px] text-text-main" :title="s.target">{{ s.target }}</span>
                  <button class="shrink-0 rounded p-0.5 text-text-dim hover:text-danger" title="停止订阅" @click.stop="requestStopSub(s)">
                    <X :size="11"/>
                  </button>
                </div>
                <div class="truncate text-[10px] text-text-dim">{{ (s.mode || '').toUpperCase() }}</div>
                <div class="flex items-center gap-2 text-[10px] text-text-sub">
                  <span>收到 {{ s.received }}</span>
                  <span>缓冲 {{ s.buffered }}/{{ s.maxBuffer || 200 }}</span>
                </div>
                <div v-if="s.lastError" class="break-all text-[9px] text-danger" :title="s.lastError">{{ s.lastError }}</div>
              </div>
              <div v-if="subscriptions.length === 0" class="px-1 py-2 text-[10px] leading-4 text-text-dim">
                暂无接收订阅, 选择接收型端点后启动订阅。
              </div>
            </div>
          </div>

          <div class="flex min-w-0 flex-1 flex-col overflow-hidden">
            <div class="flex h-7 shrink-0 items-center gap-1.5 border-b border-line/70 px-2 text-[11px]">
              <span class="font-semibold text-text-sub">消息流</span>
              <span class="rounded bg-raised px-1 text-[10px] text-text-dim">{{ messages.length }}</span>
              <span v-if="currentSub" class="truncate text-[10px] text-text-dim">端点 {{ currentSub.target }}</span>
              <div class="ml-auto flex shrink-0 items-center gap-1">
                <NButton size="tiny" :disabled="!selectedSubId || messages.length === 0" title="仅清空本地缓冲" @click="requestClear">清空本地</NButton>
              </div>
            </div>
            <div class="min-h-0 flex-1 overflow-y-auto">
              <div
                v-for="m in displayMessages"
                :key="m.id"
                class="cursor-pointer border-b border-line/40 px-2 py-1 text-[10px] transition-colors"
                :class="selectedMsgId === m.id ? 'bg-primary/10' : 'hover:bg-raised/50'"
                @click="selectedMsgId = m.id"
              >
                <div class="flex items-center gap-2">
                  <span class="w-[138px] shrink-0 truncate font-mono text-text-dim">{{ fmtTime(m.timestamp) }}</span>
                  <span class="min-w-0 flex-1 truncate font-mono text-text-main">{{ previewFrames(m) }}</span>
                  <span class="shrink-0 rounded bg-raised px-1 text-[9px] text-text-dim">{{ m.frames?.length || 1 }} 帧</span>
                  <span class="shrink-0 text-[9px] text-text-dim">{{ fmtBytes(m.size) }}</span>
                </div>
              </div>
              <div v-if="displayMessages.length === 0" class="flex h-full min-h-[80px] items-center justify-center text-[11px] text-text-dim">
                {{ selectedSubId ? '等待消息到达…' : '请选择一个活跃订阅查看消息' }}
              </div>
            </div>

            <div class="flex h-[46%] min-h-[170px] shrink-0 flex-col border-t border-line">
              <template v-if="currentMsg">
                <div class="flex h-7 shrink-0 items-center gap-1.5 border-b border-line/60 bg-raised/25 px-2 text-[10px]">
                  <span class="font-semibold text-text-sub">消息详情</span>
                  <span class="truncate font-mono text-text-dim">{{ currentMsg.id }}</span>
                  <div class="ml-auto flex shrink-0 items-center gap-1">
                    <NButton size="tiny" @click="copyMsg(currentMsg)">
                      <template #icon><Copy :size="10"/></template>
                      复制
                    </NButton>
                    <NButton size="tiny" @click="downloadMsg(currentMsg)">
                      <template #icon><Download :size="10"/></template>
                      下载
                    </NButton>
                  </div>
                </div>
                <div class="flex min-h-0 flex-1 overflow-hidden">
                  <div class="min-w-0 flex-1 overflow-auto bg-canvas/60 p-2">
                    <div v-if="currentMsg.truncated" class="mb-1 text-[10px] text-warn">消息体超过 256KB 已截断显示</div>
                    <template v-if="currentMsg.frames && currentMsg.frames.length">
                      <div v-for="(f, idx) in currentMsg.frames" :key="`mf-${idx}`" class="mb-1.5">
                        <div class="text-[9px] text-text-dim">帧 #{{ idx + 1 }} ({{ fmtBytes(utf8Len(f)) }})</div>
                        <pre class="rounded border border-line/60 bg-canvas p-1.5 font-mono text-[11px] leading-4 whitespace-pre-wrap break-all text-text-main">{{ f }}</pre>
                      </div>
                    </template>
                    <pre v-else class="font-mono text-[11px] leading-4 whitespace-pre-wrap break-all text-text-main">{{ currentMsg.body }}</pre>
                  </div>
                  <div class="w-[250px] shrink-0 overflow-y-auto border-l border-line/60 p-2 text-[10px]">
                    <div class="grid grid-cols-[68px_1fr] gap-x-2 gap-y-0.5">
                      <span class="text-text-dim">端点</span><span class="break-all font-mono text-text-main">{{ currentMsg.destination }}</span>
                      <span class="text-text-dim">时间</span><span class="break-all font-mono text-text-main">{{ fmtTime(currentMsg.timestamp) }}</span>
                      <span class="text-text-dim">大小</span><span class="font-mono text-text-main">{{ fmtBytes(currentMsg.size) }}</span>
                      <span class="text-text-dim">模式</span><span class="font-mono text-text-main">{{ (currentMsg.headers?.mode || currentSub?.mode || '').toUpperCase() }}</span>
                      <span class="text-text-dim">帧数</span><span class="font-mono text-text-main">{{ currentMsg.frames?.length || 1 }}</span>
                    </div>
                  </div>
                </div>
              </template>
              <div v-else class="flex flex-1 items-center justify-center text-[11px] text-text-dim">
                选择一条消息查看各帧内容与元数据
              </div>
            </div>
          </div>
        </div>
      </div>
    </section>

    <!-- 端点表单弹窗 -->
    <ModalFrame v-model:show="epDialog.show" :title="epDialog.dialogMode === 'create' ? '新建 ZeroMQ 端点' : `修改端点 — ${epDialog.name}`" :width="480">
      <div class="space-y-2 text-[11px]">
        <label class="block">
          <span class="text-text-dim">端点名称(唯一标识)</span>
          <NInput v-model:value="epDialog.name" size="small" :disabled="epDialog.dialogMode === 'update'" placeholder="如 pub-server / rep-worker"/>
        </label>
        <label class="block">
          <span class="text-text-dim">端点地址</span>
          <NInput v-model:value="epDialog.endpoint" size="small" placeholder="tcp://127.0.0.1:5555 或 tcp://*:5555 (bind)"/>
        </label>
        <div class="grid grid-cols-2 gap-2">
          <label>
            <span class="text-text-dim">模式</span>
            <NSelect v-model:value="epDialog.mode" :options="modeOptions" size="small"/>
          </label>
          <label class="flex items-end pb-1">
            <span class="flex items-center gap-2 text-[11px] text-text-dim">
              <NSwitch v-model:value="epDialog.bind" size="small"/>
              Bind(监听) / 关闭为 Dial(连接)
            </span>
          </label>
        </div>
        <div class="text-[10px] leading-4 text-text-dim">
          支持 tcp://、ipc://、inproc:// 前缀; Bind 时地址可写 * (如 tcp://*:5555)。保存后同步写回会话 Extra(zmqEndpoints), 重连后仍然有效。
        </div>
      </div>
      <template #footer>
        <NButton size="small" :disabled="epSaving" @click="epDialog.show = false">取消</NButton>
        <NButton size="small" type="primary" :loading="epSaving" @click="submitEp">
          {{ epDialog.dialogMode === 'create' ? '添加端点' : '保存修改' }}
        </NButton>
      </template>
    </ModalFrame>

    <!-- 发送确认 -->
    <ConfirmDialog
      v-model:show="pendingSend.show"
      title="确认发送 ZeroMQ 消息"
      :message="`向端点「${pendingSend.endpoint}」发送 ${pendingSend.frames.length} 帧消息${pendingSend.timeoutMs ? `（超时 ${pendingSend.timeoutMs} ms）` : ''}，确认继续？`"
      confirm-text="确认发送"
      @confirm="doSend"
    />

    <!-- 删除端点确认 -->
    <ConfirmDialog
      v-model:show="epDeleteConfirm.show"
      title="删除 ZeroMQ 端点"
      :message="`确认删除端点「${epDeleteConfirm.target?.name || ''}」？该操作会同步更新会话端点配置。`"
      confirm-text="确认删除"
      :busy="epDeleteConfirm.busy"
      danger
      @confirm="doDeleteEp"
    />

    <!-- 停止订阅确认 -->
    <ConfirmDialog
      v-model:show="stopConfirm.show"
      title="停止订阅"
      :message="`确认停止订阅「${stopConfirm.sub?.target || ''}」？停止后将关闭对应 socket 并释放资源。`"
      confirm-text="停止订阅"
      :busy="stopConfirm.busy"
      danger
      @confirm="doStopSub"
    />

    <!-- 清空本地缓冲确认 -->
    <ConfirmDialog
      v-model:show="clearConfirm.show"
      title="清空本地消息缓冲"
      message="仅清空本地内存中缓存的消息列表。确认继续？"
      confirm-text="确认清空"
      :busy="clearConfirm.busy"
      danger
      @confirm="doClear"
    />
  </div>
</template>
