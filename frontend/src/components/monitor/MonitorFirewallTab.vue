<script lang="ts" setup>
/**
 * 监控-防火墙页(REQ-10):
 * - firewalld: 顶部摘要(类型/运行状态/默认 zone/panic/zone 计数) + 权限提示;
 *   zone 选择(活跃/默认/target) + 分类型区块展示(服务/端口/富规则/源地址/接口/伪装);
 *   服务、端口、富规则的增删, 设默认 zone、重载配置、panic 开关(全部二次确认);
 *   支持「运行时 / 永久(--permanent)」写入选择, 永久写入后提示需重载生效;
 * - iptables / ufw / nftables: 保持扁平规则只读列表 + 置顶展示(本轮不提供写操作)。
 */
import {computed, onMounted, ref, watch} from 'vue'
import {NButton, useDialog, useMessage} from 'naive-ui'
import {AlertTriangle, Plus, RefreshCw, Shield, ShieldCheck, ShieldOff, Trash2, X} from 'lucide-vue-next'
import {model} from '@/bridge/models'
import {MonitorCanWrite, MonitorFirewallRule} from '@/bridge'
import ModalFrame from '@/components/common/ModalFrame.vue'
import MonitorDataTable, {type MonitorColumn} from './MonitorDataTable.vue'
import MonitorSummaryBar, {type SummaryItem} from './MonitorSummaryBar.vue'

const props = defineProps<{
  connId: string
  firewall: model.FirewallInfo
  pins: string[]
  loading?: boolean
  error?: string
  lastAt?: number
  unavailable?: boolean
  /** 当前查看类型覆盖: 空=自动(优先 firewalld) / firewalld / ufw / nftables / iptables */
  kind?: string
}>()
const emit = defineEmits<{'toggle-pin': [key: string]; changed: []; refresh: []; 'select-kind': [kind: string]}>()
const message = useMessage()
const dialog = useDialog()

const busy = ref(false)
/** 是否具备写权限(root 或 sudo 监控提权) */
const canWrite = ref(false)
const writeMsg = ref('正在检查写权限…')
/** 写入模式: false=仅运行时, true=永久(--permanent, 需重载生效) */
const permanent = ref(false)

const fwType = computed(() => (props.firewall?.type || '').toLowerCase())
const typeLabel = computed(() => {
  const map: Record<string, string> = {firewalld: 'firewalld', ufw: 'UFW', iptables: 'iptables', nftables: 'nftables'}
  return map[fwType.value] || fwType.value || '未知'
})
const isFirewalld = computed(() => fwType.value === 'firewalld')

/** 防火墙类型展示顺序(与后端自动探测优先级一致, 优先 firewalld) */
const KIND_ORDER = ['firewalld', 'ufw', 'nftables', 'iptables'] as const
function kindName(k: string): string {
  const map: Record<string, string> = {firewalld: 'firewalld', ufw: 'UFW', nftables: 'nftables', iptables: 'iptables'}
  return map[k] || k
}
/** 可切换的防火墙类型(主机已安装 + 当前展示/已选类型, 按优先级排序) */
const kindOptions = computed<string[]>(() => {
  const set = new Set<string>()
  for (const k of props.firewall?.available || []) set.add(String(k).toLowerCase())
  if (fwType.value && fwType.value !== 'unknown') set.add(fwType.value)
  if (props.kind) set.add(props.kind.toLowerCase())
  return KIND_ORDER.filter((k) => set.has(k))
})
function onKindChange(e: Event) {
  emit('select-kind', (e.target as HTMLSelectElement).value)
}
const autoKindLabel = computed(() => {
  if (props.kind) return ''
  return fwType.value && fwType.value !== 'unknown' ? `(${typeLabel.value})` : ''
})
const zones = computed<model.FirewallZone[]>(() => props.firewall?.zones || [])
const defaultZone = computed(() => props.firewall?.defaultZone || '')
const panicOn = computed(() => Boolean(props.firewall?.panic))
const activeCount = computed(() => zones.value.filter((z) => z.active).length)
const isEmpty = computed(() => Boolean(props.unavailable) || !fwType.value || fwType.value === 'unknown')

