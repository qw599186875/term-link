<script lang="ts" setup>
/**
 * 终端命令/路径补全候选层。
 * Teleport 到 body 并按终端光标(视口坐标)定位, 视口越界时自动收进屏幕;
 * 用 mousedown.prevent 保持 xterm 焦点, 只使用终端主题变量(不跟随应用皮肤)。
 */
import {computed} from 'vue'
import type {CompletionItem} from '@/utils/terminalCompletions'

const props = defineProps<{
  show: boolean
  x: number
  y: number
  items: CompletionItem[]
  active: number
}>()
const emit = defineEmits<{
  pick: [index: number]
  hover: [index: number]
}>()

const WIDTH = 360
const MAX_LIST_H = 208

const boxStyle = computed(() => {
  const h = 30 + props.items.length * 24
  const left = Math.max(8, Math.min(props.x, window.innerWidth - WIDTH - 8))
  let top = props.y + 4
  if (top + h > window.innerHeight - 8) top = Math.max(8, props.y - h - 20)
  return {left: `${left}px`, top: `${top}px`, width: `${WIDTH}px`}
})

const activeItem = computed(() => props.items[props.active] || null)
</script>

<template>
  <Teleport to="body">
    <div
      v-if="show && items.length"
      class="fixed z-[90] overflow-hidden rounded-md border border-term-border bg-term-panel shadow-xl shadow-black/60"
      :style="boxStyle"
      @mousedown.prevent
    >
      <div class="overflow-y-auto py-1" :style="{maxHeight: `${MAX_LIST_H}px`}">
        <button
          v-for="(it, i) in items"
          :key="`${it.kind}:${it.insert}`"
          type="button"
          class="flex w-full items-center gap-2 px-2 py-1 text-left transition-colors"
          :class="i === active ? 'bg-term-accent/20 text-term-text' : 'text-term-text hover:bg-term-accent/10'"
          @mouseenter="emit('hover', i)"
          @click="emit('pick', i)"
        >
          <span class="w-3 shrink-0 text-center text-[10px] text-term-accent">{{ it.kind === 'command' ? '›' : it.kind === 'arg' ? '·' : '▸' }}</span>
          <span class="shrink-0 font-mono text-[12px]">{{ it.label }}</span>
          <span class="min-w-0 flex-1 truncate text-[10px] text-term-dim">{{ it.desc }}</span>
        </button>
      </div>
      <div class="truncate border-t border-term-border px-2 py-1 font-mono text-[10px] text-term-dim">
        {{ activeItem?.usage || activeItem?.desc }}
      </div>
    </div>
  </Teleport>
</template>
