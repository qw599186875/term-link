<script lang="ts" setup>
/**
 * 监控-服务页(REQ-13 增强):
 * - 顶部统一摘要条(服务总数/运行中/自启/异常/置顶) + 过滤行(搜索/运行态/自启态);
 * - 行操作: 启动/停止/重启、开机自启开关、状态查看、配置查看与编辑;
 * - 配置弹窗(可拖动): 查看 systemctl cat 主文件与 drop-in 片段;
 *   具备 root 或 sudo 监控提权时可编辑保存(备份 .bak、systemd-analyze verify 失败回滚、daemon-reload、可选重启),
 *   支持新建 drop-in override.conf、恢复上一份备份; 所有写操作二次确认。
 */
import {computed, ref} from 'vue'
import {Eye, FileText, Pin, Play, RefreshCw, RotateCw, Save, Search, Square, Undo2, X} from 'lucide-vue-next'
import {NButton, useDialog, useMessage} from 'naive-ui'
import {ClipboardSetText, MonitorServiceAction, MonitorServiceConfig, MonitorServiceRestoreConfig, MonitorServiceSaveConfig, MonitorServiceStatus} from '@/bridge'
import {model} from '@/bridge/models'
import ModalFrame from '@/components/common/ModalFrame.vue'
import MonitorSummaryBar, {type SummaryItem} from './MonitorSummaryBar.vue'

type ServiceInfo = model.ServiceInfo

const props = defineProps<{
  services: ServiceInfo[]
  connId: string
  pins?: string[]
  loading?: boolean
  error?: string
  lastAt?: number
}>()
const emit = defineEmits<{changed: []; refresh: []; 'toggle-pin': [name: string]}>()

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
const statusUnit = ref('')
const statusLoading = ref(false)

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

/* ---- 摘要统计 ---- */
const activeCount = computed(() => props.services.filter((s) => s.activeState === 'active').length)
const failedCount = computed(() => props.services.filter((s) => s.activeState === 'failed').length)
const enabledCount = computed(() => props.services.filter((s) => s.enabled === 'enabled').length)
const summaryItems = computed<SummaryItem[]>(() => [
  {label: '运行中', value: activeCount.value, cls: activeCount.value ? 'text-success' : 'text-text-dim'},
  {label: '异常', value: failedCount.value, cls: failedCount.value ? 'text-danger' : 'text-text-dim'},
  {label: '自启', value: enabledCount.value},
  {label: '置顶', value: (props.pins || []).length, cls: (props.pins || []).length ? 'text-primary' : 'text-text-dim'}
])

function togglePin(s: ServiceInfo) {
  emit('toggle-pin', s.name)
}

/** 是否允许切换开机自启(仅 enabled/disabled 可切; 关键系统服务受保护不可切换)。 */
function canToggle(s: ServiceInfo): boolean {
  if (s.protected) return false
  return s.enabled === 'enabled' || s.enabled === 'disabled'
}

