<script lang="ts" setup>
import {computed, onMounted, ref} from 'vue'
import type {Component} from 'vue'
import {useDialog, useMessage} from 'naive-ui'
import {
  ChevronDown, ChevronRight, FileText, Folder, Keyboard, Loader2, RotateCcw, Server, Terminal,
  Trash2
} from 'lucide-vue-next'
import {useTrashStore, trashGroupOf} from '@/stores/trash'
import {model} from '../../../wailsjs/go/models'

type TrashEntry = model.TrashEntry

const trash = useTrashStore()
const dialog = useDialog()
const message = useMessage()

const filter = ref<'all' | 'session' | 'command' | 'macro' | 'note'>('all')
const expandedId = ref('')
const busy = ref('') // 正在操作的条目 id('empty'/'all' 表示清空)

const GROUP_TABS: {key: typeof filter.value; label: string}[] = [
  {key: 'all', label: '全部'},
  {key: 'session', label: '会话'},
  {key: 'command', label: '命令'},
  {key: 'macro', label: '宏'},
  {key: 'note', label: '笔记'}
]

/** 条目类型元信息(图标/类型标签/是否为整棵文件夹)。 */
const KIND_META: Record<string, {label: string; icon: Component; folder: boolean}> = {
  session: {label: '会话', icon: Server, folder: false},
  sessionFolder: {label: '会话文件夹', icon: Folder, folder: true},
  command: {label: '命令', icon: Terminal, folder: false},
  commandFolder: {label: '命令文件夹', icon: Folder, folder: true},
  macro: {label: '宏', icon: Keyboard, folder: false},
  macroFolder: {label: '宏文件夹', icon: Folder, folder: true},
  note: {label: '笔记', icon: FileText, folder: false},
  noteFolder: {label: '笔记文件夹', icon: Folder, folder: true}
}

const filtered = computed(() =>
  filter.value === 'all'
    ? trash.entries
    : trash.entries.filter((e) => trashGroupOf(e.kind) === filter.value)
)

const hasAny = computed(() => trash.entries.length > 0)

function metaOf(kind: string) {
  return KIND_META[kind] ?? KIND_META.session
}

// ---- 时间/预览辅助 ----

function shortTime(iso: string) {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}

function normPath(p?: string) {
  if (!p) return '/'
  return p.startsWith('/') ? p : '/' + p.replace(/\/+$/g, '')
}

function pathDepth(p?: string) {
  const s = normPath(p)
  if (s === '/') return 0
  return s.slice(1).split('/').filter(Boolean).length
}

function isChild(path: string, base: string) {
  const p = normPath(path)
  const b = normPath(base)
  return p === b || (b !== '/' && p.startsWith(b + '/'))
}

interface PreviewRow {
  text: string
  pad: number
  isDir: boolean
}

/** 文件夹整棵条目的层级预览(还原/彻底删除确认时给用户看内容范围)。 */
function previewRows(e: TrashEntry): PreviewRow[] {
  if (!metaOf(e.kind).folder) return []
  const baseDepth = pathDepth(e.origin)
  const rows: PreviewRow[] = []
  const folders = (e.folders || [])
    .filter((f) => isChild(f.folderPath || '', e.origin || ''))
    .sort((a, b) => pathDepth(a.folderPath) - pathDepth(b.folderPath))
  for (const f of folders) {
    const d = pathDepth(f.folderPath) - baseDepth
    if (d <= 0) continue // 顶层文件夹已在标题显示
    rows.push({text: f.name || '未命名文件夹', pad: d - 1, isDir: true})
  }
  // 展开叶子行(会话/命令/宏/笔记各自列表)
  const pushLeaf = (arr: Array<{name?: string; title?: string; folderPath?: string}> | undefined) => {
    if (!arr) return
    for (const item of arr) {
      rows.push({
        text: item.name || item.title || '(未命名)',
        pad: Math.max(0, pathDepth(item.folderPath) - baseDepth),
        isDir: false
      })
    }
  }
  if (e.kind === 'sessionFolder') pushLeaf(e.sessions)
  else if (e.kind === 'commandFolder') pushLeaf(e.commands)
  else if (e.kind === 'macroFolder') pushLeaf(e.macros)
  else if (e.kind === 'noteFolder') pushLeaf(e.notes)

  // 空文件夹
  if (rows.length === 0) rows.push({text: '(空文件夹)', pad: 0, isDir: false})
  return rows
}

