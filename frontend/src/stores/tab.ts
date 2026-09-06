import {defineStore} from 'pinia'
import {computed, ref} from 'vue'

export type PanelKind =
  | 'session'
  | 'local'
  | 'sftp'
  | 'note'
  | 'monitor'
  | 'net-tools'

export interface TabPane {
  id: string
  kind: PanelKind
  title: string
  /** 会话类连接 id(标签级会话)。连接引擎绑定用 */
  sessionId?: string
  protocol?: string
  connectionId?: string
  status?: 'connecting' | 'connected' | 'disconnected' | 'error'
  color?: string
  /** 本地终端: cmd | powershell | wsl | cygwin | 自定义路径 */
  shell?: string
  /** WSL 发行版 */
  distro?: string
}

export interface TabItem {
  key: string
  title: string
  panes: TabPane[]
  /** 分屏方向: none | h | v */
  splitDir: 'none' | 'h' | 'v'
  sessionId?: string
}

let seq = 0
const uid = (p: string) => `${p}${++seq}-${Date.now().toString(36)}`

/** 标签与分屏工作区状态。 */
export const useTabStore = defineStore('tab', () => {
  const tabs = ref<TabItem[]>([])
  const activeKey = ref('')

  function activate(key: string) {
    activeKey.value = key
  }

  /** 打开(或聚焦)一个标签。kind/sessionId 唯一聚焦, 否则新开。 */
  function openTab(opt: {
    kind: PanelKind
    title: string
    sessionId?: string
    protocol?: string
    color?: string
    shell?: string
    distro?: string
    focusKey?: string
  }): string {
    const {sessionId, protocol} = opt
    const exists = tabs.value.find(
      (t) => t.sessionId === sessionId && sessionId !== undefined
    )
    if (exists) {
      activate(exists.key)
      return exists.key
    }
    const key = uid('t')
    const pane: TabPane = {
      id: uid('p'),
      kind: opt.kind,
      title: opt.title,
      sessionId,
      protocol,
      color: opt.color,
      shell: opt.shell,
      distro: opt.distro,
      status: 'connecting'
    }
    tabs.value.push({key, title: opt.title, panes: [pane], splitDir: 'none', sessionId})
    activeKey.value = key
    return key
  }

  function closeTab(key: string) {
    const idx = tabs.value.findIndex((t) => t.key === key)
    if (idx < 0) return
    tabs.value.splice(idx, 1)
    if (activeKey.value === key) {
      const next = tabs.value[Math.min(idx, tabs.value.length - 1)]
      activeKey.value = next ? next.key : ''
    }
  }

  function updatePaneStatus(sessionId: string, status: TabPane['status']) {
    for (const t of tabs.value) {
      for (const p of t.panes) {
        if (p.sessionId === sessionId || p.id === sessionId) p.status = status
      }
    }
  }

  /** 更新指定窗格的状态/会话字段。 */
  function patchPane(paneId: string, patch: Partial<TabPane>) {
    for (const t of tabs.value) {
      const p = t.panes.find((x) => x.id === paneId)
      if (p) Object.assign(p, patch)
    }
  }

  /** 分屏: 在 activeKey 标签中新增一个窗格(复用会话连接信息, 引擎后置)。 */
  function split(dir: 'h' | 'v', opt: Partial<TabPane>) {
    const tab = tabs.value.find((t) => t.key === activeKey.value)
    if (!tab) return
    if (tab.panes.length >= 2) {
      // 简单模型: 再次分屏替换第二窗格
      tab.panes = tab.panes.slice(0, 1)
    }
    const base = tab.panes[0]
    tab.panes.push({
      id: uid('p'),
      kind: (opt.kind as PanelKind) || base.kind,
      title: opt.title || base.title,
      sessionId: opt.sessionId ?? base.sessionId,
      protocol: opt.protocol ?? base.protocol,
      status: 'connecting'
    })
    tab.splitDir = dir
  }

  /** 退出分屏: 第二个窗格转为独立标签。 */
  function unsplit() {
    const tab = tabs.value.find((t) => t.key === activeKey.value)
    if (!tab || tab.panes.length < 2 || tab.splitDir === 'none') return
    const extra = tab.panes.slice(1)
    tab.panes = tab.panes.slice(0, 1)
    tab.splitDir = 'none'
    for (const p of extra) {
      tabs.value.push({
        key: uid('t'),
        title: p.title,
        sessionId: p.sessionId,
        panes: [{...p, status: 'connecting' as const}],
        splitDir: 'none'
      })
    }
  }

  /** 当前激活标签的首窗格(命令执行/宏回放的终端目标)。 */
  const activePane = computed<TabPane | null>(() => {
    const tab = tabs.value.find((t) => t.key === activeKey.value)
    return tab?.panes[0] || null
  })

  return {
    tabs, activeKey, activePane,
    openTab, closeTab, activate, split, unsplit, updatePaneStatus, patchPane
  }
})
