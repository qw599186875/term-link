<script lang="ts" setup>
/**
 * 快速处理面板(每会话独立, 数据存于 SessionConfig.quickItems/quickFolders)。
 * 树结构与左侧命令库一致: 支持搜索、文件夹、右键菜单、拖拽整理。
 * 条目来源四类: 自定义命令(inline) / 命令库引用(command) / 宏引用(macro) / 笔记引用(note)。
 * 支持从左侧命令/宏/笔记树直接拖入, 双击或右键「执行」发送到本会话终端。
 */
import {computed, reactive} from 'vue'
import {ExternalLink, FileText, ListPlus, Play, Terminal, TerminalSquare} from 'lucide-vue-next'
import {NButton, NInput, useMessage} from 'naive-ui'
import ContentTree, {type FolderApi, type LeafLike} from '@/components/content/ContentTree.vue'
import ModalFrame from '@/components/common/ModalFrame.vue'
import TreePicker from '@/components/common/TreePicker.vue'
import type {PickerItem} from '@/components/common/picker'
import NoteEditDialog from '@/components/note/NoteEditDialog.vue'
import {useSessionStore} from '@/stores/session'
import {useTabStore} from '@/stores/tab'
import {execOnPane, paneEngine, paneLive} from '@/utils/exec'
import {replayMacroOnPane, useMacroReplay, type ReplayDelayMode} from '@/composables/useMacroReplay'
import {NoteAdd, NoteUpdate, UpdateSessionQuick} from '@/bridge'
import {model} from '@/bridge/models'
import {nowISO, uid} from '@/utils/uid'
import type {TabPane} from '@/stores/tab'

type QuickType = 'inline' | 'command' | 'macro' | 'note'
type Domain = 'command' | 'macro' | 'note'

/** 快速条目(与后端 model.QuickItem 字段一致, 本地用普通对象便于增删改)。 */
interface QItem {
  id: string
  type: QuickType
  refId?: string
  name: string
  content?: string
  note?: string
  folderPath: string
  sortOrder: number
  createdAt: string
}

const props = defineProps<{sessionId: string; connId?: string}>()

const sessionStore = useSessionStore()
const tabStore = useTabStore()
const message = useMessage()
const {askDelayMode} = useMacroReplay()

const sessionRef = computed(() => sessionStore.sessionById(props.sessionId))
const items = computed<QItem[]>(() => (sessionRef.value?.quickItems || []) as unknown as QItem[])
const folders = computed<string[]>(() => sessionRef.value?.quickFolders || [])

const leaves = computed<LeafLike[]>(() =>
  items.value.map((x) => ({
    id: x.id,
    name: x.name || '(未命名)',
    folderPath: x.folderPath || '',
    sortOrder: x.sortOrder ?? 0
  }))
)

/* ---- 持久化: 串行写入会话, 避免并发覆盖 ---- */
let saving: Promise<void> = Promise.resolve()
function setItems(next: QItem[]) {
  const s = sessionStore.sessionById(props.sessionId)
  if (!s) return
  s.quickItems = next as unknown as model.QuickItem[]
  schedulePersist()
}
function setFolders(next: string[]) {
  const s = sessionStore.sessionById(props.sessionId)
  if (!s) return
  s.quickFolders = next
  schedulePersist()
}
function schedulePersist() {
  saving = saving.then(persistNow).catch(() => undefined)
}
async function persistNow() {
  const s = sessionStore.sessionById(props.sessionId)
  if (!s) return
  const items = (s.quickItems || []).map((x) => new model.QuickItem({...x}))
  const folders = [...(s.quickFolders || [])]
  try {
    // 专用接口只写快速面板字段, 不整体回写会话(避免凭据被重复加密)
    await UpdateSessionQuick(props.sessionId, folders, items)
  } catch (e) {
    message.error('快速面板保存失败: ' + String(e))
  }
}

/* ---- 会话终端定位: 优先本标签的窗格(同会话多开时避免发到别的标签) ---- */
function targetPane(): TabPane | null {
  const panes = tabStore.tabs.flatMap((t) => t.panes)
  if (props.connId) {
    const own = panes.find((p) => p.id === props.connId)
    if (own) return own
  }
  return panes.find(
    (p) => p.sessionId === props.sessionId && p.kind === 'session' && (p.protocol === 'ssh' || !p.protocol)
  ) || null
}

