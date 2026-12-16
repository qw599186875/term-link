<script lang="ts" setup>
// 数据库(SQL)工作台: 连接生命周期 + 顶栏库/模式选择 + 左侧懒加载对象树 + 右侧多标签(SQL 查询/表数据/对象详情)。
// 所有标签常驻挂载(v-show 切换), 关闭标签或卸载时断开后端连接; 未保存更改在关闭/断连前二次确认。
import {computed, nextTick, onBeforeUnmount, onMounted, reactive, ref} from 'vue'
import {NButton, NSelect, useMessage} from 'naive-ui'
import type {SelectOption} from 'naive-ui'
import type {Component} from 'vue'
import {
  CalendarClock, Code2, Database, Eye, FileText, Info, Layers, Plug, RefreshCw, SquareFunction,
  Table2, Unplug, Workflow, X, Zap
} from 'lucide-vue-next'
import ResizableSplit from '@/components/common/ResizableSplit.vue'
import DataTree, {type DataTreeNode} from '@/components/data/common/DataTree.vue'
import ConfirmDialog from '@/components/data/common/ConfirmDialog.vue'
import SqlQueryPanel from '@/components/data/sql/SqlQueryPanel.vue'
import SqlTableDataPanel from '@/components/data/sql/SqlTableDataPanel.vue'
import SqlObjectDetailPanel from '@/components/data/sql/SqlObjectDetailPanel.vue'
import type {MenuItem} from '@/components/common/ContextMenu.vue'
import {SqlConnect, SqlDisconnect, SqlListDatabases, SqlListObjects, SqlListSchemas} from '@/bridge'
import {model} from '@/bridge/models'
import {useSessionStore} from '@/stores/session'
import {useTabStore, type TabPane} from '@/stores/tab'
import {protocolMeta} from '@/utils/protocol'

const props = defineProps<{pane: TabPane; active: boolean}>()

const sessionStore = useSessionStore()
const tabStore = useTabStore()
const message = useMessage()

type ConnStatus = 'disconnected' | 'connecting' | 'connected' | 'error'

const connId = props.pane.connectionId || `sql-${props.pane.id}`
if (!props.pane.connectionId) tabStore.patchPane(props.pane.id, {connectionId: connId})

const session = computed(() => sessionStore.sessionById(props.pane.sessionId || ''))
const protocol = computed(() => props.pane.protocol || session.value?.protocol || 'mysql')
const meta = computed(() => protocolMeta(protocol.value))
const host = computed(() => session.value?.host || '')
const port = computed(() => session.value?.port || meta.value.defaultPort)

const status = ref<ConnStatus>('disconnected')
const errorText = ref('')

interface WorkTab {
  key: string
  kind: 'query' | 'table' | 'object'
  title: string
  database?: string
  schema?: string
  objectType?: string
  name?: string
}

const queryTab: WorkTab = {key: 'query', kind: 'query', title: 'SQL 查询'}
const tabs = ref<WorkTab[]>([{...queryTab}])
const activeKey = ref('query')
const tabDirty = reactive<Record<string, boolean>>({})
const closeTabOpen = ref(false)
let pendingCloseKey = ''

function errText(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
}

function setStatus(s: ConnStatus) {
  status.value = s
  tabStore.patchPane(props.pane.id, {status: s})
}

/* ---------------- 目录/选择器 ---------------- */

const roots = ref<DataTreeNode[]>([])
const loadingRoots = ref(false)
const refreshing = ref(false)
const reloadKey = ref(0)
const dbOptions = ref<SelectOption[]>([])
const schemaOptions = ref<SelectOption[]>([])
const curDb = ref('')
const curSchema = ref('')

const effectiveDb = computed(() => (protocol.value === 'oracle' ? '' : curDb.value))
const effectiveSchema = computed(() => (protocol.value === 'mysql' ? curDb.value : curSchema.value))

function defaultDb(): string {
  const e = session.value?.extra || {}
  return e.database || ''
}

