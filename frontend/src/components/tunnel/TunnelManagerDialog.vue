<script lang="ts" setup>
import {computed, onBeforeUnmount, reactive, watch} from 'vue'
import {NButton, useDialog, useMessage} from 'naive-ui'
import {
  Copy, Globe, GripVertical, Pencil, Play, Plus, Power, RefreshCw, Trash2, Zap
} from 'lucide-vue-next'
import ModalFrame from '@/components/common/ModalFrame.vue'
import TunnelEditDialog from './TunnelEditDialog.vue'
import {useTunnelStore} from '@/stores/tunnel'
import {useSessionStore} from '@/stores/session'
import {startPointerDrag, type DropDetail} from '@/utils/pointerDrag'
import {model} from '@/bridge/models'

type TunnelConfig = model.TunnelConfig

const props = defineProps<{show: boolean}>()
const emit = defineEmits<{'update:show': [v: boolean]}>()

const tunnel = useTunnelStore()
const session = useSessionStore()
const message = useMessage()
const dialog = useDialog()

const edit = reactive<{show: boolean; item: TunnelConfig | null}>({show: false, item: null})
const flagBusy = reactive<Record<string, boolean>>({})
let timer: number | undefined

const typeText: Record<string, string> = {
  local: '本地转发', remote: '远程转发', dynamic: '动态 SOCKS'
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
  const running = tunnel.states[t.id]?.running
  dialog.warning({
    title: '删除隧道',
    content: running
      ? `隧道「${t.name}」正在运行，删除将先停止隧道，确定继续?`
      : `确定删除隧道「${t.name}」?`,
    positiveText: '删除',
    negativeText: '取消',
    onPositiveClick: () =>
      tunnel.remove(t.id).then(() => tunnel.refreshStates()).catch((e) => message.error(String(e)))
  })
}

async function duplicate(t: TunnelConfig) {
  try {
    const created = await tunnel.duplicate(t.id)
    message.success(`已复制为「${created.name}」`)
  } catch (e) {
    message.error(String(e))
  }
}

function sessOf(t: TunnelConfig) {
  return session.sessions.find((s) => s.id === t.sshSessionId)
}
function sshServer(t: TunnelConfig): string {
  const s = sessOf(t)
  if (!s) return t.sshSessionId ? '会话已删除' : '未选择会话'
  const host = s.host || '-'
  const port = Number(s.port) || 22
  return `${s.username || '-'}@${host}:${port}`
}
function sshServerTitle(t: TunnelConfig): string {
  const s = sessOf(t)
  if (!s) return t.sshSessionId ? '承载 SSH 会话已不存在' : '未选择承载 SSH 会话'
  return `承载会话：${s.name} · ${sshServer(t)}`
}
function listenText(t: TunnelConfig): string {
  if (t.tunnelType === 'remote') {
    return `${t.remoteHost || '127.0.0.1'}:${t.remotePort}`
  }
  return `${t.localHost || '127.0.0.1'}:${t.localPort}`
}
function listenTitle(t: TunnelConfig): string {
  if (t.tunnelType === 'remote') return 'SSH 服务器上的远程监听地址'
  if (t.tunnelType === 'dynamic') return '本地 SOCKS5 监听地址'
  return '本地监听地址'
}
function targetText(t: TunnelConfig): string {
  if (t.tunnelType === 'dynamic') {
    const rules = t.proxyRules?.length ? `${t.proxyRules.length} 条规则` : '无规则'
    const def = t.proxyDefaultAction === 'direct' ? '直连' : '代理'
    return `SOCKS5 · ${rules} / 默认${def}`
  }
  if (t.tunnelType === 'remote') return `${t.localHost || '127.0.0.1'}:${t.localPort}`
  if (!t.remoteHost && !t.remotePort) return '-'
  return `${t.remoteHost}:${t.remotePort}`
}
function targetTitle(t: TunnelConfig): string {
  if (t.tunnelType === 'dynamic') return '动态 SOCKS5 按分流规则出网'
  if (t.tunnelType === 'remote') return '本地目标服务器（收到的连接转发到此地址）'
  return '远程目标服务器'
}

