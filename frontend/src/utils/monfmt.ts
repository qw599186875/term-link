/** 监控数值格式化公共函数(简版条/详情/进程/服务共用)。 */

/** 字节数人类可读: B/KB/MB/GB。 */
export function fmtBytes(b: number): string {
  if (b >= 1e9) return (b / 1e9).toFixed(1) + ' GB'
  if (b >= 1e6) return (b / 1e6).toFixed(1) + ' MB'
  if (b >= 1e3) return (b / 1e3).toFixed(1) + ' KB'
  return Math.round(b || 0) + ' B'
}

/** 秒数 → 时长(天/时/分/秒, 截断显示)。 */
export function fmtDur(sec: number): string {
  const s = Math.max(0, Math.floor(sec || 0))
  const d = Math.floor(s / 86400)
  const h = Math.floor((s % 86400) / 3600)
  const m = Math.floor((s % 3600) / 60)
  if (d) return `${d}天${h}时`
  if (h) return `${h}时${m}分`
  if (m) return `${m}分${s % 60}秒`
  return `${s}秒`
}

/** 钳制百分比 0..100。 */
export function clampPct(v?: number | null): number {
  const n = Number(v)
  if (!Number.isFinite(n)) return 0
  return Math.max(0, Math.min(100, n))
}

/** 百分比字符串(带 %)。 */
export function pct(v?: number | null, digits = 0): string {
  return clampPct(v).toFixed(digits) + '%'
}

/** 迷你进度条宽度样式(供简版监控条/概览卡复用)。 */
export function barStyle(v?: number | null): {width: string} {
  return {width: clampPct(v) + '%'}
}
