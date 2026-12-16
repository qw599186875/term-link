<script lang="ts" setup>
import {computed, reactive, ref, watch} from 'vue'
import {NButton, NSelect, NTabPane, NTabs, useMessage} from 'naive-ui'
import {RefreshCw} from 'lucide-vue-next'
import {UpdateSessionMonitorPrefs, UpdateSessionMonitorTablePins} from '@/bridge'
import {useMonitorStore, type MonitorState} from '@/stores/monitor'
import {useTabStore} from '@/stores/tab'
import {useSessionStore} from '@/stores/session'
import ModalFrame from '@/components/common/ModalFrame.vue'
import ProcessTable from './ProcessTable.vue'
import ServiceTable from './ServiceTable.vue'
import DockerTable from './DockerTable.vue'
import MonitorPerformanceTab from './MonitorPerformanceTab.vue'
import MonitorNicsTab from './MonitorNicsTab.vue'
import MonitorDisksTab from './MonitorDisksTab.vue'
import MonitorPortsTab from './MonitorPortsTab.vue'
import MonitorFirewallTab from './MonitorFirewallTab.vue'
import MonitorSystemTab from './MonitorSystemTab.vue'

/** 详情对话框: pane 固定模式(从底部监控条进入)或目标选择模式(工具→远程监控)。 */
const props = defineProps<{
  show: boolean
  connId?: string
  sessionId?: string
  title?: string
}>()
const emit = defineEmits<{'update:show': [v: boolean]}>()

const monitor = useMonitorStore()
const tabStore = useTabStore()
const sessionStore = useSessionStore()
const message = useMessage()

const menuTarget = ref('')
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
const history = computed(() => activeState.value?.history || [])
const currentTab = ref('performance')
const dockerVisited = ref(false)
watch(currentTab, (v) => { if (v === 'docker') dockerVisited.value = true })

const prevEnabled = new Map<string, boolean>()
let lastTitle = ''

/* ---- 置顶项(随会话持久化) ---- */
const pinProcs = ref<string[]>([])
const pinSvcs = ref<string[]>([])
const tablePins = reactive<Record<string, string[]>>({nics: [], ports: [], disks: [], firewall: []})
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
  s.monitorTablePins = {nics: [...tablePins.nics], ports: [...tablePins.ports], disks: [...tablePins.disks], firewall: [...tablePins.firewall]}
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

/* ---- 指标不可用兜底 ---- */
const SECTION_LABELS: Record<string, string> = {
  cpu: 'CPU', memory: '内存', uptime: '负载/运行时长', disk: '磁盘', inode: 'inode',
  network: '网络', processes: '进程', services: '服务', nics: '网卡', ports: '端口',
  firewall: '防火墙', system: '系统信息', hardware: '硬件设备', ipmi: 'IPMI'
}
const unavailable = computed(() => snap.value?.unavailable || [])
const unavailableText = computed(() => unavailable.value.map((k) => SECTION_LABELS[k] || k).join('、'))
function hidden(section: string): boolean {
  return Boolean(snap.value) && unavailable.value.includes(section)
}

// 服务不可用时若停留在服务页切回进程页
watch(() => hidden('services'), (hideSvcs) => {
  if (hideSvcs && currentTab.value === 'service') currentTab.value = 'process'
})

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

watch(() => props.show, (open) => {
  if (open) {
    currentTab.value = 'performance'
    if (props.connId) {
      activate(props.connId, props.sessionId || props.connId, props.title || '')
    } else {
      const first = targets.value[0]
      if (first && !menuTarget.value) onPickTarget(first.value)
    }
  } else {
    restorePrev()
    activeConn.value = ''
    activeSessionId.value = ''
  }
})

watch(() => props.connId, (v, o) => {
  if (!props.show || !v) return
  if (v !== o) activate(v, props.sessionId || v, props.title || '')
})

