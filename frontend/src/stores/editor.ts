// 本机编辑器编辑会话状态: 与后端 sftp-edit-status 事件保持同步。
// 会话临时副本由后端管理, 这里只缓存展示所需快照。
import {defineStore} from 'pinia'
import {ref} from 'vue'
import {model} from '../../wailsjs/go/models'
import {
  SftpEditBegin, SftpEditClose, SftpEditList, SftpEditReload, SftpEditReopen, SftpEditSync,
  onSftpEditStatus
} from '@/bridge'
import type {SftpEditSessionPayload} from '@/types/events'

type Session = model.SftpEditSession

export const useEditorStore = defineStore('editor', () => {
  const sessions = ref<Session[]>([])
  let off: (() => void) | null = null

  /** 插入或更新会话快照(事件推送与接口返回共用)。 */
  function upsert(s: Session | SftpEditSessionPayload) {
    const idx = sessions.value.findIndex((x) => x.id === s.id)
    const next = s as Session
    if (idx >= 0) sessions.value[idx] = next
    else sessions.value.push(next)
  }

  function remove(id: string) {
    sessions.value = sessions.value.filter((s) => s.id !== id)
  }

  function byId(id?: string): Session | undefined {
    return id ? sessions.value.find((s) => s.id === id) : undefined
  }

  /** 订阅状态事件(应用级一次)并拉取已有会话列表。 */
  async function init() {
    if (!off) off = onSftpEditStatus((p) => upsert(p))
    await refresh()
  }

  async function refresh() {
    try {
      sessions.value = await SftpEditList()
    } catch {
      /* 后端未就绪时保持空列表 */
    }
  }

  async function begin(connId: string, sessionId: string, remotePath: string): Promise<Session> {
    const s = await SftpEditBegin(connId, sessionId, remotePath)
    upsert(s)
    return s
  }

  async function sync(id: string, force: boolean): Promise<Session> {
    const s = await SftpEditSync(id, force)
    upsert(s)
    return s
  }

  async function reload(id: string): Promise<Session> {
    const s = await SftpEditReload(id)
    upsert(s)
    return s
  }

  async function reopen(id: string): Promise<void> {
    await SftpEditReopen(id)
  }

  /** 结束编辑: 后端停轮询并删除本地副本。 */
  async function close(id: string): Promise<void> {
    try {
      await SftpEditClose(id)
    } finally {
      remove(id)
    }
  }

  return {sessions, byId, upsert, remove, init, refresh, begin, sync, reload, reopen, close}
})
