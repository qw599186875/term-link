<script lang="ts" setup>
// SQL 对象详情面板: 表/视图展示列、主键、索引、触发器与 DDL; 视图/函数/存储过程/触发器/事件展示定义文本。
import {computed, ref, watch} from 'vue'
import {NButton, useMessage} from 'naive-ui'
import {Copy, RefreshCw, X} from 'lucide-vue-next'
import {ClipboardSetText, SqlGetObjectDefinition, SqlGetTableMeta} from '@/bridge'
import {model} from '@/bridge/models'

const props = defineProps<{
  connectionId: string
  database?: string
  schema?: string
  objectType: string
  name: string
  connected: boolean
}>()

const message = useMessage()

const loading = ref(false)
const errorText = ref('')
const meta = ref<model.SqlTableMeta | null>(null)
const definition = ref<model.SqlObjectDefinition | null>(null)
const subTab = ref('columns')

const TYPE_LABELS: Record<string, string> = {
  table: '表',
  view: '视图',
  function: '函数',
  procedure: '存储过程',
  trigger: '触发器',
  event: '事件'
}

const typeLabel = computed(() => TYPE_LABELS[props.objectType] || props.objectType)
const isView = computed(() => props.objectType === 'view')
const isTableLike = computed(() => props.objectType === 'table' || props.objectType === 'view')

const fullPath = computed(() => {
  const parts: string[] = []
  if (props.database) parts.push(props.database)
  if (props.schema && props.schema !== props.database) parts.push(props.schema)
  parts.push(props.name)
  return parts.join('.')
})

const columns = computed(() => meta.value?.columns || [])
const indexes = computed(() => meta.value?.indexes || [])
const triggers = computed(() => meta.value?.triggers || [])
const ddl = computed(() => meta.value?.ddl || '')

const subTabs = computed<{key: string; label: string}[]>(() => {
  const arr: {key: string; label: string}[] = []
  if (meta.value) {
    arr.push({key: 'columns', label: `列 (${columns.value.length})`})
    if (isView.value) {
      arr.push({key: 'definition', label: '定义'})
    } else {
      arr.push({key: 'indexes', label: `索引 (${indexes.value.length})`})
      arr.push({key: 'triggers', label: `触发器 (${triggers.value.length})`})
      arr.push({key: 'ddl', label: 'DDL'})
    }
  } else if (definition.value) {
    arr.push({key: 'definition', label: '定义'})
  }
  return arr
})

function errText(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
}

async function load() {
  meta.value = null
  definition.value = null
  errorText.value = ''
  if (!props.connected) {
    errorText.value = '数据库尚未连接'
    return
  }
  loading.value = true
  try {
    const db = props.database || ''
    const sc = props.schema || ''
    if (isTableLike.value) {
      try {
        meta.value = await SqlGetTableMeta(props.connectionId, db, sc, props.name)
      } catch (e) {
        if (!isView.value) throw e
      }
      if (isView.value) {
        try {
          definition.value = await SqlGetObjectDefinition(props.connectionId, db, sc, 'view', props.name)
        } catch (e) {
          if (!meta.value) throw e
        }
      }
    } else {
      definition.value = await SqlGetObjectDefinition(props.connectionId, db, sc, props.objectType, props.name)
    }
    subTab.value = subTabs.value[0]?.key || 'columns'
  } catch (e) {
    errorText.value = errText(e)
  } finally {
    loading.value = false
  }
}

watch(
  () => [props.connectionId, props.objectType, props.name, props.database, props.schema, props.connected],
  () => void load(),
  {immediate: true}
)

async function copyText(text: string) {
  if (!text) return
  try {
    await ClipboardSetText(text)
    message.success('已复制')
  } catch (e) {
    message.error(String(e))
  }
}

function nullableLabel(v: boolean): string {
  return v ? '是' : '否'
}
</script>

