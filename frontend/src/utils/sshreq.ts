// 由会话配置构建 SSH 连接请求(SSH/SFTP 共用)。
import {sshx} from '../../wailsjs/go/models'
import {resolveClientVersion} from '@/utils/fingerprint'
import {useUiStore} from '@/stores/ui'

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
  proxySessionId?: string
}

export function buildSSHRequest(s?: SessionConfig | null): sshx.ConnectRequest {
  return new sshx.ConnectRequest({
    host: s?.host || '',
    port: Number(s?.port || 22),
    username: s?.username || '',
    authMethod: s?.authMethod || 'password',
    password: s?.password || '',
    privateKey: s?.privateKey || '',
    passphrase: s?.passphrase || '',
    timeoutSecs: 15,
    keepAliveSecs: Number(s?.keepAliveInterval || 30),
    clientVersion: resolveClientVersion(useUiStore().settings),
    proxySessionId: s?.proxySessionId || ''
  })
}
