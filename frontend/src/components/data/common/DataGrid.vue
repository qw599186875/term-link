<script lang="ts">
export interface GridCell {
  value: string
  isNull?: boolean
  isBinary?: boolean
  truncated?: boolean
}

export interface GridColumn {
  name: string
  dataType?: string
  isPrimaryKey?: boolean
  autoIncrement?: boolean
  editable?: boolean
  nullable?: boolean
}

export type GridRowState = 'clean' | 'inserted' | 'updated' | 'deleted'

export interface GridRow {
  cells: GridCell[]
  state?: GridRowState
}
</script>

<script lang="ts" setup>
// 通用数据网格: 结果集展示/表数据浏览与行内编辑(双击编辑, 回车/失焦提交, Esc 取消)。
// 右键菜单支持复制单元格/整行、查看完整内容、设为 NULL(可编辑列)。
import {nextTick, ref} from 'vue'
import {useMessage} from 'naive-ui'
import {ArrowDown, ArrowUp, KeyRound} from 'lucide-vue-next'
import ContextMenu, {type MenuItem} from '@/components/common/ContextMenu.vue'
import ModalFrame from '@/components/common/ModalFrame.vue'
import {ClipboardSetText} from '@/bridge'

const props = withDefaults(defineProps<{
  columns: GridColumn[]
  rows: GridRow[]
  /** 表格数据编辑模式(列级 editable 亦需为 true) */
  editable?: boolean
  selectable?: boolean
  selectedRow?: number
  rowNumberOffset?: number
  emptyText?: string
  /** 是否允许点击表头排序(排序由父组件重新请求数据) */
  sortable?: boolean
  sortBy?: string
  sortDir?: 'asc' | 'desc'
}>(), {
  editable: false,
  selectable: true,
  selectedRow: -1,
  rowNumberOffset: 0,
  emptyText: '无数据',
  sortable: false,
  sortBy: '',
  sortDir: 'asc'
})

const emit = defineEmits<{
  'update:selectedRow': [index: number]
  'cell-change': [payload: {row: number; col: number; value: string; isNull: boolean}]
  'sort-change': [payload: {column: string; dir: 'asc' | 'desc'}]
}>()

const message = useMessage()
const menu = ref<InstanceType<typeof ContextMenu> | null>(null)
const editing = ref<{row: number; col: number} | null>(null)
const editValue = ref('')
const editInput = ref<HTMLInputElement | null>(null)

const detailOpen = ref(false)
const detail = ref({title: '', text: ''})

function isEditing(rowIdx: number, colIdx: number): boolean {
  return editing.value?.row === rowIdx && editing.value?.col === colIdx
}

function cellEditable(rowIdx: number, colIdx: number): boolean {
  if (!props.editable) return false
  const row = props.rows[rowIdx]
  const col = props.columns[colIdx]
  if (!row || !col) return false
  if (row.state === 'deleted') return false
  return col.editable !== false
}

function startEdit(rowIdx: number, colIdx: number) {
  if (!cellEditable(rowIdx, colIdx)) return
  const cell = props.rows[rowIdx]?.cells[colIdx]
  editing.value = {row: rowIdx, col: colIdx}
  editValue.value = cell && !cell.isNull ? cell.value : ''
  void nextTick(() => {
    editInput.value?.focus()
    editInput.value?.select()
  })
}

function commitEdit() {
  const cur = editing.value
  if (!cur) return
  editing.value = null
  const cell = props.rows[cur.row]?.cells[cur.col]
  const next = editValue.value
  if (cell && !cell.isNull && cell.value === next) return
  emit('cell-change', {row: cur.row, col: cur.col, value: next, isNull: false})
}

function cancelEdit() {
  editing.value = null
}

function cellText(cell?: GridCell): string {
  if (!cell || cell.isNull) return 'NULL'
  if (cell.isBinary) return `[二进制 base64] ${cell.value}`
  return cell.value
}

function cellTitle(cell?: GridCell): string {
  if (!cell || cell.isNull) return 'NULL'
  const t = cell.isBinary ? `base64: ${cell.value}` : cell.value
  return t.length > 400 ? t.slice(0, 400) + '…' : t
}

function rowText(rowIdx: number): string {
  const row = props.rows[rowIdx]
  if (!row) return ''
  return row.cells.map((c) => (c && !c.isNull ? c.value : 'NULL')).join('\t')
}

async function copyText(text: string) {
  try {
    await ClipboardSetText(text)
    message.success('已复制')
  } catch (e) {
    message.error(String(e))
  }
}

function openDetail(rowIdx: number, colIdx: number) {
  const col = props.columns[colIdx]
  const cell = props.rows[rowIdx]?.cells[colIdx]
  detail.value = {
    title: `${col?.name || '内容'}${col?.dataType ? ' · ' + col.dataType : ''}`,
    text: cellText(cell)
  }
  detailOpen.value = true
}

function onContext(ev: MouseEvent, rowIdx: number, colIdx: number) {
  const cell = props.rows[rowIdx]?.cells[colIdx]
  const items: MenuItem[] = [
    {label: '复制单元格', onClick: () => void copyText(cellText(cell))},
    {label: '复制整行', onClick: () => void copyText(rowText(rowIdx))},
    {label: '查看完整内容', onClick: () => openDetail(rowIdx, colIdx)}
  ]
  if (cellEditable(rowIdx, colIdx)) {
    items.push({divider: true})
    items.push({
      label: '设为 NULL',
      onClick: () => emit('cell-change', {row: rowIdx, col: colIdx, value: '', isNull: true})
    })
  }
  menu.value?.show(ev, items)
}

