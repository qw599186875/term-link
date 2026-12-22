<script lang="ts" setup>
/**
 * 监控面板主体(可复用于居中弹窗与 SSH 底部停靠面板):
 * - 顶部工具栏: 会话标题 / 轮询间隔 / 立即采样 / 更新时间与错误 / 外部操作插槽(弹出为窗口、关闭等);
 * - 指标不可用折叠细条(REQ-14);
 * - 9 个页签(名称不带数量, REQ-15), 进入页签才按需采集对应指标段;
 * - 置顶项/表格置顶随会话持久化。
 */
import {computed, reactive, ref, watch} from 'vue'
import {NButton, NTabPane, NTabs, useMessage} from 'naive-ui'
import {RefreshCw} from 'lucide-vue-next'
import {UpdateSessionMonitorPrefs, UpdateSessionMonitorTablePins} from '@/bridge'
import {useMonitorStore, type MonitorState, type MonitorTab} from '@/stores/monitor'
import {useSessionStore} from '@/stores/session'
import ProcessTable from './ProcessTable.vue'
import ServiceTable from './ServiceTable.vue'
import DockerTable from './DockerTable.vue'
import MonitorPerformanceTab from './MonitorPerformanceTab.vue'
import MonitorNicsTab from './MonitorNicsTab.vue'
import MonitorDisksTab from './MonitorDisksTab.vue'
import MonitorPortsTab from './MonitorPortsTab.vue'
import MonitorFirewallTab from './MonitorFirewallTab.vue'
import MonitorSystemTab from './MonitorSystemTab.vue'
import MonitorUnavailableBar from './MonitorUnavailableBar.vue'

const props = defineProps<{
  connId: string
  sessionId?: string
  title?: string
  /** 是否显示工具栏中的会话标题(停靠面板头部自行展示标题时可关闭) */
  showTitle?: boolean
}>()

const monitor = useMonitorStore()
const sessionStore = useSessionStore()
const message = useMessage()

const activeConn = computed(() => props.connId)
const activeSessionId = computed(() => props.sessionId || props.connId)
const activeState = computed<MonitorState | undefined>(() => (activeConn.value ? monitor.states[activeConn.value] : undefined))
const snap = computed(() => activeState.value?.snap || null)
const history = computed(() => activeState.value?.history || [])
const currentTab = ref<MonitorTab>(activeState.value?.activeTab || 'performance')

/** 重置到性能页(切换会话/关闭时调用) */
function resetTab() {
  currentTab.value = 'performance'
}
defineExpose({resetTab})

/** 当前页签采集状态(性能页用 base 的 loading/lastAt/error) */
function metaOf(tab: MonitorTab) {
  const st = activeState.value
  if (!st) return {loading: false, loaded: false, error: '', lastAt: 0}
  if (tab === 'performance') return {loading: st.loading, loaded: !!st.snap, error: st.error, lastAt: st.lastAt}
  return st.sections?.[tab] || {loading: false, loaded: false, error: '', lastAt: 0}
}

function refreshTab(tab: MonitorTab) {
  if (activeConn.value) void monitor.refreshTab(activeConn.value, tab)
}

// 页签切换: 通知 store 按页懒采集并管理该页签定时刷新
watch(currentTab, (tab) => {
  if (activeConn.value) monitor.setActiveTab(activeConn.value, tab)
})
watch(activeConn, () => {
  currentTab.value = 'performance'
  if (activeConn.value) monitor.setActiveTab(activeConn.value, 'performance')
})

/* ---- 置顶项(随会话持久化) ---- */
const pinProcs = ref<string[]>([])
const pinSvcs = ref<string[]>([])
const tablePins = reactive<Record<string, string[]>>({nics: [], ports: [], disks: [], firewall: [], docker: []})
let saveChain: Promise<void> = Promise.resolve()

function syncPins() {
  const s = activeSessionId.value ? sessionStore.sessionById(activeSessionId.value) : undefined
  pinProcs.value = [...(s?.monitorPinnedProcesses || [])]
  pinSvcs.value = [...(s?.monitorPinnedServices || [])]
  for (const k of Object.keys(tablePins)) {
    tablePins[k] = [...((s?.monitorTablePins as Record<string, string[]> | undefined)?.[k] || [])]
  }
}

function persistPins() {
  const sid = activeSessionId.value
  if (!sid) return
  const procs = [...pinProcs.value]
  const svcs = [...pinSvcs.value]
  const pinsCopy: Record<string, string[]> = {}
  for (const k of Object.keys(tablePins)) pinsCopy[k] = [...tablePins[k]]
  saveChain = saveChain
    .then(async () => {
      await UpdateSessionMonitorPrefs(sid, procs, svcs)
      for (const k of Object.keys(pinsCopy)) await UpdateSessionMonitorTablePins(sid, k, pinsCopy[k])
    })
    .catch((e) => { message.error(String(e)) })
}