/* ---- 引用解析 ---- */
function commandContent(it: QItem): string | null {
  if (it.type === 'inline') return it.content || ''
  if (it.type !== 'command') return null
  const c = sessionStore.commands.find((x) => x.id === it.refId)
  return c ? c.command || '' : null
}
function macroOf(it: QItem) {
  if (it.type !== 'macro') return null
  return sessionStore.macros.find((x) => x.id === it.refId) || null
}
function noteOf(it: QItem) {
  if (it.type !== 'note') return null
  return sessionStore.notes.find((x) => x.id === it.refId) || null
}

/* ---- 执行 ---- */
async function runItem(l: LeafLike): Promise<void> {
  const it = items.value.find((x) => x.id === l.id)
  if (!it) return
  if (it.type === 'note') {
    const n = noteOf(it)
    if (!n) {
      message.warning('引用的笔记已删除')
      return
    }
    noteDialog.item = n
    noteDialog.show = true
    return
  }
  const pane = targetPane()
  if (!pane || !paneEngine(pane)) {
    message.warning('当前会话没有可用的终端')
    return
  }
  if (!paneLive(pane)) {
    message.warning('会话尚未连接, 无法执行')
    return
  }

  if (it.type === 'macro') {
    const m = macroOf(it)
    if (!m) {
      message.warning('引用的宏已删除')
      return
    }
    if (!m.events?.length) {
      message.warning('该宏没有按键事件')
      return
    }
    let mode = (m.replayDelayMode || '') as ReplayDelayMode | ''
    if (mode !== 'original' && mode !== 'enter-only') {
      const chosen = await askDelayMode()
      if (!chosen) return
      mode = chosen
    }
    try {
      const sent = await replayMacroOnPane(m, pane, mode as ReplayDelayMode)
      message.success(`已回放「${m.name}」(${sent} 键)`)
    } catch (e) {
      message.error(String(e))
    }
    return
  }

  const cmd = commandContent(it)
  if (cmd === null) {
    message.warning('引用的命令已删除, 请编辑或移除该条目')
    return
  }
  if (!cmd.trim()) {
    message.warning('该条目没有可执行内容')
    return
  }
  try {
    await execOnPane(pane, cmd)
    message.success(`已执行「${it.name || cmd}」`)
  } catch (e) {
    message.error(String(e))
  }
}

/* ---- 条目增删改 ---- */
function nextSort(folderPath: string): number {
  return items.value
    .filter((x) => (x.folderPath || '') === (folderPath || ''))
    .reduce((m, x) => Math.max(m, x.sortOrder || 0), 0) + 1
}

function addInline(folderPath: string) {
  editDlg.isNew = true
  editDlg.item = null
  editDlg.folderPath = folderPath || ''
  editForm.name = ''
  editForm.content = ''
  editForm.note = ''
  editDlg.show = true
}

function editItem(l: LeafLike) {
  const it = items.value.find((x) => x.id === l.id)
  if (!it) return
  editDlg.isNew = false
  editDlg.item = it
  editDlg.folderPath = it.folderPath || ''
  editForm.name = it.name || ''
  editForm.content = it.content || ''
  editForm.note = it.note || ''
  editDlg.show = true
}

function saveEdit() {
  const name = editForm.name.trim()
  const isNew = editDlg.isNew
  if (isNew) {
    if (!name) return message.warning('请输入名称')
    if (!editForm.content.trim()) return message.warning('请输入要执行的命令')
    const it: QItem = {
      id: uid(),
      type: 'inline',
      name,
      content: editForm.content,
      note: editForm.note.trim() || undefined,
      folderPath: editDlg.folderPath || '',
      sortOrder: nextSort(editDlg.folderPath || ''),
      createdAt: nowISO()
    }
    setItems([...items.value, it])
  } else {
    const cur = items.value.find((x) => x.id === editDlg.item?.id)
    if (!cur) return
    if (!name) return message.warning('请输入名称')
    if (cur.type === 'inline' && !editForm.content.trim()) return message.warning('请输入要执行的命令')
    setItems(items.value.map((x) => x.id === cur.id
      ? {
          ...x,
          name,
          content: x.type === 'inline' ? editForm.content : x.content,
          note: editForm.note.trim() || undefined
        }
      : x))
  }
  editDlg.show = false
}