/** 当前选中 zone(默认 zone 优先, 其次首个活跃 zone, 再否则列表首个) */
const selectedZone = ref('')
const currentZone = computed<model.FirewallZone | null>(() => {
  if (!zones.value.length) return null
  return zones.value.find((z) => z.name === selectedZone.value) || zones.value.find((z) => z.name === defaultZone.value) || zones.value[0]
})

watch(zones, (list) => {
  if (!list.length) {
    selectedZone.value = ''
    return
  }
  if (list.some((z) => z.name === selectedZone.value)) return
  selectedZone.value = list.find((z) => z.name === defaultZone.value)?.name
    || list.find((z) => z.active)?.name
    || list[0].name
}, {immediate: true})

/* ---- 权限检查 ---- */
async function checkPermission() {
  if (!props.connId) return
  try {
    canWrite.value = await MonitorCanWrite(props.connId)
    writeMsg.value = canWrite.value ? '' : '权限不足: 当前账号非 root 且未开启 sudo 提权(需在会话中启用自动提权并勾选「监控」)'
  } catch (e) {
    canWrite.value = false
    writeMsg.value = String(e)
  }
}

onMounted(() => void checkPermission())
watch(() => props.connId, () => {
  canWrite.value = false
  writeMsg.value = '正在检查写权限…'
  void checkPermission()
})

/* ---- 摘要 ---- */
const summaryItems = computed<SummaryItem[]>(() => {
  if (!isFirewalld.value) {
    return [
      {label: '规则', value: props.firewall?.rules?.length || 0},
      {label: '状态', value: props.firewall?.running ? '运行中' : '已停止', cls: props.firewall?.running ? 'text-success' : 'text-warn'}
    ]
  }
  return [
    {label: '默认 zone', value: defaultZone.value || '-'},
    {label: '分区', value: zones.value.length},
    {label: '活跃', value: activeCount.value, cls: activeCount.value ? 'text-success' : 'text-text-dim'},
    {label: 'panic', value: panicOn.value ? '开启' : '关闭', cls: panicOn.value ? 'text-danger' : 'text-text-dim'}
  ]
})

/* ---- 写操作 ---- */
function modeLabel(): string {
  return permanent.value ? '永久(--permanent, 需重载生效)' : '运行时(立即生效)'
}

/** 执行 firewalld 管理动作, 返回是否成功。 */
async function runRule(action: string, zone: string, value: string): Promise<boolean> {
  if (!canWrite.value) {
    message.warning(writeMsg.value || '权限不足, 无法执行写操作')
    return false
  }
  busy.value = true
  try {
    const out = await MonitorFirewallRule(props.connId, action, zone, value, permanent.value, true)
    if (out && out.trim()) message.success(out.trim().slice(0, 500))
    else message.success('操作已完成')
    emit('changed')
    return true
  } catch (e) {
    message.error(String(e).slice(0, 600))
    return false
  } finally {
    busy.value = false
  }
}

function confirmRule(title: string, content: string, positiveText: string, action: string, zone: string, value: string) {
  dialog.warning({
    title,
    content,
    positiveText,
    negativeText: '取消',
    onPositiveClick: () => runRule(action, zone, value)
  })
}

/* ---- 服务/端口/富规则删除 ---- */
function removeService(z: model.FirewallZone, name: string) {
  confirmRule(
    '移除服务',
    `确认从 zone「${z.name}」移除服务「${name}」?\n写入模式: ${modeLabel()}`,
    '移除',
    'remove-service', z.name, name
  )
}

function removePort(z: model.FirewallZone, port: string) {
  confirmRule(
    '移除端口',
    `确认从 zone「${z.name}」移除端口「${port}」?\n写入模式: ${modeLabel()}`,
    '移除',
    'remove-port', z.name, port
  )
}

function removeRich(z: model.FirewallZone, rule: string) {
  confirmRule(
    '移除富规则',
    `确认从 zone「${z.name}」移除富规则?\n${rule}\n写入模式: ${modeLabel()}`,
    '移除',
    'remove-rich', z.name, rule
  )
}

function setDefaultZone(z: model.FirewallZone) {
  dialog.warning({
    title: '设置默认 zone',
    content: `确认将默认 zone 设置为「${z.name}」?(写入永久配置, 新连接/未绑定网卡的流量将使用该 zone)`,
    positiveText: '设为默认',
    negativeText: '取消',
    onPositiveClick: () => runRule('set-default-zone', z.name, '')
  })
}

