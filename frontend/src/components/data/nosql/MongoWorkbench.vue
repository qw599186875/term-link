<script lang="ts" setup>
// MongoDB 工作台: 左侧数据库/集合/索引树, 右侧集合查询、写入、聚合与集合信息。
// 删除集合/索引/文档等破坏性操作均需二次确认; 查询与聚合为只读操作直接执行。
import {computed, reactive, ref, watch} from 'vue'
import {NButton, NInput, NRadioButton, NRadioGroup, NSwitch, useMessage} from 'naive-ui'
import {
  Braces, Copy, Database, Download, KeyRound, Layers, Play, Plus, RefreshCw, Save, Search, Trash2
} from 'lucide-vue-next'
import ResizableSplit from '@/components/common/ResizableSplit.vue'
import ModalFrame from '@/components/common/ModalFrame.vue'
import {type MenuItem} from '@/components/common/ContextMenu.vue'
import DataTree, {type DataTreeNode} from '@/components/data/common/DataTree.vue'
import DataGrid, {type GridColumn, type GridRow} from '@/components/data/common/DataGrid.vue'
import JsonCodeEditor from '@/components/data/common/JsonCodeEditor.vue'
import ConfirmDialog from '@/components/data/common/ConfirmDialog.vue'
import {
  ClipboardSetText, MongoAggregate, MongoCollectionStats, MongoCreateCollection, MongoCreateIndex, MongoDelete,
  MongoDropCollection, MongoDropIndex, MongoFind, MongoInsert, MongoListCollections, MongoListDatabases,
  MongoListIndexes, MongoReplace, MongoUpdate, PickSaveFile, SaveTextFile
} from '@/bridge'
import {model} from '@/bridge/models'

const props = defineProps<{
  connectionId: string
  connected: boolean
  active?: boolean
}>()

const message = useMessage()

function errText(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
}

/* ---------------- 二次确认通用 ---------------- */

const confirmState = reactive({show: false, title: '', message: '', confirmText: '确认', danger: false})
let confirmAction: (() => void | Promise<void>) | null = null

function askConfirm(
  opts: {title: string; message?: string; confirmText?: string; danger?: boolean},
  action: () => void | Promise<void>
) {
  confirmState.title = opts.title
  confirmState.message = opts.message || ''
  confirmState.confirmText = opts.confirmText || '确认'
  confirmState.danger = Boolean(opts.danger)
  confirmAction = action
  confirmState.show = true
}

async function runConfirm() {
  confirmState.show = false
  const fn = confirmAction
  confirmAction = null
  if (fn) await fn()
}

function cancelConfirm() {
  confirmAction = null
}

/* ---------------- 对象树 ---------------- */

type MongoNodeKind = 'database' | 'collection' | 'indexCategory' | 'index'

interface MongoNodeData {
  kind: MongoNodeKind
  database?: string
  collection?: string
  name?: string
  keys?: string
  unique?: boolean
}

const SEP = '\u0001'
function keyOf(...parts: string[]): string {
  return parts.join(SEP)
}

const roots = ref<DataTreeNode[]>([])
const loadingRoots = ref(false)
const treeRef = ref<InstanceType<typeof DataTree> | null>(null)
const treeWidth = ref(250)

function makeDbNode(name: string): DataTreeNode {
  return {
    key: keyOf('db', name),
    label: name,
    kind: 'database',
    icon: Database,
    iconColor: 'var(--tl-primary)',
    expandable: true,
    data: {kind: 'database', database: name} as MongoNodeData
  }
}

function makeCollectionNode(db: string, name: string): DataTreeNode {
  return {
    key: keyOf('coll', db, name),
    label: name,
    kind: 'collection',
    icon: Layers,
    iconColor: 'var(--tl-violet)',
    expandable: true,
    data: {kind: 'collection', database: db, collection: name} as MongoNodeData
  }
}

function makeIndexCategoryNode(db: string, coll: string): DataTreeNode {
  return {
    key: keyOf('idxcat', db, coll),
    label: '索引',
    kind: 'indexCategory',
    icon: KeyRound,
    iconColor: 'var(--tl-warn)',
    expandable: true,
    data: {kind: 'indexCategory', database: db, collection: coll} as MongoNodeData
  }
}

function makeIndexNode(db: string, coll: string, idx: model.MongoIndex): DataTreeNode {
  return {
    key: keyOf('idx', db, coll, idx.name),
    label: idx.name,
    kind: 'index',
    icon: KeyRound,
    iconColor: 'var(--tl-text-dim)',
    badge: idx.unique ? '唯一' : undefined,
    expandable: false,
    tip: idx.keys,
    data: {kind: 'index', database: db, collection: coll, name: idx.name, keys: idx.keys, unique: idx.unique} as MongoNodeData
  }
}

async function initRoots() {
  loadingRoots.value = true
  try {
    const dbs = (await MongoListDatabases(props.connectionId)) || []
    roots.value = dbs.map((d) => makeDbNode(d.name))
  } catch (e) {
    message.error('加载数据库列表失败: ' + errText(e))
  } finally {
    loadingRoots.value = false
  }
}

async function loadChildren(node: DataTreeNode): Promise<DataTreeNode[]> {
  const d = (node.data || {}) as MongoNodeData
  if (d.kind === 'database') {
    const colls = (await MongoListCollections(props.connectionId, d.database || '')) || []
    return colls.map((c) => makeCollectionNode(d.database || '', c.name))
  }
  if (d.kind === 'collection') {
    return [makeIndexCategoryNode(d.database || '', d.collection || '')]
  }
  if (d.kind === 'indexCategory') {
    const list = (await MongoListIndexes(props.connectionId, d.database || '', d.collection || '')) || []
    return list.map((idx) => makeIndexNode(d.database || '', d.collection || '', idx))
  }
  return []
}

async function onTreeRefresh() {
  await initRoots()
}

/* ---------------- 当前选中集合 ---------------- */

const sel = reactive({database: '', collection: ''})
const hasSel = computed(() => Boolean(sel.database && sel.collection))
const activeTab = ref<'query' | 'write' | 'aggregate' | 'collection'>('query')

function selectCollection(db: string, coll: string) {
  const changed = sel.database !== db || sel.collection !== coll
  sel.database = db
  sel.collection = coll
  if (changed) {
    result.value = null
    queryErr.value = ''
    aggResult.value = null
    aggErr.value = ''
    stats.value = null
    indexes.value = []
    writeResult.value = ''
    writeID.value = ''
    selDoc.value = 0
    aggSelDoc.value = 0
    infoLoaded.value = false
  }
  if (activeTab.value === 'collection') void loadCollectionInfo()
  else if (changed) void runFind()
}

