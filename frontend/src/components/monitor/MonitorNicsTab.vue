<script lang="ts" setup>
import {computed} from 'vue'
import {model} from '@/bridge/models'
import {fmtBytes} from '@/utils/monfmt'
import MonitorDataTable, {type MonitorColumn} from './MonitorDataTable.vue'

const props = defineProps<{nics: model.NicInfo[]; pins: string[]; loading?: boolean; unavailable?: boolean}>()
const emit = defineEmits<{'toggle-pin': [key: string]}>()

const columns: MonitorColumn[] = [
  {key: 'name', label: '名称', width: 120, text: (r: model.NicInfo) => r.name},
  {key: 'state', label: '状态', width: 76, align: 'center', text: (r: model.NicInfo) => r.state || '-'},
  {key: 'ips', label: 'IP 地址', width: 160, text: (r: model.NicInfo) => (r.ips || []).join(', ')},
  {key: 'mac', label: 'MAC', width: 150, text: (r: model.NicInfo) => r.mac || '-'},
  {key: 'gateway', label: '网关', width: 130, text: (r: model.NicInfo) => r.gateway || (r.isDefault ? '默认路由' : '-')},
  {key: 'speedMbps', label: '速率', width: 92, align: 'right', text: (r: model.NicInfo) => r.speedMbps > 0 ? `${r.speedMbps} Mbps` : '-'},
  {key: 'mtu', label: 'MTU', width: 70, align: 'right', text: (r: model.NicInfo) => String(r.mtu || '-')},
  {key: 'rxBytes', label: '累计接收', width: 110, align: 'right', text: (r: model.NicInfo) => fmtBytes(Number(r.rxBytes || 0))},
  {key: 'txBytes', label: '累计发送', width: 110, align: 'right', text: (r: model.NicInfo) => fmtBytes(Number(r.txBytes || 0))}
]

const online = computed(() => props.nics.filter((n) => n.state === 'UP').length)
const totalRx = computed(() => props.nics.reduce((a, n) => a + Number(n.rxBytes || 0), 0))
const totalTx = computed(() => props.nics.reduce((a, n) => a + Number(n.txBytes || 0), 0))
</script>

<template>
  <div class="flex h-[470px] flex-col">
    <div class="mb-2 grid grid-cols-4 gap-2">
      <div class="rounded-md border border-line bg-raised/50 px-2.5 py-2">
        <div class="text-[10px] text-text-dim">网卡总数</div>
        <div class="text-lg font-semibold text-text-main">{{ nics.length }}</div>
      </div>
      <div class="rounded-md border border-line bg-raised/50 px-2.5 py-2">
        <div class="text-[10px] text-text-dim">在线</div>
        <div class="text-lg font-semibold text-success">{{ online }}</div>
      </div>
      <div class="rounded-md border border-line bg-raised/50 px-2.5 py-2">
        <div class="text-[10px] text-text-dim">累计接收</div>
        <div class="text-lg font-semibold text-text-main">{{ fmtBytes(totalRx) }}</div>
      </div>
      <div class="rounded-md border border-line bg-raised/50 px-2.5 py-2">
        <div class="text-[10px] text-text-dim">累计发送</div>
        <div class="text-lg font-semibold text-text-main">{{ fmtBytes(totalTx) }}</div>
      </div>
    </div>
    <div v-if="unavailable" class="py-10 text-center text-xs text-text-dim">该主机不提供网卡信息(ip 命令不可用或权限不足)</div>
    <MonitorDataTable
      v-else
      table-id="nics"
      :columns="columns"
      :rows="nics"
      :row-key="(r: model.NicInfo) => r.name"
      :pins="pins"
      :loading="loading"
      search-placeholder="搜索网卡名/IP/MAC/网关…"
      pin-title="置顶该网卡"
      empty-text="暂无网卡数据"
      max-height="310px"
      @toggle-pin="(k: string) => emit('toggle-pin', k)"
    >
      <template #cell-name="{row}">
        <span class="flex items-center gap-1.5">
          <span class="h-2 w-2 rounded-full" :class="row.state === 'UP' ? 'bg-success' : 'bg-text-dim'"/>
          <span class="truncate font-medium text-text-main">{{ row.name }}</span>
        </span>
      </template>
      <template #cell-state="{row}">
        <span class="rounded px-1 text-[10px]" :class="row.state === 'UP' ? 'bg-success/15 text-success' : 'bg-line/50 text-text-dim'">{{ row.state || '-' }}</span>
      </template>
    </MonitorDataTable>
  </div>
</template>
