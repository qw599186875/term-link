<script lang="ts" setup>
// 监控通用数据表: 搜索 + 置顶 + 列宽拖拽 + 列顺序拖拽 + 列排序(偏好 localStorage 持久化)。
import {computed, onBeforeUnmount, reactive, ref, watch} from 'vue'
import {ChevronDown, ChevronUp, GripVertical, Pin, Search} from 'lucide-vue-next'

export interface MonitorColumn {
  key: string
  label: string
  width?: number
  minWidth?: number
  align?: 'left' | 'right' | 'center'
  sortable?: boolean
  /** 单元格默认展示文本(也用于搜索与排序参考) */
  text?: (row: any) => string
  sortVal?: (row: any) => string | number
}

const props = withDefaults(defineProps<{
  tableId: string
  columns: MonitorColumn[]
  rows: any[]
  rowKey: (row: any) => string
  pins?: string[]
  searchPlaceholder?: string
  loading?: boolean
  emptyText?: string
  pinTitle?: string
  showPin?: boolean
  maxHeight?: string
}>(), {pins: () => [], showPin: true, maxHeight: ''})

const emit = defineEmits<{
  'toggle-pin': [key: string]
  'row-click': [row: any]
}>()

const kw = ref('')
const sortKey = ref('')
const sortAsc = ref(true)
const storageKey = computed(() => 'tl.mon.table.' + props.tableId)
const widthMap = reactive<Record<string, number>>({})
const order = ref<string[]>([])

function loadPrefs() {
  let saved: any = {}
  try { saved = JSON.parse(localStorage.getItem(storageKey.value) || '{}') || {} } catch { saved = {} }
  for (const c of props.columns) {
    const w = Number(saved.widths?.[c.key])
    widthMap[c.key] = Number.isFinite(w) && w >= 40 ? Math.min(800, w) : (c.width || 120)
  }
  const all = props.columns.map((c) => c.key)
  const savedOrder = Array.isArray(saved.order) ? saved.order.filter((k: string) => all.includes(k)) : []
  order.value = [...savedOrder, ...all.filter((k) => !savedOrder.includes(k))]
  sortKey.value = typeof saved.sortKey === 'string' && all.includes(saved.sortKey) ? saved.sortKey : ''
  sortAsc.value = saved.sortAsc !== false
}
function savePrefs() {
  try {
    localStorage.setItem(storageKey.value, JSON.stringify({
      widths: {...widthMap}, order: order.value, sortKey: sortKey.value, sortAsc: sortAsc.value
    }))
  } catch { /* ignore */ }
}
loadPrefs()
watch(() => props.columns.map((c) => c.key).join(','), () => {
  const prev = new Set(order.value)
  const keys = props.columns.map((c) => c.key)
  order.value = [...order.value.filter((k) => keys.includes(k)), ...keys.filter((k) => !prev.has(k))]
  for (const c of props.columns) if (!widthMap[c.key]) widthMap[c.key] = c.width || 120
})

const colMap = computed(() => new Map(props.columns.map((c) => [c.key, c])))
const orderedCols = computed(() => order.value.map((k) => colMap.value.get(k)).filter(Boolean) as MonitorColumn[])

function cellText(c: MonitorColumn, row: any): string {
  if (c.text) {
    try { return c.text(row) ?? '' } catch { return '' }
  }
  const v = row?.[c.key]
  if (v === null || v === undefined) return ''
  if (typeof v === 'boolean') return v ? '是' : '否'
  if (Array.isArray(v)) return v.join(', ')
  return String(v)
}

