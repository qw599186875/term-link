/**
 * AI 回复内容格式识别(纯函数, 不依赖 DOM / marked)。
 *
 * 不同模型/本地 Agent 的回复格式不统一: 有的直接返回 Markdown 文档,
 * 有的返回 JSON 文本, 有的虽返回 JSON 但外层是 CLI/工具协议包装
 * (如 {"content":"..."}、{"type":"result","result":"..."})。
 * 这里统一判断内容类型, 由 markdown.ts 的展示层分别按 Markdown 渲染
 * 或格式化为 JSON 代码块, 避免把 JSON 源码或转义后的 \n 直接当正文展示。
 */

/** 参与 JSON 解析的最大字符数; 超过后按普通 Markdown/文本处理, 避免界面卡顿。 */
const MAX_JSON_PARSE_LENGTH = 200_000

/** 解包包装文本的最大递归层数(防止异常内容无限嵌套)。 */
const MAX_UNWRAP_DEPTH = 2

/** 识别结果: Markdown 文本或已格式化的 JSON。 */
export type AiReplyContent =
  | {kind: 'markdown'; text: string}
  | {kind: 'json'; pretty: string}

interface PureJson {
  /** 解析后的 JSON 值(对象或数组)。 */
  value: unknown
  /** 2 空格缩进的 JSON 文本。 */
  pretty: string
}

/** 整段被 ```json / ```jsonc / ``` 代码围栏包裹时的匹配。 */
const OUTER_FENCE_RE = /^```[ \t]*([A-Za-z0-9_+-]*)[ \t]*\r?\n([\s\S]*?)\r?\n?```[ \t]*$/

/** 包装对象中允许出现的正文字段(按优先级取第一个非空字符串)。 */
const WRAPPER_TEXT_KEYS = ['content', 'text', 'answer', 'result', 'output', 'markdown', 'message'] as const

/**
 * 包装对象中允许伴随的协议/元信息字段。
 * 出现其它字段一律视为业务 JSON(如 {"sql":"...","explanation":"..."}), 不做解包。
 */
const WRAPPER_META_KEYS = new Set([
  'tool_calls', 'type', 'role', 'finish_reason', 'finishReason', 'stop_reason',
  'model', 'usage', 'id', 'status', 'reasoning', 'reasoning_content',
  'session_id', 'duration_ms', 'duration_api_ms', 'num_turns', 'is_error', 'subtype'
])

/**
 * 解析“纯 JSON 对象/数组”文本(允许整段被 json 代码围栏包裹)。
 * 解析失败、非对象/数组、超出长度上限均返回 null。
 */
function parsePureJson(src: string): PureJson | null {
  let body = (src || '').trim()
  if (!body) return null
  const fence = OUTER_FENCE_RE.exec(body)
  if (fence) {
    const lang = (fence[1] || '').toLowerCase()
    // 其它语言的代码块(```sql / ```bash 等)不按 JSON 处理
    if (lang && lang !== 'json' && lang !== 'jsonc') return null
    body = fence[2].trim()
  }
  if (body[0] !== '{' && body[0] !== '[') return null
  if (body.length > MAX_JSON_PARSE_LENGTH) return null
  try {
    const value: unknown = JSON.parse(body)
    if (value === null || typeof value !== 'object') return null
    return {value, pretty: JSON.stringify(value, null, 2)}
  } catch {
    return null
  }
}

/** 整段是 JSON 字符串字面量(双重编码, 如 "\"## 标题\\n...\"")时解出原文。 */
function decodeJsonString(src: string): string | null {
  const text = (src || '').trim()
  if (text.length < 2 || text[0] !== '"' || text[text.length - 1] !== '"') return null
  if (text.length > MAX_JSON_PARSE_LENGTH) return null
  try {
    const value: unknown = JSON.parse(text)
    return typeof value === 'string' ? value : null
  } catch {
    return null
  }
}

/**
 * 从常见 JSON 包装对象中提取正文文本。
 * 仅当对象键全部属于白名单(正文字段 + 协议元字段)、且只有一个非空正文字符串时解包;
 * 普通业务 JSON 返回 null, 由调用方按 JSON 代码块展示。
 */
function extractWrappedText(value: unknown): string | null {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return null
  const obj = value as Record<string, unknown>
  const keys = Object.keys(obj)
  if (!keys.length) return null
  for (const key of keys) {
    if (!WRAPPER_META_KEYS.has(key) && !(WRAPPER_TEXT_KEYS as readonly string[]).includes(key)) {
      return null
    }
  }
  let picked: string | null = null
  for (const key of WRAPPER_TEXT_KEYS) {
    const v = obj[key]
    if (typeof v !== 'string' || !v.trim()) continue
    // 同时存在多个非空正文字段时无法判断该展示哪一个, 按业务 JSON 展示
    if (picked !== null) return null
    picked = v
  }
  return picked
}

/**
 * 尝试把 JSON 文本格式化为 2 空格缩进文本。
 * 供 Markdown 中 ```json 代码块美化使用; 解析失败返回 null(调用方保持原文)。
 */
export function prettyJsonText(src: string): string | null {
  return parsePureJson(src)?.pretty ?? null
}

/** 识别 AI 回复内容: 返回 Markdown 文本或已格式化的 JSON。 */
export function parseAiReply(src: string): AiReplyContent {
  return classifyAiReply(src || '', 0)
}

function classifyAiReply(src: string, depth: number): AiReplyContent {
  const text = (src || '').trim()
  if (!text) return {kind: 'markdown', text: ''}

  // 1) 整段是 JSON 字符串字面量(双重编码): 解码后继续判断类型
  if (depth < MAX_UNWRAP_DEPTH) {
    const decoded = decodeJsonString(text)
    if (decoded !== null && decoded !== text) {
      return classifyAiReply(decoded, depth + 1)
    }
  }

  // 2) 非纯 JSON: 按 Markdown 渲染
  const parsed = parsePureJson(text)
  if (!parsed) return {kind: 'markdown', text: src || ''}

  // 3) 常见包装对象({content} / {type:"result", result} 等): 解包后递归判断
  if (depth < MAX_UNWRAP_DEPTH) {
    const wrapped = extractWrappedText(parsed.value)
    if (wrapped !== null) {
      const inner = classifyAiReply(wrapped, depth + 1)
      // 解包结果为空时回退展示原始 JSON, 避免出现空白气泡
      if (inner.kind === 'json' || inner.text.trim() !== '') return inner
    }
  }

  // 4) 普通 JSON 对象/数组: 格式化后以代码块展示
  return {kind: 'json', pretty: parsed.pretty}
}
