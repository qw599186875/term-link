<script lang="ts" setup>
import {computed, onBeforeUnmount, onMounted, reactive, ref, watch} from 'vue'
import {
  ArrowUp, ChevronDown, ChevronUp, Code, Download, ExternalLink, File, FileArchive, Folder, FolderDown, FolderUp,
  Link2, Pause, Pencil, Play, Plus, RefreshCw, Shield, ShieldAlert, ShieldCheck, Star, Trash2, Upload, UserCog, X, Zap
} from 'lucide-vue-next'
import {useDialog, useMessage} from 'naive-ui'
import {model} from '@/bridge/models'
import {
  ClipboardSetText, GetSettings, PickLocalDir, PickLocalFile, PickSaveFile, RevealInFolder,
  SftpBeginDragOut, SftpDelete, SftpDeleteFast, SftpElevationError, SftpHomeDir, SftpListDir, SftpMkdir, SftpOpenEditorWindow, SftpRename,
  TransferStart, TransferStartDir, TransferStartTarDownload, TransferStartTarUpload, TransferUploadPaths,
  onSshStatus
} from '@/bridge'
import {FILES_DROPPED_EVENT, type FilesDroppedDetail} from '@/composables/useNativeFileDrop'
import {beginNativeDragOut as beginNativeDragOutGuard, isNativeDragOutActive} from '@/utils/nativeDragOut'
import {suppressNextClick} from '@/utils/pointerDrag'
import {getSessionConn} from '@/utils/sessionConn'
import {useTabStore} from '@/stores/tab'
import {useSessionStore} from '@/stores/session'
import {useEditorStore} from '@/stores/editor'
import {joinRemotePath} from '@/utils/remotePath'
import {isSessionClosedError, requestSshReconnect} from '@/utils/sshErrors'
import {showOpError, showOperationError} from '@/utils/opError'
import {checkEditable} from '@/utils/textFile'
import type {SshStatusPayload} from '@/types/events'
import {loadBookmarks, saveBookmarks, type PathBookmark} from '@/utils/bookmarks'
import {promptForInput} from '@/utils/prompt'
import {formatLocalShort} from '@/utils/time'
import {useTransferStore, transferFailTitle} from '@/stores/transfer'
import ContextMenu from '@/components/common/ContextMenu.vue'
import type {MenuItem} from '@/components/common/ContextMenu.vue'
import HoverInfoCard from '@/components/common/HoverInfoCard.vue'
import SftpAttrDialog from './SftpAttrDialog.vue'

type FileEntry = model.FileEntry

const props = defineProps<{sessionId: string; connId?: string}>()
const emit = defineEmits<{'dir-change': [dir: string]}>()
const message = useMessage()
const dialog = useDialog()
const transfer = useTransferStore()
const editorStore = useEditorStore()

// 优先使用调用方传入的连接 id(同会话多开时各标签独立), 否则按会话映射回退。
const connId = computed(() => props.connId || getSessionConn(props.sessionId) || '')
const entries = ref<FileEntry[]>([])
const path = ref('/')

/* ---- 错误归类: SSH 会话已断开类错误 → 触发自动重连; 其余失败弹窗展示具体原因 ---- */
/** 包装 SFTP 操作: 失败时若是连接已断开则派发 tl-ssh-reconnect, 否则弹窗提示原因。
 *  silent 用于试探性调用(链接跳转、连接建立前的首次加载): 不弹提示也不触发重连。 */
async function safeCall<T>(fn: () => Promise<T>, actionLabel: string, silent = false, target?: string): Promise<T | undefined> {
  try {
    return await fn()
  } catch (e) {
    if (isSessionClosedError(e)) {
      if (!silent) {
        message.warning(`SSH 连接已断开, 正在尝试自动重连(${actionLabel})…`)
        requestSshReconnect({sessionId: props.sessionId, connId: connId.value, action: actionLabel})
      }
    } else if (!silent) {
      showOpError(`${actionLabel}失败`, e, target ? {target} : undefined)
    }
    return undefined
  }
}
const pathBuf = ref('/')
const loading = ref(false)
const selected = ref<string | null>(null)
/** `..` 行选中态: 与普通目录一致, 单击选中、双击返回上一级。 */
const parentSelected = ref(false)
const bookmarks = ref<PathBookmark[]>([])
const menuRef = ref<InstanceType<typeof ContextMenu> | null>()
const hoverRef = ref<InstanceType<typeof HoverInfoCard> | null>(null)
const showTransfers = ref(true)

/** 文件行悬停简要信息: 名称/类型/大小/修改时间/权限/所属/路径。 */
function onRowHover(ev: MouseEvent, e: FileEntry) {
  const kind = e.isSymlink
    ? `软链接${e.linkBroken ? '(断链)' : e.linkIsDir ? '(目录)' : '(文件)'}`
    : (e.isDir ? '目录' : '文件')
  hoverRef.value?.open(ev, {
    title: e.name,
    subtitle: kind,
    rows: [
      {label: '类型', value: kind},
      {label: '大小', value: e.isDir ? '-' : fmtSize(e.size)},
      {label: '修改时间', value: formatLocalShort(e.modified)},
      {label: '权限', value: e.permissions || '-'},
      {label: '所属', value: formatOwnerGroup(e)},
      ...(e.isSymlink ? [{label: '目标', value: e.linkTarget || '-'}] : []),
      {label: '路径', value: e.path}
    ]
  })
}

/* ---- 提权状态: sudo 启动 sftp-server 失败时后端会回退普通 SFTP, 这里提示可关闭 ---- */
const elevErr = ref('')
const elevErrClosed = ref(false)
/** 读取当前连接的 SFTP 提权失败原因(空串表示未启用或正常)。 */
async function loadElevationInfo(id: string) {
  elevErr.value = ''
  elevErrClosed.value = false
  if (!id) return
  try {
    elevErr.value = String((await SftpElevationError(id)) || '')
  } catch {
    elevErr.value = ''
  }
}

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
  {key: 'owner', label: '所属', def: 110, align: 'right'}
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
  // 目录(含指向目录的链接)始终在顶部
  list.sort((a, b) => (entryIsDir(a) === entryIsDir(b) ? 0 : entryIsDir(a) ? -1 : 1))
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

