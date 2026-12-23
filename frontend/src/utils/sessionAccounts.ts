// SSH/SFTP 多账号工具: 账号数组解析、默认账号取用与「修改某账号并同步顶层默认镜像」。
// 数据约定: SessionConfig.accounts 第一个为默认账号; 顶层 username/authMethod/password/privateKey 等字段
// 始终是 accounts[0] 的镜像(兼容旧数据与后端只读顶层字段的链路); 密码与私钥分字段保存, 切换认证方式不丢数据。

/** 单个 SSH/SFTP 登录账号(表单/临时目标通用结构)。 */
export interface SessionAccountLike {
  username?: string
  authMethod?: string
  /** 密码(手动输入时保存; 引用全局凭据时为空) */
  password?: string
  /** 私钥 PEM 文本或文件路径(手动填写时保存; 引用全局凭据时为空) */
  privateKey?: string
  /** 私钥口令 */
  passphrase?: string
  /** 全局密码凭据引用 */
  passwordCredentialId?: string
  /** 全局私钥凭据引用 */
  privateKeyCredentialId?: string
}

/** 带账号列表的会话配置最小结构(同时包含旧顶层单账号字段)。 */
export interface SessionWithAccounts extends SessionAccountLike {
  accounts?: SessionAccountLike[]
}

/** 由旧顶层字段合成单账号(无任何账号数据时返回 null)。 */
function legacyAccount(s: SessionWithAccounts | null | undefined): SessionAccountLike | null {
  if (!s) return null
  const hasAny = Boolean(
    s.username || s.authMethod || s.password || s.privateKey || s.passphrase
    || s.passwordCredentialId || s.privateKeyCredentialId
  )
  if (!hasAny) return null
  return {
    username: s.username || '',
    authMethod: s.authMethod || '',
    password: s.password || '',
    privateKey: s.privateKey || '',
    passphrase: s.passphrase || '',
    passwordCredentialId: s.passwordCredentialId || '',
    privateKeyCredentialId: s.privateKeyCredentialId || ''
  }
}

/**
 * 读取会话的账号列表: 优先 accounts 数组; 旧数据(无 accounts)回退顶层字段合成默认账号。
 * 返回浅拷贝数组, 避免调用方误改 store 内部对象。
 */
export function accountsOf(s: SessionWithAccounts | null | undefined): SessionAccountLike[] {
  if (!s) return []
  if (s.accounts && s.accounts.length) return s.accounts.map((a) => ({...a}))
  const legacy = legacyAccount(s)
  return legacy ? [legacy] : []
}

/** 取指定下标账号(越界回退默认账号; 无账号数据时回退顶层字段空壳)。 */
export function accountAt(s: SessionWithAccounts | null | undefined, index = 0): SessionAccountLike {
  const list = accountsOf(s)
  if (list.length) {
    const i = Math.max(0, Math.min(index, list.length - 1))
    return list[i] || list[0]
  }
  return {
    username: s?.username || '',
    authMethod: s?.authMethod || '',
    password: s?.password || '',
    privateKey: s?.privateKey || '',
    passphrase: s?.passphrase || '',
    passwordCredentialId: s?.passwordCredentialId || '',
    privateKeyCredentialId: s?.privateKeyCredentialId || ''
  }
}

/**
 * 修改指定账号并同步顶层默认账号镜像(纯函数, 返回新对象, 不修改入参)。
 * 用于连接时补录/保存密码、认证失败后写回密码等场景: 保留其它账号数据与该账号原私钥字段。
 */
export function withAccountPatch<T extends SessionWithAccounts>(
  s: T, index: number, patch: Partial<SessionAccountLike>
): T {
  const list = accountsOf(s)
  if (!list.length) {
    list.push({
      username: s.username || '', authMethod: s.authMethod || '',
      password: s.password || '', privateKey: s.privateKey || '', passphrase: s.passphrase || '',
      passwordCredentialId: s.passwordCredentialId || '', privateKeyCredentialId: s.privateKeyCredentialId || ''
    })
  }
  const i = Math.max(0, Math.min(index, list.length - 1))
  list[i] = {...list[i], ...patch}
  const def = list[0]
  return {
    ...s,
    accounts: list,
    username: def.username || '',
    authMethod: def.authMethod || '',
    password: def.password || '',
    privateKey: def.privateKey || '',
    passphrase: def.passphrase || '',
    passwordCredentialId: def.passwordCredentialId || '',
    privateKeyCredentialId: def.privateKeyCredentialId || ''
  }
}
