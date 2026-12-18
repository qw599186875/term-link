<script lang="ts" setup>
// 性能页(参照参考图): 左侧指标切换/状态块, 右侧大号当前值 + 自绘 SVG 面积折线图 + 明细。
import {computed, ref} from 'vue'
import {model} from '@/bridge/models'
import type {MonitorPoint} from '@/stores/monitor'
import {fmtBytes, fmtDur, pct} from '@/utils/monfmt'
import MonitorSummaryBar, {type SummaryItem} from './MonitorSummaryBar.vue'

type MetricKey = 'cpu' | 'mem' | 'disk' | 'net'
const props = defineProps<{
  snap: model.MonitorSnapshot | null
  history: MonitorPoint[]
  unavailable?: string[]
  loading?: boolean
  error?: string
  lastAt?: number
}>()
const emit = defineEmits<{refresh: []}>()

const metric = ref<MetricKey>('cpu')
const netMode = ref<'rx' | 'tx' | 'both'>('both')

function hidden(sec: string): boolean {
  return Boolean(props.snap) && (props.unavailable || []).includes(sec)
}

const metrics: {key: MetricKey; label: string; color: string}[] = [
  {key: 'cpu', label: 'CPU', color: 'var(--tl-primary)'},
  {key: 'mem', label: '内存', color: 'var(--tl-accent)'},
  {key: 'disk', label: '磁盘', color: 'var(--tl-warn)'},
  {key: 'net', label: '网络', color: 'var(--tl-success)'}
]

const currentValue = computed(() => {
  const s = props.snap
  if (!s) return '—'
  if (metric.value === 'cpu') return pct(s.cpuPercent, 1)
  if (metric.value === 'mem') return pct(s.memPercent, 1)
  if (metric.value === 'disk') return pct(s.diskPercent, 1)
  if (netMode.value === 'rx') return fmtBytes(s.netRxRate) + '/s'
  if (netMode.value === 'tx') return fmtBytes(s.netTxRate) + '/s'
  return `↓ ${fmtBytes(s.netRxRate)}/s · ↑ ${fmtBytes(s.netTxRate)}/s`
})

const subtitle = computed(() => {
  const s = props.snap
  if (!s) return ''
  if (metric.value === 'cpu') return `${s.cpuCores?.length || 0} 核心 · 负载 ${(s.load1 || 0).toFixed(2)} / ${(s.load5 || 0).toFixed(2)} / ${(s.load15 || 0).toFixed(2)}`
  if (metric.value === 'mem') return `已用 ${(s.memUsedMb || 0).toFixed(0)} MB / 共 ${(s.memTotalMb || 0).toFixed(0)} MB · Swap ${pct(s.memSwapPercent, 1)}`
  if (metric.value === 'disk') return `已用 ${(s.diskUsedGb || 0).toFixed(1)} GB / 共 ${(s.diskTotalGb || 0).toFixed(1)} GB · inode ${pct(s.diskInodePercent)}`
  return `累计 ↓ ${fmtBytes(s.netRxTotal)} · ↑ ${fmtBytes(s.netTxTotal)} · 运行 ${fmtDur(s.uptimeSecs)}`
})

function series(key: MetricKey, mode: 'rx' | 'tx' | 'both' = 'both'): number[] {
  return props.history.map((p) => {
    if (key === 'cpu') return p.cpu
    if (key === 'mem') return p.mem
    if (key === 'disk') return p.disk
    if (mode === 'rx') return p.rx
    if (mode === 'tx') return p.tx
    return (p.rx || 0) + (p.tx || 0)
  })
}

const W = 620
const H = 190
const PAD = 8

const chart = computed(() => {
  const vals = series(metric.value, netMode.value === 'both' ? 'both' : netMode.value)
  if (!props.snap || !vals.length) return null
  const maxRaw = Math.max(...vals, metric.value === 'net' ? 1024 : 10)
  const max = maxRaw <= 0 ? 1 : maxRaw * 1.15
  const pts = vals.map((v, i) => {
    const x = vals.length === 1 ? W - PAD : PAD + (i / (vals.length - 1)) * (W - PAD * 2)
    const y = H - PAD - Math.max(0, Math.min(1, v / max)) * (H - PAD * 2)
    return {x, y, v}
  })
  const line = pts.map((p, i) => `${i ? 'L' : 'M'}${p.x.toFixed(1)},${p.y.toFixed(1)}`).join(' ')
  const area = `${line} L${pts[pts.length - 1].x.toFixed(1)},${H - PAD} L${pts[0].x.toFixed(1)},${H - PAD} Z`
  const avg = vals.reduce((a, b) => a + b, 0) / vals.length
  const last = vals[vals.length - 1]
  const minVal = Math.min(...vals)
  return {line, area, max, avg, last, minVal, count: vals.length}
})

