<script lang="ts" setup>
/**
 * 插件面板容器: 按 pluginId/panelId 从后端读取面板上下文(标题/界面类型),
 * schema 面板交由通用 SchemaPanel 渲染，web 面板交由受控 iframe 宿主 PluginWebPanel 渲染。
 * 既可用于主窗口标签页, 也可用于独立插件窗口。
 */
import {computed, onBeforeUnmount, onMounted, ref} from 'vue'
import {NButton, useMessage} from 'naive-ui'
import {AppWindow, Puzzle, RefreshCw, TriangleAlert, X} from 'lucide-vue-next'
import {onPluginStatus, PluginPanelGet, PluginWindowClose, PluginWindowOpen} from '@/bridge'
import {model} from '@/bridge/models'
import SchemaPanel from './SchemaPanel.vue'
import PluginWebPanel from './PluginWebPanel.vue'

const props = defineProps<{
  pluginId: string
  panelId: string
  /** 独立窗口名: 存在时表示当前处于独立窗口模式(显示关闭按钮, 不再重复「独立窗口」按钮)。 */
  windowName?: string
}>()

const message = useMessage()
const info = ref<model.PluginPanelInfo | null>(null)
const loading = ref(false)
const error = ref('')
/** 重新挂载 SchemaPanel 的 key(刷新时重置面板状态)。 */
const mountKey = ref(0)

/** 面板界面类型: schema 声明式面板 | web 插件自带网页(受控 iframe)。 */
const uiType = computed(() => (info.value?.panel?.ui as any)?.type || '')

const schema = computed<any>(() => {
  const ui = info.value?.panel?.ui as any
  return ui?.schema || null
})

const title = computed(() => info.value?.panel?.title || info.value?.pluginName || '插件面板')

/**
 * 读取面板上下文。
 * remount=true 时递增 key 重置面板状态(用户点「刷新」时); 状态事件触发的重载不重置面板，
 * 避免插件进程首次按需启动(running 事件)时把用户正在编辑的面板状态清空。
 */
async function load(showError = true, remount = false) {
  loading.value = true
  try {
    info.value = await PluginPanelGet(props.pluginId, props.panelId)
    error.value = ''
    if (remount) mountKey.value += 1
  } catch (e) {
    error.value = String(e)
    info.value = null
    if (showError) message.error(error.value)
  } finally {
    loading.value = false
  }
}

/** 打开独立窗口(同一面板已开时后端聚焦已有窗口)。 */
async function openStandalone() {
  try {
    await PluginWindowOpen(props.pluginId, props.panelId)
    message.success('已打开独立窗口')
  } catch (e) {
    message.error(String(e))
  }
}

/** 关闭当前独立窗口。 */
async function closeWindow() {
  if (!props.windowName) return
  try {
    await PluginWindowClose(props.windowName)
  } catch (e) {
    message.error(`关闭窗口失败: ${String(e)}`)
  }
}

let offStatus: (() => void) | null = null
onMounted(() => {
  void load(false)
  // 本插件状态变化(被停用/崩溃/重启)时重新读取面板上下文, 未启用时显示提示与重试。
  try {
    offStatus = onPluginStatus((p) => {
      // 仅在插件可能变得不可用/恢复可用时重新读取(禁用/卸载/待授权);
      // running(首次按需启动)与 error(进程崩溃可自动重启)不重载面板, 保留面板状态。
      if (p.id !== props.pluginId) return
      if (p.status === 'stopped' || p.status === 'pending' || p.status === 'removed') void load(false)
    })
  } catch {
    /* 静态预览环境无事件系统 */
  }
})
onBeforeUnmount(() => {
  offStatus?.()
  offStatus = null
})
</script>

<template>
  <div class="flex h-full min-h-0 flex-col bg-canvas text-text-main">
    <!-- 面板顶部信息条 -->
    <div class="flex h-9 shrink-0 items-center gap-2 border-b border-line bg-panel px-2.5">
      <Puzzle :size="15" class="shrink-0 text-primary"/>
      <span class="min-w-0 truncate text-[12px] font-semibold text-text-main">{{ title }}</span>
      <span v-if="info" class="shrink-0 rounded bg-primary/10 px-1.5 py-0.5 text-[10px] text-primary">
        v{{ info.pluginVersion }}
      </span>
      <span v-if="info?.panel?.description" class="min-w-0 flex-1 truncate text-[11px] text-text-dim">
        {{ info.panel.description }}
      </span>
      <div v-else class="flex-1"/>
      <NButton size="tiny" secondary :disabled="loading" title="重新加载面板" @click="load(true, true)">
        <template #icon><RefreshCw :size="12"/></template>
        刷新
      </NButton>
      <NButton v-if="!windowName" size="tiny" secondary title="在独立窗口中打开" @click="openStandalone">
        <template #icon><AppWindow :size="12"/></template>
        独立窗口
      </NButton>
      <NButton v-else size="tiny" secondary title="关闭窗口" @click="closeWindow">
        <template #icon><X :size="12"/></template>
        关闭
      </NButton>
    </div>

    <!-- 加载中 -->
    <div v-if="loading && !info" class="flex flex-1 items-center justify-center text-[12px] text-text-dim">
      正在加载插件面板…
    </div>

    <!-- 错误(未授权/未启用/插件不存在/进程异常) -->
    <div v-else-if="error && !info" class="flex flex-1 items-center justify-center p-6">
      <div class="flex max-w-[420px] flex-col items-center gap-2 rounded-lg border border-line bg-panel px-5 py-4 text-center">
        <TriangleAlert :size="22" class="text-warn"/>
        <div class="text-[12px] font-semibold text-text-main">插件面板不可用</div>
        <div class="break-all text-[11px] leading-4 text-text-sub">{{ error }}</div>
        <div class="text-[11px] text-text-dim">可前往左侧「插件」分类检查插件是否已授权并启用</div>
        <NButton size="small" type="primary" secondary :loading="loading" @click="load()">重试</NButton>
      </div>
    </div>

    <!-- 正常渲染 schema 声明式面板 -->
    <SchemaPanel
      v-else-if="info && uiType === 'schema' && schema"
      :key="mountKey"
      class="min-h-0 flex-1"
      :plugin-id="pluginId"
      :raw-schema="schema"
    />

    <!-- 正常渲染 web 网页面板(受控 iframe) -->
    <PluginWebPanel
      v-else-if="info && uiType === 'web'"
      :key="mountKey"
      class="min-h-0 flex-1"
      :plugin-id="pluginId"
      :panel-id="panelId"
      :plugin-name="info.pluginName"
      :plugin-version="info.pluginVersion"
    />

    <!-- 面板类型不支持 -->
    <div v-else-if="info" class="flex flex-1 items-center justify-center text-[12px] text-text-dim">
      暂不支持的面板类型: {{ uiType || '未知' }}
    </div>
  </div>
</template>
