<script lang="ts" setup>
/**
 * 会话编辑-可启用属性行。
 * 每个属性前带复选框: 勾选 = 保存时写入该属性并生效; 取消勾选 = 控件置灰且保存时不写入(按默认处理)。
 * 可选提供「预置常用值」下拉与「边界值」提示; 数值超出边界时实时标红提示。
 */
import {computed} from 'vue'

const props = defineProps<{
  /** 是否启用该属性 */
  enabled: boolean
  /** 属性名称 */
  label: string
  /** 说明文案(可选) */
  hint?: string
  /** 预置常用值(可选) */
  presets?: {label: string; value: string | number}[]
  /** 当前值(用于边界校验, 与 presets 配合) */
  current?: number | string
  /** 数值下限(可选) */
  min?: number
  max?: number
  /** 边界单位提示(可选) */
  unit?: string
}>()
const emit = defineEmits<{
  'update:enabled': [v: boolean]
  'pick': [v: string | number]
}>()

const hasRange = computed(() => props.min !== undefined && props.max !== undefined)
const outOfRange = computed(() => {
  if (!hasRange.value || props.current === undefined || props.current === '') return false
  const n = Number(props.current)
  if (!Number.isFinite(n)) return true
  return n < (props.min as number) || n > (props.max as number)
})

function onToggle(e: Event) {
  emit('update:enabled', (e.target as HTMLInputElement).checked)
}
function onPick(e: Event) {
  const el = e.target as HTMLSelectElement
  if (el.value === '') return
  const n = Number(el.value)
  emit('pick', Number.isFinite(n) && props.presets?.some((p) => typeof p.value === 'number') ? n : el.value)
  el.value = '' // 回到占位项, 便于再次选择同一预置
}
</script>

<template>
  <div class="rounded px-1 py-0.5" :class="enabled ? '' : 'border border-dashed border-line/50 bg-canvas/30'">
    <div class="flex flex-wrap items-center gap-1.5">
      <input
        type="checkbox"
        class="h-3 w-3 shrink-0 accent-[var(--tl-primary)]"
        :checked="enabled"
        :title="enabled ? '已启用：保存时写入该属性' : '未启用：保存时不写入该属性(按默认处理)'"
        @change="onToggle"
      />
      <span class="shrink-0 text-[11px] font-semibold" :class="enabled ? 'text-text-sub' : 'text-text-dim'">{{ label }}</span>
      <span v-if="presets?.length" class="flex shrink-0 items-center gap-1">
        <span class="text-[10px] text-text-dim">预置</span>
        <select
          class="h-5 rounded border border-line bg-canvas px-1 text-[10px] text-text-sub outline-none disabled:opacity-40"
          :disabled="!enabled"
          title="选择常用值"
          @change="onPick"
        >
          <option value="" disabled>选择…</option>
          <option v-for="p in presets" :key="String(p.value)" :value="p.value">{{ p.label }}</option>
        </select>
      </span>
      <span v-if="hasRange" class="shrink-0 text-[10px]" :class="outOfRange ? 'text-danger' : 'text-text-dim'">
        {{ outOfRange ? `超出范围 ${min}–${max}${unit || ''}` : `范围 ${min}–${max}${unit || ''}` }}
      </span>
    </div>
    <div class="mt-1" :class="enabled ? '' : 'pointer-events-none opacity-45 select-none'">
      <slot/>
    </div>
    <div v-if="hint" class="mt-0.5 text-[10px] leading-4 text-text-dim">{{ hint }}</div>
  </div>
</template>
