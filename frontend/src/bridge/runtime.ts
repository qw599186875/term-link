// Wails v3 运行时兼容层: 让组件继续通过旧命名(Quit / ClipboardSetText 等)调用。
import {Application, Browser, Clipboard, Window} from '@wailsio/runtime'

/** 退出应用。 */
export function Quit(): void {
  void Application.Quit()
}

/** 读取剪贴板文本。 */
export function ClipboardGetText(): Promise<string> {
  return Clipboard.Text()
}

/** 写入剪贴板文本; 成功返回 true, 失败返回 false(兼容调用方对旧返回值的判断)。 */
export async function ClipboardSetText(text: string): Promise<boolean> {
  try {
    await Clipboard.SetText(text)
    return true
  } catch {
    return false
  }
}

/** 用系统默认浏览器打开外部链接; 浏览器预览环境无运行时能力时静默忽略。 */
export async function OpenExternalURL(url: string): Promise<void> {
  try {
    await Browser.OpenURL(url)
  } catch {
    // 仅用于管理后台的静态预览, 桌面运行时不应走到这里。
  }
}

/** 最小化当前窗口。 */
export function WindowMinimise(): void {
  void Window.Minimise()
}

/** 切换当前窗口最大化/还原。 */
export function WindowToggleMaximise(): Promise<void> {
  return Window.ToggleMaximise()
}