const pinSet = computed(() => new Set(props.pins || []))
const filtered = computed(() => {
  const q = kw.value.trim().toLowerCase()
  let list = props.rows
  if (q) {
    list = list.filter((r) =>
      props.columns.some((c) => cellText(c, r).toLowerCase().includes(q)) ||
      props.rowKey(r).toLowerCase().includes(q))
  }
  const c = colMap.value.get(sortKey.value)
  if (c) {
    const val = (r: any) => c.sortVal ? c.sortVal(r) : cellText(c, r)
    list = [...list].sort((a, b) => {
      const av = val(a)
      const bv = val(b)
      let d = 0
      if (typeof av === 'number' && typeof bv === 'number') d = av - bv
      else d = String(av).localeCompare(String(bv), 'zh-CN', {numeric: true})
      return sortAsc.value ? d : -d
    })
  }
  // 置顶项始终靠前, 置顶组内保持原排序
  return [...list].sort((a, b) => {
    const pa = pinSet.value.has(props.rowKey(a))
    const pb = pinSet.value.has(props.rowKey(b))
    return pa === pb ? 0 : (pa ? -1 : 1)
  })
})

function toggleSort(c: MonitorColumn) {
  if (c.sortable === false) return
  if (sortKey.value === c.key) {
    if (sortAsc.value) sortAsc.value = false
    else { sortKey.value = ''; sortAsc.value = true }
  } else {
    sortKey.value = c.key
    sortAsc.value = true
  }
  savePrefs()
}

/* ---- 列宽拖拽 ---- */
function dragWidth(c: MonitorColumn, ev: PointerEvent) {
  ev.preventDefault()
  ev.stopPropagation()
  const startX = ev.clientX
  const startW = widthMap[c.key] || c.width || 120
  const onMove = (e: PointerEvent) => {
    widthMap[c.key] = Math.max(c.minWidth || 48, Math.min(800, startW + e.clientX - startX))
  }
  const onUp = () => {
    window.removeEventListener('pointermove', onMove)
    savePrefs()
  }
  window.addEventListener('pointermove', onMove)
  window.addEventListener('pointerup', onUp, {once: true})
}

/* ---- 列顺序拖拽(指针事件, 兼容 WebView2) ---- */
const headerEls = ref<HTMLElement[]>([])
const dragKey = ref('')
const dragOverKey = ref('')
function startColDrag(c: MonitorColumn, ev: PointerEvent) {
  if (ev.button !== 0) return
  dragKey.value = c.key
  dragOverKey.value = c.key
  ev.preventDefault()
  const onMove = (e: PointerEvent) => {
    let target = ''
    for (const el of headerEls.value) {
      if (!el) continue
      const r = el.getBoundingClientRect()
      if (e.clientX >= r.left && e.clientX <= r.right) { target = el.dataset.colkey || ''; break }
    }
    if (!target) return
    dragOverKey.value = target
    if (target === dragKey.value) return
    const arr = [...order.value]
    const from = arr.indexOf(dragKey.value)
    const to = arr.indexOf(target)
    if (from < 0 || to < 0) return
    arr.splice(from, 1)
    arr.splice(to, 0, dragKey.value)
    order.value = arr
  }
  const onUp = () => {
    dragKey.value = ''
    dragOverKey.value = ''
    savePrefs()
    window.removeEventListener('pointermove', onMove)
  }
  window.addEventListener('pointermove', onMove)
  window.addEventListener('pointerup', onUp, {once: true})
}
onBeforeUnmount(() => { dragKey.value = '' })

function sortIcon(c: MonitorColumn) {
  if (sortKey.value !== c.key) return ''
  return sortAsc.value ? '↑' : '↓'
}
function togglePin(row: any) {
  const k = props.rowKey(row)
  if (k) emit('toggle-pin', k)
}
</script>

