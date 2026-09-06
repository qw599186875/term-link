<script lang="ts" setup>
import {computed, onBeforeUnmount, ref, watch} from 'vue'
import {NButton, NModal, NSelect, NSwitch} from 'naive-ui'
import {useMessage} from 'naive-ui'
import {MonitorSample, MonitorServiceAction} from '@/bridge'
import {useTabStore} from '@/stores/tab'
import type {TabPane} from '@/stores/tab'
import {model} from '../../../wailsjs/go/models'

type Snap = model.MonitorSnapshot

const props = defineProps<{show: boolean}>()
const emit = defineEmits<{'update:show': [v: boolean]}>()
const tabStore = useTabStore()
const message = useMessage()

const targetPaneId = ref('')
const auto = ref(true)
const loading = ref(false)
const snap = ref<Snap | null>(null)
let timer: number | undefined
let running = false

const targets = computed(() => {
  const out: {label: string; value: string; pane: TabPane}[] = []
  for (const t of tabStore.tabs) {
    const p = t.panes[0]
    if (p.kind !== 'session') continue
    if (p.status === 'connected') out.push({label: t.title, value: p.id, pane: p})
  }
  return out
})
const currentPane = computed(() => targets.value.find((x) => x.value === targetPaneId.value)?.pane)

async function sampleOnce() {
  const pane = currentPane.value
  if (!pane) return
  loading.value = true
  try {
    snap.value = await MonitorSample(pane.sessionId || pane.id, pane.id)
  } catch (e) {
    message.error(String(e))
  } finally {
    loading.value = false
  }
}
async function tick() {
  if (!running || !props.show) return
  await sampleOnce()
  if (running) timer = window.setTimeout(tick, 3000)
}

watch(
  [() => props.show, auto, targetPaneId],
  () => {
    if (props.show && targetPaneId.value) {
      running = true
      void tick()
    } else {
      running = false
      if (timer) {
        clearTimeout(timer)
        timer = undefined
      }
    }
  },
  {immediate: true}
)
onBeforeUnmount(() => {
  running = false
  if (timer) clearTimeout(timer)
})

function fmtDur(sec: number): string {
  const d = Math.floor(sec / 86400)
  const h = Math.floor((sec % 86400) / 3600)
  const m = Math.floor((sec % 3600) / 60)
  if (d) return `${d}天${h}时`
  if (h) return `${h}时${m}分`
  return `${m}分${Math.floor(sec % 60)}秒`
}
function fmtBytes(b: number): string {
  if (b >= 1e9) return (b / 1e9).toFixed(1) + ' GB'
  if (b >= 1e6) return (b / 1e6).toFixed(1) + ' MB'
  if (b >= 1e3) return (b / 1e3).toFixed(1) + ' KB'
  return b + ' B'
}

async function serviceAction(action: string, name: string) {
  const pane = currentPane.value
  if (!pane) return
  try {
    const r = await MonitorServiceAction(pane.id, action, name)
    if (r.trim()) message.info(r.trim().slice(0, 300))
    else message.success(`${action} ${name} 已执行`)
    await sampleOnce()
  } catch (e) {
    message.error(String(e))
  }
}

