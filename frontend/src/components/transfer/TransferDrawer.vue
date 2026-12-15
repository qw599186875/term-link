<script lang="ts" setup>
import {computed, onMounted, ref, watch} from 'vue'
import {ChevronDown, ChevronUp, Download, ArrowUp, FolderOpen, Pause, Play, RefreshCw, X, Trash2} from 'lucide-vue-next'
import {RevealInFolder} from '@/bridge'
import {useDialog, useMessage} from 'naive-ui'
import {useTransferStore} from '@/stores/transfer'
import {useUiStore} from '@/stores/ui'
import {formatLocalShort} from '@/utils/time'
import {showOpError} from '@/utils/opError'

const transfer = useTransferStore()
const ui = useUiStore()
const message = useMessage()
const dialog = useDialog()

const collapsed = computed(() => ui.transferCollapsed)
const visible = computed(() => transfer.tasks.length > 0 || !collapsed.value)

/** 面板页签: 队列(本次会话任务) / 历史(后端落盘, 跨会话保留)。 */
const tab = ref<'queue' | 'history'>('queue')
const tabs = computed(() => [
  {key: 'queue' as const, label: '队列', count: transfer.tasks.length},
  {key: 'history' as const, label: '历史', count: transfer.history.length}
])

/** 仍在进行中的任务数(排队/传输/暂停), 折叠态展示用。 */
const activeCount = computed(
  () => transfer.tasks.filter((t) => ['queued', 'transferring', 'paused'].includes(t.status)).length
)

onMounted(() => {
  void refreshHistory()
})

// 切到历史页时重新读取, 保证刚结束的任务能立刻看到。
watch(tab, (v) => {
  if (v === 'history') void refreshHistory()
})

/** 读取传输历史; 失败提示但保留旧数据。 */
async function refreshHistory() {
  try {
    await transfer.loadHistory()
  } catch (e) {
    showOpError('读取传输历史失败', e)
  }
}

function statusColor(s: string) {
  if (s === 'completed') return 'bg-success'
  if (s === 'failed' || s === 'cancelled') return 'bg-danger'
  if (s === 'transferring') return 'bg-accent'
  return 'bg-warn'
}

function statusText(s: string) {
  const map: Record<string, string> = {
    queued: '排队中', transferring: '传输中', paused: '已暂停',
    completed: '完成', failed: '失败', cancelled: '已取消'
  }
  return map[s] || s
}

function humanBytes(n: number) {
  if (!n) return '0 B'
  const u = ['B', 'KB', 'MB', 'GB', 'TB']
  let i = 0, v = n
  while (v >= 1024 && i < u.length - 1) {
    v /= 1024
    i++
  }
  return v.toFixed(v >= 100 || i === 0 ? 0 : 1) + ' ' + u[i]
}

const dragging = ref(false)
let startY = 0
let startHeight = 0

function startDrag(ev: PointerEvent) {
  ev.preventDefault()
  dragging.value = true
  startY = ev.clientY
  startHeight = ui.transferHeight
  window.addEventListener('pointermove', onMove)
  window.addEventListener('pointerup', onUp, {once: true})
}
function onMove(ev: PointerEvent) {
  if (!dragging.value) return
  const delta = startY - ev.clientY
  ui.setTransferHeight(startHeight + delta)
}
function onUp() {
  dragging.value = false
  window.removeEventListener('pointermove', onMove)
}

/** 继续已暂停的传输任务(会话内断点续传), 失败时弹窗提示原因。 */
async function resumeTask(id: string) {
  const task = transfer.tasks.find((t) => t.id === id)
  try {
    await transfer.resume(id)
  } catch (e) {
    showOpError('继续传输失败', e, task ? {target: task.name} : undefined)
  }
}

/** 下载完成定位本地文件。 */
async function revealDownload(t: {localPath?: string}) {
  if (!t.localPath) return message.info('暂无本地路径')
  try {
    await RevealInFolder(t.localPath)
  } catch (e) {
    showOpError('打开文件位置失败', e, {target: t.localPath})
  }
}

