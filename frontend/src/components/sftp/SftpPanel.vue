<script lang="ts" setup>
import {computed, onMounted, reactive, ref, watch} from 'vue'
import {
  ArrowUp, ChevronDown, ChevronUp, Download, File, Folder, FolderDown, Pencil, Plus,
  RefreshCw, Shield, Star, Trash2, Upload, X
} from 'lucide-vue-next'
import {useDialog, useMessage} from 'naive-ui'
import {model} from '../../../wailsjs/go/models'
import {
  PickLocalFile, PickSaveFile, RevealInFolder, SftpChmod, SftpDelete, SftpListDir,
  SftpMkdir, SftpRename, TransferStart
} from '@/bridge'
import {getSessionConn} from '@/utils/sessionConn'
import {loadBookmarks, saveBookmarks, type PathBookmark} from '@/utils/bookmarks'
import {promptForInput} from '@/utils/prompt'
import {formatLocalShort} from '@/utils/time'
import {useTransferStore} from '@/stores/transfer'
import ContextMenu from '@/components/common/ContextMenu.vue'
import type {MenuItem} from '@/components/common/ContextMenu.vue'

type FileEntry = model.FileEntry

const props = defineProps<{sessionId: string}>()
const message = useMessage()
const dialog = useDialog()
const transfer = useTransferStore()

const connId = computed(() => getSessionConn(props.sessionId) || '')
const entries = ref<FileEntry[]>([])
const path = ref('/')

/* ---- 错误归类: SSH 会话已断开类错误 → 触发自动重连 ---- */
function isSessionClosedError(e: unknown): boolean {
  const msg = String(e).toLowerCase()
  return /sshx:.*(连接不存在|尚未建立连接|连接未启用)|channel\s*closed|ssh.*(closed|disconnected|terminated|reset|not connected)|broken\s*pipe|connection\s*reset|remote\s*closed|EOF/.test(msg)
}

/** 包装 SFTP 操作: 失败时若是连接已断开则派发 tl-ssh-reconnect, 否则直接报错。 */
async function safeCall<T>(fn: () => Promise<T>, actionLabel: string): Promise<T | undefined> {
  try {
    return await fn()
  } catch (e) {
    if (isSessionClosedError(e)) {
      message.warning(`SSH 连接已断开, 正在尝试自动重连(${actionLabel})…`)
      window.dispatchEvent(
        new CustomEvent('tl-ssh-reconnect', {detail: {sessionId: props.sessionId, connId: connId.value, action: actionLabel}})
      )
    } else {
      message.error(String(e))
    }
    return undefined
  }
}
const pathBuf = ref('/')
const loading = ref(false)
const selected = ref<string | null>(null)
const bookmarks = ref<PathBookmark[]>([])
const menuRef = ref<InstanceType<typeof ContextMenu> | null>()
const showTransfers = ref(true)

// ---------- 列定义与列宽(每列均可拖动, 保底 40px, 持久化到 localStorage) ----------
type ColKey = 'name' | 'size' | 'modified' | 'permissions' | 'owner'
interface ColDef {
  key: ColKey
  label: string
  def: number
  align: 'left' | 'right'
  sort?: boolean
}
const colDefs: ColDef[] = [
  {key: 'name', label: '名称', def: 220, align: 'left', sort: true},
  {key: 'size', label: '大小', def: 70, align: 'right', sort: true},
  {key: 'modified', label: '修改时间', def: 150, align: 'right', sort: true},
  {key: 'permissions', label: '权限', def: 80, align: 'right', sort: true},
  {key: 'owner', label: '所属', def: 80, align: 'right'}
]

function loadSize(k: string, def: number): number {
  if (typeof localStorage === 'undefined') return def
  const v = Number(localStorage.getItem('tl.sftp.' + k))
  if (!Number.isFinite(v)) return def
  return v
}
function saveSize(k: string, v: number) {
  if (typeof localStorage !== 'undefined') {
    localStorage.setItem('tl.sftp.' + k, String(v))
  }
}

const MIN_COL = 40
const MAX_COL = 900
const colWidth = reactive<Record<ColKey, number>>({} as Record<ColKey, number>)
for (const c of colDefs) {
  colWidth[c.key] = Math.min(MAX_COL, Math.max(MIN_COL, loadSize('col.' + c.key, c.def)))
}

