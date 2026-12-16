<script lang="ts" setup>
// 通用消息队列工作台(EMQX / RabbitMQ / Kafka / RocketMQ / ActiveMQ):
// 左侧目标管理(按协议能力显示操作), 右侧发布/订阅/EMQX 概览; 订阅消息经 mq-message 事件实时追加。
import {computed, onBeforeUnmount, onMounted, reactive, ref} from 'vue'
import {NButton, NInput, NSelect, NSwitch, useMessage} from 'naive-ui'
import {
  Activity, Copy, Download, Pencil, Plus, RefreshCw, SendHorizontal, Trash2, X
} from 'lucide-vue-next'
import ConfirmDialog from '@/components/data/common/ConfirmDialog.vue'
import ModalFrame from '@/components/common/ModalFrame.vue'
import {model} from '@/bridge/models'
import type {MqMessagePayload} from '@/types/events'
import {
  ClipboardSetText, MqAck, MqClearMessages, MqCreateDestination, MqDeleteDestination, MqEmqxOverview,
  MqListDestinations, MqMessages, MqPublish, MqPurgeDestination, MqStartSubscribe, MqStopSubscription,
  MqSubscriptions, MqUpdateDestination, onMqMessage, PickSaveFile, SaveTextFile
} from '@/bridge'

const props = defineProps<{
  connectionId: string
  protocol: string
  connected: boolean
  active: boolean
}>()

const message = useMessage()

const PROTOCOL_LABEL: Record<string, string> = {
  emqx: 'EMQX(MQTT)',
  rabbitmq: 'RabbitMQ',
  kafka: 'Kafka',
  rocketmq: 'RocketMQ',
  activemq: 'ActiveMQ(STOMP)'
}
const protocolLabel = computed(() => PROTOCOL_LABEL[props.protocol] || props.protocol.toUpperCase())
const isEmqx = computed(() => props.protocol === 'emqx')
const isRabbit = computed(() => props.protocol === 'rabbitmq')
const isKafka = computed(() => props.protocol === 'kafka')
const isRocket = computed(() => props.protocol === 'rocketmq')
const isActiveMQ = computed(() => props.protocol === 'activemq')
const canCreateDest = computed(() => isRabbit.value || isKafka.value || isRocket.value)
const needsGroup = computed(() => isRabbit.value || isKafka.value || isRocket.value)
const usesOffset = computed(() => isKafka.value || isRocket.value)

const destHint = computed(() => {
  switch (props.protocol) {
    case 'emqx':
      return 'EMQX(MQTT) 无原生 Topic 列表与创建/删除语义，直接输入主题发布/订阅即可；左侧展示当前订阅中的主题。'
    case 'rabbitmq':
      return '队列/交换机列表、创建、修改、删除与清空依赖 RabbitMQ Management API（在会话中启用并配置端口/账号）。未启用时仍可直接输入队列发布/订阅。'
    case 'kafka':
      return '主题列表通过 Kafka Admin API 获取；支持创建主题、增加分区/修改主题配置、删除主题。'
    case 'rocketmq':
      return 'RocketMQ 管理能力有限：支持主题列表/创建/删除，不支持修改主题配置与清空消息。'
    case 'activemq':
      return 'ActiveMQ 队列/主题首次发送或订阅时由 Broker 自动创建，客户端不支持创建/修改/删除/清空；列表来自 Advisory Topic（可能为空），也可直接输入 /queue/xxx 或 /topic/xxx。'
    default:
      return ''
  }
})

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

const numInputClass = 'h-7 w-full rounded border border-line bg-canvas px-2 text-[12px] text-text-main outline-none placeholder:text-text-dim focus:border-primary/50'

/* ---------------- 左侧目标管理 ---------------- */

const destinations = ref<model.MqDestination[]>([])
const destLoading = ref(false)
const destError = ref('')
const destFilter = ref('')
const selectedDest = ref<model.MqDestination | null>(null)
const filteredDestinations = computed(() => {
  const kw = destFilter.value.trim().toLowerCase()
  if (!kw) return destinations.value
  return destinations.value.filter((d) =>
    d.name.toLowerCase().includes(kw) || (d.type || '').toLowerCase().includes(kw) || (d.attrs || '').toLowerCase().includes(kw)
  )
})

function opsOf(d: model.MqDestination): model.MqDestinationOps {
  return d.supportedOps || new model.MqDestinationOps()
}

async function loadDestinations(silent = false) {
  if (!props.connected) return
  destLoading.value = true
  destError.value = ''
  try {
    const list = await MqListDestinations(props.connectionId)
    destinations.value = list || []
    if (selectedDest.value) {
      const cur = destinations.value.find((d) => d.name === selectedDest.value!.name && (d.type || '') === (selectedDest.value!.type || ''))
      selectedDest.value = cur || null
    }
  } catch (e) {
    destError.value = errText(e)
    if (!silent) message.warning('加载目标列表失败: ' + destError.value)
  } finally {
    destLoading.value = false
  }
}

function destSummary(d: model.MqDestination): string {
  const parts: string[] = []
  if (d.type) parts.push(d.type)
  if (d.messageCount) parts.push(`${d.messageCount} 条消息`)
  if (d.consumerCount) parts.push(`${d.consumerCount} 消费者`)
  return parts.join(' · ')
}

/* 目标表单弹窗 */
const destDialog = reactive({show: false, mode: 'create' as 'create' | 'update'})
const destForm = reactive({
  name: '',
  type: 'queue',
  durable: true,
  autoDelete: false,
  exchangeType: 'direct',
  arguments: '',
  partitions: 1,
  replicationFactor: 1,
  configs: '',
  order: false
})
const destSaving = ref(false)

const destTypeOptions = computed(() => {
  if (isRabbit.value) {
    return [
      {label: '队列(queue)', value: 'queue'},
      {label: '交换机(exchange)', value: 'exchange'}
    ]
  }
  return [{label: '主题(topic)', value: 'topic'}]
})
const exchangeTypeOptions = [
  {label: 'direct', value: 'direct'},
  {label: 'fanout', value: 'fanout'},
  {label: 'topic', value: 'topic'},
  {label: 'headers', value: 'headers'}
]

function openCreateDest() {
  destDialog.mode = 'create'
  destForm.name = ''
  destForm.type = isRabbit.value ? 'queue' : 'topic'
  destForm.durable = true
  destForm.autoDelete = false
  destForm.exchangeType = 'direct'
  destForm.arguments = ''
  destForm.partitions = isRocket.value ? 4 : 1
  destForm.replicationFactor = 1
  destForm.configs = ''
  destForm.order = false
  destDialog.show = true
}

function openEditDest() {
  const d = selectedDest.value
  if (!d) return
  destDialog.mode = 'update'
  destForm.name = d.name
  destForm.type = d.type || (isRabbit.value ? 'queue' : 'topic')
  destForm.durable = !!d.durable
  destForm.autoDelete = false
  destForm.exchangeType = 'direct'
  destForm.arguments = ''
  destForm.partitions = 1
  destForm.replicationFactor = 1
  destForm.configs = ''
  destForm.order = false
  if (d.attrs) {
    try {
      const attrs = JSON.parse(d.attrs) as Record<string, unknown>
      if (typeof attrs.auto_delete === 'boolean') destForm.autoDelete = attrs.auto_delete
      if (attrs.arguments && typeof attrs.arguments === 'object') destForm.arguments = JSON.stringify(attrs.arguments, null, 2)
      if (typeof attrs.type === 'string' && attrs.type !== 'queue' && isRabbit.value) destForm.exchangeType = attrs.type
      if (typeof attrs.partitions === 'number' && attrs.partitions > 0) destForm.partitions = attrs.partitions
      if (typeof attrs.replicas === 'number' && attrs.replicas > 0) destForm.replicationFactor = attrs.replicas
    } catch {
      // attrs 非 JSON 时忽略, 使用默认值
    }
  }
  destDialog.show = true
}

