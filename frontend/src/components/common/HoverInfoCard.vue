<script lang="ts" setup>
// 通用悬停信息卡片: 固定定位 + 自动避让视口边缘, 用于会话树/SFTP 等列表的简要信息预览。
import {computed, onBeforeUnmount, ref} from 'vue'

export interface HoverRow {
  label: string
  value: string
}
export interface HoverInfo {
  title: string
  subtitle?: string
  rows: HoverRow[]
}

const visible = ref(false)
const info = ref<HoverInfo | null>(null)
const x = ref(0)
const y = ref(0)
let showTimer: number | null = null
let hideTimer: number | null = null
const CARD_W = 300
const CARD_H = 260

function clearTimers() {
  if (showTimer !== null) { window.clearTimeout(showTimer); showTimer = null }
  if (hideTimer !== null) { window.clearTimeout(hideTimer); hideTimer = null }
}

/** 鼠标进入条目: 延迟显示, 避免快速移动时闪烁。 */
function open(ev: MouseEvent, data: HoverInfo | null | undefined, delay = 350) {
  clearTimers()
  if (!data || (!data.title && !data.rows?.length)) return
  const px = ev.clientX
  const py = ev.clientY
  showTimer = window.setTimeout(() => {
    showTimer = null
    info.value = data
    x.value = Math.max(8, Math.min(px + 14, window.innerWidth - CARD_W - 8))
    y.value = py + 16 + CARD_H > window.innerHeight ? Math.max(8, py - CARD_H - 8) : py + 16
    visible.value = true
  }, delay)
}

function close() {
  if (showTimer !== null) { window.clearTimeout(showTimer); showTimer = null }
  if (hideTimer !== null) window.clearTimeout(hideTimer)
  hideTimer = window.setTimeout(() => {
    visible.value = false
    hideTimer = null
  }, 80)
}

function closeNow() {
  clearTimers()
  visible.value = false
}

const style = computed(() => ({left: x.value + 'px', top: y.value + 'px'}))

onBeforeUnmount(clearTimers)
defineExpose({open, close, closeNow})
</script>

<template>
  <Teleport to="body">
    <div
      v-if="visible && info"
      class="pointer-events-none fixed z-[9999] w-[300px] rounded-lg border border-line bg-panel/95 p-2.5 text-[11px] leading-4 shadow-2xl shadow-black/50 backdrop-blur"
      :style="style"
    >
      <div class="mb-1.5 border-b border-line/60 pb-1.5">
        <div class="truncate font-semibold text-text-main">{{ info.title }}</div>
        <div v-if="info.subtitle" class="mt-0.5 truncate text-[10px] text-text-dim">{{ info.subtitle }}</div>
      </div>
      <div class="grid grid-cols-[52px_minmax(0,1fr)] gap-x-2 gap-y-1">
        <template v-for="(r, i) in info.rows" :key="i">
          <span class="truncate text-text-dim">{{ r.label }}</span>
          <span class="break-all text-text-sub">{{ r.value || '-' }}</span>
        </template>
      </div>
    </div>
  </Teleport>
</template>
