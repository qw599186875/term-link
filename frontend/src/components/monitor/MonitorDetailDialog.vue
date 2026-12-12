<script lang="ts" setup>
import {computed, ref, watch} from 'vue'
import {NSelect, NTabs, NTabPane, NButton, useMessage} from 'naive-ui'
import {RefreshCw} from 'lucide-vue-next'
import {UpdateSessionMonitorPrefs} from '@/bridge'
import {useMonitorStore, type MonitorState} from '@/stores/monitor'
import {useTabStore} from '@/stores/tab'
import {useSessionStore} from '@/stores/session'
import {fmtBytes, fmtDur, pct, barStyle} from '@/utils/monfmt'
import ModalFrame from '@/components/common/ModalFrame.vue'
import ProcessTable from './ProcessTable.vue'
import ServiceTable from './ServiceTable.vue'
import DockerTable from './DockerTable.vue'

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
const sessionStore = useSessionStore()
const message = useMessage()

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
const activeSessionId = ref('')
const activeState = computed<MonitorState | undefined>(() => (activeConn.value ? monitor.states[activeConn.value] : undefined))
const snap = computed(() => activeState.value?.snap || null)
const currentTab = ref('process')
/** Docker 页签首次进入才挂载, 避免每次打开监控都执行 docker ps。 */
const dockerVisited = ref(false)

watch(currentTab, (v) => {
  if (v === 'docker') dockerVisited.value = true
})

/** 打开时记住原 enabled 状态, 关闭后恢复, 避免干扰简版监控条。 */
const prevEnabled = new Map<string, boolean>()
let lastTitle = ''

/* ---- 置顶项(随会话持久化, 下次打开保持置顶) ---- */
const pinProcs = ref<string[]>([])
const pinSvcs = ref<string[]>([])
let saveChain: Promise<void> = Promise.resolve()

function syncPins() {
  const s = activeSessionId.value ? sessionStore.sessionById(activeSessionId.value) : undefined
  pinProcs.value = [...(s?.monitorPinnedProcesses || [])]
  pinSvcs.value = [...(s?.monitorPinnedServices || [])]
}

function persistPins() {
  const sid = activeSessionId.value
  if (!sid) return
  const procs = [...pinProcs.value]
  const svcs = [...pinSvcs.value]
  // 串行落盘, 避免连续点击导致后写覆盖先写
  saveChain = saveChain
    .then(() => UpdateSessionMonitorPrefs(sid, procs, svcs))
    .catch((e) => {
      message.error(String(e))
    })
}

/** 切换进程名/服务名置顶; 同时更新内存中的会话对象, 供会话编辑页原样回写。 */
function togglePin(kind: 'process' | 'service', name: string) {
  const list = kind === 'process' ? pinProcs : pinSvcs
  const idx = list.value.indexOf(name)
  if (idx >= 0) list.value.splice(idx, 1)
  else list.value.push(name)
  const s = activeSessionId.value ? sessionStore.sessionById(activeSessionId.value) : undefined
  if (s) {
    s.monitorPinnedProcesses = [...pinProcs.value]
    s.monitorPinnedServices = [...pinSvcs.value]
  }
  persistPins()
}

/* ---- 指标不可用兜底: 隐藏对应卡片, 并在顶部说明原因 ---- */
const SECTION_LABELS: Record<string, string> = {
  cpu: 'CPU', memory: '内存', uptime: '负载/运行时长', disk: '磁盘',
  inode: 'inode', network: '网络', processes: '进程', services: '服务'
}
const unavailable = computed(() => new Set(snap.value?.unavailable || []))
const unavailableText = computed(() =>
  [...unavailable.value].map((k) => SECTION_LABELS[k] || k).join('、'))
/** 有数据但该段明确不可用 → 隐藏; 尚未采样时保留占位卡片。 */
function hidden(section: string): boolean {
  return Boolean(snap.value) && unavailable.value.has(section)
}
const visibleCards = computed(() => ['cpu', 'memory', 'disk', 'network'].filter((k) => !hidden(k)))
const gridStyle = computed(() => ({
  gridTemplateColumns: `repeat(${Math.max(1, visibleCards.value.length)}, minmax(0, 1fr))`
}))

// 服务不可用(非 systemd/无权限)时页签被隐藏, 若正停留在该页签则切回进程页
watch(
  () => hidden('services'),
  (hideSvcs) => {
    if (hideSvcs && currentTab.value === 'service') currentTab.value = 'process'
  }
)

