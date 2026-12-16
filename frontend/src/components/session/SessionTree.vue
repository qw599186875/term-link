<script lang="ts" setup>
import {computed, onMounted, reactive, ref} from 'vue'
import type {Component} from 'vue'
import {ClipboardPaste, Copy, Plus} from 'lucide-vue-next'
import {useMessage} from 'naive-ui'
import ContentTree, {type FolderApi, type LeafLike} from '@/components/content/ContentTree.vue'
import type {MenuItem} from '@/components/common/ContextMenu.vue'
import SessionEditDialog from './SessionEditDialog.vue'
import HostKeyTrustDialog from '@/components/common/HostKeyTrustDialog.vue'
import {useHostKeyTrust} from '@/composables/useHostKeyTrust'
import {useSessionStore} from '@/stores/session'
import {useTabStore} from '@/stores/tab'
import {
  AddSession, DeleteFolder, DeleteSession,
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
import {dataFamilyOf} from '@/utils/dataProtocols'

type Session = model.SessionConfig
type Folder = model.SessionFolder

const sessionStore = useSessionStore()
const tabStore = useTabStore()
const message = useMessage()

/* 独立 SFTP 建连时的主机密钥指纹确认(首次连接 TOFU)。 */
const {
  visible: hostKeyOpen,
  busy: hostKeyBusy,
  state: hostKeyState,
  openPending: promptPendingHostKey,
  trust: trustHostKey
} = useHostKeyTrust()

const dialog = reactive({show: false, session: null as Session | null, parentFolderId: ''})
const clipboard = ref<{kind: 'session' | 'folder'; id: string} | null>(null)

/** 统一错误文案(用于给 ContentTree 抛错展示)。 */
function errText(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
}
function wrapErr(prefix: string, e: unknown): Error {
  return new Error(`${prefix}: ${errText(e)}`)
}

const folders = computed(() => sessionStore.folders as Folder[])

/** 文件夹 id → 后端存储的相对路径(如 'a/b', 根为 '')。 */
const derivedFolderPaths = computed(() => deriveFolderPaths(folders.value))

/** 把后端相对路径转成 ContentTree 使用的完整路径('' 根, 否则 '/a/b')。 */
function toTreePath(raw?: string): string {
  const s = (raw || '').trim().replace(/\/+/g, '/').replace(/^\/+|\/+$/g, '')
  return s ? '/' + s : ''
}
function normTreePath(p: string): string {
  const s = (p || '').trim().replace(/\/+/g, '/').replace(/^\/+|\/+$/g, '')
  return s ? '/' + s : ''
}
function parentTreePath(p: string): string {
  if (!p) return ''
  const i = p.lastIndexOf('/')
  return i <= 0 ? '' : p.slice(0, i)
}
function baseTreePath(p: string): string {
  return p.slice(p.lastIndexOf('/') + 1)
}

/** 路径 → 文件夹(同父级同名文件夹会冲突, 挂载时提示用户重命名)。 */
const folderByPath = computed(() => {
  const m = new Map<string, Folder>()
  for (const f of folders.value) {
    const tp = toTreePath(derivedFolderPaths.value[f.id] || '')
    if (tp && !m.has(tp)) m.set(tp, f)
  }
  return m
})

/** ContentTree 文件夹路径列表(去重)。 */
const folderPaths = computed(() => {
  const seen = new Set<string>()
  for (const f of folders.value) {
    const tp = toTreePath(derivedFolderPaths.value[f.id] || '')
    if (tp) seen.add(tp)
  }
  return [...seen]
})

/** 会话映射为 ContentTree 叶子(路径取父文件夹完整路径, 排序保留 sortOrder)。 */
const leafItems = computed<LeafLike[]>(() =>
  (sessionStore.sessions as Session[]).map((s) => ({
    id: s.id,
    name: s.name,
    folderPath: toTreePath(derivedFolderPaths.value[s.parentFolderId || ''] || ''),
    sortOrder: s.sortOrder ?? 0
  }))
)

const folderOrder = computed(() => {
  const m = new Map<string, number>()
  for (const f of folders.value) {
    const tp = toTreePath(derivedFolderPaths.value[f.id] || '')
    if (tp) m.set(tp, f.sortOrder ?? 0)
  }
  return m
})
function folderCompare(a: string, b: string): number {
  return (folderOrder.value.get(a) ?? 0) - (folderOrder.value.get(b) ?? 0) || a.localeCompare(b)
}

// ---- 会话/协议图标与颜色(复用协议元数据) ----
function sessionOf(leaf: LeafLike): Session | undefined {
  return sessionStore.sessionById(leaf.id) as Session | undefined
}
function protocolOf(leaf: LeafLike): string {
  return sessionOf(leaf)?.protocol || 'ssh'
}
function leafIconOf(leaf: LeafLike): Component {
  return protocolMeta(protocolOf(leaf)).icon as Component
}
function leafIconColorOf(leaf: LeafLike): string {
  return protocolMeta(protocolOf(leaf)).color
}
function leafIconTitleOf(leaf: LeafLike): string {
  return protocolMeta(protocolOf(leaf)).label
}
function leafHoverInfoOf(leaf: LeafLike) {
  const s = sessionOf(leaf)
  if (!s) return null
  const meta = protocolMeta(s.protocol)
  const rows: {label: string; value: string}[] = [
    {label: '类型', value: meta.label},
    {label: '地址', value: s.protocol === 'serial' ? (s.extra?.['portName'] || '串口') : (s.host || '-')},
    {label: '端口', value: s.protocol === 'serial' ? `${s.extra?.['baudRate'] || '115200'} bps` : String(s.port || '-')},
    {label: '用户名', value: s.username || '-'}
  ]
  if (s.protocol === 'ssh') {
    rows.push({label: '认证', value: s.authMethod === 'publickey' ? '公钥' : s.authMethod === 'keyboard-interactive' ? '键盘交互' : '密码'})
    if (s.proxySessionId) {
      const p = sessionStore.sessionById(s.proxySessionId)
      rows.push({label: '代理', value: p ? `经 ${p.name}` : '已配置'})
    }
  }
  if (dataFamilyOf(s.protocol) === 'sql') {
    const db = s.extra?.['database']
    const schema = s.extra?.['schema']
    if (db) rows.push({label: '数据库', value: db})
    if (schema && schema !== db) rows.push({label: '模式', value: schema})
  }
  if (dataFamilyOf(s.protocol) === 'nosql') {
    const e = s.extra || {}
    if (s.protocol === 'redis' && e['db'] !== undefined) rows.push({label: '逻辑库', value: `DB ${e['db']}`})
    if (s.protocol === 'mongodb') {
      if (e['authSource']) rows.push({label: '认证库', value: e['authSource']})
      if (e['replicaSet']) rows.push({label: '副本集', value: e['replicaSet']})
    }
    if (s.protocol === 'elasticsearch') {
      rows.push({label: '协议', value: e['scheme'] || 'http'})
      if (e['pathPrefix']) rows.push({label: '路径前缀', value: e['pathPrefix']})
    }
  }
  if (dataFamilyOf(s.protocol) === 'mq') {
    const e = s.extra || {}
    if (s.protocol === 'rabbitmq' && e['vhost']) rows.push({label: 'VHost', value: e['vhost']})
    if (s.protocol === 'emqx' && e['mqttVersion']) rows.push({label: 'MQTT', value: e['mqttVersion']})
    if (s.protocol === 'kafka' && e['saslMechanism'] && e['saslMechanism'] !== 'none') rows.push({label: 'SASL', value: e['saslMechanism']})
    if (s.protocol === 'zeromq') rows.push({label: '模式', value: `${(e['zmqMode'] || 'pub').toUpperCase()}${e['zmqBind'] === 'true' ? ' / Bind' : ''}`})
  }
  if (s.tagColor) rows.push({label: '标签色', value: s.tagColor})
  const folder = folders.value.find((f) => f.id === (s.parentFolderId || ''))
  if (folder) rows.push({label: '分组', value: folder.name})
  return {title: s.name || '(未命名会话)', subtitle: s.protocol.toUpperCase(), rows}
}

onMounted(() => {
  const seen = new Map<string, string>()
  let dup = false
  for (const f of folders.value) {
    const tp = toTreePath(derivedFolderPaths.value[f.id] || '')
    if (!tp) continue
    const first = seen.get(tp)
    if (first && first !== f.id) dup = true
    else seen.set(tp, f.id)
  }
  if (dup) message.warning('存在同父级同名文件夹, 路径无法区分, 建议重命名后再拖拽移动')
})

// ---- 文件夹操作(适配文件夹 id 模型 ↔ ContentTree 路径模型) ----
const folderApi: FolderApi = {
  async create(parentPath, name) {
    const nm = name.trim()
    if (!nm) throw new Error('文件夹名称不能为空')
    if (nm.includes('/')) throw new Error('文件夹名称不能包含 /')
    const tp = normTreePath(parentPath)
    const parent = tp ? folderByPath.value.get(tp) : undefined
    if (tp && !parent) throw new Error('目标父文件夹不存在')
    const parentId = parent?.id || ''
    if (folders.value.some((f) => (f.parentFolderId || '') === parentId && f.name === nm)) {
      throw new Error(`同目录下已存在文件夹「${nm}」`)
    }
    const maxOrder = folders.value
      .filter((f) => (f.parentFolderId || '') === parentId)
      .reduce((m, f) => Math.max(m, f.sortOrder || 0), -1)
    const f = {
      id: uid(), name: nm, parentFolderId: parentId || undefined,
      folderPath: '', sortOrder: maxOrder + 1
    } as Folder
    const reconciled = reconcileFolderPaths([...folders.value, f])
    try {
      await SaveFolders(reconciled)
    } catch (e) {
      throw wrapErr('保存文件夹失败', e)
    }
    await sessionStore.refreshFolders()
  },
  async move(path, toPath) {
    const src = folderByPath.value.get(normTreePath(path))
    if (!src) throw new Error('源文件夹不存在, 请刷新后重试')
    const targetPath = normTreePath(toPath)
    const targetParentPath = parentTreePath(targetPath)
    const targetParent = targetParentPath ? folderByPath.value.get(targetParentPath) : undefined
    if (targetParentPath && !targetParent) throw new Error('目标父文件夹不存在')
    const newName = baseTreePath(targetPath)
    if (!newName || newName.includes('/')) throw new Error('文件夹名称无效')
    const parentId = targetParent?.id || ''
    if (parentId === src.id) throw new Error('不能移动到自身或子文件夹下')
    if (folders.value.some((f) => f.id !== src.id && (f.parentFolderId || '') === parentId && f.name === newName)) {
      throw new Error(`同目录下已存在文件夹「${newName}」`)
    }
    const list = folders.value.map((f) =>
      f.id === src.id ? ({...f, name: newName, parentFolderId: parentId || undefined} as Folder) : f
    )
    const reconciled = reconcileFolderPaths(list)
    try {
      await SaveFolders(reconciled)
    } catch (e) {
      throw wrapErr('保存文件夹失败', e)
    }
    await sessionStore.refreshFolders()
  },
  async remove(path) {
    const src = folderByPath.value.get(normTreePath(path))
    if (!src) throw new Error('文件夹不存在, 请刷新后重试')
    try {
      await DeleteFolder(src.id)
    } catch (e) {
      throw wrapErr('删除文件夹失败', e)
    }
    await Promise.all([sessionStore.refreshFolders(), sessionStore.refreshSessions()])
  }
}

function folderDeleteText(path: string) {
  const f = folderByPath.value.get(normTreePath(path))
  const n = f ? collectSubtreeIds(folders.value, f.id).size : 1
  return {
    content: `将把文件夹「${f?.name || baseTreePath(path)}」及其下 ${n} 个文件夹与关联会话移入回收站, 可随时整棵还原或彻底删除。`,
    positiveText: '移入回收站'
  }
}

// ---- 打开/编辑/连接 ----
function openNew(folderPath: string) {
  const tp = normTreePath(folderPath)
  const folder = tp ? folderByPath.value.get(tp) : undefined
  if (tp && !folder) {
    message.error('目标文件夹不存在')
    return
  }
  dialog.session = null
  dialog.parentFolderId = folder?.id || ''
  dialog.show = true
}
function openEditLeaf(leaf: LeafLike) {
  const s = sessionOf(leaf)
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
  try {
    const path = await ExportAllDataToFile()
    if (path) message.success(`已导出到 ${path}`)
    else message.info('已取消导出')
  } catch (e) {
    throw wrapErr('导出失败', e)
  }
}

async function importAll() {
  try {
    const path = await ImportAllDataFromFile()
    if (path) {
      await sessionStore.loadAll()
      message.success(`已导入 ${path}`)
    } else message.info('已取消导入')
  } catch (e) {
    throw wrapErr('导入失败', e)
  }
}

/** 手动刷新会话与文件夹(重新读盘)。 */
async function refreshAll() {
  await Promise.all([sessionStore.refreshSessions(), sessionStore.refreshFolders()])
}

// ---- 叶子(会话)操作 ----
function onRunLeaf(leaf: LeafLike) {
  void connect(leaf.id)
}

async function onMoveLeaf(leafId: string, targetFolderPath: string): Promise<boolean> {
  const moved = sessionStore.sessionById(leafId)
  if (!moved) throw new Error('会话不存在, 请刷新后重试')
  const tp = normTreePath(targetFolderPath)
  let targetId = ''
  if (tp) {
    const target = folderByPath.value.get(tp)
    if (!target) throw new Error('目标文件夹不存在')
    targetId = target.id
  }
  if ((moved.parentFolderId || '') === targetId) return false
  const paths = deriveFolderPaths(folders.value)
  const list = (sessionStore.sessions as Session[]).map((s) =>
    s.id === leafId ? ({...s, parentFolderId: targetId || undefined} as Session) : s
  )
  try {
    await SaveSessions(reconcileLeafPaths(list, paths))
  } catch (e) {
    console.error('[SessionTree] 移动会话保存失败', {sessionId: leafId, targetFolderId: targetId, err: e})
    throw wrapErr('移动会话失败', e)
  }
  await sessionStore.refreshSessions()
  return true
}

async function onRemoveLeaf(leaf: LeafLike) {
  try {
    await DeleteSession(leaf.id)
    await sessionStore.refreshSessions()
  } catch (e) {
    throw wrapErr('删除会话失败', e)
  }
}

// ---- 复制/粘贴 ----
function copyItem(kind: 'session' | 'folder', id: string) {
  clipboard.value = {kind, id}
  message.success('已复制, 可在目标文件夹或根目录右键粘贴')
}

async function pasteInto(folderId: string) {
  const c = clipboard.value
  if (!c) return
  clipboard.value = null
  try {
    if (c.kind === 'session') {
      const src = sessionStore.sessionById(c.id)
      if (!src) throw new Error('源会话不存在, 请重新复制')
      const copy = {
        ...src,
        id: uid(),
        name: src.name + ' 副本',
        parentFolderId: folderId || undefined,
        createdAt: nowISO(),
        updatedAt: nowISO()
      } as Session
      await AddSession(copy)
      await sessionStore.refreshSessions()
      message.success(`已粘贴会话「${copy.name}」`)
    } else {
      const source = folders.value.find((f) => f.id === c.id)
      if (!source) throw new Error('源文件夹不存在, 请重新复制')
      if (folderId === source.id) throw new Error('不能粘贴到自身')
      if (collectSubtreeIds(folders.value, source.id).has(folderId)) {
        throw new Error('不能粘贴到自身或子文件夹下')
      }
      const clone = (f: Folder, parentId: string | undefined): Folder[] => {
        const nid = uid()
        const node = {...f, id: nid, parentFolderId: parentId, folderPath: ''} as Folder
        const kids = folders.value.filter((x) => (x.parentFolderId || '') === f.id)
        const children: Folder[] = []
        for (const k of kids) children.push(...clone(k, nid))
        return [node, ...children]
      }
      const cloned = clone(source, folderId || undefined)
      const reconciled = reconcileFolderPaths([...folders.value, ...cloned])
      await SaveFolders(reconciled)
      await sessionStore.refreshFolders()
      message.success(`已粘贴文件夹「${source.name}」`)
    }
  } catch (e) {
    message.error(errText(e))
  }
}

// ---- 右键菜单扩展 ----
function extraLeafMenu(leaf: LeafLike): MenuItem[] {
  const items: MenuItem[] = [
    {label: '在新标签中打开', icon: Plus, onClick: () => void connect(leaf.id, true)},
    {label: '复制', icon: Copy, onClick: () => copyItem('session', leaf.id)}
  ]
  if (clipboard.value) {
    items.push({divider: true})
    items.push({label: '粘贴到此处', icon: ClipboardPaste, onClick: () => void pasteInto('')})
  }
  return items
}

function extraFolderMenu(path: string): MenuItem[] {
  const f = folderByPath.value.get(normTreePath(path))
  if (!f) return []
  const items: MenuItem[] = [{label: '复制', icon: Copy, onClick: () => copyItem('folder', f.id)}]
  if (clipboard.value) {
    items.push({divider: true})
    items.push({label: '粘贴到此处', icon: ClipboardPaste, onClick: () => void pasteInto(f.id)})
  }
  return items
}

function extraRootMenu(): MenuItem[] {
  if (!clipboard.value) return []
  return [
    {divider: true},
    {label: '粘贴到此处', icon: ClipboardPaste, onClick: () => void pasteInto('')}
  ]
}

function onSaved() {
  const id = dialog.session?.id
  if (id) connect(id)
}
</script>

<template>
  <div class="flex h-full flex-col">
    <ContentTree
      :leaves="leafItems"
      :folders="folderPaths"
      star-kind="session"
      :leaf-icon-of="leafIconOf"
      :leaf-icon-color="leafIconColorOf"
      :leaf-icon-title="leafIconTitleOf"
      :leaf-icon-size="14"
      :leaf-hover-info="leafHoverInfoOf"
      :folder-compare="folderCompare"
      :folder-api="folderApi"
      :folder-delete-text="folderDeleteText"
      :extra-leaf-menu="extraLeafMenu"
      :extra-folder-menu="extraFolderMenu"
      :extra-root-menu="extraRootMenu"
      new-leaf-label="新建会话…"
      new-leaf-here-label="在此新建会话"
      run-label="连接"
      :on-create="openNew"
      :on-edit="openEditLeaf"
      :on-remove="onRemoveLeaf"
      :on-run="onRunLeaf"
      :on-move-leaf="onMoveLeaf"
      :on-import="importAll"
      :on-export="exportAll"
      :on-refresh="refreshAll"
      empty-text="暂无会话 — 新建或导入会话开始使用"
    />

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
  </div>
</template>
