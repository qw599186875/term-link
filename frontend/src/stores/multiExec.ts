import {computed, reactive, ref, watch} from 'vue'
import {defineStore} from 'pinia'
import {useTabStore} from '@/stores/tab'
import type {TabPane} from '@/stores/tab'
import {execRawOnPane, paneEngine, paneLive} from '@/utils/exec'
import {computeGrid, type ColumnPref} from '@/utils/multiLayout'

export type SyncGroup = 'A' | 'B' | 'C' | 'D'
export const SYNC_GROUPS: readonly SyncGroup[] = ['A', 'B', 'C', 'D']

export interface MultiPaneConfig {
  group: SyncGroup
  excluded: boolean
}

export interface PasteResult {
  sent: number
  group: SyncGroup | null
  selfOnly: boolean
  reason?: string
}

const COLUMN_PREF_KEY = 'tl.multi.columns'

function loadColumnPref(): ColumnPref {
  try {
    const raw = localStorage.getItem(COLUMN_PREF_KEY)
    if (raw === 'auto') return 'auto'
    const n = Number(raw)
    if (n === 1 || n === 2 || n === 3 || n === 4) return n
  } catch {
    /* localStorage 不可用时回落默认 */
  }
  return 'auto'
}

/**
 * 多窗口批量执行运行态:
 * 选中已打开的 SSH 窗格平铺展示, 同组窗口之间同步键盘输入与多重粘贴。
 * 不修改 tab 结构, 进入/退出仅切换视图状态, 保持 TerminalView 常驻不断连。
 */
