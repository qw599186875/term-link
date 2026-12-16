// 数据工作台(数据库/NoSQL/MQ)连接请求构造辅助。
// 会话实际连接由后端按 sessionID 解析凭据; 本文件仅用于编辑页「测试连接」草稿。
import {model} from '@/bridge/models'
import {useCredentialStore} from '@/stores/credential'
import {compactStringMap, type StringMap} from '@/utils/dataProtocols'

export interface DataSessionLike {
  protocol?: string
  host?: string
  port?: number
  username?: string
  password?: string
  passwordCredentialId?: string
  extra?: StringMap
  extraSecrets?: StringMap
}

/** 解析数据库/MQ 连接密码: 会话明文 > 引用的全局密码凭据 > 空。 */
export function resolveDataPassword(s: DataSessionLike): string {
  if (s.password) return s.password
  if (s.passwordCredentialId) {
    const cred = useCredentialStore().byId(s.passwordCredentialId)
    if (cred?.value) return cred.value
  }
  return ''
}

/**
 * 由会话草稿构造数据库测试连接请求。
 * 说明: 编辑弹窗中选择「全局密码」时 buildSession 不写入明文密码, 这里按凭据引用解析。
 */
export function buildSqlConnectDraft(s: DataSessionLike): model.SqlConnectRequest {
  return new model.SqlConnectRequest({
    protocol: s.protocol || '',
    host: s.host || '',
    port: Number(s.port || 0),
    username: s.username || '',
    password: resolveDataPassword(s),
    extra: compactStringMap(s.extra),
    extraSecrets: compactStringMap(s.extraSecrets)
  })
}

/** 由会话草稿构造 NoSQL 测试连接请求。 */
export function buildNosqlConnectDraft(s: DataSessionLike): model.NosqlConnectRequest {
  return new model.NosqlConnectRequest({
    protocol: s.protocol || '',
    host: s.host || '',
    port: Number(s.port || 0),
    username: s.username || '',
    password: resolveDataPassword(s),
    extra: compactStringMap(s.extra),
    extraSecrets: compactStringMap(s.extraSecrets)
  })
}

/** 由会话草稿构造消息队列(MQ)测试连接请求。 */
export function buildMqConnectDraft(s: DataSessionLike): model.MqConnectRequest {
  return new model.MqConnectRequest({
    protocol: s.protocol || '',
    host: s.host || '',
    port: Number(s.port || 0),
    username: s.username || '',
    password: resolveDataPassword(s),
    extra: compactStringMap(s.extra),
    extraSecrets: compactStringMap(s.extraSecrets)
  })
}
