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
}

export const useTransferStore = defineStore('transfer', () => {
  const tasks = ref<TransferTask[]>([])
  let un: (() => void) | null = null

  function ensureSub() {
    if (un) return
    un = onTransferProgress((p: TransferProgressPayload) => {
      upsert(p)
    })
  }

  function upsert(p: TransferProgressPayload) {
    const i = tasks.value.findIndex((t) => t.id === p.id)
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
      error: p.error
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
      tasks.value = list ?? []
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
