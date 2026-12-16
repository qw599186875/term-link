/**
 * 应用内指针拖拽(替代 HTML5 drag/drop)。
 *
 * 背景: Wails v3(Windows/WebView2)下原生 HTML5 draggable 在部分环境不触发，
 * 导致会话/命令/宏/笔记树与收藏排序均无法拖动。这里统一改为 Pointer Events 实现:
 *   - 按下左键并移动超过阈值后开始拖拽, 纯点击/双击不受影响;
 *   - 拖动中显示跟随指针的浮层(ghost), 通过 data-tl-drop 找到落点并高亮;
 *   - 落点用 data-tl-drop-accept 声明可接受的负载类型(逗号分隔, 缺省为全部);
 *   - 落点在松手时派发冒泡的 tl-drop 自定义事件, detail 包含 payload / x / y / position;
 *   - 声明 data-tl-drop-sort="y" 的落点(如收藏排序)会按指针在元素上半/下半给出
 *     position = before | after, 并用 data-tl-drop-pos 驱动高亮线。
 *
 * 样式见 styles/index.css: .tl-drop-hover / [data-tl-drop-pos] / .tl-drag-ghost。
 */

export interface DragPayload {
  /** 负载类型, 用于与落点的 data-tl-drop-accept 匹配 */
  type: string
  /** 拖拽浮层显示文本 */
  label?: string
  [key: string]: unknown
}

export interface DropDetail {
  payload: DragPayload
  x: number
  y: number
  position: '' | 'before' | 'after'
}

/** 指针移动超过该距离(px)才判定为拖拽, 避免影响点击/双击。 */
const DRAG_THRESHOLD_PX = 5
const GHOST_OFFSET_PX = 12

interface ActiveDrag {
  payload: DragPayload
  ghost: HTMLElement
  hoverEl: HTMLElement | null
  capturedEl: Element | null
  sourceEl: Element | null
  pointerId: number
}

function findDropTarget(
  x: number,
  y: number,
  payloadType: string,
  sourceEl: Element | null
): HTMLElement | null {
  const under = document.elementFromPoint(x, y)
  if (!(under instanceof Element)) return null
  let el: HTMLElement | null = under.closest<HTMLElement>('[data-tl-drop]')
  while (el) {
    if (el === sourceEl) return null
    const accept = (el.dataset.tlDropAccept || '')
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean)
    if (!accept.length || accept.includes(payloadType)) return el
    el = el.parentElement?.closest<HTMLElement>('[data-tl-drop]') ?? null
  }
  return null
}

function sortPosition(el: HTMLElement, y: number): '' | 'before' | 'after' {
  if (el.dataset.tlDropSort !== 'y') return ''
  const rect = el.getBoundingClientRect()
  return y < rect.top + rect.height / 2 ? 'before' : 'after'
}

function setHover(active: ActiveDrag, next: HTMLElement | null, y: number) {
  if (next !== active.hoverEl) {
    if (active.hoverEl) {
      active.hoverEl.classList.remove('tl-drop-hover')
      delete active.hoverEl.dataset.tlDropPos
    }
    active.hoverEl = next
    if (next) next.classList.add('tl-drop-hover')
  }
  if (!active.hoverEl) return
  const pos = sortPosition(active.hoverEl, y)
  if (pos) active.hoverEl.dataset.tlDropPos = pos
  else delete active.hoverEl.dataset.tlDropPos
}

function createGhost(label?: string): HTMLElement {
  const ghost = document.createElement('div')
  ghost.className = 'tl-drag-ghost'
  ghost.textContent = label || '拖动'
  document.body.appendChild(ghost)
  return ghost
}

function moveGhost(ghost: HTMLElement, x: number, y: number) {
  ghost.style.transform = `translate3d(${x + GHOST_OFFSET_PX}px, ${y + GHOST_OFFSET_PX}px, 0)`
}

/** 真正发生拖拽后拦截紧随其后的 click/dblclick, 避免误触发行点击/打开。 */
export function suppressNextClick() {
  let timer = 0
  const remove = () => {
    window.removeEventListener('click', blocker, true)
    window.removeEventListener('dblclick', blocker, true)
    window.clearTimeout(timer)
  }
  const blocker = (e: MouseEvent) => {
    e.stopImmediatePropagation()
    e.preventDefault()
    remove()
  }
  window.addEventListener('click', blocker, true)
  window.addEventListener('dblclick', blocker, true)
  timer = window.setTimeout(remove, 0)
}

