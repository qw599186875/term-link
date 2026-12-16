<script lang="ts" setup>
// 表数据面板: 分页浏览 + WHERE 筛选 + 表头排序 + 行内增删改暂存 + 预览 SQL 确认提交。
// 无主键/非空唯一索引的表由后端标记只读, 界面禁用编辑并提示原因。
import {computed, onBeforeUnmount, onMounted, ref, watch} from 'vue'
import {NButton, NInput, NSelect, useMessage} from 'naive-ui'
import {Plus, RefreshCw, Save, Trash2, Undo2, X} from 'lucide-vue-next'
import DataGrid, {type GridCell, type GridColumn, type GridRow, type GridRowState} from '@/components/data/common/DataGrid.vue'
import ConfirmDialog from '@/components/data/common/ConfirmDialog.vue'
import {SqlApplyTableChanges, SqlPreviewTableChanges, SqlTableBrowse} from '@/bridge'
import {model} from '@/bridge/models'

const props = defineProps<{
  connectionId: string
  database?: string
  schema?: string
  table: string
  connected: boolean
}>()

const emit = defineEmits<{
  'dirty-change': [dirty: boolean]
}>()

interface EditRow {
  cells: GridCell[]
  /** 数据库中原始单元格快照; 新增行为 null */
  original: GridCell[] | null
  state: GridRowState
}

const message = useMessage()

const result = ref<model.SqlTableDataResult | null>(null)
const rows = ref<EditRow[]>([])
const loading = ref(false)
const errorText = ref('')

const page = ref(1)
const pageSize = ref(50)
const whereInput = ref('')
const appliedWhere = ref('')
const sortBy = ref('')
const sortDir = ref<'asc' | 'desc'>('asc')
const selectedRow = ref(-1)

const previewing = ref(false)
const saving = ref(false)
const saveOpen = ref(false)
const previewText = ref('')
const previewMsg = ref('')
let pendingChanges: model.SqlRowChange[] = []

const discardOpen = ref(false)
const discardTitle = ref('')
const discardMessage = ref('')
let pendingAfterDiscard: (() => void) | null = null

const pageSizeOptions = [50, 100, 200, 500].map((v) => ({label: `${v} 行/页`, value: v}))

function errText(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
}

function toEditCell(c?: model.SqlCell): GridCell {
  return {
    value: c?.value || '',
    isNull: Boolean(c?.isNull),
    isBinary: Boolean(c?.isBinary),
    truncated: Boolean(c?.truncated)
  }
}

function cellEqual(a?: GridCell, b?: GridCell): boolean {
  const an = Boolean(a?.isNull)
  const bn = Boolean(b?.isNull)
  if (an || bn) return an === bn
  return (a?.value || '') === (b?.value || '') && Boolean(a?.isBinary) === Boolean(b?.isBinary)
}

function cellsDiffer(orig: GridCell[] | null, cells: GridCell[]): boolean {
  if (!orig) return true
  if (orig.length !== cells.length) return true
  for (let i = 0; i < orig.length; i++) {
    if (!cellEqual(orig[i], cells[i])) return true
  }
  return false
}

const canEdit = computed(() => Boolean(result.value?.editable))

const columns = computed<GridColumn[]>(() =>
  (result.value?.columns || []).map((c) => ({
    name: c.name,
    dataType: c.dataType,
    isPrimaryKey: c.isPrimaryKey,
    autoIncrement: c.autoIncrement,
    nullable: c.nullable,
    editable: Boolean(result.value?.editable && c.editable)
  }))
)

const gridRows = computed<GridRow[]>(() => rows.value.map((r) => ({cells: r.cells, state: r.state})))

const totalPages = computed(() => {
  const total = result.value?.total || 0
  return Math.max(1, Math.ceil(total / pageSize.value))
})

const dirty = computed(() => rows.value.some((r) => r.state !== 'clean'))
const pendingRowCount = computed(() => rows.value.filter((r) => r.state !== 'clean').length)
const selectedRowModel = computed<EditRow | null>(() => rows.value[selectedRow.value] || null)
const canUndoDelete = computed(() => selectedRowModel.value?.state === 'deleted')