function activate(connId: string, sessionId: string, title: string) {
  if (activeConn.value === connId) return
  restorePrev()
  const st = monitor.openMonitor(connId, sessionId)
  prevEnabled.set(connId, st.enabled)
  if (!st.enabled) monitor.setEnabled(connId, true)
  monitor.setVisible(connId, true)
  activeConn.value = connId
  activeSessionId.value = sessionId
  lastTitle = title || targets.value.find((x) => x.value === connId)?.label || ''
  syncPins()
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
      activeSessionId.value = ''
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
  <ModalFrame
    :show="props.show"
    :title="props.title ? `监控详情 — ${props.title}` : '远程监控'"
    :width="1000"
    max-height="80vh"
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

    <!-- 部分指标不可用(权限/非 Linux/受限容器): 说明并隐藏对应内容 -->
    <div
      v-if="unavailable.size"
      class="mb-1.5 rounded border border-warn/40 bg-warn/10 px-2 py-1 text-[10px] text-warn"
    >
      以下指标不可用，已自动隐藏: {{ unavailableText }}。可能缺少 /proc 读取权限、非 Linux 系统或不支持 systemd。
    </div>

    <!-- 概览 KPI(仅展示可用指标) -->
    <div class="grid gap-2" :style="gridStyle">
      <div v-if="!hidden('cpu')" class="rounded-md border border-line bg-raised/60 p-2">
        <div class="flex justify-between text-[11px]"><span class="text-text-sub">CPU</span><span class="text-text-main">{{ snap ? pct(snap.cpuPercent) : '—' }}</span></div>
        <div class="mt-1 h-1.5 rounded bg-overlay/30"><div class="h-full rounded bg-primary" :style="barStyle(snap?.cpuPercent)"/></div>
        <div class="mt-0.5 text-[10px] text-text-dim">
          {{ snap?.cpuCores?.length ? snap.cpuCores.length + ' 核' : '' }}
          <template v-if="snap && !hidden('uptime') && (snap.load1 || snap.load5 || snap.load15)">
            负载 {{ `${(snap.load1 ?? 0).toFixed(2)}/${(snap.load5 ?? 0).toFixed(2)}/${(snap.load15 ?? 0).toFixed(2)}` }}
          </template>
        </div>
      </div>
      <div v-if="!hidden('memory')" class="rounded-md border border-line bg-raised/60 p-2">
        <div class="flex justify-between text-[11px]"><span class="text-text-sub">内存</span><span class="text-text-main">{{ snap ? pct(snap.memPercent) : '—' }}</span></div>
        <div class="mt-1 h-1.5 rounded bg-overlay/30"><div class="h-full rounded bg-accent" :style="barStyle(snap?.memPercent)"/></div>
        <div class="mt-0.5 text-[10px] text-text-dim">
          {{ snap ? `${(snap.memUsedMb ?? 0).toFixed(0)} / ${(snap.memTotalMb ?? 0).toFixed(0)} MB` : '' }}
          <template v-if="snap && (snap.memSwapTotalMb ?? 0) > 0"> · Swap {{ pct(snap.memSwapPercent) }}</template>
        </div>
      </div>
      <div v-if="!hidden('disk')" class="rounded-md border border-line bg-raised/60 p-2">
        <div class="flex justify-between text-[11px]"><span class="text-text-sub">磁盘 /</span><span class="text-text-main">{{ snap ? pct(snap.diskPercent) : '—' }}</span></div>
        <div class="mt-1 h-1.5 rounded bg-overlay/30"><div class="h-full rounded bg-warn" :style="barStyle(snap?.diskPercent)"/></div>
        <div class="mt-0.5 text-[10px] text-text-dim">
          {{ snap ? `${(snap.diskUsedGb ?? 0).toFixed(1)} / ${(snap.diskTotalGb ?? 0).toFixed(1)} GB` : '' }}
          <template v-if="snap && !hidden('inode') && (snap.diskInodeTotal ?? 0) > 0"> · inode {{ pct(snap.diskInodePercent) }}</template>
        </div>
      </div>
      <div v-if="!hidden('network')" class="rounded-md border border-line bg-raised/60 p-2">
        <div class="flex justify-between text-[11px]"><span class="text-text-sub">网络</span><span class="text-text-main">↓ {{ snap ? fmtBytes(snap.netRxRate) + '/s' : '—' }}</span></div>
        <div class="mt-1 text-[10px] text-text-dim">↑ {{ snap ? fmtBytes(snap.netTxRate) + '/s' : '—' }} · 累计 ↓{{ snap ? fmtBytes(snap.netRxTotal) : '—' }} ↑{{ snap ? fmtBytes(snap.netTxTotal) : '—' }}</div>
        <div class="mt-0.5 text-[10px] text-text-dim">运行 {{ snap && !hidden('uptime') ? fmtDur(snap.uptimeSecs ?? 0) : '—' }}</div>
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

    <!-- 进程/服务/Docker -->
    <div class="mt-2 h-[320px]">
      <NTabs v-model:value="currentTab" size="small" type="line" animated>
        <NTabPane name="process" :tab="`进程 (${snap?.processes?.length ?? 0})`">
          <div class="h-[268px]">
            <div v-if="hidden('processes')" class="py-8 text-center text-xs text-text-dim">
              该主机不提供进程信息(缺少 ps 命令、/proc 无读取权限或受限容器环境)
            </div>
            <ProcessTable
              v-else
              :processes="snap?.processes || []"
              :loading="!!activeState?.loading"
              :pins="pinProcs"
              @toggle-pin="(n: string) => togglePin('process', n)"
            />
          </div>
        </NTabPane>
        <NTabPane v-if="!hidden('services')" name="service" :tab="`服务 (${snap?.services?.length ?? 0})`">
          <div v-if="activeConn" class="h-[268px]">
            <ServiceTable
              :services="snap?.services || []"
              :conn-id="activeConn"
              :pins="pinSvcs"
              @changed="onChanged"
              @toggle-pin="(n: string) => togglePin('service', n)"
            />
          </div>
        </NTabPane>
        <NTabPane name="docker" tab="Docker">
          <div v-if="activeConn && dockerVisited" class="h-[268px]">
            <DockerTable :key="activeConn" :conn-id="activeConn"/>
          </div>
          <div v-else class="py-8 text-center text-xs text-text-dim">
            {{ activeConn ? '切换到本页签后读取容器列表…' : '请选择要管理的会话' }}
          </div>
        </NTabPane>
      </NTabs>
    </div>
    <template #footer>
      <NButton size="small" @click="onClose">关闭</NButton>
    </template>
  </ModalFrame>
</template>
