<script lang="ts" setup>
/**
 * 监控-磁盘页(只读)。
 * - 顶部汇总(总容量/已用/剩余/使用率)只统计物理磁盘, 同一设备多次挂载在采集层已去重;
 * - 虚拟/容器挂载(overlay 等)默认不展示, 勾选「显示所有挂载」后以类型徽标区分, 不计入汇总;
 * - 需求决议(Q11): 卸载/格式化/挂载/扩容等写操作已全部下线, 本页只保留复制挂载点。
 */
import {computed, ref} from 'vue'
import {useMessage} from 'naive-ui'
import {Copy} from 'lucide-vue-next'
import {model} from '@/bridge/models'
import {ClipboardSetText} from '@/bridge'
import {fmtBytes, pct} from '@/utils/monfmt'
import MonitorDataTable, {type MonitorColumn} from './MonitorDataTable.vue'

const props = defineProps<{
  connId: string
  disks: model.DiskInfo[]
  pins: string[]
  loading?: boolean
  unavailable?: boolean
}>()
const emit = defineEmits<{'toggle-pin': [key: string]; changed: []}>()
const message = useMessage()

/** 是否物理盘(旧快照无 category 字段时按非 virtual 视为物理盘)。 */
function isPhys(d: model.DiskInfo): boolean {
  if (d.virtual) return false
  return !d.category || d.category === '物理'
}

/** 是否展示虚拟/容器挂载 */
const showAll = ref(false)

const physDisks = computed(() => props.disks.filter(isPhys))
/** 顶部汇总口径: 物理盘; 容器内运行无物理盘时回退到根挂载 */
const summaryDisks = computed(() => {
  if (physDisks.value.length) return physDisks.value
  const root = props.disks.find((d) => d.mount === '/')
  return root ? [root] : []
})
const rows = computed(() => (showAll.value ? props.disks : physDisks.value))
const virtualCount = computed(() => props.disks.length - physDisks.value.length)

const totalGB = computed(() => summaryDisks.value.reduce((a, d) => a + Number(d.totalGb || 0), 0))
const usedGB = computed(() => summaryDisks.value.reduce((a, d) => a + Number(d.usedGb || 0), 0))
const usedPct = computed(() => (totalGB.value > 0 ? Math.min(100, (usedGB.value / totalGB.value) * 100) : 0))

const columns: MonitorColumn[] = [
  {key: 'name', label: '名称/设备', width: 170, text: (r: model.DiskInfo) => `${r.name || '-'} (${r.device || '-'})`},
  {key: 'category', label: '类型', width: 82, align: 'center', text: (r: model.DiskInfo) => r.category || '物理'},
  {key: 'status', label: '状态', width: 78, align: 'center', text: (r: model.DiskInfo) => (r.mounted ? '已挂载' : r.status || '未挂载')},
  {key: 'type', label: '设备类型', width: 72, align: 'center', text: (r: model.DiskInfo) => r.type || '-'},
  {key: 'fsType', label: '文件系统', width: 80, text: (r: model.DiskInfo) => r.fsType || '-'},
  {key: 'mount', label: '挂载点', width: 140, text: (r: model.DiskInfo) => r.mount || '-'},
  {key: 'totalGb', label: '大小', width: 90, align: 'right', sortVal: (r: model.DiskInfo) => Number(r.totalGb || 0), text: (r: model.DiskInfo) => fmtBytes(Number(r.totalGb || 0) * 1024 ** 3)},
  {key: 'usedGb', label: '已用', width: 90, align: 'right', sortVal: (r: model.DiskInfo) => Number(r.usedGb || 0), text: (r: model.DiskInfo) => fmtBytes(Number(r.usedGb || 0) * 1024 ** 3)},
  {key: 'availGb', label: '剩余', width: 90, align: 'right', sortVal: (r: model.DiskInfo) => Number(r.availGb || 0), text: (r: model.DiskInfo) => fmtBytes(Number(r.availGb || 0) * 1024 ** 3)},
  {key: 'percent', label: '使用率', width: 82, align: 'right', sortVal: (r: model.DiskInfo) => Number(r.percent || 0), text: (r: model.DiskInfo) => (r.mounted ? pct(r.percent, 1) : '-')},
  {key: 'uuid', label: 'UUID', width: 150, text: (r: model.DiskInfo) => r.uuid || '-'},
  {key: 'actions', label: '操作', width: 96, align: 'center', sortable: false}
]

const keyOf = (r: model.DiskInfo) => r.device || r.mount || r.name

