<script lang="ts" setup>
import {ref, watch} from 'vue'

interface Props {
  orientation?: 'h' | 'v'
  modelValue?: number
  defaultSize?: number
  storageKey?: string
  min?: number
  max?: number
  /**
   * 停靠在右侧/下侧的边栏拖动: 手把位于面板左侧/上侧边界,
   * 鼠标向右/下移动对应面板变窄/变矮, 需取反向增量, 否则拖动方向与鼠标相反。
   */
  reverse?: boolean
}

const props = withDefaults(defineProps<Props>(), {
  orientation: 'h',
  defaultSize: 400,
  min: 60,
  max: 1200,
  reverse: false
})
const emit = defineEmits<{'update:modelValue': [v: number]}>()

const size = ref<number>(props.modelValue ?? load())
const dragging = ref(false)

function load(): number {
  if (props.modelValue !== undefined) return props.modelValue
  if (typeof localStorage === 'undefined') return props.defaultSize
  const v = Number(localStorage.getItem('tl.resize.' + (props.storageKey || '')))
  if (!Number.isFinite(v) || v < props.min || v > props.max) return props.defaultSize
  return v
}

function persist(v: number) {
  if (props.storageKey && typeof localStorage !== 'undefined') {
    localStorage.setItem('tl.resize.' + props.storageKey, String(v))
  }
}

watch(
  () => props.modelValue,
  (v) => {
    if (v !== undefined && v !== size.value) size.value = v
  }
)

function onDown(ev: PointerEvent) {
  dragging.value = true
  ev.preventDefault()
  const start = props.orientation === 'h' ? ev.clientX : ev.clientY
  const startSize = size.value
  window.addEventListener('pointermove', onMove)
  window.addEventListener('pointerup', onUp, {once: true})
  function onMove(e: PointerEvent) {
    const cur = props.orientation === 'h' ? e.clientX : e.clientY
    const delta = cur - start
    // 默认: 水平面板向右增宽, 垂直面板向下增高; reverse 时取反(右侧/下侧停靠)
    let ns = startSize + delta * (props.orientation === 'h' ? 1 : -1) * (props.reverse ? -1 : 1)
    ns = Math.max(props.min, Math.min(props.max, ns))
    size.value = ns
    emit('update:modelValue', ns)
  }
  function onUp() {
    dragging.value = false
    window.removeEventListener('pointermove', onMove)
    persist(size.value)
  }
}

defineExpose({size})
</script>

<template>
  <div
    class="splitter"
    :class="[
      orientation === 'h' ? 'w-1 cursor-col-resize' : 'h-1 cursor-row-resize',
      dragging ? 'bg-primary' : 'bg-line hover:bg-primary/60'
    ]"
    @pointerdown="onDown"
  />
</template>

<style scoped>
.splitter {
  flex-shrink: 0;
  transition: background 0.15s ease;
}
</style>