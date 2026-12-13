/**
 * 终端命令历史(localStorage)。
 *
 * 只记录用户实际回车执行的整行命令, 供补全候选与内联建议使用:
 * - 最多 300 条, 去重置顶(最近执行在前)。
 * - 忽略空白行与以空格开头的行(shell 习惯: 这类命令不进历史, 常用于带密码的临时命令)。
 * - 只存本机浏览器存储, 不上传; 设置页会提示历史可能包含敏感参数。
 */
const KEY = 'tl.cmd-history.v1'
const MAX = 300
const MAX_LEN = 500

/** 读取命令历史(损坏或不存在时返回空数组)。 */
export function loadCommandHistory(): string[] {
  try {
    const raw = localStorage.getItem(KEY)
    if (!raw) return []
    const arr: unknown = JSON.parse(raw)
    if (!Array.isArray(arr)) return []
    return arr.filter((x): x is string => typeof x === 'string' && x.trim() !== '').slice(0, MAX)
  } catch {
    return []
  }
}

/**
 * 记录一条命令并返回新历史(去重置顶)。
 * 空白、空格开头、超长命令直接忽略, 不写存储。
 */
export function recordCommandHistory(cmd: string): string[] {
  const line = (cmd || '').replace(/[\r\n]+$/, '')
  if (!line.trim() || line.startsWith(' ') || line.length > MAX_LEN) return loadCommandHistory()
  const next = [line, ...loadCommandHistory().filter((x) => x !== line)].slice(0, MAX)
  try {
    localStorage.setItem(KEY, JSON.stringify(next))
  } catch {
    // 存储不可用/配额满: 仅影响下次会话的历史, 不打断输入
  }
  return next
}

/** 清空命令历史(设置页“清空历史”用)。 */
export function clearCommandHistory(): void {
  try {
    localStorage.removeItem(KEY)
  } catch {
    // 忽略
  }
}
