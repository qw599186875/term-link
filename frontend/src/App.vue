<script lang="ts" setup>
import {computed, ref} from 'vue'
import {
  darkTheme, lightTheme, NConfigProvider, NDialogProvider, NMessageProvider,
  zhCN, dateZhCN
} from 'naive-ui'
import AppShell from '@/components/layout/AppShell.vue'
import PromptDialog from '@/components/common/PromptDialog.vue'
import {useUiStore} from '@/stores/ui'
import {themeOverrides} from '@/theme'
import {registerPromptDialog} from '@/utils/prompt'

const ui = useUiStore()
const isDark = computed(() => ui.theme === 'dark')
const overrides = computed(() => themeOverrides(isDark.value))
const bodyBg = computed(() => (isDark.value ? ui.palette.bg : '#F5F7FA'))

const theme = computed(() => (isDark.value ? darkTheme : lightTheme))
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
      </n-message-provider>
    </n-config-provider>
  </div>
</template>
