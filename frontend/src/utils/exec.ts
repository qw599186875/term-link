// 向目标终端窗格注入文本/命令(供命令库执行、宏回放、收藏栏执行使用)。
import {LocalTermWrite, SerialWrite, SshWrite, TelnetWrite} from '@/bridge'
import {useTabStore} from '@/stores/tab'
import type {TabPane} from '@/stores/tab'

const encoder = new TextEncoder()

export type ExecEngine = 'ssh' | 'telnet' | 'serial' | 'local' | null

/** 判定窗格是哪种终端引擎; 不可写(如 sftp/note)返回 null。 */
export function paneEngine(p: TabPane | null): ExecEngine {
  if (!p) return null
  if (p.kind === 'local') return 'local'
  if (p.protocol === 'telnet') return 'telnet'
  if (p.protocol === 'serial') return 'serial'
  if (p.kind === 'session') return 'ssh'
  return null
}

/** 是否已连接(连接中/已连接), 用于命令执行前提示。 */
export function paneLive(p: TabPane | null): boolean {
  if (!p) return false
  return p.status === 'connected'
}

function writeTo(p: TabPane, data: number[]): Promise<void> {
  switch (paneEngine(p)) {
    case 'local':
      return LocalTermWrite(p.id, data)
    case 'telnet':
      return TelnetWrite(p.id, data)
    case 'serial':
      return SerialWrite(p.id, data)
    case 'ssh':
      return SshWrite(p.id, data)
    default:
      return Promise.reject(new Error('当前窗格不支持终端输入'))
  }
}

/** 整条命令 + 回车。 */
export function execOnPane(p: TabPane, text: string): Promise<void> {
  const s = text.endsWith('\r') ? text : text + '\r'
  return writeTo(p, Array.from(encoder.encode(s)))
}

/** 原样发送(宏回放按 keyChar 逐个发送, 不追加回车)。 */
export function execRawOnPane(p: TabPane, text: string): Promise<void> {
  return writeTo(p, Array.from(encoder.encode(text)))
}

/** 命令库/宏默认目标: 当前激活标签的首窗格。 */
export function activePaneTarget(): {pane: TabPane | null; engine: ExecEngine; live: boolean} {
  const pane = useTabStore().activePane
  return {pane, engine: paneEngine(pane), live: paneLive(pane)}
}
