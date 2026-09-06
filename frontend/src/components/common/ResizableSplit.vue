<script lang="ts" setup>
import {ref, watch} from 'vue'

interface Props {
  orientation?: 'h' | 'v'
  modelValue?: number
  defaultSize?: number
  storageKey?: string
  min?: number
  max?: number
}

const props = withDefaults(defineProps<Props>(), {
  orientation: 'h',
  defaultSize: 400,
  min: 60,
  max: 1200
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
    let ns = props.orientation === 'h' ? startSize + delta : startSize - delta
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