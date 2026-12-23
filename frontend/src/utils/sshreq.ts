// 由会话配置构建 SSH 连接请求(SSH/SFTP 共用)。
import {sshx} from '@/bridge/models'
import {resolveClientVersion} from '@/utils/fingerprint'
import {useUiStore} from '@/stores/ui'
import {useCredentialStore} from '@/stores/credential'
import {accountAt} from '@/utils/sessionAccounts'
import type {SessionAccountLike} from '@/utils/sessionAccounts'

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
  /** 空闲连接保活: 空闲时每 5 分钟执行一次 cat 命令, 避免服务器空闲断开。 */
  keepAliveIdle?: boolean
  passwordCredentialId?: string
  privateKeyCredentialId?: string
  /** SSH/SFTP 多账号列表(第一个为默认账号)。 */
  accounts?: SessionAccountLike[]
  proxySessionId?: string
  /** 多级代理链(SSH/SFTP), 从最外层到最内层。 */
  proxyChain?: string[]
  // 提权配置(SSH): sudo 覆盖终端/监控/SFTP, su 仅终端。
  elevateEnabled?: boolean
  elevateMode?: string
  elevateUser?: string
  elevatePassword?: string
  elevatePasswordCredentialId?: string
  elevateTerminal?: boolean
  elevateMonitor?: boolean
  elevateSftp?: boolean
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

/**
 * 由会话配置构建 SSH 连接请求(SSH/SFTP 共用)。
 * accountIndex 指定使用第几个账号(默认 0=默认账号); 旧会话无 accounts 时回退顶层单账号字段。
 */
export function buildSSHRequest(s?: SessionConfig | null, accountIndex = 0): sshx.ConnectRequest {
  const keepAlive = resolveKeepAlive(s)
  const ui = useUiStore()
  const settings = ui.settings
  const creds = useCredentialStore()
  const acc = accountAt(s, accountIndex)
  const authMethod = acc.authMethod || s?.authMethod || settings?.sshDefaultAuthMethod || 'password'
  const username = acc.username ?? s?.username ?? ''

  // 解析顺序: 账号明文 > 账号引用的全局凭据 > 全局设置中的默认凭据。
  const pwdCred = acc.passwordCredentialId ? creds.byId(acc.passwordCredentialId) : undefined
  const keyCred = acc.privateKeyCredentialId ? creds.byId(acc.privateKeyCredentialId) : undefined
  const defaultPwdCred = settings?.sshPasswordCredentialId
    ? creds.byId(settings.sshPasswordCredentialId)
    : undefined
  const defaultKeyCred = settings?.sshPrivateKeyCredentialId
    ? creds.byId(settings.sshPrivateKeyCredentialId)
    : undefined

  const password = authMethod === 'password'
    ? (acc.password || pwdCred?.value || defaultPwdCred?.value || '')
    : ''
  const privateKey = authMethod === 'publickey'
    ? (acc.privateKey || keyCred?.value || defaultKeyCred?.value || '')
    : ''
  const passphrase = authMethod === 'publickey'
    ? (acc.passphrase || keyCred?.passphrase || defaultKeyCred?.passphrase || '')
    : ''

  // 提权密码: 会话明文 > 会话引用的密码凭据 > 全局默认密码凭据(用户选择全局密码时的兜底)。
  const elevateEnabled = Boolean(s?.elevateEnabled)
  const elevateCred = s?.elevatePasswordCredentialId
    ? creds.byId(s.elevatePasswordCredentialId)
    : undefined
  const elevatePassword = s?.elevatePassword || elevateCred?.value || defaultPwdCred?.value || ''

  return new sshx.ConnectRequest({
    host: s?.host || '',
    port: Number(s?.port || 22),
    username,
    authMethod,
    password,
    privateKey,
    passphrase,
    timeoutSecs: 15,
    keepAliveSecs: keepAlive.secs,
    keepAliveMethod: keepAlive.method,
    keepAliveIdle: Boolean(s?.keepAliveIdle),
    // 主机密钥校验跟随全局设置(默认关闭): 关闭时不弹指纹确认, 也不读写 known_hosts。
    verifyHostKey: settings?.verifySshHostKey === true,
    clientVersion: resolveClientVersion(settings),
    proxySessionId: s?.proxySessionId || '',
    proxyChain: s?.proxyChain || [],
    elevateEnabled,
    // 默认推荐 su: 普通用户通常不在 sudoers 中, 已保存的 sudo 配置保持不变。
    elevateMode: elevateEnabled ? (s?.elevateMode || 'su') : '',
    elevateUser: s?.elevateUser || '',
    elevatePassword: elevateEnabled ? elevatePassword : '',
    elevateTerminal: elevateEnabled && s?.elevateTerminal !== false,
    elevateMonitor: elevateEnabled && Boolean(s?.elevateMonitor),
    elevateSftp: elevateEnabled && Boolean(s?.elevateSftp)
  })
}
