import {defineStore} from 'pinia'
import {ref} from 'vue'
import {CredentialAdd, CredentialDelete, CredentialList, CredentialReorder, CredentialUpdate} from '@/bridge'
import {model} from '@/bridge/models'

type Credential = model.Credential

/** 全局凭据库: 会话编辑与管理弹窗共用, 值为后端解密后的明文(仅在解锁态)。 */
export const useCredentialStore = defineStore('credential', () => {
  const items = ref<Credential[]>([])
  const ready = ref(false)

  async function load() {
    items.value = (await CredentialList()) ?? []
    ready.value = true
  }

  async function add(c: Credential) {
    await CredentialAdd(c)
    await load()
  }

  async function update(c: Credential) {
    await CredentialUpdate(c)
    await load()
  }

  async function remove(id: string) {
    await CredentialDelete(id)
    await load()
  }

  function byId(id: string): Credential | undefined {
    return items.value.find((c) => c.id === id)
  }

  /** 按给定 id 顺序重排凭据: 先乐观更新本地顺序再落盘, 失败时重新加载恢复。 */
  async function reorder(ids: string[]) {
    const byIdMap = new Map(items.value.map((c) => [c.id, c]))
    const ordered: Credential[] = []
    const added = new Set<string>()
    for (const id of ids) {
      const c = byIdMap.get(id)
      if (c && !added.has(id)) {
        added.add(id)
        ordered.push(c)
      }
    }
    const rest = items.value.filter((c) => !added.has(c.id))
    items.value = [...ordered, ...rest]
    try {
      await CredentialReorder(ids)
    } catch (e) {
      await load().catch(() => undefined)
      throw e
    }
  }

  function options(type: string) {
    return items.value
      .filter((c) => c.type === type)
      .map((c) => ({label: c.name, value: c.id}))
  }

  return {items, ready, load, add, update, remove, byId, reorder, options}
})
