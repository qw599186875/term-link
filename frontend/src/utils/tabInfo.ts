// 标签信息工具: 供主标签悬停信息卡与「全部标签」搜索下拉共用。
// 已保存会话/临时.xsh会话走 sessionStore.sessionById, 快速连接等临时目标走 transient.getTarget。
import type {TabItem, TabPane} from '@/stores/tab'
import {useSessionStore} from '@/stores/session'
import {getTarget} from '@/utils/transient'
import {accountsOf} from '@/utils/sessionAccounts'
import {deriveFolderPaths} from '@/utils/tree'
import {protocolMeta} from '@/utils/protocol'

/** 标签对应的连接/会话信息。 */
export interface TabInfo {
  title: string
  protocol: string
  protocolLabel: string
  host: string
  port: number
  username: string
  addr: string
  /** 所属层级完整路径(根 / 分组 / 子分组 / 会话名); 临时连接显示未保存说明。 */
  path: string
  /** 信息来源: saved=已保存会话, ephemeral=内存临时会话, target=临时连接, none=非会话面板。 */
  source: 'saved' | 'ephemeral' | 'target' | 'none'
}

export interface TabHoverData {
  title: string
  subtitle?: string
  rows: {label: string; value: string}[]
}

/** 按窗格账号下标取用户名(越界回退默认账号/顶层用户名)。 */
function usernameOf(base: {username?: string; accounts?: unknown} | null | undefined, index: number): string {
  if (!base) return ''
  const list = accountsOf(base as never)
  if (list.length) {
    const i = Math.max(0, Math.min(index, list.length - 1))
    return list[i]?.username || base.username || ''
  }
  return base.username || ''
}

export function resolveTabInfo(t: TabItem, pane?: TabPane): TabInfo {
  const p = pane || t.panes[0]
  const title = t.title || p?.title || ''
  if (!p || p.kind !== 'session') {
    return {
      title, protocol: p?.protocol || '', protocolLabel: '', host: '', port: 0,
      username: '', addr: '', path: '—', source: 'none'
    }
  }
  const store = useSessionStore()
  const idx = p.accountIndex ?? 0
  const sid = p.sessionId || t.sessionId || ''
  const s = sid ? store.sessionById(sid) : undefined
  if (s) {
    const protocol = s.protocol || p.protocol || 'ssh'
    const meta = protocolMeta(protocol)
    const host = s.host || ''
    const port = Number(s.port || meta.defaultPort || 0)
    const saved = store.sessions.some((x) => x.id === sid)
    let path = '临时会话（未保存）'
    if (saved) {
      const folders = store.folders as unknown as Array<{id: string; name: string; parentFolderId?: string}>
      const pathOf = deriveFolderPaths(folders)
      const fp = s.parentFolderId ? pathOf[s.parentFolderId] || '' : ''
      const segs = ['根', ...(fp ? fp.split('/').filter(Boolean) : []), s.name || title]
      path = segs.join(' / ')
    }
    return {
      title: s.name || title,
      protocol,
      protocolLabel: meta.label || protocol.toUpperCase(),
      host,
      port,
      username: usernameOf(s as never, idx),
      addr: host ? `${host}:${port}` : '—',
      path,
      source: saved ? 'saved' : 'ephemeral'
    }
  }
  const target = sid ? getTarget(sid) : undefined
  if (target) {
    const protocol = target.protocol || p.protocol || 'ssh'
    const meta = protocolMeta(protocol)
    const host = target.host || ''
    const port = Number(target.port || meta.defaultPort || 0)
    return {
      title,
      protocol,
      protocolLabel: meta.label || protocol.toUpperCase(),
      host,
      port,
      username: usernameOf(target as never, idx),
      addr: host ? `${host}:${port}` : '—',
      path: '临时连接（未保存）',
      source: 'target'
    }
  }
  return {
    title, protocol: p.protocol || '', protocolLabel: '', host: '', port: 0,
    username: '', addr: '', path: '—', source: 'none'
  }
}

/** 标签悬停信息卡数据: SSH/SFTP 展示名称/地址/用户名/所属层级; 其他面板仅展示标题与类型。 */
export function tabHoverData(t: TabItem, pane?: TabPane): TabHoverData | null {
  const p = pane || t.panes[0]
  if (!p) return null
  const info = resolveTabInfo(t, p)
  if (p.kind !== 'session') {
    const kindLabels: Record<string, string> = {
      local: '本地终端', sftp: 'SFTP', note: '便签', monitor: '监控',
      'net-tools': '网络工具', editor: '编辑器', plugin: '插件面板'
    }
    const rows: {label: string; value: string}[] = [{label: '类型', value: kindLabels[p.kind] || p.kind}]
    if (p.filePath) rows.push({label: '文件', value: p.filePath})
    rows.push({label: '提示', value: '右键标签可复制 / 重命名 / 设置颜色 / 关闭等操作'})
    return {title: t.title || p.title, rows}
  }
  const rows: {label: string; value: string}[] = [
    {label: '名称', value: info.title},
    {label: 'IP:端口', value: info.addr},
    {label: '用户名', value: info.username || '—'},
    {label: '所属层级', value: info.path},
    {label: '提示', value: '右键标签可重连 / 分屏 / 重命名 / 设置颜色 / 关闭等操作'}
  ]
  return {
    title: info.title,
    subtitle: info.protocolLabel || info.protocol,
    rows
  }
}

/** 标签搜索文本(标题/协议/地址/用户名/所属层级), 供全部标签下拉过滤。 */
export function tabSearchText(t: TabItem): string {
  const info = resolveTabInfo(t)
  return [t.title, info.title, info.protocol, info.protocolLabel, info.addr, info.username, info.path]
    .filter(Boolean)
    .join(' ')
    .toLowerCase()
}
