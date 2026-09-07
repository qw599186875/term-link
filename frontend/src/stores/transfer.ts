import {defineStore} from 'pinia'
import {ref} from 'vue'
import {
  TransferCancel, TransferList, TransferPause, TransferRemove,
  onTransferProgress
} from '@/bridge'
import type {TransferProgressPayload} from '@/types/events'

export interface TransferTask {
  id: string
  name: string
  serverIp: string
  direction: string
  localPath: string
  remotePath: string
  totalBytes: number
  transferredBytes: number
  status: string
  error?: string
  /** 估算传输速率(bytes/s), 由相邻两次进度事件差分得出 */
  speed: number
}

export const useTransferStore = defineStore('transfer', () => {
  const tasks = ref<TransferTask[]>([])
  let un: (() => void) | null = null

  /** 速率估算缓存: 记录每个任务上次事件的时间戳与已传输字节。 */
  const lastTick = ref<Record<string, {ts: number; bytes: number}>>({})

  function ensureSub() {
    if (un) return
    un = onTransferProgress((p: TransferProgressPayload) => {
      upsert(p)
    })
  }

  function upsert(p: TransferProgressPayload) {
    const i = tasks.value.findIndex((t) => t.id === p.id)
    // 相邻两次进度事件差分估算速率
    const now = Date.now()
    let speed = 0
    const prev = lastTick.value[p.id]
    if (prev && p.status === 'transferring' && p.sentBytes >= prev.bytes) {
      const dt = (now - prev.ts) / 1000
      if (dt > 0.05) speed = (p.sentBytes - prev.bytes) / dt
    }
    if (p.status === 'transferring') {
      lastTick.value[p.id] = {ts: now, bytes: p.sentBytes}
    } else {
      delete lastTick.value[p.id]
    }
    const item: TransferTask = {
      id: p.id,
      name: p.name,
      serverIp: p.serverIp,
      direction: p.direction,
      localPath: p.localPath,
      remotePath: p.remotePath,
      totalBytes: Number(p.totalBytes),
      transferredBytes: Number(p.sentBytes),
      status: p.status,
      error: p.error,
      speed: speed
    }
    if (i >= 0) tasks.value[i] = item
    else tasks.value.unshift(item)
    if (['completed', 'failed', 'cancelled'].includes(p.status)) {
      // 3 秒后自动从栏中消失(completed 保留可点开路径, 保留在历史)
      if (p.status === 'completed') return
      setTimeout(() => {
        tasks.value = tasks.value.filter((t) => t.id !== p.id)
      }, 4000)
    }
  }

  async function init() {
    ensureSub()
    try {
      const list = await TransferList()
      tasks.value = (list ?? []).map((t) => ({...t, speed: 0} as TransferTask))
    } catch {
      tasks.value = []
    }
  }

  function remove(id: string) {
    void TransferRemove(id)
    tasks.value = tasks.value.filter((t) => t.id !== id)
  }

  function cancel(id: string) {
    void TransferCancel(id)
  }

  function pause(id: string) {
    void TransferPause(id)
  }

  return {tasks, init, remove, cancel, pause}
})