function togglePreview(e: TrashEntry) {
  if (!metaOf(e.kind).folder) return
  expandedId.value = expandedId.value === e.id ? '' : e.id
}

// ---- 操作 ----

function doRestore(e: TrashEntry) {
  busy.value = e.id
  trash
    .restore(e.id)
    .then(() => message.success(`「${e.name}」已还原`))
    .catch((err) => message.error(`还原失败: ${String(err)}`))
    .finally(() => (busy.value = ''))
}

function confirmPurge(e: TrashEntry) {
  const n = leafCount(e)
  const extra = metaOf(e.kind).folder ? `(含 ${n} 条记录)` : ''
  dialog.warning({
    title: '彻底删除',
    content: `确定彻底删除「${e.name}」${extra}? 该操作不可恢复, 数据将被永久移除。`,
    positiveText: '彻底删除',
    negativeText: '取消',
    onPositiveClick: () => {
      busy.value = e.id
      trash
        .purge(e.id)
        .then(() => message.success('已彻底删除'))
        .catch((err) => message.error(`删除失败: ${String(err)}`))
        .finally(() => (busy.value = ''))
    }
  })
}

function confirmEmpty() {
  if (!hasAny.value) return
  dialog.warning({
    title: '清空回收站',
    content: `将永久删除回收站中的 ${trash.entries.length} 项数据, 该操作不可恢复。`,
    positiveText: '清空回收站',
    negativeText: '取消',
    onPositiveClick: () => {
      busy.value = 'empty'
      trash
        .empty()
        .then(() => message.success('回收站已清空'))
        .catch((err) => message.error(`清空失败: ${String(err)}`))
        .finally(() => (busy.value = ''))
    }
  })
}

/** 统计条目内叶子数量(叶子条目计 1)。 */
function leafCount(e: TrashEntry): number {
  if (!metaOf(e.kind).folder) return 1
  switch (e.kind) {
    case 'sessionFolder':
      return (e.sessions || []).length
    case 'commandFolder':
      return (e.commands || []).length
    case 'macroFolder':
      return (e.macros || []).length
    default:
      return (e.notes || []).length
  }
}

onMounted(() => {
  void trash.load()
})
</script>

