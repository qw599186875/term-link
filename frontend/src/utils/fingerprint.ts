// SSH 客户端指纹伪装: 将设置中的 clientFingerprint 映射为 SSH client banner。
const DEFAULT_BANNER = 'SSH-2.0-TermLink_0.1'

const PRESETS: Record<string, string> = {
  xshell: 'SSH-2.0-[Xshell 7.0]',
  mobaxterm: 'SSH-2.0-MobaXterm_0.1',
  putty: 'SSH-2.0-PuTTY_Release_0.80',
  openssh: 'SSH-2.0-OpenSSH_8.9',
  securecrt: 'SSH-2.0-SecureCRT_8.7',
  termlink: DEFAULT_BANNER
}

export interface FingerprintSettings {
  clientFingerprint?: string
  customClientBanner?: string
}

export function resolveClientVersion(s?: FingerprintSettings | null): string {
  const fp = s?.clientFingerprint || 'xshell'
  if (fp === 'custom') {
    return (s?.customClientBanner || DEFAULT_BANNER).trim() || DEFAULT_BANNER
  }
  return PRESETS[fp] || PRESETS.xshell
}