function onActivateNode(node: DataTreeNode) {
  const d = (node.data || {}) as MongoNodeData
  if (d.kind === 'collection') selectCollection(d.database || '', d.collection || '')
}

/* ---------------- 文档查询 ---------------- */

const filterText = ref('{}')
const projectionText = ref('')
const sortText = ref('')
const limit = ref(100)
const skip = ref(0)
const queryBusy = ref(false)
const queryErr = ref('')
const result = ref<model.MongoFindResult | null>(null)
const viewMode = ref<'table' | 'json'>('table')
const selDoc = ref(0)

/** 校验可选 JSON 文本: 为空通过; 非法或非对象(数组/标量)返回错误。 */
function validateObjectJSON(text: string, label: string): string {
  const t = text.trim()
  if (!t) return ''
  try {
    const v = JSON.parse(t)
    if (!v || typeof v !== 'object' || Array.isArray(v)) return `${label} 需为 JSON 对象`
  } catch (e) {
    return `${label} 不是合法 JSON: ${errText(e)}`
  }
  return ''
}

function prettyDoc(raw: string): string {
  try {
    return JSON.stringify(JSON.parse(raw), null, 2)
  } catch {
    return raw
  }
}

const parsedDocs = computed<unknown[]>(() => {
  const list = result.value?.documents || []
  return list.map((s) => {
    try {
      return JSON.parse(s)
    } catch {
      return s
    }
  })
})

function cellValue(v: unknown): {value: string; isNull?: boolean} {
  if (v === undefined) return {value: '', isNull: true}
  if (v === null) return {value: 'null'}
  if (typeof v === 'string') return {value: v}
  if (typeof v === 'object') return {value: JSON.stringify(v)}
  return {value: String(v)}
}

const tableColumns = computed<GridColumn[]>(() => {
  const keys = new Set<string>()
  for (const d of parsedDocs.value) {
    if (d && typeof d === 'object' && !Array.isArray(d)) {
      for (const k of Object.keys(d as Record<string, unknown>)) keys.add(k)
    }
  }
  return Array.from(keys).map((k) => ({name: k}))
})

const tableRows = computed<GridRow[]>(() =>
  parsedDocs.value.map((d) => ({
    cells: tableColumns.value.map((c) => {
      const obj = d && typeof d === 'object' && !Array.isArray(d) ? (d as Record<string, unknown>) : {}
      return cellValue(obj[c.name])
    }),
    state: 'clean' as const
  }))
)

const selectedDocRaw = computed(() => {
  const list = result.value?.documents || []
  const i = Math.min(Math.max(0, selDoc.value), Math.max(0, list.length - 1))
  return list[i] || ''
})

const selectedDocPretty = computed(() => prettyDoc(selectedDocRaw.value))

function docIDText(raw: string): string {
  try {
    const obj = JSON.parse(raw)
    if (obj && typeof obj === 'object' && !Array.isArray(obj) && '_id' in obj) {
      return JSON.stringify((obj as Record<string, unknown>)._id)
    }
  } catch {
    // ignore
  }
  return ''
}

async function runFind() {
  if (!hasSel.value || queryBusy.value) return
  const fErr = validateObjectJSON(filterText.value, 'Filter')
  if (fErr) return message.warning(fErr)
  const pErr = validateObjectJSON(projectionText.value, 'Projection')
  if (pErr) return message.warning(pErr)
  const sErr = validateObjectJSON(sortText.value, 'Sort')
  if (sErr) return message.warning(sErr)
  queryBusy.value = true
  queryErr.value = ''
  try {
    const res = await MongoFind(props.connectionId, new model.MongoFindRequest({
      database: sel.database,
      collection: sel.collection,
      filter: filterText.value.trim(),
      projection: projectionText.value.trim(),
      sort: sortText.value.trim(),
      limit: Math.max(1, Math.trunc(Number(limit.value) || 100)),
      skip: Math.max(0, Math.trunc(Number(skip.value) || 0))
    }))
    result.value = res
    selDoc.value = 0
  } catch (e) {
    queryErr.value = errText(e)
    message.error('查询失败: ' + queryErr.value)
  } finally {
    queryBusy.value = false
  }
}

function resetQuery() {
  filterText.value = '{}'
  projectionText.value = ''
  sortText.value = ''
  limit.value = 100
  skip.value = 0
}

async function copyText(text: string, tip = '已复制') {
  try {
    await ClipboardSetText(text)
    message.success(tip)
  } catch (e) {
    message.error(errText(e))
  }
}

function copyAllDocs() {
  const docs = result.value?.documents || []
  if (!docs.length) return message.warning('暂无结果可复制')
  void copyText('[\n' + docs.join(',\n') + '\n]', '已复制查询结果')
}

async function exportDocs() {
  const docs = result.value?.documents || []
  if (!docs.length) return message.warning('暂无结果可导出')
  try {
    const path = await PickSaveFile('导出 MongoDB 查询结果', `mongo-${sel.database}-${sel.collection}.json`)
    if (!path) return
    await SaveTextFile(path, '[\n' + docs.join(',\n') + '\n]')
    message.success('已导出: ' + path)
  } catch (e) {
    message.error(errText(e))
  }
}

/** 将选中文档载入「写入」标签做替换编辑。 */
function editSelectedDoc() {
  const raw = selectedDocRaw.value
  if (!raw) return message.warning('请先选择一条文档')
  const id = docIDText(raw)
  if (!id) return message.warning('该文档缺少 _id, 无法按 _id 替换')
  writeMode.value = 'replace'
  writeID.value = id
  writeDoc.value = prettyDoc(raw)
  writeResult.value = ''
  activeTab.value = 'write'
}

function askDeleteDoc(idx: number) {
  const raw = result.value?.documents?.[idx] || ''
  if (!raw) return
  const id = docIDText(raw)
  if (!id) return message.warning('该文档缺少 _id, 无法删除')
  askConfirm({
    title: '删除文档',
    message: `确认删除 ${sel.database}.${sel.collection} 中文档 _id=${id}？该操作不可恢复。`,
    confirmText: '删除',
    danger: true
  }, async () => {
    try {
      const res = await MongoDelete(props.connectionId, sel.database, sel.collection, id)
      message.success(`已删除 ${res?.deleted ?? 1} 条文档`)
      await runFind()
      if (activeTab.value === 'collection') void loadCollectionInfo()
    } catch (e) {
      message.error(errText(e))
    }
  })
}