watch(
  dirty,
  (v) => emit('dirty-change', v),
  {immediate: true}
)

onBeforeUnmount(() => emit('dirty-change', false))

async function load(pageNo: number) {
  if (!props.connected) {
    errorText.value = '数据库尚未连接'
    return
  }
  loading.value = true
  errorText.value = ''
  try {
    const req = new model.SqlTableDataRequest({
      database: props.database || undefined,
      schema: props.schema || undefined,
      table: props.table,
      page: pageNo,
      pageSize: pageSize.value,
      where: appliedWhere.value || undefined,
      orderBy: sortBy.value || undefined,
      orderDir: sortBy.value ? sortDir.value : undefined
    })
    const res = await SqlTableBrowse(props.connectionId, req)
    if (!res) return
    result.value = res
    page.value = res.page || pageNo
    rows.value = (res.rows || []).map((raw) => {
      const original = (raw || []).map(toEditCell)
      return {
        cells: original.map((c) => ({...c})),
        original,
        state: 'clean' as const
      }
    })
    selectedRow.value = -1
  } catch (e) {
    errorText.value = errText(e)
    message.error('加载表数据失败: ' + errorText.value)
  } finally {
    loading.value = false
  }
}

onMounted(() => void load(1))

watch(
  () => props.connected,
  (v) => {
    if (v && !result.value && !loading.value) void load(1)
  }
)

function askDiscard(title: string, text: string, action: () => void) {
  discardTitle.value = title
  discardMessage.value = text
  pendingAfterDiscard = action
  discardOpen.value = true
}

function confirmDiscard() {
  const action = pendingAfterDiscard
  pendingAfterDiscard = null
  discardOpen.value = false
  if (action) action()
}

function cancelDiscard() {
  pendingAfterDiscard = null
}

/** 有未保存更改时先确认放弃, 再执行后续浏览动作。 */
function guardDirty(action: () => void) {
  if (!dirty.value) {
    action()
    return
  }
  askDiscard('有未保存的更改', '继续操作将放弃当前页暂存的增删改操作, 是否继续？', action)
}

function refreshCurrent() {
  guardDirty(() => void load(page.value))
}

function applyWhere() {
  guardDirty(() => {
    appliedWhere.value = whereInput.value.trim()
    void load(1)
  })
}

function clearWhere() {
  if (!appliedWhere.value) {
    whereInput.value = ''
    return
  }
  guardDirty(() => {
    appliedWhere.value = ''
    whereInput.value = ''
    void load(1)
  })
}

function clearSort() {
  guardDirty(() => {
    sortBy.value = ''
    sortDir.value = 'asc'
    void load(1)
  })
}

function onSortChange(payload: {column: string; dir: 'asc' | 'desc'}) {
  guardDirty(() => {
    sortBy.value = payload.column
    sortDir.value = payload.dir
    void load(1)
  })
}

function goPage(target: number) {
  const next = Math.min(Math.max(1, target), totalPages.value)
  if (next === page.value) return
  guardDirty(() => void load(next))
}

function changePageSize(v: number | null) {
  const size = Number(v) || 50
  if (size === pageSize.value) return
  guardDirty(() => {
    pageSize.value = size
    void load(1)
  })
}

function addRow() {
  if (!canEdit.value || !result.value) return
  const cols = result.value.columns || []
  const next = rows.value.slice()
  next.push({
    cells: cols.map(() => ({value: '', isNull: true, isBinary: false, truncated: false})),
    original: null,
    state: 'inserted'
  })
  rows.value = next
  selectedRow.value = next.length - 1
}

function deleteSelected() {
  const idx = selectedRow.value
  const row = rows.value[idx]
  if (!row || !canEdit.value || row.state === 'deleted') return
  const next = rows.value.slice()
  if (row.state === 'inserted') {
    next.splice(idx, 1)
    rows.value = next
    selectedRow.value = Math.min(idx, next.length - 1)
    return
  }
  next[idx] = {...row, state: 'deleted'}
  rows.value = next
}