function dragCol(c: ColDef, ev: PointerEvent) {
  ev.preventDefault()
  ev.stopPropagation()
  const startX = ev.clientX
  const startW = colWidth[c.key]
  const onMove = (e: PointerEvent) => {
    const nw = Math.min(MAX_COL, Math.max(MIN_COL, startW + (e.clientX - startX)))
    colWidth[c.key] = nw
  }
  const onUp = () => {
    window.removeEventListener('pointermove', onMove)
    saveSize('col.' + c.key, colWidth[c.key])
  }
  window.addEventListener('pointermove', onMove)
  window.addEventListener('pointerup', onUp, {once: true})
}

// ---------- 排序 ----------
type SortKey = 'name' | 'size' | 'modified' | 'permissions'
const sortKey = ref<SortKey>('name')
const sortDir = ref<'asc' | 'desc'>('asc')

function setSort(k: SortKey) {
  if (sortKey.value === k) {
    sortDir.value = sortDir.value === 'asc' ? 'desc' : 'asc'
  } else {
    sortKey.value = k
    sortDir.value = 'asc'
  }
}
function sortIcon(key: SortKey) {
  if (sortKey.value !== key) return null
  return sortDir.value === 'asc' ? ChevronUp : ChevronDown
}

const sortedEntries = computed(() => {
  const list = [...entries.value]
  const dir = sortDir.value === 'asc' ? 1 : -1
  list.sort((a, b) => {
    const av = a[sortKey.value] ?? ''
    const bv = b[sortKey.value] ?? ''
    if (sortKey.value === 'size') return (Number(a.size) - Number(b.size)) * dir
    return String(av).localeCompare(String(bv)) * dir
  })
  // 目录始终在顶部
  list.sort((a, b) => (a.isDir === b.isDir ? 0 : a.isDir ? -1 : 1))
  return list
})

// ---------- 路径/导航 ----------
const crumb = computed(() => {
  const parts = path.value.split('/').filter(Boolean)
  return [
    {name: '根', path: '/'},
    ...parts.map((p, i) => ({name: p, path: '/' + parts.slice(0, i + 1).join('/')}))
  ]
})

/** 上一级目录; 已是根返回 null。 */
function parentOf(p: string): string | null {
  if (!p || p === '/') return null
  const t = p.replace(/\/+$/, '')
  const i = t.lastIndexOf('/')
  return i <= 0 ? '/' : t.slice(0, i)
}
function goUp() {
  const p = parentOf(path.value)
  if (p !== null) void load(p)
}

watch(path, (v) => { pathBuf.value = v })
function submitPath() {
  let p = (pathBuf.value || '').trim()
  if (!p) p = '/'
  if (p !== path.value) void load(p)
  else pathBuf.value = path.value
}

const selectedEntry = computed(() =>
  entries.value.find((e) => e.path === selected.value) || null
)

function joinRemote(dir: string, name: string) {
  return dir.endsWith('/') ? dir + name : dir + '/' + name
}

function fmtSize(s: number) {
  if (!s) return '-'
  const u = ['B', 'KB', 'MB', 'GB', 'TB']
  let i = 0
  let v = s
  while (v >= 1024 && i < u.length - 1) {
    v /= 1024
    i++
  }
  return v.toFixed(v >= 100 || i === 0 ? 0 : 1) + ' ' + u[i]
}

async function load(dir?: string) {
  if (dir !== undefined) path.value = dir
  if (!connId.value) {
    entries.value = []
    return
  }
  loading.value = true
  selected.value = null
  try {
    const data = await safeCall(() => SftpListDir(connId.value, path.value), '列目录')
    if (data) entries.value = data
  } finally {
    loading.value = false
  }
}

function openEntry(e: FileEntry) {
  if (e.isDir) void load(e.path)
}

async function refresh() {
  await load(path.value)
}

async function mkdir() {
  const name = await promptForInput({title: '新建文件夹', placeholder: '名称'})
  if (!name) return
  const ok = await safeCall(() => SftpMkdir(connId.value, joinRemote(path.value, name)), '新建文件夹')
  if (ok !== undefined) await refresh()
}

async function upload() {
  if (!connId.value) return message.warning('连接尚未建立')
  const local = await PickLocalFile('选择要上传的文件')
  if (!local) return
  const name = local.split(/[\\/]/).pop() || 'file'
  const ok = await safeCall(
    () =>
      TransferStart({
        connId: connId.value,
        sessionId: props.sessionId,
        serverIp: '',
        direction: 'upload',
        name,
        localPath: local,
        remotePath: joinRemote(path.value, name)
      }),
    '上传文件'
  )
  if (ok !== undefined) await refresh()
}