/** exec 后端短名(用于状态徽标)。 */
function backendShort(b?: string): string {
  return b === 'helper' ? '小工具' : b || ''
}

/** 动态隧道转发模式短标签: 运行中优先展示实际承载模式(auto 降级后可看出 exec)。 */
function forwardModeLabel(t: TunnelConfig): string {
  if (t.tunnelType !== 'dynamic') return ''
  const st = tunnel.states[t.id]
  if (st?.running && st.forwardMode) {
    if (st.forwardMode === 'exec') {
      const b = backendShort(st.forwardBackend)
      return b ? `exec·${b}` : 'exec'
    }
    return '直连'
  }
  const m = t.forwardMode || 'direct'
  if (m === 'exec') return 'exec'
  if (m === 'auto') return '自动'
  return '直连'
}

/** 动态隧道转发模式悬停说明(含 auto 自动降级提示)。 */
function forwardModeTitle(t: TunnelConfig): string {
  if (t.tunnelType !== 'dynamic') return ''
  const st = tunnel.states[t.id]
  const configured = t.forwardMode || 'direct'
  if (st?.running && st.forwardMode) {
    if (configured === 'auto' && st.forwardMode === 'exec') {
      return `转发模式：auto 已自动降级为 exec 兼容模式${st.forwardBackend ? '（' + st.forwardBackend + '）' : ''}`
    }
    const actual = st.forwardMode === 'exec'
      ? `exec 兼容模式${st.forwardBackend ? '（' + st.forwardBackend + '）' : ''}`
      : '直连转发（direct-tcpip）'
    return `当前实际转发模式：${actual}；配置模式：${configured}`
  }
  const map: Record<string, string> = {
    auto: '自动：优先直连转发，服务端禁止时降级 exec 兼容模式',
    direct: '直连转发（direct-tcpip）',
    exec: 'exec 兼容模式（单通道多路复用）'
  }
  return `配置转发模式：${map[configured] || map.direct}`
}