function undoDelete() {
  const idx = selectedRow.value
  const row = rows.value[idx]
  if (!row || row.state !== 'deleted') return
  const next = rows.value.slice()
  next[idx] = {
    ...row,
    state: cellsDiffer(row.original, row.cells) ? 'updated' : 'clean'
  }
  rows.value = next
}

function onCellChange(p: {row: number; col: number; value: string; isNull: boolean}) {
  const row = rows.value[p.row]
  if (!row || row.state === 'deleted') return
  const prev = row.cells[p.col]
  const nextCell: GridCell = {
    value: p.isNull ? '' : p.value,
    isNull: p.isNull,
    isBinary: Boolean(prev?.isBinary),
    truncated: false
  }
  if (cellEqual(prev, nextCell)) return
  const nextCells = row.cells.slice()
  nextCells[p.col] = nextCell
  let nextState: GridRowState
  if (row.state === 'inserted') {
    nextState = 'inserted'
  } else {
    nextState = cellsDiffer(row.original, nextCells) ? 'updated' : 'clean'
  }
  const nextRows = rows.value.slice()
  nextRows[p.row] = {...row, cells: nextCells, state: nextState}
  rows.value = nextRows
}

function requestDiscard() {
  if (!dirty.value) return
  askDiscard('放弃未保存的更改', '将丢弃当前页所有暂存的增删改操作并重新加载, 确认放弃？', () => void load(page.value))
}

/** 按后端 SqlRowChange 约定构造待提交变更(insert/update/delete)。 */
function buildChanges(): model.SqlRowChange[] {
  const res = result.value
  if (!res || !res.editable) return []
  const cols = res.columns || []
  const keyCols = new Set((res.keyColumns || []).map((k) => k.toLowerCase()))
  const changes: model.SqlRowChange[] = []
  for (const row of rows.value) {
    if (row.state === 'clean') continue
    if (row.state === 'inserted') {
      const values: {[k: string]: model.SqlCell} = {}
      for (let i = 0; i < cols.length; i++) {
        const col = cols[i]
        const cell = row.cells[i]
        if (!col.editable || !cell || cell.isNull) continue
        values[col.name] = new model.SqlCell({value: cell.value, isNull: false})
      }
      if (Object.keys(values).length) {
        changes.push(new model.SqlRowChange({action: 'insert', values}))
      }
      continue
    }
    const original = row.original || []
    const key: {[k: string]: model.SqlCell} = {}
    for (let i = 0; i < cols.length; i++) {
      const col = cols[i]
      if (!keyCols.has(col.name.toLowerCase())) continue
      const cell = original[i]
      if (!cell || cell.isNull) continue
      key[col.name] = new model.SqlCell({value: cell.value, isNull: false, isBinary: Boolean(cell.isBinary)})
    }
    if (row.state === 'deleted') {
      if (Object.keys(key).length) {
        changes.push(new model.SqlRowChange({action: 'delete', key}))
      }
      continue
    }
    if (row.state === 'updated') {
      const values: {[k: string]: model.SqlCell} = {}
      for (let i = 0; i < cols.length; i++) {
        const col = cols[i]
        if (!col.editable) continue
        const now = row.cells[i]
        const before = original[i]
        if (cellEqual(now, before)) continue
        values[col.name] = new model.SqlCell({value: now?.value || '', isNull: Boolean(now?.isNull)})
      }
      if (Object.keys(values).length) {
        changes.push(new model.SqlRowChange({action: 'update', key, values}))
      }
    }
  }
  return changes
}

function buildRequest(changes: model.SqlRowChange[]): model.SqlTableChangeRequest {
  return new model.SqlTableChangeRequest({
    database: props.database || undefined,
    schema: props.schema || undefined,
    table: props.table,
    changes
  })
}

