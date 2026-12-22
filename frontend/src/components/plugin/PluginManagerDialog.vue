<script lang="ts" setup>
/**
 * 插件管理弹窗(可拖动/可缩放):
 * 左侧已安装插件列表, 右侧详情(权限授权、启用/禁用、重启、日志、卸载)与导入插件包预览。
 * 所有破坏性/敏感操作(授权、禁用、卸载、导入确认)均先二次确认。
 */
import {computed, ref, watch} from 'vue'
import {NButton, NSelect, useDialog, useMessage} from 'naive-ui'
import {
  Check, Puzzle, RefreshCw, ScrollText, ShieldAlert, Trash2, Upload, X
} from 'lucide-vue-next'
import ModalFrame from '@/components/common/ModalFrame.vue'
import ConfirmDialog from '@/components/data/common/ConfirmDialog.vue'
import {
  ClipboardSetText, PluginApproveEnable, PluginCancelImport, PluginConfirmImport, PluginLogs,
  PluginPermissionCatalog, PluginPickZip, PluginPrepareImport, PluginRestart, PluginSetEnabled,
  PluginSetOpenLocation, PluginUninstall
} from '@/bridge'
import {model} from '@/bridge/models'
import {usePluginStore} from '@/stores/plugin'
import {
  pluginPermName, pluginStatusDotClass, pluginStatusText, pluginStatusTextClass
} from '@/utils/pluginSchema'

const props = defineProps<{show: boolean}>()
const emit = defineEmits<{'update:show': [v: boolean]}>()

const message = useMessage()
const dialog = useDialog()
const plugin = usePluginStore()

/** 正在执行的异步操作标识(用于按钮 loading 与防重复点击)。 */
const opBusy = ref('')
/** 正在保存打开位置设置的面板键(插件id:面板id)。 */
const locBusy = ref('')
/** 权限目录(名称/说明)。 */
const catalog = ref<model.PluginPermissionInfo[]>([])

const selected = computed<model.PluginInfo | null>(() => plugin.byId(plugin.selectedID) || null)

watch(
  () => plugin.plugins,
  (list) => {
    if (!list.length) {
      plugin.selectedID = ''
      return
    }
    if (!list.some((p) => p.id === plugin.selectedID)) plugin.selectedID = list[0].id
  },
  {immediate: true}
)

watch(
  () => props.show,
  (open) => {
    if (!open) return
    void plugin.refresh()
    void loadCatalog()
  }
)

async function loadCatalog() {
  try {
    catalog.value = (await PluginPermissionCatalog()) || []
  } catch {
    catalog.value = []
  }
}

function extractErr(e: any): string {
  if (!e) return '操作失败'
  if (typeof e === 'string') return e
  if (typeof e.message === 'string' && e.message) return e.message
  return String(e)
}

/** 选中插件的权限明细(优先用后端返回的中文说明)。 */
const selectedPerms = computed(() => {
  const p = selected.value
  if (!p) return [] as {id: string; name: string; description: string; granted: boolean}[]
  const details = p.permissionDetails && p.permissionDetails.length
    ? p.permissionDetails
    : (p.permissions || []).map((id) => ({id, name: pluginPermName(id, catalog.value), description: '', granted: false}))
  const granted = new Set(p.grantedPermissions || [])
  return details.map((d) => ({
    id: d.id,
    name: d.name || pluginPermName(d.id, catalog.value),
    description: d.description || '',
    granted: granted.has(d.id)
  }))
})

function backendText(p: model.PluginInfo): string {
  const b = p.backend
  if (!b) return '-'
  if (b.type === 'native') return `原生内置 · ${b.entry}`
  if (b.type === 'script') {
    const rt = b.runtime === 'js' ? 'JS 内嵌' : (b.runtime || 'python')
    return `脚本（${rt}）· ${b.entry}`
  }
  if (b.type === 'exec') return `可执行文件 · ${b.entry}`
  return `${b.type} · ${b.entry}`
}

/** AI 工具风险等级中文名。 */
function toolRiskText(risk: string): string {
  if (risk === 'read') return '只读'
  if (risk === 'write') return '写操作'
  if (risk === 'destructive') return '危险操作'
  return risk || '未标注'
}

/** AI 工具风险标签样式(全局主题 token, 跟随皮肤)。 */
function toolRiskClass(risk: string): string {
  if (risk === 'read') return 'border-primary/40 bg-primary/10 text-primary'
  if (risk === 'write') return 'border-warn/40 bg-warn/10 text-warn'
  if (risk === 'destructive') return 'border-danger/40 bg-danger/10 text-danger'
  return 'border-line bg-canvas text-text-dim'
}

