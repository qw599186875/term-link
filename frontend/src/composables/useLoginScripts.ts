// 登录脚本: shell 就绪后按顺序执行命令库命令或宏, 宏按保存的延时模式回放且不弹窗。
import {useMessage} from 'naive-ui'
import {useSessionStore} from '@/stores/session'
import {execOnPane} from '@/utils/exec'
import {replayMacroOnPane, type ReplayDelayMode} from '@/composables/useMacroReplay'
import type {TabPane} from '@/stores/tab'

export function useLoginScripts() {
  const message = useMessage()
  const sessionStore = useSessionStore()

  /** 在指定 pane 顺序执行会话的登录脚本; 任一项失败即停止, 不算连接失败。 */
  async function runLoginScripts(pane: TabPane, sessionId: string) {
    const s = sessionStore.sessionById(sessionId)
    const scripts = s?.loginScripts || []
    if (!scripts.length) return

    // Shell 刚启动, 留一点时间让远端提示符先落地再注入命令。
    await new Promise((r) => setTimeout(r, 300))
    let done = 0
    for (const ref of scripts) {
      if (ref.type === 'command') {
        const c = sessionStore.commands.find((x) => x.id === ref.refId)
        if (!c) {
          message.warning('登录脚本引用的命令已不存在, 停止执行')
          return
        }
        if (!c.command) continue
        let failed = false
        await execOnPane(pane, c.command).catch((e) => {
          console.error('登录脚本命令执行失败', e)
          failed = true
        })
        if (failed) {
          message.error(`登录脚本「${c.name}」执行失败, 已停止后续项`)
          return
        }
        done++
      } else if (ref.type === 'macro') {
        const m = sessionStore.macros.find((x) => x.id === ref.refId)
        if (!m) {
          message.warning('登录脚本引用的宏已不存在, 停止执行')
          return
        }
        // 未指定延时模式时自动执行按原延时, 不弹窗询问。
        const mode: ReplayDelayMode = m.replayDelayMode === 'enter-only' ? 'enter-only' : 'original'
        let failed = false
        await replayMacroOnPane(m, pane, mode).catch((e) => {
          console.error('登录脚本宏执行失败', e)
          failed = true
        })
        if (failed) {
          message.error(`登录脚本「${m.name}」执行失败, 已停止后续项`)
          return
        }
        done++
      } else if (ref.type === 'inline') {
        // 内联脚本: 逐行发送, 每行留 150ms 让远端执行完毕再发下一行。
        // 保留行首缩进与中间空行(对 heredoc / 缩进敏感的 shell 片段有意义),
        // 统一换行符后只裁掉末尾的空行, 避免多发无意义的回车。
        const lines = (ref.content || '').replace(/\r\n/g, '\n').split('\n')
        while (lines.length && lines[lines.length - 1].trim() === '') lines.pop()
        for (const line of lines) {
          let failed = false
          await execOnPane(pane, line).catch((e) => {
            console.error('登录脚本内联命令执行失败', e)
            failed = true
          })
          if (failed) {
            message.error('登录脚本自定义命令执行失败, 已停止后续项')
            return
          }
          await new Promise((r) => setTimeout(r, 150))
        }
        if (lines.length) done++
      }
    }
    if (done) message.info(`登录脚本已执行 ${done} 项`)
  }

  return {runLoginScripts}
}