function syncSessionFields() {
  const s = activeSessionId.value ? sessionStore.sessionById(activeSessionId.value) : undefined
  if (!s) return
  s.monitorPinnedProcesses = [...pinProcs.value]
  s.monitorPinnedServices = [...pinSvcs.value]
  s.monitorTablePins = {
    nics: [...tablePins.nics], ports: [...tablePins.ports], disks: [...tablePins.disks],
    firewall: [...tablePins.firewall], docker: [...tablePins.docker]
  }
}

function togglePin(kind: 'process' | 'service', name: string) {
  const list = kind === 'process' ? pinProcs : pinSvcs
  const idx = list.value.indexOf(name)
  if (idx >= 0) list.value.splice(idx, 1)
  else list.value.push(name)
  syncSessionFields()
  persistPins()
}

function toggleTablePin(table: string, key: string) {
  const list = tablePins[table] || (tablePins[table] = [])
  const idx = list.indexOf(key)
  if (idx >= 0) list.splice(idx, 1)
  else list.push(key)
  syncSessionFields()
  persistPins()
}

watch(activeSessionId, () => syncPins(), {immediate: true})

/* ---- 指标不可用提示 ---- */
const unavailable = computed(() => snap.value?.unavailable || [])
const unavailableDetails = computed(() => snap.value?.unavailableDetail || [])
const unavailableDismissed = computed(() => Boolean(activeConn.value) && monitor.isUnavailableDismissed(activeConn.value))
function hidden(section: string): boolean {
  return Boolean(snap.value) && unavailable.value.includes(section)
}

// 服务不可用时若停留在服务页切回进程页
watch(() => hidden('services'), (hideSvcs) => {
  if (hideSvcs && currentTab.value === 'service') currentTab.value = 'process'
})

function onChanged() {
  if (activeConn.value) void monitor.refreshNow(activeConn.value)
}

