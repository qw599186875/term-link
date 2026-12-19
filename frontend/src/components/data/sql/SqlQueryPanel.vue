<script lang="ts" setup>
// SQL 查询面板: CodeMirror SQL 编辑器 + 多结果集 + 写/DDL 二次确认 + 历史 + 导出。
import {computed, nextTick, ref, watch} from 'vue'
import {NButton, NSelect, useMessage} from 'naive-ui'
import {Clock, Download, History, Play, Sparkles, Square, X} from 'lucide-vue-next'
import SqlEditor from '@/components/data/common/SqlEditor.vue'
import SqlAIAssistDialog from '@/components/data/sql/SqlAIAssistDialog.vue'
import DataGrid, {type GridColumn, type GridRow} from '@/components/data/common/DataGrid.vue'
import ConfirmDialog from '@/components/data/common/ConfirmDialog.vue'
import ResizableSplit from '@/components/common/ResizableSplit.vue'
import {PickSaveFile, SaveTextFile, SqlCancelQuery, SqlQuery} from '@/bridge'
import {model} from '@/bridge/models'

const props = defineProps<{
  connectionId: string
  database?: string
  schema?: string
  protocol?: string
  sessionId?: string
  connected: boolean
}>()

const message = useMessage()

interface HistoryEntry {
  sql: string
  at: string
  ok: boolean
  elapsedMs: number
}

const storageKey = computed(() => `tl.sql.query.${props.sessionId || 'default'}`)
const historyKey = computed(() => `tl.sql.history.${props.sessionId || 'default'}`)

function defaultSQL(): string {
  return props.protocol === 'oracle' ? 'SELECT 1 FROM dual;' : 'SELECT 1;'
}

function loadInitialSQL(): string {
  try {
    const saved = localStorage.getItem(storageKey.value)
    if (saved !== null) return saved
  } catch {
    // ignore storage errors
  }
  return defaultSQL()
}

const sql = ref(loadInitialSQL())
const editorHeight = ref(200)
const cursor = ref({line: 1, col: 1})
const maxRows = ref(500)
const executing = ref(false)
const errorText = ref('')
const results = ref<model.SqlStatementResult[]>([])
const activeIdx = ref(0)
const elapsedMs = ref(0)

const confirmOpen = ref(false)
const confirmPreview = ref('')
const confirmBusy = ref(false)
let pendingSQL = ''

const history = ref<HistoryEntry[]>(loadHistory())
const showHistory = ref(false)

const maxRowsOptions = [100, 500, 1000, 2000, 5000].map((v) => ({label: String(v), value: v}))

function loadHistory(): HistoryEntry[] {
  try {
    const raw = localStorage.getItem(historyKey.value)
    if (!raw) return []
    const arr = JSON.parse(raw)
    if (!Array.isArray(arr)) return []
    return arr.filter((x) => x && typeof x.sql === 'string').slice(0, 50)
  } catch {
    return []
  }
}

function persistHistory() {
  try {
    localStorage.setItem(historyKey.value, JSON.stringify(history.value.slice(0, 50)))
  } catch {
    // ignore
  }
}

function pushHistory(text: string, ok: boolean, elapsed: number) {
  const entry: HistoryEntry = {sql: text, at: new Date().toISOString(), ok, elapsedMs: elapsed}
  const next = [entry, ...history.value.filter((h) => h.sql !== text)]
  history.value = next.slice(0, 50)
  persistHistory()
}

const activeResult = computed<model.SqlStatementResult | undefined>(() => results.value[activeIdx.value])

const activeColumns = computed<GridColumn[]>(() => {
  const r = activeResult.value
  if (!r || !r.columns) return []
  return r.columns.map((c) => ({name: c.name, dataType: c.dataType}))
})

const activeRows = computed<GridRow[]>(() => {
  const r = activeResult.value
  if (!r || !r.rows) return []
  return r.rows.map((cells) => ({
    cells: (cells || []).map((c) => ({value: c.value, isNull: c.isNull, isBinary: c.isBinary, truncated: c.truncated})),
    state: 'clean' as const
  }))
})