/** 清空传输历史(不可恢复, 需二次确认)。 */
function confirmClearHistory() {
  if (!transfer.history.length) return
  dialog.warning({
    title: '清空传输历史',
    content: `将删除全部 ${transfer.history.length} 条传输记录(不影响已传输的文件), 此操作不可恢复。确定继续?`,
    positiveText: '清空',
    negativeText: '取消',
    onPositiveClick: async () => {
      try {
        await transfer.clearHistory()
        message.success('传输历史已清空')
      } catch (e) {
        showOpError('清空传输历史失败', e)
      }
    }
  })
}
</script>

<template>
  <div
    v-if="visible"
    class="absolute inset-x-0 z-30 flex flex-col border-t border-line bg-panel text-text-main"
    :style="{bottom: '26px', height: collapsed ? '28px' : ui.transferHeight + 'px'}"
  >
    <div
      class="flex shrink-0 items-center gap-2 border-b border-line/60 bg-raised/40 px-2"
      :class="collapsed ? 'h-[28px]' : 'h-[24px]'"
      :style="collapsed ? '' : 'user-select:none'"
    >
      <!-- 折叠态: 只显示进行中数量, 展开后显示页签 -->
      <template v-if="collapsed">
        <span class="text-[11px] font-semibold">传输</span>
        <span class="text-[10px] text-text-dim">{{ activeCount }} 进行中 / {{ transfer.history.length }} 历史</span>
      </template>
      <template v-else>
        <div class="flex h-full items-center gap-1" @pointerdown.stop>
          <button
            v-for="t in tabs"
            :key="t.key"
            class="flex items-center gap-1 rounded px-1.5 text-[11px] transition-colors"
            :class="tab === t.key ? 'bg-primary/15 font-semibold text-primary' : 'text-text-sub hover:bg-white/5 hover:text-text-main'"
            @click="tab = t.key"
          >
            {{ t.label }}
            <span class="text-[10px] opacity-80">{{ t.count }}</span>
          </button>
        </div>
        <!-- 空白处作为高度拖拽区 -->
        <div class="h-full min-w-[24px] flex-1 cursor-n-resize" @pointerdown="startDrag"/>
        <div class="flex items-center gap-1" @pointerdown.stop>
          <button
            v-if="tab === 'history'"
            class="icon-btn"
            title="刷新历史"
            @click="refreshHistory"
          ><RefreshCw :size="12"/></button>
          <button
            v-if="tab === 'history' && transfer.history.length"
            class="icon-btn"
            title="清空传输历史"
            @click="confirmClearHistory"
          ><Trash2 :size="12"/></button>
        </div>
      </template>
      <button
        class="icon-btn ml-auto"
        :title="collapsed ? '展开传输面板' : '折叠传输面板'"
        @click="ui.toggleTransfer(); $event.stopPropagation()"
      >
        <ChevronDown v-if="collapsed" :size="13"/>
        <ChevronUp v-else :size="13"/>
      </button>
    </div>

    <div v-if="!collapsed" class="min-h-0 flex-1 overflow-y-auto">
      <!-- 队列页: 本次会话的任务 -->
      <template v-if="tab === 'queue'">
        <div v-if="!transfer.tasks.length" class="py-6 text-center text-xs text-text-dim">
          暂无传输任务
        </div>
        <div
          v-for="t in transfer.tasks"
          :key="t.id"
          class="flex items-center gap-3 border-b border-line/30 px-2 py-1 text-[11px]"
        >
          <component
            :is="t.direction === 'upload' ? ArrowUp : Download"
            :size="12"
            class="text-text-sub"
          />
          <span class="tl-ellipsis min-w-0 flex-1">{{ t.name }}</span>
          <span class="hidden shrink-0 text-text-dim sm:inline">{{ t.serverIp || '本地' }}</span>
          <span v-if="t.status === 'transferring' && t.speed > 0" class="shrink-0 text-accent">{{ humanBytes(t.speed) }}/s</span>
          <span class="shrink-0 status-chip" :class="statusColor(t.status)">
            {{ statusText(t.status) }}
          </span>
          <span class="shrink-0 w-[150px]">
            <div class="h-1.5 w-full overflow-hidden rounded bg-overlay/40">
              <div
                class="h-full bg-primary transition-all"
                :style="{width: t.totalBytes ? Math.min(100, (t.transferredBytes / t.totalBytes) * 100) + '%' : '0%'}"
              />
            </div>
          </span>
          <span class="shrink-0 text-text-dim">{{ humanBytes(t.transferredBytes) }} / {{ humanBytes(t.totalBytes) }}</span>
          <button
            v-if="t.status === 'completed' && t.direction === 'download'"
            class="icon-btn"
            title="在资源管理器中定位"
            @click="revealDownload(t)"
          ><FolderOpen :size="12"/></button>
          <button
            v-if="t.status === 'transferring' || t.status === 'queued'"
            class="icon-btn"
            title="暂停(稍后可继续)"
            @click="transfer.pause(t.id)"
          ><Pause :size="12"/></button>
          <button
            v-if="t.status === 'paused'"
            class="icon-btn"
            title="继续传输(从已传位置续传)"
            @click="resumeTask(t.id)"
          ><Play :size="12"/></button>
          <button
            v-if="t.status === 'transferring' || t.status === 'queued' || t.status === 'paused'"
            class="icon-btn"
            title="取消"
            @click="transfer.cancel(t.id)"
          ><X :size="12"/></button>
          <button class="icon-btn" title="从列表移除" @click="transfer.remove(t.id)"><Trash2 :size="12"/></button>
        </div>
      </template>

      <!-- 历史页: 后端落盘的完成/失败/取消记录 -->
      <template v-else>
        <div v-if="transfer.historyLoading && !transfer.history.length" class="py-6 text-center text-xs text-text-dim">
          正在读取传输历史…
        </div>
        <div v-else-if="!transfer.history.length" class="py-6 text-center text-xs text-text-dim">
          暂无传输记录(完成、失败、取消的任务会自动留存, 最多 200 条)
        </div>
        <div
          v-for="h in transfer.history"
          :key="h.id"
          class="flex items-center gap-3 border-b border-line/30 px-2 py-1 text-[11px]"
          :title="`远端: ${h.remotePath}\n本地: ${h.localPath}`"
        >
          <component
            :is="h.direction === 'upload' ? ArrowUp : Download"
            :size="12"
            class="text-text-sub"
          />
          <span class="tl-ellipsis min-w-0 flex-1">{{ h.fileName }}</span>
          <span class="hidden shrink-0 text-text-dim sm:inline">{{ h.serverIp || '本地' }}</span>
          <span class="shrink-0 w-[70px] text-right text-text-dim">{{ humanBytes(h.fileSize) }}</span>
          <span class="shrink-0 status-chip" :class="statusColor(h.status)" :title="h.error || ''">
            {{ statusText(h.status) }}
          </span>
          <span class="shrink-0 text-text-dim">{{ formatLocalShort(h.createdAt) }}</span>
          <button
            v-if="h.direction === 'download' && h.localPath"
            class="icon-btn"
            title="在资源管理器中定位"
            @click="revealDownload(h)"
          ><FolderOpen :size="12"/></button>
        </div>
      </template>
    </div>
  </div>
</template>

<style scoped>
.icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 18px;
  height: 18px;
  border-radius: 3px;
  background: transparent;
  border: 0;
  color: var(--tl-text-sub);
}
.icon-btn:hover {
  background: rgb(var(--tl-primary-rgb) / 0.15);
  color: var(--tl-primary);
}
.status-chip {
  border-radius: 3px;
  padding: 0 4px;
  color: white;
  font-size: 10px;
}
</style>