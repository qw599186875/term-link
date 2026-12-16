<script lang="ts" setup>
import {computed, reactive, ref} from 'vue'
import {
  ChevronRight, ClipboardPaste, Copy, Download, Folder, FolderPlus, Pencil, Plug, Plus,
  RefreshCw, Search, Star, Trash2, Upload
} from 'lucide-vue-next'
import {useDialog, useMessage} from 'naive-ui'
import ContextMenu from '@/components/common/ContextMenu.vue'
import type {MenuItem} from '@/components/common/ContextMenu.vue'
import SessionEditDialog from './SessionEditDialog.vue'
import HostKeyTrustDialog from '@/components/common/HostKeyTrustDialog.vue'
import {useHostKeyTrust} from '@/composables/useHostKeyTrust'
import {useSessionStore} from '@/stores/session'
import {useTabStore} from '@/stores/tab'
import {
  AddFolder, AddSession, DeleteFolder, DeleteSession,
  ExportAllDataToFile, ImportAllDataFromFile, SftpSessionConnect,
  SaveFolders, SaveSessions
} from '@/bridge'
import {setSessionConn} from '@/utils/sessionConn'
import {buildSSHRequest} from '@/utils/sshreq'
import {model} from '@/bridge/models'
import {
  collectSubtreeIds, deriveFolderPaths, reconcileFolderPaths, reconcileLeafPaths
} from '@/utils/tree'
import {nowISO, uid} from '@/utils/uid'
import {protocolMeta} from '@/utils/protocol'
import {promptForInput} from '@/utils/prompt'
import {startPointerDrag, type DropDetail} from '@/utils/pointerDrag'

type Session = model.SessionConfig
type Folder = model.SessionFolder

const sessionStore = useSessionStore()
const tabStore = useTabStore()
const message = useMessage()
const naiveDialog = useDialog()

/* 独立 SFTP 建连时的主机密钥指纹确认(首次连接 TOFU)。 */
const {
  visible: hostKeyOpen,
  busy: hostKeyBusy,
  state: hostKeyState,
  openPending: promptPendingHostKey,
  trust: trustHostKey
} = useHostKeyTrust()

const dialog = reactive({show: false, session: null as Session | null, parentFolderId: ''})
const menuRef = ref<InstanceType<typeof ContextMenu>>()
const expanded = ref<Record<string, boolean>>({})
const selected = ref('')
const filter = ref('')
const clipboard = ref<{kind: 'session' | 'folder'; id: string} | null>(null)

interface Row {
  kind: 'folder' | 'session'
  id: string
  name: string
  protocol?: string
  depth: number
  folder?: Folder
  leaf?: Session
  expanded?: boolean
  starred?: boolean
}

function sorted<T>(arr: T[], key: (x: T) => number): T[] {
  return [...arr].sort((a, b) => key(a) - key(b))
}

const rows = computed<Row[]>(() => {
  const q = filter.value.trim().toLowerCase()
  const forceOpen = q !== ''
  const foldersBy = new Map<string, Folder[]>()
  const leavesBy = new Map<string, Session[]>()
  for (const f of sessionStore.folders as Folder[]) {
    const k = f.parentFolderId || ''
    foldersBy.set(k, [...(foldersBy.get(k) || []), f])
  }
  for (const s of sessionStore.sessions as Session[]) {
    const k = s.parentFolderId || ''
    leavesBy.set(k, [...(leavesBy.get(k) || []), s])
  }
  const matches = (name: string) => !q || name.toLowerCase().includes(q)

  const out: Row[] = []
  const appendFolder = (f: Folder, depth: number) => {
    const kids = sorted(foldersBy.get(f.id) || [], (x) => x.sortOrder || 0)
    const leaves = sorted(leavesBy.get(f.id) || [], (x) => x.sortOrder || 0)
    const open = forceOpen || expanded.value[f.id] === true
    out.push({
      kind: 'folder', id: f.id, name: f.name, depth, folder: f,
      expanded: open
    })
    if (open) {
      for (const k of kids) appendFolder(k, depth + 1)
      for (const s of leaves) {
        if (!q || matches(s.name)) out.push({kind: 'session', id: s.id, name: s.name, protocol: s.protocol, depth: depth + 1, leaf: s, starred: sessionStore.isStarred('session', s.id)})
      }
    }
  }

  for (const f of sorted(foldersBy.get('') || [], (x) => x.sortOrder || 0)) appendFolder(f, 0)
  for (const s of sorted(leavesBy.get('') || [], (x) => x.sortOrder || 0)) {
    if (!q || matches(s.name)) out.push({kind: 'session', id: s.id, name: s.name, protocol: s.protocol, depth: 0, leaf: s, starred: sessionStore.isStarred('session', s.id)})
  }
  return out
})

