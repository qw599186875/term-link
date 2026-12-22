<script lang="ts" setup>
/**
 * 独立监控窗口根组件: 读取共享设置快照应用皮肤(与主窗口同一进程/同一服务),
 * 再按 URL 窗口名向后端获取连接上下文并复用 MonitorPanelBody 渲染。
 * 独立窗口持有自己的 Pinia/监控轮询状态, 与主窗口底部简版监控条互不干涉。
 */
import {computed, onMounted} from 'vue'
import {
  darkTheme, lightTheme, NConfigProvider, NDialogProvider, NMessageProvider,
  zhCN, dateZhCN
} from 'naive-ui'
import {GetSettings} from '@/bridge'
import {useUiStore} from '@/stores/ui'
import {buildNaiveOverrides} from '@/theme'
import OperationErrorDialog from '@/components/common/OperationErrorDialog.vue'
import MonitorWindowView from './MonitorWindowView.vue'

const ui = useUiStore()
const isDark = computed(() => ui.isDark)
const overrides = computed(() => buildNaiveOverrides(ui.activeMode, ui.activePalette))
const bodyBg = computed(() => ui.activePalette.bg)
const theme = computed(() => (isDark.value ? darkTheme : lightTheme))

onMounted(async () => {
  // 应用全局设置(皮肤/字号), 读取失败时使用默认值继续渲染。
  try {
    const s = await GetSettings()
    ui.applySettingsSnapshot(s)
  } catch {
    ui.applySettingsSnapshot(null)
  }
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
          <MonitorWindowView class="h-full"/>
        </n-dialog-provider>
        <OperationErrorDialog/>
      </n-message-provider>
    </n-config-provider>
  </div>
</template>
