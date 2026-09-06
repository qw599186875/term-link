/** 生成 uuid(v4)。WebView2/现代浏览器可用 crypto.randomUUID, 兜底手工生成。 */
export function uid(): string {
  const c = globalThis.crypto as Crypto | undefined
  if (c && typeof c.randomUUID === 'function') return c.randomUUID()
  const s = Date.now().toString(36) + Math.random().toString(36).slice(2, 10)
  return `xxxxxxxx-xxxx-4xxx-yxxx-xxxxxxxxxxxx`.replace(/[xy]/g, (ch) => {
    const r = (Math.random() * 16) | 0
    const v = ch === 'x' ? r : (r & 0x3) | 0x8
    return v.toString(16)
  }) + '-' + s.slice(0, 4)
}

/** ISO8601 当前时间字符串(与后端约定一致)。 */
export function nowISO(): string {
  return new Date().toISOString().replace(/\.\d{3}Z$/, 'Z')
}