watch(path, (v) => {
  pathBuf.value = v
  // 通知外层(文件映射面板的上传目标联动)
  emit('dir-change', v)
})
function submitPath() {
  let p = (pathBuf.value || '').trim()
  if (!p) p = '/'
  if (p !== path.value) void load(p)
  else pathBuf.value = path.value
}

const selectedEntry = computed(() =>
  entries.value.find((e) => e.path === selected.value) || null
)

/** 选中项是否可下载: 非目录且不是断链(断链没有可读取的目标)。 */
const selectedDownloadable = computed(() => {
  const e = selectedEntry.value
  return Boolean(e && !entryIsDir(e) && !(e.isSymlink && e.linkBroken))
})

/** 可进入的目录: 真实目录或指向目录的软链接。 */
function entryIsDir(e: FileEntry): boolean {
  return e.isDir || Boolean(e.isSymlink && e.linkIsDir && !e.linkBroken)
}

/** 链接目标短名(用于名称列提示), 断链显示明确标识, 指向根目录显示 "/"。 */
function linkShort(e: FileEntry): string {
  if (e.linkBroken) return '断链'
  const raw = e.linkTarget || ''
  const t = raw.replace(/\/+$/, '')
  // 目标是根目录(如 / 或 /../)时替换后为空, 不能退化成 '?'
  if (!t) return raw.startsWith('/') ? '/' : '?'
  return t.split('/').pop() || t
}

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

/** 所属列文本: 同时显示所属用户与所属组(owner:group), 缺失部分省略, 都没有显示 '-'。 */
function formatOwnerGroup(e: FileEntry): string {
  const owner = (e.owner || '').trim()
  const group = (e.group || '').trim()
  if (owner && group) return `${owner}:${group}`
  return owner || group || '-'
}

function ownerGroupTitle(e: FileEntry): string {
  const owner = (e.owner || '').trim()
  const group = (e.group || '').trim()
  if (!owner && !group) return '无所属信息'
  return `所属用户: ${owner || '-'}，所属组: ${group || '-'}`
}

async function load(dir?: string, silent = false): Promise<boolean> {
  if (dir !== undefined) path.value = dir
  if (!connId.value) {
    entries.value = []
    return false
  }
  loading.value = true
  selected.value = null
  parentSelected.value = false
  try {
    const data = await safeCall(() => SftpListDir(connId.value, path.value), '列目录', silent, path.value)
    if (data) {
      entries.value = data
      return true
    }
    return false
  } finally {
    loading.value = false
  }
}

/** 读取远程编辑大小上限(读取失败回落默认 5MB)。 */
async function editorLimitBytes(): Promise<number> {
  try {
    const s = await GetSettings()
    return Number(s.sftpEditorMaxBytes) || 5 * 1024 * 1024
  } catch {
    return 5 * 1024 * 1024
  }
}

/** 打开内置编辑器: 在独立原生窗口中编辑(不占用主窗口标签), 先做扩展名/大小预检。 */
async function openEditorWindow(e: FileEntry) {
  if (!connId.value) return message.warning('连接尚未建立')
  const maxBytes = await editorLimitBytes()
  const check = checkEditable(e.name, Number(e.size), maxBytes)
  if (!check.ok) return message.warning(check.reason || '该文件不支持在线编辑')
  const cid = connId.value
  try {
    const focused = await SftpOpenEditorWindow(cid, props.sessionId, e.path)
    if (focused) message.info('该文件已在编辑窗口中打开, 已切换到已有窗口')
  } catch (err) {
    if (isSessionClosedError(err)) {
      message.warning('SSH 连接已断开, 正在尝试自动重连(打开编辑器)…')
      requestSshReconnect({sessionId: props.sessionId, connId: cid, action: '打开编辑器'})
    } else {
      showOpError('打开编辑器失败', err, {target: e.path})
    }
  }
}

/** 用本机编辑器编辑: 后端生成本地副本并唤起编辑器, 同时打开会话标签。 */
async function openExternalEditor(e: FileEntry) {
  if (!connId.value) return message.warning('连接尚未建立')
  const maxBytes = await editorLimitBytes()
  const check = checkEditable(e.name, Number(e.size), maxBytes)
  if (!check.ok) return message.warning(check.reason || '该文件不支持在线编辑')
  const cid = connId.value
  try {
    const s = await editorStore.begin(cid, props.sessionId, e.path)
    useTabStore().openTab({
      kind: 'editor',
      title: e.name,
      sessionId: props.sessionId,
      connectionId: cid,
      filePath: e.path,
      editorMode: 'external',
      editId: s.id
    })
  } catch (err) {
    if (isSessionClosedError(err)) {
      message.warning('SSH 连接已断开, 正在尝试自动重连(打开本机编辑器)…')
      requestSshReconnect({sessionId: props.sessionId, connId: cid, action: '打开本机编辑器'})
    } else {
      showOpError('打开本机编辑器失败', err, {target: e.path})
    }
  }
}

/** 当前条目是否可编辑: 非目录且不是断链(指向文件的软链接可编辑)。 */
function entryEditable(e: FileEntry): boolean {
  return !entryIsDir(e) && !(e.isSymlink && e.linkBroken)
}

/** 双击打开: 目录进入; 目录链接优先按链接路径进入, 失败回退真实目标; 断链给出提示。 */
async function openEntry(e: FileEntry) {
  if (e.isDir) {
    await load(e.path)
    return
  }
  if (!e.isSymlink) {
    await openEditorWindow(e)
    return
  }
  if (e.linkBroken) {
    showOperationError({
      title: '打开失败',
      reason: `链接「${e.name}」的目标不存在: ${e.linkTarget || '未知'}`,
      target: e.path
    })
    return
  }
  if (!e.linkIsDir) {
    // 指向文件的链接可直接编辑(写入会跟随链接更新目标文件)。
    await openEditorWindow(e)
    return
  }
  const prev = path.value
  const ok = await load(e.path, true)
  if (ok) return
  // 某些服务端不允许对链接路径 opendir, 回退到解析后的真实目录。
  if (e.linkTarget && e.linkTarget !== e.path) {
    const ok2 = await load(e.linkTarget, true)
    if (ok2) return
  }
  path.value = prev
  pathBuf.value = prev
  showOperationError({
    title: '进入目录失败',
    reason: `无法进入链接「${e.name}」: 目标不可访问或权限不足`,
    target: e.path
  })
}

