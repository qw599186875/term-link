import {defineStore} from 'pinia'
import {reactive, ref} from 'vue'
import {MonitorFirewallSample, MonitorSample} from '@/bridge'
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

/** 监控页签 key(与 MonitorPanelBody 的 tab 名一致)。 */
export type MonitorTab = 'performance' | 'process' | 'port' | 'disk' | 'nic' | 'firewall' | 'service' | 'docker' | 'system'

/** 页签 → 后端采集段名称(REQ-15 按页懒采集; docker 由 DockerTable 自行加载)。 */
export const TAB_SECTIONS: Record<MonitorTab, string> = {
  performance: 'base',
  process: 'processes',
  port: 'ports',
  disk: 'disks',
  nic: 'nics',
  firewall: 'firewall',
  service: 'services',
  docker: '',
  system: 'system'
}

/** 页签 → 不可用指标的 section 列表(合并 unavailableDetail 时用于清理旧项)。 */
const TAB_UNAVAILABLE_KEYS: Record<string, string[]> = {
  base: ['cpu', 'memory', 'uptime', 'disk', 'inode', 'network'],
  processes: ['processes'],
  ports: ['ports'],
  disks: ['disk'],
  nics: ['nics'],
  firewall: ['firewall'],
  services: ['services'],
  system: ['system', 'hardware', 'ipmi']
}

/** 各页签按需采集状态。 */
export interface SectionMeta {
  loading: boolean
  loaded: boolean
  error: string
  lastAt: number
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
  /** 当前激活页签(用于按页懒采集与页签定时器) */
  activeTab: MonitorTab
  /** 进程页远端过滤词(仅 processes 段生效, 远端先过滤再截断避免漏数据) */
  processFilter: string
  /** 各页签采集状态(按 tab key 索引) */
  sections: Record<string, SectionMeta>
}

const MAX_HISTORY = 90
/** 默认采样间隔(毫秒): 10s, 采集太重时可在设置或监控工具栏调整。 */
const DEFAULT_INTERVAL = 10000
/** 按需段缓存有效期(与服务端 5s 缓存对齐, 避免频繁切 tab 重复请求) */
const SECTION_TTL = 5000
/** 页签定时刷新最小间隔(毫秒) */
const TAB_MIN_INTERVAL = 5000

/**
 * 会话监控采样中心: 按 connId(即 pane.id)保存一份快照与轮询循环。
 * 采集分层: base(性能页常驻轮询) + 按需段(进入对应页签才采集, 离开后停止该页签定时器)。
 * 简版监控条、停靠面板与详情对话框共享同一份数据, 避免同一会话被重复轮询。
 */