/* ---------------- 写入(插入/替换/更新/删除) ---------------- */

const writeMode = ref<'insert' | 'replace' | 'update' | 'delete'>('insert')
const writeID = ref('')
const writeDoc = ref('{\n  "name": "demo"\n}')
const writeBusy = ref(false)
const writeResult = ref('')

async function doWrite() {
  if (!hasSel.value || writeBusy.value) return
  const db = sel.database
  const coll = sel.collection
  const mode = writeMode.value
  if (mode === 'insert') {
    const text = writeDoc.value.trim()
    if (!text) return message.warning('请输入要插入的文档(单个对象或对象数组)')
    try {
      const parsed = JSON.parse(text)
      if (Array.isArray(parsed)) {
        if (!parsed.length) return message.warning('文档数组不能为空')
        if (parsed.length > 1000) return message.warning('单次最多插入 1000 条文档')
        for (const d of parsed) {
          if (!d || typeof d !== 'object' || Array.isArray(d)) return message.warning('数组元素必须都是 JSON 对象')
        }
      } else if (!parsed || typeof parsed !== 'object') {
        return message.warning('文档需为 JSON 对象或对象数组')
      }
    } catch (e) {
      return message.warning('文档不是合法 JSON: ' + errText(e))
    }
    askConfirm({
      title: '插入文档',
      message: `确认向 ${db}.${coll} 插入文档？`,
      confirmText: '插入'
    }, async () => {
      writeBusy.value = true
      try {
        const res = await MongoInsert(props.connectionId, db, coll, text)
        writeResult.value = `已插入 ${res?.inserted ?? 0} 条文档` + (res?.ids?.length ? `, _id: ${(res.ids || []).join(', ')}` : '')
        message.success(writeResult.value)
        await runFind()
        if (activeTab.value === 'collection') void loadCollectionInfo()
      } catch (e) {
        message.error(errText(e))
      } finally {
        writeBusy.value = false
      }
    })
    return
  }
  const id = writeID.value.trim()
  if (!id) return message.warning('请输入文档 _id(字符串请带引号, ObjectID 可用 {"$oid":"..."} 或 24 位十六进制)')
  if (mode === 'delete') {
    askConfirm({
      title: '删除文档',
      message: `确认删除 ${db}.${coll} 中文档 _id=${id}？该操作不可恢复。`,
      confirmText: '删除',
      danger: true
    }, async () => {
      writeBusy.value = true
      try {
        const res = await MongoDelete(props.connectionId, db, coll, id)
        writeResult.value = `已删除 ${res?.deleted ?? 0} 条文档`
        message.success(writeResult.value)
        await runFind()
        if (activeTab.value === 'collection') void loadCollectionInfo()
      } catch (e) {
        message.error(errText(e))
      } finally {
        writeBusy.value = false
      }
    })
    return
  }
  const docText = writeDoc.value.trim()
  if (!docText) return message.warning('请输入文档内容')
  try {
    const parsed = JSON.parse(docText)
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      return message.warning(mode === 'replace' ? '替换文档需为 JSON 对象' : '局部更新需为 JSON 对象(如 {"$set": {...}})')
    }
  } catch (e) {
    return message.warning('文档不是合法 JSON: ' + errText(e))
  }
  if (mode === 'replace') {
    askConfirm({
      title: '替换文档',
      message: `确认用输入内容整体替换 ${db}.${coll} 中文档 _id=${id}？未包含的字段将被移除。`,
      confirmText: '替换',
      danger: true
    }, async () => {
      writeBusy.value = true
      try {
        const res = await MongoReplace(props.connectionId, db, coll, id, docText)
        writeResult.value = `匹配 ${res?.matched ?? 0} 条, 修改 ${res?.modified ?? 0} 条`
        message.success(writeResult.value)
        await runFind()
      } catch (e) {
        message.error(errText(e))
      } finally {
        writeBusy.value = false
      }
    })
    return
  }
  askConfirm({
    title: '局部更新文档',
    message: `确认对 ${db}.${coll} 中文档 _id=${id} 执行局部更新？需使用 $set/$unset 等更新操作符。`,
    confirmText: '更新'
  }, async () => {
    writeBusy.value = true
    try {
      const res = await MongoUpdate(props.connectionId, db, coll, id, docText)
      writeResult.value = `匹配 ${res?.matched ?? 0} 条, 修改 ${res?.modified ?? 0} 条`
      message.success(writeResult.value)
      await runFind()
    } catch (e) {
      message.error(errText(e))
    } finally {
      writeBusy.value = false
    }
  })
}

/* ---------------- 聚合 ---------------- */

const pipelineText = ref('[\n  {"$match": {}},\n  {"$limit": 20}\n]')
const aggLimit = ref(200)
const aggBusy = ref(false)
const aggErr = ref('')
const aggResult = ref<model.MongoFindResult | null>(null)
const aggView = ref<'table' | 'json'>('json')
const aggSelDoc = ref(0)

const aggDocs = computed(() => aggResult.value?.documents || [])
const aggSelectedPretty = computed(() => {
  const list = aggDocs.value
  const i = Math.min(Math.max(0, aggSelDoc.value), Math.max(0, list.length - 1))
  return prettyDoc(list[i] || '')
})

async function runAggregate() {
  if (!hasSel.value || aggBusy.value) return
  const text = pipelineText.value.trim()
  if (!text) return message.warning('请输入聚合管道 JSON 数组')
  try {
    const parsed = JSON.parse(text)
    if (!Array.isArray(parsed) || !parsed.length) return message.warning('聚合管道需为非空 JSON 数组')
  } catch (e) {
    return message.warning('聚合管道不是合法 JSON: ' + errText(e))
  }
  aggBusy.value = true
  aggErr.value = ''
  try {
    const res = await MongoAggregate(props.connectionId, new model.MongoAggregateRequest({
      database: sel.database,
      collection: sel.collection,
      pipeline: text,
      limit: Math.max(1, Math.trunc(Number(aggLimit.value) || 200))
    }))
    aggResult.value = res
    aggSelDoc.value = 0
  } catch (e) {
    aggErr.value = errText(e)
    message.error('聚合执行失败: ' + aggErr.value)
  } finally {
    aggBusy.value = false
  }
}