/** 从链接条目直接跳转到其解析后的目标目录。 */
async function openLinkTarget(e: FileEntry) {
  if (!e.linkTarget) return
  if (e.linkBroken) return message.warning('链接目标不存在')
  if (e.linkIsDir) await load(e.linkTarget)
  else {
    selected.value = e.path
    parentSelected.value = false
  }
}

function copyLinkTarget(e: FileEntry) {
  if (!e.linkTarget) return
  void ClipboardSetText(e.linkTarget).then((ok) => {
    if (ok) message.success('链接目标已复制')
    else message.warning('复制失败: 剪贴板不可用, 目标为 ' + e.linkTarget)
  })
}

async function refresh() {
  await load(path.value)
}

/** 远端路径标准化: 去掉末尾多余斜杠, 根目录保持 '/'。 */
function normRemoteDir(p: string): string {
  const t = (p || '').replace(/\/+$/, '')
  return t || '/'
}

// 上传任务完成: 刷新当前目录列表(上传是异步任务, 提交时刷新还看不到新文件)。
// 目标条目(文件或文件夹)的父目录即当前目录时刷新; 仅刷新对应会话的面板。
watch(() => transfer.uploadDone, (v) => {
  if (!v) return
  if (v.sessionId && props.sessionId && v.sessionId !== props.sessionId) return
  const parent = normRemoteDir(parentOf(normRemoteDir(v.remotePath)) || '/')
  if (parent === normRemoteDir(path.value)) {
    void load(normRemoteDir(path.value), true)
  }
})

async function mkdir() {
  const name = await promptForInput({title: '新建文件夹', placeholder: '名称'})
  if (!name) return
  const target = joinRemote(path.value, name)
  const ok = await safeCall(() => SftpMkdir(connId.value, target), '新建文件夹', false, target)
  if (ok !== undefined) await refresh()
}

async function upload() {
  if (!connId.value) return message.warning('连接尚未建立')
  const local = await PickLocalFile('选择要上传的文件')
  if (!local) return
  const name = local.split(/[\\/]/).pop() || 'file'
  const remote = joinRemote(path.value, name)
  const ok = await safeCall(
    () =>
      TransferStart({
        connId: connId.value,
        sessionId: props.sessionId,
        serverIp: '',
        direction: 'upload',
        name,
        localPath: local,
        remotePath: remote
      }),
    '上传文件', false, name
  )
  if (ok !== undefined) message.info(`已加入上传队列: ${name}`)
}

/** 批量上传本地路径: 文件走单文件任务, 目录由后端递归枚举为整目录任务。 */
async function uploadLocalPaths(localPaths: string[]) {
  if (!connId.value) return message.warning('连接尚未建立')
  const paths = localPaths.filter(Boolean)
  if (!paths.length) return
  const dir = path.value
  const ids = await safeCall(
    () => TransferUploadPaths(connId.value, props.sessionId, paths, dir),
    '上传', false, dir
  )
  if (!ids?.length) return
  message.success(`已加入上传队列 ${ids.length} 项(目标 ${dir})`)
}

/** 工具栏「上传文件夹」: 选本地目录后整目录上传, 远端保持相对结构。 */
async function uploadFolder() {
  if (!connId.value) return message.warning('连接尚未建立')
  const dir = await PickLocalDir('选择要上传的文件夹')
  if (!dir) return
  await uploadLocalPaths([dir])
}

/** 压缩上传: 本地打包 tar.gz 一次上传, 由远端解包(大量小文件时明显更快)。 */
async function uploadFolderTar() {
  if (!connId.value) return message.warning('连接尚未建立')
  const dir = await PickLocalDir('选择要压缩上传的文件夹')
  if (!dir) return
  const name = dir.split(/[\\/]/).filter(Boolean).pop() || 'folder'
  const remote = joinRemote(path.value, name)
  const ok = await safeCall(
    () =>
      TransferStartTarUpload({
        connId: connId.value,
        sessionId: props.sessionId,
        serverIp: '',
        name,
        localPath: dir,
        remotePath: remote
      }),
    '压缩上传', false, name
  )
  if (ok) message.info(`已加入压缩上传队列: ${name}`)
}

/** 工具栏上传入口: 普通文件夹上传 / 压缩上传 二选一。 */
function openUploadMenu(ev: MouseEvent) {
  if (!connId.value) return message.warning('连接尚未建立')
  void menuRef.value?.show(ev, [
    {label: '上传文件夹(保持结构)', icon: FolderUp, onClick: () => void uploadFolder()},
    {label: '压缩上传 (tar.gz)', icon: FileArchive, onClick: () => void uploadFolderTar()}
  ])
}

/* ---- 系统文件拖入上传: 落点必须在本面板内(同会话可多开多个 SFTP 面板) ---- */
const rootEl = ref<HTMLElement | null>(null)

function onFilesDropped(ev: Event) {
  if (isNativeDragOutActive()) return
  const detail = (ev as CustomEvent<FilesDroppedDetail>).detail
  if (!detail?.target || !rootEl.value) return
  if (!rootEl.value.contains(detail.target)) return
  void uploadLocalPaths(detail.paths)
}

/* ---- 列表内拖拽移动 / 拖出面板下载 ----
 * 手势状态机: pending(按下未超阈值) → internal(面板内拖拽, 落点=文件夹或 ..)
 *             ↘ native(指针移出面板, 切换为系统原生拖出下载)
 */
const DRAG_THRESHOLD_PX = 5
const GHOST_OFFSET_PX = 12

type RowDragMode = 'pending' | 'internal' | 'native'

interface RowDragState {
  entry: FileEntry
  pointerId: number
  startX: number
  startY: number
  mode: RowDragMode
  ghost: HTMLElement | null
  hoverEl: HTMLElement | null
  sourceEl: Element | null
}

