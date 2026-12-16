<script lang="ts" setup>
import {computed, ref} from 'vue'
import type {Component} from 'vue'
import {
  ClipboardPaste, Download, Folder, FolderPlus, Pencil, Play, Plus, RefreshCw, Search, Star,
  Trash2, Upload
} from 'lucide-vue-next'
import {useDialog, useMessage} from 'naive-ui'
import ContextMenu from '@/components/common/ContextMenu.vue'
import type {MenuItem} from '@/components/common/ContextMenu.vue'
import HoverInfoCard from '@/components/common/HoverInfoCard.vue'
import {promptForInput} from '@/utils/prompt'
import {startPointerDrag, type DropDetail} from '@/utils/pointerDrag'
import {useSessionStore} from '@/stores/session'

/** 叶子条目的最小字段形态(命令/宏/笔记映射为统一的 id+name+folderPath)。 */
export interface LeafLike {
  id: string
  name: string
  folderPath?: string
  sortOrder?: number
}

export interface FolderApi {
  /** 在 parentPath('' 为根) 下新建名为 name 的文件夹 */
  create(parentPath: string, name: string): Promise<void>
  /** 将文件夹从 path 移到/改为 toPath(完整路径): 支持重命名与移动到其他父级 */
  move(path: string, toPath: string): Promise<void>
  /** 删除文件夹及其内容 */
  remove(path: string): Promise<void>
}

interface Row {
  kind: 'f' | 'l'
  key: string
  id: string
  name: string
  folderPath: string
  depth: number
  leaf?: LeafLike
  open?: boolean
  starred?: boolean
}

const props = defineProps<{
  leaves: LeafLike[]
  folders?: string[]
  starKind?: string
  /** 叶子图标(固定组件) */
  leafIcon?: Component
  /** 可选: 按叶子动态返回图标(如会话按协议取图标); 优先于 leafIcon */
  leafIconOf?: (leaf: LeafLike) => Component
  /** 可选: 叶子图标颜色与提示(传入后按叶子动态渲染) */
  leafIconColor?: (leaf: LeafLike) => string
  leafIconTitle?: (leaf: LeafLike) => string
  leafIconSize?: number
  /** 可选: 文件夹同级排序(参数为完整路径), 默认保持输入顺序 */
  folderCompare?: (a: string, b: string) => number
  /** 可选: 叶子悬停简要信息(会话树等展示名称/类型/地址/端口/用户名) */
  leafHoverInfo?: (leaf: LeafLike) => {title: string; subtitle?: string; rows: {label: string; value: string}[]} | null
  /** 可选: 追加到右键菜单的条目(分别插入在删除项之前) */
  extraLeafMenu?: (leaf: LeafLike) => MenuItem[]
  extraFolderMenu?: (path: string) => MenuItem[]
  extraRootMenu?: () => MenuItem[]
  /** 可选: 覆盖删除文件夹确认文案 */
  folderDeleteText?: (path: string) => {content: string; positiveText?: string}
  /** 可选: 覆盖默认菜单文案(会话/命令等叫法不同) */
  newLeafLabel?: string
  newLeafHereLabel?: string
  runLabel?: string
  folderApi?: FolderApi
  onCreate?: (folderPath: string) => void
  onEdit?: (leaf: LeafLike) => void
  onRename?: (leaf: LeafLike, newName: string) => Promise<void> | void
  onRemove?: (leaf: LeafLike) => void | Promise<void>
  onRun?: (leaf: LeafLike) => void | Promise<void>
  /** 把叶子移到某文件夹下(targetFolderPath='' 表示根); 返回 false 表示未处理(交给上层) */
  onMoveLeaf?: (leafId: string, targetFolderPath: string) => Promise<void | boolean> | void | boolean
  onImport?: () => void
  onExport?: () => void
  /** 手动刷新数据(重新读盘), 传入后在按钮行显示刷新按钮 */
  onRefresh?: () => void | Promise<void>
  /** true 时删除确认使用「不可撤销」文案(非回收站数据, 如快速面板) */
  plainDelete?: boolean
  emptyText?: string
}>()

const session = useSessionStore()
const message = useMessage()
const dialog = useDialog()
const menuRef = ref<InstanceType<typeof ContextMenu>>()
const hoverRef = ref<InstanceType<typeof HoverInfoCard> | null>(null)
function onLeafHover(ev: MouseEvent, row: Row) {
  if (!props.leafHoverInfo || !row.leaf) return
  hoverRef.value?.open(ev, props.leafHoverInfo(row.leaf))
}
const expanded = ref<Record<string, boolean>>({})
const selected = ref('')
const filter = ref('')

