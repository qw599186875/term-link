<script lang="ts" setup>
import {computed, onMounted, ref} from 'vue'
import {Moon, Sun, Wifi, WifiOff} from 'lucide-vue-next'
import {useMessage} from 'naive-ui'
import {GetDataDir, OpenLocalPath} from '@/bridge'
import {useUiStore} from '@/stores/ui'
import {useSessionStore} from '@/stores/session'
import {useTransferStore} from '@/stores/transfer'

const ui = useUiStore()
const session = useSessionStore()
const transfer = useTransferStore()
const dataDir = ref('')
const message = useMessage()

/** 进行中的传输数(排队/传输/暂停), 仅用于状态栏展示。 */
const activeTransfers = computed(
  () => transfer.tasks.filter((t) => ['queued', 'transferring', 'paused'].includes(t.status)).length
)

/** 面板折叠时点状态栏可重新展开(否则无任务时面板会整个隐藏, 无法查看历史)。 */
function openTransferPanel() {
  if (ui.transferCollapsed) ui.transferCollapsed = false
}

/** 用系统资源管理器打开当前数据目录。 */
async function openDataDir() {
  try {
    if (!dataDir.value) dataDir.value = await GetDataDir()
    if (!dataDir.value) return message.warning('未获取到数据目录')
    await OpenLocalPath(dataDir.value)
  } catch (e) {
    message.error(`打开数据目录失败: ${String(e)}`)
  }
}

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
      <button
        class="rounded px-1 transition-colors hover:bg-white/5 hover:text-text-sub"
        :title="ui.transferCollapsed ? '打开传输面板(队列/历史)' : '传输面板已展开'"
        @click="openTransferPanel"
      >
        传输 {{ activeTransfers }}
      </button>
    </div>

    <div class="ml-auto flex items-center gap-2">
      <button
        class="no-drag flex items-center gap-1 rounded px-1.5 py-0.5 text-text-dim transition-colors hover:bg-white/5 hover:text-text-sub"
        :title="dataDir ? `打开数据目录: ${dataDir}` : '打开数据目录'"
        @click="openDataDir"
      >
        数据目录
      </button>
      <button
        class="no-drag flex h-[18px] w-[18px] items-center justify-center rounded text-text-dim transition-colors hover:bg-white/5 hover:text-text-main"
        :title="ui.isDark ? '切换浅色' : '切换深色'"
        @click="ui.toggleMode"
      >
        <Sun v-if="ui.isDark" :size="13"/>
        <Moon v-else :size="13"/>
      </button>
      <span class="text-text-dim">TermLink v0.1.0</span>
    </div>
  </footer>
</template>
