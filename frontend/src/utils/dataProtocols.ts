// 数据库 / NoSQL / 消息队列协议的公共元数据与表单辅助。
// 会话编辑弹窗、工作台、请求构造共用, 避免在组件内散落协议判断。

export type DataFamily = 'sql' | 'nosql' | 'mq'

const SQL_PROTOCOLS = ['mysql', 'postgresql', 'sqlserver', 'oracle']
const NOSQL_PROTOCOLS = ['redis', 'mongodb', 'elasticsearch']

/** 协议所属数据工作台族; 非数据协议返回空串。 */
export function dataFamilyOf(protocol: string): DataFamily | '' {
  if (SQL_PROTOCOLS.includes(protocol)) return 'sql'
  if (NOSQL_PROTOCOLS.includes(protocol)) return 'nosql'
  return ''
}

/** 扩展属性键值行; secret=true 写入 session.extraSecrets(加密存储)。 */
export interface PropRow {
  key: string
  value: string
  secret: boolean
}

/** SQL 协议表单字段(存入 SessionEditDialog 的 form)。 */
export interface SqlFormFields {
  protocol: string
  sqlDatabase: string
  sqlSchema: string
  sqlCharset: string
  sqlTlsMode: string
  sqlSslMode: string
  sqlAppName: string
  sqlInstance: string
  sqlEncrypt: string
  sqlTrustCert: boolean
  sqlConnectType: string
  sqlServiceName: string
  sqlSid: string
  sqlSsl: boolean
}

/** NoSQL 协议表单字段(存入 SessionEditDialog 的 form)。 */
export interface NosqlFormFields {
  protocol: string
  nosqlTimeout: number
  redisDB: number
  redisTLS: boolean
  redisInsecureTLS: boolean
  redisClientName: string
  redisScanCount: number
  mongoAuthSource: string
  mongoReplicaSet: string
  mongoReadPreference: string
  mongoAuthMechanism: string
  mongoDirectConnection: boolean
  mongoTLS: boolean
  mongoSrv: boolean
  esScheme: string
  esPathPrefix: string
  esInsecureTLS: boolean
}

/** SQL 各协议由表单管理的 Extra 键。 */
export const SQL_MANAGED_KEYS: Record<string, string[]> = {
  mysql: ['database', 'charset', 'tlsMode'],
  postgresql: ['database', 'schema', 'sslmode', 'applicationName'],
  sqlserver: ['database', 'schema', 'instance', 'encrypt', 'trustServerCertificate'],
  oracle: ['connectType', 'serviceName', 'sid', 'schema', 'ssl']
}

/** NoSQL 各协议由表单管理的 Extra 键。 */
export const NOSQL_MANAGED_KEYS: Record<string, string[]> = {
  redis: ['db', 'tls', 'insecureSkipTLS', 'clientName', 'scanCount', 'timeoutSecs'],
  mongodb: ['authSource', 'replicaSet', 'readPreference', 'authMechanism', 'directConnection', 'tls', 'srv', 'timeoutSecs'],
  elasticsearch: ['scheme', 'pathPrefix', 'insecureSkipTLS', 'timeoutSecs']
}

const ALL_DATA_MANAGED_KEYS = new Set<string>([
  ...SQL_MANAGED_KEYS.mysql,
  ...SQL_MANAGED_KEYS.postgresql,
  ...SQL_MANAGED_KEYS.sqlserver,
  ...SQL_MANAGED_KEYS.oracle,
  ...NOSQL_MANAGED_KEYS.redis,
  ...NOSQL_MANAGED_KEYS.mongodb,
  ...NOSQL_MANAGED_KEYS.elasticsearch,
  'props'
])

/** 重置 SQL 表单默认值。 */
export function resetSqlFields(target: SqlFormFields) {
  target.sqlDatabase = ''
  target.sqlSchema = ''
  target.sqlCharset = 'utf8mb4'
  target.sqlTlsMode = 'prefer'
  target.sqlSslMode = 'prefer'
  target.sqlAppName = ''
  target.sqlInstance = ''
  target.sqlEncrypt = 'disable'
  target.sqlTrustCert = true
  target.sqlConnectType = 'service'
  target.sqlServiceName = ''
  target.sqlSid = ''
  target.sqlSsl = false
}

/** 可空字符串映射(兼容 Wails 生成的 {[k: string]?: string} 模型字段)。 */
export type StringMap = Record<string, string | undefined>

/** 过滤 undefined 值并复制为 Record<string, string>。 */
export function compactStringMap(src?: StringMap): Record<string, string> | undefined {
  if (!src) return undefined
  const out: Record<string, string> = {}
  for (const [k, v] of Object.entries(src)) {
    if (v !== undefined) out[k] = v
  }
  return out
}

