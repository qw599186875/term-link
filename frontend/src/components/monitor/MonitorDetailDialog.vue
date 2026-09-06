<script lang="ts" setup>
import {computed, ref, watch} from 'vue'
import {NModal, NSelect, NTabs, NTabPane, NButton} from 'naive-ui'
import {RefreshCw} from 'lucide-vue-next'
import {useMonitorStore, type MonitorState} from '@/stores/monitor'
import {useTabStore} from '@/stores/tab'
import {fmtBytes, fmtDur, pct, barStyle} from '@/utils/monfmt'
import ProcessTable from './ProcessTable.vue'
import ServiceTable from './ServiceTable.vue'

/** 详情对话框: pane 固定模式(从底部监控条进入)或目标选择模式(工具→远程监控)。 */
const props = defineProps<{
  show: boolean
  /** 固定目标(SSH 会话 pane) */
  connId?: string
  sessionId?: string
  title?: string
}>()
const emit = defineEmits<{'update:show': [v: boolean]}>()

const monitor = useMonitorStore()
const tabStore = useTabStore()

/** 目标选择模式(工具入口)当前选中的 pane.id */
const menuTarget = ref('')

/** 可选目标(仅连接中的 SSH 会话), 用于「工具→远程监控」入口 */
const targets = computed(() => {
  const out: {label: string; value: string; sessionId: string; title: string}[] = []
  for (const t of tabStore.tabs) {
    const p = t.panes[0]
    if (p.kind !== 'session' || p.status !== 'connected') continue
    if (p.protocol && p.protocol !== 'ssh') continue
    out.push({label: t.title, value: p.id, sessionId: p.sessionId || p.id, title: t.title})
  }
  return out
})

const activeConn = ref('')
const activeState = computed<MonitorState | undefined>(() => (activeConn.value ? monitor.states[activeConn.value] : undefined))
const snap = computed(() => activeState.value?.snap || null)
const currentTab = ref('process')

/** 打开时记住原 enabled 状态, 关闭后恢复, 避免干扰简版监控条。 */
const prevEnabled = new Map<string, boolean>()
let lastTitle = ''

function activate(connId: string, sessionId: string, title: string) {
  if (activeConn.value === connId) return
  restorePrev()
  const st = monitor.openMonitor(connId, sessionId)
  prevEnabled.set(connId, st.enabled)
  if (!st.enabled) monitor.setEnabled(connId, true)
  monitor.setVisible(connId, true)
  activeConn.value = connId
  lastTitle = title || targets.value.find((x) => x.value === connId)?.label || ''
}

function restorePrev() {
  if (!activeConn.value) return
  const was = prevEnabled.get(activeConn.value)
  if (was !== undefined && was !== true) monitor.setEnabled(activeConn.value, false)
  prevEnabled.delete(activeConn.value)
}

watch(
  () => props.show,
  (open) => {
    if (open) {
      currentTab.value = 'process'
      if (props.connId) {
        activate(props.connId, props.sessionId || props.connId, props.title || '')
      } else {
        // 工具入口: 有已连接会话时自动选中第一个
        const first = targets.value[0]
        if (first && !menuTarget.value) onPickTarget(first.value)
      }
    } else {
      restorePrev()
      activeConn.value = ''
    }
  }
)

watch(
  () => props.connId,
  (v, o) => {
    if (!props.show || !v) return
    if (v !== o) activate(v, props.sessionId || v, props.title || '')
  }
)

/** 目标选择模式下用户切换会话 */
function onPickTarget(val: string) {
  if (!val) return
  menuTarget.value = val
  const t = targets.value.find((x) => x.value === val)
  if (t) activate(val, t.sessionId, t.title)
}

/** 服务操作/手动刷新后拉最新快照 */
function onChanged() {
  if (activeConn.value) void monitor.refreshNow(activeConn.value)
}

function onClose() {
  emit('update:show', false)
}