function renameLeaf(l: LeafLike, newName: string) {
  const name = (newName || '').trim()
  if (!name) return
  setItems(items.value.map((x) => (x.id === l.id ? {...x, name} : x)))
}

/** ContentTree 负责二次确认(plainDelete 文案), 这里只做移除; 不影响原始命令/宏/笔记。 */
function removeItem(l: LeafLike) {
  setItems(items.value.filter((x) => x.id !== l.id))
}

function moveLeaf(id: string, folderPath: string): boolean {
  if (!items.value.some((x) => x.id === id)) return false
  setItems(items.value.map((x) => (x.id === id ? {...x, folderPath: folderPath || ''} : x)))
  return true
}

/** 引用型条目是否已存在(避免重复添加)。 */
function hasRef(type: QuickType, refId: string): boolean {
  return items.value.some((x) => x.type === type && x.refId === refId)
}

function addRefs(type: QuickType, ids: string[], folderPath = '') {
  const picks: QItem[] = []
  let sort = nextSort(folderPath)
  for (const id of ids) {
    if (hasRef(type, id)) {
      message.info('该条目已在快速面板中')
      continue
    }
    let name = ''
    if (type === 'command') name = sessionStore.commands.find((c) => c.id === id)?.name || ''
    else if (type === 'macro') name = sessionStore.macros.find((m) => m.id === id)?.name || ''
    else if (type === 'note') name = sessionStore.notes.find((n) => n.id === id)?.title || ''
    if (!name) continue
    picks.push({
      id: uid(),
      type,
      refId: id,
      name,
      folderPath: folderPath || '',
      sortOrder: sort++,
      createdAt: nowISO()
    })
  }
  if (picks.length) {
    setItems([...items.value, ...picks])
    message.success(`已添加 ${picks.length} 个条目`)
  }
}

/* ---- 文件夹操作 ---- */
const folderApi: FolderApi = {
  async create(parentPath: string, name: string) {
    const p = joinPath(parentPath, name)
    if (folders.value.includes(p)) throw new Error('文件夹已存在')
    setFolders([...folders.value, p])
  },
  async move(path: string, toPath: string) {
    if (path === toPath) return
    const nextFolders = folders.value.map((f) => (f === path ? toPath : f.startsWith(path + '/') ? toPath + f.slice(path.length) : f))
    setFolders(Array.from(new Set(nextFolders)))
    setItems(items.value.map((x) => {
      const fp = x.folderPath || ''
      if (fp === path) return {...x, folderPath: toPath}
      if (fp.startsWith(path + '/')) return {...x, folderPath: toPath + fp.slice(path.length)}
      return x
    }))
  },
  async remove(path: string) {
    const parent = path.includes('/') ? path.slice(0, path.lastIndexOf('/')) : ''
    setFolders(folders.value.filter((f) => f !== path && !f.startsWith(path + '/')))
    // 被删文件夹内的条目上移到父级, 避免变成不可见孤儿
    setItems(items.value.map((x) => {
      const fp = x.folderPath || ''
      if (fp === path) return {...x, folderPath: parent}
      if (fp.startsWith(path + '/')) return {...x, folderPath: parent + fp.slice(path.length)}
      return x
    }))
  }
}

function joinPath(parent: string, name: string): string {
  const n = '/' + name.trim().replace(/^\/+|\/+$/g, '')
  return parent ? parent + n : n
}

