<script lang="ts" setup>
import {computed, ref} from 'vue'
import {ChevronDown, ChevronUp, Download, ArrowUp, FolderOpen, X, Trash2} from 'lucide-vue-next'
import {RevealInFolder} from '@/bridge'
import {useMessage} from 'naive-ui'
import {useTransferStore} from '@/stores/transfer'
import {useUiStore} from '@/stores/ui'

const transfer = useTransferStore()
const ui = useUiStore()

const collapsed = computed(() => ui.transferCollapsed)
const visible = computed(() => transfer.tasks.length > 0 || !collapsed.value)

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

const message = useMessage()

/** 下载完成定位本地文件。 */
async function revealDownload(t: {localPath?: string}) {
  if (!t.localPath) return message.info('暂无本地路径')
  try {
    await RevealInFolder(t.localPath)
  } catch (e) {
    message.error(String(e))
  }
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
      :class="collapsed ? 'h-[28px]' : 'h-[24px] cursor-n-resize'"
      :style="collapsed ? '' : 'user-select:none'"
      @pointerdown="collapsed ? null : startDrag"
    >
      <span class="text-[11px] font-semibold">传输队列</span>
      <span class="text-[10px] text-text-dim">{{ transfer.tasks.length }} 项</span>
      <div class="ml-auto flex items-center gap-1">
        <button
          class="icon-btn"
          :title="collapsed ? '展开传输队列' : '折叠传输队列'"
          @click="ui.toggleTransfer(); $event.stopPropagation()"
        >
          <ChevronDown v-if="collapsed" :size="13"/>
          <ChevronUp v-else :size="13"/>
        </button>
      </div>
    </div>

    <div v-if="!collapsed" class="min-h-0 flex-1 overflow-y-auto">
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
          title="取消"
          @click="transfer.cancel(t.id)"
        ><X :size="12"/></button>
        <button class="icon-btn" title="从列表移除" @click="transfer.remove(t.id)"><Trash2 :size="12"/></button>
      </div>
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