function bar(pct: number | undefined): string {
  const v = Math.max(0, Math.min(100, Number(pct) || 0))
  return v.toFixed(1) + '%'
}
function barStyle(pct: number | undefined) {
  const v = Math.max(0, Math.min(100, Number(pct) || 0))
  return {width: v + '%'}
}
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    style="width: 860px"
    title="远程监控"
    @update:show="emit('update:show', $event)"
  >
    <!-- 目标与轮询 -->
    <div class="mb-2 flex items-center gap-2">
      <NSelect
        v-model:value="targetPaneId"
        :options="targets"
        placeholder="选择已连接的 SSH 会话"
        style="width: 320px"
      />
      <span class="text-[11px] text-text-dim">每 3s 自动采集</span>
      <NSwitch v-model:value="auto" size="small"/>
      <span class="text-[11px] text-text-dim">自动</span>
      <NButton size="small" :loading="loading" @click="sampleOnce">立即采样</NButton>
      <span v-if="currentPane" class="ml-auto text-[11px] text-text-sub">{{ targets.find((x) => x.value === targetPaneId)?.label }}</span>
    </div>

    <div v-if="!currentPane" class="flex h-64 items-center justify-center text-xs text-text-dim">
      请先打开并连接一个 SSH 会话, 再选择监控目标
    </div>

    <template v-else>
      <!-- 概览卡 -->
      <div class="grid grid-cols-2 gap-2">
        <div class="card">
          <div class="flex justify-between text-[11px]"><span class="text-text-sub">CPU</span><span class="text-text-main">{{ snap ? bar(snap.cpuPercent) : '—' }}</span></div>
          <div class="mt-1 h-1.5 rounded bg-overlay/30"><div class="h-full rounded bg-primary transition-all" :style="barStyle(snap?.cpuPercent)"/></div>
          <div class="mt-0.5 text-[10px] text-text-dim">{{ snap?.cpuCores?.length ? snap.cpuCores.length + ' 核心' : '' }} 负载 {{ snap ? `${snap.load1?.toFixed(2) ?? '0'} / ${snap.load5?.toFixed(2) ?? '0'} / ${snap.load15?.toFixed(2) ?? '0'}` : '—' }}</div>
        </div>
        <div class="card">
          <div class="flex justify-between text-[11px]"><span class="text-text-sub">内存</span><span class="text-text-main">{{ snap ? bar(snap.memPercent) : '—' }}</span></div>
          <div class="mt-1 h-1.5 rounded bg-overlay/30"><div class="h-full rounded bg-accent transition-all" :style="barStyle(snap?.memPercent)"/></div>
          <div class="mt-0.5 text-[10px] text-text-dim">{{ snap ? `${snap.memUsedMb?.toFixed(0) ?? 0} / ${snap.memTotalMb?.toFixed(0) ?? 0} MB` : '' }}</div>
        </div>
        <div class="card">
          <div class="flex justify-between text-[11px]"><span class="text-text-sub">磁盘 /</span><span class="text-text-main">{{ snap ? bar(snap.diskPercent) : '—' }}</span></div>
          <div class="mt-1 h-1.5 rounded bg-overlay/30"><div class="h-full rounded bg-warn transition-all" :style="barStyle(snap?.diskPercent)"/></div>
          <div class="mt-0.5 text-[10px] text-text-dim">{{ snap ? `${snap.diskUsedGb?.toFixed(1) ?? 0} / ${snap.diskTotalGb?.toFixed(1) ?? 0} GB` : '' }} (inode {{ snap ? bar(snap.diskInodePercent) : '—' }})</div>
        </div>
        <div class="card">
          <div class="flex justify-between text-[11px]"><span class="text-text-sub">网络</span><span class="text-text-main">{{ snap ? fmtBytes(snap.netRxRate) + '/s ↓' : '—' }}</span></div>
          <div class="mt-1 text-[10px] text-text-dim">
            {{ snap ? `↑ ${fmtBytes(snap.netTxRate)}/s · 累计 ↓${fmtBytes(snap.netRxTotal)} ↑${fmtBytes(snap.netTxTotal)}` : '' }}
          </div>
          <div class="mt-0.5 text-[10px] text-text-dim">Swap {{ snap ? bar(snap.memSwapPercent) : '—' }} · 运行 {{ snap ? fmtDur(snap.uptimeSecs ?? 0) : '—' }}</div>
        </div>
      </div>

      <!-- 进程 / 服务 -->
      <div class="mt-2 grid grid-cols-2 gap-2">
        <div class="card">
          <div class="mb-1 text-[11px] font-semibold text-text-sub">进程 TOP ({{ snap?.processes?.length ?? 0 }})</div>
          <div class="max-h-[240px] overflow-y-auto text-[10px]">
            <div v-if="!snap?.processes?.length" class="py-6 text-center text-text-dim">无数据(需 /proc)</div>
            <div v-for="(p, i) in snap?.processes?.slice(0, 40) || []" :key="p.pid" class="flex items-center gap-1 border-b border-line/30 py-0.5">
              <span class="w-6 shrink-0 text-text-dim">{{ i + 1 }}</span>
              <span class="w-10 shrink-0 text-right text-text-dim">{{ p.pid }}</span>
              <span class="w-9 shrink-0 text-right" :class="p.cpu > 5 ? 'text-danger' : 'text-text-sub'">{{ p.cpu?.toFixed(1) }}%</span>
              <span class="w-9 shrink-0 text-right text-text-sub">{{ p.mem?.toFixed(1) }}%</span>
              <span class="min-w-0 flex-1 truncate text-text-main" :title="p.command">{{ p.command }}</span>
            </div>
          </div>
        </div>
        <div class="card">
          <div class="mb-1 flex items-center gap-2 text-[11px] font-semibold text-text-sub">systemd 服务 ({{ snap?.services?.length ?? 0 }})</div>
          <div class="max-h-[240px] overflow-y-auto text-[10px]">
            <div v-if="!snap?.services?.length" class="py-6 text-center text-text-dim">无数据(非 systemd 或权限不足)</div>
            <div v-for="s in snap?.services || []" :key="s.name" class="flex items-center gap-1 border-b border-line/30 py-0.5">
              <span class="min-w-0 flex-1 truncate text-text-main" :title="s.description">{{ s.name }}</span>
              <span class="shrink-0 px-1" :class="s.activeState === 'active' ? 'text-success' : 'text-danger'">{{ s.activeState }}</span>
              <button v-if="s.activeState !== 'active'" class="shrink-0 text-primary hover:underline" @click="serviceAction('start', s.name)">启动</button>
              <button v-else class="shrink-0 text-text-sub hover:underline" @click="serviceAction('stop', s.name)">停止</button>
              <button class="shrink-0 text-text-sub hover:underline" @click="serviceAction('restart', s.name)">重启</button>
            </div>
          </div>
        </div>
      </div>
    </template>
  </NModal>
</template>

<style scoped>
.card {
  padding: 6px 8px;
  border-radius: 6px;
  border: 1px solid var(--tl-line);
  background: var(--tl-raised);
}
</style>
