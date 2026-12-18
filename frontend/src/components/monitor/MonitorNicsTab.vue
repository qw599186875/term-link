<script lang="ts" setup>
/**
 * 监控-网卡页(REQ-08):
 * - 顶部摘要条: 总数/在线/类型数/累计流量 + 更新与刷新;
 * - 类型筛选(单选, 带计数): 全部 / 物理 / 网桥 / 虚拟 / 容器 / 回环 / 其他;
 * - 默认按类型分组(物理→网桥→虚拟→容器→回环→其他), 组内按名称排序; 支持置顶(置顶优先);
 * - 类型列以徽标区分, 并展示驱动与虚拟标记。
 */
import {computed, ref} from 'vue'
import {model} from '@/bridge/models'
import {fmtBytes} from '@/utils/monfmt'
import MonitorDataTable, {type MonitorColumn} from './MonitorDataTable.vue'
import MonitorSummaryBar, {type SummaryItem} from './MonitorSummaryBar.vue'

const props = defineProps<{
  nics: model.NicInfo[]
  pins: string[]
  loading?: boolean
  error?: string
  lastAt?: number
  unavailable?: boolean
}>()
const emit = defineEmits<{'toggle-pin': [key: string]; refresh: []}>()

/** 网卡类型展示顺序(与后端 model.NICTypeOrder 一致) */
const NIC_TYPES = ['物理', '网桥', '虚拟', '容器', '回环', '其他']

/** 旧快照无 type 字段时按 State 取值兜底归类 */
function typeOf(n: model.NicInfo): string {
  return n.type && NIC_TYPES.includes(n.type) ? n.type : '其他'
}

function typeClass(t: string): string {
  switch (t) {
    case '物理': return 'bg-primary/10 text-primary'
    case '网桥': return 'bg-accent/15 text-accent'
    case '虚拟': return 'bg-warn/15 text-warn'
    case '容器': return 'bg-success/15 text-success'
    case '回环': return 'bg-line/50 text-text-dim'
    default: return 'bg-line/50 text-text-sub'
  }
}

const columns: MonitorColumn[] = [
  {key: 'name', label: '名称', width: 130, text: (r: model.NicInfo) => r.name},
  {key: 'type', label: '类型', width: 92, align: 'center', sortVal: (r: model.NicInfo) => NIC_TYPES.indexOf(typeOf(r)), text: (r: model.NicInfo) => typeOf(r)},
  {key: 'driver', label: '驱动', width: 96, text: (r: model.NicInfo) => r.driver || '-'},
  {key: 'state', label: '状态', width: 70, align: 'center', text: (r: model.NicInfo) => r.state || '-'},
  {key: 'ips', label: 'IP 地址', width: 160, text: (r: model.NicInfo) => (r.ips || []).join(', ')},
  {key: 'mac', label: 'MAC', width: 140, text: (r: model.NicInfo) => r.mac || '-'},
  {key: 'gateway', label: '网关', width: 120, text: (r: model.NicInfo) => r.gateway || (r.isDefault ? '默认路由' : '-')},
  {key: 'speedMbps', label: '速率', width: 88, align: 'right', sortVal: (r: model.NicInfo) => Number(r.speedMbps || 0), text: (r: model.NicInfo) => r.speedMbps > 0 ? `${r.speedMbps} Mbps` : '-'},
  {key: 'mtu', label: 'MTU', width: 64, align: 'right', text: (r: model.NicInfo) => String(r.mtu || '-')},
  {key: 'rxBytes', label: '累计接收', width: 104, align: 'right', sortVal: (r: model.NicInfo) => Number(r.rxBytes || 0), text: (r: model.NicInfo) => fmtBytes(Number(r.rxBytes || 0))},
  {key: 'txBytes', label: '累计发送', width: 104, align: 'right', sortVal: (r: model.NicInfo) => Number(r.txBytes || 0), text: (r: model.NicInfo) => fmtBytes(Number(r.txBytes || 0))}
]

/** 类型筛选: all 或具体类型 */
const typeFilter = ref<string>('all')

const typeCounts = computed(() => {
  const m: Record<string, number> = {}
  for (const n of props.nics) {
    const t = typeOf(n)
    m[t] = (m[t] || 0) + 1
  }
  return m
})

