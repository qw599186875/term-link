<script lang="ts">
import type {Component} from 'vue'

export interface DataTreeNode {
  key: string
  label: string
  kind?: string
  icon?: Component
  iconColor?: string
  badge?: string
  /** false 表示叶子节点(无展开按钮, 双击仅触发 activate) */
  expandable?: boolean
  /** 父级组件携带的业务数据(数据库/模式/对象类型/名称等) */
  data?: Record<string, any>
  /** 节点附加提示(悬停 title) */
  tip?: string
}
</script>

<script lang="ts" setup>
// 通用懒加载对象树: 连接 → 数据库/模式 → 分类 → 对象, 支持搜索、刷新、右键菜单。
// 不同数据源(SQL/Redis/Mongo/ES/MQ)共用本组件, 通过 loadChildren 回调决定层级语义。
import {computed, reactive, ref, watch} from 'vue'
import {useMessage} from 'naive-ui'
import {ChevronRight, RotateCw, Search, X} from 'lucide-vue-next'
import ContextMenu, {type MenuItem} from '@/components/common/ContextMenu.vue'
import {ClipboardSetText} from '@/bridge'

const props = withDefaults(defineProps<{
  roots: DataTreeNode[]
  loadChildren: (node: DataTreeNode) => Promise<DataTreeNode[]>
  contextItems?: (node: DataTreeNode) => MenuItem[]
  loading?: boolean
  searchPlaceholder?: string
  /** 变化时清空已加载的子节点与展开状态(父组件刷新根节点后递增) */
  reloadKey?: number
  /** 是否显示顶部搜索/刷新工具条 */
  toolbar?: boolean
}>(), {
  loading: false,
  searchPlaceholder: '搜索…',
  reloadKey: 0,
  toolbar: true
})

const emit = defineEmits<{
  select: [node: DataTreeNode]
  activate: [node: DataTreeNode]
  refresh: []
}>()

interface VisibleRow {
  type: 'node' | 'loading' | 'error' | 'empty'
  node?: DataTreeNode
  depth: number
  key: string
  text?: string
}

const message = useMessage()
const menu = ref<InstanceType<typeof ContextMenu> | null>(null)
const rootsLocal = ref<DataTreeNode[]>([])
const childrenMap = reactive(new Map<string, DataTreeNode[]>())
const expanded = reactive(new Set<string>())
const loadingSet = reactive(new Set<string>())
const errors = reactive(new Map<string, string>())
const selectedKey = ref('')
const search = ref('')

function rootsSignature(list: DataTreeNode[]): string {
  return list.map((n) => n.key).join('\u0001')
}

function clearLoadedState() {
  childrenMap.clear()
  expanded.clear()
  loadingSet.clear()
  errors.clear()
}

watch(
  () => props.roots,
  (list) => {
    const next = list ? list.slice() : []
    const changed = rootsSignature(next) !== rootsSignature(rootsLocal.value)
    rootsLocal.value = next
    if (changed) clearLoadedState()
  },
  {immediate: true}
)

watch(
  () => props.reloadKey,
  () => clearLoadedState()
)

async function loadChildrenOf(node: DataTreeNode, force = false) {
  if (node.expandable === false) return
  if (!force && (childrenMap.has(node.key) || loadingSet.has(node.key))) return
  loadingSet.add(node.key)
  errors.delete(node.key)
  try {
    const children = await props.loadChildren(node)
    childrenMap.set(node.key, children || [])
  } catch (e) {
    errors.set(node.key, e instanceof Error ? e.message : String(e))
  } finally {
    loadingSet.delete(node.key)
  }
}

function toggle(node: DataTreeNode) {
  if (node.expandable === false) return
  if (expanded.has(node.key)) {
    expanded.delete(node.key)
    return
  }
  expanded.add(node.key)
  if (!childrenMap.has(node.key)) void loadChildrenOf(node)
}

function selectNode(node: DataTreeNode) {
  selectedKey.value = node.key
  emit('select', node)
}

function activateNode(node: DataTreeNode) {
  if (node.expandable !== false) toggle(node)
  emit('activate', node)
}

interface FilteredNode {
  node: DataTreeNode
  depth: number
  children: FilteredNode[]
}

function buildFiltered(list: DataTreeNode[], depth: number, q: string): FilteredNode[] {
  const out: FilteredNode[] = []
  for (const n of list) {
    const selfMatch = n.label.toLowerCase().includes(q) || (n.kind || '').toLowerCase().includes(q)
    const loaded = childrenMap.get(n.key) || []
    if (selfMatch) {
      out.push({node: n, depth, children: buildFiltered(loaded, depth + 1, q)})
    } else {
      const kids = buildFiltered(loaded, depth + 1, q)
      if (kids.length) out.push({node: n, depth, children: kids})
    }
  }
  return out
}

const visibleRows = computed<VisibleRow[]>(() => {
  const rows: VisibleRow[] = []
  const q = search.value.trim().toLowerCase()
  if (q) {
    const flattenFiltered = (nodes: FilteredNode[]) => {
      for (const fn of nodes) {
        rows.push({type: 'node', node: fn.node, depth: fn.depth, key: fn.node.key})
        if (fn.children.length) flattenFiltered(fn.children)
      }
    }
    flattenFiltered(buildFiltered(rootsLocal.value, 0, q))
    return rows
  }
  const flatten = (list: DataTreeNode[], depth: number) => {
    for (const n of list) {
      rows.push({type: 'node', node: n, depth, key: n.key})
      if (expanded.has(n.key)) {
        if (loadingSet.has(n.key)) {
          rows.push({type: 'loading', depth: depth + 1, key: n.key + ':loading'})
        } else if (errors.has(n.key)) {
          rows.push({type: 'error', depth: depth + 1, key: n.key + ':err', text: errors.get(n.key)})
        } else {
          const kids = childrenMap.get(n.key)
          if (kids && kids.length) flatten(kids, depth + 1)
          else if (kids) rows.push({type: 'empty', depth: depth + 1, key: n.key + ':empty'})
        }
      }
    }
  }
  flatten(rootsLocal.value, 0)
  return rows
})