async function exportAggregate() {
  const docs = aggDocs.value
  if (!docs.length) return message.warning('暂无结果可导出')
  try {
    const path = await PickSaveFile('导出 MongoDB 聚合结果', `mongo-agg-${sel.database}-${sel.collection}.json`)
    if (!path) return
    await SaveTextFile(path, '[\n' + docs.join(',\n') + '\n]')
    message.success('已导出: ' + path)
  } catch (e) {
    message.error(errText(e))
  }
}

/* ---------------- 集合信息 ---------------- */

const stats = ref<model.MongoCollectionStats | null>(null)
const indexes = ref<model.MongoIndex[]>([])
const infoBusy = ref(false)
const infoLoaded = ref(false)

async function loadCollectionInfo() {
  if (!hasSel.value || infoBusy.value) return
  infoBusy.value = true
  const db = sel.database
  const coll = sel.collection
  try {
    const [st, idx] = await Promise.all([
      MongoCollectionStats(props.connectionId, db, coll),
      MongoListIndexes(props.connectionId, db, coll)
    ])
    if (sel.database === db && sel.collection === coll) {
      stats.value = st
      indexes.value = idx || []
      infoLoaded.value = true
    }
  } catch (e) {
    message.error('读取集合信息失败: ' + errText(e))
  } finally {
    infoBusy.value = false
  }
}

watch(activeTab, (t) => {
  if (t === 'collection' && hasSel.value && !infoLoaded.value) void loadCollectionInfo()
})

/* ---------------- 弹窗: 新建集合 / 新建索引 ---------------- */

const createCollOpen = ref(false)
const createCollBusy = ref(false)
const createCollForm = reactive({database: '', name: ''})

function openCreateCollection(db: string) {
  createCollForm.database = db
  createCollForm.name = ''
  createCollOpen.value = true
}

async function doCreateCollection() {
  const name = createCollForm.name.trim()
  if (!name) return message.warning('请输入集合名称')
  createCollBusy.value = true
  try {
    await MongoCreateCollection(props.connectionId, createCollForm.database, name)
    createCollOpen.value = false
    message.success(`已创建集合 ${createCollForm.database}.${name}`)
    treeRef.value?.reload()
  } catch (e) {
    message.error(errText(e))
  } finally {
    createCollBusy.value = false
  }
}

const createIdxOpen = ref(false)
const createIdxBusy = ref(false)
const createIdxForm = reactive({database: '', collection: '', keys: '{\n  "field": 1\n}', name: '', unique: false})

function openCreateIndex(db: string, coll: string) {
  createIdxForm.database = db
  createIdxForm.collection = coll
  createIdxForm.keys = '{\n  "field": 1\n}'
  createIdxForm.name = ''
  createIdxForm.unique = false
  createIdxOpen.value = true
}

async function doCreateIndex() {
  const keysText = createIdxForm.keys.trim()
  if (!keysText) return message.warning('请输入索引键定义 JSON 对象')
  try {
    const parsed = JSON.parse(keysText)
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return message.warning('索引键定义需为 JSON 对象, 如 {"name": 1}')
    if (!Object.keys(parsed).length) return message.warning('索引键定义不能为空')
  } catch (e) {
    return message.warning('索引键定义不是合法 JSON: ' + errText(e))
  }
  createIdxBusy.value = true
  try {
    const res = await MongoCreateIndex(props.connectionId, new model.MongoCreateIndexRequest({
      database: createIdxForm.database,
      collection: createIdxForm.collection,
      keys: keysText,
      name: createIdxForm.name.trim(),
      unique: createIdxForm.unique
    }))
    createIdxOpen.value = false
    message.success('已创建索引: ' + (res?.name || createIdxForm.name || 'ok'))
    treeRef.value?.reload()
    if (activeTab.value === 'collection') void loadCollectionInfo()
  } catch (e) {
    message.error(errText(e))
  } finally {
    createIdxBusy.value = false
  }
}

function askDropIndex(db: string, coll: string, name: string) {
  if (name === '_id_') {
    message.warning('_id_ 索引为 MongoDB 默认索引, 不允许删除')
    return
  }
  askConfirm({
    title: '删除索引',
    message: `确认删除 ${db}.${coll} 的索引「${name}」？删除期间查询性能可能受影响。`,
    confirmText: '删除',
    danger: true
  }, async () => {
    try {
      await MongoDropIndex(props.connectionId, db, coll, name)
      message.success('索引已删除: ' + name)
      treeRef.value?.reload()
      if (activeTab.value === 'collection') void loadCollectionInfo()
    } catch (e) {
      message.error(errText(e))
    }
  })
}

function askDropCollection(db: string, coll: string) {
  askConfirm({
    title: '删除集合',
    message: `确认删除集合 ${db}.${coll} 及其全部文档与索引？该操作不可恢复。`,
    confirmText: '删除集合',
    danger: true
  }, async () => {
    try {
      await MongoDropCollection(props.connectionId, db, coll)
      message.success(`已删除集合 ${db}.${coll}`)
      if (sel.database === db && sel.collection === coll) {
        sel.database = ''
        sel.collection = ''
        result.value = null
        stats.value = null
        indexes.value = []
        infoLoaded.value = false
      }
      treeRef.value?.reload()
    } catch (e) {
      message.error(errText(e))
    }
  })
}

/* ---------------- 树右键菜单 ---------------- */

function contextItems(node: DataTreeNode): MenuItem[] {
  const d = (node.data || {}) as MongoNodeData
  if (d.kind === 'database') {
    const db = d.database || ''
    return [
      {label: '刷新', onClick: () => treeRef.value?.reload()},
      {label: '新建集合', icon: Plus, onClick: () => openCreateCollection(db)}
    ]
  }
  if (d.kind === 'collection') {
    const db = d.database || ''
    const coll = d.collection || ''
    return [
      {
        label: '打开查询',
        icon: Search,
        onClick: () => {
          activeTab.value = 'query'
          selectCollection(db, coll)
        }
      },
      {
        label: '插入/写入文档',
        icon: Save,
        onClick: () => {
          activeTab.value = 'write'
          selectCollection(db, coll)
        }
      },
      {
        label: '聚合查询',
        icon: Play,
        onClick: () => {
          activeTab.value = 'aggregate'
          selectCollection(db, coll)
        }
      },
      {
        label: '集合信息',
        icon: Braces,
        onClick: () => {
          activeTab.value = 'collection'
          selectCollection(db, coll)
          infoLoaded.value = false
          void loadCollectionInfo()
        }
      },
      {divider: true},
      {label: '新建索引', icon: Plus, onClick: () => openCreateIndex(db, coll)},
      {label: '删除集合', icon: Trash2, danger: true, onClick: () => askDropCollection(db, coll)}
    ]
  }
  if (d.kind === 'indexCategory') {
    const db = d.database || ''
    const coll = d.collection || ''
    return [
      {label: '刷新索引', onClick: () => treeRef.value?.reload()},
      {label: '新建索引', icon: Plus, onClick: () => openCreateIndex(db, coll)}
    ]
  }
  if (d.kind === 'index') {
    const db = d.database || ''
    const coll = d.collection || ''
    const name = d.name || ''
    return [
      {label: '查看索引定义', onClick: () => void copyText(d.keys || name, '已复制索引键定义')},
      {
        label: '删除索引',
        icon: Trash2,
        danger: true,
        disabled: name === '_id_',
        onClick: () => askDropIndex(db, coll, name)
      }
    ]
  }
  return []
}