function defaultSchema(): string {
  const e = session.value?.extra || {}
  if (e.schema) return e.schema
  if (protocol.value === 'oracle') return (session.value?.username || '').toUpperCase()
  return ''
}

async function loadSchemasFor(db: string, preferred: string) {
  if (protocol.value === 'mysql') {
    schemaOptions.value = []
    curSchema.value = ''
    return
  }
  const list = (await SqlListSchemas(connId, db)) || []
  schemaOptions.value = list.map((s) => ({label: s.name, value: s.name}))
  const names = schemaOptions.value.map((o) => String(o.value))
  const want = (preferred || '').toLowerCase()
  let target = want ? names.find((n) => n.toLowerCase() === want) || '' : ''
  if (!target) {
    const def = protocol.value === 'postgresql' ? 'public' : protocol.value === 'sqlserver' ? 'dbo' : ''
    target = def ? names.find((n) => n.toLowerCase() === def) || '' : ''
  }
  curSchema.value = target || names[0] || ''
}

async function initCatalog() {
  loadingRoots.value = true
  try {
    if (protocol.value === 'oracle') {
      await loadSchemasFor('', curSchema.value || defaultSchema())
      curDb.value = ''
      roots.value = schemaOptions.value.map((o) => makeSchemaNode('', String(o.value)))
      return
    }
    const dbs = (await SqlListDatabases(connId)) || []
    dbOptions.value = dbs.map((d) => ({label: d.name, value: d.name}))
    const names = dbOptions.value.map((o) => String(o.value))
    const want = curDb.value || defaultDb()
    let target = names.includes(want) ? want : names.find((n) => n.toLowerCase() === want.toLowerCase()) || ''
    if (!target) target = names[0] || ''
    curDb.value = target
    if (target) {
      try {
        await loadSchemasFor(target, curSchema.value || defaultSchema())
      } catch (e) {
        schemaOptions.value = []
        curSchema.value = ''
        message.error('加载模式列表失败: ' + errText(e))
      }
    } else {
      schemaOptions.value = []
      curSchema.value = ''
    }
    roots.value = dbOptions.value.map((o) => makeDbNode(String(o.value)))
  } catch (e) {
    message.error('加载数据库列表失败: ' + errText(e))
  } finally {
    loadingRoots.value = false
  }
}

async function onDbChange(v: string | null) {
  const name = v || ''
  if (name === curDb.value) return
  curDb.value = name
  if (protocol.value !== 'mysql' && protocol.value !== 'oracle' && name) {
    try {
      await loadSchemasFor(name, '')
    } catch (e) {
      schemaOptions.value = []
      curSchema.value = ''
      message.error('加载模式列表失败: ' + errText(e))
    }
  }
}

function onSchemaChange(v: string | null) {
  curSchema.value = v || ''
}

/* ---------------- 连接生命周期 ---------------- */

async function connect() {
  if (!props.pane.sessionId) {
    setStatus('error')
    errorText.value = '缺少会话配置, 无法连接数据库'
    return
  }
  if (status.value === 'connecting') return
  errorText.value = ''
  setStatus('connecting')
  try {
    await SqlConnect(connId, props.pane.sessionId)
    setStatus('connected')
    await initCatalog()
  } catch (e) {
    setStatus('error')
    errorText.value = errText(e)
    message.error('连接失败: ' + errorText.value)
  }
}

function resetWorkspace() {
  roots.value = []
  dbOptions.value = []
  schemaOptions.value = []
  curDb.value = ''
  curSchema.value = ''
  loadingRoots.value = false
  activeKey.value = 'query'
  tabs.value = [{...queryTab}]
  for (const k of Object.keys(tabDirty)) delete tabDirty[k]
  closeTabOpen.value = false
  pendingCloseKey = ''
}

const disconnectOpen = ref(false)
const reconnectOpen = ref(false)

