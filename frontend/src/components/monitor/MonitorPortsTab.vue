<script lang="ts" setup>
import {computed} from 'vue'
import {model} from '@/bridge/models'
import MonitorDataTable, {type MonitorColumn} from './MonitorDataTable.vue'
import MonitorSummaryBar, {type SummaryItem} from './MonitorSummaryBar.vue'

const props = defineProps<{
  ports: model.PortInfo[]
  pins: string[]
  loading?: boolean
  error?: string
  lastAt?: number
  unavailable?: boolean
}>()
const emit = defineEmits<{'toggle-pin': [key: string]; refresh: []}>()

const columns: MonitorColumn[] = [
  {key: 'port', label: '端口', width: 78, align: 'right', text: (r: model.PortInfo) => String(r.port || '')},
  {key: 'protocol', label: '协议', width: 72, align: 'center', text: (r: model.PortInfo) => (r.protocol || '').toUpperCase()},
  {key: 'state', label: '类型/状态', width: 110, text: (r: model.PortInfo) => r.listen ? '监听' : (r.state || '-')},
  {key: 'address', label: '本地地址', width: 150, text: (r: model.PortInfo) => r.address || '-'},
  {key: 'pid', label: 'PID', width: 78, align: 'right', text: (r: model.PortInfo) => r.pid ? String(r.pid) : '-'},
  {key: 'process', label: '进程名', width: 150, text: (r: model.PortInfo) => r.process || '-'},
  {key: 'user', label: '用户', width: 90, text: (r: model.PortInfo) => r.user || '-'}
]

const listenCount = computed(() => props.ports.filter((p) => p.listen).length)
const tcpCount = computed(() => props.ports.filter((p) => (p.protocol || '').startsWith('tcp')).length)
const udpCount = computed(() => props.ports.filter((p) => (p.protocol || '').startsWith('udp')).length)
const procSet = computed(() => new Set(props.ports.map((p) => p.process).filter(Boolean)).size)
const keyOf = (r: model.PortInfo) => `${r.protocol}:${r.address}:${r.port}:${r.pid}`

const summaryItems = computed<SummaryItem[]>(() => [
  {label: '监听', value: listenCount.value, cls: 'text-success'},
  {label: 'TCP', value: tcpCount.value},
  {label: 'UDP', value: udpCount.value},
  {label: '关联进程', value: procSet.value}
])
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <MonitorSummaryBar
      :total="ports.length"
      :items="summaryItems"
      :loading="loading"
      :error="error"
      :last-at="lastAt"
      @refresh="emit('refresh')"
    />
    <div v-if="unavailable" class="py-10 text-center text-xs text-text-dim">该主机不提供端口信息(ss/netstat 不可用或权限不足)</div>
    <MonitorDataTable
      v-else
      class="min-h-0 flex-1"
      table-id="ports"
      :columns="columns"
      :rows="ports"
      :row-key="keyOf"
      :pins="pins"
      :loading="loading"
      search-placeholder="搜索端口/协议/地址/进程/PID…"
      pin-title="置顶该端口"
      empty-text="暂无端口数据"
      @toggle-pin="(k: string) => emit('toggle-pin', k)"
    >
      <template #cell-protocol="{row}">
        <span class="rounded px-1 text-[10px]" :class="(row.protocol || '').startsWith('tcp') ? 'bg-primary/15 text-primary' : 'bg-warn/15 text-warn'">{{ (row.protocol || '').toUpperCase() }}</span>
      </template>
      <template #cell-state="{row}">
        <span class="rounded px-1 text-[10px]" :class="row.listen ? 'bg-success/15 text-success' : 'bg-line/50 text-text-dim'">{{ row.listen ? '监听' : (row.state || '-') }}</span>
      </template>
      <template #cell-port="{row}">
        <span class="font-mono text-text-main">{{ row.port }}</span>
      </template>
    </MonitorDataTable>
  </div>
</template>