const typeOptions = computed(() => [
  {key: 'all', label: '全部', count: props.nics.length},
  ...NIC_TYPES.map((t) => ({key: t, label: t, count: typeCounts.value[t] || 0}))
])

function pickType(key: string) {
  if (key !== 'all' && !(typeCounts.value[key] || 0)) return
  typeFilter.value = key
}

/** 筛选 + 默认按类型分组排序(组内按名称) */
const rows = computed(() => {
  const list = typeFilter.value === 'all' ? props.nics : props.nics.filter((n) => typeOf(n) === typeFilter.value)
  return [...list].sort((a, b) => {
    const ta = NIC_TYPES.indexOf(typeOf(a))
    const tb = NIC_TYPES.indexOf(typeOf(b))
    if (ta !== tb) return ta - tb
    return (a.name || '').localeCompare(b.name || '', 'zh-CN', {numeric: true})
  })
})

const online = computed(() => props.nics.filter((n) => n.state === 'UP').length)
const typeKindCount = computed(() => Object.keys(typeCounts.value).length)
const totalRx = computed(() => props.nics.reduce((a, n) => a + Number(n.rxBytes || 0), 0))
const totalTx = computed(() => props.nics.reduce((a, n) => a + Number(n.txBytes || 0), 0))

const summaryItems = computed<SummaryItem[]>(() => [
  {label: '在线', value: online.value, cls: online.value ? 'text-success' : 'text-text-dim'},
  {label: '类型', value: typeKindCount.value},
  {label: '累计接收', value: fmtBytes(totalRx.value)},
  {label: '累计发送', value: fmtBytes(totalTx.value)}
])
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <MonitorSummaryBar
      :total="nics.length"
      :filtered="rows.length"
      :items="summaryItems"
      :loading="loading"
      :error="error"
      :last-at="lastAt"
      @refresh="emit('refresh')"
    />

    <!-- 类型筛选(单选) -->
    <div class="mb-1.5 flex flex-wrap items-center gap-1">
      <span class="mr-0.5 text-[10px] text-text-dim">类型筛选</span>
      <button
        v-for="opt in typeOptions"
        :key="opt.key"
        class="flex items-center gap-0.5 rounded border px-1.5 py-0.5 text-[10px] transition disabled:cursor-not-allowed disabled:opacity-40"
        :class="typeFilter === opt.key
          ? 'border-primary/60 bg-primary/15 text-primary'
          : 'border-line bg-raised/40 text-text-sub hover:border-primary/40 hover:text-text-main'"
        :disabled="opt.key !== 'all' && !opt.count"
        :title="`只看${opt.label}网卡(${opt.count})`"
        @click="pickType(opt.key)"
      >
        {{ opt.label }}<span class="opacity-70">{{ opt.count }}</span>
      </button>
    </div>

    <div v-if="unavailable" class="py-10 text-center text-xs text-text-dim">该主机不提供网卡信息(ip 命令不可用或权限不足)</div>
    <MonitorDataTable
      v-else
      class="min-h-0 flex-1"
      table-id="nics"
      :columns="columns"
      :rows="rows"
      :row-key="(r: model.NicInfo) => r.name"
      :pins="pins"
      :loading="loading"
      search-placeholder="搜索网卡名/IP/MAC/网关/驱动…"
      pin-title="置顶该网卡"
      empty-text="暂无网卡数据"
      @toggle-pin="(k: string) => emit('toggle-pin', k)"
    >
      <template #cell-name="{row}">
        <span class="flex items-center gap-1.5">
          <span class="h-2 w-2 shrink-0 rounded-full" :class="row.state === 'UP' ? 'bg-success' : 'bg-text-dim'"/>
          <span class="truncate font-medium text-text-main">{{ row.name }}</span>
        </span>
      </template>
      <template #cell-type="{row}">
        <span class="inline-flex items-center gap-0.5 rounded px-1 text-[10px]" :class="typeClass(typeOf(row))">
          {{ typeOf(row) }}<span v-if="row.virtual && typeOf(row) === '物理'" class="opacity-70">(虚拟)</span>
        </span>
      </template>
      <template #cell-state="{row}">
        <span class="rounded px-1 text-[10px]" :class="row.state === 'UP' ? 'bg-success/15 text-success' : 'bg-line/50 text-text-dim'">{{ row.state || '-' }}</span>
      </template>
    </MonitorDataTable>
  </div>
</template>