function requestDisconnect() {
  if (status.value !== 'connected' && status.value !== 'error') return
  disconnectOpen.value = true
}

async function doDisconnect() {
  disconnectOpen.value = false
  try {
    await SqlDisconnect(connId)
  } catch {
    // 断开失败仅影响清理, 仍重置界面状态
  }
  resetWorkspace()
  setStatus('disconnected')
}

function requestReconnect() {
  if (status.value === 'connected') {
    reconnectOpen.value = true
    return
  }
  if (status.value === 'connecting') return
  void connect()
}

async function doReconnect() {
  reconnectOpen.value = false
  try {
    await SqlDisconnect(connId)
  } catch {
    // 忽略
  }
  resetWorkspace()
  await connect()
}

async function refreshCatalog(clearTree: boolean) {
  if (status.value !== 'connected' || refreshing.value) return
  refreshing.value = true
  try {
    await initCatalog()
    if (clearTree) reloadKey.value++
  } finally {
    refreshing.value = false
  }
}

async function onTreeRefresh() {
  // DataTree 已清理本地缓存与展开状态, 这里仅刷新根节点列表
  if (status.value !== 'connected' || refreshing.value) return
  refreshing.value = true
  try {
    await initCatalog()
  } finally {
    refreshing.value = false
  }
}

onMounted(() => {
  void connect()
})

onBeforeUnmount(() => {
  void SqlDisconnect(connId).catch(() => {})
})

/* ---------------- 对象树 ---------------- */

type SqlNodeData = {
  kind: 'database' | 'schema' | 'category' | 'object' | 'unsupported'
  database?: string
  schema?: string
  objectType?: string
  name?: string
  comment?: string
}

interface ObjectKindMeta {
  type: string
  label: string
  icon: Component
  color: string
}

const OBJECT_KINDS: ObjectKindMeta[] = [
  {type: 'table', label: '表', icon: Table2, color: 'var(--tl-info)'},
  {type: 'view', label: '视图', icon: Eye, color: 'var(--tl-accent)'},
  {type: 'function', label: '函数', icon: SquareFunction, color: 'var(--tl-violet)'},
  {type: 'procedure', label: '存储过程', icon: Workflow, color: 'var(--tl-warn)'},
  {type: 'trigger', label: '触发器', icon: Zap, color: 'var(--tl-warn)'},
  {type: 'event', label: '事件', icon: CalendarClock, color: 'var(--tl-success)'}
]

function kindMetaOf(type?: string): ObjectKindMeta {
  return OBJECT_KINDS.find((k) => k.type === type) || OBJECT_KINDS[0]
}

const SEP = '\u0001'
function keyOf(...parts: string[]): string {
  return parts.join(SEP)
}

function makeDbNode(name: string): DataTreeNode {
  return {
    key: keyOf('db', name),
    label: name,
    kind: 'database',
    icon: Database,
    iconColor: 'var(--tl-primary)',
    expandable: true,
    data: {kind: 'database', database: name} as SqlNodeData
  }
}

function makeSchemaNode(db: string, name: string): DataTreeNode {
  return {
    key: keyOf('schema', db, name),
    label: name,
    kind: 'schema',
    icon: Layers,
    iconColor: 'var(--tl-violet)',
    expandable: true,
    data: {kind: 'schema', database: db, schema: name} as SqlNodeData
  }
}

function categoryNodes(db: string, schema: string): DataTreeNode[] {
  return OBJECT_KINDS.map((k) => {
    const unsupported = k.type === 'event' && protocol.value !== 'mysql'
    return {
      key: keyOf('cat', db, schema, k.type),
      label: k.label,
      kind: 'category',
      icon: k.icon,
      iconColor: k.color,
      badge: unsupported ? '不支持' : undefined,
      expandable: true,
      data: {kind: 'category', database: db, schema, objectType: k.type} as SqlNodeData
    }
  })
}

