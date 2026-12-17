/**
 * RDP 会话参数工具(REQ-06)。
 * 字段与后端 backend/rdpx.Options 的 JSON tag 一一对应, 整体以 JSON 存入会话 extra["rdp"];
 * 网关密码不进 extra, 仅存 extraSecrets["rdpGatewayPassword"](加解密同密码字段)并在内存中传递。
 */

export interface RdpOptions {
  /** 登录域(写入 .rdp domain:s 与 cmdkey 用户名前缀) */
  domain: string
  // 显示
  screenMode: number
  desktopWidth: number
  desktopHeight: number
  useMultimon: boolean
  sessionBpp: number
  smartSizing: boolean
  dynamicResolution: boolean
  // 本地资源
  redirectClipboard: boolean
  redirectPrinters: boolean
  driveStoreDirect: string
  audioMode: number
  audioCaptureMode: number
  // 体验
  autoReconnection: boolean
  bitmapCachePersist: boolean
  disableWallpaper: boolean
  allowFontSmoothing: boolean
  allowDesktopComp: boolean
  disableWindowDrag: boolean
  disableMenuAnims: boolean
  disableThemes: boolean
  // 网关(RD 网关)
  gatewayHostname: string
  gatewayUsage: number
  gatewayCredSource: number
  gatewayUsername: string
  /** 仅内存/extraSecrets, 不写入 extra["rdp"] */
  gatewayPassword: string
  // 高级
  administrativeSession: boolean
  alternateShell: string
  shellWorkingDir: string
  enableCredssp: boolean
  authLevel: number
}

/** 默认参数: 窗口 1280×800、32 位、剪贴板开、自动重连开(旧会话无 rdp 键时同此默认)。 */
export function defaultRdpOptions(): RdpOptions {
  return {
    domain: '',
    screenMode: 1,
    desktopWidth: 1280,
    desktopHeight: 800,
    useMultimon: false,
    sessionBpp: 32,
    smartSizing: false,
    dynamicResolution: false,
    redirectClipboard: true,
    redirectPrinters: false,
    driveStoreDirect: '',
    audioMode: 0,
    audioCaptureMode: 0,
    autoReconnection: true,
    bitmapCachePersist: false,
    disableWallpaper: true,
    allowFontSmoothing: true,
    allowDesktopComp: true,
    disableWindowDrag: true,
    disableMenuAnims: true,
    disableThemes: false,
    gatewayHostname: '',
    gatewayUsage: 0,
    gatewayCredSource: 0,
    gatewayUsername: '',
    gatewayPassword: '',
    administrativeSession: false,
    alternateShell: '',
    shellWorkingDir: '',
    enableCredssp: true,
    authLevel: 0
  }
}

/** 校正越界/非法枚举值, 返回新对象。 */
export function normalizeRdpOptions(input: Partial<RdpOptions>): RdpOptions {
  const o: RdpOptions = {...defaultRdpOptions(), ...input}
  if (o.screenMode !== 1 && o.screenMode !== 2) o.screenMode = 1
  if (!(o.desktopWidth >= 200 && o.desktopWidth <= 8192)) o.desktopWidth = 1280
  if (!(o.desktopHeight >= 200 && o.desktopHeight <= 8192)) o.desktopHeight = 800
  if (![16, 24, 32].includes(Number(o.sessionBpp))) o.sessionBpp = 32
  if (![0, 1, 2].includes(Number(o.audioMode))) o.audioMode = 0
  if (![0, 1].includes(Number(o.audioCaptureMode))) o.audioCaptureMode = 0
  if (![0, 1, 2].includes(Number(o.gatewayUsage))) o.gatewayUsage = 0
  if (![0, 1].includes(Number(o.gatewayCredSource))) o.gatewayCredSource = 0
  if (![0, 1, 2].includes(Number(o.authLevel))) o.authLevel = 0
  o.domain = String(o.domain || '').trim()
  o.driveStoreDirect = String(o.driveStoreDirect || '').trim()
  o.gatewayHostname = String(o.gatewayHostname || '').trim()
  o.gatewayUsername = String(o.gatewayUsername || '').trim()
  o.alternateShell = String(o.alternateShell || '').trim()
  o.shellWorkingDir = String(o.shellWorkingDir || '').trim()
  return o
}

/** 解析会话 extra["rdp"]; 空/损坏时返回默认值。 */
export function parseRdpOptions(raw?: string): RdpOptions {
  const text = (raw || '').trim()
  if (!text) return defaultRdpOptions()
  try {
    return normalizeRdpOptions(JSON.parse(text) as Partial<RdpOptions>)
  } catch {
    return defaultRdpOptions()
  }
}

/** 生成写入 extra["rdp"] 的 JSON(剔除网关密码, 禁止密码落 extra)。 */
export function encodeRdpOptions(input: RdpOptions): string {
  const o = normalizeRdpOptions(input)
  const {gatewayPassword: _drop, ...safe} = o
  void _drop
  return JSON.stringify(safe)
}

/** 分辨率预置。 */
export const RDP_RESOLUTION_PRESETS = [
  '1024×768', '1280×720', '1280×800', '1366×768', '1440×900', '1600×900', '1920×1080'
]

export const RDP_SCREEN_MODES = [
  {label: '窗口', value: 1},
  {label: '全屏', value: 2}
]
export const RDP_BPP_OPTIONS = [16, 24, 32].map((v) => ({label: `${v} 位`, value: v}))
export const RDP_AUDIO_MODES = [
  {label: '在本机播放', value: 0},
  {label: '在远程会话播放', value: 1},
  {label: '不播放', value: 2}
]
export const RDP_AUDIO_CAPTURE = [
  {label: '关闭', value: 0},
  {label: '开启', value: 1}
]
export const RDP_GATEWAY_USAGES = [
  {label: '从不(直连)', value: 0},
  {label: '始终使用', value: 1},
  {label: '自动检测', value: 2}
]
export const RDP_GATEWAY_CREDS = [
  {label: '复用会话凭据', value: 0},
  {label: '单独用户名密码', value: 1}
]
export const RDP_AUTH_LEVELS = [
  {label: '0 · 连接但不断开', value: 0},
  {label: '1 · 需要认证', value: 1},
  {label: '2 · 中间人防护', value: 2}
]

/** RdpView 展示用的参数摘要。 */
export function rdpSummaryLines(o: RdpOptions): string[] {
  const lines: string[] = []
  lines.push(o.screenMode === 2 ? '全屏模式' : `窗口 ${o.desktopWidth}×${o.desktopHeight}`)
  lines.push(`${o.sessionBpp} 位色深`)
  lines.push(`剪贴板${o.redirectClipboard ? '开' : '关'} · 打印机${o.redirectPrinters ? '开' : '关'}`)
  if (o.driveStoreDirect) lines.push(`驱动器映射 ${o.driveStoreDirect}`)
  lines.push(`音频 ${RDP_AUDIO_MODES.find((x) => x.value === o.audioMode)?.label || '本机播放'}`)
  if (o.useMultimon) lines.push('多显示器')
  if (o.gatewayUsage !== 0 && o.gatewayHostname) lines.push(`网关 ${o.gatewayHostname}`)
  return lines
}