/** 归一化文件夹路径: '' 表示根, 否则形如 '/a/b'。 */
function norm(p?: string): string {
  const s = (p || '').trim().replace(/\/+/g, '/').replace(/^\/+|\/+$/g, '')
  return s ? '/' + s : ''
}
function parentOf(path: string): string {
  if (!path) return ''
  const i = path.lastIndexOf('/')
  return i <= 0 ? '' : path.slice(0, i)
}
function joinPath(parent: string, name: string): string {
  const n = '/' + name.trim().replace(/^\/+|\/+$/g, '')
  return parent ? parent + n : n
}
function isSelfOrAncestorOf(folder: string, targetParent: string): boolean {
  return targetParent === folder || targetParent.startsWith(folder + '/')
}

/** 有序、去重的文件夹路径集合(含全部祖先链)。 */
function folderSet(): string[] {
  const seen = new Set<string>()
  const out: string[] = []
  const pushChain = (raw: string) => {
    let p = norm(raw)
    if (!p) return
    const chain: string[] = []
    while (p) {
      chain.push(p)
      p = parentOf(p)
    }
    for (let i = chain.length - 1; i >= 0; i--) {
      if (!seen.has(chain[i])) {
        seen.add(chain[i])
        out.push(chain[i])
      }
    }
  }
  for (const f of props.folders || []) pushChain(f)
  for (const l of props.leaves) pushChain(l.folderPath || '')
  return out
}

const rows = computed<Row[]>(() => {
  const q = filter.value.trim().toLowerCase()
  const forceOpen = q !== ''
  const fChild = new Map<string, string[]>()
  for (const fp of folderSet()) {
    const parent = parentOf(fp)
    fChild.set(parent, [...(fChild.get(parent) || []), fp])
  }
  const lChild = new Map<string, LeafLike[]>()
  for (const l of props.leaves) {
    const parent = norm(l.folderPath)
    lChild.set(parent, [...(lChild.get(parent) || []), l])
  }
  const matches = (n: string) => !q || n.toLowerCase().includes(q)
  const sortLeaves = (arr: LeafLike[]) =>
    [...arr].sort((x, y) => (x.sortOrder ?? 0) - (y.sortOrder ?? 0) || x.name.localeCompare(y.name))

  const out: Row[] = []
  const walk = (parent: string, depth: number) => {
    const folders = [...(fChild.get(parent) || [])]
    if (props.folderCompare) folders.sort(props.folderCompare)
    for (const fp of folders) {
      const open = forceOpen || expanded.value[fp] === true
      out.push({kind: 'f', key: 'f:' + fp, id: fp, name: fp.slice(fp.lastIndexOf('/') + 1), folderPath: fp, depth, open})
      if (open) walk(fp, depth + 1)
    }
    for (const l of sortLeaves(lChild.get(parent) || [])) {
      if (!q || matches(l.name)) {
        out.push({
          kind: 'l', key: 'l:' + l.id, id: l.id, name: l.name,
          folderPath: parent, depth, leaf: l,
          starred: props.starKind ? session.isStarred(props.starKind, l.id) : undefined
        })
      }
    }
  }
  walk('', 0)
  return out
})

function toggle(row: Row) {
  if (row.kind !== 'f') return
  expanded.value[row.id] = expanded.value[row.id] !== true
}
function nameOf(path: string) {
  return path.slice(path.lastIndexOf('/') + 1)
}
function resolveLeafIcon(leaf: LeafLike): Component | undefined {
  return props.leafIconOf ? props.leafIconOf(leaf) : props.leafIcon
}

