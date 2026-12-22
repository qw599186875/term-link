import {defineStore} from 'pinia'
import {ref} from 'vue'
import {
  CommandFolders, CommandList, FavoriteAdd, FavoriteList, FavoriteRemoveByRef,
  FavoriteReorder, GetFolders, GetSessions, MacroFolders, MacroList, NoteFolders, NoteList
} from '@/bridge'
import {model} from '@/bridge/models'
import {nowISO, uid} from '@/utils/uid'

type SessionConfig = model.SessionConfig
type SessionFolder = model.SessionFolder
type Command = model.Command
type MacroRecord = model.MacroRecord
type NoteRecord = model.NoteRecord
type Favorite = model.Favorite

/** 会话/树/数据工具主数据缓存。CRUD 结果需调用 refresh 对齐后端。 */
export const useSessionStore = defineStore('session', () => {
  const sessions = ref<SessionConfig[]>([])
  const folders = ref<SessionFolder[]>([])
  const commands = ref<Command[]>([])
  const commandFolders = ref<string[]>([])
  const macros = ref<MacroRecord[]>([])
  const macroFolders = ref<string[]>([])
  const notes = ref<NoteRecord[]>([])
  const noteFolders = ref<string[]>([])
  const starred = ref<Favorite[]>([])
  const ready = ref(false)
  // 内存临时会话(如通过 .xsh 文件启动的会话): 不落盘、不出现在左侧会话树, 关闭标签后清理。
  const ephemeral = new Map<string, SessionConfig>()

  async function loadAll() {
    const [s, f, c, cf, m, mf, n, nf, st] = await Promise.all([
      GetSessions(), GetFolders(), CommandList(), CommandFolders(),
      MacroList(), MacroFolders(), NoteList(), NoteFolders(), FavoriteList()
    ])
    sessions.value = s ?? []
    folders.value = f ?? []
    commands.value = c ?? []
    commandFolders.value = cf ?? []
    macros.value = m ?? []
    macroFolders.value = mf ?? []
    notes.value = n ?? []
    noteFolders.value = nf ?? []
    starred.value = st ?? []
    ready.value = true
  }

  async function refreshSessions() {
    sessions.value = (await GetSessions()) ?? []
  }

  async function refreshFolders() {
    folders.value = (await GetFolders()) ?? []
  }

  async function refreshFavorites() {
    starred.value = (await FavoriteList()) ?? []
  }

  async function refreshCommands() {
    const [c, cf] = await Promise.all([CommandList(), CommandFolders()])
    commands.value = c ?? []
    commandFolders.value = cf ?? []
  }

  async function refreshMacros() {
    const [m, mf] = await Promise.all([MacroList(), MacroFolders()])
    macros.value = m ?? []
    macroFolders.value = mf ?? []
  }

  async function refreshNotes() {
    const [n, nf] = await Promise.all([NoteList(), NoteFolders()])
    notes.value = n ?? []
    noteFolders.value = nf ?? []
  }

  async function refreshData() {
    await loadAll()
  }

  function sessionById(id: string): SessionConfig | undefined {
    return sessions.value.find((s) => s.id === id) || ephemeral.get(id)
  }

  /** 注册内存临时会话(仅本次运行有效, 不写入会话存储)。 */
  function registerEphemeral(s: SessionConfig) {
    if (!s?.id) return
    ephemeral.set(s.id, s)
  }

  function removeEphemeral(id: string) {
    ephemeral.delete(id)
  }

  /** 清理不再被任何标签引用的临时会话。 */
  function pruneEphemeral(activeIds: Iterable<string>) {
    const keep = new Set(activeIds)
    for (const id of Array.from(ephemeral.keys())) {
      if (!keep.has(id)) ephemeral.delete(id)
    }
  }

  function folderById(id: string): SessionFolder | undefined {
    return folders.value.find((f) => f.id === id)
  }

  function isStarred(kind: string, refId: string): boolean {
    return starred.value.some((f) => f.type === kind && f.refId === refId)
  }

  /** 切换收藏(会话/命令/宏/笔记通用)。 */
  async function toggleStar(kind: string, refId: string) {
    if (isStarred(kind, refId)) {
      await FavoriteRemoveByRef(kind, refId)
    } else {
      const fav = new model.Favorite({
        id: uid(),
        type: kind,
        refId,
        sortOrder: 0,
        createdAt: nowISO()
      })
      await FavoriteAdd(fav)
    }
    await refreshFavorites()
  }

  /** 按 id 顺序重排收藏并落盘。乐观更新: 失败则 reload。 */
  async function reorderFavorites(ids: string[]) {
    const prev = starred.value
    const map = new Map(prev.map((f) => [f.id, f]))
    const next = ids.map((id) => map.get(id)).filter(Boolean) as Favorite[]
    const seen = new Set(ids)
    for (const f of prev) {
      if (!seen.has(f.id)) next.push(f)
    }
    starred.value = next
    try {
      await FavoriteReorder(ids)
    } catch (e) {
      starred.value = prev
      throw e
    }
  }

  return {
    sessions, folders, commands, commandFolders, macros, macroFolders,
    notes, noteFolders, starred, ready,
    loadAll, refreshSessions, refreshFolders, refreshFavorites,
    refreshCommands, refreshMacros, refreshNotes, refreshData,
    sessionById, registerEphemeral, removeEphemeral, pruneEphemeral,
    folderById, isStarred, toggleStar, reorderFavorites
  }
})
