// 会话树选择数据: 把 SessionFolder(parentFolderId) + SessionConfig 转成 folderPath 形态,
// 供代理/跳板、隧道等入口用树形弹窗选择 SSH 会话。
import {useSessionStore} from '@/stores/session'
import {deriveFolderPaths, reconcileLeafPaths} from '@/utils/tree'
import {collectFolderPaths} from '@/utils/folderTree'
import {PROTOCOLS} from '@/utils/protocol'
import type {Component} from 'vue'
import type {PickerData, PickerItem} from '@/components/common/picker'

interface SessionLike {
  id: string
  name: string
  protocol?: string
  host?: string
  port?: number
  username?: string
  parentFolderId?: string
  folderPath?: string
  sortOrder?: number
}

function iconOf(protocol?: string): Component {
  return PROTOCOLS.find((p) => p.key === protocol)?.icon || PROTOCOLS[0].icon
}

function labelOf(protocol?: string): string {
  if (protocol === 'sftp') return 'SFTP'
  return PROTOCOLS.find((p) => p.key === protocol)?.label || (protocol || '').toUpperCase()
}

/**
 * 生成会话选择树。
 * @param opts.sshOnly 只保留 SSH 会话
 * @param opts.excludeId 排除某个会话(如“代理不能选自己”)
 */
export function sessionPickerData(opts: {sshOnly?: boolean; excludeId?: string} = {}): PickerData {
  const store = useSessionStore()
  const folders = store.folders as unknown as Array<{id: string; parentFolderId?: string; name: string}>
  const sessions = store.sessions as unknown as SessionLike[]
  // 以 parentFolderId 为准推导路径, 不依赖可能过期的 folderPath 字段
  const pathOf = deriveFolderPaths(folders as never)
  const leaves = reconcileLeafPaths(sessions as never, pathOf) as unknown as SessionLike[]

  const items: PickerItem[] = leaves
    .filter((s) => !opts.sshOnly || s.protocol === 'ssh')
    .filter((s) => s.id !== opts.excludeId)
    .map((s) => ({
      id: s.id,
      name: s.name || s.host || s.id,
      folderPath: s.folderPath || '',
      sortOrder: s.sortOrder ?? 0,
      icon: iconOf(s.protocol),
      tag: s.protocol === 'ssh'
        ? `${s.username || ''}@${s.host || ''}:${s.port || 22}`
        : labelOf(s.protocol),
      hint: s.folderPath || '根目录'
    }))

  return {
    items,
    folders: collectFolderPaths([
      ...folders.map((f) => pathOf[f.id] || ''),
      ...items.map((i) => i.folderPath || '')
    ])
  }
}
