// 将 RFC3339 / ISO 字符串格式化为 yyyyMMdd HH:mm:ss。
// 同时按客户端本地时区显示。
export function formatLocalShort(input: string): string {
  if (!input) return '-'
  const d = new Date(input)
  if (isNaN(d.getTime())) return input
  const pad = (n: number) => String(n).padStart(2, '0')
  return (
    d.getFullYear() +
    pad(d.getMonth() + 1) +
    pad(d.getDate()) +
    ' ' +
    pad(d.getHours()) +
    ':' +
    pad(d.getMinutes()) +
    ':' +
    pad(d.getSeconds())
  )
}