<script lang="ts" setup>
import {computed, onMounted, ref} from 'vue'
import {
  darkTheme, lightTheme, NConfigProvider, NDialogProvider, NMessageProvider,
  zhCN, dateZhCN
} from 'naive-ui'
import AppShell from '@/components/layout/AppShell.vue'
import PromptDialog from '@/components/common/PromptDialog.vue'
import OperationErrorDialog from '@/components/common/OperationErrorDialog.vue'
import {useUiStore} from '@/stores/ui'
import {useEditorStore} from '@/stores/editor'
import {buildNaiveOverrides} from '@/theme'
import {registerPromptDialog, type PromptDialogInstance} from '@/utils/prompt'
import {useNativeFileDrop} from '@/composables/useNativeFileDrop'

const ui = useUiStore()
const editorStore = useEditorStore()
const isDark = computed(() => ui.isDark)
const overrides = computed(() => buildNaiveOverrides(ui.activeMode, ui.activePalette))
const bodyBg = computed(() => ui.activePalette.bg)
const theme = computed(() => (isDark.value ? darkTheme : lightTheme))

// 注册全局输入弹窗单例, 替换浏览器原生 prompt (须在交互发生前挂载完成)
const promptRef = ref<InstanceType<typeof PromptDialog> | null>(null)
onMounted(() => {
  if (promptRef.value) {
    registerPromptDialog(promptRef.value as unknown as PromptDialogInstance)
  }
  // 本机编辑器会话: 订阅状态事件并拉取已有会话(用于恢复标签展示)。
  void editorStore.init()
})

// 系统文件拖放只注册一次, 由各面板监听 tl-files-dropped 事件
useNativeFileDrop()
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
          <AppShell/>
        </n-dialog-provider>
        <PromptDialog ref="promptRef"/>
        <OperationErrorDialog/>
      </n-message-provider>
    </n-config-provider>
  </div>
</template>