function interval(v: number) {
  if (activeConn.value) monitor.setIntervalMs(activeConn.value, v)
}
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <!-- 顶部工具栏 -->
    <div class="mb-2 flex shrink-0 items-center gap-2">
      <span v-if="showTitle !== false" class="max-w-[260px] truncate text-xs font-semibold text-text-sub" :title="title">{{ title || '远程监控' }}</span>
      <span class="text-[11px] text-text-dim">轮询</span>
      <select class="h-6 rounded border border-line bg-canvas px-1 text-[11px] text-text-sub outline-none" :value="activeState?.intervalMs || 10000" @change="interval(Number(($event.target as HTMLSelectElement).value))">
        <option :value="1000">1s</option>
        <option :value="3000">3s</option>
        <option :value="5000">5s</option>
        <option :value="10000">10s</option>
      </select>
      <NButton size="tiny" :loading="activeState?.loading" @click="onChanged">
        <template #icon><RefreshCw :size="12"/></template>
        立即采样
      </NButton>
      <span v-if="activeState?.error" class="max-w-[360px] truncate text-[10px] text-danger" :title="activeState.error">{{ activeState.error }}</span>
      <span v-else class="text-[10px] text-text-dim">{{ snap?.timestamp ? '更新于 ' + snap.timestamp.replace('T', ' ').slice(0, 19) : '' }}</span>
      <span class="flex-1"/>
      <slot name="actions"/>
    </div>

    <MonitorUnavailableBar
      v-if="unavailable.length && !unavailableDismissed"
      :sections="unavailable"
      :details="unavailableDetails"
      @dismiss="monitor.dismissUnavailable(activeConn)"
    />

    <!-- 主标签页(名称不带数量) -->
    <div class="min-h-0 flex-1">
      <NTabs v-model:value="currentTab" size="small" type="line" class="monitor-tabs h-full">
        <NTabPane name="performance" tab="性能">
          <div class="flex min-h-0 flex-1 flex-col">
            <MonitorPerformanceTab
              :snap="snap"
              :history="history"
              :unavailable="unavailable"
              :loading="metaOf('performance').loading"
              :error="metaOf('performance').error"
              :last-at="metaOf('performance').lastAt"
              @refresh="refreshTab('performance')"
            />
          </div>
        </NTabPane>
        <NTabPane name="process" tab="进程">
          <div class="flex min-h-0 flex-1 flex-col">
            <div v-if="hidden('processes')" class="py-10 text-center text-xs text-text-dim">该主机不提供进程信息(缺少 ps 命令、/proc 无读取权限或受限容器环境)</div>
            <ProcessTable
              v-else
              :conn-id="activeConn"
              :filter="activeState?.processFilter || ''"
              :processes="snap?.processes || []"
              :truncated="!!snap?.processesTruncated"
              :loading="metaOf('process').loading"
              :error="metaOf('process').error"
              :last-at="metaOf('process').lastAt"
              :pins="pinProcs"
              @refresh="refreshTab('process')"
              @filter-change="(v: string) => monitor.setProcessFilter(activeConn, v)"
              @toggle-pin="(n: string) => togglePin('process', n)"
            />
          </div>
        </NTabPane>
        <NTabPane name="port" tab="端口">
          <div class="flex min-h-0 flex-1 flex-col">
            <MonitorPortsTab
              :ports="snap?.ports || []"
              :pins="tablePins.ports"
              :loading="metaOf('port').loading"
              :error="metaOf('port').error"
              :last-at="metaOf('port').lastAt"
              :unavailable="hidden('ports')"
              @refresh="refreshTab('port')"
              @toggle-pin="(k: string) => toggleTablePin('ports', k)"
            />
          </div>
        </NTabPane>
        <NTabPane name="disk" tab="磁盘">
          <div class="flex min-h-0 flex-1 flex-col">
            <MonitorDisksTab
              v-if="activeConn"
              :key="activeConn"
              :conn-id="activeConn"
              :disks="snap?.disks || []"
              :pins="tablePins.disks"
              :loading="metaOf('disk').loading"
              :error="metaOf('disk').error"
              :last-at="metaOf('disk').lastAt"
              :unavailable="hidden('disk')"
              @refresh="refreshTab('disk')"
              @toggle-pin="(k: string) => toggleTablePin('disks', k)"
              @changed="onChanged"
            />
          </div>
        </NTabPane>
        <NTabPane name="nic" tab="网卡">
          <div class="flex min-h-0 flex-1 flex-col">
            <MonitorNicsTab
              :nics="snap?.nics || []"
              :pins="tablePins.nics"
              :loading="metaOf('nic').loading"
              :error="metaOf('nic').error"
              :last-at="metaOf('nic').lastAt"
              :unavailable="hidden('nics')"
              @refresh="refreshTab('nic')"
              @toggle-pin="(k: string) => toggleTablePin('nics', k)"
            />
          </div>
        </NTabPane>
        <NTabPane name="firewall" tab="防火墙">
          <div class="flex min-h-0 flex-1 flex-col">
            <MonitorFirewallTab
              v-if="activeConn"
              :key="activeConn"
              :conn-id="activeConn"
              :firewall="snap?.firewall || {type: '', status: '', running: false, message: '', rules: []}"
              :pins="tablePins.firewall"
              :loading="metaOf('firewall').loading"
              :error="metaOf('firewall').error"
              :last-at="metaOf('firewall').lastAt"
              :unavailable="hidden('firewall')"
              :kind="monitor.firewallKinds[activeConn] || ''"
              @refresh="refreshTab('firewall')"
              @toggle-pin="(k: string) => toggleTablePin('firewall', k)"
              @select-kind="(k: string) => monitor.setFirewallKind(activeConn, k)"
              @changed="onChanged"
            />
          </div>
        </NTabPane>
        <NTabPane v-if="!hidden('services')" name="service" tab="服务">
          <div v-if="activeConn" class="flex min-h-0 flex-1 flex-col">
            <ServiceTable
              :services="snap?.services || []"
              :conn-id="activeConn"
              :pins="pinSvcs"
              :loading="metaOf('service').loading"
              :error="metaOf('service').error"
              :last-at="metaOf('service').lastAt"
              @refresh="refreshTab('service')"
              @changed="onChanged"
              @toggle-pin="(n: string) => togglePin('service', n)"
            />
          </div>
        </NTabPane>
        <NTabPane name="docker" tab="Docker">
          <div class="flex min-h-0 flex-1 flex-col">
            <DockerTable
              v-if="activeConn"
              :key="activeConn"
              :conn-id="activeConn"
              :pins="tablePins.docker"
              @toggle-pin="(k: string) => toggleTablePin('docker', k)"
            />
          </div>
        </NTabPane>
        <NTabPane name="system" tab="系统信息">
          <div class="flex min-h-0 flex-1 flex-col">
            <MonitorSystemTab
              :snap="snap"
              :unavailable="unavailable"
              :loading="metaOf('system').loading"
              :error="metaOf('system').error"
              :last-at="metaOf('system').lastAt"
              @refresh="refreshTab('system')"
            />
          </div>
        </NTabPane>
      </NTabs>
    </div>
  </div>
</template>

<style scoped>
/* 让 n-tabs 的内容区占满剩余高度, 各页签内部列表才能用 flex-1 + overflow-auto 正常滚动。
   naive-ui 默认 .n-tabs-pane-wrapper 不参与 flex 伸缩, 会按内容撑高导致列表无法滚动。 */
.monitor-tabs :deep(.n-tabs-nav) {
  flex-shrink: 0;
}

.monitor-tabs :deep(.n-tabs-pane-wrapper) {
  display: flex;
  flex: 1 1 0%;
  flex-direction: column;
  min-height: 0;
  overflow: hidden;
}

.monitor-tabs :deep(.n-tab-pane) {
  display: flex;
  flex: 1 1 0%;
  flex-direction: column;
  box-sizing: border-box;
  min-height: 0;
  padding: 4px 0 0;
}
</style>