/* ---- 从命令/宏/笔记选择(树形多选) ---- */
const pick = reactive({show: false, domain: 'command' as Domain, sel: [] as string[]})
const domainTabs: {key: Domain; label: string}[] = [
  {key: 'command', label: '命令'},
  {key: 'macro', label: '宏'},
  {key: 'note', label: '笔记'}
]
const pickItems = computed<PickerItem[]>(() => {
  if (pick.domain === 'command') {
    return sessionStore.commands.map((c) => ({
      id: c.id, name: c.name, folderPath: c.folderPath || '', sortOrder: c.sortOrder ?? 0, icon: Terminal
    }))
  }
  if (pick.domain === 'macro') {
    return sessionStore.macros.map((m) => ({
      id: m.id, name: m.name, folderPath: m.folderPath || '', sortOrder: m.sortOrder ?? 0, icon: Play
    }))
  }
  return sessionStore.notes.map((n) => ({
    id: n.id, name: n.title, folderPath: n.folderPath || '', sortOrder: n.sortOrder ?? 0, icon: FileText
  }))
})
const pickFolders = computed(() => {
  const src = pick.domain === 'command'
    ? sessionStore.commandFolders
    : pick.domain === 'macro' ? sessionStore.macroFolders : sessionStore.noteFolders
  return [...src, ...pickItems.value.map((i) => i.folderPath || '')]
})
function openPicker(domain: Domain = 'command') {
  pick.domain = domain
  pick.sel = []
  pick.show = true
}
function confirmPick() {
  if (!pick.sel.length) return message.warning('请选择要添加的条目')
  addRefs(pick.domain, pick.sel)
  pick.show = false
}

/* ---- 拖入: 左侧命令/宏/笔记树拖出 tree-leaf 负载, 按 id 反查来源 ---- */
function onDropPayload(ev: Event) {
  const detail = (ev as CustomEvent<{payload?: {type?: string; id?: unknown}}>).detail
  const raw = detail?.payload
  if (!raw || raw.type !== 'tree-leaf' || typeof raw.id !== 'string' || !raw.id) return
  const id = raw.id
  // 面板内部拖动已由 ContentTree 处理(移动/排序), 这里只接收外部树拖入
  if (items.value.some((x) => x.id === id)) return
  if (sessionStore.commands.some((c) => c.id === id)) addRefs('command', [id])
  else if (sessionStore.macros.some((m) => m.id === id)) addRefs('macro', [id])
  else if (sessionStore.notes.some((n) => n.id === id)) addRefs('note', [id])
  else message.warning('未识别的拖入条目(可能已被删除)')
}

/* ---- 编辑弹窗 ---- */
const editDlg = reactive<{show: boolean; isNew: boolean; item: QItem | null; folderPath: string}>({
  show: false, isNew: true, item: null, folderPath: ''
})
const editForm = reactive({name: '', content: '', note: ''})
const editingRef = computed(() => {
  const it = editDlg.item
  if (!it || it.type === 'inline') return null
  return it
})
/** 引用型条目的原始内容预览(只读)。 */
const refPreview = computed(() => {
  const it = editDlg.item
  if (!it || it.type === 'inline') return ''
  if (it.type === 'command') return commandContent(it) ?? '(引用的命令已删除)'
  if (it.type === 'macro') {
    const m = macroOf(it)
    return m ? `${m.events?.length || 0} 个按键事件` : '(引用的宏已删除)'
  }
  const n = noteOf(it)
  return n ? (n.content || '').slice(0, 400) : '(引用的笔记已删除)'
})

/* ---- 笔记查看 ---- */
const noteDialog = reactive<{show: boolean; item: model.NoteRecord | null}>({show: false, item: null})

/** 保存笔记(复用笔记弹窗的回调, 与 NoteTree 行为一致)。 */
async function saveNote(payload: model.NoteRecord, isNew: boolean) {
  try {
    const now = nowISO()
    if (isNew) {
      await NoteAdd(new model.NoteRecord({...payload, id: payload.id || uid(), createdAt: now, updatedAt: now}))
    } else {
      await NoteUpdate(new model.NoteRecord({...payload, updatedAt: now}))
    }
    await sessionStore.refreshNotes()
    noteDialog.show = false
  } catch (e) {
    message.error(String(e))
  }
}
</script>

