<script lang="ts" setup>
/**
 * 监控各页签顶部统一摘要条(REQ-15):
 * 左侧显示「共 N 条 / 筛选后 M 条」与关键统计项, 右侧显示错误/更新时间与刷新按钮。
 */
import {computed} from 'vue'
import {RefreshCw} from 'lucide-vue-next'

export interface SummaryItem {
  label: string
  value: string | number
  /** 数值颜色语义类(如 text-danger) */
  cls?: string
}

const props = withDefaults(defineProps<{
  total?: number
  filtered?: number
  items?: SummaryItem[]
  loading?: boolean
  error?: string
  /** 最近更新时间(毫秒时间戳) */
  lastAt?: number
  /** 附加说明文本(如口径说明) */
  note?: string
  /** 是否显示刷新按钮 */
  refreshable?: boolean
}>(), {items: () => [], refreshable: true})

const emit = defineEmits<{refresh: []}>()

const timeText = computed(() => {
  if (!props.lastAt) return '—'
  const d = new Date(props.lastAt)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`
})
</script>

<template>
  <div class="mb-1.5 flex min-h-[24px] flex-wrap items-center gap-x-2 gap-y-0.5 rounded border border-line/70 bg-raised/50 px-2 py-1 text-[10px] text-text-dim">
    <span v-if="typeof total === 'number'" class="text-text-sub">
      共 <span class="font-semibold text-text-main">{{ total }}</span> 条
      <template v-if="typeof filtered === 'number' && filtered !== total">
        · 筛选后 <span class="font-semibold text-primary">{{ filtered }}</span> 条
      </template>
    </span>
    <template v-for="(it, i) in items" :key="i">
      <span class="h-2.5 w-px shrink-0 bg-line"/>
      <span class="shrink-0">{{ it.label }}
        <span class="ml-0.5 font-semibold" :class="it.cls || 'text-text-main'">{{ it.value }}</span>
      </span>
    </template>
    <span v-if="note" class="shrink-0 text-text-dim/80">{{ note }}</span>
    <span class="flex min-w-0 flex-1"/>
    <span v-if="error" class="max-w-[260px] truncate text-danger" :title="error">{{ error }}</span>
    <span v-if="loading" class="flex shrink-0 items-center gap-1 text-primary">
      <span class="h-1.5 w-1.5 animate-pulse rounded-full bg-primary"/> 采集中
    </span>
    <span class="shrink-0">更新于 {{ timeText }}</span>
    <button
      v-if="refreshable"
      class="flex shrink-0 items-center gap-0.5 rounded px-1 py-0.5 text-text-sub transition hover:bg-primary/10 hover:text-primary disabled:opacity-40"
      title="刷新本页数据"
      :disabled="loading"
      @click="emit('refresh')"
    ><RefreshCw :size="10" :class="loading ? 'animate-spin' : ''"/> 刷新</button>
  </div>
</template>
