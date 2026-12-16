import {ref} from 'vue'
import {useMessage} from 'naive-ui'
import {ClipboardGetText} from '@/bridge'
import {useMultiExecStore} from '@/stores/multiExec'

/**
 * 多重粘贴统一入口(顶部按钮 / Ctrl+Shift+Insert / 右键菜单共用):
 * 读取剪贴板并按当前焦点窗口所在同步组粘贴到未排除窗口。
 */
export function useMultiPaste() {
  const multi = useMultiExecStore()
  const message = useMessage()
  const pasting = ref(false)

  async function pasteToGroup() {
    if (pasting.value) return
    if (!multi.active) {
      message.info('请先进入多窗口批量执行模式')
      return
    }
    pasting.value = true
    try {
      const text = await ClipboardGetText()
      if (!text) {
        message.warning('剪贴板为空')
        return
      }
      const r = await multi.pasteToFocusedGroup(text)
      if (r.sent > 0) {
        if (r.selfOnly) {
          message.info('当前窗口已排除, 仅粘贴到当前窗口')
        } else {
          const suffix = r.reason ? ` (${r.reason})` : ''
          message.success(`已粘贴到分组 ${r.group} 的 ${r.sent} 个同步窗口${suffix}`)
        }
      } else {
        message.warning(r.reason || '未发送到任何窗口')
      }
    } catch (e) {
      message.error('多重粘贴失败: ' + String(e))
    } finally {
      pasting.value = false
    }
  }

  return {pasting, pasteToGroup}
}
