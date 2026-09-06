import {defineStore} from 'pinia'
import {ref} from 'vue'
import {CryptoLock, CryptoRemember, CryptoStatus, CryptoUnlock} from '@/bridge'
import {app} from '../../wailsjs/go/models'

type CryptoStatusResult = app.CryptoStatusResult

/** 主密码状态(有主密码 + 已解锁), 供锁屏门与菜单动作使用。 */
export const useCryptoStore = defineStore('crypto', () => {
  const status = ref<CryptoStatusResult>({hasMaster: false, isUnlocked: true})
  const ready = ref(false)

  async function refresh() {
    try {
      status.value = await CryptoStatus()
      ready.value = true
    } catch {
      /* 服务未就绪时忽略 */
    }
  }

  async function unlock(password: string, remember = false) {
    await CryptoUnlock(password)
    if (remember) {
      try {
        await CryptoRemember(password)
      } catch {
        /* 记住失败不阻断解锁 */
      }
    }
    await refresh()
  }

  async function lock() {
    await CryptoLock()
    await refresh()
  }

  return {status, ready, refresh, unlock, lock}
})