let rowDrag: RowDragState | null = null

/** 是否允许作为“移入文件夹”的落点: 真实目录(不含目录软链接, 避免经链接移入自身)。 */
function canDropInto(e: FileEntry): boolean {
  return e.isDir && !e.isSymlink
}

function isInsidePanel(ev: PointerEvent): boolean {
  const el = rootEl.value
  if (!el) return false
  // 指针移出应用窗口时 client 坐标可能被钳制到窗口边界, 同样视为拖出面板
  if (ev.clientX <= 0 || ev.clientY <= 0 || ev.clientX >= window.innerWidth - 1 || ev.clientY >= window.innerHeight - 1) {
    return false
  }
  const r = el.getBoundingClientRect()
  return ev.clientX >= r.left && ev.clientX <= r.right && ev.clientY >= r.top && ev.clientY <= r.bottom
}

function dropTargetElAt(x: number, y: number): HTMLElement | null {
  const under = document.elementFromPoint(x, y)
  if (!(under instanceof Element)) return null
  const el = under.closest<HTMLElement>('[data-sftp-drop]')
  if (!el || !rootEl.value?.contains(el)) return null
  return el
}

/** 校验移动目标: same=已在目标目录; self=移入自身/子目录; ok=允许。 */
function moveTargetState(entry: FileEntry, targetDir: string): 'same' | 'self' | 'ok' {
  const dir = normRemoteDir(targetDir)
  if (dir === normRemoteDir(path.value)) return 'same'
  const p = entry.path.replace(/\/+$/, '')
  if (entryIsDir(entry) && (dir === p || dir.startsWith(p + '/'))) return 'self'
  return 'ok'
}

function setDragHover(st: RowDragState, el: HTMLElement | null) {
  if (st.hoverEl === el) return
  if (st.hoverEl) st.hoverEl.classList.remove('tl-drop-hover')
  st.hoverEl = el
  if (el) el.classList.add('tl-drop-hover')
}

function moveGhost(ghost: HTMLElement, x: number, y: number) {
  ghost.style.transform = `translate3d(${x + GHOST_OFFSET_PX}px, ${y + GHOST_OFFSET_PX}px, 0)`
}

/** 仅清理拖拽视觉/监听/指针捕获与状态, 不发起任何移动或下载。 */
function detachRowDrag(st: RowDragState) {
  if (rowDrag === st) rowDrag = null
  window.removeEventListener('pointermove', onRowPointerMove, true)
  window.removeEventListener('pointerup', onRowPointerUp, true)
  window.removeEventListener('pointercancel', onRowPointerCancel, true)
  window.removeEventListener('keydown', onRowDragKey, true)
  window.removeEventListener('blur', onRowDragCancel, true)
  setDragHover(st, null)
  st.ghost?.remove()
  document.body.classList.remove('tl-pointer-dragging')
  if (st.sourceEl && st.sourceEl.hasPointerCapture?.(st.pointerId)) {
    try {
      st.sourceEl.releasePointerCapture(st.pointerId)
    } catch {
      // 指针捕获已释放时忽略
    }
  }
}

function cancelRowDrag(suppressClick = false) {
  const st = rowDrag
  if (!st) return
  detachRowDrag(st)
  if (suppressClick) suppressNextClick()
}

/** 行上按下左键: 记录起点, 移动超过阈值后再判断是面板内移动还是拖出面板下载。 */
function onRowPointerDown(ev: PointerEvent, e: FileEntry) {
  if (ev.button !== 0 || !connId.value) return
  const target = ev.target instanceof Element ? ev.target : null
  if (target?.closest('button, input, textarea, select, [data-no-drag]')) return
  cancelRowDrag()
  rowDrag = {
    entry: e, pointerId: ev.pointerId, startX: ev.clientX, startY: ev.clientY,
    mode: 'pending', ghost: null, hoverEl: null,
    sourceEl: ev.currentTarget instanceof Element ? ev.currentTarget : null
  }
  window.addEventListener('pointermove', onRowPointerMove, {capture: true, passive: false})
  window.addEventListener('pointerup', onRowPointerUp, true)
  window.addEventListener('pointercancel', onRowPointerCancel, true)
  window.addEventListener('keydown', onRowDragKey, true)
  window.addEventListener('blur', onRowDragCancel, true)
}

function updateInternalHover(st: RowDragState, x: number, y: number) {
  const el = dropTargetElAt(x, y)
  if (!el) {
    setDragHover(st, null)
    return
  }
  const dir = el.dataset.sftpDrop || ''
  setDragHover(st, dir && moveTargetState(st.entry, dir) === 'ok' ? el : null)
}

function onRowPointerMove(ev: PointerEvent) {
  const st = rowDrag
  if (!st || ev.pointerId !== st.pointerId || st.mode === 'native') return
  if (st.mode === 'pending') {
    if (Math.hypot(ev.clientX - st.startX, ev.clientY - st.startY) < DRAG_THRESHOLD_PX) return
    // 刚超过阈值时已离开面板(快速拖出): 直接切换系统拖出, 不创建应用内浮层
    if (!isInsidePanel(ev)) {
      void switchToNativeDrag(st)
      return
    }
    st.mode = 'internal'
    const ghost = document.createElement('div')
    ghost.className = 'tl-drag-ghost'
    ghost.textContent = st.entry.name
    document.body.appendChild(ghost)
    st.ghost = ghost
    document.body.classList.add('tl-pointer-dragging')
    if (st.sourceEl) {
      try {
        st.sourceEl.setPointerCapture?.(st.pointerId)
      } catch {
        // 不支持指针捕获时退化为普通 window 监听
      }
    }
  }
  ev.preventDefault()
  if (!isInsidePanel(ev)) {
    setDragHover(st, null)
    void switchToNativeDrag(st)
    return
  }
  if (st.ghost) moveGhost(st.ghost, ev.clientX, ev.clientY)
  updateInternalHover(st, ev.clientX, ev.clientY)
}

/** 指针移出 SFTP 面板: 取消面板内拖拽并切换为系统原生拖出下载。 */
async function switchToNativeDrag(st: RowDragState) {
  if (st.mode === 'native' || rowDrag !== st) return
  st.mode = 'native'
  const entry = st.entry
  detachRowDrag(st)
  suppressNextClick()
  await beginNativeDragOut(entry)
}