/**
 * 在 pointerdown 中调用, 开始一次待定拖拽。
 * 未超过阈值时只清理状态, 保留正常点击行为。
 */
export function startPointerDrag(ev: PointerEvent, payload: DragPayload): void {
  if (ev.button !== 0) return
  const target = ev.target instanceof Element ? ev.target : null
  // 按钮/输入框等交互控件上按下时不发起拖拽
  if (target?.closest('button, input, textarea, select, [data-no-drag]')) return

  const pointerId = ev.pointerId
  const startX = ev.clientX
  const startY = ev.clientY
  const sourceEl = ev.currentTarget instanceof Element ? ev.currentTarget : null
  const capturedEl = sourceEl
  let active: ActiveDrag | null = null
  let finished = false

  function cleanup() {
    if (finished) return
    finished = true
    window.removeEventListener('pointermove', onMove, true)
    window.removeEventListener('pointerup', onUp, true)
    window.removeEventListener('pointercancel', onCancel, true)
    window.removeEventListener('keydown', onKey, true)
    window.removeEventListener('blur', onCancel, true)
    if (active) {
      if (active.hoverEl) {
        active.hoverEl.classList.remove('tl-drop-hover')
        delete active.hoverEl.dataset.tlDropPos
      }
      active.ghost.remove()
      document.body.classList.remove('tl-pointer-dragging')
      if (active.capturedEl && active.capturedEl.hasPointerCapture?.(pointerId)) {
        try {
          active.capturedEl.releasePointerCapture(pointerId)
        } catch {
          // 指针捕获已释放时忽略
        }
      }
    }
    active = null
  }

  function ensureActive(e: PointerEvent): boolean {
    if (active) return true
    if (Math.hypot(e.clientX - startX, e.clientY - startY) < DRAG_THRESHOLD_PX) return false
    const ghost = createGhost(payload.label)
    moveGhost(ghost, e.clientX, e.clientY)
    document.body.classList.add('tl-pointer-dragging')
    if (capturedEl) {
      try {
        capturedEl.setPointerCapture(pointerId)
      } catch {
        // 不支持捕获时退化为普通 window 监听
      }
    }
    active = {payload, ghost, hoverEl: null, capturedEl, sourceEl, pointerId}
    return true
  }

  function onMove(e: PointerEvent) {
    if (e.pointerId !== pointerId || finished) return
    if (!ensureActive(e)) return
    e.preventDefault()
    const drag = active!
    moveGhost(drag.ghost, e.clientX, e.clientY)
    setHover(drag, findDropTarget(e.clientX, e.clientY, payload.type, sourceEl), e.clientY)
  }

  function finish(e: PointerEvent, cancelled: boolean) {
    if (e.pointerId !== pointerId || finished) return
    if (!active) {
      cleanup()
      return
    }
    e.preventDefault()
    const dropEl = cancelled ? null : findDropTarget(e.clientX, e.clientY, payload.type, sourceEl)
    const pos = dropEl ? sortPosition(dropEl, e.clientY) : ''
    const payloadToSend = active.payload
    cleanup()
    suppressNextClick()
    if (cancelled || !dropEl) return
    const detail: DropDetail = {payload: payloadToSend, x: e.clientX, y: e.clientY, position: pos}
    dropEl.dispatchEvent(new CustomEvent<DropDetail>('tl-drop', {detail, bubbles: true, cancelable: true}))
  }

  function onUp(e: PointerEvent) {
    finish(e, false)
  }

  function onCancel(e: PointerEvent | Event) {
    if ('pointerId' in e && (e as PointerEvent).pointerId !== pointerId) return
    if (active) {
      cleanup()
      suppressNextClick()
    } else {
      cleanup()
    }
  }

  function onKey(e: KeyboardEvent) {
    if (e.key === 'Escape') onCancel(e)
  }

  window.addEventListener('pointermove', onMove, {capture: true, passive: false})
  window.addEventListener('pointerup', onUp, true)
  window.addEventListener('pointercancel', onCancel, true)
  window.addEventListener('keydown', onKey, true)
  window.addEventListener('blur', onCancel, true)
}
