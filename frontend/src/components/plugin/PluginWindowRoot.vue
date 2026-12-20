<script lang="ts" setup>
/**
 * 插件面板独立窗口根组件: 读取共享设置快照应用皮肤(与主窗口同一进程/同一服务),
 * 按 URL 窗口名向后端获取面板上下文, 再复用 PluginPanelView/SchemaPanel 渲染。
 * 同时提供 Naive UI Provider 与全局输入弹窗(PromptDialog)供 schema 动作使用。
 */
import {computed, onMounted, ref} from 'vue'
import {
  darkTheme, lightTheme, NConfigProvider, NDialogProvider, NMessageProvider,
  zhCN, dateZhCN
} from 'naive-ui'
import {GetSettings, PluginWindowInfo} from '@/bridge'
import {model} from '@/bridge/models'
import {useUiStore} from '@/stores/ui'
import {buildNaiveOverrides} from '@/theme'
import {registerPromptDialog, type PromptDialogInstance} from '@/utils/prompt'
import OperationErrorDialog from '@/components/common/OperationErrorDialog.vue'
import PromptDialog from '@/components/common/PromptDialog.vue'
import PluginPanelView from './PluginPanelView.vue'

const ui = useUiStore()
const isDark = computed(() => ui.isDark)
const overrides = computed(() => buildNaiveOverrides(ui.activeMode, ui.activePalette))
const bodyBg = computed(() => ui.activePalette.bg)
const theme = computed(() => (isDark.value ? darkTheme : lightTheme))

/** 当前窗口名(后端生成并写入窗口 URL)。 */
const win = new URLSearchParams(window.location.search).get('win') || ''
const info = ref<model.PluginPanelInfo | null>(null)
const error = ref('')
const ready = ref(false)
const promptRef = ref<InstanceType<typeof PromptDialog> | null>(null)

async function init() {
  // 先应用全局设置(皮肤/字号), 设置读取失败时使用默认值继续渲染。
  try {
    const s = await GetSettings()
    ui.applySettingsSnapshot(s)
  } catch {
    ui.applySettingsSnapshot(null)
  }
  if (!win) {
    error.value = '缺少插件窗口标识'
    ready.value = true
    return
  }
  try {
    info.value = await PluginWindowInfo(win)
  } catch (e) {
    error.value = String(e)
  } finally {
    ready.value = true
  }
}

onMounted(() => {
  if (promptRef.value) {
    registerPromptDialog(promptRef.value as unknown as PromptDialogInstance)
  }
  void init()
})
</script>

<template>
  <div
    class="absolute inset-0 overflow-hidden"
    :class="isDark ? 'dark-theme' : 'light-theme'"
    :style="{
      background: bodyBg,
      colorScheme: isDark ? 'dark' : 'light'
    }"
  >
    <n-config-provider
      class="h-full w-full"
      :theme="theme"
      :theme-overrides="overrides"
      :locale="zhCN"
      :date-locale="dateZhCN"
      :inline-theme-disabled="false"
    >
      <n-message-provider placement="top-right">
        <n-dialog-provider>
          <div class="flex h-full w-full flex-col">
            <PluginPanelView
              v-if="info"
              class="min-h-0 flex-1"
              :plugin-id="info.pluginId"
              :panel-id="info.panel.id"
              :window-name="win"
            />
            <div v-else-if="!ready" class="flex flex-1 items-center justify-center text-[12px] text-text-dim">
              正在加载插件面板…
            </div>
            <div v-else class="flex flex-1 flex-col items-center justify-center gap-2 p-6 text-center">
              <div class="text-[13px] font-semibold text-text-main">无法打开插件面板</div>
              <div class="max-w-[460px] break-all text-[11px] leading-4 text-text-sub">{{ error || '插件窗口上下文不存在' }}</div>
              <div class="text-[11px] text-text-dim">请在主窗口的插件管理中确认插件已授权并启用后重新打开</div>
            </div>
          </div>
        </n-dialog-provider>
        <PromptDialog ref="promptRef"/>
        <OperationErrorDialog/>
      </n-message-provider>
    </n-config-provider>
  </div>
</template>