function onRowPointerUp(ev: PointerEvent) {
  const st = rowDrag
  if (!st || ev.pointerId !== st.pointerId) return
  if (st.mode === 'pending') {
    cancelRowDrag()
    return
  }
  if (st.mode !== 'internal') return
  ev.preventDefault()
  const under = dropTargetElAt(ev.clientX, ev.clientY)
  const targetDir = under?.dataset.sftpDrop || ''
  const entry = st.entry
  detachRowDrag(st)
  suppressNextClick()
  if (!targetDir) return
  const state = moveTargetState(entry, targetDir)
  if (state === 'self') {
    message.warning('不能移动到自身或子文件夹下')
    return
  }
  if (state === 'same') return
  void moveEntryToDir(entry, targetDir)
}

function onRowPointerCancel(ev: PointerEvent) {
  if (!rowDrag || ev.pointerId !== rowDrag.pointerId) return
  cancelRowDrag(true)
}

function onRowDragKey(ev: KeyboardEvent) {
  if (ev.key !== 'Escape' || !rowDrag) return
  ev.preventDefault()
  cancelRowDrag(true)
}

function onRowDragCancel() {
  cancelRowDrag(true)
}

/** 面板内移动: 用 SFTP 重命名把条目移动到目标目录(同名/权限等错误由后端返回)。 */
async function moveEntryToDir(entry: FileEntry, targetDir: string) {
  const cid = connId.value
  if (!cid) return
  const dir = normRemoteDir(targetDir)
  const dst = joinRemote(dir, entry.name)
  if (dst === entry.path) return
  const ok = await safeCall(
    async () => {
      await SftpRename(cid, entry.path, dst)
      return true
    },
    '移动', false, entry.name
  )
  if (ok) {
    message.success(`已移动「${entry.name}」到 ${dir}`)
    await refresh()
  }
}

/** 发起系统原生拖出: 期间隔离上传遮罩与外部文件拖入事件, 结束后恢复。 */
async function beginNativeDragOut(entry: FileEntry) {
  const cid = connId.value
  if (!cid) return
  if (entry.isSymlink && entry.linkBroken) {
    showOperationError({
      title: '拖拽下载失败',
      reason: `链接「${entry.name}」的目标不存在, 无法下载`,
      target: entry.path
    })
    return
  }
  const release = beginNativeDragOutGuard(rootEl.value)
  try {
    await safeCall(
      () => SftpBeginDragOut(cid, entry.path, entry.name),
      '拖拽下载', false, entry.name
    )
  } finally {
    release()
  }
}

async function downloadEntry(e: FileEntry) {
  if (!connId.value || entryIsDir(e)) return
  // 断链没有可读取的目标, 直接下载只会报服务端错误, 先给出明确提示
  if (e.isSymlink && e.linkBroken) {
    showOperationError({
      title: '下载失败',
      reason: `链接「${e.name}」的目标不存在, 无法下载`,
      target: e.path
    })
    return
  }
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
    '下载文件', false, e.name
  )
}

function removeEntry(e: FileEntry) {
  const what = e.isSymlink ? '符号链接' : e.isDir ? '目录' : '文件'
  // 后端对真实目录做递归删除, 提示里必须说明会连同内容一起删除
  const extra = e.isSymlink
    ? '(仅删除链接本身, 不影响目标)'
    : e.isDir
      ? '(目录将递归删除, 其中全部内容一并删除)'
      : ''
  dialog.warning({
    title: '删除确认',
    content: `删除${what} ${e.name}${extra}?`,
    positiveText: '删除',
    negativeText: '取消',
    onPositiveClick: () => {
      void safeCall(() => SftpDelete(connId.value, e.path).then(() => refresh()), '删除文件', false, e.path)
    }
  })
}

async function renameEntry(e: FileEntry) {
  const name = await promptForInput({title: '重命名', defaultValue: e.name})
  if (!name || name === e.name) return
  const target = joinRemote(path.value, name)
  const ok = await safeCall(
    () => SftpRename(connId.value, e.path, target),
    '重命名', false, target
  )
  if (ok !== undefined) await refresh()
}

