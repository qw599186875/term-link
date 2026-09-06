<script lang="ts" setup>
import {onMounted, ref} from 'vue'
import {Moon, Sun, Wifi, WifiOff} from 'lucide-vue-next'
import {GetDataDir} from '@/bridge'
import {useUiStore} from '@/stores/ui'
import {useSessionStore} from '@/stores/session'

const ui = useUiStore()
const session = useSessionStore()
const dataDir = ref('')

onMounted(async () => {
  try {
    dataDir.value = await GetDataDir()
  } catch {
    dataDir.value = ''
  }
})
</script>

<template>
  <footer
    class="flex h-[26px] shrink-0 items-center border-t border-line bg-panel px-3 text-[11px] text-text-sub"
  >
    <div class="flex items-center gap-2">
      <WifiOff :size="12"/>
      <span>未连接</span>
    </div>

    <div class="ml-5 hidden items-center gap-2 md:flex">
      <span>会话 {{ session.sessions.length }}</span>
      <span class="text-text-dim">·</span>
      <span>传输 0</span>
    </div>

    <div class="ml-auto flex items-center gap-2">
      <button
        class="no-drag flex items-center gap-1 rounded px-1.5 py-0.5 text-text-dim transition-colors hover:bg-white/5 hover:text-text-sub"
        :title="dataDir"
      >
        数据目录
      </button>
      <button
        class="no-drag flex h-[18px] w-[18px] items-center justify-center rounded text-text-dim transition-colors hover:bg-white/5 hover:text-text-main"
        :title="ui.theme === 'dark' ? '切换亮色' : '切换暗色'"
        @click="ui.toggleTheme"
      >
        <Sun v-if="ui.theme === 'dark'" :size="13"/>
        <Moon v-else :size="13"/>
      </button>
      <span class="text-text-dim">TermLink v0.1.0</span>
    </div>
  </footer>
</template>
