<script lang="ts" setup>
/**
 * 文件映射面板(每会话独立, 数据存于 SessionConfig.localMappings)。
 * 把本机(用户电脑)指定文件/文件夹绑定为快捷入口:
 * - 支持系统选择器添加 / 手动粘贴路径、重命名、拖拽排序、删除(二次确认);
 * - 双击文件夹在资源管理器中定位, 双击文件用系统默认程序打开;
 * - 选中后一键上传到 SFTP 面板当前远端目录(未打开 SFTP 时回退家目录)。
 */
import {computed, onBeforeUnmount, onMounted, reactive, ref, watch} from 'vue'
import {
  ExternalLink, File as FileIcon, Folder, FolderSync, FolderPlus, FilePlus, Pencil, RefreshCw,
  Trash2, Upload
} from 'lucide-vue-next'
import {useDialog, useMessage} from 'naive-ui'
import {model} from '@/bridge/models'
import {
  LocalPathCheck, OpenLocalPath, PickLocalDir, PickLocalFile, RevealInFolder, SftpHomeDir,
  TransferUploadPaths, UpdateSessionLocalMappings
} from '@/bridge'
import {useSessionStore} from '@/stores/session'
import {uid} from '@/utils/uid'
import {promptForInput} from '@/utils/prompt'
import {showOpError} from '@/utils/opError'

/** 文件映射条目(与后端 model.LocalMapping 字段一致)。 */
interface MItem {
  id: string
  name: string
  localPath: string
  kind: 'file' | 'dir' | string
  sortOrder?: number
}

const props = defineProps<{sessionId: string; connId?: string; remoteDir?: string}>()
const emit = defineEmits<{'need-sftp': []}>()

const sessionStore = useSessionStore()
const message = useMessage()
const dialog = useDialog()

const sessionRef = computed(() => sessionStore.sessionById(props.sessionId))
const items = computed<MItem[]>(() => (sessionRef.value?.localMappings || []) as unknown as MItem[])

/** 路径状态: key=mapping id, 不存在/已删除时行标灰并提示。 */
const infoMap = reactive<Record<string, model.LocalPathInfo>>({})
const selectedId = ref('')
const manualPath = ref('')
const dragId = ref('')

const selected = computed(() => items.value.find((x) => x.id === selectedId.value) || null)

/* ---- 持久化: 串行写入会话, 避免并发覆盖(与快速面板一致) ---- */
let saving: Promise<void> = Promise.resolve()
function setItems(next: MItem[]) {
  const s = sessionStore.sessionById(props.sessionId)
  if (!s) return
  s.localMappings = next.map((x, i) => ({...x, sortOrder: i})) as unknown as model.LocalMapping[]
  schedulePersist()
}
function schedulePersist() {
  saving = saving.then(persistNow).catch(() => undefined)
}
async function persistNow() {
  const s = sessionStore.sessionById(props.sessionId)
  if (!s) return
  const arr = (s.localMappings || []).map((m) => new model.LocalMapping({...m}))
  try {
    // 专用接口只写文件映射字段, 不整体回写会话(避免凭据被重复加密)
    await UpdateSessionLocalMappings(props.sessionId, arr)
  } catch (e) {
    message.error('文件映射保存失败: ' + String(e))
  }
}

/* ---- 路径校验 ---- */
async function checkOne(it: MItem): Promise<model.LocalPathInfo | null> {
  try {
    const info = await LocalPathCheck(it.localPath)
    infoMap[it.id] = info
    return info
  } catch (e) {
    infoMap[it.id] = new model.LocalPathInfo({path: it.localPath, name: it.name, kind: '', exists: false, error: String(e)})
    return null
  }
}
async function checkAll() {
  for (const it of items.value) await checkOne(it)
  // 清理已删除条目的状态缓存
  const keep = new Set(items.value.map((x) => x.id))
  for (const k of Object.keys(infoMap)) {
    if (!keep.has(k)) delete infoMap[k]
  }
}
function pathOk(it: MItem): boolean {
  return !!infoMap[it.id]?.exists
}
function pathTip(it: MItem): string {
  const info = infoMap[it.id]
  if (!info) return it.localPath
  if (!info.exists) return `${it.localPath} (${info.error || '路径不存在'})`
  return info.path || it.localPath
}