/** 在所选本地目录下重建同名文件夹; 名称中的 Windows 非法字符替换为下划线。 */
function localTargetDir(dir: string, name: string): string {
  const safeName = name.replace(/[\\/:*?"<>|]/g, '_') || 'folder'
  const sep = dir.includes('\\') ? '\\' : '/'
  return /[\\/]$/.test(dir) ? dir + safeName : dir + sep + safeName
}

/** 目录链接: 优先按解析后的真实目标遍历, 部分服务端不允许对链接路径 opendir。 */
function remoteRootOf(e: FileEntry): string {
  return e.isSymlink && e.linkIsDir && e.linkTarget ? e.linkTarget : e.path
}

/** 整目录下载: 选本地根目录后交给传输队列递归枚举并聚合进度。 */
async function downloadFolder(e: FileEntry) {
  if (!connId.value) return message.warning('连接尚未建立')
  if (e.isSymlink && e.linkBroken) {
    showOperationError({
      title: '下载失败',
      reason: `链接「${e.name}」的目标不存在, 无法下载`,
      target: e.path
    })
    return
  }
  const dir = await PickLocalDir(`选择「${e.name}」的保存目录`)
  if (!dir) return
  const ok = await safeCall(
    () =>
      TransferStartDir({
        connId: connId.value,
        sessionId: props.sessionId,
        serverIp: '',
        name: e.name,
        localPath: localTargetDir(dir, e.name),
        remotePath: remoteRootOf(e)
      }),
    '下载整个文件夹', false, e.name
  )
  if (ok) message.info(`已加入传输队列: ${e.name}`)
}

/** 压缩下载: 远端打包 tar.gz 后一次性下载再本地解包(大量小文件时明显更快)。 */
async function downloadFolderTar(e: FileEntry) {
  if (!connId.value) return message.warning('连接尚未建立')
  if (e.isSymlink && e.linkBroken) {
    showOperationError({
      title: '下载失败',
      reason: `链接「${e.name}」的目标不存在, 无法下载`,
      target: e.path
    })
    return
  }
  const dir = await PickLocalDir(`选择「${e.name}」的保存目录(压缩下载)`)
  if (!dir) return
  const ok = await safeCall(
    () =>
      TransferStartTarDownload({
        connId: connId.value,
        sessionId: props.sessionId,
        serverIp: '',
        name: e.name,
        localPath: localTargetDir(dir, e.name),
        remotePath: remoteRootOf(e)
      }),
    '压缩下载', false, e.name
  )
  if (ok) message.info(`已加入压缩下载队列: ${e.name}`)
}

/* ---- 权限/归属对话框(标题栏可拖动, 支持递归与目录组继承) ---- */
const attrShow = ref(false)
const attrEntry = ref<FileEntry | null>(null)
const attrTab = ref<'perm' | 'special' | 'owner'>('perm')
function openAttr(e: FileEntry, t: 'perm' | 'special' | 'owner') {
  if (!connId.value) return message.warning('连接尚未建立')
  attrEntry.value = e
  attrTab.value = t
  attrShow.value = true
}

/** 快速删除(rm -rf): 一级目录必须输入目录名确认, 其余走普通二次确认。 */
function fastDeleteEntry(e: FileEntry) {
  if (!connId.value) return message.warning('连接尚未建立')
  const segs = e.path.split('/').filter(Boolean)
  if (!segs.length) return message.warning('不能删除根目录')
  if (segs.length === 1) {
    promptForInput({
      title: `删除一级目录「${e.name}」`,
      placeholder: `请输入 ${e.name} 以确认`,
      defaultValue: ''
    }).then((v) => {
      if (!v) return
      if (v !== e.name) {
        message.warning('输入的目录名不匹配, 已取消')
        return
      }
      void doFastDelete(e, v)
    })
    return
  }
  dialog.warning({
    title: '快速删除确认',
    content: `将使用 rm -rf 删除 ${e.path} 及其全部内容, 不可恢复, 确定继续?`,
    positiveText: '删除',
    negativeText: '取消',
    onPositiveClick: () => void doFastDelete(e, '')
  })
}

async function doFastDelete(e: FileEntry, confirm: string) {
  try {
    await SftpDeleteFast(connId.value, e.path, confirm)
    message.success(`已删除 ${e.name}`)
    await refresh()
  } catch (err) {
    if (isSessionClosedError(err)) {
      message.warning('SSH 连接已断开, 正在尝试自动重连(快速删除)…')
      requestSshReconnect({sessionId: props.sessionId, connId: connId.value, action: '快速删除'})
    } else {
      showOpError('快速删除失败', err, {target: e.path})
    }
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
  parentSelected.value = false
  const items: MenuItem[] = []
  if (entry.isSymlink) {
    if (entry.linkIsDir && !entry.linkBroken) {
      items.push({label: '打开链接目标', icon: Link2, onClick: () => openLinkTarget(entry)})
    }
    items.push({label: '复制链接目标', icon: Link2, onClick: () => copyLinkTarget(entry)})
    items.push({divider: true})
  }
  if (!entryIsDir(entry)) {
    const dead = entry.isSymlink && entry.linkBroken
    items.push({
      label: dead ? '下载(链接已失效)' : '下载',
      icon: Download,
      disabled: dead,
      onClick: () => downloadEntry(entry)
    })
  } else {
    items.push({label: '下载整个文件夹', icon: FolderDown, onClick: () => downloadFolder(entry)})
    items.push({label: '压缩下载 (tar.gz)', icon: FileArchive, onClick: () => downloadFolderTar(entry)})
  }
  if (entryEditable(entry)) {
    items.push({label: '编辑', icon: Code, onClick: () => void openEditorWindow(entry)})
    items.push({label: '用本机编辑器编辑', icon: ExternalLink, onClick: () => void openExternalEditor(entry)})
  }
  items.push({
    label: isBookmarked(entry.path) ? '取消收藏' : '收藏',
    icon: Star,
    onClick: () => toggleBookmark(entry)
  })
  items.push({divider: true})
  items.push({label: '重命名', icon: Pencil, onClick: () => renameEntry(entry)})
  items.push({
    label: '修改权限',
    icon: Shield,
    disabled: entry.isSymlink,
    onClick: () => openAttr(entry, 'perm')
  })
  items.push({
    label: '设置特殊位',
    icon: ShieldCheck,
    disabled: entry.isSymlink,
    onClick: () => openAttr(entry, 'special')
  })
  items.push({
    label: '修改归属',
    icon: UserCog,
    disabled: entry.isSymlink,
    onClick: () => openAttr(entry, 'owner')
  })
  items.push({divider: true})
  items.push({label: '删除', icon: Trash2, danger: true, onClick: () => removeEntry(entry)})
  items.push({label: '快速删除 (rm -rf)', icon: Zap, danger: true, onClick: () => fastDeleteEntry(entry)})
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

/** 整目录/压缩任务都会带条目进度或阶段提示。 */
function isDirTask(kind?: string): boolean {
  return kind === 'dirDownload' || kind === 'dirUpload' || kind === 'tarDownload' || kind === 'tarUpload'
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

/** 重新查看已失败传输任务的原因。 */
function showTaskError(t: {kind?: string; direction: string; name: string; error?: string}) {
  showOperationError({
    title: transferFailTitle(t.kind, t.direction),
    reason: t.error || '传输失败(未返回具体原因)',
    target: t.name
  })
}

/** 继续已暂停的传输任务(会话内断点续传), 失败时弹窗提示原因。 */
async function resumeTask(id: string) {
  const task = transfer.tasks.find((t) => t.id === id)
  try {
    await transfer.resume(id)
  } catch (e) {
    showOpError('继续传输失败', e, task ? {target: task.name} : undefined)
  }
}

/** 下载完成后在资源管理器中定位本地文件。 */
async function revealDownload(t: {localPath?: string}) {
  if (!t.localPath) return message.info('暂无本地路径(可能为远端下载)')
  try {
    await RevealInFolder(t.localPath)
  } catch (e) {
    showOpError('打开文件位置失败', e, {target: t.localPath})
  }
}

// 连接 id 变为可用(或重连为新的 id)时装载根目录; 折叠/隐藏期间同 id 不重载
let lastConn = ''
/** 首次加载是否失败: 失败后等待 ssh-status connected 事件补载(避免过早请求后端无此连接)。 */
let loadFailed = false
/** 首次加载时家目录未知(连接未就绪), 待 connected 后需要按默认目录重新定位。 */
let initialPending = false

/** 本标签是否仍处于连接中(用于首次加载静默, 避免闪“已断开/重连”提示)。 */
function paneIsConnecting(): boolean {
  if (!props.connId) return false
  const pane = useTabStore().tabs.flatMap((t) => t.panes).find((p) => p.id === props.connId)
  return pane?.status === 'connecting'
}

/** 切换连接时的首次加载: 连接未就绪时静默, 成功后读取提权回退信息。 */
async function loadInitial(cid: string) {
  const silent = paneIsConnecting()
  const wanted = (useSessionStore().sessionById(props.sessionId)?.sftpInitialDir || '').trim()
  // 连接未就绪时取不到远端家目录(返回空串): 先静默列根目录, 待 connected 事件再按默认目录重载
  const home = await SftpHomeDir(cid).catch(() => '')
  initialPending = !home
  let ok = false
  if (!home) {
    await load('/', silent)
  } else {
    const target = wanted ? joinRemotePath(home, wanted) : home
    ok = await load(target, silent)
    // 会话配置的目录不可用(不存在/无权限): 回退家目录, 并提示一次
    if (!ok && wanted && target !== home) {
      ok = await load(home, silent)
      if (ok && !silent) message.warning(`SFTP 默认路径「${wanted}」不可用, 已回退到家目录`)
    }
  }
  if (connId.value !== cid) return
  loadFailed = !ok
  if (ok) void loadElevationInfo(cid)
}

watch(
  () => connId.value,
  (cid) => {
    if (!cid) {
      lastConn = ''
      loadFailed = false
      return
    }
    if (cid !== lastConn) {
      lastConn = cid
      loadFailed = false
      void loadInitial(cid)
    }
  },
  {immediate: true}
)

/** 连接状态变化: connected 时补载(首次过早或断线重连), 断开/失败时标记待重载。 */
async function onConnStatus(p: SshStatusPayload) {
  if (!connId.value || p.connectionId !== connId.value) return
  if (p.status === 'connected') {
    if (initialPending) {
      // 首次加载家目录未知: 连接就绪后按会话默认目录重新定位
      await loadInitial(p.connectionId)
      return
    }
    if (loadFailed || !entries.value.length) {
      const ok = await load(path.value)
      loadFailed = !ok
      if (ok) void loadElevationInfo(p.connectionId)
    }
    return
  }
  if (p.status === 'disconnected' || p.status === 'error') loadFailed = true
}

let offSshStatus: (() => void) | null = null

onMounted(() => {
  bookmarks.value = loadBookmarks(props.sessionId)
  offSshStatus = onSshStatus((p) => {
    void onConnStatus(p)
  })
  window.addEventListener(FILES_DROPPED_EVENT, onFilesDropped)
})

onBeforeUnmount(() => {
  cancelRowDrag()
  offSshStatus?.()
  offSshStatus = null
  window.removeEventListener(FILES_DROPPED_EVENT, onFilesDropped)
})
watch(bookmarks, (v) => saveBookmarks(props.sessionId, v))
</script>

<template>
  <div ref="rootEl" class="sftp-root flex h-full w-full flex-col bg-panel text-text-main" data-drop-zone data-file-drop-target>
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
      <button class="icon-btn" title="上传文件" :disabled="!connId" @click="upload"><Upload :size="12"/></button>
      <button class="icon-btn" title="上传文件夹(普通/压缩)" :disabled="!connId" @click="openUploadMenu"><FolderUp :size="12"/></button>
      <button
        class="icon-btn"
        title="下载选中"
        :disabled="!selectedDownloadable"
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

    <!-- 提权回退提示: sudo 启动 sftp-server 失败时后端已自动回退普通权限 -->
    <div
      v-if="elevErr && !elevErrClosed"
      class="flex shrink-0 items-start gap-1 border-b border-warn/40 bg-warn/10 px-2 py-1 text-[10px] text-warn"
    >
      <ShieldAlert :size="11" class="mt-0.5 shrink-0"/>
      <span class="min-w-0 flex-1">SFTP 提权失败, 当前使用登录账号权限: {{ elevErr }}</span>
      <button class="shrink-0 hover:text-text-main" title="关闭提示" @click="elevErrClosed = true"><X :size="10"/></button>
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

        <!-- 上级目录: 固定首行, 根目录不显示; 独立于 sortedEntries, 不参与排序/拖拽/右键 -->
        <div
          v-if="connId && path !== '/'"
          class="sftp-drop-row flex cursor-pointer items-center border-b border-line/40 py-[3px] text-[11px] hover:bg-white/5"
          :class="parentSelected ? 'bg-primary/10' : ''"
          title="双击返回上一级(可拖入此移动到此目录)"
          :data-sftp-drop="parentOf(path) || '/'"
          @click="selected = null; parentSelected = true"
          @dblclick.stop="goUp"
          @contextmenu.stop.prevent
        >
          <div class="flex shrink-0 items-center gap-1 px-2" :style="{width: colWidth.name + 'px'}">
            <Folder :size="13" class="text-warn"/>
            <span class="min-w-0 flex-1 truncate text-text-sub">..</span>
          </div>
          <div class="shrink-0 px-2 text-right text-text-dim" :style="{width: colWidth.size + 'px'}">-</div>
          <div class="shrink-0 px-2 text-right text-text-dim" :style="{width: colWidth.modified + 'px'}">-</div>
          <div class="shrink-0 px-2 text-right text-text-dim" :style="{width: colWidth.permissions + 'px'}">-</div>
          <div class="shrink-0 px-2 text-right text-text-dim" :style="{width: colWidth.owner + 'px'}">-</div>
        </div>

        <template v-if="sortedEntries.length">
          <div
            v-for="e in sortedEntries"
            :key="e.path"
            class="group flex select-none items-center border-b border-line/40 py-[3px] text-[11px] hover:bg-white/5"
            :class="[selected === e.path ? 'bg-primary/10' : '', canDropInto(e) ? 'sftp-drop-row' : '']"
            :data-sftp-drop="canDropInto(e) ? e.path : null"
            :title="canDropInto(e) ? '可拖入此文件夹移动' : undefined"
            @click="parentSelected = false; selected = e.path"
            @dblclick="openEntry(e)"
            @contextmenu.stop.prevent="ctxMenu($event, e)"
            @pointerdown="onRowPointerDown($event, e)"
            @mouseenter="onRowHover($event, e)"
            @mouseleave="hoverRef?.close()"
          >
            <div
              class="flex shrink-0 items-center gap-1 px-2"
              :style="{width: colWidth.name + 'px'}"
            >
              <component
                :is="e.isSymlink ? Link2 : (e.isDir ? Folder : File)"
                :size="13"
                :class="e.isSymlink
                  ? (e.linkBroken ? 'text-danger' : 'text-accent')
                  : (e.isDir ? 'text-warn' : 'text-text-sub')"
              />
              <span class="min-w-0 flex-1 truncate" :title="e.isSymlink ? `${e.name} → ${e.linkTarget || '?'}` : e.name">{{ e.name }}</span>
              <span
                v-if="e.isSymlink"
                class="max-w-[46%] shrink-0 truncate text-[10px] text-text-dim"
                :title="e.linkTarget"
              >→ {{ linkShort(e) }}</span>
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
              class="shrink-0 truncate px-2 text-right text-text-dim"
              :style="{width: colWidth.owner + 'px'}"
              :title="ownerGroupTitle(e)"
            >{{ formatOwnerGroup(e) }}</div>
          </div>
        </template>
        <div v-else-if="!connId" class="py-10 text-center text-xs text-text-dim">连接建立后可用</div>
        <div v-else class="py-10 text-center text-xs text-text-dim">空目录</div>
      </div>
    </div>

    <!-- 拖拽下载提示: 直接拖动上方文件/文件夹到桌面或资源管理器, 松手即按需流式下载 -->
    <div
      class="download-zone flex h-[19px] shrink-0 items-center justify-center gap-1 border-t border-line/60 text-[10px] text-text-dim"
      title="拖动文件/文件夹到桌面或资源管理器即可下载(文件夹支持空目录)"
    >
      <Download :size="10"/>
      <span>拖到文件夹或 .. 移动；拖出面板到桌面/资源管理器下载</span>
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
              v-if="t.status === 'completed' && t.direction === 'download' && t.kind !== 'dragDownload' && t.localPath"
              class="shrink-0 rounded px-0.5 text-[10px] text-primary hover:bg-primary/10"
              title="在资源管理器中定位文件"
              @click="revealDownload(t)"
            >定位</button>
            <button
              v-if="(t.status === 'transferring' || t.status === 'queued') && t.kind !== 'dragDownload'"
              class="icon-btn shrink-0"
              style="width: 14px; height: 14px"
              title="暂停(稍后可继续)"
              @click="transfer.pause(t.id)"
            ><Pause :size="9"/></button>
            <button
              v-if="t.status === 'paused'"
              class="icon-btn shrink-0"
              style="width: 14px; height: 14px"
              title="继续传输(从已传位置续传)"
              @click="resumeTask(t.id)"
            ><Play :size="9"/></button>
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
                :style="{width: t.totalBytes ? Math.min(100, (t.transferredBytes / t.totalBytes) * 100) + '%' : (t.status === 'completed' ? '100%' : '0%')}"
              />
            </div>
            <span
              v-if="isDirTask(t.kind) && t.itemsTotal"
              class="shrink-0 text-[10px] text-text-dim"
            >{{ t.itemsDone ?? 0 }}/{{ t.itemsTotal }}</span>
            <span class="shrink-0 text-[10px] text-text-dim">{{ fmtSize(t.transferredBytes) }} / {{ fmtSize(t.totalBytes) }}</span>
          </div>
          <div
            v-if="isDirTask(t.kind) && t.currentFile"
            class="mt-0.5 truncate text-[10px] text-text-dim"
            :title="t.currentFile"
          >{{ t.currentFile }}</div>
          <button
            v-if="t.status === 'failed'"
            type="button"
            class="mt-0.5 block w-full truncate text-left text-[10px] text-danger hover:underline"
            :title="t.error || '查看失败原因'"
            @click="showTaskError(t)"
          >失败原因: {{ t.error || '未知错误' }}</button>
        </div>
      </div>
    </div>

    <ContextMenu ref="menuRef"/>
    <HoverInfoCard ref="hoverRef"/>
    <SftpAttrDialog
      v-model:show="attrShow"
      :conn-id="connId"
      :session-id="props.sessionId"
      :entry="attrEntry"
      :initial-tab="attrTab"
      @applied="refresh"
    />
  </div>
</template>

<style scoped>
/* 系统文件拖入落区: Wails v3 依据 data-file-drop-target 判定可放置, 悬停时自动加 file-drop-target-active 类 */
.sftp-root {
  position: relative;
}
/* 应用内拖出下载期间不显示上传遮罩(拖出不是上传) */
:global(body.tl-native-drag-out) .sftp-root.file-drop-target-active::after {
  display: none;
}
/* 列表内拖拽移动: 可落点文件夹/.. 高亮 */
.sftp-drop-row.tl-drop-hover {
  outline: 1px dashed var(--tl-primary);
  outline-offset: -1px;
  background-color: rgb(var(--tl-primary-rgb) / 0.16);
}
.sftp-root.file-drop-target-active::after {
  content: '松开鼠标上传到当前目录';
  position: absolute;
  inset: 0;
  z-index: 20;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 12px;
  color: var(--tl-primary);
  background: rgb(var(--tl-primary-rgb) / 0.12);
  border: 1px dashed rgb(var(--tl-primary-rgb) / 0.7);
  pointer-events: none;
}
.download-zone {
  user-select: none;
}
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