function toggle(row: Row) {
  if (row.kind !== 'folder' || !row.folder) return
  expanded.value[row.id] = expanded.value[row.id] !== true
}

// ---- 打开/编辑 ----
function openNew(parentFolderId: string) {
  dialog.session = null
  dialog.parentFolderId = parentFolderId
  dialog.show = true
}
function openEdit(id: string) {
  const s = sessionStore.sessionById(id)
  if (!s) return
  dialog.session = s
  dialog.parentFolderId = s.parentFolderId || ''
  dialog.show = true
}

/**
 * 聚焦已存在的同会话标签并给出反馈。
 * 返回 true 表示已处理(不再新建); SSH 标签处于断开/失败态时顺带发起重连。
 */
function focusExistingTab(s: Session, kind: 'session' | 'sftp'): boolean {
  const tab = tabStore.tabs.find(
    (t) => t.sessionId === s.id && (t.panes[0]?.kind || 'session') === kind
  )
  if (!tab) return false
  tabStore.activate(tab.key)
  const pane = tab.panes[0]
  if (pane && (pane.status === 'error' || pane.status === 'disconnected') && s.protocol === 'ssh') {
    tabStore.requestReconnect(pane.id)
    message.info(`已切换到「${s.name}」, 正在重新连接`)
  } else if (pane?.status === 'connecting') {
    message.info(`「${s.name}」正在连接, 已切换到该标签`)
  } else {
    message.info(`「${s.name}」已在标签中打开`)
  }
  return true
}

/** 同会话多开时给标题加序号, 便于区分。 */
function titleFor(s: Session, forceNew: boolean): string {
  if (!forceNew) return s.name
  const n = tabStore.tabs.filter((t) => t.sessionId === s.id).length + 1
  return n > 1 ? `${s.name} (${n})` : s.name
}

/**
 * 独立 SFTP: 先用专用连接(无终端)建连, 成功后再开标签。
 * 失败若是主机密钥未确认, 弹指纹确认; 信任后复用同一连接 id 重试, 后端才能取回缓存的密钥。
 */
async function openSftp(s: Session, forceNew: boolean, connID = ''): Promise<void> {
  const id = connID || `sftp-${uid()}`
  try {
    message.loading('正在建立 SFTP 会话…')
    const cid = await SftpSessionConnect(id, s.id, buildSSHRequest(s))
    setSessionConn(s.id, cid)
    message.destroyAll()
    tabStore.openTab({
      kind: 'sftp',
      sessionId: s.id,
      connectionId: cid,
      title: `${titleFor(s, forceNew)} · SFTP`,
      protocol: 'sftp',
      color: protocolMeta('sftp').color
    }, forceNew)
  } catch (e) {
    message.destroyAll()
    const retried = await promptPendingHostKey(id, () => void openSftp(s, forceNew, id))
    if (!retried) message.error(String(e))
  }
}