/* ---- 添加 / 重命名 / 删除 / 重新定位 ---- */
async function addPath(raw: string, kindHint?: 'file' | 'dir'): Promise<boolean> {
  const p = (raw || '').trim()
  if (!p) {
    message.warning('请输入本机路径')
    return false
  }
  const info = await LocalPathCheck(p)
  if (!info.exists) {
    message.warning(`路径不存在: ${p}`)
    return false
  }
  const kind = info.kind || kindHint || 'file'
  if (items.value.some((m) => (m.localPath || '').toLowerCase() === info.path.toLowerCase())) {
    message.warning('该路径已在文件映射列表中')
    return false
  }
  const it: MItem = {
    id: uid(), name: info.name || p, localPath: info.path, kind, sortOrder: items.value.length
  }
  infoMap[it.id] = info
  setItems([...items.value, it])
  selectedId.value = it.id
  return true
}
async function addDir() {
  try {
    const p = await PickLocalDir('选择要映射的本机文件夹')
    if (p) await addPath(p, 'dir')
  } catch (e) {
    message.error('选择文件夹失败: ' + String(e))
  }
}
async function addFile() {
  try {
    const p = await PickLocalFile('选择要映射的本机文件')
    if (p) await addPath(p, 'file')
  } catch (e) {
    message.error('选择文件失败: ' + String(e))
  }
}
async function addManual() {
  if (await addPath(manualPath.value)) manualPath.value = ''
}
async function renameItem(it: MItem) {
  try {
    const v = await promptForInput({title: '重命名映射', message: it.localPath, defaultValue: it.name, placeholder: '显示名称'})
    if (v == null) return
    const name = v.trim()
    if (!name) return message.warning('名称不能为空')
    setItems(items.value.map((m) => (m.id === it.id ? {...m, name} : m)))
  } catch (e) {
    message.error(String(e))
  }
}
function removeItem(it: MItem) {
  dialog.warning({
    title: '删除文件映射',
    content: `确认删除「${it.name}」？仅移除快捷映射，不会删除本机文件。`,
    positiveText: '删除',
    negativeText: '取消',
    onPositiveClick: () => {
      setItems(items.value.filter((m) => m.id !== it.id))
      delete infoMap[it.id]
      if (selectedId.value === it.id) selectedId.value = ''
    }
  })
}
async function relocate(it: MItem) {
  try {
    const np = it.kind === 'dir'
      ? await PickLocalDir(`重新选择「${it.name}」对应的本机文件夹`)
      : await PickLocalFile(`重新选择「${it.name}」对应的本机文件`)
    if (!np) return
    const info = await LocalPathCheck(np)
    if (!info.exists) return message.warning('所选路径不存在')
    infoMap[it.id] = info
    setItems(items.value.map((m) => (m.id === it.id ? {...m, localPath: info.path, kind: info.kind || m.kind} : m)))
    message.success('已重新定位路径')
  } catch (e) {
    message.error('重新定位失败: ' + String(e))
  }
}

/* ---- 打开 / 上传 ---- */
async function openItem(it: MItem) {
  const info = infoMap[it.id] || await checkOne(it)
  if (!info?.exists) return message.warning('路径不存在，请先重新定位')
  try {
    if (info.kind === 'dir') await RevealInFolder(info.path)
    else await OpenLocalPath(info.path)
  } catch (e) {
    showOpError('打开失败', e, {target: it.name})
  }
}

/** 解析上传目标远端目录: 优先 SFTP 面板当前目录, 否则切到 SFTP 并取家目录。 */
async function resolveRemoteDir(): Promise<string> {
  const cur = (props.remoteDir || '').trim()
  if (cur) return cur
  emit('need-sftp')
  if (!props.connId) return ''
  try {
    return (await SftpHomeDir(props.connId)) || '/'
  } catch (e) {
    showOpError('获取远端家目录失败', e)
    return ''
  }
}

async function uploadItem(it: MItem) {
  if (!props.connId) return message.warning('会话尚未连接, 无法上传')
  const info = infoMap[it.id] || await checkOne(it)
  if (!info?.exists) return message.warning('本机路径不存在，请先重新定位')
  const dir = await resolveRemoteDir()
  if (!dir) return
  try {
    const ids = await TransferUploadPaths(props.connId, props.sessionId, [it.localPath], dir)
    if (ids && ids.length) message.success(`已加入上传队列: ${it.name} → ${dir}`)
    else message.warning('未创建上传任务')
  } catch (e) {
    showOpError('上传失败', e, {target: it.name})
  }
}

