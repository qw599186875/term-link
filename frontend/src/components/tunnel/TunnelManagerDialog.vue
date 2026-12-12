<script lang="ts" setup>
import {computed, onBeforeUnmount, reactive, watch} from 'vue'
import {NButton, useDialog, useMessage} from 'naive-ui'
import {Globe, Pencil, Play, Plus, Power, RefreshCw, Trash2} from 'lucide-vue-next'
import ModalFrame from '@/components/common/ModalFrame.vue'
import TunnelEditDialog from './TunnelEditDialog.vue'
import {useTunnelStore} from '@/stores/tunnel'
import {useSessionStore} from '@/stores/session'
import {model} from '../../../wailsjs/go/models'

type TunnelConfig = model.TunnelConfig

const props = defineProps<{show: boolean}>()
const emit = defineEmits<{'update:show': [v: boolean]}>()

const tunnel = useTunnelStore()
const session = useSessionStore()
const message = useMessage()
const dialog = useDialog()

const edit = reactive<{show: boolean; item: TunnelConfig | null}>({show: false, item: null})
let timer: number | undefined

const typeText: Record<string, string> = {
  local: '本地转发', remote: '远程转发', dynamic: '动态SOCKS'
}

function openNew() {
  edit.item = null
  edit.show = true
}
function openEdit(t: TunnelConfig) {
  edit.item = t
  edit.show = true
}
function remove(t: TunnelConfig) {
  dialog.warning({
    title: '删除隧道',
    content: `确定删除隧道「${t.name}」?`,
    positiveText: '删除',
    negativeText: '取消',
    onPositiveClick: () =>
      tunnel.remove(t.id).catch((e) => message.error(String(e)))
  })
}
function sessionName(id: string) {
  return session.sessions.find((s) => s.id === id)?.name || (id ? `#${id.slice(0, 6)}` : '(未选)')
}

function desc(t: TunnelConfig): string {
  if (t.tunnelType === 'dynamic') {
    const rules = t.proxyRules?.length ? `${t.proxyRules.length} 条规则` : '无规则'
    const def = t.proxyDefaultAction === 'direct' ? '直连' : '代理'
    return `${t.localHost}:${t.localPort} → SOCKS5 · ${rules}/默认${def}`
  }
  if (t.tunnelType === 'remote') return `:${t.localPort} ← ${t.remoteHost}:${t.remotePort}`
  return `${t.localHost}:${t.localPort} → ${t.remoteHost}:${t.remotePort}`
}

function dotClass(t: TunnelConfig): string {
  const s = tunnel.states[t.id]
  if (s?.running) return 'bg-success shadow-[0_0_6px_var(--tl-success)]'
  if (s?.error) return 'bg-danger'
  return 'bg-text-dim/40'
}
function dotTitle(t: TunnelConfig): string {
  const s = tunnel.states[t.id]
  if (s?.running) return s.needsRestart ? '运行中（配置已改，需重启生效）' : '运行中'
  if (s?.error) return `启动失败：${s.error}`
  return '已停止'
}

async function toggleT(t: TunnelConfig) {
  try {
    await tunnel.toggle(t.id)
  } catch (e) {
    message.error(String(e))
  }
}

function onSaved() {
  void tunnel.loadConfig().then(() => tunnel.refreshStates()).catch(() => undefined)
}

watch(
  () => props.show,
  (open) => {
    if (open) {
      void session.loadAll().catch(() => undefined)
      void tunnel.loadConfig().then(() => tunnel.refreshStates())
      timer = window.setInterval(() => void tunnel.refreshStates().catch(() => undefined), 1500)
    } else if (timer) {
      window.clearInterval(timer)
      timer = undefined
    }
  },
  {immediate: true}
)
onBeforeUnmount(() => {
  if (timer) window.clearInterval(timer)
})

const countText = computed(() => `${tunnel.runningCount}/${tunnel.list.length} 运行`)
</script>

