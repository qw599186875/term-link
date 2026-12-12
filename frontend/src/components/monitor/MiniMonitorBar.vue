<script lang="ts" setup>
import {computed} from 'vue'
import {Activity, ChevronRight, X} from 'lucide-vue-next'
import {useMonitorStore} from '@/stores/monitor'
import {useUiStore} from '@/stores/ui'
import {fmtBytes, fmtDur, pct, clampPct} from '@/utils/monfmt'

/** SSH 内容面板底部简版监控条: 展示最近一次快照, 点击进入详细监控。 */
const props = defineProps<{
  connId: string
  /** 显示名: 会话标题/主机 */
  label?: string
}>()
const emit = defineEmits<{detail: []; close: []}>()

const monitor = useMonitorStore()
const ui = useUiStore()
const st = computed(() => monitor.states[props.connId])
const snap = computed(() => st.value?.snap || null)

/** 告警阈值取自全局设置(百分比), 未配置时用默认值; 磁盘保持固定 85%。 */
const cpuAlert = computed(() => Number(ui.settings?.cpuAlertThreshold) || 80)
const memAlert = computed(() => Number(ui.settings?.memoryAlertThreshold) || 85)
const DISK_ALERT = 85

/** 除根分区外占用最高的分区(用于快速提示多分区压力) */
const busyDisk = computed(() => {
  const list = snap.value?.disks || []
  let top = null as {mount: string; percent: number} | null
  for (const d of list) {
    if (d.mount === '/') continue
    if (!top || (d.percent || 0) > top.percent) top = {mount: d.mount, percent: d.percent || 0}
  }
  return top && top.percent >= 70 ? top : null
})

/** 该指标段明确不可用(无权限/无 /proc 等)时隐藏, 避免显示误导性的 0%。 */
const unavailableSet = computed(() => new Set(snap.value?.unavailable || []))
function hide(section: string): boolean {
  return Boolean(snap.value) && unavailableSet.value.has(section)
}
</script>

<template>
  <div
    class="group flex h-[26px] shrink-0 cursor-pointer select-none items-center gap-1 overflow-hidden border-t border-line bg-panel px-2 text-[11px] text-text-sub transition-colors hover:bg-raised/70"
    title="点击查看监控详情"
    @click="emit('detail')"
  >
    <Activity :size="11" class="shrink-0 text-primary"/>
    <span class="shrink-0 font-semibold text-text-main">{{ label || '监控' }}</span>

    <span class="mx-1 h-3.5 w-px shrink-0 bg-line"/>

    <!-- CPU -->
    <span v-if="!hide('cpu')" class="flex shrink-0 items-center gap-1" :title="`CPU (告警阈值 ${cpuAlert}%)`">
      <span class="text-text-dim">CPU</span>
      <span class="w-9 text-right" :class="(snap?.cpuPercent ?? 0) > cpuAlert ? 'text-danger' : 'text-text-2'">{{ snap ? pct(snap.cpuPercent) : '—' }}</span>
    </span>
    <!-- 内存 -->
    <span v-if="!hide('memory')" class="flex shrink-0 items-center gap-1" :title="snap ? `${(snap.memUsedMb ?? 0).toFixed(0)}/${(snap.memTotalMb ?? 0).toFixed(0)} MB (告警阈值 ${memAlert}%)` : '内存'">
      <span class="text-text-dim">内存</span>
      <span class="w-9 text-right" :class="(snap?.memPercent ?? 0) > memAlert ? 'text-danger' : 'text-text-2'">{{ snap ? pct(snap.memPercent) : '—' }}</span>
    </span>
    <!-- 磁盘(根) -->
    <span v-if="!hide('disk')" class="flex shrink-0 items-center gap-1" title="磁盘">
      <span class="text-text-dim">磁盘</span>
      <span class="w-9 text-right" :class="(snap?.diskPercent ?? 0) > DISK_ALERT ? 'text-danger' : 'text-text-2'">{{ snap ? pct(snap.diskPercent) : '—' }}</span>
    </span>
    <!-- 多分区压力提示 -->
    <span v-if="busyDisk" class="flex shrink-0 items-center gap-0.5 text-[10px] text-text-dim">
      <span class="text-text-dim">/{{ busyDisk.mount }}</span>
      <span :class="busyDisk.percent > DISK_ALERT ? 'text-danger' : 'text-warn'">{{ pct(busyDisk.percent) }}</span>
    </span>
    <!-- 网络 -->
    <span v-if="!hide('network')" class="flex shrink-0 items-center gap-1" title="网络速率(上/下行)">
      <span class="text-text-dim">↓</span>
      <span class="shrink-0 text-text-2">{{ snap ? fmtBytes(snap.netRxRate) + '/s' : '—' }}</span>
      <span class="text-text-dim">↑</span>
      <span class="shrink-0 text-text-2">{{ snap ? fmtBytes(snap.netTxRate) + '/s' : '—' }}</span>
    </span>
    <!-- 负载 -->
    <span v-if="!hide('uptime')" class="hidden shrink-0 text-text-dim lg:inline" title="负载 1/5/15 分钟">
      {{ snap ? `负载 ${(snap.load1 ?? 0).toFixed(2)}/${(snap.load5 ?? 0).toFixed(2)}/${(snap.load15 ?? 0).toFixed(2)}` : '负载 —' }}
    </span>
    <!-- 运行时长 -->
    <span v-if="!hide('uptime')" class="hidden shrink-0 text-text-dim xl:inline">
      运行 {{ snap ? fmtDur(snap.uptimeSecs ?? 0) : '—' }}
    </span>

    <!-- 迷你进度条(CPU)作视觉点缀 -->
    <span v-if="!hide('cpu')" class="ml-1 hidden h-1 w-14 shrink-0 overflow-hidden rounded bg-overlay/30 sm:block">
      <span class="block h-full bg-primary transition-all" :style="{width: clampPct(snap?.cpuPercent) + '%'}"/>
    </span>

    <span class="flex min-w-0 flex-1"/>

    <span v-if="st?.error" class="shrink-0 truncate text-[10px] text-danger" :title="st.error">{{ st.error }}</span>
    <button
      class="flex shrink-0 items-center gap-0.5 rounded px-1.5 py-0.5 text-[10px] text-text-sub transition hover:bg-primary/10 hover:text-primary"
      title="查看监控详情"
      @click.stop="emit('detail')"
    >详情 <ChevronRight :size="10"/></button>
    <button
      class="flex shrink-0 items-center justify-center rounded text-text-dim transition hover:bg-danger/15 hover:text-danger"
      style="height: 18px; width: 18px"
      title="关闭监控(隐藏底部监控条并停止采集)"
      @click.stop="emit('close')"
    ><X :size="12"/></button>
  </div>
</template>