const stats = computed(() => {
  const s = props.snap
  if (!s) return []
  if (metric.value === 'cpu') {
    return [
      {label: '各核心使用率', value: (s.cpuCores || []).map((v, i) => `#${i + 1} ${v.toFixed(0)}%`).join('  ') || '-'},
      {label: '负载 (1/5/15)', value: `${(s.load1 || 0).toFixed(2)} / ${(s.load5 || 0).toFixed(2)} / ${(s.load15 || 0).toFixed(2)}`},
      {label: '运行时长', value: fmtDur(s.uptimeSecs)}
    ]
  }
  if (metric.value === 'mem') {
    return [
      {label: '可用', value: `${(s.memAvailableMb || 0).toFixed(0)} MB`},
      {label: '缓冲/缓存', value: `${(s.memBuffersMb || 0).toFixed(0)} / ${(s.memCachedMb || 0).toFixed(0)} MB`},
      {label: '交换分区', value: `${(s.memSwapUsedMb || 0).toFixed(0)} / ${(s.memSwapTotalMb || 0).toFixed(0)} MB (${pct(s.memSwapPercent, 1)})`}
    ]
  }
  if (metric.value === 'disk') {
    return [
      {label: '物理磁盘', value: `${(s.diskUsedGb || 0).toFixed(1)} / ${(s.diskTotalGb || 0).toFixed(1)} GB (${pct(s.diskPercent, 1)})`},
      {label: 'inode', value: `${s.diskInodeUsed || 0} / ${s.diskInodeTotal || 0} (${pct(s.diskInodePercent)})`},
      {label: '挂载分区', value: `${(s.disks || []).length} 个`}
    ]
  }
  const nics = s.nics || []
  return [
    {label: '实时接收', value: fmtBytes(s.netRxRate) + '/s'},
    {label: '实时发送', value: fmtBytes(s.netTxRate) + '/s'},
    {label: '网卡', value: `${nics.filter((n) => n.state === 'UP').length} 在线 / ${nics.length} 总计`}
  ]
})

const netMax = computed(() => {
  const list = props.history
  if (!list.length) return 1
  const m = Math.max(...list.map((p) => Math.max(p.rx || 0, p.tx || 0)), 1024)
  return m * 1.15
})

function netPath(mode: 'rx' | 'tx') {
  const vals = props.history.map((p) => (mode === 'rx' ? p.rx : p.tx))
  if (!vals.length) return {line: '', area: ''}
  const max = netMax.value
  const pts = vals.map((v, i) => ({
    x: vals.length === 1 ? W - PAD : PAD + (i / (vals.length - 1)) * (W - PAD * 2),
    y: H - PAD - Math.max(0, Math.min(1, v / max)) * (H - PAD * 2)
  }))
  const line = pts.map((p, i) => `${i ? 'L' : 'M'}${p.x.toFixed(1)},${p.y.toFixed(1)}`).join(' ')
  return {line, area: `${line} L${pts[pts.length - 1].x.toFixed(1)},${H - PAD} L${pts[0].x.toFixed(1)},${H - PAD} Z`}
}
const rxChart = computed(() => netPath('rx'))
const txChart = computed(() => netPath('tx'))

const historyMax = 90