function interval(v: number) {
  if (activeConn.value) monitor.setIntervalMs(activeConn.value, v)
}
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    style="width: 1000px"
    :title="props.title ? `监控详情 — ${props.title}` : '远程监控'"
    :bordered="false"
    @update:show="(v: boolean) => !v && onClose()"
  >
    <!-- 目标与轮询 -->
    <div class="mb-2 flex items-center gap-2">
      <NSelect
        v-if="!props.connId"
        :value="menuTarget"
        :options="targets"
        placeholder="选择已连接的 SSH 会话"
        style="width: 320px"
        size="small"
        @update:value="onPickTarget"
      />
      <span v-else class="text-xs text-text-sub">{{ lastTitle }}</span>
      <span class="text-[11px] text-text-dim">轮询</span>
      <select class="h-6 rounded border border-line bg-canvas px-1 text-[11px] text-text-sub outline-none" :value="activeState?.intervalMs || 3000" @change="interval(Number(($event.target as HTMLSelectElement).value))">
        <option :value="1000">1s</option>
        <option :value="3000">3s</option>
        <option :value="5000">5s</option>
      </select>
      <NButton size="tiny" :loading="activeState?.loading" @click="onChanged">
        <template #icon><RefreshCw :size="12"/></template>
        立即采样
      </NButton>
      <span v-if="activeState?.error" class="ml-auto max-w-[300px] truncate text-[10px] text-danger">{{ activeState.error }}</span>
      <span v-else class="ml-auto text-[10px] text-text-dim">{{ snap?.timestamp ? '更新于 ' + snap.timestamp.replace('T', ' ').slice(0, 19) : '' }}</span>
    </div>

    <!-- 概览 KPI -->
    <div class="grid grid-cols-4 gap-2">
      <div class="rounded-md border border-line bg-raised/60 p-2">
        <div class="flex justify-between text-[11px]"><span class="text-text-sub">CPU</span><span class="text-text-main">{{ snap ? pct(snap.cpuPercent) : '—' }}</span></div>
        <div class="mt-1 h-1.5 rounded bg-overlay/30"><div class="h-full rounded bg-primary" :style="barStyle(snap?.cpuPercent)"/></div>
        <div class="mt-0.5 text-[10px] text-text-dim">{{ snap?.cpuCores?.length ? snap.cpuCores.length + ' 核' : '' }} 负载 {{ snap ? `${(snap.load1 ?? 0).toFixed(2)}/${(snap.load5 ?? 0).toFixed(2)}/${(snap.load15 ?? 0).toFixed(2)}` : '—' }}</div>
      </div>
      <div class="rounded-md border border-line bg-raised/60 p-2">
        <div class="flex justify-between text-[11px]"><span class="text-text-sub">内存</span><span class="text-text-main">{{ snap ? pct(snap.memPercent) : '—' }}</span></div>
        <div class="mt-1 h-1.5 rounded bg-overlay/30"><div class="h-full rounded bg-accent" :style="barStyle(snap?.memPercent)"/></div>
        <div class="mt-0.5 text-[10px] text-text-dim">{{ snap ? `${(snap.memUsedMb ?? 0).toFixed(0)} / ${(snap.memTotalMb ?? 0).toFixed(0)} MB` : '' }} · Swap {{ snap ? pct(snap.memSwapPercent) : '—' }}</div>
      </div>
      <div class="rounded-md border border-line bg-raised/60 p-2">
        <div class="flex justify-between text-[11px]"><span class="text-text-sub">磁盘 /</span><span class="text-text-main">{{ snap ? pct(snap.diskPercent) : '—' }}</span></div>
        <div class="mt-1 h-1.5 rounded bg-overlay/30"><div class="h-full rounded bg-warn" :style="barStyle(snap?.diskPercent)"/></div>
        <div class="mt-0.5 text-[10px] text-text-dim">{{ snap ? `${(snap.diskUsedGb ?? 0).toFixed(1)} / ${(snap.diskTotalGb ?? 0).toFixed(1)} GB` : '' }} · inode {{ snap ? pct(snap.diskInodePercent) : '—' }}</div>
      </div>
      <div class="rounded-md border border-line bg-raised/60 p-2">
        <div class="flex justify-between text-[11px]"><span class="text-text-sub">网络</span><span class="text-text-main">↓ {{ snap ? fmtBytes(snap.netRxRate) + '/s' : '—' }}</span></div>
        <div class="mt-1 text-[10px] text-text-dim">↑ {{ snap ? fmtBytes(snap.netTxRate) + '/s' : '—' }} · 累计 ↓{{ snap ? fmtBytes(snap.netRxTotal) : '—' }} ↑{{ snap ? fmtBytes(snap.netTxTotal) : '—' }}</div>
        <div class="mt-0.5 text-[10px] text-text-dim">运行 {{ snap ? fmtDur(snap.uptimeSecs ?? 0) : '—' }}</div>
      </div>
    </div>

    <!-- 磁盘分区 (简版: 仅当有多个本地分区时展示) -->
    <div v-if="snap?.disks && snap.disks.length > 1" class="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1 rounded-md border border-line/60 bg-panel/40 px-2 py-1 text-[10px] text-text-sub">
      <span class="shrink-0 text-text-dim">分区</span>
      <span v-for="d in snap.disks" :key="d.mount" class="flex items-center gap-1" :title="`${d.fsType} · ${(d.totalGb ?? 0).toFixed(1)} GB`">
        <span class="text-text-dim">{{ d.mount }}</span>
        <span :class="(d.percent ?? 0) > 85 ? 'text-danger' : 'text-text-2'">{{ pct(d.percent) }}</span>
      </span>
    </div>

    <!-- 进程/服务 -->
    <div class="mt-2 h-[300px]">
      <NTabs v-model:value="currentTab" size="small" type="line" animated>
        <NTabPane name="process" :tab="`进程 (${snap?.processes?.length ?? 0})`">
          <div class="h-[248px]">
            <ProcessTable :processes="snap?.processes || []" :loading="!!activeState?.loading"/>
          </div>
        </NTabPane>
        <NTabPane name="service" :tab="`服务 (${snap?.services?.length ?? 0})`">
          <div v-if="activeConn" class="h-[248px]">
            <ServiceTable :services="snap?.services || []" :conn-id="activeConn" @changed="onChanged"/>
          </div>
        </NTabPane>
      </NTabs>
    </div>
    <template #footer>
      <div class="flex justify-end">
        <NButton size="small" @click="onClose">关闭</NButton>
      </div>
    </template>
  </NModal>
</template>