async function downloadEntry(e: FileEntry) {
  if (!connId.value || e.isDir) return
  const target = await PickSaveFile('保存文件到…', e.name)
  if (!target) return
  await safeCall(
    () =>
      TransferStart({
        connId: connId.value,
        sessionId: props.sessionId,
        serverIp: '',
        direction: 'download',
        name: e.name,
        localPath: target,
        remotePath: e.path
      }),
    '下载文件'
  )
}

function removeEntry(e: FileEntry) {
  dialog.warning({
    title: '删除确认',
    content: `删除 ${e.isDir ? '目录' : '文件'} ${e.name}?`,
    positiveText: '删除',
    negativeText: '取消',
    onPositiveClick: () => {
      void safeCall(() => SftpDelete(connId.value, e.path).then(() => refresh()), '删除文件')
    }
  })
}

async function renameEntry(e: FileEntry) {
  const name = await promptForInput({title: '重命名', defaultValue: e.name})
  if (!name || name === e.name) return
  const ok = await safeCall(
    () => SftpRename(connId.value, e.path, joinRemote(path.value, name)),
    '重命名'
  )
  if (ok !== undefined) await refresh()
}

async function chmodEntry(e: FileEntry) {
  const currentOctal = (e.permissions || '').match(/[0-9]+$/)?.[0] || ''
  const mode = await promptForInput({
    title: '修改权限',
    defaultValue: currentOctal || '755',
    placeholder: '八进制, 如 755 / 644'
  })
  if (!mode || !/^\d{3,4}$/.test(mode)) {
    message.warning('请输入 3-4 位八进制数字')
    return
  }
  const ok = await safeCall(() => SftpChmod(connId.value, e.path, mode), '修改权限')
  if (ok !== undefined) {
    await refresh()
    message.success('已更新权限')
  }
}

/** 某条目路径是否已收藏(书签按 path 去重)。 */
function isBookmarked(path: string): boolean {
  return bookmarks.value.some((b) => b.path === path)
}

/** 收藏 / 取消收藏当前条目(加入书签 chips)。 */
function toggleBookmark(entry: FileEntry) {
  if (isBookmarked(entry.path)) {
    bookmarks.value = bookmarks.value.filter((b) => b.path !== entry.path)
  } else {
    bookmarks.value = [...bookmarks.value, {name: entry.name, path: entry.path}]
  }
}

function ctxMenu(e: MouseEvent, entry: FileEntry) {
  e.preventDefault()
  selected.value = entry.path
  const items: MenuItem[] = []
  if (!entry.isDir) {
    items.push({label: '下载', icon: Download, onClick: () => downloadEntry(entry)})
  } else {
    items.push({label: '下载整个文件夹', icon: FolderDown, disabled: true})
  }
  items.push({
    label: isBookmarked(entry.path) ? '取消收藏' : '收藏',
    icon: Star,
    onClick: () => toggleBookmark(entry)
  })
  items.push({divider: true})
  items.push({label: '重命名', icon: Pencil, onClick: () => renameEntry(entry)})
  items.push({label: '修改权限', icon: Shield, onClick: () => chmodEntry(entry)})
  items.push({divider: true})
  items.push({label: '删除', icon: Trash2, danger: true, onClick: () => removeEntry(entry)})
  void menuRef.value?.show(e, items)
}

function saveBookmark() {
  const def = path.value === '/' ? '根目录' : path.value.split('/').filter(Boolean).pop() || 'path'
  promptForInput({title: '收藏当前路径', defaultValue: def})
    .then((name) => {
      if (!name) return
      bookmarks.value = [...bookmarks.value, {name, path: path.value}]
    })
}
function gotoBookmark(b: PathBookmark) { void load(b.path) }
function removeBookmark(name: string) {
  bookmarks.value = bookmarks.value.filter((b) => b.name !== name)
}

function statusText(s: string) {
  const map: Record<string, string> = {
    queued: '排队中', transferring: '传输中', paused: '已暂停',
    completed: '完成', failed: '失败', cancelled: '已取消'
  }
  return map[s] || s
}