<template>
  <div class="flex min-h-0 flex-col">
    <!-- 搜索/统计 -->
    <div class="mb-1.5 flex flex-wrap items-center gap-2">
      <div class="relative">
        <Search :size="11" class="pointer-events-none absolute left-1.5 top-1/2 -translate-y-1/2 text-text-dim"/>
        <input
          v-model="kw"
          class="w-56 rounded border border-line bg-canvas py-0.5 pl-6 pr-2 text-[11px] text-text-main outline-none placeholder:text-text-dim focus:border-primary/50"
          style="height: 22px"
          :placeholder="searchPlaceholder || '搜索…'"
        >
      </div>
      <span class="text-[10px] text-text-dim">共 {{ filtered.length }} 条</span>
      <span v-if="pins?.length" class="text-[10px] text-primary">置顶 {{ pins.length }} 项</span>
      <span v-if="loading" class="flex items-center gap-1 text-[10px] text-text-dim">
        <span class="h-1.5 w-1.5 animate-pulse rounded-full bg-primary"/> 采集中
      </span>
      <span class="ml-auto text-[10px] text-text-dim">拖动表头可调整列顺序 · 拖动列边缘调整宽度 · 点击表头排序</span>
    </div>

    <!-- 表头 -->
    <div class="flex items-center rounded border border-line bg-raised/60 py-1 text-[10px] text-text-dim select-none">
      <span v-if="showPin" class="w-5 shrink-0"/>
      <div
        v-for="c in orderedCols"
        :key="c.key"
        :ref="(el) => { if (el) headerEls[orderedCols.indexOf(c)] = el as HTMLElement }"
        :data-colkey="c.key"
        class="group/head relative flex shrink-0 items-center gap-1 px-2"
        :class="[
          c.align === 'right' ? 'justify-end' : c.align === 'center' ? 'justify-center' : '',
          dragKey === c.key ? 'opacity-50' : '',
          dragOverKey === c.key && dragKey && dragKey !== c.key ? 'bg-primary/10' : ''
        ]"
        :style="{width: (widthMap[c.key] || c.width || 120) + 'px'}"
        :title="c.sortable === false ? '拖动调整列顺序' : '点击排序 · 拖动调整列顺序'"
      >
        <span
          class="shrink-0 cursor-grab text-text-dim/50 opacity-0 group-hover/head:opacity-100"
          title="拖动调整列顺序"
          @pointerdown.stop="startColDrag(c, $event)"
        ><GripVertical :size="10"/></span>
        <span
          class="min-w-0 flex-1 truncate"
          :class="c.sortable === false ? '' : 'cursor-pointer hover:text-text-main'"
          @click="toggleSort(c)"
        >{{ c.label }} {{ sortIcon(c) }}</span>
        <span
          class="absolute right-0 top-0 h-full w-1 cursor-col-resize border-r border-line/40 group-hover/head:border-primary"
          @pointerdown.stop="dragWidth(c, $event)"
          @click.stop
        />
      </div>
    </div>

    <!-- 数据 -->
    <div class="min-h-0 flex-1 overflow-auto" :style="maxHeight ? {maxHeight: maxHeight} : undefined">
      <div
        v-for="row in filtered"
        :key="rowKey(row)"
        class="flex items-center border-b border-line/30 py-[3px] text-[11px] hover:bg-white/5"
        :class="pinSet.has(rowKey(row)) ? 'bg-primary/5' : ''"
        @click="emit('row-click', row)"
      >
        <button
          v-if="showPin"
          class="flex w-5 shrink-0 items-center justify-center rounded text-text-dim hover:text-primary"
          :class="pinSet.has(rowKey(row)) ? 'text-primary' : ''"
          :title="pinSet.has(rowKey(row)) ? '取消置顶' : (pinTitle || '置顶')"
          @click.stop="togglePin(row)"
        ><Pin :size="10" :fill="pinSet.has(rowKey(row)) ? 'currentColor' : 'none'"/></button>
        <div
          v-for="c in orderedCols"
          :key="c.key"
          class="min-w-0 shrink-0 truncate px-2"
          :class="c.align === 'right' ? 'text-right' : c.align === 'center' ? 'text-center' : 'text-left'"
          :style="{width: (widthMap[c.key] || c.width || 120) + 'px'}"
          :title="cellText(c, row)"
        >
          <slot :name="'cell-' + c.key" :row="row" :value="cellText(c, row)">
            <span class="text-text-2">{{ cellText(c, row) || '-' }}</span>
          </slot>
        </div>
      </div>
      <div v-if="!filtered.length" class="py-8 text-center text-xs text-text-dim">
        {{ rows.length ? '未找到匹配项' : (emptyText || '暂无数据') }}
      </div>
    </div>
  </div>
</template>