function parseJsonObject(raw: string, label: string): Record<string, unknown> | null | string {
  const s = raw.trim()
  if (!s) return {}
  try {
    const obj = JSON.parse(s)
    if (!obj || typeof obj !== 'object' || Array.isArray(obj)) return `${label}需为 JSON 对象`
    return obj as Record<string, unknown>
  } catch (e) {
    return `${label} JSON 格式错误: ${errText(e)}`
  }
}

async function submitDest() {
  const name = destForm.name.trim()
  if (!name) {
    message.warning('请输入目标名称')
    return
  }
  if (isKafka.value && !/^[a-zA-Z0-9._-]+$/.test(name)) {
    message.warning('Kafka 主题名只能包含字母、数字、点、下划线和短横线')
    return
  }
  let argumentsText: string | undefined
  if (isRabbit.value) {
    const parsed = parseJsonObject(destForm.arguments, '参数(arguments)')
    if (typeof parsed === 'string') {
      message.warning(parsed)
      return
    }
    argumentsText = Object.keys(parsed || {}).length ? JSON.stringify(parsed) : undefined
  }
  let configs: Record<string, string> | undefined
  if (isKafka.value && destForm.configs.trim()) {
    const parsed = parseJsonObject(destForm.configs, '主题配置(configs)')
    if (typeof parsed === 'string') {
      message.warning(parsed)
      return
    }
    configs = {}
    for (const [k, v] of Object.entries(parsed || {})) configs[k] = typeof v === 'string' ? v : JSON.stringify(v)
  }
  const req = new model.MqDestinationRequest({
    name,
    type: isRabbit.value ? destForm.type : 'topic',
    durable: destForm.durable,
    autoDelete: destForm.autoDelete,
    arguments: argumentsText,
    exchangeType: isRabbit.value && destForm.type === 'exchange' ? destForm.exchangeType : undefined,
    partitions: isRabbit.value ? undefined : Math.max(1, Math.trunc(Number(destForm.partitions) || 1)),
    replicationFactor: isKafka.value ? Math.max(1, Math.trunc(Number(destForm.replicationFactor) || 1)) : undefined,
    configs,
    order: isRocket.value ? destForm.order : undefined
  })
  destSaving.value = true
  try {
    if (destDialog.mode === 'create') {
      await MqCreateDestination(props.connectionId, req)
      message.success(`目标「${name}」已创建`)
    } else {
      await MqUpdateDestination(props.connectionId, req)
      message.success(`目标「${name}」已更新`)
    }
    destDialog.show = false
    await loadDestinations(true)
  } catch (e) {
    message.error(errText(e))
  } finally {
    destSaving.value = false
  }
}

/* 删除/清空确认 */
const destConfirm = reactive({
  show: false,
  kind: 'delete' as 'delete' | 'purge',
  target: null as model.MqDestination | null,
  busy: false
})
const destConfirmTitle = computed(() => (destConfirm.kind === 'purge' ? '清空目标消息' : '删除目标'))
const destConfirmMessage = computed(() => {
  const d = destConfirm.target
  if (!d) return ''
  if (destConfirm.kind === 'purge') return `确认清空 ${d.type || '目标'}「${d.name}」中的全部消息？此操作不可恢复。`
  return `确认删除 ${d.type || '目标'}「${d.name}」？此操作不可恢复。`
})

function requestDeleteDest(d: model.MqDestination) {
  destConfirm.kind = 'delete'
  destConfirm.target = d
  destConfirm.show = true
}
function requestPurgeDest(d: model.MqDestination) {
  destConfirm.kind = 'purge'
  destConfirm.target = d
  destConfirm.show = true
}

async function doDestConfirm() {
  const d = destConfirm.target
  if (!d) return
  destConfirm.busy = true
  try {
    const req = new model.MqDestinationRequest({name: d.name, type: d.type, durable: !!d.durable})
    if (destConfirm.kind === 'purge') {
      await MqPurgeDestination(props.connectionId, req)
      message.success(`已清空「${d.name}」`)
    } else {
      await MqDeleteDestination(props.connectionId, req)
      message.success(`已删除「${d.name}」`)
      if (selectedDest.value && selectedDest.value.name === d.name) selectedDest.value = null
    }
    destConfirm.show = false
    await loadDestinations(true)
  } catch (e) {
    message.error(errText(e))
  } finally {
    destConfirm.busy = false
  }
}

/* ---------------- 目标与发布/订阅联动 ---------------- */

const activeTab = ref<'publish' | 'subscribe' | 'overview'>('publish')
const pubTarget = ref('')
const subTarget = ref('')

function applyDestination(d: model.MqDestination) {
  selectedDest.value = d
  if (isRabbit.value && d.type === 'exchange') {
    pub.exchange = d.name
    subTarget.value = d.name
    subForm.mode = 'exchange'
  } else if (isRabbit.value && d.type === 'queue') {
    pubTarget.value = d.name
    pub.exchange = ''
    subTarget.value = d.name
    subForm.mode = 'queue'
  } else {
    pubTarget.value = d.name
    subTarget.value = d.name
  }
}

/* ---------------- 发布面板 ---------------- */

interface KVRow {
  key: string
  value: string
}

const pub = reactive({
  body: '{\n  "hello": "world"\n}',
  encoding: 'json',
  contentType: '',
  timeoutMs: 0,
  qos: 0,
  retain: false,
  exchange: '',
  routingKey: '',
  key: '',
  partition: -1,
  tags: '',
  keys: '',
  delayLevel: 0,
  headers: [] as KVRow[],
  properties: [] as KVRow[]
})
const encodingOptions = [
  {label: 'text 文本', value: 'text'},
  {label: 'json', value: 'json'},
  {label: 'base64', value: 'base64'},
  {label: 'hex 十六进制', value: 'hex'}
]
const qosOptions = [
  {label: 'QoS 0', value: 0},
  {label: 'QoS 1', value: 1},
  {label: 'QoS 2', value: 2}
]
const publishing = ref(false)
const publishResult = ref<model.MqPublishResult | null>(null)
const publishError = ref('')
const pendingPublish = ref<{req: model.MqPublishRequest; summary: string} | null>(null)

function addRow(rows: KVRow[]) {
  rows.push({key: '', value: ''})
}
function removeRow(rows: KVRow[], idx: number) {
  rows.splice(idx, 1)
}
function rowsToMap(rows: KVRow[]): Record<string, string> | undefined {
  const out: Record<string, string> = {}
  for (const r of rows) {
    const k = r.key.trim()
    if (k) out[k] = r.value
  }
  return Object.keys(out).length ? out : undefined
}

function formatJsonBody() {
  try {
    pub.body = JSON.stringify(JSON.parse(pub.body), null, 2)
    pub.encoding = 'json'
  } catch (e) {
    message.warning('JSON 格式化失败: ' + errText(e))
  }
}

function buildPublishRequest(): model.MqPublishRequest | string {
  const target = pubTarget.value.trim()
  const exchange = isRabbit.value ? pub.exchange.trim() : ''
  const routingKey = isRabbit.value ? pub.routingKey.trim() : ''
  if (!target && !(isRabbit.value && exchange && routingKey)) {
    return isRabbit.value ? '请输入目标队列，或填写交换机与路由键' : '请输入发布目标(主题/队列)'
  }
  if (pub.encoding === 'json' && pub.body.trim()) {
    try {
      JSON.parse(pub.body)
    } catch (e) {
      return '消息体不是合法 JSON（可切换为 text 编码发送原文）: ' + errText(e)
    }
  }
  if (pub.encoding === 'base64' && pub.body.trim()) {
    if (!/^[A-Za-z0-9+/=\s]+$/.test(pub.body.trim())) return 'Base64 消息体包含非法字符'
  }
  if (pub.encoding === 'hex' && pub.body.trim()) {
    const compact = pub.body.replace(/\s+/g, '')
    if (compact.length % 2 !== 0 || !/^[0-9a-fA-F]*$/.test(compact)) return 'Hex 消息体需为偶数长度的十六进制字符'
  }
  let partition = -1
  if (isKafka.value) {
    const p = Number(pub.partition)
    partition = Number.isFinite(p) ? Math.trunc(p) : -1
    if (partition < -1) return 'Kafka 分区号需为 -1(自动) 或 >= 0'
  }
  const timeoutMs = Number(pub.timeoutMs)
  const req = new model.MqPublishRequest({
    target: target || routingKey,
    body: pub.body,
    encoding: pub.encoding,
    contentType: pub.contentType.trim() || undefined,
    headers: rowsToMap(pub.headers),
    properties: rowsToMap(pub.properties),
    key: isKafka.value ? pub.key : undefined,
    partition: isKafka.value ? partition : 0,
    qos: isEmqx.value ? Math.trunc(Number(pub.qos) || 0) : 0,
    retain: isEmqx.value ? pub.retain : false,
    tags: isRocket.value ? pub.tags.trim() : undefined,
    keys: isRocket.value && pub.keys.trim()
      ? pub.keys.split(',').map((s) => s.trim()).filter((s) => s.length > 0)
      : undefined,
    delayLevel: isRocket.value ? Math.max(0, Math.trunc(Number(pub.delayLevel) || 0)) : undefined,
    exchange: isRabbit.value ? exchange || undefined : undefined,
    routingKey: isRabbit.value ? routingKey || undefined : undefined,
    timeoutMs: Number.isFinite(timeoutMs) && timeoutMs > 0 ? Math.trunc(timeoutMs) : undefined
  })
  return req
}

