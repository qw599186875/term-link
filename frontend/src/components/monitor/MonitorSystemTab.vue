<script lang="ts" setup>
/**
 * 监控-系统信息页: 系统概要 / 硬件设备(内存条) / IPMI 传感器。
 * 顶部统一摘要条显示采集状态与更新时间, 内容区自适应高度滚动。
 */
import {computed} from 'vue'
import {model} from '@/bridge/models'
import {fmtDur} from '@/utils/monfmt'
import MonitorSummaryBar, {type SummaryItem} from './MonitorSummaryBar.vue'

const props = defineProps<{
  snap: model.MonitorSnapshot | null
  unavailable?: string[]
  loading?: boolean
  error?: string
  lastAt?: number
}>()
const emit = defineEmits<{refresh: []}>()

const hidden = (sec: string) => Boolean(props.snap) && (props.unavailable || []).includes(sec)
const sys = computed(() => props.snap?.system || null)
const hw = computed(() => props.snap?.hardware || null)
const ipmi = computed(() => props.snap?.ipmi || null)

const sysRows = computed(() => {
  const s = sys.value
  if (!s) return []
  return [
    {label: '主机名', value: s.hostname || '-'},
    {label: '操作系统', value: s.os || '-'},
    {label: '内核/架构', value: `${s.kernel || '-'} / ${s.arch || '-'}`},
    {label: '运行时长', value: fmtDur(props.snap?.uptimeSecs || 0)},
    {label: 'CPU 型号', value: s.cpuModel || '-'},
    {label: 'CPU 核心/频率', value: `${s.cpuCores || props.snap?.cpuCores?.length || 0} 核 / ${(s.cpuFreqMhz || 0).toFixed(0)} MHz`},
    {label: '内存/交换', value: `${(s.memoryMb || 0).toFixed(0)} MB / ${(s.swapMb || 0).toFixed(0)} MB`},
    {label: '负载 (1/5/15)', value: `${(props.snap?.load1 || 0).toFixed(2)} / ${(props.snap?.load5 || 0).toFixed(2)} / ${(props.snap?.load15 || 0).toFixed(2)}`}
  ]
})
const hwRows = computed(() => {
  const h = hw.value
  if (!h) return []
  return [
    {label: '设备厂商', value: h.manufacturer || '-'},
    {label: '设备型号', value: h.product || '-'},
    {label: '序列号', value: h.serial || '-'},
    {label: 'BIOS 版本/日期', value: `${h.biosVersion || '-'} / ${h.biosDate || '-'}`},
    {label: '主板厂商/型号', value: `${h.boardVendor || '-'} / ${h.boardName || '-'}`}
  ]
})