function errText(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
}

function kindLabel(kind: string): string {
  switch (kind) {
    case 'query':
      return '查询'
    case 'write':
      return '写操作'
    case 'ddl':
      return 'DDL'
    default:
      return '语句'
  }
}

function applyResult(res: model.SqlQueryResult, text: string) {
  results.value = res.results || []
  activeIdx.value = 0
  elapsedMs.value = res.elapsedMs || 0
  errorText.value = ''
  pushHistory(text, true, res.elapsedMs || 0)
}

function runSQL(text: string) {
  if (!props.connected) {
    message.warning('数据库尚未连接')
    return
  }
  if (!text.trim()) {
    message.warning('请输入 SQL')
    return
  }
  errorText.value = ''
  executing.value = true
  void (async () => {
    try {
      const req = new model.SqlQueryRequest({
        sql: text,
        database: props.database || undefined,
        maxRows: maxRows.value,
        confirmWrite: false
      })
      const res = await SqlQuery(props.connectionId, req)
      if (!res) return
      if (res.needsConfirm) {
        pendingSQL = text
        confirmPreview.value = res.preview || text
        confirmOpen.value = true
        return
      }
      applyResult(res, text)
    } catch (e) {
      errorText.value = errText(e)
      pushHistory(text, false, 0)
      message.error(errorText.value)
    } finally {
      executing.value = false
    }
  })()
}

function runAll() {
  runSQL(sql.value)
}

function runSelected() {
  const selected = editorRef.value?.getSelection() || ''
  if (!selected.trim()) {
    message.warning('请先在编辑器中选中要执行的 SQL')
    return
  }
  runSQL(selected)
}

function onEditorExecute(payload: {sql: string; selected: boolean}) {
  runSQL(payload.sql)
}

async function cancelQuery() {
  try {
    await SqlCancelQuery(props.connectionId)
    message.info('已发送取消请求')
  } catch (e) {
    message.error(errText(e))
  }
}

function confirmExecute() {
  if (!pendingSQL || confirmBusy.value) return
  confirmBusy.value = true
  executing.value = true
  const text = pendingSQL
  void (async () => {
    try {
      const req = new model.SqlQueryRequest({
        sql: text,
        database: props.database || undefined,
        maxRows: maxRows.value,
        confirmWrite: true
      })
      const res = await SqlQuery(props.connectionId, req)
      confirmOpen.value = false
      pendingSQL = ''
      if (res) applyResult(res, text)
      message.success('语句执行完成')
    } catch (e) {
      confirmOpen.value = false
      pendingSQL = ''
      errorText.value = errText(e)
      pushHistory(text, false, 0)
      message.error(errorText.value)
    } finally {
      confirmBusy.value = false
      executing.value = false
    }
  })()
}

function cancelConfirm() {
  pendingSQL = ''
  confirmPreview.value = ''
}

