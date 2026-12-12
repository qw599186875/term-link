<script lang="ts" setup>
import {computed, ref} from 'vue'
import {Eye, Pin, Play, RefreshCw, RotateCw, Search, Square, X} from 'lucide-vue-next'
import {NModal, useDialog, useMessage} from 'naive-ui'
import {MonitorServiceAction, MonitorServiceStatus} from '@/bridge'
import {model} from '../../../wailsjs/go/models'

type ServiceInfo = model.ServiceInfo

const props = defineProps<{services: ServiceInfo[]; connId: string; pins?: string[]}>()
const emit = defineEmits<{changed: []; 'toggle-pin': [name: string]}>()

const dialog = useDialog()
const message = useMessage()

const kw = ref('')
/** 自启过滤: all / enabled / disabled / other(static·masked 等) */
const enabledFilter = ref<'all' | 'enabled' | 'disabled' | 'other'>('all')
/** 运行过滤 */
const activeFilter = ref<'all' | 'active' | 'inactive' | 'failed'>('all')
const busyKey = ref('')
const statusOpen = ref(false)
const statusText = ref('')

/** 置顶集合: 服务名随会话持久化。 */
const pinSet = computed(() => new Set(props.pins || []))

const rows = computed(() => {
  const q = kw.value.trim().toLowerCase()
  const list = props.services.filter((s) => {
    if (q && !s.name.toLowerCase().includes(q) && !(s.description || '').toLowerCase().includes(q)) return false
    if (enabledFilter.value === 'enabled' && s.enabled !== 'enabled') return false
    if (enabledFilter.value === 'disabled' && s.enabled !== 'disabled') return false
    if (enabledFilter.value === 'other' && (s.enabled === 'enabled' || s.enabled === 'disabled' || s.enabled === '')) return false
    if (activeFilter.value !== 'all' && s.activeState !== activeFilter.value) return false
    return true
  })
  // 置顶项置前, 组内保持 systemctl 原顺序
  return [...list].sort((a, b) => {
    const pa = pinSet.value.has(a.name)
    const pb = pinSet.value.has(b.name)
    if (pa !== pb) return pa ? -1 : 1
    return 0
  })
})

function togglePin(s: ServiceInfo) {
  emit('toggle-pin', s.name)
}

/** 是否允许切换开机自启(仅 enabled/disabled 可切)。 */
function canToggle(s: ServiceInfo): boolean {
  return s.enabled === 'enabled' || s.enabled === 'disabled'
}

function stateDot(s: ServiceInfo) {
  const active = s.activeState
  if (active === 'active') return 'bg-success'
  if (active === 'failed') return 'bg-danger'
  return active ? 'bg-warn' : 'bg-text-dim'
}

function enabledBadge(s: ServiceInfo) {
  const e = s.enabled
  if (e === 'enabled') return {text: '自启', cls: 'bg-success/15 text-success'}
  if (e === 'disabled') return {text: '不自启', cls: 'bg-text-dim/20 text-text-sub'}
  return {text: e || '—', cls: 'bg-line/50 text-text-dim'}
}

async function exec(action: string, name: string) {
  busyKey.value = action + ':' + name
  try {
    const out = await MonitorServiceAction(props.connId, action, name)
    if (out && out.trim()) message.info(out.trim().slice(0, 500))
    else message.success(`${action === 'enable' ? '已设置开机自启' : action === 'disable' ? '已取消开机自启' : `${action} ${name}`}完成`)
    emit('changed')
  } catch (e) {
    message.error(String(e))
  } finally {
    busyKey.value = ''
  }
}

