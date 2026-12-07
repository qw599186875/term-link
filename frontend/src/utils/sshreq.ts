// 由会话配置构建 SSH 连接请求(SSH/SFTP 共用)。
import {sshx} from '../../wailsjs/go/models'
import {resolveClientVersion} from '@/utils/fingerprint'
import {useUiStore} from '@/stores/ui'
import {useCredentialStore} from '@/stores/credential'

type SessionConfig = {
  id: string
  host?: string
  port?: number
  username?: string
  password?: string
  authMethod?: string
  privateKey?: string
  passphrase?: string
  keepAliveInterval?: number
  keepAliveMode?: string
  keepAliveMethod?: string
  passwordCredentialId?: string
  privateKeyCredentialId?: string
  proxySessionId?: string
}

const DEFAULT_KEEP_ALIVE_SECS = 30
const DEFAULT_KEEP_ALIVE_METHOD = 'transport'

/** 最终保活参数: 会话模式优先, inherit 时跟随全局开关/间隔/方式, off 时 0 表示关闭。 */
export function resolveKeepAlive(s?: SessionConfig | null): {secs: number; method: string} {
  const settings = useUiStore().settings
  const globalEnabled = settings?.keepAliveEnabled !== false
  const globalSecs = Number(settings?.keepAliveSecs || DEFAULT_KEEP_ALIVE_SECS)
  const globalMethod = settings?.keepAliveMethod || DEFAULT_KEEP_ALIVE_METHOD
  const method = s?.keepAliveMethod || globalMethod

  if (s?.keepAliveMode === 'off') return {secs: 0, method}
  // 自定义模式由会话显式启用, 不受全局开关影响。
  if (s?.keepAliveMode === 'custom') {
    return {secs: Number(s?.keepAliveInterval || DEFAULT_KEEP_ALIVE_SECS), method}
  }
  if (!globalEnabled) return {secs: 0, method}
  return {secs: globalSecs, method}
}

export function buildSSHRequest(s?: SessionConfig | null): sshx.ConnectRequest {
  const keepAlive = resolveKeepAlive(s)
  const creds = useCredentialStore()
  // 会话自身填写的凭据优先, 未填时才回退到全局凭据引用。
  const pwdCred = s?.passwordCredentialId ? creds.byId(s.passwordCredentialId) : undefined
  const keyCred = s?.privateKeyCredentialId ? creds.byId(s.privateKeyCredentialId) : undefined
  return new sshx.ConnectRequest({
    host: s?.host || '',
    port: Number(s?.port || 22),
    username: s?.username || '',
    authMethod: s?.authMethod || 'password',
    password: s?.password || pwdCred?.value || '',
    privateKey: s?.privateKey || keyCred?.value || '',
    passphrase: s?.passphrase || keyCred?.passphrase || '',
    timeoutSecs: 15,
    keepAliveSecs: keepAlive.secs,
    keepAliveMethod: keepAlive.method,
    clientVersion: resolveClientVersion(useUiStore().settings),
    proxySessionId: s?.proxySessionId || ''
  })
}