async function connect(id: string, forceNew = false) {
  const s = sessionStore.sessionById(id)
  if (!s) return
  // 独立 SFTP: 专用会话(无终端)
  if (s.protocol === 'sftp') {
    // 已有 SFTP 标签时直接聚焦, 避免重复建连并覆盖会话→连接映射
    if (!forceNew && focusExistingTab(s, 'sftp')) return
    await openSftp(s, forceNew)
    return
  }
  // 已存在终端标签: 聚焦(断开态自动重连), 不重复建连
  if (!forceNew && focusExistingTab(s, 'session')) return
  const meta = protocolMeta(s.protocol)
  const key = tabStore.openTab({
    kind: 'session',
    sessionId: s.id,
    title: titleFor(s, forceNew),
    protocol: s.protocol,
    color: s.protocol === 'ssh' && s.username === 'root' ? '#F87171' : meta.color
  }, forceNew)
  // 非终端族(rdp/vnc/ftp/mosh…)由 PaneView 分发到对应视图,
  // 状态先落为 disconnected, 避免一直显示"连接中"。
  const pr = s.protocol
  if (pr !== 'ssh' && pr !== 'telnet' && pr !== 'serial') {
    const t = tabStore.tabs.find((x) => x.key === key)
    if (t?.panes[0]) tabStore.patchPane(t.panes[0].id, {status: 'disconnected'})
  }
}

async function exportAll() {
  const path = await ExportAllDataToFile()
  if (path) message.success(`已导出到 ${path}`)
  else message.info('已取消导出')
}

async function importAll() {
  const path = await ImportAllDataFromFile()
  if (path) {
    await sessionStore.loadAll()
    message.success(`已导入 ${path}`)
  } else message.info('已取消导入')
}

/** 手动刷新会话与文件夹(重新读盘)。 */
async function refreshAll() {
  try {
    await Promise.all([sessionStore.refreshSessions(), sessionStore.refreshFolders()])
    message.success('会话数据已刷新')
  } catch (e) {
    message.error(String(e))
  }
}

// ---- 文件夹操作 ----
function newFolder(parentId: string) {
  promptForInput({title: '新建文件夹', placeholder: '文件夹名称'})
    .then((name) => {
      if (!name) return
      const maxOrder = (sessionStore.folders as Folder[])
        .filter((f) => (f.parentFolderId || '') === (parentId || ''))
        .reduce((m, f) => Math.max(m, f.sortOrder || 0), -1)
      const f = {
        id: uid(), name: name, parentFolderId: parentId || undefined,
        folderPath: '', sortOrder: maxOrder + 1
      } as Folder
      const reconciled = reconcileFolderPaths([...sessionStore.folders, f] as Folder[])
      void SaveFolders(reconciled)
      void sessionStore.refreshFolders()
    })
}

function renameFolder(id: string) {
  const f = sessionStore.folderById(id)
  if (!f) return
  promptForInput({title: '重命名文件夹', defaultValue: f.name, placeholder: '新的名称'})
    .then((name) => {
      if (!name || name === f.name) return
      const all = (sessionStore.folders as Folder[]).map((x) =>
        x.id === id ? {...x, name} : x
      )
      const reconciled = reconcileFolderPaths(all)
      void SaveFolders(reconciled)
      void sessionStore.refreshFolders()
    })
}

function removeFolder(id: string) {
  const f = sessionStore.folderById(id)
  const n = collectSubtreeIds(sessionStore.folders as Folder[], id).size
  naiveDialog.warning({
    title: '删除文件夹',
    content: `将把文件夹「${f?.name}」及其下 ${n} 个文件夹与关联会话移入回收站, 可随时整棵还原或彻底删除。`,
    positiveText: '移入回收站',
    negativeText: '取消',
    onPositiveClick: () => {
      void DeleteFolder(id)
      void sessionStore.refreshFolders()
      void sessionStore.refreshSessions()
      message.success('已移入回收站')
    }
  })
}

function removeSession(id: string) {
  const s = sessionStore.sessionById(id)
  naiveDialog.warning({
    title: '删除会话',
    content: `确定删除会话「${s?.name || id}」? 将先移入回收站, 可还原或彻底删除。`,
    positiveText: '移入回收站',
    negativeText: '取消',
    onPositiveClick: () => {
      void DeleteSession(id)
      void sessionStore.refreshSessions()
      message.success('已移入回收站')
    }
  })
}

