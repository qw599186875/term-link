import {defineStore} from 'pinia'
import {ref} from 'vue'
import {
  TransferCancel, TransferHistoryClear, TransferHistoryList, TransferList, TransferPause, TransferRemove,
  TransferResume, onTransferProgress
} from '@/bridge'
import type {TransferProgressPayload} from '@/types/events'
import {showOperationError} from '@/utils/opError'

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
  /** 任务类型: file / dirDownload; 整目录任务额外带条目进度与当前文件 */
  kind?: string
  itemsDone?: number
  itemsTotal?: number
  currentFile?: string
}

/** 上传任务完成事件(供 SFTP 面板按目标目录刷新列表)。 */
export interface UploadDoneInfo {
  seq: number
  sessionId: string
  /** 远端目标完整路径(文件或目录); 其父目录即上传落入的目录。 */
  remotePath: string
  name: string
}

/** 传输历史条目(后端 transfer_history.json 的最新在前视图)。 */
export interface TransferHistoryItem {
  id: string
  sessionId: string
  serverIp: string
  fileName: string
  remotePath: string
  localPath: string
  direction: string
  fileSize: number
  status: string
  error?: string
  createdAt: string
}

/** 根据传输任务类型/方向生成失败弹窗标题(失败提示与队列重看共用)。 */
export function transferFailTitle(kind?: string, direction?: string): string {
  const isUpload = direction === 'upload'
  switch (kind) {
    case 'dirDownload': return '下载文件夹失败'
    case 'dirUpload': return '上传文件夹失败'
    case 'tarDownload': return '压缩下载失败'
    case 'tarUpload': return '压缩上传失败'
    case 'dragDownload': return '拖出下载失败'
    default: return isUpload ? '上传失败' : '下载失败'
  }
}

export const useTransferStore = defineStore('transfer', () => {
  const tasks = ref<TransferTask[]>([])
  /** 传输历史(最多 200 条, 最新在前), 由后端落盘。 */
  const history = ref<TransferHistoryItem[]>([])
  const historyLoading = ref(false)
  /** 最近一次完成的上传任务(每次完成更新 seq), SFTP 面板监听后刷新当前目录。 */
  const uploadDone = ref<UploadDoneInfo | null>(null)
  let uploadSeq = 0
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
    const prevStatus = i >= 0 ? tasks.value[i].status : undefined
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
      speed: speed,
      kind: p.kind,
      itemsDone: p.itemsDone,
      itemsTotal: p.itemsTotal,
      currentFile: p.currentFile
    }
    if (i >= 0) tasks.value[i] = item
    else tasks.value.unshift(item)
    // 上传完成: 通知监听中的 SFTP 面板刷新目标目录(任务提交时刷新过早, 远端还没有文件)
    if (p.status === 'completed' && prevStatus !== 'completed' && p.direction === 'upload') {
      uploadDone.value = {
        seq: ++uploadSeq,
        sessionId: p.sessionId || '',
        remotePath: p.remotePath || '',
        name: p.name
      }
    }
    // 异步传输失败: 弹窗展示具体失败原因(同一任务只提示一次)
    if (p.status === 'failed' && prevStatus !== 'failed') {
      const detail = `远端: ${p.remotePath}` + (p.localPath ? `\n本地: ${p.localPath}` : '')
      showOperationError({
        title: transferFailTitle(p.kind, p.direction),
        reason: p.error || '传输失败(未返回具体原因)',
        target: p.name,
        detail
      })
    }
    if (['completed', 'failed', 'cancelled'].includes(p.status)) {
      // 拖出下载没有本地落点可定位, 完成后与失败/取消一样自动从栏中消失
      const dragDone = p.status === 'completed' && p.kind === 'dragDownload'
      // 4 秒后自动从栏中消失(completed 保留可点开路径, 保留在历史)
      if (p.status === 'completed' && !dragDone) return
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

  /** 继续已暂停任务(会话内断点续传); 失败抛给调用方提示。 */
  function resume(id: string): Promise<void> {
    return TransferResume(id)
  }

  /** 拉取传输历史(最新在前); 失败时保留旧列表, 由调用方提示。 */
  async function loadHistory(): Promise<void> {
    historyLoading.value = true
    try {
      const list = await TransferHistoryList()
      history.value = (list ?? []).map((e) => ({
        id: e.id,
        sessionId: e.sessionId,
        serverIp: e.serverIp,
        fileName: e.fileName,
        remotePath: e.remotePath,
        localPath: e.localPath,
        direction: e.direction,
        fileSize: Number(e.fileSize || 0),
        status: e.status,
        error: e.error,
        createdAt: e.createdAt
      }))
    } finally {
      historyLoading.value = false
    }
  }

  /** 清空传输历史(调用方负责二次确认)。 */
  async function clearHistory(): Promise<void> {
    await TransferHistoryClear()
    history.value = []
  }

  return {tasks, history, historyLoading, uploadDone, init, remove, cancel, pause, resume, loadHistory, clearHistory}
})
