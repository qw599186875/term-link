import {ref} from 'vue'

/**
 * 快捷键焦点守卫:
 * 全局或窗格级快捷键在输入框、终端、模态弹窗内都不应抢占按键,
 * 否则会出现「在会话编辑页输入密码却触发终端 R/S/回车」一类误操作。
 */

/** 是否处于字符输入区(输入框/下拉/可编辑区)。 */
export function isTypingFocus(target: EventTarget | null): boolean {
  const el = target as HTMLElement | null
  if (!el?.closest) return false
  return Boolean(el.closest('input, textarea, select, [contenteditable="true"]'))
}

/** 是否处于输入区或 xterm 终端(终端保留 Ctrl+W/N/K 等原生语义)。 */
export function isEditingFocus(target: EventTarget | null): boolean {
  const el = target as HTMLElement | null
  if (!el?.closest) return false
  return Boolean(el.closest('input, textarea, select, [contenteditable="true"], .xterm'))
}

/** 是否存在可见的模态弹窗(naive-ui 的 modal/dialog/drawer 统一挂在 body 下)。 */
export function hasOpenModal(): boolean {
  const list = document.querySelectorAll<HTMLElement>('.n-modal, .n-dialog, .n-drawer')
  return Array.from(list).some((el) => el.getBoundingClientRect().width > 0)
}

/** 最近一次获得交互的终端窗格 id(分屏时用于判断停止态快捷键归属)。 */
const activeTermPane = ref('')

export function setActiveTermPane(paneId: string) {
  activeTermPane.value = paneId
}

export function isActiveTermPane(paneId: string): boolean {
  return activeTermPane.value === paneId
}
