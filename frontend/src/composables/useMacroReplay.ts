// 宏回放(统一入口): 延时模式 = 按原延时 / 只有回车延时 / 未指定时回放前选择。
// MacroTree 与收藏栏共用, 避免两处回放逻辑分叉。
import {h, ref} from 'vue'
import {NRadioButton, NRadioGroup, useDialog, useMessage} from 'naive-ui'
import {activePaneTarget, execRawOnPane, paneEngine} from '@/utils/exec'
import {unescapeMacroKey} from '@/utils/macroKey'
import {model} from '../../wailsjs/go/models'

type Macro = model.MacroRecord

/** original=按录制延时; enter-only=仅回车键延时; ''=回放时再选。 */
export type ReplayDelayMode = 'original' | 'enter-only'
export type MacroDelayMode = ReplayDelayMode | ''

export const DELAY_MODE_OPTIONS: {label: string; value: MacroDelayMode}[] = [
  {label: '不选择（回放时再选）', value: ''},
  {label: '按原延时执行（录制时的延时时间）', value: 'original'},
  {label: '只有回车延时（其他键不延时）', value: 'enter-only'}
]

/** 回车键兼容: 控制字符 \r/\n、字面 "\r"/"\n" 或 "Enter"(含组合键, 如 "ls\r")。 */
function isEnterKey(keyChar: string): boolean {
  return /(\r|\n|\\r|\\n|Enter)/.test(keyChar)
}

/** 该事件是否需要等待延时。 */
function shouldDelay(keyChar: string, mode: ReplayDelayMode): boolean {
  return mode === 'original' || isEnterKey(keyChar)
}

/** 对指定 pane 回放宏(无弹窗, 模式由调用方给定), 返回实际发送的按键数。
 *  登录脚本自动执行走此函数, 不会中断流程询问用户。 */
export async function replayMacroOnPane(
  m: Macro,
  pane: Parameters<typeof execRawOnPane>[0],
  mode: ReplayDelayMode
): Promise<number> {
  let sent = 0
  for (const ev of m.events || []) {
    if (!ev.keyChar) continue
    const ms = Number(ev.delayMs) || 0
    if (ms > 0 && shouldDelay(ev.keyChar, mode)) {
      await new Promise((r) => setTimeout(r, ms))
    }
    await execRawOnPane(pane, unescapeMacroKey(ev.keyChar))
    sent++
  }
  return sent
}

export function useMacroReplay() {
  const dialog = useDialog()
  const message = useMessage()

  /** 宏未指定模式时, 回放前弹窗让用户选择本次模式(仅本次生效, 不改写宏)。 */
  function askDelayMode(): Promise<ReplayDelayMode | null> {
    const picked = ref<ReplayDelayMode>('original')
    return new Promise((resolve) => {
      let settled = false
      const finish = (v: ReplayDelayMode | null) => {
        if (settled) return
        settled = true
        resolve(v)
      }
      dialog.warning({
        title: '选择回放延时方式',
        content: () =>
          h('div', {class: 'flex flex-col gap-2 py-1'}, [
            h('div', {class: 'text-xs text-text-sub'}, '本次回放采用哪种延时方式？'),
            h(
              NRadioGroup,
              {
                value: picked.value,
                'onUpdate:value': (v: string) => (picked.value = v as ReplayDelayMode)
              },
              {
                default: () => [
                  h(NRadioButton, {value: 'original'}, {default: () => '按原延时执行'}),
                  h(NRadioButton, {value: 'enter-only'}, {default: () => '只有回车延时'})
                ]
              }
            )
          ]),
        positiveText: '开始回放',
        negativeText: '取消',
        onPositiveClick: () => finish(picked.value),
        onNegativeClick: () => finish(null)
      })
    })
  }

  /** 回放一个宏到当前激活终端窗格。 */
  async function replayMacro(m: Macro) {
    if (!m.events?.length) {
      message.warning('该宏没有按键事件')
      return
    }
    const t = activePaneTarget()
    if (!t.pane || !paneEngine(t.pane)) {
      message.warning('请先在右侧打开一个终端会话')
      return
    }
    if (!t.live) {
      message.warning(`「${t.pane.title}」尚未连接`)
      return
    }

    let mode = (m.replayDelayMode || '') as MacroDelayMode
    if (mode !== 'original' && mode !== 'enter-only') {
      const chosen = await askDelayMode()
      if (!chosen) return
      mode = chosen
    }

    const label = mode === 'original' ? '按原延时' : '仅回车延时'
    message.info(`回放「${m.name}」到 ${t.pane.title}（${label}）…`)
    const sent = await replayMacroOnPane(m, t.pane, mode)
    message.success(`回放完成(${sent} 键)`)
  }

  return {replayMacro, askDelayMode}
}