async function uploadSelected() {
  const it = selected.value
  if (!it) return message.warning('请先选中要上传的映射条目')
  await uploadItem(it)
}

/* ---- 拖拽排序 ---- */
function onDragStart(e: DragEvent, it: MItem) {
  dragId.value = it.id
  if (e.dataTransfer) {
    e.dataTransfer.effectAllowed = 'move'
    e.dataTransfer.setData('text/plain', it.id)
  }
}
function onDragOver(e: DragEvent) {
  e.preventDefault()
  if (e.dataTransfer) e.dataTransfer.dropEffect = 'move'
}
function onDrop(e: DragEvent, target: MItem) {
  e.preventDefault()
  const id = dragId.value || e.dataTransfer?.getData('text/plain') || ''
  dragId.value = ''
  if (!id || id === target.id) return
  const arr = [...items.value]
  const from = arr.findIndex((x) => x.id === id)
  const to = arr.findIndex((x) => x.id === target.id)
  if (from < 0 || to < 0) return
  const [m] = arr.splice(from, 1)
  arr.splice(to, 0, m)
  setItems(arr)
}

/* ---- 生命周期: 会话切换/列表变化时校验路径, 回到窗口时刷新 ---- */
watch(() => props.sessionId, () => {
  selectedId.value = ''
  for (const k of Object.keys(infoMap)) delete infoMap[k]
  void checkAll()
}, {immediate: true})
watch(() => items.value.map((x) => `${x.id}:${x.localPath}`).join('|'), () => { void checkAll() })
function onFocus() {
  void checkAll()
}
onMounted(() => window.addEventListener('focus', onFocus))
onBeforeUnmount(() => window.removeEventListener('focus', onFocus))

function handleAddManualKey(e: KeyboardEvent) {
  if (e.key === 'Enter') void addManual()
}
</script>