/** 顶部统一摘要条的关键指标(基础段采集结果) */
const summaryItems = computed<SummaryItem[]>(() => {
  const s = props.snap
  if (!s) return []
  return [
    {label: 'CPU', value: pct(s.cpuPercent, 1), cls: (s.cpuPercent || 0) > 85 ? 'text-danger' : 'text-text-main'},
    {label: '内存', value: pct(s.memPercent, 1), cls: (s.memPercent || 0) > 85 ? 'text-danger' : 'text-text-main'},
    {label: '磁盘', value: pct(s.diskPercent, 1), cls: (s.diskPercent || 0) > 85 ? 'text-danger' : 'text-text-main'},
    {label: '负载', value: `${(s.load1 || 0).toFixed(2)}/${(s.load5 || 0).toFixed(2)}/${(s.load15 || 0).toFixed(2)}`},
    {label: '网络', value: `↓${fmtBytes(s.netRxRate)}/s ↑${fmtBytes(s.netTxRate)}/s`}
  ]
})
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <MonitorSummaryBar
      :items="summaryItems"
      :loading="loading"
      :error="error"
      :last-at="lastAt"
      note="仅采集基础性能段(按页懒采集)"
      @refresh="emit('refresh')"
    />
  <div class="flex min-h-0 flex-1 gap-3">
    <!-- 左侧指标块(类似参考图) -->
    <div class="flex w-[196px] shrink-0 flex-col gap-1.5 overflow-y-auto pr-0.5">
      <button
        v-for="m in metrics"
        :key="m.key"
        class="rounded-md border px-2.5 py-2 text-left transition"
        :class="metric === m.key ? 'border-primary/60 bg-primary/10' : 'border-line bg-raised/50 hover:bg-white/5'"
        @click="metric = m.key"
      >
        <div class="flex items-center justify-between text-[11px]">
          <span class="flex items-center gap-1.5 text-text-sub">
            <span class="h-2 w-2 rounded-full" :style="{background: m.color}"/>{{ m.label }}
          </span>
          <span class="font-semibold text-text-main">
            <template v-if="!snap">—</template>
            <template v-else-if="m.key === 'cpu'">{{ pct(snap.cpuPercent, 1) }}</template>
            <template v-else-if="m.key === 'mem'">{{ pct(snap.memPercent, 1) }}</template>
            <template v-else-if="m.key === 'disk'">{{ pct(snap.diskPercent, 1) }}</template>
            <template v-else>{{ fmtBytes((snap.netRxRate || 0) + (snap.netTxRate || 0)) }}/s</template>
          </span>
        </div>
        <div class="mt-1.5 h-1 rounded bg-overlay/40">
          <div
            class="h-full rounded"
            :style="{background: m.color, width: (m.key === 'cpu' ? snap?.cpuPercent : m.key === 'mem' ? snap?.memPercent : m.key === 'disk' ? snap?.diskPercent : Math.min(100, ((snap?.netRxRate || 0) + (snap?.netTxRate || 0)) / 1024)) + '%'}"
          />
        </div>
        <div class="mt-1 truncate text-[10px] text-text-dim">
          <template v-if="m.key === 'cpu'">负载 {{ (snap?.load1 || 0).toFixed(2) }} · {{ snap?.cpuCores?.length || 0 }} 核</template>
          <template v-else-if="m.key === 'mem'">{{ (snap?.memUsedMb || 0).toFixed(0) }} / {{ (snap?.memTotalMb || 0).toFixed(0) }} MB</template>
          <template v-else-if="m.key === 'disk'">{{ (snap?.diskUsedGb || 0).toFixed(1) }} / {{ (snap?.diskTotalGb || 0).toFixed(1) }} GB</template>
          <template v-else>↓ {{ fmtBytes(snap?.netRxRate || 0) }}/s ↑ {{ fmtBytes(snap?.netTxRate || 0) }}/s</template>
        </div>
      </button>

      <!-- 下方小明细 -->
      <div class="mt-1 rounded-md border border-line/60 bg-panel/40 p-2 text-[10px] text-text-dim">
        <div class="mb-1 font-semibold text-text-sub">实时概览</div>
        <div>运行 {{ snap ? fmtDur(snap.uptimeSecs) : '-' }}</div>
        <div>进程 {{ snap?.processes?.length ?? 0 }} · 端口 {{ snap?.ports?.length ?? 0 }}</div>
        <div>网卡 {{ snap?.nics?.length ?? 0 }} · 磁盘 {{ snap?.disks?.length ?? 0 }}</div>
        <div>采样历史 {{ history.length }} / {{ historyMax }} 点</div>
      </div>
    </div>

    <!-- 右侧指标大图 -->
    <div class="flex min-w-0 flex-1 flex-col rounded-md border border-line bg-raised/30 p-3">
      <template v-if="!hidden(metric === 'mem' ? 'memory' : metric)">
        <div class="flex items-start justify-between">
          <div>
            <div class="text-[11px] text-text-dim">{{ metrics.find((m) => m.key === metric)?.label }} 当前</div>
            <div class="mt-0.5 text-[30px] font-semibold leading-none text-text-main">{{ currentValue }}</div>
            <div class="mt-1.5 text-[10px] text-text-dim">{{ subtitle }}</div>
          </div>
          <div class="flex items-center gap-1 text-[10px]">
            <template v-if="metric === 'net'">
              <button
                v-for="nm in (['both', 'rx', 'tx'] as const)"
                :key="nm"
                class="rounded border px-1.5 py-0.5"
                :class="netMode === nm ? 'border-primary/60 bg-primary/10 text-primary' : 'border-line text-text-sub'"
                @click="netMode = nm"
              >{{ nm === 'both' ? '合计' : nm === 'rx' ? '接收' : '发送' }}</button>
            </template>
            <span v-if="chart" class="text-text-dim">均 {{ metric === 'net' ? fmtBytes(chart.avg) + '/s' : chart.avg.toFixed(1) + '%' }}</span>
            <span v-if="chart" class="text-text-dim">峰 {{ metric === 'net' ? fmtBytes(chart.max / 1.15) + '/s' : chart.max.toFixed(0) + '%' }}</span>
          </div>
        </div>

        <div class="relative mt-2 min-h-0 flex-1 overflow-hidden rounded border border-line/50 bg-panel/50">
          <div v-if="metric === 'net'" class="h-full w-full">
            <svg :viewBox="`0 0 ${W} ${H}`" preserveAspectRatio="none" class="h-full w-full">
              <defs>
                <linearGradient id="areaRx" x1="0" y1="0" x2="0" y2="1">
                  <stop offset="0%" stop-color="rgb(var(--tl-success-rgb))" stop-opacity="0.35"/>
                  <stop offset="100%" stop-color="rgb(var(--tl-success-rgb))" stop-opacity="0.02"/>
                </linearGradient>
                <linearGradient id="areaTx" x1="0" y1="0" x2="0" y2="1">
                  <stop offset="0%" stop-color="rgb(var(--tl-primary-rgb))" stop-opacity="0.35"/>
                  <stop offset="100%" stop-color="rgb(var(--tl-primary-rgb))" stop-opacity="0.02"/>
                </linearGradient>
              </defs>
              <g v-for="i in 4" :key="i">
                <line :x1="0" :x2="W" :y1="(H / 4) * i" :y2="(H / 4) * i" stroke="currentColor" class="text-line/50" stroke-width="1"/>
              </g>
              <path v-if="rxChart.area" :d="rxChart.area" fill="url(#areaRx)"/>
              <path v-if="rxChart.line" :d="rxChart.line" fill="none" stroke="rgb(var(--tl-success-rgb))" stroke-width="1.6"/>
              <path v-if="txChart.area" :d="txChart.area" fill="url(#areaTx)"/>
              <path v-if="txChart.line" :d="txChart.line" fill="none" stroke="rgb(var(--tl-primary-rgb))" stroke-width="1.6"/>
            </svg>
          </div>
          <svg v-else-if="chart" :viewBox="`0 0 ${W} ${H}`" preserveAspectRatio="none" class="h-full w-full">
            <defs>
              <linearGradient id="areaMain" x1="0" y1="0" x2="0" y2="1">
                <stop offset="0%" stop-color="rgb(var(--tl-primary-rgb))" stop-opacity="0.35"/>
                <stop offset="100%" stop-color="rgb(var(--tl-primary-rgb))" stop-opacity="0.02"/>
              </linearGradient>
            </defs>
            <g v-for="i in 4" :key="i">
              <line :x1="0" :x2="W" :y1="(H / 4) * i" :y2="(H / 4) * i" stroke="currentColor" class="text-line/50" stroke-width="1"/>
            </g>
            <path :d="chart.area" fill="url(#areaMain)"/>
            <path :d="chart.line" fill="none" stroke="rgb(var(--tl-primary-rgb))" stroke-width="1.8"/>
          </svg>
          <div v-else class="flex h-full items-center justify-center text-xs text-text-dim">等待采样数据…</div>
          <div v-if="metric === 'net'" class="absolute right-2 top-2 flex items-center gap-2 text-[10px]">
            <span class="flex items-center gap-1 text-success"><span class="h-1.5 w-3 rounded-full bg-success"/>接收</span>
            <span class="flex items-center gap-1 text-primary"><span class="h-1.5 w-3 rounded-full bg-primary"/>发送</span>
          </div>
        </div>

        <!-- 明细 -->
        <div class="mt-2 grid grid-cols-3 gap-2">
          <div v-for="(st, i) in stats" :key="i" class="min-w-0 rounded border border-line/50 bg-panel/40 px-2 py-1">
            <div class="text-[10px] text-text-dim">{{ st.label }}</div>
            <div class="truncate text-[11px] text-text-sub" :title="st.value">{{ st.value }}</div>
          </div>
        </div>
      </template>
      <div v-else class="flex h-full items-center justify-center text-xs text-text-dim">该主机不提供此项指标</div>
    </div>
  </div>
  </div>
</template>