function reloadConfig() {
  dialog.warning({
    title: '重载防火墙配置',
    content: '确认执行 firewall-cmd --reload 重载 firewalld 配置?\n已建立的连接保持不断, 新规则立即生效。',
    positiveText: '重载',
    negativeText: '取消',
    onPositiveClick: () => runRule('reload', '', '')
  })
}

function togglePanic() {
  if (panicOn.value) {
    dialog.warning({
      title: '解除 panic 模式',
      content: '确认解除 panic 应急模式(firewall-cmd --panic-off)?\n解除后防火墙恢复按配置放行流量。',
      positiveText: '解除 panic',
      negativeText: '取消',
      onPositiveClick: () => runRule('panic-off', '', '')
    })
    return
  }
  dialog.warning({
    title: '开启 panic 应急模式(高危)',
    content: '确认开启 panic 模式(firewall-cmd --panic-on)?\n开启后所有网络流量将被丢弃, 可能导致当前 SSH 连接断开且无法远程恢复, 需本地控制台执行 firewall-cmd --panic-off 解除。',
    positiveText: '仍要开启',
    negativeText: '取消',
    onPositiveClick: () => runRule('panic-on', '', '')
  })
}

/* ---- 添加弹窗 ---- */
const addOpen = ref(false)
const addKind = ref<'service' | 'port' | 'rich'>('service')
const addService = ref('')
const addPort = ref('')
const addProto = ref<'tcp' | 'udp' | 'sctp'>('tcp')
const addRich = ref('')

const QUICK_SERVICES = ['ssh', 'http', 'https', 'dns', 'ntp', 'mysql', 'postgresql', 'redis']
const RICH_TEMPLATES: {label: string; text: string}[] = [
  {label: '允许网段访问服务', text: 'rule family="ipv4" source address="192.168.1.0/24" service name="ssh" accept'},
  {label: '允许网段访问端口', text: 'rule family="ipv4" source address="192.168.1.0/24" port port="8080" protocol="tcp" accept'},
  {label: '拒绝指定 IP', text: 'rule family="ipv4" source address="10.0.0.5" reject'}
]

function openAdd(kind: 'service' | 'port' | 'rich') {
  if (!canWrite.value) {
    message.warning(writeMsg.value || '权限不足, 无法添加规则')
    return
  }
  if (!currentZone.value) {
    message.warning('请先选择 zone')
    return
  }
  addKind.value = kind
  addService.value = ''
  addPort.value = ''
  addProto.value = 'tcp'
  addRich.value = ''
  addOpen.value = true
}

function submitAdd() {
  const z = currentZone.value
  if (!z) return
  let value = ''
  let action = ''
  let title = ''
  let text = ''
  if (addKind.value === 'service') {
    const name = addService.value.trim()
    if (!/^[A-Za-z0-9_.@:-]{1,64}$/.test(name)) {
      message.warning('请输入合法的服务名(如 ssh / http / 自定义服务)')
      return
    }
    value = name
    action = 'add-service'
    title = '添加服务'
    text = `确认向 zone「${z.name}」添加服务「${name}」?\n写入模式: ${modeLabel()}`
  } else if (addKind.value === 'port') {
    const port = addPort.value.trim().replace(/\s+/g, '')
    if (!/^\d{1,5}(-\d{1,5})?$/.test(port)) {
      message.warning('端口格式不正确(示例 8080 或 8000-8010)')
      return
    }
    const nums = port.split('-').map((s) => Number(s))
    if (nums.some((n) => n < 1 || n > 65535) || (nums.length === 2 && nums[0] > nums[1])) {
      message.warning('端口需在 1-65535 之间, 且范围起始不大于结束')
      return
    }
    value = `${port}/${addProto.value}`
    action = 'add-port'
    title = '添加端口'
    text = `确认向 zone「${z.name}」添加端口「${value}」?\n写入模式: ${modeLabel()}`
  } else {
    const rule = addRich.value.trim()
    if (!rule.startsWith('rule ') || rule.length > 1024) {
      message.warning('富规则需以 rule 开头(如 rule family="ipv4" ... accept), 长度不超过 1024')
      return
    }
    value = rule
    action = 'add-rich'
    title = '添加富规则'
    text = `确认向 zone「${z.name}」添加富规则?\n${rule}\n写入模式: ${modeLabel()}`
  }
  dialog.warning({
    title,
    content: text,
    positiveText: '添加',
    negativeText: '取消',
    onPositiveClick: async () => {
      const ok = await runRule(action, z.name, value)
      if (ok) addOpen.value = false
      return ok
    }
  })
}