/* ---- 传输队列高度(拖拽标题调整) ---- */
const queueHeight = ref<number>(loadQueueHeight())
function loadQueueHeight(): number {
  if (typeof localStorage === 'undefined') return 150
  const v = Number(localStorage.getItem('tl.sftp.queueH'))
  return Number.isFinite(v) && v >= 60 && v <= 340 ? v : 150
}
function persistQueueHeight(v: number) {
  if (typeof localStorage !== 'undefined') localStorage.setItem('tl.sftp.queueH', String(v))
}
const queueDragging = ref(false)
let qStartY = 0
let qStartH = 150
function queueStartDrag(ev: PointerEvent) {
  if (!showTransfers.value) return
  ev.preventDefault()
  queueDragging.value = true
  qStartY = ev.clientY
  qStartH = queueHeight.value
  window.addEventListener('pointermove', queueOnMove)
  window.addEventListener('pointerup', queueOnUp, {once: true})
}
function queueOnMove(ev: PointerEvent) {
  if (!queueDragging.value) return
  // 顶部为可拖拽边界: 向上拖变大
  const delta = qStartY - ev.clientY
  queueHeight.value = Math.max(60, Math.min(340, qStartH + delta))
  persistQueueHeight(queueHeight.value)
}
function queueOnUp() {
  queueDragging.value = false
  window.removeEventListener('pointermove', queueOnMove)
}

/** 下载完成后在资源管理器中定位本地文件。 */
async function revealDownload(t: {localPath?: string}) {
  if (!t.localPath) return message.info('暂无本地路径(可能为远端下载)')
  try {
    await RevealInFolder(t.localPath)
  } catch (e) {
    message.error(String(e))
  }
}

// 连接 id 变为可用(或重连为新的 id)时装载根目录; 折叠/隐藏期间同 id 不重载
let lastConn = ''
watch(
  () => connId.value,
  (cid) => {
    if (!cid) {
      lastConn = ''
      return
    }
    if (cid !== lastConn) {
      lastConn = cid
      void load('/')
    }
  },
  {immediate: true}
)

onMounted(() => {
  bookmarks.value = loadBookmarks(props.sessionId)
})
watch(bookmarks, (v) => saveBookmarks(props.sessionId, v))
</script>

