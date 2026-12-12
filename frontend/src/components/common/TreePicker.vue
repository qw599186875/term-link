<script lang="ts" setup>
/**
 * 只读树形选择器: 用于命令/宏/笔记/会话的选择(文件夹仅用于分组, 不可选)。
 * - 叶子按 folderPath 建树, 文件夹可展开/收起; 搜索时自动展开并匹配名称与路径。
 * - 单选(圆形高亮) / 多选(复选框); 无右键、无拖拽、无管理动作。
 */
import {computed, reactive, ref, watch} from 'vue'
import {ChevronDown, ChevronRight, Folder, Search} from 'lucide-vue-next'
import type {PickerItem} from './picker'
import {collectFolderPaths, normalizeFolderPath, parentFolderOf} from '@/utils/folderTree'

const props = withDefaults(defineProps<{
  items: PickerItem[]
  folders?: string[]
  selected: string[]
  multiple?: boolean
  searchPlaceholder?: string
  emptyText?: string
}>(), {
  multiple: false,
  searchPlaceholder: '搜索名称或路径…',
  emptyText: '没有可选项'
})

const emit = defineEmits<{
  'update:selected': [v: string[]]
}>()

const filter = ref('')
const expanded = reactive<Record<string, boolean>>({})

interface LeafRow {
  kind: 'l'
  item: PickerItem
  depth: number
}
interface FolderRow {
  kind: 'f'
  path: string
  name: string
  depth: number
}

const normalized = computed<PickerItem[]>(() =>
  props.items.map((it) => ({...it, folderPath: normalizeFolderPath(it.folderPath)}))
)

function matches(it: PickerItem, q: string): boolean {
  if (!q) return true
  const hay = (it.name + ' ' + (it.folderPath || '')).toLowerCase()
  return hay.includes(q)
}

function folderName(path: string): string {
  return path.split('/').filter(Boolean).pop() || '/'
}

const rows = computed<Array<LeafRow | FolderRow>>(() => {
  const q = filter.value.trim().toLowerCase()
  const forceOpen = q !== ''
  const folders = collectFolderPaths([
    ...(props.folders || []),
    ...normalized.value.map((i) => i.folderPath || '')
  ])
  const subFolders = new Map<string, string[]>()
  for (const f of folders) {
    const parent = parentFolderOf(f)
    subFolders.set(parent, [...(subFolders.get(parent) || []), f])
  }
  const leavesAt = new Map<string, PickerItem[]>()
  for (const it of normalized.value) {
    const parent = it.folderPath || ''
    leavesAt.set(parent, [...(leavesAt.get(parent) || []), it])
  }

  /** 搜索时判断该文件夹子树内是否有匹配(含文件夹名本身)。 */
  const subtreeMatches = (folder: string): boolean => {
    if (folder.toLowerCase().includes(q)) return true
    if ((leavesAt.get(folder) || []).some((it) => matches(it, q))) return true
    return (subFolders.get(folder) || []).some((f) => subtreeMatches(f))
  }

  const out: Array<LeafRow | FolderRow> = []
  const pushLeaves = (folder: string, depth: number) => {
    const list = (leavesAt.get(folder) || [])
      .filter((it) => matches(it, q))
      .slice()
      .sort((a, b) => (a.sortOrder ?? 0) - (b.sortOrder ?? 0) || a.name.localeCompare(b.name))
    for (const it of list) out.push({kind: 'l', item: it, depth})
  }
  // 先渲染子文件夹(展开时递归, 再追加该文件夹自身的叶子), 最后渲染根层叶子
  const walk = (parent: string, depth: number) => {
    for (const f of subFolders.get(parent) || []) {
      if (q && !subtreeMatches(f)) continue
      out.push({kind: 'f', path: f, name: folderName(f), depth})
      if (forceOpen || expanded[f] === true) walk(f, depth + 1)
    }
    pushLeaves(parent, depth)
  }
  walk('', 0)
  return out
})