/** 从会话 Extra 读取 SQL 表单字段。 */
export function loadSqlFields(target: SqlFormFields, protocol: string, extra?: StringMap) {
  const e = extra || {}
  target.sqlDatabase = e.database || ''
  target.sqlSchema = e.schema || ''
  target.sqlCharset = e.charset || 'utf8mb4'
  target.sqlTlsMode = e.tlsMode || 'prefer'
  target.sqlSslMode = e.sslmode || 'prefer'
  target.sqlAppName = e.applicationName || ''
  target.sqlInstance = e.instance || ''
  target.sqlEncrypt = e.encrypt || 'disable'
  target.sqlTrustCert = e.trustServerCertificate !== 'false'
  target.sqlConnectType = e.connectType === 'sid' ? 'sid' : 'service'
  target.sqlServiceName = e.serviceName || ''
  target.sqlSid = e.sid || ''
  target.sqlSsl = e.ssl === 'true' || e.ssl === 'enable'
  if (protocol === '') resetSqlFields(target)
}

/** 保留会话 Extra 中不属于 SQL 受管键的其他键(编辑时不丢失)。 */
export function preserveUnknownExtra(extra?: StringMap): Record<string, string> {
  const out: Record<string, string> = {}
  if (!extra) return out
  for (const [k, v] of Object.entries(extra)) {
    if (!ALL_DATA_MANAGED_KEYS.has(k) && v !== undefined) out[k] = v
  }
  return out
}

/** 解析 props JSON 与 extraSecrets 为键值行列表。 */
export function parsePropRows(extra?: StringMap, secrets?: StringMap): PropRow[] {
  const rows: PropRow[] = []
  const raw = extra?.props
  if (raw) {
    try {
      const obj = JSON.parse(raw)
      if (obj && typeof obj === 'object' && !Array.isArray(obj)) {
        for (const [k, v] of Object.entries(obj)) {
          rows.push({
            key: k,
            value: typeof v === 'string' ? v : (v === null || v === undefined ? '' : JSON.stringify(v)),
            secret: false
          })
        }
      }
    } catch {
      // 非法历史 props 忽略, 不阻塞会话编辑
    }
  }
  for (const [k, v] of Object.entries(secrets || {})) {
    rows.push({key: k, value: v || '', secret: true})
  }
  return rows
}

/** 将键值行列表拆为 props JSON 与 extraSecrets(含键名/重复校验)。 */
export function buildPropPayload(rows: PropRow[]): {props?: string; secrets?: Record<string, string>; error?: string} {
  const props: Record<string, string> = {}
  const secrets: Record<string, string> = {}
  const seen = new Set<string>()
  for (const r of rows) {
    const key = (r.key || '').trim()
    if (!key) {
      if ((r.value || '').trim() !== '') return {error: '扩展属性存在空键名, 请填写键名或删除该行'}
      continue
    }
    const marker = (r.secret ? 'secret:' : 'prop:') + key
    if (seen.has(marker)) return {error: `扩展属性键名重复: ${key}`}
    seen.add(marker)
    if (r.secret) secrets[key] = r.value || ''
    else props[key] = r.value || ''
  }
  const out: {props?: string; secrets?: Record<string, string>; error?: string} = {}
  if (Object.keys(props).length) out.props = JSON.stringify(props)
  if (Object.keys(secrets).length) out.secrets = secrets
  return out
}

/** 生成 SQL 协议受管 Extra(不含高级 props 与保留键)。 */
export function buildSqlManagedExtra(form: SqlFormFields): Record<string, string> {
  const out: Record<string, string> = {}
  const put = (k: string, v: string) => {
    if (v !== '') out[k] = v
  }
  switch (form.protocol) {
    case 'mysql':
      put('database', form.sqlDatabase.trim())
      put('charset', form.sqlCharset.trim())
      put('tlsMode', form.sqlTlsMode)
      break
    case 'postgresql':
      put('database', form.sqlDatabase.trim())
      put('schema', form.sqlSchema.trim())
      put('sslmode', form.sqlSslMode)
      put('applicationName', form.sqlAppName.trim())
      break
    case 'sqlserver':
      put('database', form.sqlDatabase.trim())
      put('schema', form.sqlSchema.trim())
      put('instance', form.sqlInstance.trim())
      put('encrypt', form.sqlEncrypt)
      out['trustServerCertificate'] = form.sqlTrustCert ? 'true' : 'false'
      break
    case 'oracle':
      out['connectType'] = form.sqlConnectType === 'sid' ? 'sid' : 'service'
      if (form.sqlConnectType === 'sid') put('sid', form.sqlSid.trim())
      else put('serviceName', form.sqlServiceName.trim())
      put('schema', form.sqlSchema.trim())
      out['ssl'] = form.sqlSsl ? 'true' : 'false'
      break
  }
  return out
}

/** 校验 SQL 草稿必填项; 返回空串表示通过。 */
export function validateSqlDraft(form: SqlFormFields): string {
  if (!form.protocol) return '请选择数据库类型'
  if (form.protocol === 'oracle') {
    if (form.sqlConnectType === 'sid' && !form.sqlSid.trim()) return 'Oracle 使用 SID 连接时必须填写 SID'
    if (form.sqlConnectType === 'service' && !form.sqlServiceName.trim()) return 'Oracle 使用服务名连接时必须填写服务名'
  }
  return ''
}

/* ---------------- NoSQL 表单辅助 ---------------- */

function extraBool(v?: string): boolean {
  const s = (v || '').toLowerCase()
  return s === 'true' || s === '1' || s === 'yes' || s === 'enable'
}