<template>
  <ModalFrame
    :show="show"
    title="SSH 隧道管理"
    :width="780"
    max-height="80vh"
    @update:show="emit('update:show', $event)"
  >
    <!-- 工具行 -->
    <div class="mb-2 flex items-center gap-2">
      <NButton size="small" type="primary" @click="openNew">
        <template #icon><Plus :size="13"/></template>
        新建隧道
      </NButton>
      <NButton size="small" :disabled="tunnel.runningCount === tunnel.list.length" @click="tunnel.startAll().catch((e) => message.error(String(e)))">
        <template #icon><Play :size="13"/></template>
        全部启动
      </NButton>
      <NButton size="small" :disabled="tunnel.runningCount === 0" @click="tunnel.stopAll().catch((e) => message.error(String(e)))">
        <template #icon><Power :size="13"/></template>
        全部停止
      </NButton>
      <NButton size="small" @click="tunnel.refreshStates().catch((e) => message.error(String(e)))">
        <template #icon><RefreshCw :size="13"/></template>
        刷新
      </NButton>
      <span class="ml-auto text-[11px] text-text-dim">{{ countText }}</span>
    </div>

    <!-- 隧道列表 -->
    <div class="max-h-[420px] space-y-1 overflow-y-auto">
      <div
        v-for="t in tunnel.list"
        :key="t.id"
        class="flex items-center gap-2 rounded border border-line/50 bg-raised/40 px-2 py-1.5 text-xs"
      >
        <span class="h-2 w-2 shrink-0 rounded-full" :class="dotClass(t)" :title="dotTitle(t)"/>
        <Globe :size="13" class="shrink-0 text-primary"/>
        <span class="min-w-[110px] shrink-0 truncate font-semibold text-text-main" :title="t.name">{{ t.name }}</span>
        <span class="shrink-0 rounded bg-primary/10 px-1.5 py-0.5 text-[10px] text-primary">{{ typeText[t.tunnelType] || t.tunnelType }}</span>
        <span class="min-w-0 flex-1 truncate text-text-sub" :title="desc(t)">{{ desc(t) }}</span>
        <span
          v-if="tunnel.states[t.id]?.error && !tunnel.states[t.id]?.running"
          class="shrink-0 rounded bg-danger/15 px-1.5 py-0.5 text-[10px] text-danger"
          :title="tunnel.states[t.id]?.error"
        >
          启动失败
        </span>
        <span
          v-else-if="tunnel.states[t.id]?.running && tunnel.states[t.id]?.needsRestart"
          class="shrink-0 rounded bg-warn/15 px-1.5 py-0.5 text-[10px] text-warn"
          title="监听地址/端口/会话已改，重启后生效"
        >
          需重启
        </span>
        <span class="hidden shrink-0 text-[10px] text-text-dim md:inline" :title="'承载会话: ' + sessionName(t.sshSessionId)">{{ sessionName(t.sshSessionId) }}</span>
        <span v-if="t.autoStart" class="shrink-0 text-[10px] text-text-dim">自启</span>
        <div class="flex shrink-0 items-center gap-0.5">
          <button
            class="icon-btn"
            :title="tunnel.states[t.id]?.running ? '停止' : '启动'"
            @click="toggleT(t)"
          >
            <component :is="tunnel.states[t.id]?.running ? Power : Play" :size="12"/>
          </button>
          <button class="icon-btn" title="编辑" @click="openEdit(t)"><Pencil :size="12"/></button>
          <button class="icon-btn" title="删除" @click="remove(t)"><Trash2 :size="12"/></button>
        </div>
      </div>
      <div v-if="!tunnel.list.length" class="py-8 text-center text-xs text-text-dim">
        暂无隧道 — 点击「新建隧道」创建(需先连接承载的 SSH 会话)
      </div>
    </div>

    <div class="mt-2 border-t border-line pt-2 text-[11px] text-text-dim">
      说明: 本地转发/动态 SOCKS 复用已建立的 SSH 会话出网; 动态 SOCKS 按规则分流(本机直连或经 SSH); 远程转发暂未支持。
    </div>

    <TunnelEditDialog v-model:show="edit.show" :item="edit.item" @saved="onSaved"/>
  </ModalFrame>
</template>

<style scoped>
.icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  border-radius: 3px;
  color: var(--tl-text-sub);
  background: transparent;
  border: 0;
}
.icon-btn:hover {
  background: rgb(var(--tl-primary-rgb) / 0.15);
  color: var(--tl-primary);
}
</style>