// ---- 文件夹操作 ----
function newFolder(parentPath: string) {
  const api = props.folderApi
  if (!api) return
  promptForInput({title: '新建文件夹', placeholder: '文件夹名称'}).then(async (name) => {
    if (!name) return
    try {
      await api.create(parentPath, name.trim())
      if (parentPath) expanded.value[parentPath] = true
      message.success('已创建')
    } catch (e) {
      message.error(String(e))
    }
  })
}
function renameFolder(path: string) {
  const api = props.folderApi
  if (!api) return
  promptForInput({title: '重命名文件夹', defaultValue: nameOf(path)}).then(async (name) => {
    if (!name || name === nameOf(path)) return
    const toPath = joinPath(parentOf(path), name.trim())
    try {
      await api.move(path, toPath)
      if (expanded.value[path] !== undefined) expanded.value[toPath] = expanded.value[path]
      delete expanded.value[path]
      message.success('已重命名')
    } catch (e) {
      message.error(String(e))
    }
  })
}
function removeFolder(path: string) {
  const api = props.folderApi
  if (!api) return
  const custom = props.folderDeleteText?.(path)
  dialog.warning({
    title: '删除文件夹',
    content: custom?.content ?? (props.plainDelete
      ? `确定删除文件夹「${nameOf(path)}」? 其下条目会移到上一级, 此操作不可撤销。`
      : `将把文件夹「${nameOf(path)}」移入回收站, 其下内容可整体还原或彻底删除。`),
    positiveText: custom?.positiveText ?? (props.plainDelete ? '删除' : '移入回收站'),
    negativeText: '取消',
    onPositiveClick: () =>
      api.remove(path)
        .then(() => message.success(props.plainDelete ? '已删除' : '已移入回收站'))
        .catch((e) => message.error(String(e)))
  })
}

// ---- 叶子操作 ----
function newLeaf(folderPath: string) {
  if (props.onCreate) props.onCreate(folderPath)
}
async function runLeaf(row: Row) {
  const l = row.leaf
  if (!l) return
  if (props.onRun) await props.onRun(l)
  else if (props.onEdit) props.onEdit(l)
}
function editLeaf(row: Row) {
  const l = row.leaf
  if (l && props.onEdit) props.onEdit(l)
}
function renameLeaf(row: Row) {
  const l = row.leaf
  if (!l || !props.onRename) return
  promptForInput({title: '重命名', defaultValue: l.name}).then(async (name) => {
    if (!name || name === l.name) return
    try {
      await props.onRename!(l, name.trim())
    } catch (e) {
      message.error(String(e))
    }
  })
}
function removeLeaf(row: Row) {
  const l = row.leaf
  if (!l || !props.onRemove) return
  dialog.warning({
    title: '删除',
    content: props.plainDelete
      ? `确定删除「${l.name}」? 此操作不可撤销。`
      : `确定删除「${l.name}」? 将先移入回收站, 可还原或彻底删除。`,
    positiveText: props.plainDelete ? '删除' : '移入回收站',
    negativeText: '取消',
    onPositiveClick: async () => {
      try {
        await props.onRemove!(l)
        message.success(props.plainDelete ? '已删除' : '已移入回收站')
      } catch (e) {
        message.error(String(e))
      }
    }
  })
}

// ---- 右键菜单 ----
function ctx(e: MouseEvent, row?: Row) {
  const items: MenuItem[] = []
  const api = props.folderApi
  if (row?.kind === 'f') {
    if (props.onCreate) items.push({label: props.newLeafHereLabel || '在此新建条目', icon: Plus, onClick: () => newLeaf(row.id)})
    if (api) {
      items.push({label: '新建子文件夹', icon: FolderPlus, onClick: () => newFolder(row.id)})
      items.push({divider: true})
      items.push({label: '重命名', icon: Pencil, onClick: () => renameFolder(row.id)})
    }
    const extra = props.extraFolderMenu?.(row.id) || []
    if (extra.length) items.push(...extra)
    if (api) {
      items.push({divider: true})
      items.push({label: '删除文件夹', icon: Trash2, danger: true, onClick: () => removeFolder(row.id)})
    }
  } else if (row?.kind === 'l' && row.leaf) {
    if (props.onRun) items.push({label: props.runLabel || '运行', icon: Play, onClick: () => void runLeaf(row)})
    if (props.onEdit) items.push({label: '编辑', icon: Pencil, onClick: () => editLeaf(row)})
    if (props.onRename) items.push({label: '改名', icon: Pencil, onClick: () => renameLeaf(row)})
    if (props.starKind) {
      items.push({
        label: row.starred ? '取消收藏' : '收藏',
        icon: Star,
        onClick: () => void session.toggleStar(props.starKind!, row.id)
      })
    }
    const extra = props.extraLeafMenu?.(row.leaf) || []
    if (extra.length) items.push(...extra)
    if (props.onRemove) {
      items.push({divider: true})
      items.push({label: '删除', icon: Trash2, danger: true, onClick: () => removeLeaf(row)})
    }
  } else {
    if (props.onCreate) items.push({label: props.newLeafLabel || '新建条目…', icon: Plus, onClick: () => newLeaf('')})
    if (api) items.push({label: '新建文件夹…', icon: FolderPlus, onClick: () => newFolder('')})
    if (props.onImport || props.onExport) items.push({divider: true})
    if (props.onImport) items.push({label: '导入…', icon: Upload, onClick: () => props.onImport!()})
    if (props.onExport) items.push({label: '导出…', icon: Download, onClick: () => props.onExport!()})
    const extra = props.extraRootMenu?.() || []
    if (extra.length) items.push(...extra)
  }
  if (!items.length) return
  void menuRef.value?.show(e, items)
}

