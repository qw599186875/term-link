import {defineStore} from 'pinia'
import {ref} from 'vue'
import {CredentialAdd, CredentialDelete, CredentialList, CredentialUpdate} from '@/bridge'
import {model} from '../../wailsjs/go/models'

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

  function options(type: string) {
    return items.value
      .filter((c) => c.type === type)
      .map((c) => ({label: c.name, value: c.id}))
  }

  return {items, ready, load, add, update, remove, byId, options}
})