function requestPublish() {
  const built = buildPublishRequest()
  if (typeof built === 'string') {
    message.warning(built)
    return
  }
  const targetText = built.exchange ? `${built.exchange} / ${built.routingKey || built.target}` : built.target
  pendingPublish.value = {
    req: built,
    summary: `向「${targetText}」发布消息（${fmtBytes(utf8Len(built.body))}，编码 ${built.encoding}）`
  }
}

async function doPublish() {
  const pending = pendingPublish.value
  if (!pending) return
  pendingPublish.value = null
  publishing.value = true
  publishError.value = ''
  publishResult.value = null
  try {
    const res = await MqPublish(props.connectionId, pending.req)
    publishResult.value = res
    message.success('消息已发布')
  } catch (e) {
    publishError.value = errText(e)
    message.error('发布失败: ' + publishError.value)
  } finally {
    publishing.value = false
  }
}

/* ---------------- 订阅/消费面板 ---------------- */

function defaultSubMode(): string {
  switch (props.protocol) {
    case 'rabbitmq':
      return 'queue'
    case 'kafka':
      return 'group'
    case 'rocketmq':
      return 'cluster'
    case 'activemq':
      return 'queue'
    default:
      return 'topic'
  }
}

const subForm = reactive({
  mode: defaultSubMode(),
  group: '',
  offset: 'latest',
  autoAck: true,
  qos: 0,
  filter: '',
  partition: -1,
  maxBuffer: 200
})

const subModeOptions = computed(() => {
  switch (props.protocol) {
    case 'rabbitmq':
      return [
        {label: '队列(queue)', value: 'queue'},
        {label: '交换机临时队列(exchange)', value: 'exchange'}
      ]
    case 'kafka':
      return [
        {label: '消费组(group)', value: 'group'},
        {label: '指定分区(partition)', value: 'partition'}
      ]
    case 'rocketmq':
      return [
        {label: '集群消费(cluster)', value: 'cluster'},
        {label: '广播消费(broadcast)', value: 'broadcast'}
      ]
    case 'activemq':
      return [
        {label: '队列(queue)', value: 'queue'},
        {label: '主题(topic)', value: 'topic'}
      ]
    case 'emqx':
      return [{label: '主题(topic)', value: 'topic'}]
    default:
      return []
  }
})
const offsetOptions = [
  {label: 'latest 最新', value: 'latest'},
  {label: 'earliest 最早', value: 'earliest'}
]

const subscriptions = ref<model.MqSubscriptionInfo[]>([])
const selectedSubId = ref('')
const currentSub = computed(() => subscriptions.value.find((s) => s.subscriptionId === selectedSubId.value) || null)
const messages = ref<MqMessagePayload[]>([])
const displayMessages = computed(() => [...messages.value].reverse())
const selectedMsgId = ref('')
const currentMsg = computed(() => messages.value.find((m) => m.id === selectedMsgId.value) || null)
const ackStates = ref<Record<string, string>>({})
const startingSub = ref(false)
const loadingMessages = ref(false)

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
  loadingMessages.value = true
  try {
    const list = await MqMessages(props.connectionId, subId)
    if (selectedSubId.value === subId) {
      messages.value = (list || []).map((m) => ({...m})) as MqMessagePayload[]
    }
  } catch (e) {
    message.warning('读取订阅消息失败: ' + errText(e))
  } finally {
    loadingMessages.value = false
  }
}

function selectSubscription(sub: model.MqSubscriptionInfo) {
  selectedSubId.value = sub.subscriptionId
  selectedMsgId.value = ''
  ackStates.value = {}
  messages.value = []
  void loadSubMessages(sub.subscriptionId)
}

function subSummary(s: model.MqSubscriptionInfo): string {
  const parts: string[] = []
  if (s.mode) parts.push(s.mode)
  if (s.group) parts.push(s.group)
  return parts.join(' · ')
}