function starCb(row: Row) {
  if (props.starKind && row.leaf) void session.toggleStar(props.starKind, row.id)
}

/** 手动刷新(重新读盘)。 */
function doRefresh() {
  if (!props.onRefresh) return
  Promise.resolve(props.onRefresh())
    .then(() => message.success('已刷新'))
    .catch((e) => message.error(String(e)))
}

// ---- 拖拽(移入文件夹 / 根) ----
function onRowPointerDown(row: Row, ev: PointerEvent) {
  if (row.kind === 'l' && !(props.onMoveLeaf || props.folderApi)) return
  startPointerDrag(ev, {
    type: row.kind === 'f' ? 'tree-folder' : 'tree-leaf',
    id: row.id,
    label: row.name
  })
}

async function onDropTo(target: string, ev: Event) {
  const detail = (ev as CustomEvent<DropDetail>).detail
  const payload = detail?.payload
  if (!payload) return
  const targetFolder = target === '__root__' ? '' : target
  if (payload.type === 'tree-leaf') {
    const id = typeof payload.id === 'string' ? payload.id : ''
    if (!id) return
    if (props.onMoveLeaf) {
      try {
        const handled = await props.onMoveLeaf(id, targetFolder)
        if (handled === false) return
        ev.stopPropagation()
        message.success('已移动')
      } catch (e) {
        ev.stopPropagation()
        message.error(String(e))
      }
    }
  } else if (payload.type === 'tree-folder' && props.folderApi) {
    const path = typeof payload.id === 'string' ? payload.id : ''
    if (!path) return
    if (path === targetFolder || isSelfOrAncestorOf(path, targetFolder)) {
      message.warning('不能移动到自身或子文件夹下')
      return
    }
    const toPath = joinPath(targetFolder, nameOf(path))
    if (toPath === path) return
    try {
      await props.folderApi.move(path, toPath)
      if (expanded.value[path] !== undefined) expanded.value[toPath] = expanded.value[path]
      delete expanded.value[path]
      message.success('已移动')
    } catch (e) {
      message.error(String(e))
    }
  }
}
</script>