function makeObjectNode(db: string, schema: string, o: model.SqlObject, fallbackType: string): DataTreeNode {
  const type = o.type || fallbackType
  const km = kindMetaOf(type)
  return {
    key: keyOf('obj', db, schema, type, o.name),
    label: o.name,
    kind: type,
    icon: km.icon,
    iconColor: km.color,
    expandable: false,
    tip: o.comment || o.extra || o.name,
    data: {
      kind: 'object',
      database: db,
      schema,
      objectType: type,
      name: o.name,
      comment: o.comment || ''
    } as SqlNodeData
  }
}

async function loadChildren(node: DataTreeNode): Promise<DataTreeNode[]> {
  const d = (node.data || {}) as SqlNodeData
  if (d.kind === 'database') {
    const db = d.database || ''
    if (protocol.value === 'mysql') return categoryNodes(db, db)
    const schemas = (await SqlListSchemas(connId, db)) || []
    return schemas.map((s) => makeSchemaNode(db, s.name))
  }
  if (d.kind === 'schema') {
    return categoryNodes(d.database || '', d.schema || '')
  }
  if (d.kind === 'category') {
    const res = await SqlListObjects(connId, d.database || '', d.schema || '', d.objectType || '')
    if (!res) return []
    if (!res.supported) {
      return [{
        key: node.key + SEP + 'unsupported',
        label: res.message || '当前数据库不支持该对象类型',
        kind: 'unsupported',
        icon: Info,
        iconColor: 'var(--tl-text-dim)',
        expandable: false,
        data: {kind: 'unsupported'} as SqlNodeData
      }]
    }
    return (res.objects || []).map((o) => makeObjectNode(d.database || '', d.schema || '', o, d.objectType || ''))
  }
  return []
}

/* ---------------- 右侧工作标签 ---------------- */

const dataTabs = computed(() => tabs.value.filter((t) => t.kind !== 'query'))

const treeRef = ref<InstanceType<typeof DataTree> | null>(null)
const queryPanelRef = ref<InstanceType<typeof SqlQueryPanel> | null>(null)
const treeWidth = ref(240)

function openTableTab(d: SqlNodeData) {
  if (!d.name) return
  const key = keyOf('table', d.database || '', d.schema || '', d.name)
  if (!tabs.value.some((t) => t.key === key)) {
    tabs.value.push({
      key,
      kind: 'table',
      title: d.name,
      database: d.database || '',
      schema: d.schema || '',
      objectType: d.objectType || 'table',
      name: d.name
    })
  }
  activeKey.value = key
}

function openObjectTab(d: SqlNodeData) {
  if (!d.name) return
  const key = keyOf('object', d.database || '', d.schema || '', d.objectType || '', d.name)
  if (!tabs.value.some((t) => t.key === key)) {
    tabs.value.push({
      key,
      kind: 'object',
      title: d.name,
      database: d.database || '',
      schema: d.schema || '',
      objectType: d.objectType || '',
      name: d.name
    })
  }
  activeKey.value = key
}

