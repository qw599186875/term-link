// 主机密钥信任流程: 统一「展示指纹 → 用户确认 → 写入 known_hosts → 重试连接」的交互。
// 三处连接入口(TerminalView / SessionTree 独立 SFTP)共用本 composable, 避免各自复制状态机。
import {ref} from 'vue'
import {useMessage} from 'naive-ui'
import {SshPendingHostKey, SshTrustHostKey} from '@/bridge'

/** 待确认的主机密钥(弹窗展示字段)。 */
export interface HostKeyPrompt {
  /** 发起拨号的连接 id; 信任时后端据此取回缓存的服务端公钥。 */
  connectionId: string
  host: string
  fingerprint: string
  keyType: string
  /** true: 指纹与 known_hosts 记录不一致, 仅提示不允许信任。 */
  changed: boolean
}

export function useHostKeyTrust() {
  const message = useMessage()
  const visible = ref(false)
  const busy = ref(false)
  const state = ref<HostKeyPrompt | null>(null)
  /** 信任成功后的重试动作(由调用方提供, 例如重新拨号/重新打开 SFTP 会话)。 */
  let retryFn: (() => void) | null = null

  function open(p: HostKeyPrompt, onTrusted?: () => void) {
    state.value = p
    retryFn = onTrusted || null
    visible.value = true
  }

  /**
   * 用 ssh-status 事件负载直接打开(终端拨号失败时事件已带指纹)。
   * 返回 false 表示该失败与主机密钥无关, 调用方按普通连接错误处理。
   */
  function openFromPayload(
    payload: {
      connectionId: string
      hostKeyHost?: string
      hostKeyFingerprint?: string
      hostKeyType?: string
      hostKeyChanged?: boolean
    },
    onTrusted?: () => void
  ): boolean {
    if (!payload.hostKeyFingerprint) return false
    open(
      {
        connectionId: payload.connectionId,
        host: payload.hostKeyHost || '',
        fingerprint: payload.hostKeyFingerprint,
        keyType: payload.hostKeyType || '',
        changed: !!payload.hostKeyChanged
      },
      onTrusted
    )
    return true
  }

  /**
   * 调用直接返回错误(如独立 SFTP 建连)时, 向后端查询该连接是否有待确认密钥。
   * 返回 false 表示不存在待确认项(普通网络/认证错误)。
   */
  async function openPending(connectionId: string, onTrusted?: () => void): Promise<boolean> {
    try {
      const info = await SshPendingHostKey(connectionId)
      if (!info?.fingerprint) return false
      open(
        {
          connectionId,
          host: info.host || '',
          fingerprint: info.fingerprint,
          keyType: info.keyType || '',
          changed: !!info.changed
        },
        onTrusted
      )
      return true
    } catch {
      return false
    }
  }

  function close() {
    visible.value = false
    state.value = null
    retryFn = null
  }

  /** 信任缓存的密钥并重试: 后端只接受它自己缓存的公钥, 前端不传密钥内容。 */
  async function trust() {
    const s = state.value
    if (!s || busy.value) return
    if (s.changed) {
      message.error('主机密钥已变更, 不允许一键信任')
      return
    }
    busy.value = true
    try {
      await SshTrustHostKey(s.connectionId)
      const cb = retryFn
      close()
      message.success('已信任该主机密钥, 正在重新连接…')
      cb?.()
    } catch (e) {
      message.error(`信任主机密钥失败: ${String(e)}`)
    } finally {
      busy.value = false
    }
  }

  return {visible, busy, state, open, openFromPayload, openPending, trust, close}
}
