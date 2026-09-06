/** 输入弹窗单例注册与调用。由 App.vue 挂载 PromptDialog(Naive UI) 后注册, 全站统一走 Naive 弹层。 */

export interface PromptDialogInstance {
  open(opts: {title: string; message?: string; defaultValue?: string; placeholder?: string}): Promise<string | null>
}

const singleton = {current: null as PromptDialogInstance | null}

export function registerPromptDialog(instance: PromptDialogInstance) {
  singleton.current = instance
}

export function promptForInput(opts: {title: string; message?: string; defaultValue?: string; placeholder?: string}): Promise<string | null> {
  // 未注册即为接线缺陷: 显式抛错而非退回 window.prompt, 避免浏览器原生丑陋弹窗
  if (!singleton.current) {
    return Promise.reject(new Error('PromptDialog 未注册, 请确认 App.vue 已挂载并注册'))
  }
  return singleton.current.open(opts)
}