function requestSave() {
  if (!dirty.value || previewing.value || saving.value) return
  if (!resEditable()) {
    message.warning('当前表为只读, 无法保存更改')
    return
  }
  const changes = buildChanges()
  if (!changes.length) {
    message.warning('没有可提交的变更')
    return
  }
  previewing.value = true
  void (async () => {
    try {
      const res = await SqlPreviewTableChanges(props.connectionId, buildRequest(changes))
      pendingChanges = changes
      previewText.value = res?.preview || ''
      previewMsg.value = res?.message || `共 ${changes.length} 条变更`
      saveOpen.value = true
    } catch (e) {
      message.error('生成变更预览失败: ' + errText(e))
    } finally {
      previewing.value = false
    }
  })()
}

function resEditable(): boolean {
  return Boolean(result.value?.editable)
}

async function confirmSave() {
  if (saving.value || !pendingChanges.length) return
  saving.value = true
  const changes = pendingChanges
  try {
    const res = await SqlApplyTableChanges(props.connectionId, buildRequest(changes))
    saveOpen.value = false
    pendingChanges = []
    previewText.value = ''
    previewMsg.value = ''
    message.success(res?.message || '变更已提交')
    await load(page.value)
  } catch (e) {
    saveOpen.value = false
    message.error('保存失败: ' + errText(e))
  } finally {
    saving.value = false
  }
}

function cancelSave() {
  if (saving.value) return
  pendingChanges = []
  previewText.value = ''
  previewMsg.value = ''
}
</script>