/** 关键/持久化操作二次确认(停止/自启开关)。 */
function confirm(action: string, name: string) {
  const meta: Record<string, {title: string; text: string; btn: string}> = {
    stop: {title: '停止服务', text: `停止 systemd 服务「${name}」?`, btn: '停止'},
    enable: {title: '开启开机自启', text: `设置「${name}」随系统开机自启(需 root)?`, btn: '开启自启'},
    disable: {title: '取消开机自启', text: `取消「${name}」开机自启(需 root)?`, btn: '取消自启'}
  }
  const m = meta[action]
  if (!m) return
  dialog.warning({
    title: m.title,
    content: m.text,
    positiveText: m.btn,
    negativeText: '取消',
    onPositiveClick: () => exec(action, name)
  })
}

function toggleAutostart(s: ServiceInfo) {
  if (!canToggle(s)) {
    message.info(`「${s.name}」为 ${s.enabled || 'static/只读'} 状态, 不可手动切换自启`)
    return
  }
  confirm(s.enabled === 'enabled' ? 'disable' : 'enable', s.name)
}

async function viewStatus(s: ServiceInfo) {
  statusText.value = ''
  statusOpen.value = true
  try {
    statusText.value = (await MonitorServiceStatus(props.connId, s.name)) || '(无输出)'
  } catch (e) {
    statusText.value = String(e)
  }
}