function onPickTarget(val: string) {
  if (!val) return
  menuTarget.value = val
  const t = targets.value.find((x) => x.value === val)
  if (t) activate(val, t.sessionId, t.title)
}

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
    :width="1180"
    max-height="88vh"
    @update:show="(v: boolean) => !v && onClose()"
  >
    <!-- 目标与轮询 -->
    <div class="mb-2 flex items-center gap-2">
      <NSelect
        v-if="!props.connId"
        :value="menuTarget"
        :options="targets"
        placeholder="选择已连接的 SSH 会话"
        style="width: 280px"
        size="small"
        @update:value="onPickTarget"
      />
      <span v-else class="truncate text-xs text-text-sub">{{ lastTitle }}</span>
      <span class="text-[11px] text-text-dim">轮询</span>
      <select class="h-6 rounded border border-line bg-canvas px-1 text-[11px] text-text-sub outline-none" :value="activeState?.intervalMs || 3000" @change="interval(Number(($event.target as HTMLSelectElement).value))">
        <option :value="1000">1s</option>
        <option :value="3000">3s</option>
        <option :value="5000">5s</option>
        <option :value="10000">10s</option>
      </select>
      <NButton size="tiny" :loading="activeState?.loading" @click="onChanged">
        <template #icon><RefreshCw :size="12"/></template>
        立即采样
      </NButton>
      <span v-if="activeState?.error" class="ml-auto max-w-[360px] truncate text-[10px] text-danger" :title="activeState.error">{{ activeState.error }}</span>
      <span v-else class="ml-auto text-[10px] text-text-dim">{{ snap?.timestamp ? '更新于 ' + snap.timestamp.replace('T', ' ').slice(0, 19) : '' }}</span>
    </div>

    <div v-if="unavailable.length" class="mb-1.5 rounded border border-warn/40 bg-warn/10 px-2 py-1 text-[10px] text-warn">
      以下指标不可用，已自动隐藏/提示: {{ unavailableText }}。可能缺少 /proc 读取权限、非 Linux 系统或未安装对应命令。
    </div>

    <!-- 主标签页 -->
    <div class="h-[500px]">
      <NTabs v-model:value="currentTab" size="small" type="line" animated>
        <NTabPane name="performance" tab="性能">
          <div class="h-[470px]">
            <MonitorPerformanceTab :snap="snap" :history="history" :unavailable="unavailable"/>
          </div>
        </NTabPane>
        <NTabPane name="process" :tab="`进程 (${snap?.processes?.length ?? 0})`">
          <div class="h-[470px]">
            <div v-if="hidden('processes')" class="py-10 text-center text-xs text-text-dim">该主机不提供进程信息(缺少 ps 命令、/proc 无读取权限或受限容器环境)</div>
            <ProcessTable
              v-else
              :processes="snap?.processes || []"
              :loading="!!activeState?.loading"
              :pins="pinProcs"
              @toggle-pin="(n: string) => togglePin('process', n)"
            />
          </div>
        </NTabPane>
        <NTabPane name="port" :tab="`端口 (${snap?.ports?.length ?? 0})`">
          <div class="h-[470px]">
            <MonitorPortsTab
              :ports="snap?.ports || []"
              :pins="tablePins.ports"
              :loading="!!activeState?.loading"
              :unavailable="hidden('ports')"
              @toggle-pin="(k: string) => toggleTablePin('ports', k)"
            />
          </div>
        </NTabPane>
        <NTabPane name="disk" :tab="`磁盘 (${snap?.disks?.length ?? 0})`">
          <div class="h-[470px]">
            <MonitorDisksTab
              v-if="activeConn"
              :key="activeConn"
              :conn-id="activeConn"
              :disks="snap?.disks || []"
              :pins="tablePins.disks"
              :loading="!!activeState?.loading"
              :unavailable="hidden('disk')"
              @toggle-pin="(k: string) => toggleTablePin('disks', k)"
              @changed="onChanged"
            />
          </div>
        </NTabPane>
        <NTabPane name="nic" :tab="`网卡 (${snap?.nics?.length ?? 0})`">
          <div class="h-[470px]">
            <MonitorNicsTab
              :nics="snap?.nics || []"
              :pins="tablePins.nics"
              :loading="!!activeState?.loading"
              :unavailable="hidden('nics')"
              @toggle-pin="(k: string) => toggleTablePin('nics', k)"
            />
          </div>
        </NTabPane>
        <NTabPane name="firewall" tab="防火墙">
          <div class="h-[470px]">
            <MonitorFirewallTab
              v-if="activeConn"
              :key="activeConn"
              :conn-id="activeConn"
              :firewall="snap?.firewall || { type: '', status: '', running: false, message: '', rules: [] }"
              :pins="tablePins.firewall"
              :loading="!!activeState?.loading"
              :unavailable="hidden('firewall')"
              @toggle-pin="(k: string) => toggleTablePin('firewall', k)"
              @changed="onChanged"
            />
          </div>
        </NTabPane>
        <NTabPane v-if="!hidden('services')" name="service" :tab="`服务 (${snap?.services?.length ?? 0})`">
          <div v-if="activeConn" class="h-[470px]">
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
          <div v-if="activeConn && dockerVisited" class="h-[470px]">
            <DockerTable :key="activeConn" :conn-id="activeConn"/>
          </div>
          <div v-else class="py-10 text-center text-xs text-text-dim">
            {{ activeConn ? '切换到本页签后读取容器列表…' : '请选择要管理的会话' }}
          </div>
        </NTabPane>
        <NTabPane name="system" tab="系统信息">
          <div class="h-[470px]">
            <MonitorSystemTab :snap="snap" :unavailable="unavailable"/>
          </div>
        </NTabPane>
      </NTabs>
    </div>
    <template #footer>
      <NButton size="small" @click="onClose">关闭</NButton>
    </template>
  </ModalFrame>
</template>
