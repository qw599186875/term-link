// 标签关闭统一入口: 含活动连接(已连接/连接中)的标签关闭前必须二次确认,
// 单个关闭与批量关闭(左/右/其他/全部)共用同一套判定与文案。
import {useDialog} from 'naive-ui'
import {useTabStore} from '@/stores/tab'
import type {TabItem} from '@/stores/tab'

export type BatchCloseAction = 'left' | 'right' | 'other' | 'all'

/** 标签是否含活动连接: 关闭这类标签会真正断开 SSH/Telnet/串口会话。 */
function tabLive(tab: TabItem | undefined): boolean {
  return Boolean(tab?.panes.some((p) => p.status === 'connected' || p.status === 'connecting'))
}

export function useTabClose() {
  const dialog = useDialog()
  const tabStore = useTabStore()

  /** 某批量动作会关闭的标签集合(用于确认文案与活动连接统计)。 */
  function candidates(action: BatchCloseAction, key: string): TabItem[] {
    const idx = tabStore.tabs.findIndex((t) => t.key === key)
    if (action === 'all') return [...tabStore.tabs]
    if (idx < 0) return []
    if (action === 'left') return tabStore.tabs.slice(0, idx)
    if (action === 'right') return tabStore.tabs.slice(idx + 1)
    return tabStore.tabs.filter((t) => t.key !== key) // other
  }

  /** 关闭单个标签: 无活动连接直接关, 否则二次确认。 */
  function closeTab(key: string) {
    const tab = tabStore.tabs.find((t) => t.key === key)
    if (!tab) return
    if (!tabLive(tab)) {
      tabStore.closeTab(key)
      return
    }
    dialog.warning({
      title: '关闭标签',
      content: `标签「${tab.title}」包含活动连接, 关闭将断开连接。确定关闭?`,
      positiveText: '关闭',
      negativeText: '取消',
      onPositiveClick: () => tabStore.closeTab(key)
    })
  }

  /** 批量关闭: 被关闭的标签中有活动连接时整体二次确认, 避免一次误断多个会话。 */
  function closeTabs(action: BatchCloseAction, key: string) {
    const list = candidates(action, key)
    if (!list.length) return
    const close = () => {
      if (action === 'left') tabStore.closeTabsToLeft(key)
      else if (action === 'right') tabStore.closeTabsToRight(key)
      else if (action === 'other') tabStore.closeOtherTabs(key)
      else tabStore.closeAllTabs()
    }
    const live = list.filter(tabLive)
    if (!live.length) {
      close()
      return
    }
    dialog.warning({
      title: '关闭标签',
      content: `将关闭 ${list.length} 个标签, 其中 ${live.length} 个含活动连接, 关闭会断开这些连接。确定继续?`,
      positiveText: '关闭',
      negativeText: '取消',
      onPositiveClick: close
    })
  }

  return {closeTab, closeTabs, candidates}
}
