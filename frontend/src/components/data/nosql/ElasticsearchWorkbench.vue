<script lang="ts" setup>
// Elasticsearch 工作台: 左侧集群概览与索引列表, 右侧搜索 DSL、文档 CRUD 与映射查看。
// 索引/文档的写与删除操作均需二次确认; 搜索与映射读取为只读操作直接执行。
import {computed, reactive, ref, watch} from 'vue'
import {NButton, NInput, NRadioButton, NRadioGroup, useMessage} from 'naive-ui'
import {
  Braces, Copy, FileText, Play, Plus, RefreshCw, Save, Search, Trash2
} from 'lucide-vue-next'
import ResizableSplit from '@/components/common/ResizableSplit.vue'
import ModalFrame from '@/components/common/ModalFrame.vue'
import DataGrid, {type GridColumn, type GridRow} from '@/components/data/common/DataGrid.vue'
import JsonCodeEditor from '@/components/data/common/JsonCodeEditor.vue'
import ConfirmDialog from '@/components/data/common/ConfirmDialog.vue'
import {
  ClipboardSetText, EsClusterInfo, EsCreateIndex, EsDeleteDoc, EsDeleteIndex, EsGetDoc, EsGetMapping, EsIndexDoc,
  EsListIndices, EsSearch, EsUpdateDoc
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

function prettyJSON(raw: string): string {
  try {
    return JSON.stringify(JSON.parse(raw), null, 2)
  } catch {
    return raw
  }
}

function fmtBytes(n: number | undefined): string {
  let v = Number(n || 0)
  if (v < 1024) return v + ' B'
  const units = ['KB', 'MB', 'GB', 'TB']
  v /= 1024
  let i = 0
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return v.toFixed(1) + ' ' + units[i]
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

async function copyText(text: string, tip = '已复制') {
  try {
    await ClipboardSetText(text)
    message.success(tip)
  } catch (e) {
    message.error(errText(e))
  }
}

function healthClass(h?: string): string {
  switch ((h || '').toLowerCase()) {
    case 'green':
      return 'bg-success/15 text-success'
    case 'yellow':
      return 'bg-warn/15 text-warn'
    case 'red':
      return 'bg-danger/15 text-danger'
    default:
      return 'bg-raised text-text-dim'
  }
}

function statusClass(s?: string): string {
  if (s === 'open') return 'text-success'
  if (s === 'close') return 'text-warn'
  return 'text-text-dim'
}

/* ---------------- 集群概览与索引列表 ---------------- */

const cluster = ref<model.EsClusterInfo | null>(null)
const loadingCluster = ref(false)
const indices = ref<model.EsIndexInfo[]>([])
const loadingIndices = ref(false)
const indexFilter = ref('')
const currentIndex = ref('')

const filteredIndices = computed(() => {
  const q = indexFilter.value.trim().toLowerCase()
  if (!q) return indices.value
  return indices.value.filter((i) => i.name.toLowerCase().includes(q))
})

async function loadCluster() {
  if (loadingCluster.value) return
  loadingCluster.value = true
  try {
    cluster.value = await EsClusterInfo(props.connectionId)
  } catch (e) {
    message.error('获取集群信息失败: ' + errText(e))
  } finally {
    loadingCluster.value = false
  }
}

async function loadIndices() {
  if (loadingIndices.value) return
  loadingIndices.value = true
  try {
    const list = (await EsListIndices(props.connectionId)) || []
    indices.value = list
    if (currentIndex.value && !list.some((i) => i.name === currentIndex.value)) {
      currentIndex.value = ''
    }
    if (!currentIndex.value && list.length) selectIndex(list[0].name)
  } catch (e) {
    message.error('加载索引列表失败: ' + errText(e))
  } finally {
    loadingIndices.value = false
  }
}

function selectIndex(name: string) {
  currentIndex.value = name
  searchIndex.value = name
  docIndex.value = name
  mapIndex.value = name
  mapping.value = null
  mappingErr.value = ''
  if (activeTab.value === 'mapping') void loadMapping()
}

/* ---------------- 右侧标签 ---------------- */

const activeTab = ref<'search' | 'doc' | 'mapping'>('search')

/* ---------------- 搜索 ---------------- */

const searchIndex = ref('')
const from = ref(0)
const size = ref(10)
const dslText = ref('{\n  "query": {\n    "match_all": {}\n  }\n}')
const searchBusy = ref(false)
const searchErr = ref('')
const searchResult = ref<model.EsSearchResult | null>(null)
const selHit = ref(0)
const resultView = ref<'source' | 'agg'>('source')

const hits = computed(() => searchResult.value?.hits || [])

const hitColumns: GridColumn[] = [
  {name: '_index'},
  {name: '_id'},
  {name: '_score'}
]

const hitRows = computed<GridRow[]>(() =>
  hits.value.map((h) => ({
    cells: [
      {value: h.index || ''},
      {value: h.id || ''},
      {value: String(h.score ?? 0)}
    ],
    state: 'clean' as const
  }))
)

const selectedHit = computed<model.EsHit | undefined>(() => {
  const list = hits.value
  if (!list.length) return undefined
  const i = Math.min(Math.max(0, selHit.value), list.length - 1)
  return list[i]
})

const selectedHitSource = computed(() => prettyJSON(selectedHit.value?.source || '{}'))

const aggText = computed(() => (searchResult.value?.aggregations || '').trim())

const hasAgg = computed(() => {
  const t = aggText.value
  return Boolean(t && t !== '{}' && t !== 'null')
})

const aggPretty = computed(() => prettyJSON(aggText.value || '{}'))

function applyTemplate() {
  dslText.value = '{\n  "query": {\n    "match_all": {}\n  }\n}'
}

async function runSearch() {
  if (searchBusy.value) return
  const raw = dslText.value.trim()
  if (raw) {
    try {
      const v = JSON.parse(raw)
      if (!v || typeof v !== 'object' || Array.isArray(v)) return message.warning('查询 DSL 需为 JSON 对象')
    } catch (e) {
      return message.warning('查询 DSL 不是合法 JSON: ' + errText(e))
    }
  }
  const fromVal = Math.trunc(Number(from.value) || 0)
  const sizeVal = Math.trunc(Number(size.value) || 10)
  if (fromVal < 0) return message.warning('from 需大于等于 0')
  if (sizeVal < 1 || sizeVal > 1000) return message.warning('size 需在 1-1000 之间')
  searchBusy.value = true
  searchErr.value = ''
  try {
    const res = await EsSearch(props.connectionId, new model.EsSearchRequest({
      index: searchIndex.value.trim(),
      dsl: raw,
      from: fromVal,
      size: sizeVal
    }))
    searchResult.value = res
    selHit.value = 0
    resultView.value = 'source'
  } catch (e) {
    searchErr.value = errText(e)
    message.error('搜索失败: ' + searchErr.value)
  } finally {
    searchBusy.value = false
  }
}

function copyHits() {
  const list = hits.value
  if (!list.length) return message.warning('暂无命中结果可复制')
  const text = JSON.stringify(list.map((h) => ({_index: h.index, _id: h.id, _score: h.score, _source: (() => {
    try {
      return JSON.parse(h.source || '{}')
    } catch {
      return h.source
    }
  })()})), null, 2)
  void copyText(text, '已复制命中结果')
}

function editHitDoc() {
  const h = selectedHit.value
  if (!h) return message.warning('请先选择一条命中结果')
  docIndex.value = h.index || searchIndex.value || currentIndex.value
  docID.value = h.id || ''
  docMode.value = 'index'
  docSource.value = prettyJSON(h.source || '{}')
  docInfo.value = null
  docMsg.value = ''
  docErr.value = ''
  activeTab.value = 'doc'
}

/* ---------------- 文档 CRUD ---------------- */

const docIndex = ref('')
const docID = ref('')
const docMode = ref<'index' | 'update'>('index')
const docSource = ref('{\n  \n}')
const docPartial = ref('{\n  \n}')
const docBusy = ref(false)
const docInfo = ref<model.EsDoc | null>(null)
const docMsg = ref('')
const docErr = ref('')

function validateJSONObjectText(text: string, label: string): string {
  const t = text.trim()
  if (!t) return `${label}不能为空`
  try {
    const v = JSON.parse(t)
    if (!v || typeof v !== 'object' || Array.isArray(v)) return `${label}需为 JSON 对象`
  } catch (e) {
    return `${label}不是合法 JSON: ${errText(e)}`
  }
  return ''
}

async function loadDoc() {
  const index = docIndex.value.trim()
  const id = docID.value.trim()
  if (!index) return message.warning('请输入索引名')
  if (!id) return message.warning('请输入文档 _id')
  docBusy.value = true
  docErr.value = ''
  docMsg.value = ''
  try {
    const res = await EsGetDoc(props.connectionId, index, id)
    docInfo.value = res
    if (res?.found) {
      docSource.value = prettyJSON(res.source || '{}')
      docMsg.value = `已读取 _id=${res.id}` + (res.version ? `, version=${res.version}` : '')
    } else {
      docMsg.value = '文档不存在(Found=false), 可直接填写内容后写入新增'
    }
  } catch (e) {
    docErr.value = errText(e)
    message.error('读取文档失败: ' + docErr.value)
  } finally {
    docBusy.value = false
  }
}

function askWriteDoc() {
  const index = docIndex.value.trim()
  if (!index) return message.warning('请输入索引名')
  const err = validateJSONObjectText(docSource.value, '文档内容')
  if (err) return message.warning(err)
  const id = docID.value.trim()
  const source = docSource.value.trim()
  askConfirm({
    title: id ? '覆盖/写入文档' : '新增文档',
    message: id
      ? `确认以输入内容覆盖索引「${index}」中文档 _id=${id}？`
      : `确认向索引「${index}」新增文档？(由服务端自动生成 _id)`,
    confirmText: id ? '覆盖写入' : '新增',
    danger: Boolean(id)
  }, async () => {
    docBusy.value = true
    docErr.value = ''
    try {
      const res = await EsIndexDoc(props.connectionId, index, id, source)
      docInfo.value = res
      if (!id && res?.id) docID.value = res.id
      docMsg.value = `写入成功: _id=${res?.id || id}, result=${res?.result || ''}, version=${res?.version || 0}`
      message.success('文档已写入')
      void loadIndices()
    } catch (e) {
      docErr.value = errText(e)
      message.error('写入文档失败: ' + docErr.value)
    } finally {
      docBusy.value = false
    }
  })
}

function askUpdateDoc() {
  const index = docIndex.value.trim()
  const id = docID.value.trim()
  if (!index) return message.warning('请输入索引名')
  if (!id) return message.warning('局部更新必须填写文档 _id')
  const err = validateJSONObjectText(docPartial.value, '更新内容')
  if (err) return message.warning(err)
  const partial = docPartial.value.trim()
  askConfirm({
    title: '局部更新文档',
    message: `确认对索引「${index}」中文档 _id=${id} 执行局部更新？仅更新输入的部分字段。`,
    confirmText: '更新'
  }, async () => {
    docBusy.value = true
    docErr.value = ''
    try {
      const res = await EsUpdateDoc(props.connectionId, index, id, partial)
      docInfo.value = res
      docMsg.value = `局部更新成功: _id=${res?.id || id}, result=${res?.result || ''}, version=${res?.version || 0}`
      message.success('文档已局部更新')
    } catch (e) {
      docErr.value = errText(e)
      message.error('局部更新失败: ' + docErr.value)
    } finally {
      docBusy.value = false
    }
  })
}

function askDeleteDoc() {
  const index = docIndex.value.trim()
  const id = docID.value.trim()
  if (!index) return message.warning('请输入索引名')
  if (!id) return message.warning('删除文档必须填写文档 _id')
  askConfirm({
    title: '删除文档',
    message: `确认删除索引「${index}」中文档 _id=${id}？该操作不可恢复。`,
    confirmText: '删除文档',
    danger: true
  }, async () => {
    docBusy.value = true
    docErr.value = ''
    try {
      await EsDeleteDoc(props.connectionId, index, id)
      docInfo.value = null
      docMsg.value = `已删除文档 _id=${id}`
      message.success('文档已删除')
      void loadIndices()
    } catch (e) {
      docErr.value = errText(e)
      message.error('删除文档失败: ' + docErr.value)
    } finally {
      docBusy.value = false
    }
  })
}

/* ---------------- 映射 ---------------- */

const mapIndex = ref('')
const mapping = ref<model.EsIndexMapping | null>(null)
const mappingBusy = ref(false)
const mappingErr = ref('')

const mapPretty = computed(() => prettyJSON(mapping.value?.mappings || '{}'))
const settingsPretty = computed(() => prettyJSON(mapping.value?.settings || '{}'))

async function loadMapping() {
  const index = mapIndex.value.trim()
  if (!index) return message.warning('请输入索引名')
  if (mappingBusy.value) return
  mappingBusy.value = true
  mappingErr.value = ''
  try {
    mapping.value = await EsGetMapping(props.connectionId, index)
  } catch (e) {
    mapping.value = null
    mappingErr.value = errText(e)
    message.error('读取映射失败: ' + mappingErr.value)
  } finally {
    mappingBusy.value = false
  }
}

watch(activeTab, (t) => {
  if (t === 'mapping' && mapIndex.value.trim() && !mapping.value && !mappingBusy.value) {
    void loadMapping()
  }
})

/* ---------------- 新建 / 删除索引 ---------------- */

const createOpen = ref(false)
const createBusy = ref(false)
const createForm = reactive({
  name: '',
  body: '{\n  "settings": {\n    "number_of_shards": 1\n  }\n}'
})

function openCreateIndex() {
  createForm.name = ''
  createForm.body = '{\n  "settings": {\n    "number_of_shards": 1\n  }\n}'
  createOpen.value = true
}

async function doCreateIndex() {
  const name = createForm.name.trim()
  if (!name) return message.warning('请输入索引名')
  if (/[*,\s]/.test(name)) return message.warning('索引名不能包含通配符 *、逗号或空白字符')
  if (name.startsWith('_') || name.startsWith('-') || name.startsWith('+')) return message.warning('索引名不能以 _、- 或 + 开头')
  const bodyText = createForm.body.trim()
  if (bodyText) {
    try {
      const v = JSON.parse(bodyText)
      if (!v || typeof v !== 'object' || Array.isArray(v)) return message.warning('索引配置需为 JSON 对象(settings/mappings)')
    } catch (e) {
      return message.warning('索引配置不是合法 JSON: ' + errText(e))
    }
  }
  createBusy.value = true
  try {
    await EsCreateIndex(props.connectionId, name, bodyText)
    createOpen.value = false
    message.success('已创建索引: ' + name)
    await loadIndices()
    selectIndex(name)
    void loadCluster()
  } catch (e) {
    message.error(errText(e))
  } finally {
    createBusy.value = false
  }
}

function askDeleteIndex(name: string) {
  askConfirm({
    title: '删除索引',
    message: `确认删除索引「${name}」？该索引及其中全部文档将被永久删除。`,
    confirmText: '删除索引',
    danger: true
  }, async () => {
    try {
      await EsDeleteIndex(props.connectionId, name)
      message.success('已删除索引: ' + name)
      if (currentIndex.value === name) {
        currentIndex.value = ''
        searchIndex.value = ''
        docIndex.value = ''
        mapIndex.value = ''
      }
      mapping.value = null
      mappingErr.value = ''
      await loadIndices()
      void loadCluster()
    } catch (e) {
      message.error(errText(e))
    }
  })
}

/* ---------------- 布局 / 生命周期 ---------------- */

const leftWidth = ref(270)

function refresh() {
  void loadCluster()
  void loadIndices()
  if (activeTab.value === 'mapping' && mapIndex.value.trim()) void loadMapping()
}

defineExpose({refresh})

void (async () => {
  await Promise.all([loadCluster(), loadIndices()])
})()
</script>

<template>
  <div class="flex h-full min-h-0 flex-col overflow-hidden">
    <div class="flex min-h-0 flex-1 overflow-hidden">
      <!-- 左侧: 集群概览 + 索引列表 -->
      <div class="flex min-h-0 shrink-0 flex-col overflow-hidden border-r border-line bg-panel" :style="{width: leftWidth + 'px'}">
        <!-- 集群概览 -->
        <div class="shrink-0 border-b border-line/60">
          <div class="flex items-center justify-between px-2 py-1 text-[10px] text-text-dim">
            <span class="flex items-center gap-1">
              <Braces :size="11"/>
              集群概览
            </span>
            <button
              type="button"
              class="flex h-5 w-5 items-center justify-center rounded text-text-dim hover:bg-white/10 hover:text-primary"
              title="刷新集群与索引"
              @click="refresh"
            >
              <RefreshCw :size="11" :class="loadingCluster ? 'animate-spin' : ''"/>
            </button>
          </div>
          <div v-if="cluster" class="px-2 pb-1.5">
            <div class="flex items-center gap-1.5">
              <span class="min-w-0 flex-1 truncate text-[11px] font-semibold text-text-main" :title="cluster.clusterName">
                {{ cluster.clusterName || '未命名集群' }}
              </span>
              <span class="shrink-0 rounded px-1 text-[9px]" :class="healthClass(cluster.status)">
                {{ cluster.status || 'unknown' }}
              </span>
            </div>
            <div class="mt-1 grid grid-cols-2 gap-x-2 gap-y-0.5 text-[10px] text-text-dim">
              <span class="truncate">版本 <span class="font-mono text-text-sub">{{ cluster.version || '-' }}</span></span>
              <span class="truncate">节点 <span class="font-mono text-text-sub">{{ cluster.nodes }}</span></span>
              <span class="truncate">分片 <span class="font-mono text-text-sub">{{ cluster.shards }}</span></span>
              <span class="truncate">文档 <span class="font-mono text-text-sub">{{ cluster.docs }}</span></span>
              <span class="col-span-2 truncate">存储 <span class="font-mono text-text-sub">{{ fmtBytes(cluster.storeBytes) }}</span></span>
            </div>
          </div>
          <div v-else class="px-2 pb-1.5 text-[10px] text-text-dim">{{ loadingCluster ? '读取中…' : '暂无集群信息' }}</div>
        </div>

        <!-- 索引工具条 -->
        <div class="flex shrink-0 flex-col gap-1 border-b border-line/60 px-1.5 py-1">
          <div class="flex items-center gap-1">
            <div class="flex h-6 min-w-0 flex-1 items-center gap-1 rounded border border-line bg-canvas px-1.5 focus-within:border-primary/50">
              <Search :size="11" class="shrink-0 text-text-dim"/>
              <input
                v-model="indexFilter"
                class="h-full min-w-0 flex-1 bg-transparent text-[11px] text-text-main outline-none placeholder:text-text-dim"
                placeholder="过滤索引名…"
              />
            </div>
            <button
              type="button"
              class="flex h-6 w-6 shrink-0 items-center justify-center rounded border border-line text-text-dim transition hover:border-primary/50 hover:text-primary"
              title="刷新索引列表"
              @click="loadIndices"
            >
              <RefreshCw :size="11" :class="loadingIndices ? 'animate-spin' : ''"/>
            </button>
            <button
              type="button"
              class="flex h-6 w-6 shrink-0 items-center justify-center rounded border border-line text-text-dim transition hover:border-primary/50 hover:text-primary"
              title="新建索引"
              @click="openCreateIndex"
            >
              <Plus :size="12"/>
            </button>
          </div>
        </div>

        <!-- 索引列表 -->
        <div class="min-h-0 flex-1 overflow-auto py-0.5">
          <div v-if="loadingIndices && !indices.length" class="p-3 text-center text-[11px] text-text-dim">加载中…</div>
          <div v-else-if="!filteredIndices.length" class="p-3 text-center text-[11px] text-text-dim">
            {{ indexFilter ? '无匹配索引' : '暂无索引' }}
          </div>
          <div
            v-for="idx in filteredIndices"
            :key="idx.name"
            class="group flex h-8 cursor-pointer items-center gap-1.5 px-1.5 text-[11px] transition-colors"
            :class="currentIndex === idx.name ? 'bg-primary/15 text-primary' : 'text-text-sub hover:bg-white/5'"
            :title="`${idx.name} · health=${idx.health || '-'} · status=${idx.status || '-'} · docs=${idx.docs} · ${fmtBytes(idx.storeBytes)}`"
            @click="selectIndex(idx.name)"
          >
            <span class="h-2 w-2 shrink-0 rounded-full" :class="{
              'bg-success': idx.health === 'green',
              'bg-warn': idx.health === 'yellow',
              'bg-danger': idx.health === 'red',
              'bg-text-dim': !idx.health
            }"/>
            <span class="min-w-0 flex-1 truncate font-mono">{{ idx.name }}</span>
            <span class="shrink-0 text-[9px] tabular-nums text-text-dim">{{ idx.docs }}</span>
            <span class="shrink-0 text-[9px] tabular-nums text-text-dim">{{ fmtBytes(idx.storeBytes) }}</span>
            <button
              type="button"
              class="flex h-5 w-5 shrink-0 items-center justify-center rounded text-text-dim opacity-0 transition group-hover:opacity-100 hover:bg-danger/10 hover:text-danger"
              title="删除索引"
              @click.stop="askDeleteIndex(idx.name)"
            >
              <Trash2 :size="11"/>
            </button>
          </div>
        </div>
      </div>

      <ResizableSplit
        orientation="h"
        :model-value="leftWidth"
        storage-key="nosql-es-tree"
        :min="220"
        :max="520"
        @update:model-value="(v: number) => (leftWidth = v)"
      />

      <!-- 右侧工作区 -->
      <div class="flex min-w-0 flex-1 flex-col overflow-hidden">
        <!-- 标签 -->
        <div class="flex h-8 shrink-0 items-center gap-1 overflow-x-auto border-b border-line/60 bg-raised/40 px-1.5">
          <button
            type="button"
            class="flex h-6 shrink-0 items-center gap-1 rounded px-2 text-[11px] transition"
            :class="activeTab === 'search' ? 'bg-primary/15 text-primary' : 'text-text-sub hover:bg-white/5'"
            @click="activeTab = 'search'"
          >
            <Search :size="11"/>
            搜索
          </button>
          <button
            type="button"
            class="flex h-6 shrink-0 items-center gap-1 rounded px-2 text-[11px] transition"
            :class="activeTab === 'doc' ? 'bg-primary/15 text-primary' : 'text-text-sub hover:bg-white/5'"
            @click="activeTab = 'doc'"
          >
            <FileText :size="11"/>
            文档
          </button>
          <button
            type="button"
            class="flex h-6 shrink-0 items-center gap-1 rounded px-2 text-[11px] transition"
            :class="activeTab === 'mapping' ? 'bg-primary/15 text-primary' : 'text-text-sub hover:bg-white/5'"
            @click="activeTab = 'mapping'"
          >
            <Braces :size="11"/>
            映射
          </button>
          <span v-if="currentIndex" class="ml-auto shrink-0 truncate font-mono text-[10px] text-text-dim" :title="currentIndex">
            {{ currentIndex }}
          </span>
        </div>

        <!-- 搜索 -->
        <div v-if="activeTab === 'search'" class="flex min-h-0 flex-1 flex-col overflow-hidden">
          <div class="shrink-0 space-y-1.5 border-b border-line/60 p-2">
            <div class="flex flex-wrap items-center gap-1.5">
              <span class="w-[42px] shrink-0 text-[10px] text-text-dim">索引</span>
              <input
                v-model="searchIndex"
                class="h-6 min-w-[160px] flex-1 rounded border border-line bg-canvas px-1.5 font-mono text-[11px] text-text-main outline-none placeholder:text-text-dim focus:border-primary/50"
                placeholder="_all (留空=全部索引), 支持通配如 logs-*"
              />
              <span class="text-[10px] text-text-dim">from</span>
              <input
                v-model.number="from"
                type="number"
                min="0"
                class="h-6 w-[64px] rounded border border-line bg-canvas px-1.5 text-[11px] text-text-main outline-none focus:border-primary/50"
              />
              <span class="text-[10px] text-text-dim">size</span>
              <input
                v-model.number="size"
                type="number"
                min="1"
                max="1000"
                class="h-6 w-[64px] rounded border border-line bg-canvas px-1.5 text-[11px] text-text-main outline-none focus:border-primary/50"
              />
            </div>
            <div class="flex items-center justify-between text-[10px] text-text-dim">
              <span>查询 DSL (JSON 请求体, 留空使用 match_all; from/size 以上方输入为准并覆盖 DSL 中同名字段)</span>
              <div class="flex shrink-0 items-center gap-1">
                <button
                  type="button"
                  class="h-5 rounded border border-line px-1.5 text-[10px] text-text-sub hover:border-primary/50 hover:text-primary"
                  @click="applyTemplate"
                >match_all 模板</button>
                <button
                  type="button"
                  class="h-5 rounded border border-line px-1.5 text-[10px] text-text-sub hover:border-primary/50 hover:text-primary"
                  @click="dslText = ''"
                >清空</button>
              </div>
            </div>
            <div class="h-[108px] shrink-0 overflow-hidden rounded border border-line">
              <JsonCodeEditor v-model="dslText" :font-size="11" placeholder='{"query":{"match_all":{}}}'/>
            </div>
            <div class="flex items-center gap-1.5">
              <NButton size="tiny" type="primary" :loading="searchBusy" @click="runSearch">
                <template #icon><Play :size="11"/></template>
                搜索
              </NButton>
              <span v-if="searchResult" class="text-[10px] text-text-dim">
                命中 {{ searchResult.total }} 条, 返回 {{ hits.length }} 条, 耗时 {{ searchResult.took }}ms
              </span>
              <span v-if="searchResult?.timedOut" class="text-[10px] text-warn">查询超时(timedOut)</span>
              <span v-if="searchResult?.shardsFailed" class="text-[10px] text-warn">分片失败 {{ searchResult.shardsFailed }}</span>
            </div>
          </div>

          <div class="flex min-h-0 flex-1 flex-col overflow-hidden">
            <div class="flex shrink-0 flex-wrap items-center gap-1.5 border-b border-line/60 bg-raised/30 px-2 py-1 text-[10px] text-text-dim">
              <span>命中结果</span>
              <div class="ml-auto flex items-center gap-1">
                <button
                  type="button"
                  class="flex h-5 items-center gap-1 rounded border border-line px-1.5 text-[10px] text-text-sub hover:border-primary/50 hover:text-primary"
                  title="复制全部命中结果(含 _source)"
                  @click="copyHits"
                >
                  <Copy :size="10"/>复制全部
                </button>
                <button
                  type="button"
                  class="h-5 rounded border border-line px-1.5 text-[10px] text-text-sub hover:border-primary/50 hover:text-primary"
                  title="将选中命中的 _source 载入文档标签编辑"
                  @click="editHitDoc"
                >编辑选中</button>
              </div>
            </div>
            <div v-if="searchErr" class="shrink-0 border-b border-danger/30 bg-danger/10 px-2 py-1 text-[11px] break-all text-danger">{{ searchErr }}</div>
            <div v-if="!searchResult && !searchErr" class="flex min-h-0 flex-1 items-center justify-center text-[11px] text-text-dim">
              填写索引与 DSL 后点击「搜索」
            </div>
            <div v-else-if="!hits.length" class="flex min-h-0 flex-1 items-center justify-center text-[11px] text-text-dim">
              无命中结果
            </div>
            <template v-else>
              <div class="min-h-0 flex-[3] overflow-hidden border-b border-line/60">
                <DataGrid
                  :columns="hitColumns"
                  :rows="hitRows"
                  :selected-row="selHit"
                  @update:selected-row="(i: number) => (selHit = i)"
                />
              </div>
              <div class="flex min-h-0 flex-[2] flex-col overflow-hidden">
                <div class="flex shrink-0 items-center gap-1 border-b border-line/60 bg-raised/30 px-2 py-1 text-[10px] text-text-dim">
                  <button
                    type="button"
                    class="h-5 rounded border px-1.5 text-[10px] transition"
                    :class="resultView === 'source' ? 'border-primary/50 bg-primary/15 text-primary' : 'border-line text-text-sub hover:text-primary'"
                    @click="resultView = 'source'"
                  >_source</button>
                  <button
                    v-if="hasAgg"
                    type="button"
                    class="h-5 rounded border px-1.5 text-[10px] transition"
                    :class="resultView === 'agg' ? 'border-primary/50 bg-primary/15 text-primary' : 'border-line text-text-sub hover:text-primary'"
                    @click="resultView = 'agg'"
                  >聚合结果</button>
                  <span v-if="selectedHit" class="ml-1 truncate font-mono">
                    {{ selectedHit.index }} / {{ selectedHit.id }}
                  </span>
                  <button
                    v-if="resultView === 'source'"
                    type="button"
                    class="ml-auto flex h-5 shrink-0 items-center gap-1 rounded border border-line px-1.5 text-[10px] text-text-sub hover:border-primary/50 hover:text-primary"
                    @click="copyText(selectedHitSource, '已复制 _source')"
                  >
                    <Copy :size="10"/>复制
                  </button>
                  <button
                    v-else
                    type="button"
                    class="ml-auto flex h-5 shrink-0 items-center gap-1 rounded border border-line px-1.5 text-[10px] text-text-sub hover:border-primary/50 hover:text-primary"
                    @click="copyText(aggPretty, '已复制聚合结果')"
                  >
                    <Copy :size="10"/>复制
                  </button>
                </div>
                <div class="min-h-0 flex-1 overflow-hidden">
                  <JsonCodeEditor v-if="resultView === 'source'" :model-value="selectedHitSource" readonly/>
                  <JsonCodeEditor v-else :model-value="aggPretty" readonly/>
                </div>
              </div>
            </template>
          </div>
        </div>

        <!-- 文档 -->
        <div v-else-if="activeTab === 'doc'" class="flex min-h-0 flex-1 flex-col overflow-hidden">
          <div class="flex shrink-0 flex-wrap items-end gap-1.5 border-b border-line/60 p-2">
            <label class="min-w-[140px] flex-1">
              <span class="text-[10px] text-text-dim">索引</span>
              <n-input v-model:value="docIndex" size="small" placeholder="索引名"/>
            </label>
            <label class="min-w-[140px] flex-1">
              <span class="text-[10px] text-text-dim">文档 _id</span>
              <n-input v-model:value="docID" size="small" placeholder="留空写入时由服务端生成"/>
            </label>
            <NButton size="small" :loading="docBusy" @click="loadDoc">
              <template #icon><Search :size="11"/></template>
              读取
            </NButton>
          </div>

          <div class="flex min-h-0 flex-1 flex-col gap-2 overflow-auto p-2">
            <div v-if="docErr" class="shrink-0 rounded border border-danger/40 bg-danger/10 px-2 py-1 text-[11px] break-all text-danger">{{ docErr }}</div>
            <div v-if="docMsg" class="shrink-0 rounded border border-line/60 bg-raised/30 px-2 py-1 text-[11px] break-all text-text-sub">
              {{ docMsg }}
              <span v-if="docInfo?.found && docInfo?.index" class="ml-1 font-mono text-[10px] text-text-dim">
                ({{ docInfo.index }}/{{ docInfo.id }})
              </span>
            </div>

            <div class="flex shrink-0 items-center gap-2">
              <n-radio-group v-model:value="docMode" size="small">
                <n-radio-button value="index">新增/覆盖文档</n-radio-button>
                <n-radio-button value="update">局部更新</n-radio-button>
              </n-radio-group>
              <span class="text-[10px] text-text-dim">
                {{ docMode === 'index'
                  ? '填写完整文档 JSON; 有 _id 时覆盖写入(PUT), 无 _id 时新增(POST 自动生成)'
                  : '填写需局部更新的字段 JSON(仅包含要修改/新增的字段), 必须指定 _id' }}
              </span>
            </div>

            <template v-if="docMode === 'index'">
              <div class="min-h-[160px] flex-1 overflow-hidden rounded border border-line">
                <JsonCodeEditor v-model="docSource" placeholder='{"title":"hello","content":"world"}'/>
              </div>
              <div class="flex shrink-0 flex-wrap items-center gap-2">
                <NButton size="small" type="primary" :loading="docBusy" @click="askWriteDoc">
                  <template #icon><Save :size="11"/></template>
                  {{ docID.trim() ? '覆盖写入文档' : '新增文档' }}
                </NButton>
                <NButton size="small" :loading="docBusy" @click="askDeleteDoc">
                  <template #icon><Trash2 :size="11"/></template>
                  删除文档
                </NButton>
                <span class="text-[10px] text-text-dim">所有写入/删除操作均需二次确认</span>
              </div>
            </template>
            <template v-else>
              <div class="min-h-[160px] flex-1 overflow-hidden rounded border border-line">
                <JsonCodeEditor v-model="docPartial" placeholder='{"field":"new value"}'/>
              </div>
              <div class="flex shrink-0 flex-wrap items-center gap-2">
                <NButton size="small" type="primary" :loading="docBusy" @click="askUpdateDoc">
                  <template #icon><Save :size="11"/></template>
                  局部更新文档
                </NButton>
                <NButton size="small" :loading="docBusy" @click="askDeleteDoc">
                  <template #icon><Trash2 :size="11"/></template>
                  删除文档
                </NButton>
                <span class="text-[10px] text-text-dim">局部更新/删除均需指定 _id 并二次确认</span>
              </div>
            </template>
          </div>
        </div>

        <!-- 映射 -->
        <div v-else class="flex min-h-0 flex-1 flex-col overflow-hidden">
          <div class="flex shrink-0 flex-wrap items-end gap-1.5 border-b border-line/60 p-2">
            <label class="min-w-[160px] flex-1">
              <span class="text-[10px] text-text-dim">索引</span>
              <n-input v-model:value="mapIndex" size="small" placeholder="索引名"/>
            </label>
            <NButton size="small" type="primary" :loading="mappingBusy" @click="loadMapping">
              <template #icon><RefreshCw :size="11"/></template>
              加载映射
            </NButton>
          </div>
          <div v-if="mappingErr" class="shrink-0 border-b border-danger/30 bg-danger/10 px-2 py-1 text-[11px] break-all text-danger">{{ mappingErr }}</div>
          <div v-if="!mapping && !mappingErr" class="flex min-h-0 flex-1 flex-col items-center justify-center gap-1.5 text-center">
            <Braces :size="22" class="text-text-dim"/>
            <span class="text-[12px] text-text-sub">输入或选择索引后点击「加载映射」</span>
            <span class="text-[10px] text-text-dim">展示索引的 mappings 与 settings</span>
          </div>
          <div v-else-if="mapping" class="grid min-h-0 flex-1 grid-cols-2 gap-2 overflow-hidden p-2">
            <div class="flex min-h-0 flex-col overflow-hidden rounded border border-line">
              <div class="flex shrink-0 items-center justify-between border-b border-line/60 bg-raised/30 px-2 py-1 text-[11px] text-text-dim">
                <span>mappings</span>
                <button
                  type="button"
                  class="flex h-5 items-center gap-1 rounded border border-line px-1.5 text-[10px] text-text-sub hover:border-primary/50 hover:text-primary"
                  @click="copyText(mapPretty, '已复制 mappings')"
                >
                  <Copy :size="10"/>复制
                </button>
              </div>
              <div class="min-h-0 flex-1 overflow-hidden">
                <JsonCodeEditor :model-value="mapPretty" readonly/>
              </div>
            </div>
            <div class="flex min-h-0 flex-col overflow-hidden rounded border border-line">
              <div class="flex shrink-0 items-center justify-between border-b border-line/60 bg-raised/30 px-2 py-1 text-[11px] text-text-dim">
                <span>settings</span>
                <button
                  type="button"
                  class="flex h-5 items-center gap-1 rounded border border-line px-1.5 text-[10px] text-text-sub hover:border-primary/50 hover:text-primary"
                  @click="copyText(settingsPretty, '已复制 settings')"
                >
                  <Copy :size="10"/>复制
                </button>
              </div>
              <div class="min-h-0 flex-1 overflow-hidden">
                <JsonCodeEditor :model-value="settingsPretty" readonly/>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- 新建索引弹窗 -->
    <ModalFrame v-model:show="createOpen" title="新建索引" :width="540" max-height="78vh">
      <div class="flex flex-col gap-2 text-[12px]">
        <label>
          <span class="text-text-dim">索引名称</span>
          <n-input v-model:value="createForm.name" size="small" placeholder="如 logs-2026.01"/>
        </label>
        <label>
          <span class="text-text-dim">索引配置 (可选 JSON 对象: settings / mappings; 留空创建默认索引)</span>
          <textarea
            v-model="createForm.body"
            rows="9"
            spellcheck="false"
            class="w-full resize-y rounded border border-line bg-canvas p-2 font-mono text-[12px] leading-4 text-text-main outline-none focus:border-primary/50"
          ></textarea>
        </label>
        <div class="text-[10px] leading-4 text-text-dim">
          索引名必须小写, 不能包含通配符 *、逗号、空白, 且不能以 _、-、+ 开头。
        </div>
      </div>
      <template #footer>
        <NButton size="small" :disabled="createBusy" @click="createOpen = false">取消</NButton>
        <NButton size="small" type="primary" :loading="createBusy" @click="doCreateIndex">创建索引</NButton>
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