<template>
  <div class="flex h-full w-full flex-col bg-panel text-text-main">
    <!-- 工具栏: 上一级 + 面包屑 + 动作按钮 -->
    <div class="flex shrink-0 items-center gap-1 border-b border-line px-1.5 py-1">
      <button
        class="icon-btn"
        title="上一级"
        :disabled="!connId || path === '/'"
        @click="goUp"
      ><ArrowUp :size="12"/></button>
      <button
        class="icon-btn"
        title="刷新"
        :disabled="!connId"
        @click="refresh"
      ><RefreshCw :size="12"/></button>
      <div class="crumbs ml-0.5 flex-1 truncate text-[11px]">
        <button
          v-for="c in crumb"
          :key="c.path"
          class="px-1 text-text-sub hover:text-primary"
          @click="void load(c.path)"
        >{{ c.name }}</button>
      </div>
      <button class="icon-btn" title="新建文件夹" :disabled="!connId" @click="mkdir"><Plus :size="12"/></button>
      <button class="icon-btn" title="上传" :disabled="!connId" @click="upload"><Upload :size="12"/></button>
      <button
        class="icon-btn"
        title="下载选中"
        :disabled="!selectedEntry || selectedEntry.isDir"
        @click="selectedEntry && downloadEntry(selectedEntry)"
      ><Download :size="12"/></button>
      <button
        class="icon-btn"
        title="删除选中"
        :disabled="!selectedEntry"
        @click="selectedEntry && removeEntry(selectedEntry)"
      ><Trash2 :size="12"/></button>
      <button class="icon-btn" title="收藏当前路径" @click="saveBookmark"><Star :size="12"/></button>
    </div>

    <!-- 路径输入框: 显示当前路径, 回车进入 -->
    <div class="flex shrink-0 items-center gap-1 border-b border-line px-1.5 py-1">
      <input
        v-model="pathBuf"
        class="path-input h-[22px] min-w-0 flex-1 rounded border border-line bg-raised px-2 text-[11px] text-text-main outline-none focus:border-primary"
        spellcheck="false"
        placeholder="输入远程路径, 回车跳转…"
        @keydown.enter="submitPath"
        @blur="submitPath"
      >
    </div>

    <!-- 书签 chips -->
    <div
      v-if="bookmarks.length"
      class="flex shrink-0 items-center gap-1 border-b border-line/60 px-1 py-0.5 text-[11px]"
    >
      <Star :size="10" class="shrink-0 text-warn"/>
      <div class="flex gap-1 overflow-x-auto">
        <div
          v-for="b in bookmarks"
          :key="b.name"
          class="group flex shrink-0 items-center gap-1 rounded bg-raised px-1.5 py-0.5 text-text-sub hover:text-text-main"
        >
          <button class="truncate" @click="gotoBookmark(b)">{{ b.name }}</button>
          <button
            class="text-text-dim opacity-0 group-hover:opacity-100"
            title="删除书签"
            @click="removeBookmark(b.name)"
          ><X :size="9"/></button>
        </div>
      </div>
    </div>

    <!-- 文件表(列宽可调) -->
    <div class="file-scroll min-h-0 flex-1 overflow-auto">
      <div class="flex min-w-max flex-col">
        <!-- 表头 -->
        <div
          class="sticky top-0 z-[1] flex border-b border-line bg-panel text-[10px] uppercase tracking-wider text-text-dim"
        >
          <div
            v-for="c in colDefs"
            :key="c.key"
            class="group/head relative flex shrink-0 items-center gap-1 px-2 py-1"
            :class="c.align === 'right' ? 'justify-end' : ''"
            :style="{width: colWidth[c.key] + 'px'}"
            :title="c.sort ? '点击排序' : ''"
            @click="c.sort && setSort(c.key as SortKey)"
          >
            <span>{{ c.label }}</span>
            <component
              v-if="c.sort"
              :is="sortIcon(c.key as SortKey)"
              :size="10"
              class="shrink-0"
            />
            <!-- 拖拽把手 -->
            <span
              class="absolute right-0 top-0 h-full w-1 shrink-0 cursor-col-resize border-r border-line/40 group-hover/head:border-primary"
              @pointerdown.stop="dragCol(c, $event)"
              @click.stop
            />
          </div>
        </div>

        <template v-if="sortedEntries.length">
          <div
            v-for="e in sortedEntries"
            :key="e.path"
            class="group flex items-center border-b border-line/40 py-[3px] text-[11px] hover:bg-white/5"
            :class="selected === e.path ? 'bg-primary/10' : ''"
            @click="selected = e.path"
            @dblclick="openEntry(e)"
            @contextmenu.stop.prevent="ctxMenu($event, e)"
          >
            <div
              class="flex shrink-0 items-center gap-1 px-2"
              :style="{width: colWidth.name + 'px'}"
            >
              <component :is="e.isDir ? Folder : File" :size="13" :class="e.isDir ? 'text-warn' : 'text-text-sub'"/>
              <span class="min-w-0 flex-1 truncate" :title="e.name">{{ e.name }}</span>
            </div>
            <div
              class="shrink-0 px-2 text-right text-text-dim"
              :style="{width: colWidth.size + 'px'}"
            >{{ fmtSize(e.size) }}</div>
            <div
              class="shrink-0 px-2 text-right text-text-dim"
              :style="{width: colWidth.modified + 'px'}"
            >{{ formatLocalShort(e.modified) }}</div>
            <div
              class="shrink-0 px-2 text-right text-text-dim"
              :style="{width: colWidth.permissions + 'px'}"
            >{{ e.permissions || '-' }}</div>
            <div
              class="shrink-0 px-2 text-right text-text-dim"
              :style="{width: colWidth.owner + 'px'}"
            >{{ e.owner || '-' }}</div>
          </div>
        </template>
        <div v-else-if="!connId" class="py-10 text-center text-xs text-text-dim">连接建立后可用</div>
        <div v-else class="py-10 text-center text-xs text-text-dim">空目录</div>
      </div>
    </div>

    <!-- 传输队列(SFTP 文件列表下方, 标题可拖拽调高) -->
    <div class="shrink-0 border-t border-line" :class="queueDragging ? 'cursor-n-resize' : ''">
      <div
        class="group flex h-[20px] cursor-n-resize items-center gap-1.5 border-b border-line/60 px-1.5 text-[11px] select-none"
        title="拖动调整高度"
        @pointerdown="queueStartDrag"
      >
        <span class="font-semibold text-text-sub">传输队列</span>
        <span class="text-[10px] text-text-dim">{{ transfer.tasks.length }} 项</span>
        <span class="ml-auto flex items-center gap-1">
          <button
            v-if="transfer.tasks.length && showTransfers"
            class="icon-btn shrink-0"
            title="清空已完成/失败记录"
            style="width: 14px; height: 14px"
            @click.stop="showTransfers && transfer.tasks.forEach((t) => t.status !== 'transferring' && t.status !== 'queued' && transfer.remove(t.id))"
          ><Trash2 :size="9"/></button>
          <button
            class="shrink-0 rounded px-0.5 text-text-dim hover:bg-white/10"
            :title="showTransfers ? '折叠' : '展开'"
            @click.stop="showTransfers = !showTransfers"
          >
            <component :is="showTransfers ? ChevronDown : ChevronUp" :size="11"/>
          </button>
        </span>
      </div>
      <div
        v-if="showTransfers"
        class="overflow-y-auto"
        :style="{height: queueHeight + 'px'}"
      >
        <div v-if="!transfer.tasks.length" class="px-2 py-2 text-center text-[11px] text-text-dim">暂无传输任务</div>
        <div
          v-for="t in transfer.tasks"
          :key="t.id"
          class="border-b border-line/30 px-1.5 py-1 text-[11px]"
        >
          <div class="flex items-center gap-1 text-text-sub">
            <component :is="t.direction === 'upload' ? ArrowUp : Download" :size="10"/>
            <span class="tl-ellipsis min-w-0 flex-1" :title="t.name">{{ t.name }}</span>
            <span
              v-if="t.status === 'transferring' && t.speed > 0"
              class="shrink-0 text-accent"
            >{{ fmtSize(t.speed) }}/s</span>
            <span class="shrink-0 text-[10px]" :class="t.status === 'transferring' ? 'text-accent' : t.status === 'completed' ? 'text-success' : t.status === 'failed' ? 'text-danger' : 'text-text-dim'">
              {{ statusText(t.status) }}
            </span>
            <button
              v-if="t.status === 'completed' && t.direction === 'download'"
              class="shrink-0 rounded px-0.5 text-[10px] text-primary hover:bg-primary/10"
              title="在资源管理器中定位文件"
              @click="revealDownload(t)"
            >定位</button>
            <button
              v-if="t.status === 'transferring' || t.status === 'queued' || t.status === 'paused'"
              class="icon-btn shrink-0"
              style="width: 14px; height: 14px"
              title="取消"
              @click="transfer.cancel(t.id)"
            ><X :size="9"/></button>
            <button
              v-if="!['transferring', 'queued', 'paused'].includes(t.status)"
              class="icon-btn shrink-0"
              style="width: 14px; height: 14px"
              title="移除记录"
              @click="transfer.remove(t.id)"
            ><Trash2 :size="9"/></button>
          </div>
          <div class="mt-0.5 flex items-center gap-1.5">
            <div class="h-1 min-w-0 flex-1 overflow-hidden rounded bg-overlay/30">
              <div
                class="h-full bg-primary transition-all"
                :style="{width: t.totalBytes ? Math.min(100, (t.transferredBytes / t.totalBytes) * 100) + '%' : '0%'}"
              />
            </div>
            <span class="shrink-0 text-[10px] text-text-dim">{{ fmtSize(t.transferredBytes) }} / {{ fmtSize(t.totalBytes) }}</span>
          </div>
        </div>
      </div>
    </div>

    <ContextMenu ref="menuRef"/>
  </div>
</template>

<style scoped>
.icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 20px;
  height: 20px;
  border-radius: 3px;
  color: var(--tl-text-sub);
  background: transparent;
  border: 0;
}
.icon-btn:hover:not(:disabled) {
  background: rgb(var(--tl-primary-rgb) / 0.15);
  color: var(--tl-primary);
}
.icon-btn:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}
.crumbs button + button::before {
  content: '/';
  color: var(--tl-text-dim);
  margin: 0 2px;
}
.path-input::selection {
  background: rgb(var(--tl-primary-rgb) / 0.35);
}
.file-scroll {
  scrollbar-width: thin;
}
.file-scroll::-webkit-scrollbar {
  width: 8px;
  height: 8px;
}
.file-scroll::-webkit-scrollbar-thumb {
  background: rgba(128, 128, 128, 0.35);
  border-radius: 4px;
}
.file-scroll::-webkit-scrollbar-track {
  background: transparent;
}
</style>