function permissionSummary(p: model.PluginInfo): string {
  const perms = (p.permissionDetails && p.permissionDetails.length
    ? p.permissionDetails.map((d) => ({id: d.id, name: d.name, description: d.description}))
    : (p.permissions || []).map((id) => ({id, name: pluginPermName(id, catalog.value), description: ''})))
  if (!perms.length) return '该插件未申请任何宿主能力。'
  return perms.map((d) => `· ${d.name}（${d.id}）${d.description ? '：' + d.description : ''}`).join('\n')
}

/** 授权并启用(先展示申请权限, 用户确认后调用)。 */
function approve(p: model.PluginInfo) {
  if (opBusy.value) return
  const selectable = (p.permissions || []).join('、') || '无'
  const agentTools = p.agentTools || []
  const toolNote = agentTools.length
    ? `\n\n该插件还向 AI 助手注册了 ${agentTools.length} 个工具：${agentTools.map((t) => t.title || t.name).join('、')}。启用后 AI 可在你授权的能力范围内调用这些工具，写操作/危险操作按 SSH 助手的模式规则执行（危险操作需二次确认）。`
    : ''
  const caps = p.capabilities || []
  const capNote = caps.length
    ? `\n\n该插件还提供 ${caps.length} 个 AI 能力包：${caps.map((c) => c.name || c.id).join('、')}。启用后 AI 可先查看能力声明，对支持预览的能力先执行只读预览再正式执行；写操作/危险操作按 SSH 助手的模式规则执行（危险操作需二次确认）。`
    : ''
  dialog.warning({
    title: '授权并启用插件',
    content: `插件「${p.name}」申请以下能力：\n${permissionSummary(p)}${toolNote}${capNote}\n\n授权后插件可调用这些能力，仅在信任插件来源时继续。`,
    positiveText: '授权并启用',
    negativeText: '取消',
    onPositiveClick: () => {
      void doApprove(p, selectable === '无' ? [] : [...(p.permissions || [])])
    }
  })
}

async function doApprove(p: model.PluginInfo, granted: string[]) {
  opBusy.value = 'approve'
  try {
    await PluginApproveEnable(p.id, granted)
    message.success(`已授权并启用「${p.name}」`)
    await plugin.refresh()
  } catch (e) {
    message.error(extractErr(e))
  } finally {
    opBusy.value = ''
  }
}

/** 面板打开位置选项: default 表示跟随插件声明的默认位置(提交给后端时转为空串恢复跟随)。 */
function openLocationOptionsFor(panel: model.PluginPanel) {
  const declared = panel.openLocation === 'window' ? '独立窗口' : '标签页'
  return [
    {label: `跟随插件声明（${declared}）`, value: 'default'},
    {label: '标签页', value: 'tab'},
    {label: '独立窗口', value: 'window'}
  ]
}

/** 设置面板打开位置覆盖('' 跟随插件声明, tab 标签页, window 独立窗口)。 */
async function setOpenLocation(p: model.PluginInfo | null, panel: model.PluginPanel, location: string) {
  if (!p) return
  const key = `${p.id}:${panel.id}`
  if (locBusy.value) return
  const next = location === 'default' ? '' : location
  if (next === (panel.openLocationOverride || '')) return
  locBusy.value = key
  try {
    await PluginSetOpenLocation(p.id, panel.id, next)
    await plugin.refresh()
    const label = next === 'tab' ? '标签页' : next === 'window' ? '独立窗口' : '跟随插件声明'
    message.success(`面板「${panel.title}」打开位置已设为${label}`)
  } catch (e) {
    message.error(extractErr(e))
  } finally {
    locBusy.value = ''
  }
}

/** 按面板生效的打开位置打开面板(标签页或独立窗口)。 */
async function openPanelOf(p: model.PluginInfo | null, panel: model.PluginPanel) {
  if (!p || !p.approved || !p.enabled) return
  try {
    await plugin.openPanel(p.id, panel.id)
  } catch (e) {
    message.error(extractErr(e))
  }
}

/** 启用/禁用(禁用会停止插件进程, 需二次确认)。 */
function toggleEnabled(p: model.PluginInfo) {
  if (opBusy.value) return
  if (p.enabled) {
    dialog.warning({
      title: '禁用插件',
      content: `禁用「${p.name}」会立即停止其后台进程，正在打开的面板将不可用。确定禁用？`,
      positiveText: '禁用',
      negativeText: '取消',
      onPositiveClick: () => void doSetEnabled(p, false)
    })
    return
  }
  void doSetEnabled(p, true)
}

