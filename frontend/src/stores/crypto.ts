import {defineStore} from 'pinia'
import {ref} from 'vue'
import {CryptoLock, CryptoRemember, CryptoSetPolicy, CryptoStatus, CryptoUnlock} from '@/bridge'
import {app} from '../../wailsjs/go/models'

type CryptoStatusResult = app.CryptoStatusResult

/** 主密码提示策略: 每次启动 / 每次开机首次 */
export type PasswordPolicy = 'every-launch' | 'every-boot'

/** 主密码状态(有主密码 + 已解锁 + 当前策略), 供锁屏门与菜单动作使用。 */
export const useCryptoStore = defineStore('crypto', () => {
  const status = ref<CryptoStatusResult>({hasMaster: false, isUnlocked: true})
  const policy = ref<PasswordPolicy>('every-launch')
  const ready = ref(false)

  async function refresh() {
    try {
      status.value = await CryptoStatus()
      ready.value = true
    } catch {
      /* 服务未就绪时忽略 */
    }
  }

  /** 解锁后记住主密码; policy='every-boot' 时仅本次开机内自动解锁。 */
  async function unlock(password: string, remember = false, policyValue: PasswordPolicy = 'every-launch') {
    await CryptoUnlock(password)
    if (remember) {
      try {
        await CryptoRemember(password, policyValue)
        policy.value = policyValue
      } catch {
        /* 记住失败不阻断解锁 */
      }
    } else {
      policy.value = policyValue
    }
    await refresh()
  }

  /** 仅更新策略(不改变当前记住状态), 用于设置对话框。 */
  async function setPolicy(value: PasswordPolicy) {
    policy.value = value
    try {
      await CryptoSetPolicy(value)
    } catch {
      /* 持久化失败保留内存值 */
    }
  }

  async function lock() {
    await CryptoLock()
    await refresh()
  }

  return {status, policy, ready, refresh, unlock, lock, setPolicy}
})