<template>
  <div
    class="flex h-full flex-col"
    data-tl-drop="quick-root"
    data-tl-drop-accept="tree-leaf"
    @tl-drop="onDropPayload"
  >
    <div v-if="!sessionRef" class="flex flex-1 items-center justify-center px-4 text-center text-[11px] text-text-dim">
      会话未保存, 快速面板不可用
    </div>
    <template v-else>
      <ContentTree
        :leaves="leaves"
        :folders="folders"
        :leaf-icon="TerminalSquare"
        :folder-api="folderApi"
        :on-create="addInline"
        :on-edit="editItem"
        :on-rename="renameLeaf"
        :on-remove="removeItem"
        :on-run="runItem"
        :on-move-leaf="moveLeaf"
        plain-delete
        empty-text="暂无快速条目: 点击 + 新建, 或拖入命令/宏/笔记"
      >
        <template #toolbar>
          <button
            class="flex h-6 items-center gap-0.5 rounded px-1 text-[11px] text-text-sub hover:bg-primary/10 hover:text-primary"
            title="从命令/宏/笔记引用到快速面板"
            @click="openPicker('command')"
          ><ListPlus :size="13"/></button>
        </template>
      </ContentTree>
    </template>

    <!-- 编辑 / 新建自定义命令 -->
    <ModalFrame
      :show="editDlg.show"
      :title="editDlg.isNew ? '新建快速命令' : '编辑快速条目'"
      :width="460"
      @update:show="(v: boolean) => (editDlg.show = v)"
    >
      <div class="space-y-2">
        <label class="block">
          <span class="text-[11px] text-text-dim">名称</span>
          <n-input v-model:value="editForm.name" size="small" placeholder="在快速面板中显示的名称"/>
        </label>
        <label v-if="!editingRef" class="block">
          <span class="text-[11px] text-text-dim">命令内容</span>
          <n-input
            v-model:value="editForm.content"
            type="textarea"
            :autosize="{minRows: 4, maxRows: 10}"
            size="small"
            placeholder="要发送到终端的命令, 支持多行(每行会依次执行)"
          />
        </label>
        <div v-else class="rounded border border-line/60 bg-canvas/40 px-2 py-1.5">
          <div class="mb-0.5 flex items-center gap-1 text-[10px] text-text-dim">
            <ExternalLink :size="10"/>
            引用内容(只读, 请到左侧对应面板修改)
          </div>
          <pre class="max-h-[140px] overflow-auto whitespace-pre-wrap break-all text-[11px] text-text-sub">{{ refPreview }}</pre>
        </div>
        <label class="block">
          <span class="text-[11px] text-text-dim">备注(可选)</span>
          <n-input v-model:value="editForm.note" size="small" placeholder="用途说明"/>
        </label>
      </div>
      <template #footer>
        <div class="flex justify-end gap-2">
          <n-button size="small" @click="editDlg.show = false">取消</n-button>
          <n-button size="small" type="primary" @click="saveEdit">保存</n-button>
        </div>
      </template>
    </ModalFrame>

    <!-- 引用选择 -->
    <ModalFrame
      :show="pick.show"
      title="从命令/宏/笔记添加"
      :width="520"
      @update:show="(v: boolean) => (pick.show = v)"
    >
      <div class="flex flex-col gap-2">
        <div class="flex items-center gap-1">
          <button
            v-for="t in domainTabs"
            :key="t.key"
            class="rounded px-3 py-1 text-xs transition-colors"
            :class="pick.domain === t.key ? 'bg-primary/15 text-primary' : 'text-text-sub hover:bg-white/5'"
            @click="pick.domain = t.key"
          >{{ t.label }}</button>
        </div>
        <div class="h-[320px] rounded border border-line/60">
          <TreePicker
            v-model:selected="pick.sel"
            :items="pickItems"
            :folders="pickFolders"
            multiple
            empty-text="没有可引用的条目"
          />
        </div>
        <div class="text-[10px] text-text-dim">提示: 也可以直接从左侧命令/宏/笔记树拖入本面板的根区域。</div>
      </div>
      <template #footer>
        <div class="flex items-center justify-between">
          <span class="text-[10px] text-text-dim">已选 {{ pick.sel.length }} 项</span>
          <div class="flex gap-2">
            <n-button size="small" @click="pick.show = false">取消</n-button>
            <n-button size="small" type="primary" @click="confirmPick">添加</n-button>
          </div>
        </div>
      </template>
    </ModalFrame>

    <!-- 笔记查看/编辑(复用笔记弹窗) -->
    <NoteEditDialog
      v-model:show="noteDialog.show"
      :item="noteDialog.item"
      :folder-paths="sessionStore.noteFolders"
      @save="saveNote"
    />
  </div>
</template>