function activeBtn(s: ServiceInfo) {
  const a = s.activeState
  return {
    start: a !== 'active',
    stop: a === 'active'
  }
}
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <!-- 过滤行 -->
    <div class="mb-1.5 flex flex-wrap items-center gap-1.5">
      <div class="relative">
        <Search :size="11" class="pointer-events-none absolute left-1.5 top-1/2 -translate-y-1/2 text-text-dim"/>
        <input
          v-model="kw"
          class="w-44 rounded border border-line bg-canvas py-0.5 pl-6 pr-2 text-[11px] text-text-main outline-none placeholder:text-text-dim focus:border-primary/50"
          style="height: 22px"
          placeholder="过滤服务名/描述…"
        />
      </div>
      <select v-model="activeFilter" class="h-[22px] rounded border border-line bg-canvas px-1 text-[11px] text-text-sub outline-none">
        <option value="all">全部运行态</option>
        <option value="active">运行中(active)</option>
        <option value="inactive">已停止(inactive)</option>
        <option value="failed">异常(failed)</option>
      </select>
      <select v-model="enabledFilter" class="h-[22px] rounded border border-line bg-canvas px-1 text-[11px] text-text-sub outline-none">
        <option value="all">全部自启</option>
        <option value="enabled">自启</option>
        <option value="disabled">不自启</option>
        <option value="other">静态/其他</option>
      </select>
      <span class="text-[10px] text-text-dim">共 {{ rows.length }} 个服务</span>
      <button
        class="ml-auto flex items-center gap-1 rounded px-1.5 py-0.5 text-[10px] text-text-sub hover:bg-white/5 hover:text-text-main"
        title="刷新服务列表"
        @click="emit('changed')"
      ><RefreshCw :size="11"/> 刷新</button>
    </div>

    <!-- 表头 -->
    <div class="flex items-center gap-1.5 rounded border border-line bg-raised/60 px-2 py-1 text-[10px] text-text-dim">
      <span class="w-4 shrink-0"/>
      <span class="min-w-0 flex-1 truncate">服务名称</span>
      <span class="w-16 shrink-0 text-center">运行状态</span>
      <span class="w-14 shrink-0 text-center">开机自启</span>
      <span class="w-[200px] shrink-0 text-center">操作</span>
    </div>

    <!-- 服务行 -->
    <div class="min-h-0 flex-1 overflow-y-auto">
      <div
        v-for="s in rows"
        :key="s.name"
        class="flex items-center gap-1.5 rounded border-b border-line/30 px-2 py-[3px] text-[11px] hover:bg-white/5"
        :class="pinSet.has(s.name) ? 'bg-primary/5' : ''"
      >
        <button
          class="flex w-4 shrink-0 items-center justify-center rounded text-text-dim hover:text-primary"
          :class="pinSet.has(s.name) ? 'text-primary' : ''"
          :title="pinSet.has(s.name) ? '取消置顶' : '置顶该服务'"
          @click.stop="togglePin(s)"
        ><Pin :size="10" :fill="pinSet.has(s.name) ? 'currentColor' : 'none'"/></button>
        <span class="min-w-0 flex-1 truncate text-text-main" :title="s.description || s.name">{{ s.name }}</span>
        <span class="flex w-16 shrink-0 items-center justify-center gap-1">
          <span class="h-1.5 w-1.5 shrink-0 rounded-full" :class="stateDot(s)"/>
          <span class="truncate" :class="s.activeState === 'active' ? 'text-success' : s.activeState === 'failed' ? 'text-danger' : 'text-text-sub'">
            {{ s.activeState || '-' }}<span v-if="s.subState && s.activeState !== 'active'">/{{ s.subState }}</span>
          </span>
        </span>
        <span class="flex w-14 shrink-0 justify-center">
          <span class="rounded px-1 text-[9px]" :class="enabledBadge(s).cls">{{ enabledBadge(s).text }}</span>
        </span>
        <span class="flex w-[200px] shrink-0 items-center justify-center gap-1">
          <template v-if="activeBtn(s).start">
            <button class="flex h-5 shrink-0 items-center gap-0.5 rounded px-1.5 text-[10px] text-primary hover:bg-primary/10 disabled:opacity-40" title="启动服务" :disabled="!!busyKey" @click="exec('start', s.name)">
              <Play :size="10"/> 启动
            </button>
          </template>
          <template v-else>
            <button class="flex h-5 shrink-0 items-center gap-0.5 rounded px-1.5 text-[10px] text-warn hover:bg-warn/10 disabled:opacity-40" title="停止服务(确认)" :disabled="!!busyKey" @click="confirm('stop', s.name)">
              <Square :size="9"/> 停止
            </button>
          </template>
          <button class="flex h-5 shrink-0 items-center gap-0.5 rounded px-1.5 text-[10px] text-text-sub hover:bg-white/5 hover:text-text-main disabled:opacity-40" title="重启服务" :disabled="!!busyKey" @click="exec('restart', s.name)">
            <RotateCw :size="10"/> 重启
          </button>
          <button
            class="flex h-5 shrink-0 items-center gap-0.5 rounded px-1.5 text-[10px] disabled:opacity-40"
            :class="canToggle(s) ? 'text-text-sub hover:bg-white/5 hover:text-text-main' : 'text-text-dim cursor-not-allowed'"
            :title="canToggle(s) ? (s.enabled === 'enabled' ? '取消开机自启' : '开启开机自启') : 'static/masked 不可切换'"
            :disabled="!!busyKey || !canToggle(s)"
            @click="toggleAutostart(s)"
          >{{ s.enabled === 'enabled' ? '取消自启' : '设为自启' }}</button>
          <button class="flex h-5 shrink-0 items-center gap-0.5 rounded px-1.5 text-[10px] text-text-sub hover:bg-white/5 hover:text-text-main disabled:opacity-40" title="查看 systemctl status" :disabled="!!busyKey" @click="viewStatus(s)">
            <Eye :size="10"/> 状态
          </button>
        </span>
      </div>
      <div v-if="!rows.length" class="py-6 text-center text-xs text-text-dim">
        {{ props.services.length ? '未找到匹配服务' : '无服务数据(非 systemd 或权限不足)' }}
      </div>
    </div>

    <!-- systemctl status 文本弹层 -->
    <NModal v-model:show="statusOpen" preset="card" title="systemctl status" style="width: 640px" :bordered="false">
      <pre class="max-h-[360px] overflow-auto whitespace-pre-wrap rounded border border-line bg-canvas p-3 font-mono text-[11px] leading-5 text-text-2">{{ statusText }}</pre>
      <template #footer>
        <div class="flex justify-end">
          <NButton size="small" @click="statusOpen = false"><template #icon><X :size="12"/></template>关闭</NButton>
        </div>
      </template>
    </NModal>
  </div>
</template>
