// 独立编辑窗口桥接: Wails v3 单进程多窗口下仍复用同一套 App 服务绑定,
// 通过 URL 中的窗口名(win)把读写与关闭绑定到后端登记的窗口上下文。
import {model} from '@/bridge/models'
import {
  EditorConfirmClose, EditorInfo, EditorReadFile, EditorSaveFile, EditorSetDirty, GetSettings
} from '../../bindings/termlink/backend/app/app'

/** 独立编辑窗口上下文(与后端 model.EditorWindowInfo 对应)。 */
export type EditorWindowInfo = model.EditorWindowInfo

/** 读取窗口上下文(标题/远端路径/连接 id)。 */
export function Info(win: string): Promise<model.EditorWindowInfo> {
  return EditorInfo(win)
}

/** 读取主窗口当前全局设置(皮肤/自动保存/上限等)。 */
export function Settings(): Promise<model.AppSettings> {
  return GetSettings()
}

/** 读取当前编辑窗口对应的远端文本文件。 */
export function ReadFile(win: string, maxBytes: number): Promise<model.SftpTextFile> {
  return EditorReadFile(win, maxBytes)
}

/** 保存当前编辑窗口对应的远端文本文件(连接/路径由后端固定为窗口上下文)。 */
export function SaveFile(win: string, req: model.SftpSaveRequest): Promise<model.SftpSaveResult> {
  return EditorSaveFile(win, req)
}

/** 标记未保存状态(主进程关闭窗口时据此拦截确认)。 */
export function SetDirty(win: string, dirty: boolean): Promise<void> {
  return EditorSetDirty(win, dirty)
}

/** 放行关闭(前端确认/保存完成后调用, 后端随即关闭该窗口)。 */
export function ConfirmClose(win: string): Promise<void> {
  return EditorConfirmClose(win)
}
