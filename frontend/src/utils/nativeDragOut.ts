/**
 * 应用内发起系统拖出下载(从 SFTP 面板拖到桌面/资源管理器)期间的上传隔离。
 *
 * Wails v3 的启用文件拖入后会监听页面 drag 事件, 对带 data-file-drop-target 的落区加
 * file-drop-target-active 类; 系统拖出同样会产生拖拽事件, 导致面板误显示“松开上传”遮罩,
 * 甚至把拖出的路径回传为外部文件拖入触发二次上传。
 *
 * 这里在拖出期间:
 *   - 移除落区元素的 data-file-drop-target 属性并给 body 加 tl-native-drag-out 类;
 *   - 捕获阶段拦截 dragenter/dragover/drop, 避免运行时加类或触发 drop;
 *   - 结束后短暂保留宽限期, 忽略延迟到达的后端 tl-files-dropped 事件。
 */

const GRACE_MS = 400
let active = 0
let graceUntil = 0
let graceTimer = 0

/** 当前是否处于应用内拖出下载期间(含结束后的短暂宽限期)。 */
export function isNativeDragOutActive(): boolean {
  return active > 0 || Date.now() < graceUntil
}

/** 开始一次系统拖出: 返回幂等的结束函数(需在 finally 中调用)。 */
export function beginNativeDragOut(el: HTMLElement | null): () => void {
  active++
  if (graceTimer) {
    window.clearTimeout(graceTimer)
    graceTimer = 0
  }
  document.body.classList.add('tl-native-drag-out')

  const hadAttr = el?.hasAttribute('data-file-drop-target') ?? false
  if (el && hadAttr) el.removeAttribute('data-file-drop-target')

  const swallow = (e: Event) => {
    e.stopImmediatePropagation()
    if (e.type === 'dragover' || e.type === 'drop') e.preventDefault()
  }
  window.addEventListener('dragenter', swallow, true)
  window.addEventListener('dragover', swallow, true)
  window.addEventListener('drop', swallow, true)

  let ended = false
  return () => {
    if (ended) return
    ended = true
    active = Math.max(0, active - 1)
    window.removeEventListener('dragenter', swallow, true)
    window.removeEventListener('dragover', swallow, true)
    window.removeEventListener('drop', swallow, true)
    graceUntil = Date.now() + GRACE_MS
    if (active > 0) return

    document.body.classList.remove('tl-native-drag-out')
    if (el) {
      el.classList.remove('file-drop-target-active')
      if (hadAttr) el.setAttribute('data-file-drop-target', '')
    }
    graceTimer = window.setTimeout(() => {
      graceTimer = 0
      graceUntil = 0
    }, GRACE_MS)
  }
}