function quoteIdent(name: string, pr: string): string {
  if (pr === 'mysql') return '`' + name.replace(/`/g, '``') + '`'
  if (pr === 'sqlserver') return '[' + name.replace(/\]/g, ']]') + ']'
  return '"' + name.replace(/"/g, '""') + '"'
}

function qualifiedRef(pr: string, db: string, sc: string, name: string): string {
  if (pr === 'mysql') return db ? `${quoteIdent(db, pr)}.${quoteIdent(name, pr)}` : quoteIdent(name, pr)
  return sc ? `${quoteIdent(sc, pr)}.${quoteIdent(name, pr)}` : quoteIdent(name, pr)
}

async function generateQuery(d: SqlNodeData) {
  if (!d.name) return
  const pr = protocol.value
  if (d.database && pr !== 'oracle' && d.database !== curDb.value) {
    curDb.value = d.database
    if (pr !== 'mysql') {
      try {
        await loadSchemasFor(d.database, d.schema || '')
      } catch (e) {
        message.error('加载模式列表失败: ' + errText(e))
      }
    }
  }
  if (d.schema && pr !== 'mysql' && d.schema !== curSchema.value) {
    curSchema.value = d.schema
  }
  const ref = qualifiedRef(pr, d.database || '', d.schema || '', d.name || '')
  let text: string
  if (pr === 'sqlserver') text = `SELECT TOP 100 * FROM ${ref};`
  else if (pr === 'oracle') text = `SELECT * FROM ${ref} FETCH NEXT 100 ROWS ONLY;`
  else text = `SELECT * FROM ${ref} LIMIT 100;`
  activeKey.value = 'query'
  await nextTick()
  queryPanelRef.value?.setSQL(text)
}

function onActivateNode(node: DataTreeNode) {
  const d = (node.data || {}) as SqlNodeData
  if (d.kind !== 'object') return
  if (d.objectType === 'table' || d.objectType === 'view') openTableTab(d)
  else openObjectTab(d)
}

function contextItems(node: DataTreeNode): MenuItem[] {
  const d = (node.data || {}) as SqlNodeData
  if (d.kind === 'database' || d.kind === 'schema' || d.kind === 'category') {
    return [{label: '刷新', onClick: () => treeRef.value?.reload()}]
  }
  if (d.kind !== 'object') return []
  if (d.objectType === 'table' || d.objectType === 'view') {
    return [
      {label: d.objectType === 'view' ? '打开视图数据' : '打开表数据', onClick: () => openTableTab(d)},
      {label: '生成查询', onClick: () => void generateQuery(d)},
      {label: '查看结构/详情', onClick: () => openObjectTab(d)}
    ]
  }
  return [{label: '查看定义', onClick: () => openObjectTab(d)}]
}

/* ---------------- 标签关闭 ---------------- */

function requestCloseTab(t: WorkTab) {
  if (tabDirty[t.key]) {
    pendingCloseKey = t.key
    closeTabOpen.value = true
    return
  }
  closeTabNow(t.key)
}

function closeTabNow(key: string) {
  const idx = tabs.value.findIndex((t) => t.key === key)
  if (idx <= 0) return
  tabs.value.splice(idx, 1)
  delete tabDirty[key]
  if (activeKey.value === key) activeKey.value = 'query'
}

function confirmCloseTab() {
  closeTabOpen.value = false
  const k = pendingCloseKey
  pendingCloseKey = ''
  if (k) closeTabNow(k)
}

function cancelCloseTab() {
  pendingCloseKey = ''
}

const statusText = computed(() => {
  switch (status.value) {
    case 'connected':
      return '已连接'
    case 'connecting':
      return '连接中…'
    case 'error':
      return '连接失败'
    default:
      return '未连接'
  }
})

const statusDotClass = computed(() => {
  switch (status.value) {
    case 'connected':
      return 'bg-success'
    case 'connecting':
      return 'bg-warn animate-pulse'
    case 'error':
      return 'bg-danger'
    default:
      return 'bg-text-dim'
  }
})
</script>

<template>
  <div class="flex h-full min-h-0 flex-col overflow-hidden bg-panel">
    <!-- 顶栏 -->
    <div class="flex h-9 shrink-0 items-center gap-2 border-b border-line bg-raised/60 px-2 text-[11px]">
      <component :is="meta.icon" :size="14" class="shrink-0" :style="{color: meta.color}"/>
      <span class="min-w-0 max-w-[220px] truncate font-semibold text-text-main" :title="props.pane.title">{{ props.pane.title }}</span>
      <span class="shrink-0 rounded bg-raised px-1.5 py-0.5 text-[10px] text-text-dim">{{ meta.label }}</span>
      <span v-if="host" class="shrink-0 font-mono text-[10px] text-text-dim">{{ host }}:{{ port }}</span>
      <span class="flex shrink-0 items-center gap-1" :title="statusText">
        <span class="h-2 w-2 rounded-full" :class="statusDotClass"/>
        <span class="text-[10px] text-text-sub">{{ statusText }}</span>
      </span>

      <span class="mx-0.5 h-4 w-px bg-line"/>
      <span v-if="protocol !== 'oracle'" class="shrink-0 text-[10px] text-text-dim">数据库</span>
      <NSelect
        v-if="protocol !== 'oracle'"
        :value="curDb || null"
        :options="dbOptions"
        size="tiny"
        filterable
        class="w-[150px]"
        :disabled="status !== 'connected'"
        placeholder="选择数据库"
        @update:value="onDbChange"
      />
      <span v-if="protocol !== 'mysql'" class="shrink-0 text-[10px] text-text-dim">模式</span>
      <NSelect
        v-if="protocol !== 'mysql'"
        :value="curSchema || null"
        :options="schemaOptions"
        size="tiny"
        filterable
        class="w-[150px]"
        :disabled="status !== 'connected'"
        placeholder="选择模式"
        @update:value="onSchemaChange"
      />

      <div class="ml-auto flex shrink-0 items-center gap-1">
        <NButton
          size="tiny"
          :loading="refreshing || loadingRoots"
          :disabled="status !== 'connected'"
          title="刷新数据库/模式列表与对象树"
          @click="refreshCatalog(true)"
        >
          <template #icon><RefreshCw :size="11"/></template>
          刷新
        </NButton>
        <NButton
          size="tiny"
          :disabled="status === 'connecting'"
          :title="status === 'connected' ? '重新连接(将断开当前连接)' : '重新连接'"
          @click="requestReconnect"
        >
          <template #icon><Plug :size="11"/></template>
          重连
        </NButton>
        <NButton
          size="tiny"
          :disabled="status !== 'connected'"
          title="断开数据库连接"
          @click="requestDisconnect"
        >
          <template #icon><Unplug :size="11"/></template>
          断开
        </NButton>
      </div>
    </div>

    <!-- 主体 -->
    <div class="flex min-h-0 flex-1 overflow-hidden">
      <template v-if="status === 'connected'">
        <!-- 左侧对象树 -->
        <div class="min-h-0 shrink-0 overflow-hidden border-r border-line bg-panel" :style="{width: treeWidth + 'px'}">
          <DataTree
            ref="treeRef"
            :roots="roots"
            :load-children="loadChildren"
            :context-items="contextItems"
            :loading="loadingRoots"
            :reload-key="reloadKey"
            search-placeholder="搜索库/模式/对象…"
            @activate="onActivateNode"
            @refresh="onTreeRefresh"
          />
        </div>
        <ResizableSplit
          orientation="h"
          :model-value="treeWidth"
          storage-key="sql-workbench-tree"
          :min="180"
          :max="480"
          @update:model-value="(v: number) => (treeWidth = v)"
        />

        <!-- 右侧多标签 -->
        <div class="flex min-w-0 flex-1 flex-col overflow-hidden">
          <div class="flex h-8 shrink-0 items-center gap-1 overflow-x-auto border-b border-line/60 bg-raised/40 px-1.5">
            <button
              type="button"
              class="flex h-6 shrink-0 items-center gap-1 rounded px-2 text-[11px] transition"
              :class="activeKey === 'query' ? 'bg-primary/15 text-primary' : 'text-text-sub hover:bg-white/5'"
              @click="activeKey = 'query'"
            >
              <Code2 :size="11"/>
              SQL 查询
            </button>
            <div
              v-for="t in dataTabs"
              :key="t.key"
              class="flex h-6 shrink-0 items-center rounded text-[11px] transition"
              :class="activeKey === t.key ? 'bg-primary/15 text-primary' : 'text-text-sub hover:bg-white/5'"
            >
              <button
                type="button"
                class="flex h-full items-center gap-1 px-2"
                :title="`${t.kind === 'table' ? '表数据' : '对象详情'}: ${t.title}`"
                @click="activeKey = t.key"
              >
                <component :is="t.kind === 'table' ? Table2 : FileText" :size="11"/>
                <span class="max-w-[160px] truncate">{{ t.title }}</span>
                <span v-if="tabDirty[t.key]" class="h-1.5 w-1.5 rounded-full bg-warn" title="有未保存的更改"/>
              </button>
              <button
                type="button"
                class="mr-1 flex h-4 w-4 items-center justify-center rounded text-text-dim hover:bg-white/10 hover:text-danger"
                title="关闭标签"
                @click.stop="requestCloseTab(t)"
              >
                <X :size="10"/>
              </button>
            </div>
          </div>

          <div class="relative flex min-h-0 flex-1 flex-col overflow-hidden">
            <SqlQueryPanel
              v-show="activeKey === 'query'"
              ref="queryPanelRef"
              :connection-id="connId"
              :database="effectiveDb"
              :schema="effectiveSchema"
              :protocol="protocol"
              :session-id="props.pane.sessionId"
              :connected="status === 'connected'"
            />
            <template v-for="t in dataTabs" :key="t.key">
              <SqlTableDataPanel
                v-if="t.kind === 'table'"
                v-show="activeKey === t.key"
                :connection-id="connId"
                :database="t.database"
                :schema="t.schema"
                :table="t.name || ''"
                :connected="status === 'connected'"
                @dirty-change="(d: boolean) => (tabDirty[t.key] = d)"
              />
              <SqlObjectDetailPanel
                v-else
                v-show="activeKey === t.key"
                :connection-id="connId"
                :database="t.database"
                :schema="t.schema"
                :object-type="t.objectType || ''"
                :name="t.name || ''"
                :connected="status === 'connected'"
              />
            </template>
          </div>
        </div>
      </template>

      <!-- 未连接状态 -->
      <div v-else class="flex min-h-0 flex-1 flex-col items-center justify-center gap-2 px-6 text-center">
        <template v-if="status === 'connecting'">
          <RefreshCw :size="22" class="animate-spin text-primary"/>
          <span class="text-[12px] text-text-sub">正在连接数据库…</span>
          <span class="text-[11px] text-text-dim">{{ host }}:{{ port }}</span>
        </template>
        <template v-else-if="status === 'error'">
          <span class="text-[13px] font-semibold text-danger">连接失败</span>
          <span class="max-w-[560px] text-[11px] leading-4 break-all text-danger">{{ errorText }}</span>
          <NButton size="small" type="primary" @click="connect">重试连接</NButton>
        </template>
        <template v-else>
          <span class="text-[12px] text-text-sub">已断开数据库连接</span>
          <NButton size="small" type="primary" @click="connect">连接数据库</NButton>
        </template>
      </div>
    </div>

    <!-- 断开确认 -->
    <ConfirmDialog
      v-model:show="disconnectOpen"
      title="断开数据库连接"
      :message="`确认断开与「${props.pane.title}」的数据库连接？所有已打开的结果标签与未保存的更改将被丢弃。`"
      confirm-text="断开连接"
      danger
      @confirm="doDisconnect"
    />

    <!-- 重连确认 -->
    <ConfirmDialog
      v-model:show="reconnectOpen"
      title="重新连接数据库"
      message="重新连接将断开当前连接, 关闭已打开的表数据/对象标签并丢弃未保存的更改, 确认继续？"
      confirm-text="重新连接"
      danger
      @confirm="doReconnect"
    />

    <!-- 关闭标签确认 -->
    <ConfirmDialog
      v-model:show="closeTabOpen"
      title="关闭标签"
      message="该标签存在未保存的更改, 关闭后将丢弃这些更改, 确认关闭？"
      confirm-text="关闭并放弃"
      danger
      @confirm="confirmCloseTab"
      @cancel="cancelCloseTab"
    />
  </div>
</template>