export const useMonitorStore = defineStore('monitor', () => {
  const states = ref<Record<string, MonitorState>>({})

  // 模块级 timer 表: 非响应式; timers 为 base 轮询, tabTimers 为当前页签按需刷新
  const timers: Record<string, number> = {}
  const tabTimers: Record<string, number> = {}
  // 按「连接|段」递增的请求序号: 过滤词快速变化时丢弃过期响应, 避免旧结果覆盖新结果
  const sectionSeq: Record<string, number> = {}

  /** 防火墙页查看类型覆盖(connId → '' 自动 / firewalld / ufw / nftables / iptables) */
  const firewallKinds = ref<Record<string, string>>({})

  /** 读取连接的防火墙查看类型(空串=自动, 优先 firewalld) */
  function firewallKindOf(connId: string): string {
    return firewallKinds.value[connId] || ''
  }

  /** 切换防火墙查看类型并立即重新采集当前页签 */
  async function setFirewallKind(connId: string, kind: string) {
    firewallKinds.value[connId] = (kind || '').trim()
    const st = stateOf(connId)
    if (!st) return
    const meta = (st.sections.firewall ||= reactive<SectionMeta>({loading: false, loaded: false, error: '', lastAt: 0})) as SectionMeta
    meta.loaded = false
    if (st.activeTab === 'firewall') await fetchSection(connId, 'firewall', true)
  }

  function stateOf(connId: string): MonitorState | undefined {
    return states.value[connId]
  }

  /** 默认采样间隔: 取全局设置 monitorInterval(秒), 未配置时回退 10s。 */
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
      lastAt: 0,
      activeTab: 'performance',
      processFilter: '',
      sections: {}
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

  function clearTabTimer(connId: string) {
    if (tabTimers[connId]) {
      clearTimeout(tabTimers[connId])
      delete tabTimers[connId]
    }
  }

  /** 安排下一次 base 轮询 */
  function schedule(connId: string) {
    clearTimer(connId)
    const st = stateOf(connId)
    if (!st || !st.enabled || !st.visible) return
    timers[connId] = window.setTimeout(() => {
      delete timers[connId]
      void tick(connId)
    }, st.intervalMs || DEFAULT_INTERVAL)
  }

  /** 安排当前页签的按需刷新(非性能页; 间隔取轮询间隔与 5s 的较大值) */
  function scheduleTab(connId: string) {
    clearTabTimer(connId)
    const st = stateOf(connId)
    if (!st || !st.enabled || !st.visible) return
    const tab = st.activeTab
    if (!tab || tab === 'performance' || tab === 'docker') return
    const every = Math.max(TAB_MIN_INTERVAL, st.intervalMs || DEFAULT_INTERVAL)
    tabTimers[connId] = window.setTimeout(() => {
      delete tabTimers[connId]
      void fetchSection(connId, tab, false).finally(() => scheduleTab(connId))
    }, every)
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

  /** 基础段字段列表(合并到已有快照, 保留按需段数据) */
  const BASE_FIELDS: (keyof Snap)[] = [
    'cpuPercent', 'cpuCores', 'memTotalMb', 'memUsedMb', 'memPercent', 'memAvailableMb', 'memBuffersMb', 'memCachedMb',
    'memSwapTotalMb', 'memSwapUsedMb', 'memSwapPercent', 'netRxBytes', 'netTxBytes', 'netRxRate', 'netTxRate',
    'netRxTotal', 'netTxTotal', 'diskTotalGb', 'diskUsedGb', 'diskPercent', 'diskInodeUsed', 'diskInodeTotal',
    'diskInodePercent', 'uptimeSecs', 'load1', 'load5', 'load15'
  ]

  /** 页签 → 快照字段映射 */
  const TAB_FIELDS: Record<string, (keyof Snap)[]> = {
    processes: ['processes', 'processesTruncated'],
    ports: ['ports'],
    disks: ['disks', 'diskTotalGb', 'diskUsedGb', 'diskPercent'],
    nics: ['nics'],
    firewall: ['firewall'],
    services: ['services'],
    system: ['system', 'hardware', 'ipmi']
  }

  /**
   * 将按需段返回的部分快照合并进 st.snap:
   * 仅覆盖本次采集段的字段; unavailable/unavailableDetail 按 section 替换。
   */
  function mergeSection(st: MonitorState, section: string, part: Snap) {
    if (!part) return
    const base = st.snap
    const next: any = base ? {...base} : part
    if (base) {
      const fields = section === 'base' ? BASE_FIELDS : (TAB_FIELDS[section] || [])
      for (const k of fields) {
        const v = (part as any)[k]
        if (v !== undefined && v !== null) next[k] = v
      }
      // 按 section 替换不可用项
      const keys = TAB_UNAVAILABLE_KEYS[section] || []
      const oldDetail: model.UnavailableItem[] = (base.unavailableDetail || []).filter((it) => !keys.includes(it.section))
      const addDetail: model.UnavailableItem[] = (part.unavailableDetail || []).filter((it) => keys.includes(it.section))
      const merged = [...oldDetail, ...addDetail]
      next.unavailableDetail = merged
      next.unavailable = merged.map((it) => it.section)
      if (section === 'base') next.timestamp = part.timestamp || base.timestamp
    }
    // 避免 Vue 深度代理性能损耗: 直接替换整个对象
    st.snap = next as Snap
  }

  /** 基础段轮询: 仅采集 base */
  async function tick(connId: string) {
    const st = stateOf(connId)
    if (!st || !st.enabled || !st.visible) return
    st.loading = !st.snap
    try {
      const part = await MonitorSample(st.sessionId, connId, ['base'], false, '')
      if (part) {
        mergeSection(st, 'base', part)
        record(st, part)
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

  /** 设置进程页远端过滤词并立即重新采集进程段(输入防抖由 ProcessTable 负责)。 */
  function setProcessFilter(connId: string, filter: string) {
    const st = stateOf(connId)
    if (!st) return
    const next = (filter || '').trim().slice(0, 64)
    if (st.processFilter === next) return
    st.processFilter = next
    if (st.enabled && st.activeTab === 'process') {
      void fetchSection(connId, 'process', true)
    }
  }

  /**
   * 按页签采集(REQ-15): 切到对应页签才请求对应段; 5s 内重复请求用缓存;
   * docker 页由 DockerTable 自行加载, 这里仅记录状态。
   */
  async function fetchSection(connId: string, tab: MonitorTab, force = false) {
    const st = stateOf(connId)
    if (!st) return
    const section = TAB_SECTIONS[tab]
    if (!section) return
    const meta = (st.sections[tab] ||= reactive<SectionMeta>({loading: false, loaded: false, error: '', lastAt: 0})) as SectionMeta
    // 定时刷新不叠加请求; 过滤词变化/手动刷新(force)允许发起新请求并靠序号丢弃过期响应
    if (meta.loading && !force) return
    if (!force && meta.loaded && Date.now() - meta.lastAt < SECTION_TTL) return
    const seqKey = connId + '|' + section
    const seq = (sectionSeq[seqKey] = (sectionSeq[seqKey] || 0) + 1)
    meta.loading = true
    try {
      // 防火墙页指定了查看类型时走专用接口(自动探测优先 firewalld)
      const fwKind = tab === 'firewall' ? firewallKindOf(connId) : ''
      const filter = section === 'processes' ? st.processFilter : ''
      const part = fwKind
        ? await MonitorFirewallSample(connId, fwKind)
        : await MonitorSample(st.sessionId, connId, [section], force, filter)
      if (sectionSeq[seqKey] !== seq) return
      if (part) {
        mergeSection(st, section, part)
        if (section === 'base') {
          record(st, part)
          st.error = ''
          st.lastAt = Date.now()
        }
      }
      meta.loaded = true
      meta.error = ''
      meta.lastAt = Date.now()
    } catch (e) {
      if (sectionSeq[seqKey] !== seq) return
      meta.error = String(e)
    } finally {
      if (sectionSeq[seqKey] === seq) meta.loading = false
    }
  }

  /** 切换当前页签: 触发按需采集并管理该页签的定时刷新 */
  function setActiveTab(connId: string, tab: MonitorTab) {
    const st = stateOf(connId)
    if (!st) return
    if (st.activeTab !== tab) {
      clearTabTimer(connId)
      st.activeTab = tab
    }
    if (!st.enabled) return
    if (tab === 'performance') {
      // 性能页由 base 轮询驱动, 无需额外采集
      if (!st.snap) void tick(connId)
      return
    }
    if (tab === 'docker') return
    void fetchSection(connId, tab, false)
    if (st.visible) scheduleTab(connId)
  }

  /** 开关监控。开启时立即采样 base 与当前页签段并进入轮询循环。 */
  function setEnabled(connId: string, on: boolean) {
    const st = stateOf(connId)
    if (!st) return
    st.enabled = on
    if (on) {
      if (st.visible) {
        void tick(connId)
        if (st.activeTab !== 'performance') setActiveTab(connId, st.activeTab)
      } else {
        clearTimer(connId)
      }
    } else {
      clearTimer(connId)
      clearTabTimer(connId)
      // 关闭监控视为一次会话结束, 重新开启时不可用提示重新展示
      clearDismissedUnavailable(connId)
    }
  }

  /** 前台/后台切换: 切走的标签暂停轮询, 返回后继续。 */
  function setVisible(connId: string, visible: boolean) {
    const st = stateOf(connId)
    if (!st) return
    st.visible = visible
    if (!visible) {
      clearTimer(connId)
      clearTabTimer(connId)
    } else if (st.enabled) {
      void tick(connId)
      if (st.activeTab !== 'performance' && st.activeTab !== 'docker') {
        void fetchSection(connId, st.activeTab, false)
        scheduleTab(connId)
      }
    }
  }

  /** 立即采样一次(手动刷新): 强制刷新 base 与当前页签段, 忽略缓存 */
  async function refreshNow(connId: string) {
    const st = stateOf(connId)
    if (!st) return
    st.loading = true
    try {
      const tab = st.activeTab || 'performance'
      const section = TAB_SECTIONS[tab] || 'base'
      // 防火墙页指定查看类型时: base 仍走常规采样, firewall 段走专用接口
      const fwKind = tab === 'firewall' ? firewallKindOf(connId) : ''
      if (fwKind) {
        const [basePart, fwPart] = await Promise.all([
          MonitorSample(st.sessionId, connId, ['base'], true, ''),
          MonitorFirewallSample(connId, fwKind)
        ])
        if (basePart) {
          mergeSection(st, 'base', basePart)
          record(st, basePart)
        }
        if (fwPart) {
          mergeSection(st, 'firewall', fwPart)
          const meta = (st.sections.firewall ||= reactive<SectionMeta>({loading: false, loaded: false, error: '', lastAt: 0})) as SectionMeta
          meta.loaded = true
          meta.error = ''
          meta.lastAt = Date.now()
        }
        st.error = ''
        st.lastAt = Date.now()
        return
      }
      const sections = section === 'base' ? ['base'] : ['base', section]
      const filter = section === 'processes' ? st.processFilter : ''
      const part = await MonitorSample(st.sessionId, connId, sections, true, filter)
      if (part) {
        mergeSection(st, 'base', part)
        if (section !== 'base') {
          mergeSection(st, section, part)
          const meta = (st.sections[tab] ||= reactive<SectionMeta>({loading: false, loaded: false, error: '', lastAt: 0})) as SectionMeta
          meta.loaded = true
          meta.error = ''
          meta.lastAt = Date.now()
        }
        record(st, part)
      }
      st.error = ''
      st.lastAt = Date.now()
    } catch (e) {
      st.error = String(e)
    } finally {
      st.loading = false
    }
  }

  /** 强制刷新指定页签(页签内刷新按钮) */
  async function refreshTab(connId: string, tab: MonitorTab) {
    const st = stateOf(connId)
    if (!st) return
    if (tab === 'performance') return refreshNow(connId)
    if (tab === 'docker') return
    const meta = (st.sections[tab] ||= reactive<SectionMeta>({loading: false, loaded: false, error: '', lastAt: 0})) as SectionMeta
    await fetchSection(connId, tab, true)
    if (meta.error) st.error = ''
  }

  /** 调整轮询间隔(毫秒), 生效于下一次采样。 */
  function setIntervalMs(connId: string, ms: number) {
    const st = stateOf(connId)
    if (!st) return
    st.intervalMs = Math.max(1000, ms)
    if (st.enabled && st.visible) {
      clearTimer(connId)
      schedule(connId)
      clearTabTimer(connId)
      if (st.activeTab !== 'performance' && st.activeTab !== 'docker') scheduleTab(connId)
    }
  }

  /** 关闭/断开连接: 停止轮询并释放状态。 */
  function stopMonitor(connId: string) {
    clearTimer(connId)
    clearTabTimer(connId)
    delete states.value[connId]
    delete firewallKinds.value[connId]
    clearDismissedUnavailable(connId)
  }

  return {
    states,
    dismissedUnavailable,
    firewallKinds,
    firewallKindOf,
    setFirewallKind,
    openMonitor,
    setEnabled,
    setVisible,
    refreshNow,
    refreshTab,
    fetchSection,
    setActiveTab,
    setProcessFilter,
    setIntervalMs,
    stopMonitor,
    tick,
    dismissUnavailable,
    isUnavailableDismissed,
    clearDismissedUnavailable
  }
})
