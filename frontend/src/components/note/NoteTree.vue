<script lang="ts" setup>
import {computed, reactive, ref} from 'vue'
import {FileText} from 'lucide-vue-next'
import {useMessage} from 'naive-ui'
import ContentTree, {type LeafLike} from '@/components/content/ContentTree.vue'
import NoteEditDialog from '@/components/note/NoteEditDialog.vue'
import {useSessionStore} from '@/stores/session'
import {
  NoteAdd, NoteDelete, NoteFolderAdd, NoteFolderDelete, NoteFolderRename, NoteUpdate,
  PickLocalFile, PickSaveFile, ReadTextFile, SaveTextFile
} from '@/bridge'
import {model} from '../../../wailsjs/go/models'
import {uid} from '@/utils/uid'

type NoteRecord = model.NoteRecord
const session = useSessionStore()
const message = useMessage()

const dialog = reactive<{show: boolean; item: NoteRecord | null}>({show: false, item: null})
const defaultFolder = ref('')

const leaves = computed<LeafLike[]>(() =>
  session.notes.map((n) => ({
    id: n.id, name: n.title, folderPath: n.folderPath || '', sortOrder: n.sortOrder ?? 0
  }))
)

const folderApi = {
  async create(parentPath: string, name: string) {
    await NoteFolderAdd(joinFolder(parentPath, name))
    await session.refreshNotes()
  },
  async move(path: string, toPath: string) {
    await NoteFolderRename(path, toPath)
    await session.refreshNotes()
  },
  async remove(path: string) {
    await NoteFolderDelete(path)
    await session.refreshNotes()
  }
}

function createIn(folderPath: string) {
  dialog.item = null
  defaultFolder.value = folderPath || ''
  dialog.show = true
}
function editLeaf(l: LeafLike) {
  const n = session.notes.find((x) => x.id === l.id)
  if (n) {
    dialog.item = n
    dialog.show = true
  }
}
async function save(payload: NoteRecord, isNew: boolean) {
  try {
    const now = new Date().toISOString()
    if (isNew) {
      payload.id = uid()
      payload.createdAt = now
      payload.updatedAt = now
      await NoteAdd(payload)
    } else {
      payload.updatedAt = now
      await NoteUpdate(payload)
    }
    await session.refreshNotes()
  } catch (e) {
    message.error(String(e))
  }
}
async function remove(l: LeafLike) {
  await NoteDelete(l.id)
  await session.refreshNotes()
}
async function renameLeaf(l: LeafLike, newName: string) {
  const n = session.notes.find((x) => x.id === l.id)
  if (!n) return
  await NoteUpdate(new model.NoteRecord({...n, title: newName}))
  await session.refreshNotes()
}
async function moveLeaf(id: string, folderPath: string) {
  const n = session.notes.find((x) => x.id === id)
  if (!n) return
  await NoteUpdate(new model.NoteRecord({...n, folderPath: folderPath || ''}))
  await session.refreshNotes()
}

// ---- 导入/导出 ----
async function exportDomain() {
  const path = await PickSaveFile('导出笔记', 'notes.json')
  if (!path) return
  const text = JSON.stringify({items: session.notes, folders: session.noteFolders}, null, 2)
  await SaveTextFile(path, text)
  message.success(`已导出 ${session.notes.length} 篇笔记`)
}
async function importDomain() {
  const path = await PickLocalFile('选择笔记 JSON')
  if (!path) return
  let obj: {items?: NoteRecord[]; folders?: string[]}
  try {
    obj = JSON.parse(await ReadTextFile(path))
  } catch (e) {
    message.error('文件不是有效的 JSON: ' + String(e))
    return
  }
  const items: NoteRecord[] = Array.isArray(obj.items) ? obj.items : []
  const folders: string[] = Array.isArray(obj.folders) ? obj.folders : []
  const need = new Set<string>()
  for (const f of folders) need.add(f)
  for (const n of items) {
    for (let p = normPath(n.folderPath); p; p = parentOf(p)) need.add(p)
  }
  try {
    for (const p of need) await NoteFolderAdd(p)
    for (const n of items) {
      await NoteAdd(new model.NoteRecord({
        ...n, id: n.id || uid(), folderPath: n.folderPath || '',
        createdAt: n.createdAt || new Date().toISOString(),
        updatedAt: n.updatedAt || new Date().toISOString()
      }))
    }
    await session.refreshNotes()
    message.success(`已导入 ${items.length} 篇笔记`)
  } catch (e) {
    message.error(String(e))
  }
}

function normPath(p?: string): string {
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
</script>

<template>
  <ContentTree
    :leaves="leaves"
    :folders="session.noteFolders"
    :star-kind="'note'"
    :leaf-icon="FileText"
    :folder-api="folderApi"
    :on-create="createIn"
    :on-edit="editLeaf"
    :on-rename="renameLeaf"
    :on-remove="remove"
    :on-move-leaf="moveLeaf"
    :on-import="importDomain"
    :on-export="exportDomain"
    :on-refresh="() => session.refreshNotes()"
    empty-text="暂无笔记 — 点击 + 新建"
  />

  <NoteEditDialog
    v-model:show="dialog.show"
    :item="dialog.item"
    :folder-paths="session.noteFolders"
    :default-folder="defaultFolder"
    @save="save"
  />
</template>
