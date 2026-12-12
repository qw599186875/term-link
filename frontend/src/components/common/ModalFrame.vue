<script lang="ts" setup>
/**
 * 通用可拖动弹窗外壳: 统一的标题栏、关闭按钮与拖动行为。
 * 系统规则要求所有弹窗可移动, 新弹窗优先复用本组件, 避免各自复制拖动逻辑。
 */
import {reactive} from 'vue'
import {NModal} from 'naive-ui'

const props = withDefaults(defineProps<{
  show: boolean
  title: string
  width?: number
  /** 内容区最大高度, 超出后内部滚动。 */
  maxHeight?: string
}>(), {
  width: 480,
  maxHeight: '70vh'
})

const emit = defineEmits<{
  'update:show': [v: boolean]
}>()

const drag = reactive({active: false, x: 0, y: 0, sx: 0, sy: 0})
function startDrag(e: MouseEvent) {
  drag.active = true
  drag.sx = e.clientX - drag.x
  drag.sy = e.clientY - drag.y
  window.addEventListener('mousemove', onDrag)
  window.addEventListener('mouseup', endDrag)
}
function onDrag(e: MouseEvent) {
  if (!drag.active) return
  drag.x = e.clientX - drag.sx
  drag.y = e.clientY - drag.sy
}
function endDrag() {
  drag.active = false
  window.removeEventListener('mousemove', onDrag)
  window.removeEventListener('mouseup', endDrag)
}

function close() {
  emit('update:show', false)
}
</script>

<template>
  <n-modal
    :show="props.show"
    :mask-closable="false"
    :auto-focus="false"
    @update:show="(v: boolean) => emit('update:show', v)"
  >
    <div
      class="flex flex-col overflow-hidden rounded-lg border border-line bg-panel shadow-2xl shadow-black/50"
      :style="{width: props.width + 'px', transform: `translate(${drag.x}px, ${drag.y}px)`}"
    >
      <div
        class="flex h-9 shrink-0 cursor-move items-center gap-2 border-b border-line bg-raised px-3 select-none"
        @mousedown="startDrag"
      >
        <span class="min-w-0 truncate text-[13px] font-semibold text-text-main">{{ props.title }}</span>
        <button class="ml-auto shrink-0 text-text-dim hover:text-text-main" @click="close">✕</button>
      </div>
      <div class="min-h-0 overflow-y-auto p-3" :style="{maxHeight: props.maxHeight}">
        <slot/>
      </div>
      <div v-if="$slots.footer" class="flex items-center justify-end gap-2 border-t border-line px-3 py-2">
        <slot name="footer"/>
      </div>
    </div>
  </n-modal>
</template>
