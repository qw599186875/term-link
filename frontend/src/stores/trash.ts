import {defineStore} from 'pinia'
import {ref} from 'vue'
import {TrashEmpty, TrashList, TrashPurge, TrashRestore} from '@/bridge'
import {useSessionStore} from '@/stores/session'
import {model} from '../../wailsjs/go/models'

type TrashEntry = model.TrashEntry

/** 回收站条目类型 -> 左侧四类分组(筛选/还原后刷新对应树用)。 */
export function trashGroupOf(kind: string): 'session' | 'command' | 'macro' | 'note' {
  switch (kind) {
    case 'session':
    case 'sessionFolder':
      return 'session'
    case 'command':
    case 'commandFolder':
      return 'command'
    case 'macro':
    case 'macroFolder':
      return 'macro'
    default:
      return 'note'
  }
}

export const useTrashStore = defineStore('trash', () => {
  const entries = ref<TrashEntry[]>([])
  const loading = ref(false)
  const loaded = ref(false)

  async function load() {
    loading.value = true
    try {
      entries.value = await TrashList()
      loaded.value = true
    } finally {
      loading.value = false
    }
  }

  /** 还原: 成功后刷新对应树数据(收藏在移入时已清理, 还原不自动恢复)。 */
  async function restore(id: string) {
    const target = entries.value.find((x) => x.id === id)
    await TrashRestore(id)
    await load()
    await groupRefresh(target ? trashGroupOf(target.kind) : 'session')
  }

  /** 彻底删除单条: 成功后刷新收藏(该对象的收藏可能被后端清理)。 */
  async function purge(id: string) {
    await TrashPurge(id)
    await load()
    await useSessionStore().refreshFavorites()
  }

  /** 清空回收站。 */
  async function empty() {
    await TrashEmpty()
    await load()
    await useSessionStore().refreshFavorites()
  }

  /** 按分组刷新对应树(session 需同时刷新文件夹)。 */
  async function groupRefresh(g: 'session' | 'command' | 'macro' | 'note') {
    const s = useSessionStore()
    if (g === 'session') {
      await Promise.all([s.refreshFolders(), s.refreshSessions()])
    } else if (g === 'command') {
      await s.refreshCommands()
    } else if (g === 'macro') {
      await s.refreshMacros()
    } else {
      await s.refreshNotes()
    }
  }

  return {
    entries,
    loading,
    loaded,
    load,
    restore,
    purge,
    empty,
    groupRefresh
  }
})