function pasteInto(folderId: string) {
  const c = clipboard.value
  if (!c) return
  clipboard.value = null
  if (c.kind === 'session') {
    const src = sessionStore.sessionById(c.id)
    if (!src) return
    const copy = {
      ...src,
      id: uid(),
      name: src.name + ' 副本',
      parentFolderId: folderId || undefined,
      createdAt: nowISO(),
      updatedAt: nowISO()
    } as Session
    void AddSession(copy)
    void sessionStore.refreshSessions()
  } else {
    const src = sessionStore.folderById(c.id)
    if (!src) return
    if (folderId === src.id) return
    if (collectSubtreeIds(sessionStore.folders as Folder[], src.id).has(folderId)) {
      message.warning('不能移动到自身或子文件夹下')
      return
    }
    const clone = (f: Folder, parentId: string | undefined): Folder[] => {
      const nid = uid()
      const node = {...f, id: nid, parentFolderId: parentId, folderPath: ''}
      const kids = (sessionStore.folders as Folder[]).filter(
        (x) => (x.parentFolderId || '') === f.id
      )
      const children: Folder[] = []
      for (const k of kids) children.push(...clone(k, nid))
      return [node, ...children]
    }
    const cloned = clone(src, folderId || undefined)
    const reconciled = reconcileFolderPaths([...sessionStore.folders, ...cloned] as Folder[])
    void SaveFolders(reconciled)
    void sessionStore.refreshFolders()
  }
}

// ---- 菜单 ----
function ctx(e: MouseEvent, row?: Row) {
  const items: MenuItem[] = []
  if (row?.kind === 'folder') {
    items.push(
      {label: '在此新建会话', icon: Plus, onClick: () => openNew(row.id)},
      {label: '新建子文件夹', icon: Plus, onClick: () => newFolder(row.id)},
      {divider: true},
      {label: '重命名', icon: Pencil, onClick: () => renameFolder(row.id)},
      {label: '复制', icon: Copy, onClick: () => (clipboard.value = {kind: 'folder', id: row.id})},
      {divider: true},
      {label: '删除文件夹', icon: Trash2, danger: true, onClick: () => removeFolder(row.id)}
    )
  } else if (row?.kind === 'session') {
    items.push(
      {label: '连接', icon: Plug, onClick: () => void connect(row.id)},
      {label: '在新标签中打开', icon: Plus, onClick: () => void connect(row.id, true)},
      {label: '编辑', icon: Pencil, onClick: () => openEdit(row.id)},
      {divider: true},
      {label: '复制', icon: Copy, onClick: () => (clipboard.value = {kind: 'session', id: row.id})},
      {label: '收藏', icon: Star, onClick: () => void sessionStore.toggleStar('session', row.id)},
      {divider: true},
      {label: '删除会话', icon: Trash2, danger: true, onClick: () => removeSession(row.id)}
    )
  } else {
    items.push(
      {label: '新建会话…', icon: Plus, onClick: () => openNew('')},
      {label: '新建文件夹…', icon: Plus, onClick: () => newFolder('')}
    )
  }
  if (clipboard.value && row) {
    items.push(
      {divider: true},
      {
        label: '粘贴到此处',
        icon: ClipboardPaste,
        onClick: () => pasteInto(row.kind === 'folder' ? row.id : '')
      }
    )
  }
  void menuRef.value?.show(e, items)
}

function onSaved() {
  const id = dialog.session?.id
  if (id) connect(id)
}

// ---- 拖拽 ----
function onRowPointerDown(row: Row, ev: PointerEvent) {
  startPointerDrag(ev, {
    type: row.kind === 'folder' ? 'session-folder' : 'session',
    id: row.id,
    label: row.name
  })
}

