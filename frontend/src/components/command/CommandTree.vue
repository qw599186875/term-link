<script lang="ts" setup>
import {computed, reactive, ref} from 'vue'
import {Terminal} from 'lucide-vue-next'
import {useMessage} from 'naive-ui'
import ContentTree, {type LeafLike} from '@/components/content/ContentTree.vue'
import CommandEditDialog from '@/components/command/CommandEditDialog.vue'
import {useSessionStore} from '@/stores/session'
import {activePaneTarget, execOnPane, paneEngine} from '@/utils/exec'
import {ReadTextFile, SaveTextFile} from '@/bridge'
import {
  CommandAdd, CommandDelete, CommandFolderAdd, CommandFolderDelete, CommandFolderRename,
  CommandUpdate
} from '@/bridge'
import {PickLocalFile, PickSaveFile} from '@/bridge'
import {model} from '../../../wailsjs/go/models'

type Command = model.Command
const session = useSessionStore()
const message = useMessage()

const dialog = reactive<{show: boolean; item: Command | null}>({show: false, item: null})
const defaultFolder = ref('')

const leaves = computed<LeafLike[]>(() =>
  session.commands.map((c) => ({
    id: c.id, name: c.name, folderPath: c.folderPath || '', sortOrder: c.sortOrder ?? 0
  }))
)

// ---- 文件夹操作(create/移动=前缀替换/删除) ----
const folderApi = {
  async create(parentPath: string, name: string) {
    await CommandFolderAdd(joinFolder(parentPath, name))
    await session.refreshCommands()
  },
  async move(path: string, toPath: string) {
    await CommandFolderRename(path, toPath)
    await session.refreshCommands()
  },
  async remove(path: string) {
    await CommandFolderDelete(path)
    await session.refreshCommands()
  }
}

// ---- 命令条目 ----
function createIn(folderPath: string) {
  dialog.item = null
  defaultFolder.value = folderPath || ''
  dialog.show = true
}
function edit(c: Command) {
  dialog.item = c
  dialog.show = true
}
function editLeaf(l: LeafLike) {
  const c = session.commands.find((x) => x.id === l.id)
  if (c) edit(c)
}
async function save(payload: Command, isNew: boolean) {
  try {
    if (isNew) {
      payload.id = uid()
      payload.createdAt = new Date().toISOString()
      payload.sortOrder = payload.sortOrder || nextSort(payload.folderPath)
      await CommandAdd(payload)
    } else {
      await CommandUpdate(payload)
    }
    await session.refreshCommands()
  } catch (e) {
    message.error(String(e))
  }
}
function nextSort(folderPath: string): number {
  return session.commands
    .filter((c) => (c.folderPath || '') === (folderPath || ''))
    .reduce((m, c) => Math.max(m, c.sortOrder || 0), 0) + 1
}
async function remove(l: LeafLike) {
  await CommandDelete(l.id)
  await session.refreshCommands()
}
async function renameLeaf(l: LeafLike, newName: string) {
  const c = session.commands.find((x) => x.id === l.id)
  if (!c) return
  await CommandUpdate(new model.Command({...c, name: newName}))
  await session.refreshCommands()
}
async function moveLeaf(id: string, folderPath: string) {
  const c = session.commands.find((x) => x.id === id)
  if (!c) return
  await CommandUpdate(new model.Command({...c, folderPath: folderPath || ''}))
  await session.refreshCommands()
}

/** 双击: 发送命令到当前活动终端。 */
async function run(l: LeafLike) {
  const c = session.commands.find((x) => x.id === l.id)
  if (!c || !c.command) {
    message.warning('该命令内容为空')
    return
  }
  const t = activePaneTarget()
  if (!t.pane || !paneEngine(t.pane)) {
    message.warning('请先在右侧打开一个终端会话')
    return
  }
  if (!t.live) {
    message.warning(`「${t.pane.title}」尚未连接`)
    return
  }
  try {
    await execOnPane(t.pane, c.command)
    message.success(`已发送 → ${t.pane.title}`)
  } catch (e) {
    message.error(String(e))
  }
}

// ---- 导入/导出(单域 JSON: items + folders) ----
async function exportDomain() {
  const path = await PickSaveFile('导出命令库', 'commands.json')
  if (!path) return
  const text = JSON.stringify({items: session.commands, folders: session.commandFolders}, null, 2)
  await SaveTextFile(path, text)
  message.success(`已导出 ${session.commands.length} 条命令`)
}
async function importDomain() {
  const path = await PickLocalFile('选择命令库 JSON')
  if (!path) return
  let obj: {items?: Command[]; folders?: string[]}
  try {
    obj = JSON.parse(await ReadTextFile(path))
  } catch (e) {
    message.error('文件不是有效的 JSON: ' + String(e))
    return
  }
  const items: Command[] = Array.isArray(obj.items) ? obj.items : []
  const folders: string[] = Array.isArray(obj.folders) ? obj.folders : []
  const need = new Set<string>()
  for (const f of folders) need.add(f)
  for (const c of items) {
    for (let p = norm(c.folderPath); p; p = parentOf(p)) need.add(p)
  }
  try {
    for (const p of need) await CommandFolderAdd(p)
    for (const c of items) {
      await CommandAdd(new model.Command({
        ...c, id: c.id || uid(), folderPath: c.folderPath || '',
        createdAt: c.createdAt || new Date().toISOString()
      }))
    }
    await session.refreshCommands()
    message.success(`已导入 ${items.length} 条命令`)
  } catch (e) {
    message.error(String(e))
  }
}

function norm(p?: string): string {
  const s = (p || '').trim().replace(/\/+/g, '/').replace(/^\/+|\/+$/g, '')
  return s ? '/' + s : ''
}
function parentOf(p: string): string {
  if (!p) return ''
  const i = p.lastIndexOf('/')
  return i <= 0 ? '' : p.slice(0, i)
}
function joinFolder(parent: string, name: string): string {
  const n = '/' + name.trim().replace(/^\/+|\/+$/g, '')
  return parent ? parent + n : n
}
function uid(): string {
  return crypto.randomUUID?.() || `c-${Date.now().toString(36)}`
}
</script>

<template>
  <ContentTree
    :leaves="leaves"
    :folders="session.commandFolders"
    :star-kind="'command'"
    :leaf-icon="Terminal"
    :folder-api="folderApi"
    :on-create="createIn"
    :on-edit="editLeaf"
    :on-rename="renameLeaf"
    :on-run="run"
    :on-remove="remove"
    :on-move-leaf="moveLeaf"
    :on-import="importDomain"
    :on-export="exportDomain"
    :on-refresh="() => session.refreshCommands()"
    empty-text="暂无命令 — 点击 + 新建"
  />

  <CommandEditDialog
    v-model:show="dialog.show"
    :item="dialog.item"
    :folder-paths="session.commandFolders"
    :default-folder="defaultFolder"
    @save="save"
  />
</template>