function categoryClass(d: model.DiskInfo): string {
  const c = d.category || '物理'
  if (c === '容器') return 'bg-accent/15 text-accent'
  if (c === '虚拟') return 'bg-line/50 text-text-sub'
  return 'bg-primary/10 text-primary'
}

async function copyMount(d: model.DiskInfo) {
  try {
    await ClipboardSetText(d.mount || '')
    message.success(`已复制挂载点: ${d.mount || '-'}`)
  } catch (e) {
    message.error(String(e))
  }
}
</script>

<template>
  <div class="flex h-[470px] flex-col">
    <!-- 汇总条(仅物理磁盘口径) -->
    <div class="mb-2 grid grid-cols-4 gap-2">
      <div class="rounded-md border border-line bg-raised/50 px-2.5 py-2">
        <div class="text-[10px] text-text-dim">总容量 · 仅物理磁盘 {{ summaryDisks.length }} 块</div>
        <div class="text-lg font-semibold text-text-main">{{ fmtBytes(totalGB * 1024 ** 3) }}</div>
      </div>
      <div class="rounded-md border border-line bg-raised/50 px-2.5 py-2">
        <div class="text-[10px] text-text-dim">已用</div>
        <div class="text-lg font-semibold text-warn">{{ fmtBytes(usedGB * 1024 ** 3) }}</div>
      </div>
      <div class="rounded-md border border-line bg-raised/50 px-2.5 py-2">
        <div class="text-[10px] text-text-dim">剩余</div>
        <div class="text-lg font-semibold text-success">{{ fmtBytes((totalGB - usedGB) * 1024 ** 3) }}</div>
      </div>
      <div class="rounded-md border border-line bg-raised/50 px-2.5 py-2">
        <div class="text-[10px] text-text-dim">总使用率</div>
        <div class="text-lg font-semibold text-text-main">{{ pct(usedPct, 1) }}</div>
      </div>
    </div>

    <div class="mb-1.5 flex items-center gap-2">
      <span class="text-[11px] font-semibold text-text-sub">磁盘列表</span>
      <span class="text-[10px] text-text-dim">只读展示 · Docker 等虚拟挂载不计入上方汇总</span>
      <label class="ml-auto flex cursor-pointer items-center gap-1 text-[10px] text-text-sub">
        <input v-model="showAll" type="checkbox" class="accent-[var(--tl-primary)]"/>
        显示所有挂载{{ virtualCount ? `（另 ${virtualCount} 项虚拟/容器）` : '' }}
      </label>
    </div>
    <div class="mb-2 h-1.5 w-full overflow-hidden rounded bg-overlay/40">
      <div class="h-full rounded bg-warn" :style="{width: usedPct + '%'}"/>
    </div>

    <div v-if="unavailable" class="py-8 text-center text-xs text-text-dim">该主机不提供磁盘信息</div>
    <MonitorDataTable
      v-else
      table-id="disks"
      :columns="columns"
      :rows="rows"
      :row-key="keyOf"
      :pins="pins"
      :loading="loading"
      search-placeholder="搜索设备/挂载点/文件系统/UUID…"
      pin-title="置顶该磁盘"
      empty-text="暂无磁盘数据"
      max-height="250px"
      @toggle-pin="(k: string) => emit('toggle-pin', k)"
    >
      <template #cell-category="{row}">
        <span class="rounded px-1 text-[10px]" :class="categoryClass(row)">
          {{ row.category || '物理' }}{{ (row.mountCount || 0) > 1 ? ` ×${row.mountCount}` : '' }}
        </span>
      </template>
      <template #cell-status="{row}">
        <span class="rounded px-1 text-[10px]" :class="row.mounted ? 'bg-success/15 text-success' : 'bg-line/50 text-text-dim'">{{ row.mounted ? '已挂载' : (row.status || '未挂载') }}</span>
      </template>
      <template #cell-percent="{row}">
        <span :class="Number(row.percent || 0) > 85 ? 'text-danger' : ''">{{ row.mounted ? pct(row.percent, 1) : '-' }}</span>
      </template>
      <template #cell-mount="{row}">
        <span class="truncate" :title="row.mount || ''">{{ row.mount || '-' }}<span v-if="(row.mountCount || 0) > 1" class="text-text-dim"> 等 {{ row.mountCount }} 处</span></span>
      </template>
      <template #cell-actions="{row}">
        <button
          class="inline-flex items-center gap-0.5 rounded px-1 py-0.5 text-[10px] text-text-sub hover:bg-white/10 hover:text-text-main"
          title="复制挂载点"
          @click.stop="copyMount(row)"
        ><Copy :size="10"/> 复制</button>
      </template>
    </MonitorDataTable>
  </div>
</template>