<template>
  <div class="flex h-full min-h-0 flex-col overflow-hidden bg-panel">
    <!-- 编辑工具栏 -->
    <div class="flex shrink-0 flex-wrap items-center gap-1.5 border-b border-line/60 bg-raised/60 px-2 py-1">
      <NButton size="tiny" :loading="loading" :disabled="!props.connected" title="刷新当前页" @click="refreshCurrent">
        <template #icon><RefreshCw :size="11"/></template>
        刷新
      </NButton>
      <NButton size="tiny" :disabled="!canEdit" title="新增一行(暂存, 保存前不落库)" @click="addRow">
        <template #icon><Plus :size="11"/></template>
        新增行
      </NButton>
      <NButton
        size="tiny"
        :disabled="!canEdit || !selectedRowModel || selectedRowModel.state === 'deleted'"
        title="标记删除选中行"
        @click="deleteSelected"
      >
        <template #icon><Trash2 :size="11"/></template>
        删除选中
      </NButton>
      <NButton v-if="canUndoDelete" size="tiny" title="撤销删除标记" @click="undoDelete">
        <template #icon><Undo2 :size="11"/></template>
        撤销删除
      </NButton>
      <span class="mx-0.5 h-4 w-px bg-line"/>
      <NButton
        size="tiny"
        type="primary"
        :loading="previewing || saving"
        :disabled="!dirty || !canEdit"
        title="预览 SQL 并二次确认后提交"
        @click="requestSave"
      >
        <template #icon><Save :size="11"/></template>
        保存更改<span v-if="pendingRowCount">({{ pendingRowCount }})</span>
      </NButton>
      <NButton size="tiny" :disabled="!dirty || saving" title="放弃全部暂存更改" @click="requestDiscard">
        <template #icon><Undo2 :size="11"/></template>
        放弃修改
      </NButton>
      <span class="ml-auto flex items-center gap-2 text-[10px] text-text-dim">
        <span v-if="result">共 {{ result.total }} 行 · 耗时 {{ result.elapsedMs }}ms</span>
        <span v-if="result && !result.editable" class="text-warn">只读</span>
      </span>
    </div>

    <!-- 筛选/排序/分页 -->
    <div class="flex shrink-0 flex-wrap items-center gap-1.5 border-b border-line/60 px-2 py-1">
      <span class="text-[11px] text-text-dim">WHERE</span>
      <NInput
        v-model:value="whereInput"
        size="tiny"
        class="min-w-[160px] flex-1"
        placeholder="筛选条件, 如: id > 10 AND name LIKE 'a%'"
        @keydown.enter="applyWhere"
      />
      <NButton size="tiny" :disabled="!props.connected" title="应用筛选条件" @click="applyWhere">应用</NButton>
      <NButton v-if="appliedWhere" size="tiny" title="清除筛选条件" @click="clearWhere">清除筛选</NButton>
      <button
        v-if="sortBy"
        type="button"
        class="flex h-6 items-center gap-1 rounded border border-primary/50 bg-primary/10 px-1.5 text-[10px] text-primary hover:bg-primary/20"
        title="点击清除排序"
        @click="clearSort"
      >
        <span class="max-w-[140px] truncate">排序: {{ sortBy }} {{ sortDir === 'asc' ? '↑' : '↓' }}</span>
        <X :size="10"/>
      </button>
      <span class="mx-0.5 h-4 w-px bg-line"/>
      <NButton size="tiny" :disabled="page <= 1 || loading" @click="goPage(page - 1)">上一页</NButton>
      <span class="text-[11px] text-text-sub tabular-nums">第 {{ page }} / {{ totalPages }} 页</span>
      <NButton size="tiny" :disabled="page >= totalPages || loading" @click="goPage(page + 1)">下一页</NButton>
      <NSelect
        :value="pageSize"
        :options="pageSizeOptions"
        size="tiny"
        class="w-[96px]"
        @update:value="changePageSize"
      />
    </div>

    <div
      v-if="result && !result.editable"
      class="mx-2 mt-1.5 shrink-0 rounded border border-warn/40 bg-warn/10 px-2 py-1 text-[11px] leading-4 text-warn"
    >
      只读模式: {{ result.readonlyReason || '当前表不支持可视化编辑' }}
    </div>

    <div
      v-if="errorText"
      class="m-2 flex items-start gap-2 rounded border border-danger/40 bg-danger/10 px-2 py-1.5 text-[11px] leading-4 break-all text-danger"
    >
      <span class="min-w-0 flex-1">{{ errorText }}</span>
      <button type="button" class="shrink-0 text-danger/80 hover:text-danger" title="关闭错误提示" @click="errorText = ''">
        <X :size="12"/>
      </button>
    </div>

    <div class="relative flex min-h-0 flex-1 flex-col overflow-hidden">
      <DataGrid
        v-model:selected-row="selectedRow"
        :columns="columns"
        :rows="gridRows"
        :editable="canEdit"
        :selectable="true"
        :sortable="true"
        :sort-by="sortBy"
        :sort-dir="sortDir"
        :empty-text="loading ? '加载中…' : '该表暂无数据'"
        @cell-change="onCellChange"
        @sort-change="onSortChange"
      />
      <div
        v-if="loading"
        class="pointer-events-none absolute inset-0 flex items-center justify-center bg-panel/50 text-[12px] text-text-dim"
      >
        加载中…
      </div>
    </div>

    <div class="flex h-6 shrink-0 items-center gap-2 border-t border-line/60 px-2 text-[10px] text-text-dim">
      <span>双击单元格编辑 · 右键设为 NULL / 查看完整内容 · 点击表头排序</span>
      <span v-if="dirty" class="ml-auto text-warn">存在未保存的更改(保存前不会修改数据库)</span>
    </div>

    <!-- 放弃更改确认 -->
    <ConfirmDialog
      v-model:show="discardOpen"
      :title="discardTitle"
      :message="discardMessage"
      confirm-text="放弃更改"
      danger
      @confirm="confirmDiscard"
      @cancel="cancelDiscard"
    />

    <!-- 提交预览确认 -->
    <ConfirmDialog
      v-model:show="saveOpen"
      title="确认提交表格更改"
      confirm-text="确认执行"
      danger
      :busy="saving"
      :width="660"
      max-height="80vh"
      @confirm="confirmSave"
      @cancel="cancelSave"
    >
      <div class="text-[11px] text-text-dim">{{ previewMsg }} · 将在事务内执行, 影响行数不符时自动回滚:</div>
      <pre class="max-h-[46vh] overflow-auto whitespace-pre-wrap break-all rounded border border-line bg-canvas p-2 font-mono text-[11px] leading-4 text-text-main select-text">{{ previewText }}</pre>
    </ConfirmDialog>
  </div>
</template>