<template>
  <div class="flex h-full flex-col">
    <!-- 顶部工具栏: 添加本机文件夹/文件, 支持粘贴路径 -->
    <div class="flex shrink-0 flex-col gap-1 border-b border-line px-2 py-1.5">
      <div class="flex items-center gap-1">
        <button
          class="flex h-6 items-center gap-0.5 rounded bg-primary/15 px-1.5 text-[11px] text-primary hover:bg-primary/25"
          title="添加本机文件夹映射"
          @click="addDir"
        ><FolderPlus :size="12"/>添加文件夹</button>
        <button
          class="flex h-6 items-center gap-0.5 rounded px-1.5 text-[11px] text-text-sub hover:bg-primary/10 hover:text-primary"
          title="添加本机文件映射"
          @click="addFile"
        ><FilePlus :size="12"/>添加文件</button>
        <button
          class="ml-auto flex h-6 w-6 items-center justify-center rounded text-text-sub hover:bg-primary/10 hover:text-primary"
          title="重新校验全部路径"
          @click="checkAll"
        ><RefreshCw :size="12"/></button>
      </div>
      <div class="flex items-center gap-1">
        <input
          v-model="manualPath"
          class="h-6 min-w-0 flex-1 rounded border border-line bg-canvas px-1.5 text-[11px] text-text-main outline-none placeholder:text-text-dim focus:border-primary"
          placeholder="粘贴本机路径后回车 (如 D:\data\deploy)"
          @keydown="handleAddManualKey"
        >
        <button
          class="h-6 shrink-0 rounded border border-line px-1.5 text-[11px] text-text-sub hover:border-primary hover:text-primary"
          title="按输入路径添加映射"
          @click="addManual"
        >添加</button>
      </div>
    </div>

    <!-- 空状态: 使用引导 -->
    <div
      v-if="!items.length"
      class="flex flex-1 flex-col items-center justify-center gap-2 px-4 text-center text-[11px] text-text-dim"
    >
      <FolderSync :size="28" class="text-text-sub"/>
      <div>还没有关联本机文件/文件夹</div>
      <div class="text-[10px] leading-relaxed">
        添加后双击可在资源管理器/默认程序中打开；<br>
        选中后可一键上传到 SFTP 当前目录。
      </div>
      <button
        class="mt-1 flex items-center gap-1 rounded bg-primary px-2.5 py-1 text-[11px] text-white hover:opacity-90"
        @click="addDir"
      ><FolderPlus :size="12"/>添加本机文件夹</button>
    </div>

    <!-- 映射列表 -->
    <div v-else class="min-h-0 flex-1 overflow-y-auto px-1 py-1">
      <div
        v-for="it in items"
        :key="it.id"
        class="group mb-0.5 flex cursor-pointer items-center gap-1.5 rounded border px-1.5 py-1 text-[11px]"
        :class="[
          selectedId === it.id ? 'border-primary/60 bg-primary/10' : 'border-transparent hover:bg-white/5',
          pathOk(it) ? '' : 'opacity-55'
        ]"
        draggable="true"
        :title="pathTip(it)"
        @click="selectedId = it.id"
        @dblclick="openItem(it)"
        @dragstart="onDragStart($event, it)"
        @dragover="onDragOver"
        @drop="onDrop($event, it)"
      >
        <component
          :is="it.kind === 'dir' ? Folder : FileIcon"
          :size="14"
          class="shrink-0"
          :class="it.kind === 'dir' ? 'text-warn' : 'text-text-sub'"
        />
        <div class="min-w-0 flex-1">
          <div class="flex items-center gap-1">
            <span class="truncate text-text-main">{{ it.name }}</span>
            <span
              v-if="infoMap[it.id] && !infoMap[it.id].exists"
              class="shrink-0 rounded bg-warn/15 px-1 text-[9px] text-warn"
            >路径不存在</span>
          </div>
          <div class="truncate text-[10px] text-text-dim">{{ it.localPath }}</div>
        </div>
        <!-- 行内操作: 重新定位(失效时)/上传/重命名/删除 -->
        <button
          v-if="infoMap[it.id] && !infoMap[it.id].exists"
          class="icon-btn shrink-0 text-warn"
          title="重新定位路径"
          @click.stop="relocate(it)"
        ><FolderSync :size="12"/></button>
        <button
          class="icon-btn shrink-0"
          :title="it.kind === 'dir' ? '上传文件夹到当前远端目录' : '上传到当前远端目录'"
          :disabled="!connId"
          @click.stop="uploadItem(it)"
        ><Upload :size="12"/></button>
        <button class="icon-btn shrink-0" title="重命名" @click.stop="renameItem(it)"><Pencil :size="12"/></button>
        <button class="icon-btn shrink-0" title="打开(文件夹在资源管理器定位/文件用默认程序)" @click.stop="openItem(it)">
          <ExternalLink :size="12"/>
        </button>
        <button class="icon-btn shrink-0 hover:text-danger" title="删除映射(不删本机文件)" @click.stop="removeItem(it)">
          <Trash2 :size="12"/>
        </button>
      </div>
    </div>

    <!-- 底部: 上传目标与说明 -->
    <div class="shrink-0 border-t border-line px-2 py-1 text-[10px] text-text-dim">
      <div class="truncate" :title="remoteDir || ''">
        上传目标: <span class="text-text-sub">{{ remoteDir || 'SFTP 家目录' }}</span>
      </div>
      <div class="mt-0.5 flex items-center justify-between gap-1">
        <span>双击打开 · 拖动排序</span>
        <button
          class="flex h-6 shrink-0 items-center gap-0.5 rounded px-1.5 text-[11px]"
          :class="selected && pathOk(selected) && connId ? 'bg-primary/15 text-primary hover:bg-primary/25' : 'cursor-not-allowed text-text-dim'"
          :disabled="!selected || !pathOk(selected) || !connId"
          title="上传所选条目到当前远端目录"
          @click="uploadSelected"
        ><Upload :size="12"/>上传所选</button>
      </div>
    </div>
  </div>
</template>

<style scoped>
.icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 20px;
  height: 20px;
  border-radius: 4px;
  color: var(--tl-text-sub);
  background: transparent;
  border: 0;
  cursor: pointer;
}
.icon-btn:hover:not(:disabled) {
  color: var(--tl-primary);
  background: rgb(var(--tl-primary-rgb) / 0.12);
}
.icon-btn:disabled {
  opacity: 0.35;
  cursor: not-allowed;
}
</style>