/** 展开已选条目所在的全部祖先文件夹。 */
function expandSelected(ids: string[]) {
  for (const id of ids) {
    let p = normalized.value.find((it) => it.id === id)?.folderPath || ''
    while (p) {
      expanded[p] = true
      p = parentFolderOf(p)
    }
  }
}

watch(() => props.selected, (v) => expandSelected(v || []), {immediate: true})
watch(normalized, () => expandSelected(props.selected || []))

function isOpen(path: string): boolean {
  return expanded[path] === true
}

function toggleFolder(path: string) {
  expanded[path] = !isOpen(path)
}

function isSelected(id: string): boolean {
  return props.selected.includes(id)
}

function toggleLeaf(it: PickerItem) {
  if (it.disabled) return
  if (!props.multiple) {
    emit('update:selected', [it.id])
    return
  }
  const next = new Set(props.selected)
  if (next.has(it.id)) next.delete(it.id)
  else next.add(it.id)
  emit('update:selected', Array.from(next))
}
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <!-- 搜索 -->
    <div class="shrink-0 border-b border-line px-2 py-1.5">
      <div class="relative">
        <Search :size="12" class="pointer-events-none absolute left-2 top-1/2 -translate-y-1/2 text-text-dim"/>
        <input
          v-model="filter"
          class="h-6 w-full rounded border border-line bg-canvas pl-7 pr-2 text-xs text-text-main outline-none placeholder:text-text-dim focus:border-primary/50"
          :placeholder="props.searchPlaceholder"
        >
      </div>
    </div>
    <!-- 树 -->
    <div class="min-h-0 flex-1 overflow-y-auto py-1">
      <div
        v-for="r in rows"
        :key="r.kind === 'f' ? 'f:' + r.path : 'l:' + r.item.id"
        class="flex cursor-pointer items-center gap-1 rounded px-1 py-[3px] text-xs"
        :class="r.kind === 'l' && isSelected(r.item.id) ? 'bg-primary/15 text-primary' : 'hover:bg-white/5'"
        :style="{paddingLeft: 6 + r.depth * 14 + 'px'}"
        :title="r.kind === 'f' ? r.path : (r.item.hint || r.item.folderPath || '')"
        @click="r.kind === 'f' ? toggleFolder(r.path) : toggleLeaf(r.item)"
      >
        <template v-if="r.kind === 'f'">
          <component :is="isOpen(r.path) ? ChevronDown : ChevronRight" :size="11" class="shrink-0 text-text-dim"/>
          <Folder :size="13" class="shrink-0 text-warn/90"/>
          <span class="tl-ellipsis min-w-0 flex-1 font-semibold text-text-sub">{{ r.name }}</span>
        </template>
        <template v-else>
          <input
            v-if="props.multiple"
            type="checkbox"
            class="shrink-0 accent-primary"
            :checked="isSelected(r.item.id)"
            :disabled="r.item.disabled"
            @click.stop="toggleLeaf(r.item)"
          >
          <span
            v-else
            class="h-2.5 w-2.5 shrink-0 rounded-full border"
            :class="isSelected(r.item.id) ? 'border-primary bg-primary' : 'border-line'"
          />
          <component :is="r.item.icon" v-if="r.item.icon" :size="13" class="shrink-0 text-text-sub"/>
          <span class="tl-ellipsis min-w-0 flex-1" :class="r.item.disabled ? 'text-text-dim' : 'text-text-2'">{{ r.item.name }}</span>
          <span v-if="r.item.tag" class="shrink-0 max-w-[45%] truncate text-[10px] text-text-dim">{{ r.item.tag }}</span>
        </template>
      </div>
      <div v-if="!rows.length" class="px-2 py-8 text-center text-xs text-text-dim">
        {{ filter.trim() ? '未找到匹配项' : props.emptyText }}
      </div>
    </div>
  </div>
</template>