<template>
  <div class="flex h-full flex-col bg-panel">
    <!-- 操作带: 类型筛选 + 清空 -->
    <div class="flex shrink-0 items-center gap-1 border-b border-line px-2 py-1.5">
      <button
        v-for="t in GROUP_TABS"
        :key="t.key"
        class="h-6 rounded px-2 text-[11px] leading-none transition-colors"
        :class="filter === t.key
          ? 'bg-primary/20 font-medium text-primary'
          : 'text-text-dim hover:bg-white/10 hover:text-text-main'"
        @click="filter = t.key"
      >{{ t.label }}</button>
      <button
        class="ml-auto flex h-6 shrink-0 items-center gap-1 rounded px-2 text-[11px] leading-none text-danger transition-colors hover:bg-danger/15 disabled:cursor-not-allowed disabled:opacity-40"
        title="清空回收站"
        :disabled="!hasAny || busy === 'empty'"
        @click="confirmEmpty"
      >
        <Loader2 v-if="busy === 'empty'" :size="12" class="animate-spin"/>
        <Trash2 v-else :size="12"/>
        清空
      </button>
    </div>

    <!-- 条目列表 -->
    <div v-if="trash.loading && !trash.entries.length" class="flex flex-1 items-center justify-center gap-2 text-text-dim">
      <Loader2 :size="14" class="animate-spin"/>
      加载中...
    </div>

    <div v-else-if="!filtered.length" class="flex flex-1 flex-col items-center justify-center gap-2 px-4 text-center">
      <div class="flex h-10 w-10 items-center justify-center rounded-full bg-white/5 text-text-dim">
        <Trash2 :size="18"/>
      </div>
      <p class="text-xs text-text-sub">
        {{ hasAny ? '当前筛选下没有条目' : '回收站是空的' }}
      </p>
      <p v-if="!hasAny" class="text-[11px] leading-relaxed text-text-dim">
        删除的会话 / 命令 / 宏 / 笔记会先进到这里<br/>可还原到原位置, 或彻底删除
      </p>
    </div>

    <div v-else class="min-h-0 flex-1 overflow-y-auto px-1.5 py-1">
      <div
        v-for="e in filtered"
        :key="e.id"
        class="group mb-0.5 rounded-md border border-transparent transition-colors hover:border-line hover:bg-canvas"
        :class="expandedId === e.id ? 'border-line bg-canvas' : ''"
      >
        <!-- 主行 -->
        <div
          class="flex cursor-pointer select-none items-center gap-2 px-1.5 py-1.5"
          :title="metaOf(e.kind).folder ? '双击还原整棵' : '双击还原'"
          @click="togglePreview(e)"
          @dblclick="doRestore(e)"
        >
          <button
            class="flex h-5 w-5 shrink-0 items-center justify-center rounded text-text-dim hover:bg-white/10"
            @click.stop="togglePreview(e)"
          >
            <ChevronDown v-if="metaOf(e.kind).folder && expandedId === e.id" :size="12"/>
            <ChevronRight v-else-if="metaOf(e.kind).folder" :size="12"/>
            <span v-else class="w-3"/>
          </button>
          <span
            class="flex h-6 w-6 shrink-0 items-center justify-center rounded"
            :class="metaOf(e.kind).folder ? 'bg-warn/10 text-warn' : 'bg-primary/10 text-primary'"
          >
            <component :is="metaOf(e.kind).icon" :size="13"/>
          </span>
          <div class="min-w-0 flex-1">
            <div class="flex items-center gap-1.5">
              <span class="tl-ellipsis max-w-[130px] text-xs text-text-main">{{ e.name }}</span>
              <span class="shrink-0 rounded bg-white/5 px-1 py-px text-[10px] leading-none text-text-dim">{{ metaOf(e.kind).label }}</span>
            </div>
            <div class="tl-ellipsis mt-0.5 text-[10px] text-text-dim">
              {{ e.origin && e.origin !== '/' ? e.origin : '根目录' }}
              <template v-if="metaOf(e.kind).folder">
                · {{ leafCount(e) }} 条记录
              </template>
              · {{ shortTime(e.deletedAt) }}
            </div>
          </div>
          <!-- hover 操作 -->
          <div class="flex shrink-0 items-center gap-0.5 opacity-0 transition-opacity group-hover:opacity-100">
            <button
              class="flex h-6 w-6 items-center justify-center rounded text-text-sub hover:bg-primary/15 hover:text-primary disabled:opacity-40"
              :disabled="busy === e.id"
              :title="metaOf(e.kind).folder ? '还原整棵到原位置' : '还原到原位置'"
              @click.stop="doRestore(e)"
            >
              <Loader2 v-if="busy === e.id" :size="12" class="animate-spin"/>
              <RotateCcw v-else :size="12"/>
            </button>
            <button
              class="flex h-6 w-6 items-center justify-center rounded text-text-sub hover:bg-danger/15 hover:text-danger"
              :disabled="busy === e.id"
              title="彻底删除(不可恢复)"
              @click.stop="confirmPurge(e)"
            >
              <Trash2 :size="12"/>
            </button>
          </div>
        </div>

        <!-- 文件夹层级预览 -->
        <div v-if="expandedId === e.id && metaOf(e.kind).folder" class="border-t border-line/60 px-4 pb-1.5 pt-1">
          <div
            v-for="(r, idx) in previewRows(e)"
            :key="idx"
            class="flex items-center gap-1 text-[10px] leading-4 text-text-sub"
            :style="{paddingLeft: r.pad * 12 + 'px'}"
          >
            <Folder v-if="r.isDir" :size="10" class="shrink-0 text-warn/70"/>
            <ChevronRight v-else :size="9" class="shrink-0 opacity-60"/>
            <span class="tl-ellipsis">{{ r.text }}</span>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>
