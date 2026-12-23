<script lang="ts" setup>
// NoSQL(Redis / MongoDB / Elasticsearch)工作台外壳: 管理连接生命周期与顶栏, 按协议分发到专属工作台。
// 断开/重连均需二次确认; 子工作台仅在已连接时挂载, 断开后自动卸载并重置内部状态。
import {computed, onBeforeUnmount, onMounted, ref} from 'vue'
import {NButton, useMessage} from 'naive-ui'
import {Plug, RefreshCw, Unplug} from 'lucide-vue-next'
import ConfirmDialog from '@/components/data/common/ConfirmDialog.vue'
import RedisWorkbench from '@/components/data/nosql/RedisWorkbench.vue'
import MongoWorkbench from '@/components/data/nosql/MongoWorkbench.vue'
import ElasticsearchWorkbench from '@/components/data/nosql/ElasticsearchWorkbench.vue'
import {NosqlConnect, NosqlDisconnect} from '@/bridge'
import {useSessionStore} from '@/stores/session'
import {useTabStore, type TabPane} from '@/stores/tab'
import {protocolMeta} from '@/utils/protocol'

const props = defineProps<{pane: TabPane; active: boolean}>()

const sessionStore = useSessionStore()
const tabStore = useTabStore()
const message = useMessage()

type ConnStatus = 'disconnected' | 'connecting' | 'connected' | 'error'

const connId = props.pane.connectionId || `nosql-${props.pane.id}`
if (!props.pane.connectionId) tabStore.patchPane(props.pane.id, {connectionId: connId})

const session = computed(() => sessionStore.sessionById(props.pane.sessionId || ''))
const protocol = computed(() => props.pane.protocol || session.value?.protocol || 'redis')
const meta = computed(() => protocolMeta(protocol.value))
const host = computed(() => session.value?.host || '')
const port = computed(() => session.value?.port || meta.value.defaultPort)

const status = ref<ConnStatus>('disconnected')
const errorText = ref('')

const redisRef = ref<InstanceType<typeof RedisWorkbench> | null>(null)
const mongoRef = ref<InstanceType<typeof MongoWorkbench> | null>(null)
const esRef = ref<InstanceType<typeof ElasticsearchWorkbench> | null>(null)

function errText(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
}

function setStatus(s: ConnStatus) {
  status.value = s
  tabStore.patchPane(props.pane.id, {status: s})
}

async function connect() {
  if (!props.pane.sessionId) {
    setStatus('error')
    errorText.value = '缺少会话配置, 无法连接 NoSQL 服务'
    return
  }
  if (status.value === 'connecting') return
  errorText.value = ''
  setStatus('connecting')
  try {
    await NosqlConnect(connId, props.pane.sessionId)
    setStatus('connected')
  } catch (e) {
    setStatus('error')
    errorText.value = errText(e)
    message.error('连接失败: ' + errorText.value)
  }
}

const disconnectOpen = ref(false)
const reconnectOpen = ref(false)

function requestDisconnect() {
  if (status.value !== 'connected' && status.value !== 'error') return
  disconnectOpen.value = true
}

async function doDisconnect() {
  disconnectOpen.value = false
  try {
    await NosqlDisconnect(connId)
  } catch {
    // 断开失败仅影响服务端清理, 仍重置界面状态
  }
  setStatus('disconnected')
}

function requestReconnect() {
  if (status.value === 'connected') {
    reconnectOpen.value = true
    return
  }
  if (status.value === 'connecting') return
  void connect()
}

async function doReconnect() {
  reconnectOpen.value = false
  try {
    await NosqlDisconnect(connId)
  } catch {
    // 忽略
  }
  await connect()
}

function refreshCurrent() {
  if (status.value !== 'connected') return
  if (protocol.value === 'redis') redisRef.value?.refresh()
  else if (protocol.value === 'mongodb') mongoRef.value?.refresh()
  else if (protocol.value === 'elasticsearch') esRef.value?.refresh()
}

onMounted(() => {
  void connect()
})

onBeforeUnmount(() => {
  void NosqlDisconnect(connId).catch(() => {})
})

const statusText = computed(() => {
  switch (status.value) {
    case 'connected':
      return '已连接'
    case 'connecting':
      return '连接中…'
    case 'error':
      return '连接失败'
    default:
      return '未连接'
  }
})

const statusDotClass = computed(() => {
  switch (status.value) {
    case 'connected':
      return 'bg-success'
    case 'connecting':
      return 'bg-warn animate-pulse'
    case 'error':
      return 'bg-danger'
    default:
      return 'bg-text-dim'
  }
})
</script>

