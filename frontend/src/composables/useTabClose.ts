// 标签关闭统一入口: 含活动连接(已连接/连接中)的标签关闭前必须二次确认,
// 单个关闭与批量关闭(左/右/其他/全部)共用同一套判定与文案。
import {useDialog} from 'naive-ui'
import {useTabStore} from '@/stores/tab'
import {useEditorStore} from '@/stores/editor'
import type {TabItem} from '@/stores/tab'

export type BatchCloseAction = 'left' | 'right' | 'other' | 'all'

/** 窗格是否持有真实连接: 编辑器/便签/监控等面板不参与"活动连接"判定。 */
function paneLive(pane: TabItem['panes'][number]): boolean {
  if (pane.kind !== 'session' && pane.kind !== 'local' && pane.kind !== 'sftp') return false
  return pane.status === 'connected' || pane.status === 'connecting'
}

/** 标签是否含活动连接: 关闭这类标签会真正断开 SSH/Telnet/串口会话。 */
function tabLive(tab: TabItem | undefined): boolean {
  return Boolean(tab?.panes.some(paneLive))
}

/** 标签是否含未保存的远程编辑内容(内置编辑器 dirty 标记)。 */
function tabDirty(tab: TabItem | undefined): boolean {
  return Boolean(tab?.panes.some((p) => p.kind === 'editor' && p.dirty))
}

/** 标签是否含本机编辑器会话: 关闭会结束编辑并删除本地副本, 必须确认。 */
function tabExternal(tab: TabItem | undefined): boolean {
  return Boolean(tab?.panes.some((p) => p.kind === 'editor' && p.editorMode === 'external'))
}

/** 关闭确认文案: 活动连接、未保存修改、本机编辑会话分别说明。 */
function closeReason(tab: TabItem | undefined): string {
  const parts: string[] = []
  if (tabLive(tab)) parts.push('包含活动连接, 关闭将断开连接')
  if (tabDirty(tab)) parts.push('含未保存的编辑内容')
  if (tabExternal(tab)) parts.push('含本机编辑会话, 关闭将结束编辑并删除本地副本')
  return parts.join(', ')
}

export function useTabClose() {
  const dialog = useDialog()
  const tabStore = useTabStore()
  const editorStore = useEditorStore()

  /** 标签关闭后结束对应的本机编辑会话(删除本地临时副本)。 */
  function cleanupEditors(tabs: TabItem[]) {
    for (const t of tabs) {
      for (const p of t.panes) {
        if (p.kind === 'editor' && p.editorMode === 'external' && p.editId) {
          void editorStore.close(p.editId)
        }
      }
    }
  }

  /** 某批量动作会关闭的标签集合(用于确认文案与活动连接统计)。 */
  function candidates(action: BatchCloseAction, key: string): TabItem[] {
    const idx = tabStore.tabs.findIndex((t) => t.key === key)
    if (action === 'all') return [...tabStore.tabs]
    if (idx < 0) return []
    if (action === 'left') return tabStore.tabs.slice(0, idx)
    if (action === 'right') return tabStore.tabs.slice(idx + 1)
    return tabStore.tabs.filter((t) => t.key !== key) // other
  }

  /** 关闭单个标签: 无活动连接且无未保存修改时直接关, 否则二次确认。 */
  function closeTab(key: string) {
    const tab = tabStore.tabs.find((t) => t.key === key)
    if (!tab) return
    const done = () => {
      tabStore.closeTab(key)
      cleanupEditors([tab])
    }
    const reason = closeReason(tab)
    if (!reason) {
      done()
      return
    }
    dialog.warning({
      title: '关闭标签',
      content: `标签「${tab.title}」${reason}。确定关闭?`,
      positiveText: '关闭',
      negativeText: '取消',
      onPositiveClick: done
    })
  }

  /** 批量关闭: 被关闭的标签中有活动连接或未保存修改时整体二次确认, 避免一次误操作。 */
  function closeTabs(action: BatchCloseAction, key: string) {
    const list = candidates(action, key)
    if (!list.length) return
    const close = () => {
      if (action === 'left') tabStore.closeTabsToLeft(key)
      else if (action === 'right') tabStore.closeTabsToRight(key)
      else if (action === 'other') tabStore.closeOtherTabs(key)
      else tabStore.closeAllTabs()
      cleanupEditors(list)
    }
    const live = list.filter(tabLive)
    const dirty = list.filter(tabDirty)
    const external = list.filter(tabExternal)
    if (!live.length && !dirty.length && !external.length) {
      close()
      return
    }
    const reasons: string[] = []
    if (live.length) reasons.push(`${live.length} 个含活动连接, 关闭会断开这些连接`)
    if (dirty.length) reasons.push(`${dirty.length} 个含未保存的编辑内容`)
    if (external.length) reasons.push(`${external.length} 个含本机编辑会话, 关闭会结束编辑并删除本地副本`)
    dialog.warning({
      title: '关闭标签',
      content: `将关闭 ${list.length} 个标签, 其中 ${reasons.join(', ')}。确定继续?`,
      positiveText: '关闭',
      negativeText: '取消',
      onPositiveClick: close
    })
  }

  return {closeTab, closeTabs, candidates}
}