/** 重置 NoSQL 表单默认值(不修改 protocol)。 */
export function resetNosqlFields(target: NosqlFormFields) {
  target.nosqlTimeout = 10
  target.redisDB = 0
  target.redisTLS = false
  target.redisInsecureTLS = false
  target.redisClientName = ''
  target.redisScanCount = 200
  target.mongoAuthSource = ''
  target.mongoReplicaSet = ''
  target.mongoReadPreference = 'primary'
  target.mongoAuthMechanism = ''
  target.mongoDirectConnection = false
  target.mongoTLS = false
  target.mongoSrv = false
  target.esScheme = 'http'
  target.esPathPrefix = ''
  target.esInsecureTLS = false
}

/** 从会话 Extra 读取 NoSQL 表单字段。 */
export function loadNosqlFields(target: NosqlFormFields, protocol: string, extra?: StringMap) {
  resetNosqlFields(target)
  if (!protocol) return
  const e = extra || {}
  const timeout = Number(e.timeoutSecs)
  target.nosqlTimeout = Number.isFinite(timeout) && timeout > 0 ? timeout : 10
  const dbNum = Number(e.db)
  target.redisDB = e.db !== undefined && e.db !== '' && Number.isFinite(dbNum) && dbNum >= 0 ? Math.trunc(dbNum) : 0
  target.redisTLS = extraBool(e.tls)
  target.redisInsecureTLS = extraBool(e.insecureSkipTLS)
  target.redisClientName = e.clientName || ''
  const scan = Number(e.scanCount)
  target.redisScanCount = Number.isFinite(scan) && scan > 0 ? Math.trunc(scan) : 200
  target.mongoAuthSource = e.authSource || ''
  target.mongoReplicaSet = e.replicaSet || ''
  target.mongoReadPreference = e.readPreference || 'primary'
  target.mongoAuthMechanism = e.authMechanism || ''
  target.mongoDirectConnection = extraBool(e.directConnection)
  target.mongoTLS = extraBool(e.tls)
  target.mongoSrv = extraBool(e.srv)
  target.esScheme = e.scheme === 'https' ? 'https' : 'http'
  target.esPathPrefix = e.pathPrefix || ''
  target.esInsecureTLS = extraBool(e.insecureSkipTLS)
}

/** 生成 NoSQL 协议受管 Extra(不含高级 props 与保留键)。 */
export function buildNosqlManagedExtra(form: NosqlFormFields): Record<string, string> {
  const out: Record<string, string> = {}
  const put = (k: string, v: string) => {
    if (v !== '') out[k] = v
  }
  if (Number.isFinite(form.nosqlTimeout) && form.nosqlTimeout > 0) {
    out['timeoutSecs'] = String(Math.min(300, Math.trunc(form.nosqlTimeout)))
  }
  switch (form.protocol) {
    case 'redis':
      out['db'] = String(Math.max(0, Math.trunc(Number(form.redisDB) || 0)))
      out['tls'] = form.redisTLS ? 'true' : 'false'
      out['insecureSkipTLS'] = form.redisInsecureTLS ? 'true' : 'false'
      put('clientName', form.redisClientName.trim())
      out['scanCount'] = String(Math.min(5000, Math.max(10, Math.trunc(Number(form.redisScanCount) || 200))))
      break
    case 'mongodb':
      put('authSource', form.mongoAuthSource.trim())
      put('replicaSet', form.mongoReplicaSet.trim())
      put('readPreference', form.mongoReadPreference)
      put('authMechanism', form.mongoAuthMechanism)
      out['directConnection'] = form.mongoDirectConnection ? 'true' : 'false'
      out['tls'] = form.mongoTLS ? 'true' : 'false'
      out['srv'] = form.mongoSrv ? 'true' : 'false'
      break
    case 'elasticsearch':
      out['scheme'] = form.esScheme === 'https' ? 'https' : 'http'
      put('pathPrefix', form.esPathPrefix.trim())
      out['insecureSkipTLS'] = form.esInsecureTLS ? 'true' : 'false'
      break
  }
  return out
}

/** 校验 NoSQL 草稿字段; 返回空串表示通过。 */
export function validateNosqlDraft(form: NosqlFormFields): string {
  if (!form.protocol) return '请选择 NoSQL 类型'
  const timeout = Number(form.nosqlTimeout)
  if (!Number.isFinite(timeout) || timeout < 1 || timeout > 300) return '连接超时需在 1-300 秒之间'
  if (form.protocol === 'redis') {
    const db = Number(form.redisDB)
    if (!Number.isInteger(db) || db < 0) return 'Redis DB 编号必须为非负整数'
    const scan = Number(form.redisScanCount)
    if (!Number.isInteger(scan) || scan < 10 || scan > 5000) return 'Redis SCAN 数量需在 10-5000 之间'
  }
  if (form.protocol === 'elasticsearch' && form.esPathPrefix.trim() && !form.esPathPrefix.trim().startsWith('/')) {
    return 'Elasticsearch 路径前缀需以 / 开头(或留空)'
  }
  return ''
}