async function doSetEnabled(p: model.PluginInfo, enabled: boolean) {
  opBusy.value = enabled ? 'enable' : 'disable'
  try {
    await PluginSetEnabled(p.id, enabled)
    message.success(enabled ? `已启用「${p.name}」` : `已禁用「${p.name}」`)
    await plugin.refresh()
  } catch (e) {
    message.error(extractErr(e))
  } finally {
    opBusy.value = ''
  }
}

/** 重启插件进程(立即启动, 便于验证配置或从异常恢复)。 */
async function restart(p: model.PluginInfo) {
  if (opBusy.value) return
  opBusy.value = 'restart'
  try {
    await PluginRestart(p.id)
    message.success(`已重启「${p.name}」`)
    await plugin.refresh()
  } catch (e) {
    message.error(extractErr(e))
  } finally {
    opBusy.value = ''
  }
}

/* ---- 日志查看 ---- */
const logsOpen = ref(false)
const logsLoading = ref(false)
const logsText = ref('')
const logsTitle = ref('')
const logsTargetID = ref('')

async function openLogs(p: model.PluginInfo) {
  logsTargetID.value = p.id
  logsTitle.value = p.name
  logsText.value = ''
  logsOpen.value = true
  await loadLogs()
}

async function loadLogs() {
  if (!logsTargetID.value) return
  logsLoading.value = true
  try {
    logsText.value = (await PluginLogs(logsTargetID.value, 300)) || ''
  } catch (e) {
    logsText.value = `读取日志失败: ${extractErr(e)}`
  } finally {
    logsLoading.value = false
  }
}

async function copyLogs() {
  const ok = await ClipboardSetText(logsText.value || '')
  if (ok) message.success('日志已复制到剪贴板')
  else message.error('复制日志失败')
}

/* ---- 卸载(二次确认 + 是否删除私有数据) ---- */
const uninstallOpen = ref(false)
const uninstallTarget = ref<model.PluginInfo | null>(null)
const uninstallDeleteData = ref(false)
const uninstallBusy = ref(false)

function askUninstall(p: model.PluginInfo) {
  if (p.builtin) {
    message.warning('内置示例插件不支持卸载，如需停用请将其禁用')
    return
  }
  uninstallTarget.value = p
  uninstallDeleteData.value = false
  uninstallOpen.value = true
}

async function doUninstall() {
  const p = uninstallTarget.value
  if (!p || uninstallBusy.value) return
  uninstallBusy.value = true
  try {
    await PluginUninstall(p.id, uninstallDeleteData.value)
    message.success(`已卸载「${p.name}」${uninstallDeleteData.value ? '（含私有数据）' : '（已保留私有数据）'}`)
    uninstallOpen.value = false
    uninstallTarget.value = null
    await plugin.refresh()
  } catch (e) {
    message.error(extractErr(e))
  } finally {
    uninstallBusy.value = false
  }
}

/* ---- 导入插件包(先校验+预览权限, 确认后才安装) ---- */
const preview = ref<model.PluginImportPreview | null>(null)
const previewOpen = ref(false)
const importBusy = ref(false)

async function onImport() {
  if (importBusy.value || opBusy.value) return
  importBusy.value = true
  try {
    const zipPath = await PluginPickZip()
    if (!zipPath) return
    const pv = await PluginPrepareImport(zipPath)
    preview.value = pv
    previewOpen.value = true
  } catch (e) {
    message.error(extractErr(e))
  } finally {
    importBusy.value = false
  }
}

async function confirmImport() {
  const pv = preview.value
  if (!pv || opBusy.value) return
  opBusy.value = 'confirmImport'
  try {
    const info = await PluginConfirmImport(pv.stagingId)
    previewOpen.value = false
    preview.value = null
    message.success(`已安装插件「${info.name}」`)
    await plugin.refresh()
    plugin.selectedID = info.id
  } catch (e) {
    message.error(extractErr(e))
  } finally {
    opBusy.value = ''
  }
}

/** 关闭导入预览: 清理后端暂存目录。 */
function onPreviewShow(v: boolean) {
  previewOpen.value = v
  if (v) return
  const pv = preview.value
  preview.value = null
  if (pv?.stagingId) {
    void PluginCancelImport(pv.stagingId).catch(() => undefined)
  }
}

