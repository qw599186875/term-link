// 独立编辑窗口子进程专用桥接: 直接调用 Wails 运行时注入的 window.go.editorwin.App。
// 注意: wails dev 只按主程序的 Bind 生成 wailsjs/go/app, 不会生成 editorwin 绑定;
// 子进程按自己的 Bind(editorwin.App) 由 Wails 运行时注入, 因此这里不做静态文件导入。
import {model} from '../../wailsjs/go/models'

/** 独立编辑窗口上下文(与后端 model.EditorWindowInfo 对应)。 */
export interface EditorWindowInfo {
  title: string
  remotePath: string
  connId: string
  sessionId?: string
}

type EditorWindowBinding = Record<string, (...args: unknown[]) => Promise<unknown>>

/** 调用子进程绑定的方法; 绑定缺失时返回明确错误, 避免抛出难以定位的 TypeError。 */
function call<T>(name: string, ...args: unknown[]): Promise<T> {
  const g = (window as unknown as {
    go?: {editorwin?: {App?: EditorWindowBinding}}
  }).go
  const fn = g?.editorwin?.App?.[name]
  if (!fn) {
    return Promise.reject(new Error(`编辑窗口绑定不可用: editorwin.App.${name}`))
  }
  return fn(...args) as Promise<T>
}

/** 窗口上下文(标题/远端路径/连接 id)。 */
export function Info(): Promise<EditorWindowInfo> {
  return call<EditorWindowInfo>('Info')
}

/** 读取主窗口当前全局设置(皮肤/自动保存/上限等)。 */
export function Settings(): Promise<model.AppSettings> {
  return call<model.AppSettings>('Settings')
}

/** 经主窗口读取远端文本文件。 */
export function ReadFile(maxBytes: number): Promise<model.SftpTextFile> {
  return call<model.SftpTextFile>('ReadFile', maxBytes)
}

/** 经主窗口保存远端文本文件(连接/路径由主进程固定为窗口上下文)。 */
export function SaveFile(req: model.SftpSaveRequest): Promise<model.SftpSaveResult> {
  return call<model.SftpSaveResult>('SaveFile', req)
}

/** 标记未保存状态(主进程关闭窗口时据此拦截确认)。 */
export function SetDirty(dirty: boolean): Promise<void> {
  return call<void>('SetDirty', dirty)
}

/** 放行关闭(前端确认/保存完成后调用)。 */
export function ConfirmClose(): Promise<void> {
  return call<void>('ConfirmClose')
}

/** 退出编辑窗口。 */
export function Quit(): Promise<void> {
  return call<void>('Quit')
}

/** 探测主窗口是否仍在线。 */
export function Ping(): Promise<boolean> {
  return call<boolean>('Ping')
}
