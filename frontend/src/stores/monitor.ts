import {defineStore} from 'pinia'
import {reactive, ref} from 'vue'
import {MonitorSample} from '@/bridge'
import {useUiStore} from '@/stores/ui'
import {model} from '@/bridge/models'

type Snap = model.MonitorSnapshot

export interface MonitorPoint {
  t: number
  cpu: number
  mem: number
  disk: number
  rx: number
  tx: number
}

export interface MonitorState {
  connId: string
  sessionId: string
  /** 用户是否开启监控(仅 SSH 已连接会话可开启) */
  enabled: boolean
  /** 组件是否可见/前台(标签激活时 true; 隐藏时暂停轮询但保留快照) */
  visible: boolean
  intervalMs: number
  snap: Snap | null
  /** 历史采样点(用于性能折线图, 最多保留 MAX_HISTORY 个) */
  history: MonitorPoint[]
  loading: boolean
  error: string
  lastAt: number
}

const MAX_HISTORY = 90

const DEFAULT_INTERVAL = 3000

/**
 * 会话监控采样中心: 按 connId(即 pane.id)保存一份快照与轮询循环。
 * 简版监控条与详情对话框共享同一份数据, 避免同一会话被重复轮询。
 */
export const useMonitorStore = defineStore('monitor', () => {
  const states = ref<Record<string, MonitorState>>({})

  // 模块级 timer 表: 非响应式
  const timers: Record<string, number> = {}

  function stateOf(connId: string): MonitorState | undefined {
    return states.value[connId]
  }

  /** 默认采样间隔: 取全局设置 monitorInterval(秒), 未配置时回退 3s。 */
  function defaultIntervalMs(): number {
    const ui = useUiStore()
    const secs = Number(ui.settings?.monitorInterval || 0)
    if (secs > 0) return Math.max(1000, Math.round(secs * 1000))
    return DEFAULT_INTERVAL
  }

  /** 初始化(幂等): 建立 connId 状态槽, 默认未开启。 */
  function openMonitor(connId: string, sessionId: string, intervalMs?: number) {
    if (states.value[connId]) return states.value[connId]
    const st = reactive<MonitorState>({
      connId,
      sessionId,
      enabled: false,
      visible: true,
      intervalMs: intervalMs ?? defaultIntervalMs(),
      snap: null,
      history: [],
      loading: false,
      error: '',
      lastAt: 0
    }) as MonitorState
    states.value[connId] = st
    return st
  }

  /** 用户已手动关闭「指标不可用」提示的连接(同一连接内不再反复弹出, 断开/重连后清空) */
  const dismissedUnavailable = ref<Record<string, boolean>>({})

  /** 关闭指定连接的不可用提示 */
  function dismissUnavailable(connId: string) {
    dismissedUnavailable.value[connId] = true
  }

  /** 该连接的不可用提示是否已被关闭 */
  function isUnavailableDismissed(connId: string): boolean {
    return Boolean(dismissedUnavailable.value[connId])
  }

  /** 清除指定连接的提示关闭状态(重连/重新开启监控时调用) */
  function clearDismissedUnavailable(connId: string) {
    delete dismissedUnavailable.value[connId]
  }

  function clearTimer(connId: string) {
    if (timers[connId]) {
      clearTimeout(timers[connId])
      delete timers[connId]
    }
  }

  function schedule(connId: string) {
    clearTimer(connId)
    const st = stateOf(connId)
    if (!st || !st.enabled || !st.visible) return
    timers[connId] = window.setTimeout(() => {
      delete timers[connId]
      void tick(connId)
    }, st.intervalMs || DEFAULT_INTERVAL)
  }

  function record(st: MonitorState, snap: Snap) {
    st.history.push({
      t: Date.now(),
      cpu: Number(snap.cpuPercent || 0),
      mem: Number(snap.memPercent || 0),
      disk: Number(snap.diskPercent || 0),
      rx: Number(snap.netRxRate || 0),
      tx: Number(snap.netTxRate || 0)
    })
    if (st.history.length > MAX_HISTORY) st.history.splice(0, st.history.length - MAX_HISTORY)
  }

  async function tick(connId: string) {
    const st = stateOf(connId)
    if (!st || !st.enabled || !st.visible) return
    st.loading = !st.snap
    try {
      const next = await MonitorSample(st.sessionId, connId)
      if (next) {
        st.snap = next
        record(st, next)
      }
      st.error = ''
      st.lastAt = Date.now()
    } catch (e) {
      st.error = String(e)
    } finally {
      st.loading = false
      schedule(connId)
    }
  }

  /** 开关监控。开启时若面板可见立即采样一次并进入 3s 循环。 */
  function setEnabled(connId: string, on: boolean) {
    const st = stateOf(connId)
    if (!st) return
    st.enabled = on
    if (on) {
      if (st.visible) void tick(connId)
      else clearTimer(connId)
    } else {
      clearTimer(connId)
      // 关闭监控视为一次会话结束, 重新开启时不可用提示重新展示
      clearDismissedUnavailable(connId)
    }
  }

  /** 前台/后台切换: 切走的标签暂停轮询, 返回后继续。 */
  function setVisible(connId: string, visible: boolean) {
    const st = stateOf(connId)
    if (!st) return
    st.visible = visible
    if (!visible) clearTimer(connId)
    else if (st.enabled) void tick(connId)
  }

  /** 立即采样一次(手动刷新)。 */
  async function refreshNow(connId: string) {
    const st = stateOf(connId)
    if (!st) return
    st.loading = true
    try {
      const next = await MonitorSample(st.sessionId, connId)
      if (next) {
        st.snap = next
        record(st, next)
      }
      st.error = ''
      st.lastAt = Date.now()
    } catch (e) {
      st.error = String(e)
    } finally {
      st.loading = false
    }
  }

  /** 调整轮询间隔(毫秒), 生效于下一次采样。 */
  function setIntervalMs(connId: string, ms: number) {
    const st = stateOf(connId)
    if (!st) return
    st.intervalMs = Math.max(1000, ms)
    if (st.enabled && st.visible) {
      clearTimer(connId)
      schedule(connId)
    }
  }

  /** 关闭/断开连接: 停止轮询并释放状态。 */
  function stopMonitor(connId: string) {
    clearTimer(connId)
    delete states.value[connId]
    clearDismissedUnavailable(connId)
  }

  return {
    states,
    dismissedUnavailable,
    openMonitor,
    setEnabled,
    setVisible,
    refreshNow,
    setIntervalMs,
    stopMonitor,
    tick,
    dismissUnavailable,
    isUnavailableDismissed,
    clearDismissedUnavailable
  }
})