/* ---- 非 firewalld: 扁平规则只读表格 ---- */
const columns: MonitorColumn[] = [
  {key: 'name', label: '名称/规则', width: 150, text: (r: model.FirewallRule) => r.name || r.id || '-'},
  {key: 'enabled', label: '状态', width: 66, align: 'center', text: (r: model.FirewallRule) => r.enabled ? '启用' : '停用'},
  {key: 'port', label: '端口', width: 110, text: (r: model.FirewallRule) => r.port || '-'},
  {key: 'protocol', label: '协议', width: 80, align: 'center', text: (r: model.FirewallRule) => (r.protocol || 'any').toUpperCase()},
  {key: 'direction', label: '方向', width: 80, align: 'center', text: (r: model.FirewallRule) => r.direction === 'outbound' ? '出站' : '入站'},
  {key: 'action', label: '动作', width: 80, align: 'center', text: (r: model.FirewallRule) => r.action || '-'},
  {key: 'source', label: '来源', width: 130, text: (r: model.FirewallRule) => r.source || 'any'},
  {key: 'raw', label: '原始规则', width: 240, text: (r: model.FirewallRule) => r.raw || '-'}
]
const keyOf = (r: model.FirewallRule) => r.id || r.raw || `${r.name}:${r.port}`
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <!-- 类型/状态头 -->
    <div class="mb-1.5 flex shrink-0 flex-wrap items-center gap-2 rounded-md border border-line bg-raised/50 px-2.5 py-1.5">
      <Shield :size="16" :class="firewall?.running ? 'text-success' : 'text-text-dim'"/>
      <div class="min-w-0">
        <div class="flex items-center gap-1.5">
          <span class="text-[12px] font-semibold text-text-main">{{ typeLabel }} 防火墙</span>
          <span class="rounded px-1 text-[9px]" :class="firewall?.running ? 'bg-success/15 text-success' : 'bg-warn/15 text-warn'">{{ firewall?.status || (firewall?.running ? 'running' : '未知') }}</span>
          <span v-if="isFirewalld && panicOn" class="flex items-center gap-0.5 rounded bg-danger/15 px-1 text-[9px] text-danger"><AlertTriangle :size="9"/> panic 模式</span>
        </div>
        <div class="text-[10px] text-text-dim">{{ firewall?.message || `默认 zone: ${defaultZone || '-'} · 共 ${zones.length || firewall?.rules?.length || 0} 项` }}</div>
      </div>
      <div class="ml-auto flex flex-wrap items-center gap-1">
        <span class="text-[10px] text-text-dim">查看</span>
        <select
          class="h-[22px] rounded border border-line bg-canvas px-1 text-[10px] text-text-sub outline-none"
          :value="props.kind || ''"
          title="切换查看的防火墙类型(自动模式优先 firewalld)"
          @change="onKindChange"
        >
          <option value="">自动{{ autoKindLabel }}</option>
          <option v-for="k in kindOptions" :key="k" :value="k">{{ kindName(k) }}</option>
        </select>
        <button
          class="flex items-center gap-1 rounded px-1.5 py-0.5 text-[10px] text-text-sub hover:bg-white/10 hover:text-text-main"
          :disabled="busy || loading"
          title="重新采样防火墙状态"
          @click="emit('refresh')"
        ><RefreshCw :size="11" :class="loading ? 'animate-spin' : ''"/>刷新</button>
        <template v-if="isFirewalld">
          <button
            class="flex items-center gap-1 rounded px-1.5 py-0.5 text-[10px] text-primary hover:bg-primary/10 disabled:cursor-not-allowed disabled:opacity-40"
            :disabled="busy || !canWrite"
            :title="canWrite ? '重载 firewalld 配置(确认)' : writeMsg"
            @click="reloadConfig"
          >重载配置</button>
          <button
            class="flex items-center gap-1 rounded px-1.5 py-0.5 text-[10px] disabled:cursor-not-allowed disabled:opacity-40"
            :class="panicOn ? 'text-success hover:bg-success/10' : 'text-danger hover:bg-danger/10'"
            :disabled="busy || !canWrite"
            :title="canWrite ? (panicOn ? '解除 panic 模式(确认)' : '开启 panic 应急模式(高风险, 会断网/断 SSH)') : writeMsg"
            @click="togglePanic"
          ><component :is="panicOn ? ShieldCheck : ShieldOff" :size="11"/>{{ panicOn ? '解除 panic' : '应急 panic' }}</button>
        </template>
      </div>
    </div>

    <!-- 权限不足提示 -->
    <div v-if="isFirewalld && !canWrite && !isEmpty" class="mb-1.5 flex shrink-0 items-center gap-1.5 rounded border border-warn/40 bg-warn/10 px-2 py-1 text-[10px] text-warn">
      <AlertTriangle :size="11" class="shrink-0"/>
      <span class="min-w-0 flex-1 break-all">{{ writeMsg || '权限不足: 写操作需 root 或在会话中启用 sudo 提权并勾选「监控」' }}</span>
      <button class="shrink-0 rounded border border-warn/40 px-1.5 py-0.5 hover:bg-warn/20" :disabled="busy" @click="checkPermission">重新检查</button>
    </div>

    <!-- 摘要条 -->
    <MonitorSummaryBar
      :items="summaryItems"
      :loading="loading"
      :error="error"
      :last-at="lastAt"
      :note="isFirewalld ? (permanent ? '写入模式: 永久(--permanent, 需重载生效)' : '写入模式: 运行时(立即生效)') : '只读展示'"
      :refreshable="false"
    />

    <!-- 不可用兜底 -->
    <div v-if="isEmpty" class="py-10 text-center text-xs text-text-dim">
      {{ firewall?.message || '该主机未检测到可用防火墙或当前账号无权限' }}
    </div>

    <!-- firewalld 分区视图 -->
    <template v-else-if="isFirewalld">
      <!-- zone 选择与写入模式 -->
      <div class="mb-1.5 flex shrink-0 flex-wrap items-center gap-1.5">
        <span class="text-[10px] text-text-dim">分区 zone</span>
        <select
          v-model="selectedZone"
          class="h-[24px] min-w-[130px] rounded border border-line bg-canvas px-1.5 text-[11px] text-text-main outline-none"
        >
          <option v-for="z in zones" :key="z.name" :value="z.name">
            {{ z.name }}{{ z.name === defaultZone ? ' (默认)' : '' }}{{ z.active ? ' ●' : '' }}
          </option>
        </select>
        <template v-if="currentZone">
          <span class="flex items-center gap-1">
            <span class="rounded px-1 text-[9px]" :class="currentZone.active ? 'bg-success/15 text-success' : 'bg-line/50 text-text-dim'">{{ currentZone.active ? '活跃' : '未激活' }}</span>
            <span v-if="currentZone.name === defaultZone" class="rounded bg-primary/15 px-1 text-[9px] text-primary">默认 zone</span>
            <span class="rounded bg-line/40 px-1 text-[9px] text-text-sub">target: {{ currentZone.target || '-' }}</span>
          </span>
          <button
            v-if="currentZone.name !== defaultZone"
            class="rounded border border-line px-1.5 py-0.5 text-[10px] text-text-sub hover:border-primary/40 hover:text-primary disabled:cursor-not-allowed disabled:opacity-40"
            :disabled="busy || !canWrite"
            :title="canWrite ? '设置该 zone 为默认 zone(永久配置)' : writeMsg"
            @click="setDefaultZone(currentZone)"
          >设为默认</button>
        </template>
        <label class="ml-auto flex cursor-pointer items-center gap-1 text-[10px] text-text-sub" :title="'不勾选: 仅当前运行时生效; 勾选: 写入永久配置(--permanent), 需重载配置后生效'">
          <input v-model="permanent" type="checkbox" class="accent-[var(--tl-primary)]"/>
          永久写入(--permanent)
        </label>
      </div>

      <div v-if="!zones.length" class="py-8 text-center text-xs text-text-dim">firewalld 已运行, 但未读取到 zone 配置(可尝试刷新或检查 firewall-cmd --list-all-zones 权限)</div>
      <div v-else-if="currentZone" class="min-h-0 flex-1 space-y-2 overflow-y-auto pr-1">
        <!-- 服务 / 端口 -->
        <div class="grid grid-cols-1 gap-2 lg:grid-cols-2">
          <div class="rounded-md border border-line bg-raised/30 p-2">
            <div class="mb-1.5 flex items-center gap-1.5">
              <span class="text-[11px] font-semibold text-text-sub">服务</span>
              <span class="text-[10px] text-text-dim">{{ currentZone.services?.length || 0 }} 项</span>
              <button
                class="ml-auto flex items-center gap-0.5 rounded px-1.5 py-0.5 text-[10px] text-primary hover:bg-primary/10 disabled:cursor-not-allowed disabled:opacity-40"
                :disabled="busy || !canWrite"
                :title="canWrite ? '向当前 zone 添加服务(确认)' : writeMsg"
                @click="openAdd('service')"
              ><Plus :size="10"/>添加服务</button>
            </div>
            <div v-if="currentZone.services?.length" class="flex flex-wrap gap-1">
              <span
                v-for="s in currentZone.services"
                :key="s"
                class="flex items-center gap-1 rounded border border-line/70 bg-panel/50 px-1.5 py-0.5 text-[10px] text-text-sub"
              >
                <span class="font-mono">{{ s }}</span>
                <button
                  class="rounded text-text-dim hover:bg-danger/15 hover:text-danger disabled:cursor-not-allowed disabled:opacity-40"
                  :disabled="busy || !canWrite"
                  :title="canWrite ? `移除服务 ${s}(确认)` : writeMsg"
                  @click="removeService(currentZone, s)"
                ><X :size="9"/></button>
              </span>
            </div>
            <div v-else class="py-2 text-center text-[10px] text-text-dim">该 zone 未放行任何服务</div>
          </div>

          <div class="rounded-md border border-line bg-raised/30 p-2">
            <div class="mb-1.5 flex items-center gap-1.5">
              <span class="text-[11px] font-semibold text-text-sub">端口</span>
              <span class="text-[10px] text-text-dim">{{ currentZone.ports?.length || 0 }} 项</span>
              <button
                class="ml-auto flex items-center gap-0.5 rounded px-1.5 py-0.5 text-[10px] text-primary hover:bg-primary/10 disabled:cursor-not-allowed disabled:opacity-40"
                :disabled="busy || !canWrite"
                :title="canWrite ? '向当前 zone 添加端口(确认)' : writeMsg"
                @click="openAdd('port')"
              ><Plus :size="10"/>添加端口</button>
            </div>
            <div v-if="currentZone.ports?.length" class="flex flex-wrap gap-1">
              <span
                v-for="p in currentZone.ports"
                :key="p"
                class="flex items-center gap-1 rounded border border-line/70 bg-panel/50 px-1.5 py-0.5 text-[10px] text-text-sub"
              >
                <span class="font-mono">{{ p }}</span>
                <button
                  class="rounded text-text-dim hover:bg-danger/15 hover:text-danger disabled:cursor-not-allowed disabled:opacity-40"
                  :disabled="busy || !canWrite"
                  :title="canWrite ? `移除端口 ${p}(确认)` : writeMsg"
                  @click="removePort(currentZone, p)"
                ><X :size="9"/></button>
              </span>
            </div>
            <div v-else class="py-2 text-center text-[10px] text-text-dim">该 zone 未单独放行端口</div>
          </div>
        </div>

        <!-- 富规则 -->
        <div class="rounded-md border border-line bg-raised/30 p-2">
          <div class="mb-1.5 flex items-center gap-1.5">
            <span class="text-[11px] font-semibold text-text-sub">富规则 (rich rules)</span>
            <span class="text-[10px] text-text-dim">{{ currentZone.richRules?.length || 0 }} 项</span>
            <button
              class="ml-auto flex items-center gap-0.5 rounded px-1.5 py-0.5 text-[10px] text-primary hover:bg-primary/10 disabled:cursor-not-allowed disabled:opacity-40"
              :disabled="busy || !canWrite"
              :title="canWrite ? '向当前 zone 添加富规则(确认)' : writeMsg"
              @click="openAdd('rich')"
            ><Plus :size="10"/>添加富规则</button>
          </div>
          <div v-if="currentZone.richRules?.length" class="space-y-1">
            <div
              v-for="r in currentZone.richRules"
              :key="r"
              class="flex items-start gap-1.5 rounded border border-line/50 bg-panel/40 px-1.5 py-1 text-[10px]"
            >
              <span class="min-w-0 flex-1 break-all font-mono text-text-sub">{{ r }}</span>
              <button
                class="flex shrink-0 items-center gap-0.5 rounded px-1 py-0.5 text-text-dim hover:bg-danger/15 hover:text-danger disabled:cursor-not-allowed disabled:opacity-40"
                :disabled="busy || !canWrite"
                :title="canWrite ? '移除该富规则(确认)' : writeMsg"
                @click="removeRich(currentZone, r)"
              ><Trash2 :size="10"/></button>
            </div>
          </div>
          <div v-else class="py-2 text-center text-[10px] text-text-dim">该 zone 未配置富规则</div>
        </div>

        <!-- 源地址 / 接口 / 伪装(只读展示) -->
        <div class="grid grid-cols-1 gap-2 lg:grid-cols-3">
          <div class="rounded-md border border-line bg-raised/30 p-2">
            <div class="mb-1.5 text-[11px] font-semibold text-text-sub">源地址 <span class="text-[10px] font-normal text-text-dim">{{ currentZone.sources?.length || 0 }} 项</span></div>
            <div v-if="currentZone.sources?.length" class="flex flex-wrap gap-1">
              <span v-for="s in currentZone.sources" :key="s" class="rounded border border-line/70 bg-panel/50 px-1.5 py-0.5 font-mono text-[10px] text-text-sub">{{ s }}</span>
            </div>
            <div v-else class="py-1 text-[10px] text-text-dim">无绑定源地址</div>
          </div>
          <div class="rounded-md border border-line bg-raised/30 p-2">
            <div class="mb-1.5 text-[11px] font-semibold text-text-sub">接口 <span class="text-[10px] font-normal text-text-dim">{{ currentZone.interfaces?.length || 0 }} 项</span></div>
            <div v-if="currentZone.interfaces?.length" class="flex flex-wrap gap-1">
              <span v-for="i in currentZone.interfaces" :key="i" class="rounded border border-line/70 bg-panel/50 px-1.5 py-0.5 font-mono text-[10px] text-text-sub">{{ i }}</span>
            </div>
            <div v-else class="py-1 text-[10px] text-text-dim">无绑定网卡接口</div>
          </div>
          <div class="rounded-md border border-line bg-raised/30 p-2">
            <div class="mb-1.5 text-[11px] font-semibold text-text-sub">伪装 (masquerade)</div>
            <span class="rounded px-1.5 py-0.5 text-[10px]" :class="currentZone.masquerade ? 'bg-success/15 text-success' : 'bg-line/50 text-text-dim'">
              {{ currentZone.masquerade ? '已开启' : '未开启' }}
            </span>
            <div class="mt-1 text-[10px] text-text-dim">源地址 / 接口 / 伪装由 firewalld 配置决定, 本页只读展示</div>
          </div>
        </div>
      </div>
    </template>

    <!-- 其他防火墙类型: 扁平规则只读表 -->
    <template v-else>
      <MonitorDataTable
        class="min-h-0 flex-1"
        table-id="firewall"
        :columns="columns"
        :rows="firewall?.rules || []"
        :row-key="keyOf"
        :pins="pins"
        :loading="loading"
        search-placeholder="搜索规则/端口/协议/来源…"
        pin-title="置顶该规则"
        empty-text="暂无防火墙规则"
        @toggle-pin="(k: string) => emit('toggle-pin', k)"
      >
        <template #cell-enabled="{row}">
          <span class="rounded px-1 text-[10px]" :class="row.enabled ? 'bg-success/15 text-success' : 'bg-line/50 text-text-dim'">{{ row.enabled ? '启用' : '停用' }}</span>
        </template>
        <template #cell-action="{row}">
          <span class="rounded px-1 text-[10px]" :class="['allow', 'accept'].includes((row.action || '').toLowerCase()) ? 'bg-success/15 text-success' : 'bg-danger/15 text-danger'">{{ row.action }}</span>
        </template>
      </MonitorDataTable>
    </template>

    <!-- 添加弹窗 -->
    <ModalFrame v-model:show="addOpen" :title="addKind === 'service' ? '添加服务' : addKind === 'port' ? '添加端口' : '添加富规则'" :width="480">
      <div class="space-y-2 text-[11px]">
        <div class="rounded border border-line/60 bg-canvas/40 px-2 py-1 text-[10px] text-text-dim">
          目标 zone: <span class="font-semibold text-text-main">{{ currentZone?.name || '-' }}</span>
          · 写入模式: <span :class="permanent ? 'text-warn' : 'text-primary'">{{ modeLabel() }}</span>
        </div>

        <template v-if="addKind === 'service'">
          <label class="block">
            <span class="text-text-dim">服务名称(firewalld 预定义或自定义服务)</span>
            <input
              v-model="addService"
              class="mt-0.5 h-7 w-full rounded border border-line bg-canvas px-2 font-mono text-[12px] text-text-main outline-none focus:border-primary/50"
              placeholder="如 ssh / http / https"
              @keydown.enter="submitAdd"
            >
          </label>
          <div class="flex flex-wrap items-center gap-1">
            <span class="text-[10px] text-text-dim">常用:</span>
            <button
              v-for="s in QUICK_SERVICES"
              :key="s"
              class="rounded border border-line px-1.5 py-0.5 text-[10px] text-text-sub hover:border-primary/40 hover:text-primary"
              @click="addService = s"
            >{{ s }}</button>
          </div>
        </template>

        <template v-else-if="addKind === 'port'">
          <div class="flex gap-2">
            <label class="flex-1">
              <span class="text-text-dim">端口(单个或范围, 1-65535)</span>
              <input
                v-model="addPort"
                class="mt-0.5 h-7 w-full rounded border border-line bg-canvas px-2 font-mono text-[12px] text-text-main outline-none focus:border-primary/50"
                placeholder="如 8080 或 8000-8010"
                @keydown.enter="submitAdd"
              >
            </label>
            <label class="w-[110px]">
              <span class="text-text-dim">协议</span>
              <select v-model="addProto" class="mt-0.5 h-7 w-full rounded border border-line bg-canvas px-2 text-[12px] text-text-main outline-none">
                <option value="tcp">tcp</option>
                <option value="udp">udp</option>
                <option value="sctp">sctp</option>
              </select>
            </label>
          </div>
          <div class="text-[10px] text-text-dim">将执行: firewall-cmd --zone={{ currentZone?.name }} {{ permanent ? '--permanent ' : '' }}--add-port={{ addPort || '端口' }}/{{ addProto }}</div>
        </template>

        <template v-else>
          <label class="block">
            <span class="text-text-dim">富规则(需以 rule 开头, 写入时自动校验)</span>
            <textarea
              v-model="addRich"
              class="mt-0.5 h-[92px] w-full resize-y rounded border border-line bg-canvas px-2 py-1 font-mono text-[11px] text-text-main outline-none focus:border-primary/50"
              placeholder='rule family="ipv4" source address="192.168.1.0/24" service name="ssh" accept'
            />
          </label>
          <div class="flex flex-wrap items-center gap-1">
            <span class="text-[10px] text-text-dim">模板:</span>
            <button
              v-for="t in RICH_TEMPLATES"
              :key="t.label"
              class="rounded border border-line px-1.5 py-0.5 text-[10px] text-text-sub hover:border-primary/40 hover:text-primary"
              @click="addRich = t.text"
            >{{ t.label }}</button>
          </div>
        </template>
      </div>
      <template #footer>
        <NButton size="small" @click="addOpen = false">取消</NButton>
        <NButton size="small" type="primary" :loading="busy" @click="submitAdd">保存并确认</NButton>
      </template>
    </ModalFrame>
  </div>
</template>