export const useMultiExecStore = defineStore('multiExec', () => {
  const tabStore = useTabStore()

  const active = ref(false)
  const selectedIds = ref<string[]>([])
  const paneConfig = reactive<Record<string, MultiPaneConfig>>({})
  const focusedPaneId = ref('')
  const columnPref = ref<ColumnPref>(loadColumnPref())

  const allPanes = computed<TabPane[]>(() => tabStore.tabs.flatMap((t) => t.panes))

  /** 按选择顺序解析存在的窗格, 自动过滤已关闭/已不存在的窗格。 */
  const selectedPanes = computed<TabPane[]>(() => {
    const map = new Map<string, TabPane>()
    for (const p of allPanes.value) map.set(p.id, p)
    const list: TabPane[] = []
    const seen = new Set<string>()
    for (const id of selectedIds.value) {
      if (seen.has(id)) continue
      const p = map.get(id)
      if (!p) continue
      seen.add(id)
      list.push(p)
    }
    return list
  })

  const grid = computed(() => computeGrid(selectedPanes.value.length, columnPref.value))
  const selectedCount = computed(() => selectedPanes.value.length)

  function ensureConfig(id: string): MultiPaneConfig {
    let c = paneConfig[id]
    if (!c) {
      paneConfig[id] = {group: 'A', excluded: false}
      c = paneConfig[id]
    }
    return c
  }

  function configOf(id: string): MultiPaneConfig {
    return ensureConfig(id)
  }

  function setGroup(paneId: string, group: SyncGroup) {
    ensureConfig(paneId).group = group
  }

  function setExcluded(paneId: string, excluded: boolean) {
    ensureConfig(paneId).excluded = excluded
  }

  function setFocused(paneId: string) {
    if (!active.value) return
    if (!selectedIds.value.includes(paneId)) return
    focusedPaneId.value = paneId
  }

  function setColumnPref(pref: ColumnPref) {
    columnPref.value = pref
    try {
      localStorage.setItem(COLUMN_PREF_KEY, String(pref))
    } catch {
      /* 忽略持久化失败 */
    }
  }

  /** 进入多窗口批量执行: 仅接受已打开的 SSH 窗格, 默认全部 A 组且参与同步。 */
  function enter(ids: string[]): boolean {
    const map = new Map<string, TabPane>()
    for (const p of allPanes.value) map.set(p.id, p)
    const uniq: string[] = []
    const seen = new Set<string>()
    for (const id of ids) {
      if (seen.has(id)) continue
      const p = map.get(id)
      if (!p || paneEngine(p) !== 'ssh') continue
      seen.add(id)
      uniq.push(id)
    }
    if (!uniq.length) return false
    for (const k of Object.keys(paneConfig)) delete paneConfig[k]
    for (const id of uniq) paneConfig[id] = {group: 'A', excluded: false}
    selectedIds.value = uniq
    focusedPaneId.value = uniq.find((id) => {
      const p = map.get(id)
      return Boolean(p && paneLive(p))
    }) || uniq[0]
    active.value = true
    return true
  }

  /** 退出模式: 仅清理运行态, 不触碰标签与连接。 */
  function exit() {
    active.value = false
    selectedIds.value = []
    focusedPaneId.value = ''
    for (const k of Object.keys(paneConfig)) delete paneConfig[k]
  }

  /** 源窗口之外, 同组、未排除、已连接的同步目标。 */
  function syncTargets(sourceId: string, includeSource: boolean): TabPane[] {
    const sourceCfg = paneConfig[sourceId]
    if (!sourceCfg || sourceCfg.excluded) return []
    const list: TabPane[] = []
    for (const p of selectedPanes.value) {
      if (!includeSource && p.id === sourceId) continue
      const c = paneConfig[p.id]
      if (!c || c.excluded) continue
      if (c.group !== sourceCfg.group) continue
      if (!paneLive(p)) continue
      list.push(p)
    }
    return list
  }

  /** 键盘输入同步: 源窗口未排除时原样转发到同组其他已连接窗口。 */
  function dispatchInput(sourceId: string, data: string) {
    if (!active.value || !data) return
    if (!selectedIds.value.includes(sourceId)) return
    const cfg = paneConfig[sourceId]
    if (!cfg || cfg.excluded) return
    const targets = syncTargets(sourceId, false)
    for (const p of targets) {
      void execRawOnPane(p, data).catch((e) => {
        console.error('多窗口输入同步失败', p.title || p.id, e)
      })
    }
  }

  /**
   * 多重粘贴: 以当前焦点窗口所在组为范围, 粘贴到同组未排除且已连接的窗口(含焦点自身)。
   * 焦点窗口被排除时只粘贴到自身, 不向任何其他窗口发送。
   */
  async function pasteToFocusedGroup(text: string): Promise<PasteResult> {
    if (!active.value) return {sent: 0, group: null, selfOnly: false, reason: '未处于多窗口批量执行模式'}
    if (!text) return {sent: 0, group: focusedConfigGroup(), selfOnly: false, reason: '剪贴板为空'}
    const focusId = focusedPaneId.value || selectedPanes.value.find((p) => paneLive(p))?.id || ''
    const source = selectedPanes.value.find((p) => p.id === focusId)
    if (!source) {
      return {sent: 0, group: null, selfOnly: false, reason: '请先点击要作为同步源的窗口'}
    }
    const cfg = ensureConfig(source.id)
    if (cfg.excluded) {
      if (!paneLive(source)) {
        return {sent: 0, group: cfg.group, selfOnly: true, reason: '当前焦点窗口未连接'}
      }
      try {
        await execRawOnPane(source, text)
        return {sent: 1, group: cfg.group, selfOnly: true}
      } catch (e) {
        return {sent: 0, group: cfg.group, selfOnly: true, reason: `粘贴失败: ${String(e)}`}
      }
    }
    const targets = syncTargets(source.id, true)
    if (!targets.length) {
      return {sent: 0, group: cfg.group, selfOnly: false, reason: `分组 ${cfg.group} 没有已连接的同步窗口`}
    }
    let sent = 0
    let failed = 0
    await Promise.all(targets.map(async (p) => {
      try {
        await execRawOnPane(p, text)
        sent++
      } catch (e) {
        failed++
        console.error('多窗口多重粘贴失败', p.title || p.id, e)
      }
    }))
    return {
      sent,
      group: cfg.group,
      selfOnly: false,
      reason: failed ? `${failed} 个窗口写入失败` : undefined
    }
  }

  function focusedConfigGroup(): SyncGroup | null {
    const cfg = focusedPaneId.value ? paneConfig[focusedPaneId.value] : undefined
    return cfg ? cfg.group : null
  }

  // 选中窗格被关闭/移除时清理焦点; 全部移除则自动退出模式。
  watch(selectedCount, (n) => {
    if (!active.value) return
    if (n === 0) {
      exit()
      return
    }
    if (focusedPaneId.value && !selectedPanes.value.some((p) => p.id === focusedPaneId.value)) {
      focusedPaneId.value = selectedPanes.value.find((p) => paneLive(p))?.id || selectedPanes.value[0]?.id || ''
    }
  })

  return {
    active, selectedIds, paneConfig, focusedPaneId, columnPref,
    selectedPanes, selectedCount, grid,
    configOf, setGroup, setExcluded, setFocused, setColumnPref,
    enter, exit, dispatchInput, pasteToFocusedGroup
  }
})
