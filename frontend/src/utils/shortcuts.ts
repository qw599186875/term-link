/**
 * 应用级快捷键注册表。
 * 菜单栏展示文案与全局键盘处理共用这一份定义, 避免「菜单写着 Ctrl+T, 实际没反应」。
 * 只收录与 shell/终端语义不冲突的组合: 命中后仍由调用方判断焦点(终端/输入框内不抢键)。
 */
export interface AppShortcut {
  /** 对应菜单 action key(与 MenuBar actionMap / AppShell onMenuAction 一致)。 */
  action: string
  /** 菜单栏展示文案, 同时用于提示。 */
  label: string
  ctrl?: boolean
  shift?: boolean
  alt?: boolean
  /** 单键(小写或 F1-F12), 匹配时统一转小写比较。 */
  key: string
}

/** 全部快捷键; 新增快捷键只需在此登记并在菜单项上取 hint。 */
export const APP_SHORTCUTS: readonly AppShortcut[] = [
  {action: 'terminal-new-ssh', label: 'Ctrl+T', ctrl: true, key: 't'},
  {action: 'terminal-close-tab', label: 'Ctrl+W', ctrl: true, key: 'w'},
  {action: 'terminal-multiexec', label: 'Ctrl+Shift+M', ctrl: true, shift: true, key: 'm'},
  {action: 'terminal-multi-paste', label: 'Ctrl+Shift+Insert', ctrl: true, shift: true, key: 'insert'},
  {action: 'session-new', label: 'Ctrl+N', ctrl: true, key: 'n'},
  {action: 'session-quick', label: 'Ctrl+K', ctrl: true, key: 'k'},
  {action: 'view-toggle-left', label: 'Ctrl+B', ctrl: true, key: 'b'},
  {action: 'app-quit', label: 'Alt+F4', alt: true, key: 'F4'}
]

/** 菜单栏展示用文案; 未登记的 action 返回空串(不显示 hint)。 */
export function shortcutHint(action: string): string {
  return APP_SHORTCUTS.find((s) => s.action === action)?.label || ''
}

/**
 * 把键盘事件匹配为 action key, 未命中返回空串。
 * 只认 Ctrl(Windows 下 Meta 等价)与 Alt; Shift 按注册项精确匹配。
 */
export function matchShortcut(ev: KeyboardEvent): string {
  if (ev.isComposing) return ''
  const ctrl = ev.ctrlKey || ev.metaKey
  const shift = ev.shiftKey
  const key = ev.key.toLowerCase()
  for (const s of APP_SHORTCUTS) {
    if (!!s.ctrl !== ctrl) continue
    if (!!s.alt !== ev.altKey) continue
    if (!!s.shift !== shift) continue
    if (s.key.toLowerCase() !== key) continue
    return s.action
  }
  return ''
}
