// 统一的会话打开逻辑: 左侧会话树与 .xsh 临时会话共用, 保证聚焦/新建标签、SFTP 分流行为一致。
import {useSessionStore} from '@/stores/session'
import {useTabStore} from '@/stores/tab'
import {setSessionConn} from '@/utils/sessionConn'
import {protocolMeta} from '@/utils/protocol'
import {uid} from '@/utils/uid'
import {model} from '@/bridge/models'

type Session = model.SessionConfig

export interface SessionOpenNotifier {
  info: (content: string) => void
}

/**
 * 创建会话打开器: 返回 openSession(id, forceNew)。
 * 会话来源统一经 sessionStore.sessionById 解析(含内存临时会话)。
 */
export function createSessionOpener(message: SessionOpenNotifier) {
  const sessionStore = useSessionStore()
  const tabStore = useTabStore()

  /**
   * 聚焦已存在的同会话标签并给出反馈。
   * 返回 true 表示已处理(不再新建); SSH 标签处于断开/失败态时顺带发起重连。
   */
  function focusExistingTab(s: Session, kind: 'session' | 'sftp'): boolean {
    const tab = tabStore.tabs.find(
      (t) => t.sessionId === s.id && (t.panes[0]?.kind || 'session') === kind
    )
    if (!tab) return false
    tabStore.activate(tab.key)
    const pane = tab.panes[0]
    if (pane && (pane.status === 'error' || pane.status === 'disconnected') && s.protocol === 'ssh') {
      tabStore.requestReconnect(pane.id)
      message.info(`已切换到「${s.name}」, 正在重新连接`)
    } else if (pane?.status === 'connecting') {
      message.info(`「${s.name}」正在连接, 已切换到该标签`)
    } else {
      message.info(`「${s.name}」已在标签中打开`)
    }
    return true
  }

  /** 同会话多开时给标题加序号, 便于区分。 */
  function titleFor(s: Session, forceNew: boolean): string {
    if (!forceNew) return s.name
    const n = tabStore.tabs.filter((t) => t.sessionId === s.id).length + 1
    return n > 1 ? `${s.name} (${n})` : s.name
  }

  /**
   * 独立 SFTP: 直接开标签(无终端), 实际建连/失败重试/断线重连由 SftpSessionView 负责,
   * 失败原因原位展示在标签内(不再只弹 message 后无法重试)。
   */
  function openSftp(s: Session, forceNew: boolean): void {
    const id = `sftp-${uid()}`
    setSessionConn(s.id, id)
    tabStore.openTab({
      kind: 'sftp',
      sessionId: s.id,
      connectionId: id,
      title: `${titleFor(s, forceNew)} · SFTP`,
      protocol: 'sftp',
      color: protocolMeta('sftp').color
    }, forceNew)
  }

  async function openSession(id: string, forceNew = false) {
    const s = sessionStore.sessionById(id)
    if (!s) return
    // 独立 SFTP: 专用会话(无终端)
    if (s.protocol === 'sftp') {
      // 已有 SFTP 标签时直接聚焦, 避免重复建连并覆盖会话→连接映射
      if (!forceNew && focusExistingTab(s, 'sftp')) return
      openSftp(s, forceNew)
      return
    }
    // 已存在终端标签: 聚焦(断开态自动重连), 不重复建连
    if (!forceNew && focusExistingTab(s, 'session')) return
    const meta = protocolMeta(s.protocol)
    const key = tabStore.openTab({
      kind: 'session',
      sessionId: s.id,
      title: titleFor(s, forceNew),
      protocol: s.protocol,
      color: s.protocol === 'ssh' && s.username === 'root' ? '#F87171' : meta.color
    }, forceNew)
    // 非终端族(rdp/vnc/ftp/mosh…)由 PaneView 分发到对应视图,
    // 状态先落为 disconnected, 避免一直显示"连接中"。
    const pr = s.protocol
    if (pr !== 'ssh' && pr !== 'telnet' && pr !== 'serial') {
      const t = tabStore.tabs.find((x) => x.key === key)
      if (t?.panes[0]) tabStore.patchPane(t.panes[0].id, {status: 'disconnected'})
    }
  }

  return {openSession, focusExistingTab, titleFor}
}