/* ---------------- 布局 / 生命周期 ---------------- */

async function refresh() {
  await initRoots()
  if (activeTab.value === 'collection' && hasSel.value) {
    infoLoaded.value = false
    await loadCollectionInfo()
  } else if (hasSel.value && result.value) {
    await runFind()
  }
}

defineExpose({refresh})

// 初始化树
void initRoots()
</script>

<template>
  <div class="flex h-full min-h-0 flex-col overflow-hidden">
    <div class="flex min-h-0 flex-1 overflow-hidden">
      <!-- 左侧对象树 -->
      <div class="min-h-0 shrink-0 overflow-hidden border-r border-line bg-panel" :style="{width: treeWidth + 'px'}">
        <DataTree
          ref="treeRef"
          :roots="roots"
          :load-children="loadChildren"
          :context-items="contextItems"
          :loading="loadingRoots"
          search-placeholder="搜索数据库/集合/索引…"
          @activate="onActivateNode"
          @refresh="onTreeRefresh"
        />
      </div>
      <ResizableSplit
        orientation="h"
        :model-value="treeWidth"
        storage-key="nosql-mongo-tree"
        :min="200"
        :max="520"
        @update:model-value="(v: number) => (treeWidth = v)"
      />

      <!-- 右侧工作区 -->
      <div class="flex min-w-0 flex-1 flex-col overflow-hidden">
        <!-- 未选择集合 -->
        <div v-if="!hasSel" class="flex min-h-0 flex-1 flex-col items-center justify-center gap-1.5 text-center">
          <Braces :size="22" class="text-text-dim"/>
          <span class="text-[12px] text-text-sub">从左侧展开数据库并双击集合开始操作</span>
          <span class="text-[10px] text-text-dim">右键数据库可新建集合; 右键集合可新建索引/删除集合</span>
        </div>
        <template v-else>
          <!-- 顶栏: 集合标识 + 标签 -->
          <div class="flex h-8 shrink-0 items-center gap-1 overflow-x-auto border-b border-line/60 bg-raised/40 px-1.5">
            <span class="mr-1 shrink-0 font-mono text-[11px] font-semibold text-text-main" :title="`${sel.database}.${sel.collection}`">
              {{ sel.database }}<span class="text-text-dim">.</span>{{ sel.collection }}
            </span>
            <button
              type="button"
              class="flex h-6 shrink-0 items-center gap-1 rounded px-2 text-[11px] transition"
              :class="activeTab === 'query' ? 'bg-primary/15 text-primary' : 'text-text-sub hover:bg-white/5'"
              @click="activeTab = 'query'"
            >
              <Search :size="11"/>
              查询
            </button>
            <button
              type="button"
              class="flex h-6 shrink-0 items-center gap-1 rounded px-2 text-[11px] transition"
              :class="activeTab === 'write' ? 'bg-primary/15 text-primary' : 'text-text-sub hover:bg-white/5'"
              @click="activeTab = 'write'"
            >
              <Save :size="11"/>
              写入
            </button>
            <button
              type="button"
              class="flex h-6 shrink-0 items-center gap-1 rounded px-2 text-[11px] transition"
              :class="activeTab === 'aggregate' ? 'bg-primary/15 text-primary' : 'text-text-sub hover:bg-white/5'"
              @click="activeTab = 'aggregate'"
            >
              <Play :size="11"/>
              聚合
            </button>
            <button
              type="button"
              class="flex h-6 shrink-0 items-center gap-1 rounded px-2 text-[11px] transition"
              :class="activeTab === 'collection' ? 'bg-primary/15 text-primary' : 'text-text-sub hover:bg-white/5'"
              @click="activeTab = 'collection'"
            >
              <Braces :size="11"/>
              集合信息
            </button>
          </div>

          <!-- 查询 -->
          <div v-if="activeTab === 'query'" class="flex min-h-0 flex-1 flex-col overflow-hidden">
            <div class="shrink-0 space-y-1.5 border-b border-line/60 p-2">
              <div class="grid grid-cols-3 gap-1.5">
                <label class="min-w-0">
                  <span class="text-[10px] text-text-dim">Filter (JSON)</span>
                  <div class="h-[72px] overflow-hidden rounded border border-line">
                    <JsonCodeEditor v-model="filterText" :font-size="11"/>
                  </div>
                </label>
                <label class="min-w-0">
                  <span class="text-[10px] text-text-dim">Projection (可选)</span>
                  <div class="h-[72px] overflow-hidden rounded border border-line">
                    <JsonCodeEditor v-model="projectionText" :font-size="11" placeholder='{"_id":0}'/>
                  </div>
                </label>
                <label class="min-w-0">
                  <span class="text-[10px] text-text-dim">Sort (可选)</span>
                  <div class="h-[72px] overflow-hidden rounded border border-line">
                    <JsonCodeEditor v-model="sortText" :font-size="11" placeholder='{"_id":-1}'/>
                  </div>
                </label>
              </div>
              <div class="flex flex-wrap items-center gap-1.5">
                <span class="text-[10px] text-text-dim">Limit</span>
                <input
                  v-model.number="limit"
                  type="number"
                  min="1"
                  max="1000"
                  class="h-6 w-[72px] rounded border border-line bg-canvas px-1.5 text-[11px] text-text-main outline-none focus:border-primary/50"
                />
                <span class="text-[10px] text-text-dim">Skip</span>
                <input
                  v-model.number="skip"
                  type="number"
                  min="0"
                  class="h-6 w-[72px] rounded border border-line bg-canvas px-1.5 text-[11px] text-text-main outline-none focus:border-primary/50"
                />
                <NButton size="tiny" type="primary" :loading="queryBusy" @click="runFind">
                  <template #icon><Search :size="11"/></template>
                  查询
                </NButton>
                <NButton size="tiny" :disabled="queryBusy" @click="resetQuery">重置</NButton>
                <span class="ml-auto text-[10px] text-text-dim">Filter/Projection/Sort 留空表示不限制; Limit 上限 1000</span>
              </div>
            </div>

            <!-- 查询结果 -->
            <div class="flex min-h-0 flex-1 flex-col overflow-hidden">
              <div class="flex shrink-0 flex-wrap items-center gap-1.5 border-b border-line/60 bg-raised/30 px-2 py-1 text-[10px] text-text-dim">
                <span>结果 {{ result?.count ?? 0 }} 条</span>
                <span v-if="result">耗时 {{ result.elapsedMs }}ms</span>
                <div class="ml-auto flex items-center gap-1">
                  <button
                    type="button"
                    class="h-5 rounded border px-1.5 text-[10px] transition"
                    :class="viewMode === 'table' ? 'border-primary/50 bg-primary/15 text-primary' : 'border-line text-text-sub hover:text-primary'"
                    @click="viewMode = 'table'"
                  >表格</button>
                  <button
                    type="button"
                    class="h-5 rounded border px-1.5 text-[10px] transition"
                    :class="viewMode === 'json' ? 'border-primary/50 bg-primary/15 text-primary' : 'border-line text-text-sub hover:text-primary'"
                    @click="viewMode = 'json'"
                  >JSON</button>
                  <button
                    type="button"
                    class="flex h-5 items-center gap-1 rounded border border-line px-1.5 text-[10px] text-text-sub hover:border-primary/50 hover:text-primary"
                    title="复制全部结果为 JSON 数组"
                    @click="copyAllDocs"
                  >
                    <Copy :size="10"/>复制
                  </button>
                  <button
                    type="button"
                    class="flex h-5 items-center gap-1 rounded border border-line px-1.5 text-[10px] text-text-sub hover:border-primary/50 hover:text-primary"
                    title="导出结果为 JSON 文件"
                    @click="exportDocs"
                  >
                    <Download :size="10"/>导出
                  </button>
                  <button
                    type="button"
                    class="flex h-5 items-center gap-1 rounded border border-line px-1.5 text-[10px] text-text-sub hover:border-primary/50 hover:text-primary"
                    title="将选中文档载入写入标签做替换编辑"
                    @click="editSelectedDoc"
                  >编辑选中</button>
                  <button
                    type="button"
                    class="flex h-5 items-center gap-1 rounded border border-danger/40 px-1.5 text-[10px] text-danger hover:bg-danger/10"
                    title="删除选中文档"
                    @click="askDeleteDoc(selDoc)"
                  >
                    <Trash2 :size="10"/>删除选中
                  </button>
                </div>
              </div>
              <div v-if="queryErr" class="shrink-0 border-b border-danger/30 bg-danger/10 px-2 py-1 text-[11px] break-all text-danger">{{ queryErr }}</div>
              <div v-if="!result && !queryErr" class="flex min-h-0 flex-1 items-center justify-center text-[11px] text-text-dim">
                点击「查询」获取文档
              </div>
              <div v-else-if="!parsedDocs.length" class="flex min-h-0 flex-1 items-center justify-center text-[11px] text-text-dim">
                无匹配文档
              </div>
              <div v-else-if="viewMode === 'table'" class="min-h-0 flex-1 overflow-hidden">
                <DataGrid
                  :columns="tableColumns"
                  :rows="tableRows"
                  :selected-row="selDoc"
                  @update:selected-row="(i: number) => (selDoc = i)"
                />
              </div>
              <div v-else class="flex min-h-0 flex-1 overflow-hidden">
                <div class="w-16 shrink-0 overflow-auto border-r border-line/50">
                  <button
                    v-for="(_, i) in parsedDocs"
                    :key="i"
                    type="button"
                    class="block w-full py-1 text-center text-[10px] transition"
                    :class="selDoc === i ? 'bg-primary/15 text-primary' : 'text-text-sub hover:bg-white/5'"
                    @click="selDoc = i"
                  >#{{ i + 1 }}</button>
                </div>
                <div class="min-w-0 flex-1 overflow-hidden">
                  <JsonCodeEditor :model-value="selectedDocPretty" readonly/>
                </div>
              </div>
            </div>
          </div>

          <!-- 写入 -->
          <div v-else-if="activeTab === 'write'" class="flex min-h-0 flex-1 flex-col overflow-hidden">
            <div class="flex shrink-0 flex-wrap items-center gap-2 border-b border-line/60 p-2">
              <n-radio-group v-model:value="writeMode" size="small">
                <n-radio-button value="insert">插入</n-radio-button>
                <n-radio-button value="replace">替换(按_id)</n-radio-button>
                <n-radio-button value="update">局部更新</n-radio-button>
                <n-radio-button value="delete">删除(按_id)</n-radio-button>
              </n-radio-group>
              <span class="text-[10px] text-text-dim">目标: {{ sel.database }}.{{ sel.collection }}</span>
            </div>
            <div class="flex min-h-0 flex-1 flex-col gap-2 p-2">
              <div v-if="writeMode !== 'insert'" class="flex items-center gap-1.5">
                <span class="w-[92px] shrink-0 text-[11px] text-text-dim">文档 _id</span>
                <input
                  v-model="writeID"
                  class="h-7 min-w-0 flex-1 rounded border border-line bg-canvas px-2 font-mono text-[12px] text-text-main outline-none placeholder:text-text-dim focus:border-primary/50"
                  placeholder='如 "65f0..." 或 {"$oid":"..."} 或 24 位十六进制'
                />
              </div>

              <template v-if="writeMode !== 'delete'">
                <div class="flex items-center justify-between text-[11px] text-text-dim">
                  <span>
                    {{ writeMode === 'insert' ? '文档内容 (单个 JSON 对象或对象数组)'
                      : writeMode === 'replace' ? '替换后的完整文档 (JSON 对象)'
                        : '局部更新文档 (需包含 $set/$unset/$inc 等操作符)' }}
                  </span>
                  <span class="text-[10px] text-text-dim">支持 Extended JSON, 如 {"$oid":"..."} / {"$date":"..."}</span>
                </div>
                <div class="min-h-0 flex-1 overflow-hidden rounded border border-line">
                  <JsonCodeEditor v-model="writeDoc" placeholder='{"name":"demo"}'/>
                </div>
              </template>
              <div v-else class="rounded border border-danger/40 bg-danger/10 px-2 py-1.5 text-[11px] leading-4 text-danger">
                按 _id 删除单个文档, 该操作不可恢复; 执行前将弹出二次确认。
              </div>

              <div class="flex shrink-0 flex-wrap items-center gap-2">
                <NButton
                  size="small"
                  :type="writeMode === 'delete' ? 'error' : 'primary'"
                  :loading="writeBusy"
                  @click="doWrite"
                >
                  <template #icon>
                    <component :is="writeMode === 'delete' ? Trash2 : Save" :size="11"/>
                  </template>
                  {{ writeMode === 'insert' ? '插入文档' : writeMode === 'replace' ? '替换文档'
                    : writeMode === 'update' ? '局部更新' : '删除文档' }}
                </NButton>
                <span v-if="writeResult" class="text-[11px] break-all text-success">{{ writeResult }}</span>
              </div>
              <div class="text-[10px] leading-4 text-text-dim">
                提示: 在「查询」标签选中一条文档后点击「编辑选中」可载入为替换模式; 局部更新的 _id 传字符串需带引号(如 "abc")。
              </div>
            </div>
          </div>

          <!-- 聚合 -->
          <div v-else-if="activeTab === 'aggregate'" class="flex min-h-0 flex-1 flex-col overflow-hidden">
            <div class="flex shrink-0 flex-col gap-1.5 border-b border-line/60 p-2">
              <div class="flex items-center justify-between">
                <span class="text-[11px] text-text-dim">聚合管道 (JSON 数组, 如 [{"$match":{}}, {"$group":{...}}])</span>
                <span class="text-[10px] text-text-dim">目标: {{ sel.database }}.{{ sel.collection }}</span>
              </div>
              <div class="h-[120px] shrink-0 overflow-hidden rounded border border-line">
                <JsonCodeEditor v-model="pipelineText" :font-size="11"/>
              </div>
              <div class="flex flex-wrap items-center gap-1.5">
                <span class="text-[10px] text-text-dim">最多返回</span>
                <input
                  v-model.number="aggLimit"
                  type="number"
                  min="1"
                  max="1000"
                  class="h-6 w-[76px] rounded border border-line bg-canvas px-1.5 text-[11px] text-text-main outline-none focus:border-primary/50"
                />
                <NButton size="tiny" type="primary" :loading="aggBusy" @click="runAggregate">
                  <template #icon><Play :size="11"/></template>
                  执行聚合
                </NButton>
                <span v-if="aggResult" class="ml-auto text-[10px] text-text-dim">
                  返回 {{ aggResult.count }} 条, 耗时 {{ aggResult.elapsedMs }}ms
                </span>
              </div>
            </div>
            <div class="flex min-h-0 flex-1 flex-col overflow-hidden">
              <div class="flex shrink-0 items-center gap-1.5 border-b border-line/60 bg-raised/30 px-2 py-1 text-[10px] text-text-dim">
                <span>聚合结果</span>
                <div class="ml-auto flex items-center gap-1">
                  <button
                    type="button"
                    class="h-5 rounded border px-1.5 text-[10px] transition"
                    :class="aggView === 'json' ? 'border-primary/50 bg-primary/15 text-primary' : 'border-line text-text-sub hover:text-primary'"
                    @click="aggView = 'json'"
                  >JSON</button>
                  <button
                    type="button"
                    class="h-5 rounded border px-1.5 text-[10px] transition"
                    :class="aggView === 'table' ? 'border-primary/50 bg-primary/15 text-primary' : 'border-line text-text-sub hover:text-primary'"
                    @click="aggView = 'table'"
                  >表格</button>
                  <button
                    type="button"
                    class="flex h-5 items-center gap-1 rounded border border-line px-1.5 text-[10px] text-text-sub hover:border-primary/50 hover:text-primary"
                    @click="copyText(aggDocs.join('\n'), '已复制聚合结果')"
                  >
                    <Copy :size="10"/>复制
                  </button>
                  <button
                    type="button"
                    class="flex h-5 items-center gap-1 rounded border border-line px-1.5 text-[10px] text-text-sub hover:border-primary/50 hover:text-primary"
                    @click="exportAggregate"
                  >
                    <Download :size="10"/>导出
                  </button>
                </div>
              </div>
              <div v-if="aggErr" class="shrink-0 border-b border-danger/30 bg-danger/10 px-2 py-1 text-[11px] break-all text-danger">{{ aggErr }}</div>
              <div v-if="!aggResult && !aggErr" class="flex min-h-0 flex-1 items-center justify-center text-[11px] text-text-dim">
                点击「执行聚合」运行管道
              </div>
              <div v-else-if="!aggDocs.length" class="flex min-h-0 flex-1 items-center justify-center text-[11px] text-text-dim">
                聚合结果为空
              </div>
              <div v-else-if="aggView === 'table'" class="min-h-0 flex-1 overflow-auto p-2">
                <pre class="whitespace-pre-wrap break-all font-mono text-[11px] leading-4 text-text-main select-text">{{ aggDocs.join('\n\n') }}</pre>
              </div>
              <div v-else class="flex min-h-0 flex-1 overflow-hidden">
                <div class="w-16 shrink-0 overflow-auto border-r border-line/50">
                  <button
                    v-for="(_, i) in aggDocs"
                    :key="i"
                    type="button"
                    class="block w-full py-1 text-center text-[10px] transition"
                    :class="aggSelDoc === i ? 'bg-primary/15 text-primary' : 'text-text-sub hover:bg-white/5'"
                    @click="aggSelDoc = i"
                  >#{{ i + 1 }}</button>
                </div>
                <div class="min-w-0 flex-1 overflow-hidden">
                  <JsonCodeEditor :model-value="aggSelectedPretty" readonly/>
                </div>
              </div>
            </div>
          </div>

          <!-- 集合信息 -->
          <div v-else class="flex min-h-0 flex-1 flex-col overflow-auto p-2">
            <div class="mb-2 flex shrink-0 items-center gap-2">
              <span class="text-[12px] font-semibold text-text-main">{{ sel.database }}.{{ sel.collection }}</span>
              <NButton size="tiny" :loading="infoBusy" @click="loadCollectionInfo">
                <template #icon><RefreshCw :size="11"/></template>
                刷新
              </NButton>
              <NButton size="tiny" @click="openCreateIndex(sel.database, sel.collection)">
                <template #icon><Plus :size="11"/></template>
                新建索引
              </NButton>
            </div>
            <div v-if="stats" class="mb-3 grid grid-cols-3 gap-2 text-[11px]">
              <div class="rounded border border-line/60 bg-raised/30 px-2 py-1.5">
                <div class="text-[10px] text-text-dim">命名空间</div>
                <div class="truncate font-mono text-text-main" :title="stats.namespace">{{ stats.namespace || '-' }}</div>
              </div>
              <div class="rounded border border-line/60 bg-raised/30 px-2 py-1.5">
                <div class="text-[10px] text-text-dim">文档数</div>
                <div class="font-mono text-text-main">{{ stats.count }}</div>
              </div>
              <div class="rounded border border-line/60 bg-raised/30 px-2 py-1.5">
                <div class="text-[10px] text-text-dim">数据大小 (字节)</div>
                <div class="font-mono text-text-main">{{ stats.size }}</div>
              </div>
              <div class="rounded border border-line/60 bg-raised/30 px-2 py-1.5">
                <div class="text-[10px] text-text-dim">平均对象大小 (字节)</div>
                <div class="font-mono text-text-main">{{ stats.avgObjSize }}</div>
              </div>
              <div class="rounded border border-line/60 bg-raised/30 px-2 py-1.5">
                <div class="text-[10px] text-text-dim">存储大小 (字节)</div>
                <div class="font-mono text-text-main">{{ stats.storageSize }}</div>
              </div>
              <div class="rounded border border-line/60 bg-raised/30 px-2 py-1.5">
                <div class="text-[10px] text-text-dim">索引数</div>
                <div class="font-mono text-text-main">{{ stats.indexes }}</div>
              </div>
            </div>
            <div v-else-if="!infoBusy" class="mb-3 text-[11px] text-text-dim">暂无统计信息</div>

            <div class="mb-1 text-[11px] text-text-dim">索引 ({{ indexes.length }})</div>
            <div class="overflow-auto rounded border border-line/50">
              <table class="w-full border-collapse text-[11px]">
                <thead>
                  <tr class="bg-raised/60 text-left text-[10px] text-text-dim">
                    <th class="border-b border-line px-2 py-1 font-semibold">名称</th>
                    <th class="border-b border-line px-2 py-1 font-semibold">键定义</th>
                    <th class="w-[64px] border-b border-line px-2 py-1 font-semibold">唯一</th>
                    <th class="w-[72px] border-b border-line px-2 py-1 font-semibold">操作</th>
                  </tr>
                </thead>
                <tbody>
                  <tr v-if="!indexes.length">
                    <td colspan="4" class="py-4 text-center text-[11px] text-text-dim">(无索引)</td>
                  </tr>
                  <tr v-for="idx in indexes" :key="idx.name" class="border-b border-line/40">
                    <td class="px-2 py-1 font-mono text-text-main">{{ idx.name }}</td>
                    <td class="px-2 py-1 font-mono text-[10px] break-all text-text-sub">{{ idx.keys }}</td>
                    <td class="px-2 py-1 text-[10px] text-text-dim">{{ idx.unique ? '是' : '' }}</td>
                    <td class="px-2 py-1">
                      <button
                        type="button"
                        class="h-5 rounded border px-1.5 text-[10px]"
                        :class="idx.name === '_id_' ? 'cursor-not-allowed border-line text-text-dim opacity-40' : 'border-danger/40 text-danger hover:bg-danger/10'"
                        :disabled="idx.name === '_id_'"
                        :title="idx.name === '_id_' ? '默认索引不允许删除' : '删除索引'"
                        @click="askDropIndex(sel.database, sel.collection, idx.name)"
                      >删除</button>
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
          </div>
        </template>
      </div>
    </div>

    <!-- 新建集合弹窗 -->
    <ModalFrame v-model:show="createCollOpen" title="新建集合" :width="420">
      <div class="flex flex-col gap-2 text-[12px]">
        <div class="text-[11px] text-text-dim">数据库: <span class="font-mono text-text-main">{{ createCollForm.database }}</span></div>
        <label>
          <span class="text-text-dim">集合名称</span>
          <n-input v-model:value="createCollForm.name" size="small" placeholder="如 users"/>
        </label>
        <div class="text-[10px] text-text-dim">集合名不能包含 $ 或空字符; 同名集合已存在时会报错。</div>
      </div>
      <template #footer>
        <NButton size="small" :disabled="createCollBusy" @click="createCollOpen = false">取消</NButton>
        <NButton size="small" type="primary" :loading="createCollBusy" @click="doCreateCollection">创建</NButton>
      </template>
    </ModalFrame>

    <!-- 新建索引弹窗 -->
    <ModalFrame v-model:show="createIdxOpen" title="新建索引" :width="520" max-height="78vh">
      <div class="flex flex-col gap-2 text-[12px]">
        <div class="text-[11px] text-text-dim">
          集合: <span class="font-mono text-text-main">{{ createIdxForm.database }}.{{ createIdxForm.collection }}</span>
        </div>
        <label>
          <span class="text-text-dim">键定义 (JSON 对象, 1=升序 / -1=降序)</span>
          <textarea
            v-model="createIdxForm.keys"
            rows="5"
            spellcheck="false"
            class="w-full resize-y rounded border border-line bg-canvas p-2 font-mono text-[12px] leading-4 text-text-main outline-none focus:border-primary/50"
          ></textarea>
        </label>
        <div class="flex items-end gap-2">
          <label class="flex-1">
            <span class="text-text-dim">索引名称(可选, 留空自动生成)</span>
            <n-input v-model:value="createIdxForm.name" size="small" placeholder="如 idx_name_1"/>
          </label>
          <label class="flex items-center gap-2 pb-1.5 text-[11px] text-text-sub">
            <n-switch v-model:value="createIdxForm.unique" size="small"/>
            唯一索引
          </label>
        </div>
        <div class="text-[10px] text-text-dim">示例: {"name": 1} 或 {"createdAt": -1, "name": 1}。</div>
      </div>
      <template #footer>
        <NButton size="small" :disabled="createIdxBusy" @click="createIdxOpen = false">取消</NButton>
        <NButton size="small" type="primary" :loading="createIdxBusy" @click="doCreateIndex">创建索引</NButton>
      </template>
    </ModalFrame>

    <!-- 通用二次确认 -->
    <ConfirmDialog
      v-model:show="confirmState.show"
      :title="confirmState.title"
      :message="confirmState.message"
      :confirm-text="confirmState.confirmText"
      :danger="confirmState.danger"
      @confirm="runConfirm"
      @cancel="cancelConfirm"
    />
  </div>
</template>