function isExpanded(node: DataTreeNode): boolean {
  return Boolean(search.value.trim()) || expanded.has(node.key)
}

function onContext(ev: MouseEvent, node: DataTreeNode) {
  const items: MenuItem[] = props.contextItems ? props.contextItems(node) : []
  items.push({divider: true})
  items.push({
    label: '复制名称',
    onClick: async () => {
      try {
        await ClipboardSetText(node.label)
        message.success('已复制名称')
      } catch (e) {
        message.error(String(e))
      }
    }
  })
  menu.value?.show(ev, items)
}

function reload() {
  clearLoadedState()
  if (props.roots.length) {
    for (const n of props.roots) {
      if (n.expandable !== false && expanded.has(n.key)) void loadChildrenOf(n, true)
    }
  }
  emit('refresh')
}

function clearLoaded() {
  clearLoadedState()
}

function selectByKey(key: string) {
  selectedKey.value = key
}

defineExpose({reload, clearLoaded, selectByKey})
</script>

<template>
  <div class="flex h-full min-w-0 flex-col overflow-hidden">
    <div v-if="props.toolbar" class="flex shrink-0 items-center gap-1 border-b border-line/60 px-1.5 py-1">
      <div class="flex h-6 min-w-0 flex-1 items-center gap-1 rounded border border-line bg-canvas px-1.5 focus-within:border-primary/50">
        <Search :size="11" class="shrink-0 text-text-dim"/>
        <input
          v-model="search"
          class="h-full min-w-0 flex-1 bg-transparent text-[11px] text-text-main outline-none placeholder:text-text-dim"
          :placeholder="props.searchPlaceholder"
        />
        <button v-if="search" type="button" class="shrink-0 text-text-dim hover:text-text-main" title="清除搜索" @click="search = ''">
          <X :size="11"/>
        </button>
      </div>
      <button
        type="button"
        class="flex h-6 w-6 shrink-0 items-center justify-center rounded border border-line text-text-dim transition hover:border-primary/50 hover:text-primary"
        title="刷新"
        @click="reload"
      >
        <RotateCw :size="12" :class="props.loading ? 'animate-spin' : ''"/>
      </button>
    </div>

    <div class="min-h-0 flex-1 overflow-auto py-1">
      <div v-if="props.loading && !rootsLocal.length" class="px-2 py-3 text-center text-[11px] text-text-dim">加载中…</div>
      <div v-else-if="!visibleRows.length" class="px-2 py-3 text-center text-[11px] text-text-dim">
        {{ search ? '无匹配节点' : '暂无数据' }}
      </div>
      <template v-for="row in visibleRows" :key="row.key">
        <div
          v-if="row.type === 'node' && row.node"
          class="flex h-6 cursor-default items-center gap-1 pr-2 text-[12px] transition-colors"
          :class="selectedKey === row.node.key ? 'bg-primary/15 text-primary' : 'text-text-sub hover:bg-white/5'"
          :style="{paddingLeft: 6 + row.depth * 12 + 'px'}"
          :title="row.node.tip || row.node.label"
          @click="selectNode(row.node)"
          @dblclick="activateNode(row.node)"
          @contextmenu.prevent="onContext($event, row.node)"
        >
          <button
            v-if="row.node.expandable !== false"
            type="button"
            class="flex h-4 w-4 shrink-0 items-center justify-center rounded text-text-dim hover:bg-white/10 hover:text-text-main"
            @click.stop="toggle(row.node)"
          >
            <ChevronRight :size="11" class="transition-transform" :class="isExpanded(row.node) ? 'rotate-90' : ''"/>
          </button>
          <span v-else class="w-4 shrink-0"/>
          <component
            :is="row.node.icon"
            v-if="row.node.icon"
            :size="13"
            class="shrink-0"
            :style="{color: row.node.iconColor || 'inherit'}"
          />
          <span class="min-w-0 flex-1 truncate">{{ row.node.label }}</span>
          <span v-if="row.node.badge" class="shrink-0 rounded bg-raised px-1 text-[10px] text-text-dim">{{ row.node.badge }}</span>
          <span v-if="row.node.data?.type" class="shrink-0 text-[10px] text-text-dim">{{ row.node.data.type }}</span>
        </div>
        <div
          v-else-if="row.type === 'loading'"
          class="flex h-6 items-center text-[11px] text-text-dim"
          :style="{paddingLeft: 6 + row.depth * 12 + 16 + 'px'}"
        >加载中…</div>
        <div
          v-else-if="row.type === 'error'"
          class="flex min-h-6 items-start py-0.5 pr-2 text-[11px] break-all text-danger"
          :style="{paddingLeft: 6 + row.depth * 12 + 16 + 'px'}"
        >{{ row.text || '加载失败' }}</div>
        <div
          v-else-if="row.type === 'empty'"
          class="flex h-6 items-center text-[11px] text-text-dim"
          :style="{paddingLeft: 6 + row.depth * 12 + 16 + 'px'}"
        >（空）</div>
      </template>
    </div>
    <ContextMenu ref="menu"/>
  </div>
</template>