async function onDropInto(folderId: string, ev: Event) {
  const detail = (ev as CustomEvent<DropDetail>).detail
  const payload = detail?.payload
  if (!payload) return
  const id = typeof payload.id === 'string' ? payload.id : ''
  if (!id) return
  const kind = payload.type === 'session' ? 'session' : payload.type === 'session-folder' ? 'folder' : ''
  if (!kind) return
  try {
    if (kind === 'session') {
      const moved = sessionStore.sessionById(id)
      if (!moved || (moved.parentFolderId || '') === (folderId || '')) return
      const list = (sessionStore.sessions as Session[]).map((s) =>
        s.id === id ? model.SessionConfig.createFrom({...s, parentFolderId: folderId || undefined}) : s
      )
      const paths = deriveFolderPaths(sessionStore.folders as Folder[])
      await SaveSessions(reconcileLeafPaths(list, paths))
      await sessionStore.refreshSessions()
      message.success(`已移动会话「${moved.name}」`)
    } else {
      if (id === folderId) return
      if (collectSubtreeIds(sessionStore.folders as Folder[], id).has(folderId)) {
        message.warning('不能移动到自身或子文件夹下')
        return
      }
      const moved = sessionStore.folderById(id)
      if (!moved || (moved.parentFolderId || '') === (folderId || '')) return
      const list = (sessionStore.folders as Folder[]).map((f) =>
        f.id === id ? {...f, parentFolderId: folderId || undefined} : f
      )
      const reconciled = reconcileFolderPaths(list)
      await SaveFolders(reconciled)
      await sessionStore.refreshFolders()
      message.success(`已移动文件夹「${moved.name}」`)
    }
  } catch (e) {
    message.error(`移动失败: ${e instanceof Error ? e.message : String(e)}`)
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
          placeholder="搜索会话..."
        />
      </div>
    </div>
    <!-- 第二行: 操作按钮(含刷新) -->
    <div class="flex shrink-0 items-center gap-1 border-b border-line px-2 py-1">
      <button
        class="flex h-6 w-6 shrink-0 items-center justify-center rounded text-text-sub hover:bg-white/10 hover:text-text-main"
        title="刷新会话/文件夹"
        @click="refreshAll"
      >
        <RefreshCw :size="13"/>
      </button>
      <span class="mx-0.5 h-4 w-px shrink-0 bg-line"/>
      <button
        class="flex h-6 w-6 shrink-0 items-center justify-center rounded text-text-sub hover:bg-primary/10 hover:text-primary"
        title="新建会话"
        @click="openNew('')"
      >
        <Plus :size="14"/>
      </button>
      <button
        class="flex h-6 w-6 shrink-0 items-center justify-center rounded text-text-sub hover:bg-white/10 hover:text-text-main"
        title="新建文件夹"
        @click="newFolder('')"
      >
        <FolderPlus :size="14"/>
      </button>
      <button
        class="flex h-6 w-6 shrink-0 items-center justify-center rounded text-text-sub hover:bg-white/10 hover:text-text-main"
        title="导入会话"
        @click="importAll()"
      >
        <Upload :size="14"/>
      </button>
      <button
        class="flex h-6 w-6 shrink-0 items-center justify-center rounded text-text-sub hover:bg-white/10 hover:text-text-main"
        title="导出全部"
        @click="exportAll()"
      >
        <Download :size="14"/>
      </button>
    </div>

    <!-- 树区(根空白处可粘贴/新建; 拖放以文件夹行为落点) -->
    <div
      class="flex-1 overflow-y-auto py-1"
      @contextmenu.prevent="ctx($event)"
    >
      <div v-for="row in rows" :key="`${row.kind}-${row.id}`">
        <!-- 文件夹行 -->
        <div
          v-if="row.kind === 'folder'"
          class="group flex cursor-pointer items-center gap-1 rounded px-1 py-[2px] text-xs"
          :class="selected === row.id ? 'bg-primary/10' : 'hover:bg-white/5'"
          :style="{marginLeft: `${row.depth * 14}px`}"
          data-tl-drop="session-folder"
          data-tl-drop-accept="session,session-folder"
          @pointerdown="onRowPointerDown(row, $event)"
          @click="selected = row.id"
          @tl-drop="onDropInto(row.id, $event)"
          @contextmenu.stop.prevent="ctx($event, row)"
        >
          <span
            class="shrink-0 text-[12px] leading-none transition-transform"
            :class="row.expanded ? 'text-warn' : 'text-text-dim'"
            @click.stop="toggle(row)"
          >{{ row.expanded ? '▾' : '▸' }}</span>
          <Folder
            :size="13"
            class="shrink-0 text-warn/90"
            :class="row.expanded ? '' : 'opacity-80'"
          />
          <span
            class="tl-ellipsis flex-1 font-semibold text-text-main"
            @click.stop="toggle(row)"
            @dblclick.stop="toggle(row)"
          >{{ row.name }}</span>
          <Star
            v-if="row.starred"
            :size="12"
            class="shrink-0 fill-warn text-warn"
          />
        </div>
        <!-- 会话行 -->
        <div
          v-else
          class="group flex cursor-pointer items-center gap-1.5 rounded px-1 py-[2px] text-xs"
          :class="selected === row.id ? 'bg-primary/10' : 'hover:bg-white/5'"
          :style="{marginLeft: `${row.depth * 14 + 16}px`}"
          @pointerdown="onRowPointerDown(row, $event)"
          @click="selected = row.id"
          @dblclick="connect(row.id)"
          @contextmenu.stop.prevent="ctx($event, row)"
        >
          <span
            class="flex h-4 w-4 shrink-0 items-center justify-center"
            :title="protocolMeta(row.protocol || 'ssh').label"
            :style="{color: protocolMeta(row.protocol || 'ssh').color}"
          >
            <component :is="protocolMeta(row.protocol || 'ssh').icon" :size="14"/>
          </span>
          <span class="tl-ellipsis flex-1 text-text-2">{{ row.name }}</span>
          <Star
            :size="12"
            class="shrink-0 cursor-pointer transition"
            :class="row.starred
              ? 'fill-warn text-warn'
              : 'text-text-dim opacity-50 hover:!opacity-100 group-hover:opacity-80'"
            @click.stop="void sessionStore.toggleStar('session', row.id)"
          />
        </div>
        <!-- 文件夹行下方保留间距 -->
        <div
          v-if="row.kind === 'folder'"
          class="h-[5px] w-full"
          :style="{marginLeft: `${row.depth * 14 + 16}px`}"
        />
      </div>

      <div v-if="!rows.length" class="px-2 py-6 text-center text-xs text-text-dim">
        {{ filter ? '未找到匹配会话' : '暂无会话 — 新建或导入会话开始使用' }}
      </div>
      <!-- 根放置区 -->
      <div
        class="mt-1 flex h-7 items-center justify-center rounded border border-dashed text-[11px] transition-colors"
        :class="'border-line text-text-dim hover:border-primary/40 hover:text-text-sub'"
        :style="{display: rows.length ? 'flex' : 'none'}"
        data-tl-drop="session-root"
        data-tl-drop-accept="session,session-folder"
        @tl-drop="onDropInto('', $event)"
      >
        拖放到根目录
      </div>
    </div>

    <SessionEditDialog
      v-model:show="dialog.show"
      :session="dialog.session"
      :parent-folder-id="dialog.parentFolderId"
      @saved="onSaved"
    />

    <!-- 独立 SFTP 首次连接: 主机密钥指纹确认 -->
    <HostKeyTrustDialog
      v-model:show="hostKeyOpen"
      :host="hostKeyState?.host || ''"
      :fingerprint="hostKeyState?.fingerprint || ''"
      :key-type="hostKeyState?.keyType || ''"
      :changed="!!hostKeyState?.changed"
      :busy="hostKeyBusy"
      @trust="trustHostKey"
    />

    <ContextMenu ref="menuRef"/>
  </div>
</template>
