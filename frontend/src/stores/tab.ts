import {defineStore} from 'pinia'
import {computed, ref} from 'vue'

export type PanelKind =
  | 'session'
  | 'local'
  | 'sftp'
  | 'note'
  | 'monitor'
  | 'net-tools'
  | 'editor'
  | 'plugin'

export interface TabPane {
  id: string
  kind: PanelKind
  title: string
  /** 会话类连接 id(标签级会话)。连接引擎绑定用 */
  sessionId?: string
  /** SSH/SFTP 多账号: 当前窗格使用的账号下标(默认 0=默认账号), 标签右键可按账号重连。 */
  accountIndex?: number
  protocol?: string
  connectionId?: string
  status?: 'connecting' | 'connected' | 'disconnected' | 'error'
  color?: string
  /** 本地终端: cmd | powershell | wsl | gitbash | cygwin(可执行路径) | 自定义路径 */
  shell?: string
  /** WSL 发行版 */
  distro?: string
  /** 远程编辑器: 远端文件绝对路径。 */
  filePath?: string
  /** 远程编辑器形态: 内置编辑器 | 本机外部编辑器。 */
  editorMode?: 'inline' | 'external'
  /** 外部编辑会话 id(本机编辑器模式)。 */
  editId?: string
  /** 插件面板: 插件 id 与面板 id(面板内容由插件 schema 声明)。 */
  pluginId?: string
  panelId?: string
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

  /** 打开(或聚焦)一个标签。kind/sessionId 唯一聚焦, forceNew 时强制新建(同会话多开)。 */
  function openTab(opt: {
    kind: PanelKind
    title: string
    sessionId?: string
    protocol?: string
    color?: string
    shell?: string
    distro?: string
    connectionId?: string
    filePath?: string
    editorMode?: 'inline' | 'external'
    editId?: string
    pluginId?: string
    panelId?: string
    focusKey?: string
  }, forceNew = false): string {
    const {sessionId, protocol, connectionId} = opt
    const editorMode = opt.editorMode || 'inline'
    // 去重同时匹配 kind: 同一会话的终端标签与独立 SFTP 标签不能互相抢占;
    // 编辑器按 连接 + 文件路径 + 形态 去重, 同文件不重复开标签。
    const exists = forceNew ? undefined : tabs.value.find((t) => {
      if (opt.kind === 'plugin') {
        const pane = t.panes[0]
        return pane?.kind === 'plugin'
          && pane.pluginId === opt.pluginId
          && pane.panelId === opt.panelId
      }
      if (t.sessionId !== sessionId || sessionId === undefined) return false
      const pane = t.panes[0]
      if ((pane?.kind || 'session') !== opt.kind) return false
      if (opt.kind !== 'editor') return true
      return pane?.filePath === opt.filePath
        && (pane?.editorMode || 'inline') === editorMode
        && (pane?.connectionId || '') === (connectionId || '')
    })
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
      connectionId,
      filePath: opt.filePath,
      editorMode: opt.kind === 'editor' ? editorMode : undefined,
      editId: opt.editId,
      pluginId: opt.pluginId,
      panelId: opt.panelId,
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

  /** 复制(克隆)标签: 深拷贝 panes 重新分配 id, 追加到末尾并激活; 新 pane 状态 connecting。 */
  function cloneTab(key: string): string {
    const src = tabs.value.find((t) => t.key === key)
    if (!src) return ''
    const newKey = uid('t')
    const newPanes: TabPane[] = src.panes.map((p) => ({
      ...p,
      id: uid('p'),
      connectionId: undefined,
      status: 'connecting'
    }))
    tabs.value.push({
      key: newKey,
      title: src.title + ' 副本',
      sessionId: src.sessionId,
      panes: newPanes,
      splitDir: 'none'
    })
    activeKey.value = newKey
    return newKey
  }

  /** 重命名标签: 同时更新 panes[0].title 与 tab.title(避免拆窗格时名称分裂)。 */
  function renameTab(key: string, title: string) {
    const t = tabs.value.find((x) => x.key === key)
    if (!t) return
    const v = (title || '').trim()
    if (!v) return
    t.title = v
    for (const p of t.panes) p.title = v
  }

  /** 设置标签/窗格颜色, 用于 TabArea 标题点着色等。 */
  function setTabColor(key: string, color: string) {
    const t = tabs.value.find((x) => x.key === key)
    if (!t) return
    for (const p of t.panes) p.color = color
  }

  /** 关闭左侧所有标签。 */
  function closeTabsToLeft(key: string) {
    const idx = tabs.value.findIndex((t) => t.key === key)
    if (idx <= 0) return
    tabs.value.splice(0, idx)
    if (!tabs.value.some((t) => t.key === activeKey.value) && tabs.value.length) {
      activeKey.value = tabs.value[Math.max(0, tabs.value.length - 1)].key
    }
  }

  /** 关闭右侧所有标签。 */
  function closeTabsToRight(key: string) {
    const idx = tabs.value.findIndex((t) => t.key === key)
    if (idx < 0 || idx >= tabs.value.length - 1) return
    tabs.value.splice(idx + 1)
    if (!tabs.value.some((t) => t.key === activeKey.value) && tabs.value.length) {
      activeKey.value = tabs.value[idx].key
    }
  }

  /** 仅保留当前标签, 关闭其他全部。 */
  function closeOtherTabs(key: string) {
    const t = tabs.value.find((x) => x.key === key)
    if (!t) return
    tabs.value = [t]
    activeKey.value = key
  }

  /** 关闭全部标签。 */
  function closeAllTabs() {
    tabs.value = []
    activeKey.value = ''
  }

  /** 请求重连指定窗格: 派发事件由对应 TerminalView 接收, 复用原 pane.id 与原会话配置重建连接。 */
  function requestReconnect(paneId: string) {
    const pane = tabs.value.flatMap((t) => t.panes).find((p) => p.id === paneId)
    if (!pane) return
    window.dispatchEvent(new CustomEvent('tl-ssh-reconnect', {
      detail: {connId: pane.id, sessionId: pane.sessionId}
    }))
  }

  /** 当前激活标签的首窗格(命令执行/宏回放的终端目标)。 */
  const activePane = computed<TabPane | null>(() => {
    const tab = tabs.value.find((t) => t.key === activeKey.value)
    return tab?.panes[0] || null
  })

  return {
    tabs, activeKey, activePane,
    openTab, closeTab, activate, split, unsplit, updatePaneStatus, patchPane, requestReconnect,
    cloneTab, renameTab, setTabColor, closeTabsToLeft, closeTabsToRight, closeOtherTabs, closeAllTabs
  }
})