<template>
  <div class="flex h-full min-h-0 flex-col overflow-hidden bg-panel">
    <!-- 顶栏 -->
    <div class="flex h-9 shrink-0 items-center gap-2 border-b border-line bg-raised/60 px-2 text-[11px]">
      <component :is="meta.icon" :size="14" class="shrink-0" :style="{color: meta.color}"/>
      <span class="min-w-0 max-w-[220px] truncate font-semibold text-text-main" :title="props.pane.title">{{ props.pane.title }}</span>
      <span class="shrink-0 rounded bg-raised px-1.5 py-0.5 text-[10px] text-text-dim">{{ meta.label }}</span>
      <span v-if="host" class="shrink-0 font-mono text-[10px] text-text-dim">{{ host }}:{{ port }}</span>
      <span class="flex shrink-0 items-center gap-1" :title="statusText">
        <span class="h-2 w-2 rounded-full" :class="statusDotClass"/>
        <span class="text-[10px] text-text-sub">{{ statusText }}</span>
      </span>

      <div class="ml-auto flex shrink-0 items-center gap-1">
        <NButton
          size="tiny"
          :disabled="status !== 'connected'"
          title="刷新当前面板数据"
          @click="refreshCurrent"
        >
          <template #icon><RefreshCw :size="11"/></template>
          刷新
        </NButton>
        <NButton
          size="tiny"
          :disabled="status === 'connecting'"
          :title="status === 'connected' ? '重新连接(将断开当前连接)' : '重新连接'"
          @click="requestReconnect"
        >
          <template #icon><Plug :size="11"/></template>
          重连
        </NButton>
        <NButton
          size="tiny"
          :disabled="status !== 'connected'"
          title="断开 NoSQL 连接"
          @click="requestDisconnect"
        >
          <template #icon><Unplug :size="11"/></template>
          断开
        </NButton>
      </div>
    </div>

    <!-- 主体 -->
    <div class="flex min-h-0 flex-1 flex-col overflow-hidden">
      <template v-if="status === 'connected'">
        <RedisWorkbench
          v-if="protocol === 'redis'"
          ref="redisRef"
          :connection-id="connId"
          :connected="status === 'connected'"
          :active="props.active"
          :host="host"
        />
        <MongoWorkbench
          v-else-if="protocol === 'mongodb'"
          ref="mongoRef"
          :connection-id="connId"
          :connected="status === 'connected'"
          :active="props.active"
        />
        <ElasticsearchWorkbench
          v-else
          ref="esRef"
          :connection-id="connId"
          :connected="status === 'connected'"
          :active="props.active"
        />
      </template>

      <!-- 未连接状态 -->
      <div v-else class="flex min-h-0 flex-1 flex-col items-center justify-center gap-2 px-6 text-center">
        <template v-if="status === 'connecting'">
          <RefreshCw :size="22" class="animate-spin text-primary"/>
          <span class="text-[12px] text-text-sub">正在连接 NoSQL 服务…</span>
          <span class="text-[11px] text-text-dim">{{ host }}:{{ port }}</span>
        </template>
        <template v-else-if="status === 'error'">
          <span class="text-[13px] font-semibold text-danger">连接失败</span>
          <span class="max-w-[560px] text-[11px] leading-4 break-all text-danger">{{ errorText }}</span>
          <NButton size="small" type="primary" @click="connect">重试连接</NButton>
        </template>
        <template v-else>
          <span class="text-[12px] text-text-sub">已断开 NoSQL 连接</span>
          <NButton size="small" type="primary" @click="connect">连接 NoSQL 服务</NButton>
        </template>
      </div>
    </div>

    <!-- 断开确认 -->
    <ConfirmDialog
      v-model:show="disconnectOpen"
      title="断开 NoSQL 连接"
      :message="`确认断开「${props.pane.title}」的连接？未保存的编辑内容将被丢弃。`"
      confirm-text="断开连接"
      danger
      @confirm="doDisconnect"
    />

    <!-- 重连确认 -->
    <ConfirmDialog
      v-model:show="reconnectOpen"
      title="重新连接 NoSQL 服务"
      message="重新连接将断开当前连接, 刷新全部面板并丢弃未保存的编辑内容, 确认继续？"
      confirm-text="重新连接"
      danger
      @confirm="doReconnect"
    />
  </div>
</template>