<template>
  <div class="flex h-full min-h-0 flex-col overflow-hidden bg-panel">
    <!-- 顶栏 -->
    <div class="flex h-8 shrink-0 items-center gap-2 border-b border-line/60 bg-raised/60 px-2 text-[11px]">
      <span class="rounded bg-primary/15 px-1.5 py-0.5 text-[10px] text-primary">{{ typeLabel }}</span>
      <span class="min-w-0 truncate font-semibold text-text-main" :title="fullPath">{{ props.name }}</span>
      <span v-if="fullPath !== props.name" class="min-w-0 truncate text-[10px] text-text-dim" :title="fullPath">{{ fullPath }}</span>
      <span v-if="meta?.comment" class="min-w-0 truncate text-[10px] text-text-dim" :title="meta.comment">{{ meta.comment }}</span>
      <NButton size="tiny" class="ml-auto" :loading="loading" :disabled="!props.connected" title="刷新详情" @click="load">
        <template #icon><RefreshCw :size="11"/></template>
        刷新
      </NButton>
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

    <div v-if="loading" class="flex flex-1 items-center justify-center text-[12px] text-text-dim">加载中…</div>

    <div v-else class="flex min-h-0 flex-1 flex-col overflow-hidden">
      <!-- 表/视图结构 -->
      <template v-if="isTableLike && meta">
        <div class="flex h-7 shrink-0 items-center gap-1 border-b border-line/60 bg-raised/40 px-2">
          <button
            v-for="t in subTabs"
            :key="t.key"
            type="button"
            class="flex h-5 items-center rounded px-2 text-[11px] transition"
            :class="subTab === t.key ? 'bg-primary/15 text-primary' : 'text-text-sub hover:bg-white/5'"
            @click="subTab = t.key"
          >
            {{ t.label }}
          </button>
        </div>

        <div class="min-h-0 flex-1 overflow-auto">
          <!-- 列 -->
          <table v-if="subTab === 'columns'" class="w-full border-collapse text-[11px]">
            <thead>
              <tr>
                <th class="sticky top-0 z-10 border-b border-line bg-raised px-2 py-1 text-left font-semibold text-text-sub">#</th>
                <th class="sticky top-0 z-10 border-b border-line bg-raised px-2 py-1 text-left font-semibold text-text-sub">列名</th>
                <th class="sticky top-0 z-10 border-b border-line bg-raised px-2 py-1 text-left font-semibold text-text-sub">类型</th>
                <th class="sticky top-0 z-10 border-b border-line bg-raised px-2 py-1 text-left font-semibold text-text-sub">可空</th>
                <th class="sticky top-0 z-10 border-b border-line bg-raised px-2 py-1 text-left font-semibold text-text-sub">默认值</th>
                <th class="sticky top-0 z-10 border-b border-line bg-raised px-2 py-1 text-left font-semibold text-text-sub">键/自增</th>
                <th class="sticky top-0 z-10 border-b border-line bg-raised px-2 py-1 text-left font-semibold text-text-sub">注释</th>
              </tr>
            </thead>
            <tbody>
              <tr v-if="!columns.length">
                <td colspan="7" class="py-6 text-center text-[12px] text-text-dim">无列信息</td>
              </tr>
              <tr v-for="(col, i) in columns" :key="col.name" class="hover:bg-white/[0.03]">
                <td class="border-b border-line/40 px-2 py-0.5 text-right text-text-dim tabular-nums">{{ i + 1 }}</td>
                <td class="border-b border-line/40 px-2 py-0.5 font-medium whitespace-nowrap text-text-main">{{ col.name }}</td>
                <td class="border-b border-line/40 px-2 py-0.5 font-mono text-[10px] whitespace-nowrap text-text-sub">{{ col.dataType }}</td>
                <td class="border-b border-line/40 px-2 py-0.5 text-text-sub">{{ nullableLabel(col.nullable) }}</td>
                <td class="max-w-[220px] truncate border-b border-line/40 px-2 py-0.5 font-mono text-[10px] text-text-dim" :title="col.defaultValue">
                  {{ col.defaultValue || '-' }}
                </td>
                <td class="border-b border-line/40 px-2 py-0.5 whitespace-nowrap">
                  <span v-if="col.isPrimaryKey" class="mr-1 rounded bg-warn/15 px-1 text-[9px] text-warn">PK</span>
                  <span v-if="col.autoIncrement" class="rounded bg-primary/15 px-1 text-[9px] text-primary">自增</span>
                  <span v-if="!col.isPrimaryKey && !col.autoIncrement" class="text-text-dim">-</span>
                </td>
                <td class="max-w-[260px] truncate border-b border-line/40 px-2 py-0.5 text-[10px] text-text-dim" :title="col.comment">
                  {{ col.comment || '' }}
                </td>
              </tr>
            </tbody>
          </table>

          <!-- 索引 -->
          <table v-else-if="subTab === 'indexes'" class="w-full border-collapse text-[11px]">
            <thead>
              <tr>
                <th class="sticky top-0 z-10 border-b border-line bg-raised px-2 py-1 text-left font-semibold text-text-sub">索引名</th>
                <th class="sticky top-0 z-10 border-b border-line bg-raised px-2 py-1 text-left font-semibold text-text-sub">列</th>
                <th class="sticky top-0 z-10 border-b border-line bg-raised px-2 py-1 text-left font-semibold text-text-sub">属性</th>
                <th class="sticky top-0 z-10 border-b border-line bg-raised px-2 py-1 text-left font-semibold text-text-sub">类型</th>
              </tr>
            </thead>
            <tbody>
              <tr v-if="!indexes.length">
                <td colspan="4" class="py-6 text-center text-[12px] text-text-dim">无索引</td>
              </tr>
              <tr v-for="idx in indexes" :key="idx.name" class="hover:bg-white/[0.03]">
                <td class="border-b border-line/40 px-2 py-0.5 font-medium whitespace-nowrap text-text-main">{{ idx.name }}</td>
                <td class="border-b border-line/40 px-2 py-0.5 font-mono text-[10px] text-text-sub">{{ (idx.columns || []).join(', ') }}</td>
                <td class="border-b border-line/40 px-2 py-0.5 whitespace-nowrap">
                  <span v-if="idx.primary" class="mr-1 rounded bg-warn/15 px-1 text-[9px] text-warn">主键</span>
                  <span v-if="idx.unique && !idx.primary" class="rounded bg-info/15 px-1 text-[9px] text-info">唯一</span>
                  <span v-if="!idx.primary && !idx.unique" class="text-text-dim">-</span>
                </td>
                <td class="border-b border-line/40 px-2 py-0.5 text-[10px] text-text-dim">{{ idx.type || '-' }}</td>
              </tr>
            </tbody>
          </table>

          <!-- 触发器 -->
          <table v-else-if="subTab === 'triggers'" class="w-full border-collapse text-[11px]">
            <thead>
              <tr>
                <th class="sticky top-0 z-10 border-b border-line bg-raised px-2 py-1 text-left font-semibold text-text-sub">名称</th>
                <th class="sticky top-0 z-10 border-b border-line bg-raised px-2 py-1 text-left font-semibold text-text-sub">时机</th>
                <th class="sticky top-0 z-10 border-b border-line bg-raised px-2 py-1 text-left font-semibold text-text-sub">事件</th>
                <th class="sticky top-0 z-10 border-b border-line bg-raised px-2 py-1 text-left font-semibold text-text-sub">表</th>
              </tr>
            </thead>
            <tbody>
              <tr v-if="!triggers.length">
                <td colspan="4" class="py-6 text-center text-[12px] text-text-dim">无触发器</td>
              </tr>
              <tr v-for="tr in triggers" :key="tr.name" class="hover:bg-white/[0.03]">
                <td class="border-b border-line/40 px-2 py-0.5 font-medium whitespace-nowrap text-text-main">{{ tr.name }}</td>
                <td class="border-b border-line/40 px-2 py-0.5 text-text-sub">{{ tr.timing || '-' }}</td>
                <td class="border-b border-line/40 px-2 py-0.5 text-text-sub">{{ tr.event || '-' }}</td>
                <td class="border-b border-line/40 px-2 py-0.5 text-text-sub">{{ tr.table || '-' }}</td>
              </tr>
            </tbody>
          </table>

          <!-- DDL -->
          <div v-else-if="subTab === 'ddl'" class="p-2">
            <div class="mb-1.5 flex items-center gap-2">
              <span class="text-[11px] text-text-dim">建表 / 视图 DDL</span>
              <button
                v-if="ddl"
                type="button"
                class="ml-auto flex h-5 items-center gap-1 rounded border border-line px-1.5 text-[10px] text-text-sub hover:border-primary/50 hover:text-primary"
                @click="copyText(ddl)"
              >
                <Copy :size="10"/>复制 DDL
              </button>
            </div>
            <pre v-if="ddl" class="overflow-auto rounded border border-line bg-canvas p-2 font-mono text-[11px] leading-4 whitespace-pre-wrap text-text-main select-text">{{ ddl }}</pre>
            <div v-else class="rounded border border-line/60 bg-canvas/40 px-3 py-2 text-[11px] text-text-dim">未获取到 DDL</div>
          </div>

          <!-- 视图定义 -->
          <div v-else-if="subTab === 'definition'" class="p-2">
            <div
              v-if="definition && definition.supported === false"
              class="rounded border border-warn/40 bg-warn/10 px-2 py-1.5 text-[11px] text-warn"
            >
              {{ definition.message || '当前数据库不支持查看该对象定义' }}
            </div>
            <template v-else>
              <div class="mb-1.5 flex items-center gap-2">
                <span class="text-[11px] text-text-dim">视图定义</span>
                <button
                  v-if="definition?.definition"
                  type="button"
                  class="ml-auto flex h-5 items-center gap-1 rounded border border-line px-1.5 text-[10px] text-text-sub hover:border-primary/50 hover:text-primary"
                  @click="copyText(definition?.definition || '')"
                >
                  <Copy :size="10"/>复制定义
                </button>
              </div>
              <pre
                v-if="definition?.definition"
                class="overflow-auto rounded border border-line bg-canvas p-2 font-mono text-[11px] leading-4 whitespace-pre-wrap text-text-main select-text"
              >{{ definition.definition }}</pre>
              <div v-else class="rounded border border-line/60 bg-canvas/40 px-3 py-2 text-[11px] text-text-dim">（定义内容为空）</div>
            </template>
          </div>
        </div>
      </template>

      <!-- 函数/存储过程/触发器/事件定义 -->
      <template v-else-if="definition">
        <div class="flex min-h-0 flex-1 flex-col overflow-hidden p-2">
          <div v-if="definition.supported === false" class="rounded border border-warn/40 bg-warn/10 px-2 py-2 text-[11px] leading-4 text-warn">
            {{ definition.message || '当前数据库不支持查看该对象定义' }}
          </div>
          <template v-else>
            <div class="mb-1.5 flex shrink-0 items-center gap-2">
              <span class="text-[11px] text-text-dim">{{ typeLabel }}定义 · {{ definition.name || props.name }}</span>
              <button
                v-if="definition.definition"
                type="button"
                class="ml-auto flex h-5 items-center gap-1 rounded border border-line px-1.5 text-[10px] text-text-sub hover:border-primary/50 hover:text-primary"
                @click="copyText(definition.definition || '')"
              >
                <Copy :size="10"/>复制定义
              </button>
            </div>
            <pre
              v-if="definition.definition"
              class="min-h-0 flex-1 overflow-auto rounded border border-line bg-canvas p-2 font-mono text-[11px] leading-4 whitespace-pre-wrap text-text-main select-text"
            >{{ definition.definition }}</pre>
            <div v-else class="rounded border border-line/60 bg-canvas/40 px-3 py-2 text-[11px] text-text-dim">（定义内容为空）</div>
          </template>
        </div>
      </template>

      <div v-else-if="!loading && !errorText" class="flex flex-1 items-center justify-center text-[12px] text-text-dim">暂无详情</div>
    </div>
  </div>
</template>