const previewPerms = computed(() => {
  const p = preview.value?.plugin
  if (!p) return [] as {id: string; name: string; description: string}[]
  const details = p.permissionDetails && p.permissionDetails.length
    ? p.permissionDetails
    : (p.permissions || []).map((id) => ({id, name: pluginPermName(id, catalog.value), description: ''}))
  return details.map((d) => ({id: d.id, name: d.name || pluginPermName(d.id), description: d.description || ''}))
})
</script>

<template>
  <ModalFrame
    :show="props.show"
    title="插件管理"
    resizable
    :default-width="900"
    :default-height="600"
    :min-width="720"
    :min-height="460"
    storage-key="plugin-manager"
    @update:show="(v: boolean) => emit('update:show', v)"
  >
    <div class="flex gap-2" style="height: 100%; min-height: 0">
      <!-- 左: 已安装插件列表 -->
      <div class="flex w-[248px] shrink-0 flex-col overflow-hidden rounded-md border border-line bg-canvas/40">
        <div class="flex h-8 shrink-0 items-center gap-1 border-b border-line px-2">
          <span class="text-[11px] font-semibold text-text-sub">已安装插件</span>
          <span class="text-[10px] text-text-dim">{{ plugin.plugins.length }}</span>
          <div class="ml-auto flex items-center gap-1">
            <button
              class="rounded p-1 text-text-dim hover:bg-white/10 hover:text-text-main"
              title="刷新列表"
              :disabled="plugin.loading"
              @click="plugin.refresh()"
            >
              <RefreshCw :size="12" :class="plugin.loading ? 'animate-spin' : ''"/>
            </button>
          </div>
        </div>
        <div class="min-h-0 flex-1 space-y-1 overflow-y-auto p-1.5">
          <div
            v-if="plugin.lastError"
            class="rounded border border-danger/40 bg-danger/10 px-2 py-1.5 text-[11px] text-danger"
          >
            加载失败: {{ plugin.lastError }}
          </div>
          <div
            v-if="plugin.loaded && !plugin.plugins.length"
            class="rounded border border-dashed border-line px-2 py-4 text-center text-[11px] text-text-dim"
          >
            暂无已安装插件，可点击下方「导入插件包」
          </div>
          <button
            v-for="p in plugin.plugins"
            :key="p.id"
            class="flex w-full items-start gap-1.5 rounded border px-1.5 py-1.5 text-left transition-colors"
            :class="p.id === plugin.selectedID
              ? 'border-primary/50 bg-primary/10'
              : 'border-transparent hover:bg-white/5'"
            @click="plugin.selectedID = p.id"
          >
            <span class="mt-1 h-1.5 w-1.5 shrink-0 rounded-full" :class="pluginStatusDotClass(p.status)"/>
            <span class="min-w-0 flex-1">
              <span class="flex items-center gap-1">
                <span class="min-w-0 flex-1 truncate text-[12px] font-medium text-text-main">{{ p.name }}</span>
                <span class="shrink-0 text-[10px] text-text-dim">v{{ p.version }}</span>
              </span>
              <span class="mt-0.5 flex items-center gap-1 text-[10px]">
                <span :class="pluginStatusTextClass(p.status)">{{ pluginStatusText(p.status) }}</span>
                <span v-if="p.builtin" class="rounded bg-primary/10 px-1 text-primary">内置</span>
                <span v-if="!p.approved" class="rounded bg-warn/10 px-1 text-warn">未授权</span>
                <span v-else-if="!p.enabled" class="rounded bg-white/5 px-1 text-text-dim">已禁用</span>
              </span>
            </span>
          </button>
        </div>
        <div class="shrink-0 border-t border-line p-1.5">
          <NButton block size="small" type="primary" secondary :loading="importBusy" @click="onImport">
            <template #icon><Upload :size="13"/></template>
            导入插件包…
          </NButton>
          <div class="mt-1 text-[10px] leading-4 text-text-dim">
            支持可执行文件、Python 脚本或 JS 内嵌脚本后端；导入前先校验并预览权限，确认后才安装。
          </div>
        </div>
      </div>

      <!-- 右: 插件详情 -->
      <div class="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden rounded-md border border-line bg-canvas/30">
        <template v-if="selected">
          <!-- 头部 -->
          <div class="flex shrink-0 items-start gap-2 border-b border-line bg-raised/40 px-3 py-2">
            <div class="flex h-8 w-8 shrink-0 items-center justify-center rounded-md bg-primary/15 text-primary">
              <Puzzle :size="17"/>
            </div>
            <div class="min-w-0 flex-1">
              <div class="flex flex-wrap items-center gap-1.5">
                <span class="truncate text-[13px] font-semibold text-text-main">{{ selected.name }}</span>
                <span class="rounded bg-white/5 px-1 text-[10px] text-text-dim">v{{ selected.version }}</span>
                <span class="rounded px-1 text-[10px]" :class="pluginStatusTextClass(selected.status)">
                  {{ pluginStatusText(selected.status) }}
                </span>
                <span v-if="selected.builtin" class="rounded bg-primary/10 px-1 text-[10px] text-primary">内置示例</span>
                <span v-if="!selected.approved" class="rounded bg-warn/10 px-1 text-[10px] text-warn">待授权</span>
                <span v-else-if="!selected.enabled" class="rounded bg-white/5 px-1 text-[10px] text-text-dim">已禁用</span>
              </div>
              <div class="mt-0.5 flex flex-wrap items-center gap-x-3 gap-y-0.5 text-[10px] text-text-dim">
                <span class="select-text font-mono">{{ selected.id }}</span>
                <span v-if="selected.author">作者: {{ selected.author }}</span>
                <span v-if="selected.protocolVersion">协议 v{{ selected.protocolVersion }}</span>
                <span v-if="selected.installedAt">安装于 {{ selected.installedAt }}</span>
              </div>
            </div>
          </div>

          <!-- 详情主体 -->
          <div class="min-h-0 flex-1 space-y-2.5 overflow-y-auto px-3 py-2.5">
            <div v-if="selected.description" class="text-[12px] leading-5 text-text-sub">{{ selected.description }}</div>

            <!-- 运行状态 -->
            <div
              v-if="selected.status === 'error' || selected.lastError"
              class="flex items-start gap-1.5 rounded border border-danger/40 bg-danger/10 px-2 py-1.5 text-[11px] leading-4 text-danger"
            >
              <ShieldAlert :size="14" class="mt-0.5 shrink-0"/>
              <div class="min-w-0 flex-1">
                <div class="font-semibold">插件进程异常</div>
                <div class="break-all select-text">{{ selected.lastError || '未知错误' }}</div>
                <div class="mt-0.5 text-[10px] text-danger/80">
                  可点击「重启」重试；若提示未找到 Python，请在 设置 → 全局设置 → 插件 中配置 Python 路径。
                </div>
              </div>
            </div>

            <!-- 权限 -->
            <div>
              <div class="mb-1 text-[11px] font-semibold text-text-sub">申请的能力（权限）</div>
              <div class="space-y-1">
                <div
                  v-if="!selectedPerms.length"
                  class="rounded border border-line/60 bg-canvas/40 px-2 py-1.5 text-[11px] text-text-dim"
                >该插件未申请任何宿主能力。</div>
                <div
                  v-for="perm in selectedPerms"
                  :key="perm.id"
                  class="flex items-start gap-1.5 rounded border border-line/60 bg-canvas/40 px-2 py-1.5 text-[11px]"
                >
                  <span
                    class="mt-0.5 flex h-3.5 w-3.5 shrink-0 items-center justify-center rounded-full"
                    :class="perm.granted ? 'bg-success/20 text-success' : 'bg-white/5 text-text-dim'"
                  >
                    <Check v-if="perm.granted" :size="10"/>
                    <X v-else :size="10"/>
                  </span>
                  <div class="min-w-0 flex-1">
                    <div class="flex items-center gap-1.5">
                      <span class="font-medium text-text-main">{{ perm.name }}</span>
                      <span class="select-text font-mono text-[10px] text-text-dim">{{ perm.id }}</span>
                      <span
                        class="rounded px-1 text-[10px]"
                        :class="perm.granted ? 'bg-success/15 text-success' : 'bg-warn/10 text-warn'"
                      >{{ perm.granted ? '已授权' : '未授权' }}</span>
                    </div>
                    <div v-if="perm.description" class="mt-0.5 leading-4 text-text-dim">{{ perm.description }}</div>
                  </div>
                </div>
              </div>
            </div>

            <!-- 后端与路径信息 -->
            <div>
              <div class="mb-1 text-[11px] font-semibold text-text-sub">后端与目录</div>
              <div class="space-y-1 rounded border border-line/60 bg-canvas/40 px-2 py-1.5 text-[11px]">
                <div class="flex gap-2">
                  <span class="w-[72px] shrink-0 text-text-dim">后端</span>
                  <span class="min-w-0 flex-1 break-all text-text-main">{{ backendText(selected) }}</span>
                </div>
                <div class="flex gap-2">
                  <span class="w-[72px] shrink-0 text-text-dim">超时</span>
                  <span class="text-text-main">{{ selected.backend?.timeoutSecs || 30 }} 秒</span>
                </div>
                <div v-if="selected.pid" class="flex gap-2">
                  <span class="w-[72px] shrink-0 text-text-dim">进程 PID</span>
                  <span class="select-text font-mono text-text-main">{{ selected.pid }}</span>
                </div>
                <div v-if="selected.dir" class="flex gap-2">
                  <span class="w-[72px] shrink-0 text-text-dim">安装目录</span>
                  <span class="min-w-0 flex-1 break-all select-text font-mono text-[10px] text-text-dim">{{ selected.dir }}</span>
                </div>
                <div v-if="selected.dataDir" class="flex gap-2">
                  <span class="w-[72px] shrink-0 text-text-dim">私有数据</span>
                  <span class="min-w-0 flex-1 break-all select-text font-mono text-[10px] text-text-dim">{{ selected.dataDir }}</span>
                </div>
              </div>
            </div>

            <!-- 插件面板 -->
            <div>
              <div class="mb-1 text-[11px] font-semibold text-text-sub">提供的面板</div>
              <div class="space-y-1">
                <div
                  v-for="panel in selected.panels || []"
                  :key="panel.id"
                  class="flex items-center gap-1.5 rounded border border-line bg-canvas/40 px-2 py-1"
                >
                  <button
                    class="flex min-w-0 flex-1 items-center gap-1 rounded text-left text-[11px] text-text-sub transition-colors hover:text-primary disabled:opacity-50"
                    :disabled="!selected.approved || !selected.enabled"
                    :title="selected.approved && selected.enabled
                      ? (panel.effectiveOpenLocation === 'window' ? '在独立窗口打开' : '在标签页打开')
                      : '需先授权并启用插件'"
                    @click="openPanelOf(selected, panel)"
                  >
                    <Puzzle :size="12" class="shrink-0"/>
                    <span class="min-w-0 truncate">{{ panel.title }}</span>
                    <span
                      v-if="panel.ui?.type === 'web'"
                      class="shrink-0 rounded bg-primary/10 px-1 text-[9px] leading-4 text-primary"
                      title="内嵌网页面板(iframe)"
                    >网页</span>
                    <span
                      v-if="panel.effectiveOpenLocation === 'window'"
                      class="shrink-0 rounded bg-warn/10 px-1 text-[9px] leading-4 text-warn"
                      title="当前生效的打开位置为独立窗口"
                    >窗口</span>
                  </button>
                  <span class="shrink-0 text-[10px] text-text-dim">打开位置</span>
                  <NSelect
                    class="w-[172px] shrink-0"
                    size="tiny"
                    :value="panel.openLocationOverride || 'default'"
                    :options="openLocationOptionsFor(panel)"
                    :disabled="!!locBusy"
                    :loading="locBusy === `${selected.id}:${panel.id}`"
                    :title="`插件声明: ${panel.openLocation || 'tab（默认）'}，当前生效: ${panel.effectiveOpenLocation || 'tab'}`"
                    @update:value="(v: string) => setOpenLocation(selected, panel, v)"
                  />
                </div>
                <span
                  v-if="!selected.panels?.length"
                  class="text-[11px] text-text-dim"
                >该插件未提供面板</span>
              </div>
              <div class="mt-1 text-[10px] leading-4 text-text-dim">
                打开位置决定点击面板时默认在主窗口标签页还是独立原生窗口打开；「跟随插件声明」使用插件清单中的默认值。
              </div>
            </div>

            <!-- AI 工具（agentTools） -->
            <div v-if="selected.agentTools?.length">
              <div class="mb-1 text-[11px] font-semibold text-text-sub">AI 工具（agentTools）</div>
              <div class="space-y-1 rounded border border-line/60 bg-canvas/40 px-2 py-1.5 text-[11px]">
                <div class="text-[10px] leading-4 text-text-dim">
                  已授权并启用时，以下工具会提供给 SSH AI 助手调用（模型侧工具名为 plugin_&lt;插件id规整&gt;_&lt;工具名&gt;）；禁用或卸载插件后立即从工具列表移除。
                </div>
                <div
                  v-for="t in selected.agentTools"
                  :key="t.name"
                  class="rounded border border-line/60 bg-panel/40 px-1.5 py-1"
                >
                  <div class="flex flex-wrap items-center gap-1">
                    <span class="text-[11px] font-medium text-text-main">{{ t.title || t.name }}</span>
                    <span class="rounded border px-1 text-[9px] leading-4" :class="toolRiskClass(t.risk)">{{ toolRiskText(t.risk) }}</span>
                    <span class="select-text font-mono text-[9px] text-text-dim">{{ t.name }}</span>
                    <span class="ml-auto select-text font-mono text-[9px] text-text-dim">→ {{ t.method }}</span>
                  </div>
                  <div v-if="t.description" class="mt-0.5 text-[10px] leading-4 text-text-dim">{{ t.description }}</div>
                </div>
              </div>
            </div>

            <!-- 能力包（capabilities） -->
            <div v-if="selected.capabilities?.length">
              <div class="mb-1 text-[11px] font-semibold text-text-sub">能力包（capabilities）</div>
              <div class="space-y-1 rounded border border-line/60 bg-canvas/40 px-2 py-1.5 text-[11px]">
                <div class="text-[10px] leading-4 text-text-dim">
                  已授权并启用时，以下能力包会加入 AI 能力注册表，AI 通过 capabilities_list / capabilities_describe / capabilities_run 发现、预览与执行；支持预览的能力可先执行只读预览（不产生实际变更）。禁用或卸载插件后立即从能力列表移除。
                </div>
                <div
                  v-for="c in selected.capabilities"
                  :key="c.id"
                  class="rounded border border-line/60 bg-panel/40 px-1.5 py-1"
                >
                  <div class="flex flex-wrap items-center gap-1">
                    <span class="text-[11px] font-medium text-text-main">{{ c.name || c.id }}</span>
                    <span class="rounded border px-1 text-[9px] leading-4" :class="toolRiskClass(c.risk)">{{ toolRiskText(c.risk) }}</span>
                    <span
                      v-if="c.preview"
                      class="rounded border border-primary/40 bg-primary/10 px-1 text-[9px] leading-4 text-primary"
                      title="支持只读预览（previewMethod）"
                    >可预览</span>
                    <span class="select-text font-mono text-[9px] text-text-dim">{{ c.id }}</span>
                    <span class="ml-auto select-text font-mono text-[9px] text-text-dim">
                      → {{ c.method }}<template v-if="c.previewMethod"> / 预览 → {{ c.previewMethod }}</template>
                    </span>
                  </div>
                  <div v-if="c.description" class="mt-0.5 text-[10px] leading-4 text-text-dim">{{ c.description }}</div>
                  <div v-if="c.tags?.length" class="mt-0.5 flex flex-wrap gap-1">
                    <span v-for="t in c.tags" :key="t" class="rounded bg-canvas px-1 text-[9px] leading-4 text-text-dim">#{{ t }}</span>
                  </div>
                </div>
              </div>
            </div>
          </div>

          <!-- 底部操作栏 -->
          <div class="flex shrink-0 flex-wrap items-center gap-1.5 border-t border-line bg-raised/30 px-3 py-2">
            <template v-if="!selected.approved">
              <NButton
                size="small"
                type="primary"
                :loading="opBusy === 'approve'"
                @click="approve(selected)"
              >
                <template #icon><Check :size="13"/></template>
                授权并启用
              </NButton>
              <span class="text-[10px] text-text-dim">需授权清单声明的全部权限后才能启用</span>
            </template>
            <template v-else>
              <NButton
                size="small"
                :type="selected.enabled ? 'default' : 'primary'"
                :secondary="!selected.enabled"
                :loading="opBusy === 'enable' || opBusy === 'disable'"
                @click="toggleEnabled(selected)"
              >
                {{ selected.enabled ? '禁用' : '启用' }}
              </NButton>
              <NButton
                size="small"
                secondary
                :loading="opBusy === 'restart'"
                :disabled="!selected.enabled"
                @click="restart(selected)"
              >
                <template #icon><RefreshCw :size="12"/></template>
                重启
              </NButton>
            </template>
            <NButton size="small" secondary @click="openLogs(selected)">
              <template #icon><ScrollText :size="12"/></template>
              查看日志
            </NButton>
            <NButton
              v-if="!selected.builtin"
              class="ml-auto"
              size="small"
              secondary
              type="error"
              @click="askUninstall(selected)"
            >
              <template #icon><Trash2 :size="12"/></template>
              卸载插件
            </NButton>
            <span v-else class="ml-auto text-[10px] text-text-dim">内置示例插件不可卸载，可禁用</span>
          </div>
        </template>

        <div v-else class="flex flex-1 items-center justify-center text-[12px] text-text-dim">
          请选择左侧插件查看详情
        </div>
      </div>
    </div>
  </ModalFrame>

  <!-- 导入预览: 确认权限后安装 -->
  <ModalFrame
    :show="previewOpen"
    title="导入插件确认"
    :width="620"
    max-height="78vh"
    @update:show="onPreviewShow"
  >
    <template v-if="preview">
      <div class="space-y-2 text-[12px]">
        <div class="rounded border border-line bg-canvas/40 px-2.5 py-2">
          <div class="flex flex-wrap items-center gap-1.5">
            <span class="text-[13px] font-semibold text-text-main">{{ preview.plugin.name }}</span>
            <span class="rounded bg-white/5 px-1 text-[10px] text-text-dim">v{{ preview.plugin.version }}</span>
            <span class="select-text font-mono text-[10px] text-text-dim">{{ preview.plugin.id }}</span>
          </div>
          <div v-if="preview.plugin.description" class="mt-1 leading-5 text-text-sub">{{ preview.plugin.description }}</div>
          <div class="mt-1 text-[11px] text-text-dim">
            后端: {{ backendText(preview.plugin) }}
            <span v-if="preview.plugin.author"> · 作者: {{ preview.plugin.author }}</span>
          </div>
        </div>

        <div>
          <div class="mb-1 text-[11px] font-semibold text-text-sub">该插件申请的权限</div>
          <div class="space-y-1">
            <div v-if="!previewPerms.length" class="rounded border border-line/60 bg-canvas/40 px-2 py-1.5 text-[11px] text-text-dim">
              该插件未申请任何宿主能力。
            </div>
            <div
              v-for="perm in previewPerms"
              :key="perm.id"
              class="rounded border border-line/60 bg-canvas/40 px-2 py-1.5 text-[11px]"
            >
              <div class="flex items-center gap-1.5">
                <span class="font-medium text-text-main">{{ perm.name }}</span>
                <span class="select-text font-mono text-[10px] text-text-dim">{{ perm.id }}</span>
              </div>
              <div v-if="perm.description" class="mt-0.5 leading-4 text-text-dim">{{ perm.description }}</div>
            </div>
          </div>
        </div>

        <div class="flex items-start gap-1.5 rounded border border-warn/40 bg-warn/10 px-2 py-1.5 text-[11px] leading-4 text-warn">
          <ShieldAlert :size="14" class="mt-0.5 shrink-0"/>
          <span>插件将以当前用户权限在本机运行后台进程，并可通过已授权的能力访问剪贴板、私有数据或会话摘要。仅安装来自可信来源的插件包。</span>
        </div>
      </div>
    </template>
    <template #footer>
      <NButton size="small" :disabled="!!opBusy" @click="onPreviewShow(false)">取消</NButton>
      <NButton size="small" type="primary" :loading="opBusy === 'confirmImport'" @click="confirmImport">
        确认授权并安装
      </NButton>
    </template>
  </ModalFrame>

  <!-- 插件日志 -->
  <ModalFrame
    :show="logsOpen"
    :title="`插件日志 - ${logsTitle}`"
    :width="820"
    max-height="80vh"
    @update:show="(v: boolean) => logsOpen = v"
  >
    <div class="space-y-2">
      <div class="flex items-center gap-2">
        <span class="text-[11px] text-text-dim">显示最后 300 行（独立日志文件，单文件超过 5MB 自动轮转）</span>
        <div class="ml-auto flex gap-1.5">
          <NButton size="tiny" secondary :loading="logsLoading" @click="loadLogs">刷新</NButton>
          <NButton size="tiny" secondary @click="copyLogs">复制日志</NButton>
        </div>
      </div>
      <pre class="max-h-[56vh] overflow-auto whitespace-pre-wrap break-all rounded border border-line bg-canvas p-2 font-mono text-[11px] leading-4 text-text-sub select-text">{{ logsText || (logsLoading ? '读取中…' : '暂无日志') }}</pre>
    </div>
  </ModalFrame>

  <!-- 卸载确认 -->
  <ConfirmDialog
    v-model:show="uninstallOpen"
    title="卸载插件"
    :message="`确定卸载插件「${uninstallTarget?.name || ''}」？插件程序文件将从安装目录删除，卸载后需重新导入才能使用。`"
    confirm-text="确认卸载"
    danger
    :busy="uninstallBusy"
    @confirm="doUninstall"
    @cancel="uninstallTarget = null"
  >
    <label class="flex items-center gap-2 text-[12px] text-text-main">
      <input v-model="uninstallDeleteData" type="checkbox" class="accent-[var(--tl-danger)]"/>
      <span>同时删除插件私有数据目录（已保存的配置/密钥等，不可恢复）</span>
    </label>
  </ConfirmDialog>
</template>
