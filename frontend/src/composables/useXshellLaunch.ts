// .xsh 临时会话接入: 消费后端通过命令行(xshell.exe xxx.xsh 兼容)入队的启动记录,
// 注册为内存临时会话并打开标签; 关闭标签后自动清理, 不落盘、不出现在会话树。
import {onBeforeUnmount, onMounted, watch} from 'vue'
import {useMessage} from 'naive-ui'
import {onXshellOpen, XshellTakeLaunches} from '@/bridge'
import {useSessionStore} from '@/stores/session'
import {useTabStore} from '@/stores/tab'
import {createSessionOpener} from '@/utils/sessionOpen'

export function useXshellLaunch() {
  const message = useMessage()
  const sessionStore = useSessionStore()
  const tabStore = useTabStore()
  const opener = createSessionOpener(message)
  let offEvent: (() => void) | null = null
  let consuming = false

  async function consume() {
    if (consuming) return
    consuming = true
    try {
      const launches = (await XshellTakeLaunches()) || []
      for (const item of launches) {
        const name = item?.session?.name || item?.sourcePath || 'Xshell 会话'
        if (item?.error) {
          message.error(`无法打开 Xshell 会话「${name}」: ${item.error}`)
          continue
        }
        if (item?.warning) {
          message.warning(`Xshell 会话「${name}」: ${item.warning}`)
        }
        if (item?.session?.id) {
          sessionStore.registerEphemeral(item.session)
          await opener.openSession(item.session.id, true)
        }
      }
    } catch (e) {
      message.error(`读取 Xshell 启动参数失败: ${e instanceof Error ? e.message : String(e)}`)
    } finally {
      consuming = false
    }
  }

  /** 当前所有标签引用的会话 id(用于清理不再被引用的临时会话)。 */
  function referencedIds(): string {
    const ids: string[] = []
    for (const tab of tabStore.tabs) {
      if (tab.sessionId) ids.push(tab.sessionId)
      for (const pane of tab.panes) {
        if (pane.sessionId) ids.push(pane.sessionId)
      }
    }
    return ids.join('\u0001')
  }

  watch(referencedIds, (joined) => {
    sessionStore.pruneEphemeral(joined ? joined.split('\u0001') : [])
  })

  onMounted(() => {
    offEvent = onXshellOpen(() => { void consume() })
    // 首次启动时后端可能在界面挂载前就已入队, 挂载后主动消费一次。
    void consume()
  })
  onBeforeUnmount(() => {
    offEvent?.()
    offEvent = null
  })

  return {consume}
}