function onSort(colName: string) {
  if (!props.sortable) return
  const nextDir: 'asc' | 'desc' = props.sortBy === colName && props.sortDir === 'asc' ? 'desc' : 'asc'
  emit('sort-change', {column: colName, dir: nextDir})
}

function stateBorder(state?: string): string {
  switch (state) {
    case 'inserted':
      return 'border-l-2 border-l-success'
    case 'updated':
      return 'border-l-2 border-l-warn'
    case 'deleted':
      return 'border-l-2 border-l-danger'
    default:
      return 'border-l-2 border-l-transparent'
  }
}

function rowClass(row: GridRow, idx: number): string {
  if (row.state === 'inserted') return 'bg-success/10'
  if (row.state === 'updated') return 'bg-warn/10'
  if (row.state === 'deleted') return 'bg-danger/10 opacity-60'
  if (props.selectedRow === idx) return 'bg-primary/10'
  return 'hover:bg-white/[0.03]'
}
</script>

<template>
  <div class="flex h-full min-h-0 flex-1 flex-col overflow-hidden bg-panel">
    <div class="min-h-0 flex-1 overflow-auto">
      <table class="w-max min-w-full border-collapse text-[11px]">
        <thead>
          <tr>
            <th class="sticky top-0 z-10 w-9 border-b border-line bg-raised px-2 py-1 text-right font-normal text-text-dim">#</th>
            <th
              v-for="(col, ci) in props.columns"
              :key="ci"
              class="sticky top-0 z-10 border-b border-line bg-raised px-2 py-1 text-left font-semibold whitespace-nowrap text-text-sub"
              :class="props.sortable ? 'cursor-pointer select-none hover:bg-white/5' : ''"
              :title="(col.dataType ? `${col.name} · ${col.dataType}` : col.name) + (props.sortable ? ' (点击排序)' : '')"
              @click="onSort(col.name)"
            >
              <span class="flex items-center gap-1">
                <KeyRound v-if="col.isPrimaryKey" :size="10" class="shrink-0 text-warn"/>
                <span class="max-w-[240px] truncate text-text-main">{{ col.name }}</span>
                <span v-if="col.dataType" class="text-[10px] font-normal text-text-dim">{{ col.dataType }}</span>
                <span v-if="col.autoIncrement" class="rounded bg-primary/15 px-1 text-[9px] font-normal text-primary" title="自动生成列(只读)">自增</span>
                <ArrowUp v-if="props.sortBy === col.name && props.sortDir === 'asc'" :size="10" class="shrink-0 text-primary"/>
                <ArrowDown v-else-if="props.sortBy === col.name && props.sortDir === 'desc'" :size="10" class="shrink-0 text-primary"/>
              </span>
            </th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="!props.rows.length">
            <td :colspan="props.columns.length + 1" class="py-8 text-center text-[12px] text-text-dim">{{ props.emptyText }}</td>
          </tr>
          <tr
            v-for="(row, ri) in props.rows"
            :key="ri"
            class="transition-colors"
            :class="rowClass(row, ri)"
            @click="props.selectable && emit('update:selectedRow', ri)"
          >
            <td class="border-b border-line/40 px-2 py-0.5 text-right align-top text-text-dim tabular-nums" :class="stateBorder(row.state)">
              {{ props.rowNumberOffset + ri + 1 }}
              <span v-if="row.state === 'inserted'" class="ml-0.5 text-success">＋</span>
              <span v-else-if="row.state === 'updated'" class="ml-0.5 text-warn">✎</span>
              <span v-else-if="row.state === 'deleted'" class="ml-0.5 text-danger">×</span>
            </td>
            <td
              v-for="(col, ci) in props.columns"
              :key="ci"
              class="border-b border-line/40 px-2 py-0.5 align-top whitespace-nowrap"
              @contextmenu.prevent="onContext($event, ri, ci)"
              @dblclick="startEdit(ri, ci)"
            >
              <input
                v-if="isEditing(ri, ci)"
                ref="editInput"
                v-model="editValue"
                class="h-5 w-full min-w-[96px] rounded border border-primary/60 bg-canvas px-1 text-[11px] text-text-main outline-none"
                @click.stop
                @keydown.enter.prevent="commitEdit"
                @keydown.esc.prevent="cancelEdit"
                @blur="commitEdit"
              />
              <span
                v-else
                class="block max-w-[360px] truncate"
                :class="[
                  !row.cells[ci] || row.cells[ci].isNull
                    ? 'italic text-text-dim'
                    : row.cells[ci].isBinary
                      ? 'font-mono text-warn'
                      : 'text-text-main',
                  row.state === 'deleted' ? 'line-through' : ''
                ]"
                :title="cellTitle(row.cells[ci])"
              >{{ cellText(row.cells[ci]) }}<span v-if="row.cells[ci]?.truncated" class="text-text-dim">…</span></span>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <ContextMenu ref="menu"/>

    <ModalFrame v-model:show="detailOpen" :title="detail.title" :width="640" max-height="72vh">
      <pre class="max-h-[52vh] overflow-auto whitespace-pre-wrap break-all rounded border border-line bg-canvas p-2 font-mono text-[11px] leading-4 text-text-main select-text">{{ detail.text }}</pre>
      <template #footer>
        <button
          type="button"
          class="rounded border border-line px-3 py-1 text-[12px] text-text-sub hover:border-primary/50 hover:text-primary"
          @click="copyText(detail.text)"
        >复制内容</button>
        <button
          type="button"
          class="rounded border border-primary/50 bg-primary/10 px-3 py-1 text-[12px] text-primary hover:bg-primary/20"
          @click="detailOpen = false"
        >关闭</button>
      </template>
    </ModalFrame>
  </div>
</template>