function csvCell(cell: model.SqlCell | undefined): string {
  if (!cell || cell.isNull) return ''
  let v = cell.isBinary ? `base64:${cell.value}` : cell.value
  if (/[",\r\n]/.test(v)) v = '"' + v.replace(/"/g, '""') + '"'
  return v
}

async function exportResult(format: 'csv' | 'json') {
  const r = activeResult.value
  if (!r || !r.columns || !r.columns.length) {
    message.warning('当前结果没有可导出的数据')
    return
  }
  const names = r.columns.map((c) => c.name)
  let content = ''
  let ext = 'csv'
  let defaultName = `query-result-${Date.now()}.csv`
  if (format === 'csv') {
    const lines = [names.map((n) => (/[",\r\n]/.test(n) ? `"${n.replace(/"/g, '""')}"` : n)).join(',')]
    for (const row of r.rows || []) {
      lines.push((row || []).map((c) => csvCell(c)).join(','))
    }
    content = lines.join('\r\n')
  } else {
    ext = 'json'
    defaultName = `query-result-${Date.now()}.json`
    const arr = (r.rows || []).map((row) => {
      const obj: Record<string, string | null> = {}
      names.forEach((n, i) => {
        const cell = row?.[i]
        obj[n] = !cell || cell.isNull ? null : (cell.isBinary ? `base64:${cell.value}` : cell.value)
      })
      return obj
    })
    content = JSON.stringify(arr, null, 2)
  }
  try {
    const path = await PickSaveFile(`导出查询结果 (${ext.toUpperCase()})`, defaultName)
    if (!path) return
    await SaveTextFile(path, content)
    message.success(`已导出到 ${path}`)
  } catch (e) {
    message.error('导出失败: ' + errText(e))
  }
}

function loadHistoryItem(h: HistoryEntry) {
  sql.value = h.sql
  showHistory.value = false
}

function clearHistory() {
  history.value = []
  persistHistory()
}

function formatTime(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const p = (n: number) => String(n).padStart(2, '0')
  return `${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`
}

const editorRef = ref<InstanceType<typeof SqlEditor> | null>(null)

/* ---- AI 助手(阶段 A): 生成/优化/解释 SQL, 只插入不自动执行 ---- */
const aiOpen = ref(false)
/** 打开弹窗时的选中 SQL 快照(用于优化/解释); 无选中时子组件回退到全文。 */
const aiSelected = ref('')
/** 打开弹窗时的报错快照(作为 AI 上下文)。 */
const aiError = ref('')

function openAIAssist() {
  aiSelected.value = editorRef.value?.getSelection() || ''
  aiError.value = errorText.value
  aiOpen.value = true
}

function onAIReplace(text: string) {
  sql.value = text
  nextTick(() => editorRef.value?.focus())
}

function onAIAppend(text: string) {
  const base = sql.value.trimEnd()
  sql.value = base ? `${base}\n\n${text}` : text
  nextTick(() => editorRef.value?.focus())
}

function setSQL(text: string) {
  sql.value = text
}

function focus() {
  editorRef.value?.focus()
}

defineExpose({setSQL, focus, runAll})

watch(
  sql,
  (v) => {
    try {
      localStorage.setItem(storageKey.value, v)
    } catch {
      // ignore
    }
  }
)
</script>

<template>
  <div class="relative flex h-full min-h-0 flex-col overflow-hidden bg-panel">
    <!-- 工具栏 -->
    <div class="flex h-8 shrink-0 items-center gap-1.5 border-b border-line/60 bg-raised/60 px-2">
      <NButton size="tiny" type="primary" :loading="executing" :disabled="!props.connected" title="执行全部 SQL (Ctrl+Enter)" @click="runAll">
        <template #icon><Play :size="11"/></template>
        执行
      </NButton>
      <NButton size="tiny" :disabled="executing || !props.connected" title="执行选中语句" @click="runSelected">执行选中</NButton>
      <NButton size="tiny" :disabled="!executing" title="停止当前查询" @click="cancelQuery">
        <template #icon><Square :size="10"/></template>
        停止
      </NButton>
      <span class="mx-0.5 h-4 w-px bg-line"/>
      <span class="text-[11px] text-text-dim">最大行数</span>
      <NSelect v-model:value="maxRows" :options="maxRowsOptions" size="tiny" class="w-[74px]"/>
      <button
        type="button"
        class="flex h-6 items-center gap-1 rounded border border-primary/40 bg-primary/10 px-1.5 text-[11px] text-primary transition hover:bg-primary/20 disabled:cursor-not-allowed disabled:opacity-50"
        :disabled="!props.connected"
        title="AI 生成 / 优化 / 解释 SQL（只给建议，不自动执行）"
        @click="openAIAssist"
      >
        <Sparkles :size="11"/>
        AI 助手
      </button>
      <button
        type="button"
        class="flex h-6 items-center gap-1 rounded border border-line px-1.5 text-[11px] text-text-sub transition hover:border-primary/50 hover:text-primary"
        title="查询历史"
        @click="showHistory = !showHistory"
      >
        <History :size="11"/>
        历史
        <span v-if="history.length" class="text-[10px] text-text-dim">({{ history.length }})</span>
      </button>
      <span class="ml-auto flex items-center gap-2 text-[10px] text-text-dim">
        <span v-if="props.database">库: <span class="text-text-sub">{{ props.database }}</span></span>
        <span>Ln {{ cursor.line }}, Col {{ cursor.col }}</span>
      </span>
    </div>

    <!-- 编辑器 -->
    <div class="shrink-0 overflow-hidden" :style="{height: editorHeight + 'px'}">
      <SqlEditor
        ref="editorRef"
        v-model="sql"
        :readonly="false"
        :font-size="13"
        @execute="onEditorExecute"
        @cursor="(line: number, col: number) => (cursor = {line, col})"
      />
    </div>
    <ResizableSplit
      orientation="v"
      :model-value="editorHeight"
      storage-key="sql-editor-height"
      :min="90"
      :max="520"
      reverse
      @update:model-value="(v: number) => (editorHeight = v)"
    />

    <!-- 结果区 -->
    <div class="flex min-h-0 flex-1 flex-col overflow-hidden">
      <div v-if="errorText" class="m-2 flex items-start gap-2 rounded border border-danger/40 bg-danger/10 px-2 py-1.5 text-[11px] leading-4 break-all text-danger">
        <span class="min-w-0 flex-1">{{ errorText }}</span>
        <button type="button" class="shrink-0 text-danger/80 hover:text-danger" title="关闭错误提示" @click="errorText = ''">
          <X :size="12"/>
        </button>
      </div>

      <template v-if="results.length">
        <div class="flex h-7 shrink-0 items-center gap-1 overflow-x-auto border-b border-line/60 bg-raised/40 px-2">
          <button
            v-for="(r, i) in results"
            :key="i"
            type="button"
            class="flex h-5 shrink-0 items-center gap-1 rounded px-1.5 text-[11px] transition"
            :class="activeIdx === i ? 'bg-primary/15 text-primary' : 'text-text-sub hover:bg-white/5'"
            @click="activeIdx = i"
          >
            <span>{{ results.length > 1 ? `结果 ${i + 1}` : kindLabel(r.kind) }}</span>
            <span v-if="r.kind === 'query'" class="text-[10px] opacity-80">{{ r.rowCount }} 行</span>
            <span v-else class="text-[10px] opacity-80">{{ kindLabel(r.kind) }}</span>
          </button>
          <span class="ml-auto shrink-0 text-[10px] text-text-dim">耗时 {{ elapsedMs }}ms</span>
          <template v-if="activeResult && activeResult.columns && activeResult.columns.length">
            <button
              type="button"
              class="flex h-5 shrink-0 items-center gap-1 rounded border border-line px-1.5 text-[10px] text-text-sub hover:border-primary/50 hover:text-primary"
              title="导出 CSV"
              @click="exportResult('csv')"
            >
              <Download :size="10"/>CSV
            </button>
            <button
              type="button"
              class="flex h-5 shrink-0 items-center gap-1 rounded border border-line px-1.5 text-[10px] text-text-sub hover:border-primary/50 hover:text-primary"
              title="导出 JSON"
              @click="exportResult('json')"
            >
              <Download :size="10"/>JSON
            </button>
          </template>
        </div>

        <div v-if="activeResult" class="flex min-h-0 flex-1 flex-col overflow-hidden">
          <div
            v-if="activeResult.kind !== 'query' && (!activeResult.columns || !activeResult.columns.length)"
            class="m-2 rounded border border-line/60 bg-canvas/40 px-3 py-2 text-[12px] text-text-sub"
          >
            <span class="font-semibold text-text-main">{{ kindLabel(activeResult.kind) }}</span>
            · {{ activeResult.message || '执行完成' }}
            <span v-if="activeResult.affectedRows" class="ml-1 text-text-dim">(影响 {{ activeResult.affectedRows }} 行)</span>
          </div>
          <template v-else>
            <div v-if="activeResult.truncated" class="mx-2 mt-1.5 shrink-0 rounded border border-warn/40 bg-warn/10 px-2 py-1 text-[11px] text-warn">
              结果行数超过最大行数限制({{ maxRows }}), 已截断展示; 可调大最大行数后重新执行或使用 WHERE/LIMIT 缩小范围。
            </div>
            <div class="min-h-0 flex-1 overflow-hidden">
              <DataGrid :columns="activeColumns" :rows="activeRows" :selectable="true" :selected-row="-1" empty-text="查询返回 0 行"/>
            </div>
          </template>
        </div>
      </template>
      <div v-else-if="!errorText" class="flex flex-1 flex-col items-center justify-center gap-1.5 text-center">
        <Clock v-if="executing" :size="22" class="animate-pulse text-text-dim"/>
        <span v-if="executing" class="text-[12px] text-text-dim">正在执行…</span>
        <template v-else>
          <span class="text-[12px] text-text-sub">按 Ctrl+Enter 执行 SQL, 或在工具栏点击「执行」/「执行选中」</span>
          <span class="text-[11px] text-text-dim">支持多语句(分号分隔); 写操作 / DDL 执行前会弹出确认与语句预览</span>
        </template>
      </div>
    </div>

    <!-- 查询历史浮层 -->
    <div
      v-if="showHistory"
      class="absolute top-8 right-2 z-30 flex max-h-[62%] w-[540px] flex-col overflow-hidden rounded-lg border border-line bg-panel shadow-2xl shadow-black/50"
    >
      <div class="flex h-7 shrink-0 items-center gap-2 border-b border-line bg-raised px-2 text-[11px]">
        <span class="font-semibold text-text-main">查询历史</span>
        <span class="text-[10px] text-text-dim">最近 {{ history.length }} 条</span>
        <button type="button" class="ml-auto text-[10px] text-text-dim hover:text-danger" title="清空历史" @click="clearHistory">清空</button>
        <button type="button" class="text-text-dim hover:text-text-main" title="关闭" @click="showHistory = false"><X :size="12"/></button>
      </div>
      <div class="min-h-0 flex-1 overflow-auto p-1">
        <div v-if="!history.length" class="py-4 text-center text-[11px] text-text-dim">暂无查询历史</div>
        <button
          v-for="(h, i) in history"
          :key="i"
          type="button"
          class="mb-1 block w-full rounded border border-transparent px-2 py-1 text-left transition hover:border-line hover:bg-raised/60"
          @click="loadHistoryItem(h)"
        >
          <div class="flex items-center gap-1.5 text-[10px] text-text-dim">
            <span :class="h.ok ? 'text-success' : 'text-danger'">{{ h.ok ? '成功' : '失败' }}</span>
            <span>{{ formatTime(h.at) }}</span>
            <span v-if="h.ok && h.elapsedMs">· {{ h.elapsedMs }}ms</span>
          </div>
          <div class="mt-0.5 line-clamp-2 font-mono text-[11px] break-all text-text-sub">{{ h.sql }}</div>
        </button>
      </div>
    </div>

    <!-- 写/DDL 二次确认 -->
    <ConfirmDialog
      v-model:show="confirmOpen"
      title="确认执行写操作 / DDL"
      confirm-text="确认执行"
      danger
      :busy="confirmBusy"
      :width="660"
      max-height="80vh"
      @confirm="confirmExecute"
      @cancel="cancelConfirm"
    >
      <div class="text-[11px] text-text-dim">以下语句将修改数据库结构或数据, 请确认后执行:</div>
      <pre class="max-h-[46vh] overflow-auto whitespace-pre-wrap break-all rounded border border-line bg-canvas p-2 font-mono text-[11px] leading-4 text-text-main select-text">{{ confirmPreview }}</pre>
    </ConfirmDialog>

    <!-- AI 助手(生成/优化/解释, 只插入不执行) -->
    <SqlAIAssistDialog
      v-model:show="aiOpen"
      :connection-id="props.connectionId"
      :protocol="props.protocol"
      :database="props.database"
      :schema="props.schema"
      :sql="sql"
      :selected-sql="aiSelected"
      :error-text="aiError"
      :connected="props.connected"
      @replace="onAIReplace"
      @append="onAIAppend"
    />
  </div>
</template>