<template>
  <div class="flex h-full flex-col">
    <!-- 第一行: 搜索(独立整行) -->
    <div class="shrink-0 border-b border-line px-2 pt-1.5 pb-1">
      <div class="relative">
        <Search :size="12" class="pointer-events-none absolute left-2 top-1/2 -translate-y-1/2 text-text-dim"/>
        <input
          v-model="filter"
          class="h-6 w-full rounded border border-line bg-canvas pl-7 pr-2 text-xs text-text-main outline-none placeholder:text-text-dim focus:border-primary/50"
          placeholder="搜索..."
        />
      </div>
    </div>
    <!-- 第二行: 操作按钮(刷新/导入/导出/录制/新建) -->
    <div class="flex shrink-0 items-center gap-1 border-b border-line px-2 py-1">
      <button
        v-if="onRefresh"
        class="flex h-6 w-6 shrink-0 items-center justify-center rounded text-text-sub hover:bg-white/10 hover:text-text-main"
        title="刷新数据"
        @click="doRefresh"
      ><RefreshCw :size="13"/></button>
      <button
        v-if="onImport"
        class="flex h-6 w-6 shrink-0 items-center justify-center rounded text-text-sub hover:bg-white/10 hover:text-text-main"
        title="导入"
        @click="onImport"
      ><Upload :size="13"/></button>
      <button
        v-if="onExport"
        class="flex h-6 w-6 shrink-0 items-center justify-center rounded text-text-sub hover:bg-white/10 hover:text-text-main"
        title="导出"
        @click="onExport"
      ><Download :size="13"/></button>
      <slot name="toolbar"/>
      <span class="ml-auto flex items-center gap-1">
        <button
          v-if="onCreate"
          class="flex h-6 w-6 shrink-0 items-center justify-center rounded text-text-sub hover:bg-primary/10 hover:text-primary"
          title="新建"
          @click="newLeaf('')"
        ><Plus :size="14"/></button>
        <button
          v-if="folderApi"
          class="flex h-6 w-6 shrink-0 items-center justify-center rounded text-text-sub hover:bg-white/10 hover:text-text-main"
          title="新建文件夹"
          @click="newFolder('')"
        ><FolderPlus :size="14"/></button>
      </span>
    </div>

    <!-- 树区 -->
    <div
      class="flex-1 overflow-y-auto py-1"
      @contextmenu.prevent="ctx($event)"
    >
      <div v-for="row in rows" :key="row.key">
        <!-- 文件夹行 -->
        <div
          v-if="row.kind === 'f'"
          class="group flex cursor-pointer items-center gap-1 rounded px-1 py-[2px] text-xs"
          :class="selected === row.id ? 'bg-primary/10' : 'hover:bg-white/5'"
          :style="{marginLeft: `${row.depth * 14}px`}"
          data-tl-drop="tree-folder"
          data-tl-drop-accept="tree-leaf,tree-folder"
          @pointerdown="onRowPointerDown(row, $event)"
          @click="selected = row.id"
          @tl-drop="onDropTo(row.id, $event)"
          @contextmenu.stop.prevent="ctx($event, row)"
        >
          <span
            class="shrink-0 text-[12px] leading-none transition-transform"
            :class="row.open ? 'text-warn' : 'text-text-dim'"
            @click.stop="toggle(row)"
          >{{ row.open ? '▾' : '▸' }}</span>
          <Folder
            :size="13"
            class="shrink-0 text-warn/90"
            :class="row.open ? '' : 'opacity-80'"
          />
          <span
            class="tl-ellipsis flex-1 font-semibold text-text-main"
            @click.stop="toggle(row)"
            @dblclick.stop="toggle(row)"
          >{{ row.name }}</span>
        </div>
        <!-- 叶子行 -->
        <div
          v-else
          class="group flex cursor-pointer items-center gap-1.5 rounded px-1 py-[2px] text-xs"
          :class="selected === row.id ? 'bg-primary/10' : 'hover:bg-white/5'"
          :style="{marginLeft: `${row.depth * 14 + 16}px`}"
          @pointerdown="onRowPointerDown(row, $event)"
          @click="selected = row.id"
          @dblclick="void runLeaf(row)"
          @contextmenu.stop.prevent="ctx($event, row)"
          @mouseenter="onLeafHover($event, row)"
          @mouseleave="hoverRef?.close()"
        >
          <template v-if="leafIconColor || leafIconTitle">
            <span
              class="flex h-4 w-4 shrink-0 items-center justify-center"
              :title="row.leaf ? leafIconTitle?.(row.leaf) : undefined"
              :style="row.leaf && leafIconColor ? {color: leafIconColor(row.leaf)} : undefined"
            >
              <component :is="resolveLeafIcon(row.leaf!)" :size="leafIconSize || 13"/>
            </span>
          </template>
          <component v-else :is="resolveLeafIcon(row.leaf!)" :size="leafIconSize || 13" class="shrink-0 text-text-sub"/>
          <span class="tl-ellipsis flex-1 text-text-2">{{ row.name }}</span>
          <Star
            v-if="starKind"
            :size="12"
            class="shrink-0 cursor-pointer transition"
            :class="row.starred
              ? 'fill-warn text-warn'
              : 'text-text-dim opacity-50 hover:!opacity-100 group-hover:opacity-80'"
            @click.stop="starCb(row)"
          />
        </div>
        <!-- 文件夹行下方保留间距 -->
        <div
          v-if="row.kind === 'f'"
          class="h-[5px] w-full"
          :style="{marginLeft: `${row.depth * 14 + 16}px`}"
        />
      </div>

      <div v-if="!rows.length" class="px-2 py-6 text-center text-xs text-text-dim">
        {{ filter ? '未找到匹配项' : (emptyText || '暂无内容') }}
      </div>
      <!-- 根目录放置区 -->
      <div
        class="mt-1 flex h-7 items-center justify-center rounded border border-dashed text-[11px] transition-colors"
        :class="'border-line text-text-dim hover:border-primary/40 hover:text-text-sub'"
        :style="{display: rows.length ? 'flex' : 'none'}"
        data-tl-drop="tree-root"
        data-tl-drop-accept="tree-leaf,tree-folder"
        @tl-drop="onDropTo('__root__', $event)"
      >
        <ClipboardPaste :size="11" class="mr-1"/>
        拖放到根目录
      </div>
    </div>

    <ContextMenu ref="menuRef"/>
    <HoverInfoCard ref="hoverRef"/>
  </div>
</template>
