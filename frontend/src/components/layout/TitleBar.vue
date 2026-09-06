<script lang="ts" setup>
import {ref} from 'vue'
import {Minus, Square, Copy, X, Terminal} from 'lucide-vue-next'
import {useDialog} from 'naive-ui'
import {Quit, WindowMinimise, WindowToggleMaximise} from '@/bridge'
import {useTabStore} from '@/stores/tab'

const dialog = useDialog()
const tabStore = useTabStore()
const isMax = ref(false)

async function toggleMax() {
  await WindowToggleMaximise()
  isMax.value = !isMax.value
}

function minimize() {
  void WindowMinimise()
}

function close() {
  if (tabStore.tabs.length === 0) {
    void Quit()
    return
  }
  dialog.warning({
    title: '退出确认',
    content: `当前有 ${tabStore.tabs.length} 个活动会话标签, 退出将断开全部连接。确定退出?`,
    positiveText: '退出',
    negativeText: '取消',
    onPositiveClick: () => void Quit()
  })
}

// 官方拖动: Wails 运行时读取 CSS 变量 --wails-draggable=drag 自动发送原生拖动
function onDblClick(ev: MouseEvent) {
  const target = ev.target as HTMLElement | null
  if (target?.closest?.('button,input,[data-no-drag]')) return
  void toggleMax()
}
</script>

<template>
  <div
    class="[--wails-draggable:drag] flex h-[34px] shrink-0 select-none items-center border-b border-line bg-panel"
    @dblclick="onDblClick"
  >
    <div class="flex items-center gap-2 pl-3 pr-2">
      <div
        class="flex h-5 w-5 items-center justify-center rounded bg-gradient-to-br from-primary to-violet text-[color:var(--tl-icon-fg)]"
      >
        <Terminal :size="13" :stroke-width="2.4"/>
      </div>
      <span class="text-[13px] font-semibold tracking-wide">TermLink</span>
    </div>

    <div class="no-drag [--wails-draggable:none] ml-auto flex h-full items-center">
      <button
        class="flex h-full w-[42px] items-center justify-center text-text-sub transition-colors hover:bg-white/10 hover:text-text-main"
        title="最小化"
        @click="minimize"
      >
        <Minus :size="15"/>
      </button>
      <button
        class="flex h-full w-[42px] items-center justify-center text-text-sub transition-colors hover:bg-white/10 hover:text-text-main"
        :title="isMax ? '还原' : '最大化'"
        @click="toggleMax"
      >
        <Square v-if="!isMax" :size="12"/>
        <Copy v-else :size="13" class="-scale-x-100"/>
      </button>
      <button
        class="flex h-full w-[46px] items-center justify-center text-text-sub transition-colors hover:bg-danger hover:text-white"
        title="关闭"
        @click="close"
      >
        <X :size="16"/>
      </button>
    </div>
  </div>
</template>