const memoryCount = computed(() => hw.value?.memory?.length || 0)
const sensorCount = computed(() => ipmi.value?.sensors?.length || 0)
const summaryItems = computed<SummaryItem[]>(() => [
  {label: '内存条', value: memoryCount.value},
  {label: 'IPMI 传感器', value: sensorCount.value, cls: ipmi.value?.available ? 'text-success' : 'text-text-dim'},
  {label: '主机', value: sys.value?.hostname || '-'}
])
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <MonitorSummaryBar
      :items="summaryItems"
      :loading="loading"
      :error="error"
      :last-at="lastAt"
      @refresh="emit('refresh')"
    />
    <div class="flex min-h-0 flex-1 flex-col gap-2.5 overflow-y-auto pr-1">
      <!-- 系统信息 -->
      <div class="rounded-md border border-line bg-raised/40 p-2.5">
        <div class="mb-2 text-[11px] font-semibold text-text-sub">系统信息</div>
        <div v-if="hidden('system') || !sysRows.length" class="py-4 text-center text-[11px] text-text-dim">该主机不提供系统信息(缺少 /proc 或相关命令)</div>
        <div v-else class="grid grid-cols-2 gap-x-4 gap-y-1.5 text-[11px]">
          <div v-for="(r, i) in sysRows" :key="i" class="flex gap-2">
            <span class="w-[112px] shrink-0 text-text-dim">{{ r.label }}</span>
            <span class="min-w-0 flex-1 break-all text-text-sub">{{ r.value }}</span>
          </div>
        </div>
      </div>

      <!-- 硬件设备 -->
      <div class="rounded-md border border-line bg-raised/40 p-2.5">
        <div class="mb-2 text-[11px] font-semibold text-text-sub">硬件设备</div>
        <div v-if="hidden('hardware') || !hwRows.length" class="py-4 text-center text-[11px] text-text-dim">无法读取硬件信息(可能为非物理机/容器或缺少权限)</div>
        <template v-else>
          <div class="grid grid-cols-2 gap-x-4 gap-y-1.5 text-[11px]">
            <div v-for="(r, i) in hwRows" :key="i" class="flex gap-2">
              <span class="w-[112px] shrink-0 text-text-dim">{{ r.label }}</span>
              <span class="min-w-0 flex-1 break-all text-text-sub">{{ r.value }}</span>
            </div>
          </div>
          <div v-if="hw?.memory?.length" class="mt-2.5">
            <div class="mb-1 text-[10px] font-semibold text-text-dim">内存条 ({{ hw.memory.length }})</div>
            <div class="overflow-hidden rounded border border-line/60">
              <div class="grid grid-cols-[110px_80px_70px_80px_minmax(0,1fr)] gap-1 bg-overlay/20 px-2 py-1 text-[10px] text-text-dim">
                <span>位置</span><span>容量</span><span>类型</span><span>频率</span><span>厂商/型号</span>
              </div>
              <div
                v-for="(m, i) in hw.memory"
                :key="i"
                class="grid grid-cols-[110px_80px_70px_80px_minmax(0,1fr)] gap-1 border-t border-line/30 px-2 py-1 text-[10px] text-text-sub"
              >
                <span class="truncate">{{ m.locator || '-' }}</span>
                <span>{{ m.sizeMb ? (m.sizeMb >= 1024 ? (m.sizeMb / 1024).toFixed(0) + ' GB' : m.sizeMb + ' MB') : '-' }}</span>
                <span>{{ m.type || '-' }}</span>
                <span class="truncate">{{ m.speed || '-' }}</span>
                <span class="truncate" :title="`${m.manufacturer || ''} ${m.partNumber || ''}`">{{ m.manufacturer || '-' }} {{ m.partNumber || '' }}</span>
              </div>
            </div>
          </div>
        </template>
      </div>

      <!-- IPMI -->
      <div class="rounded-md border border-line bg-raised/40 p-2.5">
        <div class="mb-2 flex items-center gap-2">
          <span class="text-[11px] font-semibold text-text-sub">IPMI / BMC</span>
          <span v-if="ipmi?.available" class="text-[10px] text-success">{{ ipmi.version || '可用' }}</span>
          <span v-else class="text-[10px] text-text-dim">{{ ipmi?.message || '不可用' }}</span>
        </div>
        <div v-if="hidden('ipmi') || !ipmi?.available" class="py-3 text-center text-[11px] text-text-dim">{{ ipmi?.message || '未检测到 IPMI 设备或缺少 ipmitool' }}</div>
        <div v-else-if="!ipmi.sensors?.length" class="py-3 text-center text-[11px] text-text-dim">IPMI 可用, 但未读取到传感器数据</div>
        <div v-else class="grid grid-cols-2 gap-1.5">
          <div v-for="(s, i) in ipmi.sensors" :key="i" class="flex items-center justify-between gap-2 rounded border border-line/50 bg-panel/40 px-2 py-1 text-[10px]">
            <span class="truncate text-text-sub" :title="s.name">{{ s.name }}</span>
            <span class="shrink-0" :class="/ok/i.test(s.status || '') ? 'text-success' : /crit|fail/i.test(s.status || '') ? 'text-danger' : 'text-warn'">
              {{ s.reading }} {{ s.unit }} <span class="text-text-dim">{{ s.status }}</span>
            </span>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>