/** 关键系统服务被保护的危险动作(与后端一致): 停止/重启/重载/禁用。 */
const PROTECTED_BLOCKED_ACTIONS = ['stop', 'restart', 'reload', 'disable']
function protectionBlock(s: ServiceInfo | undefined, action: string): string {
  if (!s || !s.protected) return ''
  if (!PROTECTED_BLOCKED_ACTIONS.includes(action)) return ''
  return `关键系统服务「${s.name}」受保护(${s.protectReason || '关键系统服务'}), 禁止 ${action} 操作`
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
  const svc = props.services.find((x) => x.name === name)
  const blocked = protectionBlock(svc, action)
  if (blocked) {
    message.warning(blocked)
    return
  }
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
  const blocked = protectionBlock(props.services.find((x) => x.name === name), action)
  if (blocked) {
    message.warning(blocked)
    return
  }
  const meta: Record<string, {title: string; text: string; btn: string}> = {
    stop: {title: '停止服务', text: `停止 systemd 服务「${name}」?`, btn: '停止'},
    restart: {title: '重启服务', text: `重启 systemd 服务「${name}」?`, btn: '重启'},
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
  if (s.protected) {
    message.warning(`关键系统服务「${s.name}」受保护(${s.protectReason || '关键系统服务'}), 禁止切换开机自启`)
    return
  }
  if (!canToggle(s)) {
    message.info(`「${s.name}」为 ${s.enabled || 'static/只读'} 状态, 不可手动切换自启`)
    return
  }
  confirm(s.enabled === 'enabled' ? 'disable' : 'enable', s.name)
}

async function viewStatus(s: ServiceInfo) {
  statusUnit.value = s.name
  statusText.value = ''
  statusOpen.value = true
  statusLoading.value = true
  try {
    statusText.value = (await MonitorServiceStatus(props.connId, s.name)) || '(无输出)'
  } catch (e) {
    statusText.value = String(e)
  } finally {
    statusLoading.value = false
  }
}

function activeBtn(s: ServiceInfo) {
  const a = s.activeState
  return {
    start: a !== 'active',
    stop: a === 'active'
  }
}

/* ======================== 服务配置查看/编辑(REQ-13) ======================== */
const cfgOpen = ref(false)
const cfgUnit = ref('')
/** 关键系统服务只读保护(禁止编辑/新建 drop-in/恢复备份) */
const cfgProtected = ref(false)
const cfgProtectReason = ref('')
const cfg = ref<model.ServiceConfig | null>(null)
const cfgLoading = ref(false)
const cfgError = ref('')
/** 当前选中的文件索引 */
const cfgIndex = ref(0)
const editing = ref(false)
const creatingDropIn = ref(false)
const editContent = ref('')
/** main=主 unit 文件 / dropin=override.conf */
const editMode = ref<'main' | 'dropin'>('main')
const editPath = ref('')
const restartAfter = ref(false)
const saving = ref(false)

/** 当前展示/编辑的文件(新建 drop-in 时为伪文件) */
const selectedFile = computed<model.ServiceConfigFile | null>(() => {
  if (creatingDropIn.value) {
    return new model.ServiceConfigFile({
      path: `/etc/systemd/system/${cfgUnit.value}.service.d/override.conf`,
      content: '',
      dropIn: true
    })
  }
  const files = cfg.value?.files || []
  return files[cfgIndex.value] || files[0] || null
})
const writable = computed(() => Boolean(cfg.value?.writable))
/** 可编辑 = 具备写权限且非受保护的关键系统服务 */
const cfgEditable = computed(() => writable.value && !cfgProtected.value)
const cfgProtectTip = computed(() => `受保护: ${cfgProtectReason.value || '关键系统服务'}`)

function openConfig(s: ServiceInfo) {
  cfgUnit.value = s.name
  cfgProtected.value = Boolean(s.protected)
  cfgProtectReason.value = s.protectReason || ''
  cfgOpen.value = true
  cfg.value = null
  cfgError.value = ''
  cfgIndex.value = 0
  editing.value = false
  creatingDropIn.value = false
  restartAfter.value = false
  editContent.value = ''
  void loadConfig()
}

async function loadConfig() {
  if (!cfgUnit.value) return
  cfgLoading.value = true
  cfgError.value = ''
  try {
    const c = await MonitorServiceConfig(props.connId, cfgUnit.value)
    cfg.value = c
    if (c?.files?.length && cfgIndex.value >= c.files.length) cfgIndex.value = 0
  } catch (e) {
    cfgError.value = String(e)
    cfg.value = null
  } finally {
    cfgLoading.value = false
  }
}

function pickFile(idx: number) {
  if (editing.value) {
    dialog.warning({
      title: '放弃未保存的修改',
      content: '当前有未保存的配置修改, 确认切换文件并放弃修改?',
      positiveText: '放弃修改',
      negativeText: '继续编辑',
      onPositiveClick: () => {
        editing.value = false
        creatingDropIn.value = false
        cfgIndex.value = idx
      }
    })
    return
  }
  creatingDropIn.value = false
  cfgIndex.value = idx
}

function startEdit() {
  if (cfgProtected.value) {
    message.warning(`关键系统服务「${cfgUnit.value}」${cfgProtectTip.value}, 禁止编辑配置`)
    return
  }
  if (!writable.value) {
    message.warning(cfg.value?.message || '权限不足, 无法编辑配置(需 root 或开启 sudo 监控提权)')
    return
  }
  const f = selectedFile.value
  if (!f) return
  creatingDropIn.value = false
  editMode.value = f.dropIn ? 'dropin' : 'main'
  editPath.value = f.path
  editContent.value = f.content
  restartAfter.value = false
  editing.value = true
}

function startDropIn() {
  if (cfgProtected.value) {
    message.warning(`关键系统服务「${cfgUnit.value}」${cfgProtectTip.value}, 禁止新建 drop-in`)
    return
  }
  if (!writable.value) {
    message.warning(cfg.value?.message || '权限不足, 无法新建 drop-in(需 root 或开启 sudo 监控提权)')
    return
  }
  if (editing.value) {
    message.info('请先保存或取消当前编辑')
    return
  }
  creatingDropIn.value = true
  cfgIndex.value = 0
  editMode.value = 'dropin'
  editPath.value = `/etc/systemd/system/${cfgUnit.value}.service.d/override.conf`
  editContent.value = '[Service]\n# 覆盖配置示例: TimeoutStartSec=30\n'
  restartAfter.value = false
  editing.value = true
}

function cancelEdit() {
  editing.value = false
  creatingDropIn.value = false
  editContent.value = ''
  editPath.value = ''
}

function saveConfig() {
  if (!writable.value) return
  if (!editContent.value.trim()) {
    message.warning('配置内容不能为空')
    return
  }
  if (editContent.value.length > 256 * 1024) {
    message.warning('配置内容过大(超过 256KB 限制)')
    return
  }
  dialog.warning({
    title: '保存服务配置',
    content: `确认写入 ${cfgUnit.value} 的配置文件?\n路径: ${editPath.value}\n模式: ${editMode.value === 'dropin' ? 'drop-in 覆盖片段' : '主 unit 文件'}${restartAfter.value ? '\n保存后将重启服务' : ''}\n保存前会自动备份原文件, systemd-analyze verify 校验失败将自动回滚。`,
    positiveText: '保存',
    negativeText: '取消',
    onPositiveClick: () => doSave()
  })
}

async function doSave() {
  saving.value = true
  try {
    const out = await MonitorServiceSaveConfig(props.connId, cfgUnit.value, editMode.value, editContent.value, restartAfter.value)
    message.success(out ? out.slice(0, 400) : '配置已保存')
    editing.value = false
    creatingDropIn.value = false
    await loadConfig()
    emit('changed')
  } catch (e) {
    message.error(String(e).slice(0, 600))
  } finally {
    saving.value = false
  }
}

function restoreBackup() {
  if (cfgProtected.value) {
    message.warning(`关键系统服务「${cfgUnit.value}」${cfgProtectTip.value}, 禁止恢复备份配置`)
    return
  }
  if (!writable.value) {
    message.warning(cfg.value?.message || '权限不足, 无法恢复备份')
    return
  }
  const f = selectedFile.value
  if (!f) return
  dialog.warning({
    title: '恢复配置文件备份',
    content: `确认将「${f.path}」恢复到最近一份备份(.bak.时间戳)并执行 daemon-reload?\n当前内容将被备份替换。`,
    positiveText: '恢复备份',
    negativeText: '取消',
    onPositiveClick: () => doRestore(f.path)
  })
}

async function doRestore(path: string) {
  saving.value = true
  try {
    const out = await MonitorServiceRestoreConfig(props.connId, cfgUnit.value, path)
    message.success(out ? out.slice(0, 400) : '已恢复备份')
    editing.value = false
    creatingDropIn.value = false
    await loadConfig()
    emit('changed')
  } catch (e) {
    message.error(String(e).slice(0, 600))
  } finally {
    saving.value = false
  }
}

async function copyConfig() {
  const text = selectedFile.value?.content || ''
  try {
    await ClipboardSetText(text)
    message.success('配置内容已复制')
  } catch (e) {
    message.error(String(e))
  }
}
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <!-- 摘要条 -->
    <MonitorSummaryBar
      :total="services.length"
      :filtered="rows.length"
      :items="summaryItems"
      :loading="loading"
      :error="error"
      :last-at="lastAt"
      @refresh="emit('refresh')"
    />

    <!-- 过滤行 -->
    <div class="mb-1.5 flex flex-wrap items-center gap-1.5">
      <div class="relative">
        <Search :size="11" class="pointer-events-none absolute left-1.5 top-1/2 -translate-y-1/2 text-text-dim"/>
        <input
          v-model="kw"
          class="w-44 rounded border border-line bg-canvas py-0.5 pl-6 pr-2 text-[11px] text-text-main outline-none placeholder:text-text-dim focus:border-primary/50"
          style="height: 22px"
          placeholder="过滤服务名/描述…"
        >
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
        :disabled="loading"
        @click="emit('refresh')"
      ><RefreshCw :size="11" :class="loading ? 'animate-spin' : ''"/> 刷新</button>
    </div>

    <!-- 表头 -->
    <div class="flex items-center gap-1.5 rounded border border-line bg-raised/60 px-2 py-1 text-[10px] text-text-dim">
      <span class="w-4 shrink-0"/>
      <span class="min-w-0 flex-1 truncate">服务名称</span>
      <span class="w-16 shrink-0 text-center">运行状态</span>
      <span class="w-14 shrink-0 text-center">开机自启</span>
      <span class="w-[252px] shrink-0 text-center">操作</span>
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
        <span class="min-w-0 flex-1 truncate text-text-main" :title="s.protected ? `${s.protectReason || '关键系统服务(受保护)'}\n${s.description || s.name}` : (s.description || s.name)">
          <span v-if="s.protected" class="mr-1 rounded bg-warn/15 px-1 text-[9px] text-warn" :title="s.protectReason">受保护</span>{{ s.name }}
        </span>
        <span class="flex w-16 shrink-0 items-center justify-center gap-1">
          <span class="h-1.5 w-1.5 shrink-0 rounded-full" :class="stateDot(s)"/>
          <span class="truncate" :class="s.activeState === 'active' ? 'text-success' : s.activeState === 'failed' ? 'text-danger' : 'text-text-sub'">
            {{ s.activeState || '-' }}<span v-if="s.subState && s.activeState !== 'active'">/{{ s.subState }}</span>
          </span>
        </span>
        <span class="flex w-14 shrink-0 justify-center">
          <span class="rounded px-1 text-[9px]" :class="enabledBadge(s).cls">{{ enabledBadge(s).text }}</span>
        </span>
        <span class="flex w-[252px] shrink-0 items-center justify-center gap-1">
          <template v-if="activeBtn(s).start">
            <button class="flex h-5 shrink-0 items-center gap-0.5 rounded px-1.5 text-[10px] text-primary hover:bg-primary/10 disabled:opacity-40" title="启动服务" :disabled="!!busyKey" @click="exec('start', s.name)">
              <Play :size="10"/> 启动
            </button>
          </template>
          <template v-else>
            <button
              class="flex h-5 shrink-0 items-center gap-0.5 rounded px-1.5 text-[10px] text-warn hover:bg-warn/10 disabled:cursor-not-allowed disabled:opacity-40"
              :title="s.protected ? `受保护: ${s.protectReason || '关键系统服务'}` : '停止服务(确认)'"
              :disabled="!!busyKey || s.protected"
              @click="confirm('stop', s.name)"
            >
              <Square :size="9"/> 停止
            </button>
          </template>
          <button
            class="flex h-5 shrink-0 items-center gap-0.5 rounded px-1.5 text-[10px] text-text-sub hover:bg-white/5 hover:text-text-main disabled:cursor-not-allowed disabled:opacity-40"
            :title="s.protected ? `受保护: ${s.protectReason || '关键系统服务'}` : '重启服务(确认)'"
            :disabled="!!busyKey || s.protected"
            @click="confirm('restart', s.name)"
          >
            <RotateCw :size="10"/> 重启
          </button>
          <button
            class="flex h-5 shrink-0 items-center gap-0.5 rounded px-1.5 text-[10px] disabled:opacity-40"
            :class="canToggle(s) ? 'text-text-sub hover:bg-white/5 hover:text-text-main' : 'text-text-dim cursor-not-allowed'"
            :title="s.protected ? `受保护: ${s.protectReason || '关键系统服务'}` : (canToggle(s) ? (s.enabled === 'enabled' ? '取消开机自启' : '开启开机自启') : 'static/masked 不可切换')"
            :disabled="!!busyKey || !canToggle(s)"
            @click="toggleAutostart(s)"
          >{{ s.enabled === 'enabled' ? '取消自启' : '设为自启' }}</button>
          <button class="flex h-5 shrink-0 items-center gap-0.5 rounded px-1.5 text-[10px] text-text-sub hover:bg-white/5 hover:text-text-main disabled:opacity-40" title="查看 systemctl status" :disabled="!!busyKey" @click="viewStatus(s)">
            <Eye :size="10"/> 状态
          </button>
          <button class="flex h-5 shrink-0 items-center gap-0.5 rounded px-1.5 text-[10px] text-text-sub hover:bg-white/5 hover:text-text-main disabled:opacity-40" title="查看/编辑服务配置(unit 文件与 drop-in)" @click="openConfig(s)">
            <FileText :size="10"/> 配置
          </button>
        </span>
      </div>
      <div v-if="!rows.length" class="py-6 text-center text-xs text-text-dim">
        {{ props.services.length ? '未找到匹配服务' : '无服务数据(非 systemd 或权限不足)' }}
      </div>
    </div>

    <!-- systemctl status 弹层(可拖动) -->
    <ModalFrame v-model:show="statusOpen" :title="`systemctl status — ${statusUnit}`" :width="760" max-height="78vh">
      <pre class="max-h-[56vh] select-text overflow-auto whitespace-pre-wrap break-all rounded border border-line bg-canvas p-2 font-mono text-[11px] leading-4 text-text-2">{{ statusLoading ? '读取中…' : (statusText || '(无输出)') }}</pre>
      <template #footer>
        <button class="flex items-center gap-1 rounded border border-line px-2 py-1 text-[11px] text-text-sub hover:text-text-main" @click="statusOpen = false">
          <X :size="11"/> 关闭
        </button>
      </template>
    </ModalFrame>

    <!-- 服务配置弹窗(可拖动) -->
    <ModalFrame v-model:show="cfgOpen" :title="`服务配置 — ${cfgUnit}.service`" :width="900" max-height="88vh">
      <div class="flex min-h-[420px] flex-col gap-2 text-[11px]">
        <!-- 状态行 -->
        <div class="flex flex-wrap items-center gap-2">
          <span class="text-[10px] text-text-dim">systemctl cat 查看主 unit 文件与 drop-in 覆盖片段</span>
          <span v-if="cfgProtected" class="rounded bg-warn/15 px-1.5 py-0.5 text-[10px] text-warn" :title="cfgProtectTip">受保护 · 仅只读查看</span>
          <span v-if="!cfgProtected && cfg && !cfgLoading" class="rounded px-1.5 py-0.5 text-[10px]" :class="writable ? 'bg-success/15 text-success' : 'bg-warn/15 text-warn'">
            {{ writable ? '可编辑(root/sudo 提权)' : '只读' }}
          </span>
          <button
            class="ml-auto flex items-center gap-1 rounded px-1.5 py-0.5 text-[10px] text-text-sub hover:bg-white/5 hover:text-text-main disabled:opacity-40"
            :disabled="cfgLoading || saving"
            title="重新读取配置"
            @click="loadConfig"
          ><RefreshCw :size="10" :class="cfgLoading ? 'animate-spin' : ''"/> 重新读取</button>
        </div>

        <!-- 权限/错误提示 -->
        <div v-if="cfgProtected" class="rounded border border-warn/40 bg-warn/10 px-2 py-1.5 text-[10px] text-warn">
          关键系统服务受保护({{ cfgProtectReason || '关键系统服务' }}), 仅支持查看配置, 禁止编辑/新建 drop-in/恢复备份。
        </div>
        <div v-if="cfg && !writable && cfg.message" class="rounded border border-warn/40 bg-warn/10 px-2 py-1.5 text-[10px] text-warn">{{ cfg.message }}</div>
        <div v-if="cfgError" class="rounded border border-danger/40 bg-danger/10 px-2 py-1.5 text-[10px] text-danger">{{ cfgError }}</div>
        <div v-if="cfgLoading && !cfg" class="py-8 text-center text-xs text-text-dim">正在读取服务配置…</div>

        <template v-else-if="cfg">
          <!-- 文件列表 -->
          <div v-if="cfg.files.length || (cfgEditable && !editing)" class="flex flex-wrap items-center gap-1">
            <button
              v-for="(f, i) in cfg.files"
              :key="f.path"
              class="flex max-w-[280px] items-center gap-1 rounded border px-1.5 py-0.5 text-[10px] transition"
              :class="!creatingDropIn && cfgIndex === i
                ? 'border-primary/60 bg-primary/15 text-primary'
                : 'border-line bg-raised/40 text-text-sub hover:border-primary/40 hover:text-text-main'"
              :title="f.path"
              @click="pickFile(i)"
            >
              <span class="rounded px-1 text-[9px]" :class="f.dropIn ? 'bg-accent/15 text-accent' : 'bg-primary/10 text-primary'">{{ f.dropIn ? 'drop-in' : '主文件' }}</span>
              <span class="truncate font-mono">{{ f.path }}</span>
            </button>
            <button
              v-if="cfgEditable && !editing"
              class="flex items-center gap-0.5 rounded border border-dashed border-primary/50 px-1.5 py-0.5 text-[10px] text-primary hover:bg-primary/10"
              title="新建 drop-in 覆盖片段 /etc/systemd/system/<unit>.service.d/override.conf"
              @click="startDropIn"
            >+ 新建 drop-in
            </button>
          </div>
          <div v-if="!cfg.files.length" class="rounded border border-line/60 bg-canvas/40 px-2 py-3 text-center text-[11px] text-text-dim">
            {{ cfg.message || '未读取到服务配置文件(可能为运行时/模板实例生成)' }}
          </div>

          <!-- 文件内容/编辑区 -->
          <template v-if="selectedFile">
            <div class="flex flex-wrap items-center gap-2">
              <span class="min-w-0 flex-1 truncate font-mono text-[10px] text-text-sub" :title="editPath || selectedFile.path">
                {{ editing ? editPath : selectedFile.path }}
              </span>
              <span v-if="editing" class="rounded bg-warn/15 px-1 text-[10px] text-warn">
                编辑中 · {{ editMode === 'dropin' ? 'drop-in 覆盖片段' : '主 unit 文件' }}
              </span>
            </div>

            <textarea
              v-if="editing"
              v-model="editContent"
              class="min-h-[280px] flex-1 resize-y rounded border border-line bg-canvas p-2 font-mono text-[11px] leading-4 text-text-main outline-none focus:border-primary/50"
              spellcheck="false"
              wrap="off"
            />
            <pre
              v-else
              class="max-h-[44vh] min-h-[220px] flex-1 select-text overflow-auto whitespace-pre-wrap break-all rounded border border-line bg-canvas p-2 font-mono text-[11px] leading-4 text-text-2"
            >{{ selectedFile.content || '(空文件)' }}</pre>

            <!-- 编辑选项与操作按钮 -->
            <div class="flex flex-wrap items-center gap-1.5">
              <template v-if="editing">
                <label class="flex cursor-pointer items-center gap-1 text-[10px] text-text-sub" title="保存成功后执行 systemctl restart">
                  <input v-model="restartAfter" type="checkbox" class="accent-[var(--tl-primary)]"/> 保存后重启服务
                </label>
                <span class="text-[10px] text-text-dim">保存前备份原文件(保留最近 3 份), verify 失败自动回滚</span>
                <span class="ml-auto flex items-center gap-1">
                  <NButton size="tiny" :disabled="saving" @click="cancelEdit"><template #icon><X :size="11"/></template>取消编辑</NButton>
                  <NButton size="tiny" type="primary" :loading="saving" :disabled="!cfgEditable" @click="saveConfig"><template #icon><Save :size="11"/></template>保存配置</NButton>
                </span>
              </template>
              <template v-else>
                <button
                  class="flex items-center gap-1 rounded border border-line px-2 py-1 text-[11px] text-text-sub hover:border-primary/40 hover:text-primary disabled:cursor-not-allowed disabled:opacity-40"
                  :disabled="!cfgEditable || !cfg.files.length || saving"
                  :title="cfgProtected ? cfgProtectTip : (writable ? '编辑当前配置文件(确认后保存)' : (cfg.message || '权限不足, 无法编辑'))"
                  @click="startEdit"
                ><FileText :size="11"/> 编辑</button>
                <button
                  class="flex items-center gap-1 rounded border border-line px-2 py-1 text-[11px] text-text-sub hover:border-warn/50 hover:text-warn disabled:cursor-not-allowed disabled:opacity-40"
                  :disabled="!cfgEditable || !cfg.files.length || saving"
                  :title="cfgProtected ? cfgProtectTip : (writable ? '恢复当前文件最近一份 .bak 备份(确认)' : (cfg.message || '权限不足, 无法恢复'))"
                  @click="restoreBackup"
                ><Undo2 :size="11"/> 恢复上一备份</button>
                <button
                  class="flex items-center gap-1 rounded border border-line px-2 py-1 text-[11px] text-text-sub hover:text-text-main"
                  @click="copyConfig"
                >复制内容</button>
                <span v-if="cfgProtected" class="text-[10px] text-warn">受保护模式: 关键系统服务只读, 禁止修改配置</span>
                <span v-else-if="!writable" class="text-[10px] text-text-dim">只读模式: 需 root 或在会话中启用 sudo 提权并勾选「监控」</span>
              </template>
            </div>
          </template>
        </template>
      </div>
      <template #footer>
        <NButton size="small" @click="cfgOpen = false">关闭</NButton>
      </template>
    </ModalFrame>
  </div>
</template>
