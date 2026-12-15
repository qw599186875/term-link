<script lang="ts" setup>
// 独立编辑窗口根组件: 经编辑器 RPC 读取主窗口设置快照应用皮肤(不调用主窗口绑定),
// 并提供 Naive UI Provider 给内部编辑器与弹窗使用。
import {computed, onMounted} from 'vue'
import {
  darkTheme, lightTheme, NConfigProvider, NDialogProvider, NMessageProvider,
  zhCN, dateZhCN
} from 'naive-ui'
import {model} from '../../../wailsjs/go/models'
import {useUiStore} from '@/stores/ui'
import {buildNaiveOverrides} from '@/theme'
import {Settings} from '@/bridge/editorwin'
import DetachedEditorBody from './DetachedEditorBody.vue'

const ui = useUiStore()
const isDark = computed(() => ui.isDark)
const overrides = computed(() => buildNaiveOverrides(ui.activeMode, ui.activePalette))
const bodyBg = computed(() => ui.activePalette.bg)
const theme = computed(() => (isDark.value ? darkTheme : lightTheme))

onMounted(async () => {
  let s: model.AppSettings | null = null
  try {
    s = await Settings()
  } catch {
    s = null
  }
  ui.applySettingsSnapshot(s)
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
      :theme="theme"
      :theme-overrides="overrides"
      :locale="zhCN"
      :date-locale="dateZhCN"
      :inline-theme-disabled="false"
    >
      <n-message-provider placement="top-right">
        <n-dialog-provider>
          <DetachedEditorBody/>
        </n-dialog-provider>
      </n-message-provider>
    </n-config-provider>
  </div>
</template>
