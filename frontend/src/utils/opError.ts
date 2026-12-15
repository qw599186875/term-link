// 操作失败弹窗的统一状态与队列: 由 App.vue 挂载 OperationErrorDialog 渲染。
// 同一失败(标题+原因+对象相同)只提示一次; 同时出现多条时排队逐条确认。
import {ref} from 'vue'

export interface OperationErrorInfo {
  /** 弹窗标题, 如「上传失败」「修改权限失败」。 */
  title: string
  /** 失败原因(由 normalizeErrorReason 清理后展示)。 */
  reason: string
  /** 失败对象(文件名或远端/本地路径), 可选。 */
  target?: string
  /** 补充上下文(完整路径/建议), 可选。 */
  detail?: string
}

/** 待查看队列上限: 批量失败时避免无限堆积, 仅保留最近的提示。 */
const MAX_PENDING = 20

/** 当前正在显示的失败弹窗; null 表示隐藏。 */
export const activeOperationError = ref<OperationErrorInfo | null>(null)
/** 排队等待显示的失败数量(展示在弹窗底部提示)。 */
export const pendingOperationErrorCount = ref(0)

const pending: OperationErrorInfo[] = []

/** 提取可读错误原因: 去掉 "Error: " 前缀并兜底空原因。 */
export function normalizeErrorReason(e: unknown): string {
  let raw = ''
  if (e != null) {
    if (typeof e === 'string') raw = e
    else if (e instanceof Error) raw = e.message
    else raw = String(e)
  }
  const cleaned = raw.replace(/^\s*Error:\s*/i, '').trim()
  return cleaned || '未知错误(未返回具体原因)'
}

function sameError(a: OperationErrorInfo, b: OperationErrorInfo): boolean {
  return a.title === b.title && a.reason === b.reason && (a.target || '') === (b.target || '')
}

/** 显示操作失败弹窗; 未关闭前新错误排队等待。 */
export function showOperationError(info: OperationErrorInfo) {
  const next: OperationErrorInfo = {
    title: info.title || '操作失败',
    reason: normalizeErrorReason(info.reason),
    target: info.target,
    detail: info.detail
  }
  if (activeOperationError.value && sameError(activeOperationError.value, next)) return
  if (pending.some((x) => sameError(x, next))) return
  if (!activeOperationError.value) {
    activeOperationError.value = next
    return
  }
  if (pending.length >= MAX_PENDING) pending.shift()
  pending.push(next)
  pendingOperationErrorCount.value = pending.length
}

/** 便捷入口: 直接传异常对象, 自动提取原因。 */
export function showOpError(title: string, e: unknown, extra?: {target?: string; detail?: string}) {
  showOperationError({
    title,
    reason: normalizeErrorReason(e),
    target: extra?.target,
    detail: extra?.detail
  })
}

/** 关闭当前弹窗; 若队列中还有错误则显示下一条。 */
export function dismissOperationError() {
  activeOperationError.value = pending.shift() ?? null
  pendingOperationErrorCount.value = pending.length
}
