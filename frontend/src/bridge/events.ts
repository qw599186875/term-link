import {Events} from '@wailsio/runtime'
import {EVT} from '@/types/events'
import type {
  AISshStreamPayload,
  AuthInfoPayload,
  DockerStreamDataPayload,
  DockerStreamExitPayload,
  LocalTermDataPayload,
  LocalTermStatusPayload,
  MonitorWindowClosedPayload,
  MqMessagePayload,
  PluginStatusPayload,
  SerialStatusPayload,
  SftpEditSessionPayload,
  SshShellReadyPayload,
  SshProgressPayload,
  SshStatusPayload,
  TerminalDataPayload,
  TelnetStatusPayload,
  TransferProgressPayload,
  UpdateProgressPayload,
  VncBellPayload,
  VncClipboardPayload,
  VncFramePayload,
  VncStatusPayload
} from '@/types/events'
export {EVT}

type Unsub = () => void

/** 通用订阅: Wails v3 回调收到事件对象, 取其 data 作为首个负载参数, 返回取消函数。 */
export function on<T>(name: string, cb: (payload: T) => void): Unsub {
  return Events.On(name, (ev) => cb(ev.data as T))
}

export const onSshStatus = (cb: (p: SshStatusPayload) => void) => on(EVT.sshStatus, cb)
export const onSshData = (cb: (p: TerminalDataPayload) => void) => on(EVT.sshData, cb)
export const onSshAuthRequest = (cb: (p: AuthInfoPayload) => void) =>
  on(EVT.sshAuthRequest, cb)
export const onSshShellReady = (cb: (p: SshShellReadyPayload) => void) =>
  on(EVT.sshShellReady, cb)
export const onSshProgress = (cb: (p: SshProgressPayload) => void) =>
  on(EVT.sshProgress, cb)
export const onTransferProgress = (cb: (p: TransferProgressPayload) => void) =>
  on(EVT.transferProgress, cb)
export const onLocalTermData = (cb: (p: LocalTermDataPayload) => void) =>
  on(EVT.localTermData, cb)
export const onLocalTermStatus = (cb: (p: LocalTermStatusPayload) => void) =>
  on(EVT.localTermStatus, cb)
export const onTelnetData = (cb: (p: TerminalDataPayload) => void) => on(EVT.telnetData, cb)
export const onTelnetStatus = (cb: (p: TelnetStatusPayload) => void) =>
  on(EVT.telnetStatus, cb)
export const onSerialData = (cb: (p: TerminalDataPayload) => void) => on(EVT.serialData, cb)
export const onSerialStatus = (cb: (p: SerialStatusPayload) => void) =>
  on(EVT.serialStatus, cb)
export const onSftpEditStatus = (cb: (p: SftpEditSessionPayload) => void) =>
  on(EVT.sftpEditStatus, cb)
export const onMqMessage = (cb: (p: MqMessagePayload) => void) => on(EVT.mqMessage, cb)
export const onDockerExecData = (cb: (p: DockerStreamDataPayload) => void) =>
  on(EVT.dockerExecData, cb)
export const onDockerExecExit = (cb: (p: DockerStreamExitPayload) => void) =>
  on(EVT.dockerExecExit, cb)
export const onDockerLogData = (cb: (p: DockerStreamDataPayload) => void) =>
  on(EVT.dockerLogData, cb)
export const onDockerLogExit = (cb: (p: DockerStreamExitPayload) => void) =>
  on(EVT.dockerLogExit, cb)
export const onVncStatus = (cb: (p: VncStatusPayload) => void) => on(EVT.vncStatus, cb)
export const onVncFrame = (cb: (p: VncFramePayload) => void) => on(EVT.vncFrame, cb)
export const onVncClipboard = (cb: (p: VncClipboardPayload) => void) => on(EVT.vncClipboard, cb)
export const onVncBell = (cb: (p: VncBellPayload) => void) => on(EVT.vncBell, cb)
export const onPluginStatus = (cb: (p: PluginStatusPayload) => void) => on(EVT.pluginStatus, cb)
export const onUpdateProgress = (cb: (p: UpdateProgressPayload) => void) =>
  on(EVT.updateProgress, cb)
/** 收到 .xsh 临时会话入队通知(无负载, 收到后调用 XshellTakeLaunches 取走)。 */
export const onXshellOpen = (cb: () => void) => on<unknown>(EVT.xshellOpen, () => cb())
/** SSH AI 助手流式过程事件(文本增量/步骤更新/进入确认节点)。 */
export const onAISshStream = (cb: (p: AISshStreamPayload) => void) => on(EVT.aiSshStream, cb)
/** 独立监控窗口已关闭: 主窗口据此清理该连接的监控状态(退出「监控中」)。 */
export const onMonitorWindowClosed = (cb: (p: MonitorWindowClosedPayload) => void) =>
  on(EVT.monitorWindowClosed, cb)
