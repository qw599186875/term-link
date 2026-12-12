/**
 * 动态 SOCKS 分流规则的纯函数: 范围解析 / 校验 / 归一。
 * 语法与后端 backend/tunnelx/rules.go 保持一致:
 *   scope    := segment (";" segment)*
 *   segment  := host [":" portspec]     // IPv6 必须写 [::1]:22 或 [::1]
 *   portspec := "*" | num | num"-"num | "{" item ("," item)* "}"
 * 不写端口表示所有端口; 一条规则可含多段, 命中任一即生效。
 */
import {model} from '../../wailsjs/go/models'
import {uid} from './uid'

export interface RuleDraft {
  id: string
  name: string
  scope: string
  action: 'proxy' | 'direct'
  application: string
}

const IPV4 = /^(?:(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)\.){3}(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)$/
const IPV6_LIKE = /^[0-9a-fA-F:]+$/

/** 拆分范围表达式, 丢弃空段(容忍结尾多余分号)。 */
export function splitScope(scope: string): string[] {
  return scope
    .replace(/\r\n/g, ';')
    .replace(/\n/g, ';')
    .split(';')
    .map((s) => s.trim())
    .filter((s) => s.length > 0)
}

/** 纯 IP 字面量判断, 用于「整段是否 host-only」与 CIDR 位宽推断。 */
function isIPLiteral(s: string): boolean {
  return IPV4.test(s) || (s.includes(':') && IPV6_LIKE.test(s))
}

function portNumError(s: string): string | null {
  const t = s.trim()
  if (!/^\d+$/.test(t)) return `端口 ${t || '(空)'} 不是数字`
  const n = Number(t)
  if (n < 1 || n > 65535) return `端口 ${n} 超出 1-65535`
  return null
}

function portItemError(item: string): string | null {
  const s = item.trim()
  if (!s) return '端口项为空'
  const dash = s.indexOf('-')
  if (dash >= 0) {
    const lo = s.slice(0, dash).trim()
    const hi = s.slice(dash + 1).trim()
    const loErr = portNumError(lo)
    if (loErr) return loErr
    const hiErr = portNumError(hi)
    if (hiErr) return hiErr
    if (Number(lo) > Number(hi)) return `端口区间 ${Number(lo)}-${Number(hi)} 无效`
    return null
  }
  return portNumError(s)
}

function portSpecError(spec: string): string | null {
  const s = spec.trim()
  if (s === '' || s === '*') return null
  if (s.startsWith('{')) {
    if (!s.endsWith('}')) return '端口集合缺少 }'
    const inner = s.slice(1, -1).trim()
    if (!inner) return '端口集合为空'
    for (const item of inner.split(',')) {
      const err = portItemError(item)
      if (err) return err
    }
    return null
  }
  return portItemError(s)
}

function hostError(host: string): string | null {
  const h = host.trim()
  if (!h || h === '*') return null
  if (/\s/.test(h)) return '目标不能包含空格'
  if (h.includes('/')) {
    const i = h.lastIndexOf('/')
    const base = h.slice(0, i)
    const bits = h.slice(i + 1)
    if (!/^\d{1,3}$/.test(bits)) return `CIDR ${h} 格式错误`
    const max = IPV4.test(base) ? 32 : isIPLiteral(base) ? 128 : -1
    const n = Number(bits)
    if (max < 0 || n > max) return `CIDR ${h} 格式错误`
  }
  return null
}

function segmentError(seg: string): string | null {
  let host = seg
  if (seg.startsWith('[')) {
    const end = seg.indexOf(']')
    if (end < 0) return 'IPv6 地址缺少 ]'
    host = seg.slice(1, end)
    const rest = seg.slice(end + 1)
    if (rest) {
      if (!rest.startsWith(':') || rest.length === 1) return '] 之后只允许 :端口'
      const err = portSpecError(rest.slice(1))
      if (err) return err
    }
    return hostError(host)
  }
  if (isIPLiteral(seg)) return hostError(seg)
  const i = seg.lastIndexOf(':')
  if (i >= 0) {
    if (seg.slice(0, i).endsWith(':')) return '疑似 IPv6 地址，请写成 [地址]:端口'
    const err = portSpecError(seg.slice(i + 1))
    if (err) return err
    host = seg.slice(0, i)
  }
  return hostError(host)
}

/** 校验范围表达式, 返回首个错误(含段序号), 合法返回 null。 */
export function validateScope(scope: string): string | null {
  const segs = splitScope(scope)
  if (segs.length === 0) return '范围为空白'
  for (let i = 0; i < segs.length; i++) {
    const err = segmentError(segs[i])
    if (err) return `第 ${i + 1} 段 ${segs[i]}：${err}`
  }
  return null
}

/** 列表摘要用的范围描述(超长截断)。 */
export function describeScope(scope: string, max = 60): string {
  const text = splitScope(scope).join('; ')
  return text.length > max ? `${text.slice(0, max - 1)}…` : text
}

/** 是否「任意目标」范围(用于提示规则覆盖全部流量)。 */
export function isCatchAll(scope: string): boolean {
  const segs = splitScope(scope)
  return segs.length > 0 && segs.every((s) => s === '*' || s === '*:*')
}

/** 去重用的规范化键: 忽略大小写、段顺序与空白。 */
export function scopeKey(scope: string): string {
  return splitScope(scope)
    .map((s) => s.toLowerCase())
    .sort()
    .join(';')
}

/** 找出与前序规则范围重复的下标(先命中先用, 后者不会生效)。 */
export function findDuplicateScope(rules: Array<Pick<RuleDraft, 'scope'>>): number | null {
  const seen = new Set<string>()
  for (let i = 0; i < rules.length; i++) {
    const key = scopeKey(rules[i].scope)
    if (!key) continue
    if (seen.has(key)) return i
    seen.add(key)
  }
  return null
}

/** 旧字段 targetHost/targetPort 还原为一段范围表达式。 */
export function legacyScope(r: {targetHost?: string; targetPort?: number}): string {
  const host = (r.targetHost || '').trim()
  if (!host) return ''
  return r.targetPort ? `${host}:${r.targetPort}` : host
}

/** 持久化规则 → 编辑草稿。 */
export function toDrafts(list?: model.ProxyRule[] | null): RuleDraft[] {
  return (list ?? []).map((r) => ({
    id: r.id || uid(),
    name: r.name || '',
    scope: (r.scope || legacyScope(r)).trim(),
    action: r.action === 'direct' ? 'direct' : 'proxy',
    application: r.application || ''
  }))
}

/** 编辑草稿 → 持久化规则(按数组顺序重排 sortOrder, scope 优先, 旧字段清零)。 */
export function normalizeRules(rules: RuleDraft[]): model.ProxyRule[] {
  return rules.map((r, i) => new model.ProxyRule({
    id: r.id || uid(),
    name: (r.name || '').trim(),
    application: (r.application || '').trim(),
    scope: r.scope.trim(),
    targetHost: '',
    targetPort: 0,
    action: r.action === 'direct' ? 'direct' : 'proxy',
    sortOrder: i
  }))
}
