/**
 * VNC 会话参数与连接请求工具(REQ-05)。
 * 选项 JSON 存入会话 extra["vnc"], 字段与后端 backend/vncx.Options 一一对应;
 * 密码(Host/端口/密码/凭据引用)沿用会话密码字段与全局凭据, 不写入 extra["vnc"]。
 */
import {vncx} from '@/bridge/models'
import {useUiStore} from '@/stores/ui'
import {useCredentialStore} from '@/stores/credential'

export interface VncOptions {
  /** 认证方式: auto=自动探测(优先无认证, 其次 VNC 密码) | none=无认证 | vnc=VNC 密码(DES) */
  authMode: 'auto' | 'none' | 'vnc'
  /** 是否共享会话(true=不踢掉其它已连接客户端) */
  shared: boolean
  /** 只读模式(禁止键鼠与剪贴板发送) */
  readOnly: boolean
  /** 剪贴板自动同步(远端→本机) */
  clipboardSync: boolean
  /** Tight 画质等级 0-9(0=不指定, 使用服务端默认) */
  quality: number
  /** Tight 压缩等级 0-9(0=不指定) */
  compression: number
  /** 缩放模式: fit=适应窗口 | actual=100% | custom=自定义百分比 */
  scaleMode: 'fit' | 'actual' | 'custom'
  /** 自定义缩放百分比(25-400) */
  customScale: number
  /** 颜色深度: 32=32bpp 真彩 | 16=16bpp 真彩(5-6-5) */
  colorDepth: number
}

export function defaultVncOptions(): VncOptions {
  return {
    authMode: 'auto',
    shared: true,
    readOnly: false,
    clipboardSync: true,
    quality: 0,
    compression: 0,
    scaleMode: 'fit',
    customScale: 100,
    colorDepth: 32
  }
}

function clampInt(v: number, min: number, max: number, fallback: number): number {
  const n = Math.round(Number(v))
  if (!Number.isFinite(n)) return fallback
  return Math.max(min, Math.min(max, n))
}

/** 校正越界/非法枚举值, 返回新对象。 */
export function normalizeVncOptions(input?: Partial<VncOptions> | null): VncOptions {
  const o: VncOptions = {...defaultVncOptions(), ...(input || {})}
  if (o.authMode !== 'auto' && o.authMode !== 'none' && o.authMode !== 'vnc') o.authMode = 'auto'
  if (o.scaleMode !== 'fit' && o.scaleMode !== 'actual' && o.scaleMode !== 'custom') o.scaleMode = 'fit'
  o.shared = o.shared !== false
  o.readOnly = Boolean(o.readOnly)
  o.clipboardSync = o.clipboardSync !== false
  o.quality = clampInt(o.quality, 0, 9, 0)
  o.compression = clampInt(o.compression, 0, 9, 0)
  o.customScale = clampInt(o.customScale, 25, 400, 100)
  o.colorDepth = Number(o.colorDepth) === 16 ? 16 : 32
  return o
}

/** 解析会话 extra["vnc"]; 空/损坏时返回默认值。 */
export function parseVncOptions(raw?: string): VncOptions {
  const text = (raw || '').trim()
  if (!text) return defaultVncOptions()
  try {
    return normalizeVncOptions(JSON.parse(text) as Partial<VncOptions>)
  } catch {
    return defaultVncOptions()
  }
}

/** 生成写入 extra["vnc"] 的 JSON。 */
export function encodeVncOptions(input: VncOptions): string {
  return JSON.stringify(normalizeVncOptions(input))
}

/** 转成后端绑定的 Options 对象。 */
export function toWireOptions(input: VncOptions): vncx.Options {
  const n = normalizeVncOptions(input)
  return new vncx.Options({
    authMode: n.authMode,
    shared: n.shared,
    readOnly: n.readOnly,
    clipboardSync: n.clipboardSync,
    quality: n.quality,
    compression: n.compression,
    scaleMode: n.scaleMode,
    customScale: n.customScale,
    colorDepth: n.colorDepth
  })
}

export interface VncSessionLike {
  id?: string
  host?: string
  port?: number
  username?: string
  password?: string
  passwordCredentialId?: string
  extra?: Record<string, string | undefined>
}

export interface VncTargetLike {
  host?: string
  port?: number
  username?: string
  password?: string
}

/**
 * 由会话配置(或快速连接临时目标)构造 VNC 连接请求。
 * 密码解析顺序与会话编辑一致: 会话明文 > 引用凭据 > 全局默认密码凭据。
 */
export function buildVncRequest(
  s?: VncSessionLike | null,
  target?: VncTargetLike | null,
  override?: VncOptions
): vncx.ConnectRequest {
  const settings = useUiStore().settings
  const creds = useCredentialStore()
  const pwdCred = s?.passwordCredentialId ? creds.byId(s.passwordCredentialId) : undefined
  const defaultPwdCred = settings?.sshPasswordCredentialId
    ? creds.byId(settings.sshPasswordCredentialId)
    : undefined
  const password = s?.password || target?.password || pwdCred?.value || defaultPwdCred?.value || ''
  const opt = override ? normalizeVncOptions(override) : parseVncOptions(s?.extra?.['vnc'])
  return new vncx.ConnectRequest({
    host: (s?.host || target?.host || '').trim(),
    port: Number(s?.port || target?.port || 5900),
    username: s?.username || target?.username || '',
    password,
    options: toWireOptions(opt)
  })
}

export const VNC_AUTH_MODES = [
  {label: '自动探测(优先无认证)', value: 'auto'},
  {label: '无认证', value: 'none'},
  {label: 'VNC 密码(DES)', value: 'vnc'}
]

export const VNC_SCALE_MODES = [
  {label: '适应窗口', value: 'fit'},
  {label: '100%', value: 'actual'},
  {label: '自定义', value: 'custom'}
]

export const VNC_COLOR_DEPTHS = [
  {label: '32 位真彩', value: 32},
  {label: '16 位真彩(省流量)', value: 16}
]

/** 0-9 等级下拉(0 表示不指定, 使用服务端默认)。 */
export function levelOptions(max: number): {label: string; value: number}[] {
  return [
    {label: '默认', value: 0},
    ...Array.from({length: max}, (_, i) => ({label: String(i + 1), value: i + 1}))
  ]
}