async function startSubscribe() {
  const target = subTarget.value.trim()
  if (!target) {
    message.warning('请输入订阅目标(主题/队列)')
    return
  }
  if (isKafka.value && subForm.mode === 'partition') {
    const p = Number(subForm.partition)
    if (!Number.isInteger(p) || p < 0) {
      message.warning('按分区消费时请填写有效分区号(>=0)')
      return
    }
  }
  const mb = Number(subForm.maxBuffer)
  if (!Number.isInteger(mb) || mb < 1 || mb > 2000) {
    message.warning('消息缓冲上限需为 1-2000 的整数')
    return
  }
  let filter = ''
  if (isRabbit.value && subForm.mode === 'exchange') filter = subForm.filter.trim() || '#'
  else if (isRocket.value) filter = subForm.filter.trim()
  const req = new model.MqSubscribeRequest({
    target,
    mode: subForm.mode,
    group: needsGroup.value ? subForm.group.trim() : '',
    offset: usesOffset.value ? subForm.offset : undefined,
    autoAck: isEmqx.value ? true : subForm.autoAck,
    qos: isEmqx.value ? Math.trunc(Number(subForm.qos) || 0) : 0,
    filter,
    partition: isKafka.value && subForm.mode === 'partition' ? Math.trunc(Number(subForm.partition)) : -1,
    maxBuffer: Math.trunc(mb)
  })
  startingSub.value = true
  try {
    const handle = await MqStartSubscribe(props.connectionId, req)
    message.success('订阅已启动')
    await loadSubscriptions()
    if (handle) {
      const sub = subscriptions.value.find((s) => s.subscriptionId === handle.subscriptionId)
        || new model.MqSubscriptionInfo({
          subscriptionId: handle.subscriptionId,
          target: handle.target,
          mode: handle.mode,
          group: handle.group,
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

/* 停止订阅确认 */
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

/* 清空本地缓冲确认 */
const clearConfirm = reactive({show: false, busy: false})
function requestClearMessages() {
  if (!selectedSubId.value) return
  clearConfirm.show = true
}
async function doClearMessages() {
  const subId = selectedSubId.value
  if (!subId) return
  clearConfirm.busy = true
  try {
    await MqClearMessages(props.connectionId, subId)
    messages.value = []
    selectedMsgId.value = ''
    ackStates.value = {}
    clearConfirm.show = false
    await loadSubscriptions()
  } catch (e) {
    message.error(errText(e))
  } finally {
    clearConfirm.busy = false
  }
}

/* 实时消息事件 */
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

/* 消息操作 */
function bodyPreview(m: MqMessagePayload): string {
  const s = (m.body || '').replace(/\s+/g, ' ').trim()
  return s.length > 120 ? s.slice(0, 120) + '…' : s || '(空消息)'
}

async function copyMessageBody(msg: MqMessagePayload) {
  try {
    await ClipboardSetText(msg.body)
    message.success('消息正文已复制')
  } catch (e) {
    message.error('复制失败: ' + errText(e))
  }
}

async function downloadMessageBody(msg: MqMessagePayload) {
  try {
    const isJson = (msg.contentType || '').includes('json') || msg.bodyEncoding === 'utf8' && /^\s*[[{]/.test(msg.body)
    const ext = msg.bodyEncoding === 'base64' ? 'b64' : isJson ? 'json' : 'txt'
    const path = await PickSaveFile('保存消息正文', `mq-message-${Date.now()}.${ext}`)
    if (!path) return
    await SaveTextFile(path, msg.body)
    message.success('消息正文已保存')
  } catch (e) {
    message.error('保存失败: ' + errText(e))
  }
}

/* Ack/Nack 二次确认 */
const ackConfirm = reactive({
  show: false,
  busy: false,
  msg: null as MqMessagePayload | null,
  ack: true
})

function requestAck(msg: MqMessagePayload, ack: boolean) {
  ackConfirm.msg = msg
  ackConfirm.ack = ack
  ackConfirm.show = true
}

async function doAckConfirm() {
  const msg = ackConfirm.msg
  if (!msg || !selectedSubId.value) return
  const ack = ackConfirm.ack
  ackConfirm.busy = true
  try {
    await MqAck(props.connectionId, selectedSubId.value, msg.id, ack)
    ackStates.value = {...ackStates.value, [msg.id]: ack ? 'acked' : 'nacked'}
    message.success(ack ? '已确认(ack)' : '已拒绝(nack, 将重新投递)')
    ackConfirm.show = false
  } catch (e) {
    message.error(errText(e))
  } finally {
    ackConfirm.busy = false
  }
}

function headerEntries(m: MqMessagePayload): KVRow[] {
  const out: KVRow[] = []
  for (const [k, v] of Object.entries(m.headers || {})) out.push({key: k, value: v ?? ''})
  return out
}
function propEntries(m: MqMessagePayload): KVRow[] {
  const out: KVRow[] = []
  for (const [k, v] of Object.entries(m.properties || {})) out.push({key: k, value: v ?? ''})
  return out
}

/* ---------------- EMQX 概览 ---------------- */

const overview = ref<model.MqEmqxOverview | null>(null)
const overviewLoading = ref(false)
async function loadOverview(silent = false) {
  if (!isEmqx.value) return
  overviewLoading.value = true
  try {
    overview.value = await MqEmqxOverview(props.connectionId)
  } catch (e) {
    if (!silent) message.error(errText(e))
  } finally {
    overviewLoading.value = false
  }
}

/* ---------------- 生命周期 ---------------- */

async function reloadSelectedMessages() {
  if (!selectedSubId.value) return
  await loadSubMessages(selectedSubId.value)
}

defineExpose({
  refresh: () => {
    void loadDestinations(true)
    void loadSubscriptions()
    if (isEmqx.value) void loadOverview(true)
    void reloadSelectedMessages()
  }
})

onMounted(() => {
  offMq = onMqMessage(onIncoming)
  void loadDestinations(true)
  void loadSubscriptions()
  if (isEmqx.value) void loadOverview(true)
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
    <!-- 左侧: 目标管理 -->
    <aside class="flex w-[250px] shrink-0 flex-col border-r border-line bg-raised/20">
      <div class="flex h-8 shrink-0 items-center gap-1.5 border-b border-line/70 px-2 text-[11px]">
        <span class="font-semibold text-text-sub">目标</span>
        <span class="rounded bg-raised px-1 text-[10px] text-text-dim">{{ destinations.length }}</span>
        <span v-if="selectedDest" class="min-w-0 truncate text-[10px] text-primary" :title="selectedDest.name">{{ selectedDest.name }}</span>
        <button class="ml-auto rounded p-0.5 text-text-dim hover:bg-raised hover:text-text-main" :class="destLoading ? 'animate-spin' : ''" title="刷新目标列表" @click="loadDestinations()">
          <RefreshCw :size="12"/>
        </button>
      </div>
      <div class="shrink-0 border-b border-line/60 p-1.5">
        <NInput v-model:value="destFilter" size="tiny" clearable placeholder="过滤名称/类型/属性"/>
      </div>
      <div v-if="canCreateDest" class="flex shrink-0 items-center gap-1 border-b border-line/60 px-1.5 py-1">
        <NButton size="tiny" type="primary" @click="openCreateDest">
          <template #icon><Plus :size="11"/></template>
          新建
        </NButton>
        <NButton size="tiny" :disabled="!selectedDest || !opsOf(selectedDest).update" title="修改选中目标" @click="openEditDest">
          修改
        </NButton>
        <NButton size="tiny" :disabled="!selectedDest || !opsOf(selectedDest).delete" title="删除选中目标" @click="selectedDest && requestDeleteDest(selectedDest)">
          删除
        </NButton>
        <NButton
          v-if="isRabbit"
          size="tiny"
          :disabled="!selectedDest || !opsOf(selectedDest).purge"
          title="清空选中队列消息"
          @click="selectedDest && requestPurgeDest(selectedDest)"
        >
          清空
        </NButton>
      </div>
      <div v-else-if="selectedDest" class="flex shrink-0 items-center gap-1 border-b border-line/60 px-1.5 py-1">
        <span class="text-[10px] text-text-dim">当前协议不支持创建/修改/删除/清空目标</span>
      </div>

      <div class="min-h-0 flex-1 overflow-y-auto p-1.5">
        <div v-if="destError" class="mb-1.5 rounded border border-danger/40 bg-danger/10 p-1.5 text-[10px] leading-4 break-all text-danger">
          {{ destError }}
        </div>
        <button
          v-for="d in filteredDestinations"
          :key="`${d.type || ''}:${d.name}`"
          class="mb-1 block w-full rounded border px-1.5 py-1 text-left transition-colors"
          :class="selectedDest && selectedDest.name === d.name && (selectedDest.type || '') === (d.type || '')
            ? 'border-primary/60 bg-primary/10'
            : 'border-transparent hover:border-line hover:bg-raised/60'"
          @click="applyDestination(d)"
        >
          <div class="flex items-center gap-1">
            <span class="min-w-0 flex-1 truncate font-mono text-[11px] text-text-main" :title="d.name">{{ d.name }}</span>
            <span class="shrink-0 rounded bg-raised px-1 text-[9px] text-text-dim">{{ d.type || 'topic' }}</span>
          </div>
          <div v-if="destSummary(d)" class="mt-0.5 truncate text-[10px] text-text-sub">{{ destSummary(d) }}</div>
          <div v-if="d.attrs" class="truncate font-mono text-[9px] text-text-dim" :title="d.attrs">{{ d.attrs }}</div>
          <div v-if="d.note" class="truncate text-[9px] text-text-dim" :title="d.note">{{ d.note }}</div>
        </button>
        <div v-if="!destLoading && !destError && filteredDestinations.length === 0" class="px-1 py-2 text-[10px] leading-4 text-text-dim">
          {{ destFilter ? '无匹配目标' : '暂无目标列表' }}
        </div>
      </div>
      <div class="shrink-0 border-t border-line/60 p-1.5 text-[10px] leading-4 text-text-dim">
        {{ destHint }}
      </div>
    </aside>

    <!-- 右侧主区 -->
    <section class="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
      <!-- 标签栏 -->
      <div class="flex h-8 shrink-0 items-center gap-1 border-b border-line bg-raised/30 px-2 text-[11px]">
        <button
          class="rounded px-2 py-0.5 transition-colors"
          :class="activeTab === 'publish' ? 'bg-primary/15 font-semibold text-primary' : 'text-text-sub hover:bg-raised hover:text-text-main'"
          @click="activeTab = 'publish'"
        >
          发布消息
        </button>
        <button
          class="rounded px-2 py-0.5 transition-colors"
          :class="activeTab === 'subscribe' ? 'bg-primary/15 font-semibold text-primary' : 'text-text-sub hover:bg-raised hover:text-text-main'"
          @click="activeTab = 'subscribe'"
        >
          订阅消费
          <span v-if="subscriptions.length" class="ml-0.5 rounded bg-raised px-1 text-[10px] text-text-dim">{{ subscriptions.length }}</span>
        </button>
        <button
          v-if="isEmqx"
          class="rounded px-2 py-0.5 transition-colors"
          :class="activeTab === 'overview' ? 'bg-primary/15 font-semibold text-primary' : 'text-text-sub hover:bg-raised hover:text-text-main'"
          @click="activeTab = 'overview'; if (!overview) void loadOverview()"
        >
          EMQX 概览
        </button>
        <span class="ml-auto truncate text-[10px] text-text-dim">{{ protocolLabel }}</span>
      </div>

      <!-- 发布面板 -->
      <div v-if="activeTab === 'publish'" class="min-h-0 flex-1 overflow-y-auto p-2.5">
        <div class="space-y-2">
          <div class="grid gap-2" :class="isRabbit ? 'grid-cols-4' : 'grid-cols-3'">
            <label class="min-w-0">
              <span class="text-[10px] text-text-dim">{{ isRabbit ? '目标队列(默认路由键)' : (isKafka ? '主题(Topic)' : (isActiveMQ ? '目标 /queue/xxx 或 /topic/xxx' : '主题/目标')) }}</span>
              <NInput v-model:value="pubTarget" size="small" :placeholder="isActiveMQ ? '/queue/demo' : (isKafka ? '主题名' : '主题或队列名')"/>
            </label>
            <template v-if="isRabbit">
              <label class="min-w-0">
                <span class="text-[10px] text-text-dim">交换机(可选, 默认交换机留空)</span>
                <NInput v-model:value="pub.exchange" size="small" placeholder="exchange"/>
              </label>
              <label class="min-w-0">
                <span class="text-[10px] text-text-dim">路由键(RoutingKey)</span>
                <NInput v-model:value="pub.routingKey" size="small" placeholder="留空使用目标队列"/>
              </label>
            </template>
            <label class="min-w-0">
              <span class="text-[10px] text-text-dim">消息编码</span>
              <NSelect v-model:value="pub.encoding" :options="encodingOptions" size="small"/>
            </label>
          </div>

          <div class="grid grid-cols-4 gap-2">
            <label class="min-w-0">
              <span class="text-[10px] text-text-dim">Content-Type(留空自动)</span>
              <NInput v-model:value="pub.contentType" size="small" placeholder="如 application/json"/>
            </label>
            <label class="min-w-0">
              <span class="text-[10px] text-text-dim">超时(ms, 留空默认)</span>
              <input v-model.number="pub.timeoutMs" type="number" min="0" step="100" :class="numInputClass" placeholder="默认"/>
            </label>
            <template v-if="isEmqx">
              <label class="min-w-0">
                <span class="text-[10px] text-text-dim">QoS</span>
                <NSelect v-model:value="pub.qos" :options="qosOptions" size="small"/>
              </label>
              <label class="flex items-end pb-1">
                <span class="flex items-center gap-2 text-[11px] text-text-dim">
                  <NSwitch v-model:value="pub.retain" size="small"/>
                  Retain 保留消息
                </span>
              </label>
            </template>
            <template v-else-if="isKafka">
              <label class="min-w-0">
                <span class="text-[10px] text-text-dim">消息 Key(可选)</span>
                <NInput v-model:value="pub.key" size="small" placeholder="分区键"/>
              </label>
              <label class="min-w-0">
                <span class="text-[10px] text-text-dim">分区(-1 自动)</span>
                <input v-model.number="pub.partition" type="number" min="-1" step="1" :class="numInputClass" placeholder="-1"/>
              </label>
            </template>
            <template v-else-if="isRocket">
              <label class="min-w-0">
                <span class="text-[10px] text-text-dim">Tag(标签)</span>
                <NInput v-model:value="pub.tags" size="small" placeholder="可选, 如 TagA"/>
              </label>
              <label class="min-w-0">
                <span class="text-[10px] text-text-dim">业务 Keys(逗号分隔)</span>
                <NInput v-model:value="pub.keys" size="small" placeholder="key1,key2"/>
              </label>
            </template>
          </div>

          <div v-if="isRocket" class="grid grid-cols-4 gap-2">
            <label class="min-w-0">
              <span class="text-[10px] text-text-dim">延迟等级(0=不延迟, 1-18)</span>
              <input v-model.number="pub.delayLevel" type="number" min="0" max="18" step="1" :class="numInputClass" placeholder="0"/>
            </label>
          </div>

          <div>
            <div class="mb-1 flex items-center gap-2">
              <span class="text-[10px] text-text-dim">消息体({{ pub.encoding }})</span>
              <NButton v-if="pub.encoding === 'json'" size="tiny" quaternary @click="formatJsonBody">格式化 JSON</NButton>
              <span class="ml-auto text-[10px] text-text-dim">{{ fmtBytes(utf8Len(pub.body)) }}</span>
            </div>
            <textarea
              v-model="pub.body"
              spellcheck="false"
              class="h-40 w-full resize-none rounded border border-line bg-canvas p-2 font-mono text-[11px] leading-4 text-text-main outline-none placeholder:text-text-dim focus:border-primary/50"
              :placeholder="isEmqx ? '任意文本/JSON' : '消息体内容'"
            />
          </div>

          <!-- 扩展字段: 按协议显示 -->
          <div v-if="isRabbit || isKafka || isActiveMQ" class="grid grid-cols-2 gap-2">
            <div class="rounded border border-line/70 bg-raised/20 p-1.5">
              <div class="mb-1 flex items-center gap-1 text-[10px] text-text-dim">
                <span>消息头 Headers</span>
                <button class="ml-auto rounded p-0.5 text-text-dim hover:bg-raised hover:text-text-main" title="添加 Header" @click="addRow(pub.headers)">
                  <Plus :size="11"/>
                </button>
              </div>
              <div v-for="(row, idx) in pub.headers" :key="`ph-${idx}`" class="mb-1 flex items-center gap-1">
                <input v-model="row.key" class="h-6 min-w-0 flex-1 rounded border border-line bg-canvas px-1.5 font-mono text-[11px] text-text-main outline-none focus:border-primary/50" placeholder="key"/>
                <input v-model="row.value" class="h-6 min-w-0 flex-1 rounded border border-line bg-canvas px-1.5 font-mono text-[11px] text-text-main outline-none focus:border-primary/50" placeholder="value"/>
                <button class="shrink-0 rounded p-0.5 text-text-dim hover:text-danger" title="删除" @click="removeRow(pub.headers, idx)">
                  <X :size="11"/>
                </button>
              </div>
              <div v-if="pub.headers.length === 0" class="text-[10px] text-text-dim">无自定义 Header</div>
            </div>
            <div class="rounded border border-line/70 bg-raised/20 p-1.5">
              <div class="mb-1 flex items-center gap-1 text-[10px] text-text-dim">
                <span>{{ isActiveMQ ? '扩展属性(STOMP Header)' : '属性 Properties' }}</span>
                <button class="ml-auto rounded p-0.5 text-text-dim hover:bg-raised hover:text-text-main" title="添加属性" @click="addRow(pub.properties)">
                  <Plus :size="11"/>
                </button>
              </div>
              <div v-for="(row, idx) in pub.properties" :key="`pp-${idx}`" class="mb-1 flex items-center gap-1">
                <input v-model="row.key" class="h-6 min-w-0 flex-1 rounded border border-line bg-canvas px-1.5 font-mono text-[11px] text-text-main outline-none focus:border-primary/50" placeholder="key"/>
                <input v-model="row.value" class="h-6 min-w-0 flex-1 rounded border border-line bg-canvas px-1.5 font-mono text-[11px] text-text-main outline-none focus:border-primary/50" placeholder="value"/>
                <button class="shrink-0 rounded p-0.5 text-text-dim hover:text-danger" title="删除" @click="removeRow(pub.properties, idx)">
                  <X :size="11"/>
                </button>
              </div>
              <div v-if="pub.properties.length === 0" class="text-[10px] text-text-dim">无自定义属性</div>
            </div>
          </div>

          <div class="flex items-center gap-2">
            <NButton size="small" type="primary" :loading="publishing" @click="requestPublish">
              <template #icon><SendHorizontal :size="12"/></template>
              发布消息
            </NButton>
            <span v-if="isRabbit" class="text-[10px] text-text-dim">Properties 支持 deliveryMode/priority/correlationId/replyTo/expiration/messageId/type/appId/contentEncoding</span>
            <span v-else-if="isRocket" class="text-[10px] text-text-dim">Headers 与 Properties 合并写入 RocketMQ 消息属性</span>
            <span v-else-if="isActiveMQ" class="text-[10px] text-text-dim">Headers/Properties 作为 STOMP SEND 自定义 Header</span>
            <span v-else-if="isKafka" class="text-[10px] text-text-dim">Headers 写入 Kafka Record Headers</span>
          </div>

          <div v-if="publishError" class="rounded border border-danger/40 bg-danger/10 p-2 text-[11px] leading-4 break-all text-danger">
            发布失败: {{ publishError }}
          </div>
          <div v-if="publishResult" class="rounded border border-success/40 bg-success/10 p-2 text-[11px] leading-5 text-text-sub">
            <div class="font-semibold text-success">发布成功</div>
            <div class="grid grid-cols-2 gap-x-4 gap-y-0.5 text-[10px]">
              <div>目标: <span class="font-mono text-text-main">{{ publishResult.target || '-' }}</span></div>
              <div>耗时: <span class="font-mono text-text-main">{{ publishResult.elapsedMs }} ms</span></div>
              <div v-if="publishResult.id">消息 ID: <span class="font-mono text-text-main">{{ publishResult.id }}</span></div>
              <div v-if="publishResult.partition">分区: <span class="font-mono text-text-main">{{ publishResult.partition }}</span></div>
              <div v-if="publishResult.offset">偏移: <span class="font-mono text-text-main">{{ publishResult.offset }}</span></div>
              <div v-if="publishResult.detail" class="col-span-2 break-all">详情: {{ publishResult.detail }}</div>
            </div>
          </div>
        </div>
      </div>

      <!-- 订阅消费面板 -->
      <div v-else-if="activeTab === 'subscribe'" class="flex min-h-0 flex-1 flex-col overflow-hidden">
        <!-- 启动订阅配置 -->
        <div class="shrink-0 space-y-1.5 border-b border-line bg-raised/25 p-2">
          <div class="grid grid-cols-4 gap-2">
            <label class="min-w-0">
              <span class="text-[10px] text-text-dim">{{ isActiveMQ ? '目标 /queue/xxx 或 /topic/xxx' : (isRabbit && subForm.mode === 'exchange' ? '交换机(exchange)' : (isKafka ? '主题(Topic)' : (isRocket ? '主题(Topic)' : '主题(Topic)')) ) }}</span>
              <NInput v-model:value="subTarget" size="small" :placeholder="isActiveMQ ? '/queue/demo' : (isRabbit && subForm.mode === 'exchange' ? '交换机名' : '主题或队列名')"/>
            </label>
            <label class="min-w-0">
              <span class="text-[10px] text-text-dim">模式</span>
              <NSelect v-model:value="subForm.mode" :options="subModeOptions" size="small"/>
            </label>
            <label v-if="needsGroup" class="min-w-0">
              <span class="text-[10px] text-text-dim">{{ isRabbit ? '消费标签(ConsumerTag, 可选)' : '消费组(Group)' }}</span>
              <NInput
                v-model:value="subForm.group"
                size="small"
                :placeholder="isKafka ? '留空自动生成临时消费组' : (isRocket ? '默认 termlink-consumer' : '留空自动生成')"
              />
            </label>
            <label v-if="usesOffset" class="min-w-0">
              <span class="text-[10px] text-text-dim">起始偏移(Offset)</span>
              <NSelect v-model:value="subForm.offset" :options="offsetOptions" size="small"/>
            </label>
            <label v-else class="min-w-0">
              <span class="text-[10px] text-text-dim">缓冲上限(MaxBuffer)</span>
              <input v-model.number="subForm.maxBuffer" type="number" min="1" max="2000" step="10" :class="numInputClass" placeholder="200"/>
            </label>
          </div>
          <div class="grid grid-cols-4 gap-2">
            <label v-if="isKafka && subForm.mode === 'partition'" class="min-w-0">
              <span class="text-[10px] text-text-dim">分区号(>=0)</span>
              <input v-model.number="subForm.partition" type="number" min="0" step="1" :class="numInputClass" placeholder="0"/>
            </label>
            <label v-if="isEmqx" class="min-w-0">
              <span class="text-[10px] text-text-dim">订阅 QoS</span>
              <NSelect v-model:value="subForm.qos" :options="qosOptions" size="small"/>
            </label>
            <label v-if="isRabbit && subForm.mode === 'exchange'" class="min-w-0">
              <span class="text-[10px] text-text-dim">绑定键(Binding Key)</span>
              <NInput v-model:value="subForm.filter" size="small" placeholder="# (默认全部)"/>
            </label>
            <label v-if="isRocket" class="min-w-0">
              <span class="text-[10px] text-text-dim">Tag 过滤表达式</span>
              <NInput v-model:value="subForm.filter" size="small" placeholder="* (默认全部) 或 TagA || TagB"/>
            </label>
            <label v-if="isEmqx || isRabbit || isActiveMQ || isKafka || isRocket" class="min-w-0">
              <span class="text-[10px] text-text-dim">
                {{ isEmqx ? '确认方式(MQTT 自动 ACK)' : (isKafka || isRocket ? '自动提交偏移(AutoCommit)' : '自动确认(AutoAck)') }}
              </span>
              <div class="flex h-7 items-center">
                <NSwitch v-model:value="subForm.autoAck" size="small" :disabled="isEmqx"/>
                <span class="ml-2 text-[10px] text-text-dim">
                  {{ subForm.autoAck || isEmqx ? '自动确认' : '手动 Ack/Nack' }}
                </span>
              </div>
            </label>
            <label v-if="usesOffset" class="min-w-0">
              <span class="text-[10px] text-text-dim">缓冲上限(MaxBuffer)</span>
              <input v-model.number="subForm.maxBuffer" type="number" min="1" max="2000" step="10" :class="numInputClass" placeholder="200"/>
            </label>
            <div class="flex items-end pb-0.5">
              <NButton size="small" type="primary" :loading="startingSub" @click="startSubscribe">
                <template #icon><Activity :size="12"/></template>
                启动订阅
              </NButton>
            </div>
          </div>
        </div>

        <div class="flex min-h-0 flex-1 overflow-hidden">
          <!-- 活跃订阅列表 -->
          <div class="flex w-[228px] shrink-0 flex-col border-r border-line">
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
                <div v-if="subSummary(s)" class="truncate text-[10px] text-text-dim" :title="subSummary(s)">{{ subSummary(s) }}</div>
                <div class="flex items-center gap-2 text-[10px] text-text-sub">
                  <span>收到 {{ s.received }}</span>
                  <span>缓冲 {{ s.buffered }}/{{ s.maxBuffer || 200 }}</span>
                </div>
                <div v-if="s.lastError" class="break-all text-[9px] text-danger" :title="s.lastError">{{ s.lastError }}</div>
              </div>
              <div v-if="subscriptions.length === 0" class="px-1 py-2 text-[10px] leading-4 text-text-dim">
                暂无活跃订阅, 在上方填写目标后启动订阅。
              </div>
            </div>
          </div>

          <!-- 消息流 + 详情 -->
          <div class="flex min-w-0 flex-1 flex-col overflow-hidden">
            <div class="flex h-7 shrink-0 items-center gap-1.5 border-b border-line/70 px-2 text-[11px]">
              <span class="font-semibold text-text-sub">消息流</span>
              <span class="rounded bg-raised px-1 text-[10px] text-text-dim">{{ messages.length }}</span>
              <span v-if="loadingMessages" class="animate-pulse text-[10px] text-primary">加载中…</span>
              <span v-if="currentSub" class="truncate text-[10px] text-text-dim">
                目标 {{ currentSub.target }}{{ currentSub.canAck ? ' · 支持手动 Ack/Nack' : '' }}
              </span>
              <div class="ml-auto flex shrink-0 items-center gap-1">
                <NButton size="tiny" :disabled="!selectedSubId || messages.length === 0" title="仅清空本地缓冲，不影响服务端消息" @click="requestClearMessages">
                  清空本地
                </NButton>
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
                  <span class="w-[138px] shrink-0 truncate font-mono text-text-dim" :title="m.timestamp">{{ fmtTime(m.timestamp) }}</span>
                  <span class="max-w-[160px] shrink-0 truncate font-mono text-text-sub" :title="m.destination">{{ m.destination }}</span>
                  <span class="min-w-0 flex-1 truncate font-mono text-text-main">{{ bodyPreview(m) }}</span>
                  <span v-if="m.partition !== undefined" class="shrink-0 text-[9px] text-text-dim">P{{ m.partition }}#{{ m.offset ?? 0 }}</span>
                  <span v-if="m.qos" class="shrink-0 text-[9px] text-text-dim">QoS{{ m.qos }}</span>
                  <span v-if="m.retain" class="shrink-0 text-[9px] text-warn">RETAIN</span>
                  <span v-if="ackStates[m.id]" class="shrink-0 text-[9px]" :class="ackStates[m.id] === 'acked' ? 'text-success' : 'text-danger'">
                    {{ ackStates[m.id] === 'acked' ? '已ACK' : '已NACK' }}
                  </span>
                  <span class="shrink-0 text-[9px] text-text-dim">{{ fmtBytes(m.size) }}</span>
                </div>
              </div>
              <div v-if="displayMessages.length === 0" class="flex h-full min-h-[80px] items-center justify-center text-[11px] text-text-dim">
                {{ selectedSubId ? '等待消息到达…' : '请选择一个活跃订阅查看消息' }}
              </div>
            </div>

            <!-- 消息详情 -->
            <div class="flex h-[46%] min-h-[170px] shrink-0 flex-col border-t border-line">
              <template v-if="currentMsg">
                <div class="flex h-7 shrink-0 items-center gap-1.5 border-b border-line/60 bg-raised/25 px-2 text-[10px]">
                  <span class="font-semibold text-text-sub">消息详情</span>
                  <span class="truncate font-mono text-text-dim" :title="currentMsg.id">{{ currentMsg.id }}</span>
                  <div class="ml-auto flex shrink-0 items-center gap-1">
                    <template v-if="currentSub && currentSub.canAck && !ackStates[currentMsg.id]">
                      <NButton size="tiny" type="success" @click="requestAck(currentMsg, true)">Ack 确认</NButton>
                      <NButton size="tiny" type="warning" @click="requestAck(currentMsg, false)">Nack 重投</NButton>
                    </template>
                    <NButton size="tiny" @click="copyMessageBody(currentMsg)">
                      <template #icon><Copy :size="10"/></template>
                      复制
                    </NButton>
                    <NButton size="tiny" @click="downloadMessageBody(currentMsg)">
                      <template #icon><Download :size="10"/></template>
                      下载
                    </NButton>
                  </div>
                </div>
                <div class="flex min-h-0 flex-1 overflow-hidden">
                  <div class="min-w-0 flex-1 overflow-auto bg-canvas/60 p-2">
                    <div v-if="currentMsg.truncated" class="mb-1 text-[10px] text-warn">消息体超过 256KB 已截断显示</div>
                    <pre class="font-mono text-[11px] leading-4 whitespace-pre-wrap break-all text-text-main">{{ currentMsg.body }}</pre>
                  </div>
                  <div class="w-[280px] shrink-0 overflow-y-auto border-l border-line/60 p-2 text-[10px]">
                    <div class="grid grid-cols-[68px_1fr] gap-x-2 gap-y-0.5">
                      <span class="text-text-dim">目标</span><span class="break-all font-mono text-text-main">{{ currentMsg.destination }}</span>
                      <span class="text-text-dim">时间</span><span class="break-all font-mono text-text-main">{{ fmtTime(currentMsg.timestamp) }}</span>
                      <span class="text-text-dim">大小</span><span class="font-mono text-text-main">{{ fmtBytes(currentMsg.size) }}</span>
                      <span class="text-text-dim">编码</span><span class="font-mono text-text-main">{{ currentMsg.bodyEncoding || 'utf8' }}</span>
                      <template v-if="currentMsg.contentType">
                        <span class="text-text-dim">ContentType</span><span class="break-all font-mono text-text-main">{{ currentMsg.contentType }}</span>
                      </template>
                      <template v-if="currentMsg.partition !== undefined">
                        <span class="text-text-dim">分区</span><span class="font-mono text-text-main">{{ currentMsg.partition }}</span>
                      </template>
                      <template v-if="currentMsg.offset !== undefined">
                        <span class="text-text-dim">偏移</span><span class="font-mono text-text-main">{{ currentMsg.offset }}</span>
                      </template>
                      <template v-if="currentMsg.qos">
                        <span class="text-text-dim">QoS</span><span class="font-mono text-text-main">{{ currentMsg.qos }}</span>
                      </template>
                      <template v-if="currentMsg.deliveryTag">
                        <span class="text-text-dim">DeliveryTag</span><span class="font-mono text-text-main">{{ currentMsg.deliveryTag }}</span>
                      </template>
                      <template v-if="currentMsg.redelivered">
                        <span class="text-text-dim">重投递</span><span class="font-mono text-warn">是</span>
                      </template>
                    </div>
                    <div v-if="headerEntries(currentMsg).length" class="mt-1.5">
                      <div class="mb-0.5 font-semibold text-text-dim">Headers</div>
                      <div v-for="row in headerEntries(currentMsg)" :key="`dh-${row.key}`" class="flex gap-1 break-all">
                        <span class="shrink-0 font-mono text-primary">{{ row.key }}</span>
                        <span class="min-w-0 font-mono text-text-main">{{ row.value }}</span>
                      </div>
                    </div>
                    <div v-if="propEntries(currentMsg).length" class="mt-1.5">
                      <div class="mb-0.5 font-semibold text-text-dim">Properties</div>
                      <div v-for="row in propEntries(currentMsg)" :key="`dp-${row.key}`" class="flex gap-1 break-all">
                        <span class="shrink-0 font-mono text-primary">{{ row.key }}</span>
                        <span class="min-w-0 font-mono text-text-main">{{ row.value }}</span>
                      </div>
                    </div>
                  </div>
                </div>
              </template>
              <div v-else class="flex flex-1 items-center justify-center text-[11px] text-text-dim">
                选择一条消息查看正文、Headers 与属性
              </div>
            </div>
          </div>
        </div>
      </div>

      <!-- EMQX 概览 -->
      <div v-else-if="activeTab === 'overview'" class="min-h-0 flex-1 overflow-y-auto p-3">
        <div class="flex items-center gap-2 pb-2">
          <span class="text-[12px] font-semibold text-text-main">EMQX 集群概览</span>
          <NButton size="tiny" :loading="overviewLoading" @click="loadOverview()">
            <template #icon><RefreshCw :size="11"/></template>
            刷新
          </NButton>
          <span class="text-[10px] text-text-dim">数据来源: EMQX 5 Management API(/api/v5/status、stats、nodes)</span>
        </div>
        <template v-if="overview && overview.available">
          <div class="grid grid-cols-5 gap-2">
            <div class="rounded border border-line bg-raised/30 p-2">
              <div class="text-[10px] text-text-dim">节点状态</div>
              <div class="mt-1 truncate text-[13px] font-semibold text-success" :title="overview.nodeStatus">{{ overview.nodeStatus || '-' }}</div>
            </div>
            <div class="rounded border border-line bg-raised/30 p-2">
              <div class="text-[10px] text-text-dim">版本</div>
              <div class="mt-1 font-mono text-[13px] font-semibold text-text-main">{{ overview.version || '-' }}</div>
            </div>
            <div class="rounded border border-line bg-raised/30 p-2">
              <div class="text-[10px] text-text-dim">连接数</div>
              <div class="mt-1 font-mono text-[13px] font-semibold text-primary">{{ overview.connections }}</div>
            </div>
            <div class="rounded border border-line bg-raised/30 p-2">
              <div class="text-[10px] text-text-dim">订阅数</div>
              <div class="mt-1 font-mono text-[13px] font-semibold text-primary">{{ overview.subscriptions }}</div>
            </div>
            <div class="rounded border border-line bg-raised/30 p-2">
              <div class="text-[10px] text-text-dim">主题数</div>
              <div class="mt-1 font-mono text-[13px] font-semibold text-primary">{{ overview.topics }}</div>
            </div>
          </div>
        </template>
        <div v-else class="rounded border border-line/70 bg-raised/20 p-3 text-[11px] leading-5 text-text-sub">
          <div class="font-semibold text-warn">Management API 不可用</div>
          <div class="break-all">{{ overview?.error || '尚未获取概览数据' }}</div>
          <div class="mt-1 text-[10px] text-text-dim">
            如需集群概览, 请在会话高级属性中新增敏感键 <span class="font-mono text-text-sub">apiKey</span> 与
            <span class="font-mono text-text-sub">apiSecret</span>(EMQX 5 Dashboard → API 密钥), 并确保 Management API 端口(默认 18083)可达。
          </div>
        </div>
      </div>
    </section>

    <!-- 目标表单弹窗 -->
    <ModalFrame v-model:show="destDialog.show" :title="destDialog.mode === 'create' ? '新建目标' : `修改目标 — ${destForm.name}`" :width="520">
      <div class="space-y-2 text-[11px]">
        <div class="grid grid-cols-2 gap-2">
          <label>
            <span class="text-text-dim">目标名称</span>
            <NInput v-model:value="destForm.name" size="small" :disabled="destDialog.mode === 'update'" placeholder="名称/主题名"/>
          </label>
          <label v-if="isRabbit">
            <span class="text-text-dim">类型</span>
            <NSelect v-model:value="destForm.type" :options="destTypeOptions" size="small" :disabled="destDialog.mode === 'update'"/>
          </label>
          <template v-else-if="isKafka">
            <label>
              <span class="text-text-dim">分区数(partitions)</span>
              <input v-model.number="destForm.partitions" type="number" min="1" step="1" :class="numInputClass" placeholder="1"/>
            </label>
            <label>
              <span class="text-text-dim">副本因子(replicationFactor)</span>
              <input v-model.number="destForm.replicationFactor" type="number" min="1" step="1" :class="numInputClass" placeholder="1" :disabled="destDialog.mode === 'update'"/>
            </label>
          </template>
          <template v-else-if="isRocket">
            <label>
              <span class="text-text-dim">队列数(Read/Write Queue Nums)</span>
              <input v-model.number="destForm.partitions" type="number" min="1" step="1" :class="numInputClass" placeholder="4"/>
            </label>
            <label class="flex items-end pb-1">
              <span class="flex items-center gap-2 text-[11px] text-text-dim">
                <NSwitch v-model:value="destForm.order" size="small"/>
                顺序消息(Order)
              </span>
            </label>
          </template>
        </div>
        <template v-if="isRabbit">
          <div class="grid grid-cols-3 gap-2">
            <label v-if="destForm.type === 'exchange'">
              <span class="text-text-dim">交换机类型</span>
              <NSelect v-model:value="destForm.exchangeType" :options="exchangeTypeOptions" size="small" :disabled="destDialog.mode === 'update'"/>
            </label>
            <label class="flex items-end pb-1">
              <span class="flex items-center gap-2 text-[11px] text-text-dim">
                <NSwitch v-model:value="destForm.durable" size="small"/>
                持久化(durable)
              </span>
            </label>
            <label class="flex items-end pb-1">
              <span class="flex items-center gap-2 text-[11px] text-text-dim">
                <NSwitch v-model:value="destForm.autoDelete" size="small"/>
                自动删除(autoDelete)
              </span>
            </label>
          </div>
          <label class="block">
            <span class="text-text-dim">参数(arguments JSON 对象, 可选, 如 x-message-ttl / x-max-length)</span>
            <textarea v-model="destForm.arguments" spellcheck="false" class="mt-0.5 h-20 w-full resize-none rounded border border-line bg-canvas p-1.5 font-mono text-[11px] text-text-main outline-none focus:border-primary/50" placeholder="{}"/>
          </label>
          <div class="text-[10px] text-text-dim">修改队列/交换机时请保持与现有 durable/arguments 兼容, 变更不兼容属性会被 Broker 拒绝。</div>
        </template>
        <template v-else-if="isKafka">
          <label class="block">
            <span class="text-text-dim">主题配置(configs JSON 对象, 可选, 如 retention.ms / cleanup.policy; 仅修改时生效)</span>
            <textarea v-model="destForm.configs" spellcheck="false" class="mt-0.5 h-20 w-full resize-none rounded border border-line bg-canvas p-1.5 font-mono text-[11px] text-text-main outline-none focus:border-primary/50" placeholder='{"retention.ms":"3600000"}'/>
          </label>
          <div v-if="destDialog.mode === 'update'" class="text-[10px] text-text-dim">修改分区数仅支持增加; 配置值将增量更新。</div>
        </template>
        <template v-else-if="isRocket">
          <div class="text-[10px] text-text-dim">创建主题需要 NameServer 可达并获取到 Broker 地址; 每个队列数同时应用于读写队列。</div>
        </template>
      </div>
      <template #footer>
        <NButton size="small" :disabled="destSaving" @click="destDialog.show = false">取消</NButton>
        <NButton size="small" type="primary" :loading="destSaving" @click="submitDest">
          {{ destDialog.mode === 'create' ? '创建' : '保存修改' }}
        </NButton>
      </template>
    </ModalFrame>

    <!-- 发布确认 -->
    <ConfirmDialog
      :show="!!pendingPublish"
      title="确认发布消息"
      :message="pendingPublish?.summary || ''"
      confirm-text="确认发布"
      @update:show="(v: boolean) => { if (!v) pendingPublish = null }"
      @confirm="doPublish"
    />

    <!-- 删除/清空目标确认 -->
    <ConfirmDialog
      v-model:show="destConfirm.show"
      :title="destConfirmTitle"
      :message="destConfirmMessage"
      :confirm-text="destConfirm.kind === 'purge' ? '确认清空' : '确认删除'"
      :busy="destConfirm.busy"
      danger
      @confirm="doDestConfirm"
    />

    <!-- 停止订阅确认 -->
    <ConfirmDialog
      v-model:show="stopConfirm.show"
      title="停止订阅"
      :message="`确认停止订阅「${stopConfirm.sub?.target || ''}」？停止后将不再接收新消息。`"
      confirm-text="停止订阅"
      :busy="stopConfirm.busy"
      danger
      @confirm="doStopSub"
    />

    <!-- 清空本地缓冲确认 -->
    <ConfirmDialog
      v-model:show="clearConfirm.show"
      title="清空本地消息缓冲"
      message="仅清空本地内存中缓存的消息列表, 不会删除服务端消息。确认继续？"
      confirm-text="确认清空"
      :busy="clearConfirm.busy"
      danger
      @confirm="doClearMessages"
    />

    <!-- Ack/Nack 确认 -->
    <ConfirmDialog
      v-model:show="ackConfirm.show"
      :title="ackConfirm.ack ? '确认消息(Ack)' : '拒绝消息(Nack)'"
      :message="ackConfirm.ack
        ? '确认该消息已处理，Broker 将不再重新投递。确认继续？'
        : '拒绝该消息，Broker 将重新投递或转入死信队列。确认继续？'"
      :confirm-text="ackConfirm.ack ? '确认 Ack' : '确认 Nack'"
      :busy="ackConfirm.busy"
      :danger="!ackConfirm.ack"
      @confirm="doAckConfirm"
    />
  </div>
</template>