function dotClass(t: TunnelConfig): string {
  const s = tunnel.states[t.id]
  if (s?.running) return s.error ? 'bg-warn shadow-[0_0_6px_var(--tl-warn)]' : 'bg-success shadow-[0_0_6px_var(--tl-success)]'
  if (s?.error) return 'bg-danger'
  return 'bg-text-dim/40'
}
function dotTitle(t: TunnelConfig): string {
  const s = tunnel.states[t.id]
  if (s?.running) {
    if (s.error) return `连接中断，正在自动重连：${s.error}`
    return s.needsRestart ? '运行中（配置已改，需重启生效）' : '运行中'
  }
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

/** 操作列快捷切换自动启动/自动重连。 */
async function toggleFlag(t: TunnelConfig, key: 'autoStart' | 'autoReconnect') {
  const busyKey = `${t.id}:${key}`
  if (flagBusy[busyKey]) return
  flagBusy[busyKey] = true
  try {
    await tunnel.updateFlags(t, {[key]: !t[key]})
    await tunnel.refreshStates()
  } catch (e) {
    message.error(String(e))
  } finally {
    flagBusy[busyKey] = false
  }
}

// ---- 拖动排序 ----
function startDrag(t: TunnelConfig, ev: PointerEvent) {
  startPointerDrag(ev, {type: 'tunnel', id: t.id, label: t.name})
}
async function onDrop(t: TunnelConfig, ev: Event) {
  const detail = (ev as CustomEvent<DropDetail>).detail
  const payload = detail?.payload
  if (!payload || payload.type !== 'tunnel') return
  const srcId = typeof payload.id === 'string' ? payload.id : ''
  if (!srcId || srcId === t.id) return
  const ids = tunnel.list.map((x) => x.id)
  const from = ids.indexOf(srcId)
  if (from < 0) return
  ids.splice(from, 1)
  let to = ids.indexOf(t.id)
  if (to < 0) to = ids.length
  if (detail.position === 'after') to += 1
  ids.splice(Math.max(0, Math.min(to, ids.length)), 0, srcId)
  try {
    await tunnel.reorder(ids)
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
    :width="1080"
    max-height="84vh"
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

    <!-- 隧道列表(表格布局, MobaXterm 风格) -->
    <div class="overflow-x-auto rounded border border-line/60">
      <div class="min-w-[930px]">
        <!-- 表头 -->
        <div class="tunnel-grid border-b border-line bg-raised/60 px-2 py-1.5 text-[11px] font-semibold text-text-sub">
          <span></span>
          <span></span>
          <span>名称</span>
          <span>类型</span>
          <span>转发端口</span>
          <span>SSH 服务器（用户@IP:端口）</span>
          <span>目标服务器 / 规则</span>
          <span>选项</span>
          <span class="text-right">操作</span>
        </div>
        <!-- 行 -->
        <div class="max-h-[430px] overflow-y-auto">
          <div
            v-for="t in tunnel.list"
            :key="t.id"
            class="tunnel-grid tunnel-row items-center border-b border-line/40 px-2 py-1.5 text-xs last:border-b-0"
            data-tl-drop="tunnel"
            data-tl-drop-accept="tunnel"
            data-tl-drop-sort="y"
            @pointerdown="startDrag(t, $event)"
            @tl-drop="onDrop(t, $event)"
          >
            <span class="flex cursor-grab items-center justify-center text-text-dim" title="按住拖动调整顺序">
              <GripVertical :size="13"/>
            </span>
            <span class="h-2 w-2 rounded-full" :class="dotClass(t)" :title="dotTitle(t)"/>
            <span class="flex min-w-0 items-center gap-1" :title="t.name">
              <Globe :size="12" class="shrink-0 text-primary"/>
              <span class="truncate font-semibold text-text-main">{{ t.name || '(未命名)' }}</span>
            </span>
            <span>
              <span class="inline-block rounded px-1.5 py-0.5 text-[10px]" :class="'type-' + t.tunnelType">
                {{ typeText[t.tunnelType] || t.tunnelType }}
              </span>
            </span>
            <span class="truncate text-[11px] text-text-main" :title="listenTitle(t) + '：' + listenText(t)">
              {{ listenText(t) }}
            </span>
            <span
              class="truncate text-[11px]"
              :class="sessOf(t) ? 'text-text-sub' : 'text-danger'"
              :title="sshServerTitle(t)"
            >
              {{ sshServer(t) }}
            </span>
            <span class="truncate text-[11px] text-text-sub" :title="targetTitle(t) + '：' + targetText(t)">
              {{ targetText(t) }}
            </span>
            <span class="flex flex-wrap items-center gap-1">
              <span
                v-if="t.tunnelType === 'dynamic'"
                class="rounded px-1 py-0.5 text-[10px]"
                :class="
                  tunnel.states[t.id]?.running && tunnel.states[t.id]?.forwardMode === 'exec'
                    ? 'bg-warn/15 text-warn'
                    : 'bg-raised text-text-dim'
                "
                :title="forwardModeTitle(t)"
              >
                {{ forwardModeLabel(t) }}
              </span>
              <span
                v-if="tunnel.states[t.id]?.running && tunnel.states[t.id]?.error"
                class="rounded bg-warn/15 px-1 py-0.5 text-[10px] text-warn"
                :title="'连接中断，正在自动重连：' + tunnel.states[t.id]?.error"
              >
                重连中
              </span>
              <span
                v-else-if="tunnel.states[t.id]?.error && !tunnel.states[t.id]?.running"
                class="rounded bg-danger/15 px-1 py-0.5 text-[10px] text-danger"
                :title="tunnel.states[t.id]?.error"
              >
                启动失败
              </span>
              <span
                v-if="tunnel.states[t.id]?.running && tunnel.states[t.id]?.needsRestart"
                class="rounded bg-warn/15 px-1 py-0.5 text-[10px] text-warn"
                title="监听地址/端口/会话/重连参数已改，重启后生效"
              >
                需重启
              </span>
              <span
                v-if="t.autoStart"
                class="rounded bg-primary/10 px-1 py-0.5 text-[10px] text-primary"
                title="自动启动：启动软件时自动连接承载 SSH 会话并启动隧道"
              >
                自启
              </span>
              <span
                v-if="t.autoReconnect"
                class="rounded bg-raised px-1 py-0.5 text-[10px] text-text-dim"
                :title="`断线重连：断开后每 ${t.reconnectInterval || 5} 秒重试`"
              >
                重连
              </span>
              <span
                v-if="!tunnel.states[t.id]?.running && !tunnel.states[t.id]?.error && !t.autoStart && !t.autoReconnect"
                class="text-[10px] text-text-dim"
              >
                —
              </span>
            </span>
            <div class="flex items-center justify-end gap-0.5">
              <button
                class="icon-btn"
                :title="tunnel.states[t.id]?.running ? '停止' : '启动'"
                @click="toggleT(t)"
              >
                <component :is="tunnel.states[t.id]?.running ? Power : Play" :size="12"/>
              </button>
              <button
                class="icon-btn"
                :class="t.autoStart ? 'icon-btn-on' : ''"
                :disabled="flagBusy[`${t.id}:autoStart`]"
                :title="t.autoStart ? '自动启动：已开启（点击关闭）' : '自动启动：已关闭（点击开启）'"
                @click="toggleFlag(t, 'autoStart')"
              >
                <Zap :size="12"/>
              </button>
              <button
                class="icon-btn"
                :class="t.autoReconnect ? 'icon-btn-on' : ''"
                :disabled="flagBusy[`${t.id}:autoReconnect`]"
                :title="t.autoReconnect ? '自动重连：已开启（点击关闭）' : '自动重连：已关闭（点击开启）'"
                @click="toggleFlag(t, 'autoReconnect')"
              >
                <RefreshCw :size="12"/>
              </button>
              <button class="icon-btn" title="复制隧道" @click="duplicate(t)">
                <Copy :size="12"/>
              </button>
              <button class="icon-btn" title="编辑" @click="openEdit(t)"><Pencil :size="12"/></button>
              <button class="icon-btn" title="删除" @click="remove(t)"><Trash2 :size="12"/></button>
            </div>
          </div>
          <div v-if="!tunnel.list.length" class="py-10 text-center text-xs text-text-dim">
            暂无隧道 — 点击「新建隧道」创建；启动时会自动连接承载的 SSH 会话
          </div>
        </div>
      </div>
    </div>

    <div class="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 border-t border-line pt-2 text-[11px] text-text-dim">
      <span>说明：</span>
      <span>自动启动：软件启动后自动连接 SSH 服务器并拉起隧道</span>
      <span>断线重连：SSH 会话断开后自动重连并恢复转发</span>
      <span>动态 SOCKS5 仅支持 TCP CONNECT（不支持 UDP），默认监听 127.0.0.1 无认证</span>
      <span>按住行首拖动手柄可调整顺序</span>
    </div>

    <TunnelEditDialog v-model:show="edit.show" :item="edit.item" @saved="onSaved"/>
  </ModalFrame>
</template>

<style scoped>
.tunnel-grid {
  display: grid;
  grid-template-columns: 14px 10px minmax(108px, 1.1fr) 72px minmax(118px, 1.05fr) minmax(140px, 1.25fr) minmax(128px, 1.1fr) minmax(90px, 0.85fr) 144px;
  column-gap: 6px;
}
.tunnel-row {
  cursor: default;
}
.tunnel-row:hover {
  background: rgb(var(--tl-primary-rgb) / 0.06);
}
.type-local {
  color: var(--tl-primary);
  background: rgb(var(--tl-primary-rgb) / 0.12);
}
.type-remote {
  color: var(--tl-warn);
  background: rgb(var(--tl-warn-rgb) / 0.14);
}
.type-dynamic {
  color: var(--tl-success);
  background: rgb(var(--tl-success-rgb) / 0.14);
}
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
  cursor: pointer;
}
.icon-btn:hover {
  background: rgb(var(--tl-primary-rgb) / 0.15);
  color: var(--tl-primary);
}
.icon-btn:disabled {
  opacity: 0.45;
  cursor: default;
}
.icon-btn-on,
.icon-btn-on:hover {
  background: rgb(var(--tl-primary-rgb) / 0.16);
  color: var(--tl-primary);
}
</style>
