/**
 * SSH AI 助手任务(对话线程)的本地持久化与工具函数。
 * 每个 SSH 会话可维护多个独立任务: 各自保存消息记录、模式、Provider/模型与终端上下文开关。
 * 数据按会话配置 ID 隔离存入 localStorage; 保存前裁剪过长内容与数量, 避免超出浏览器配额。
 */
export type SshAiMode = 'suggest' | 'standard' | 'full'

function normalizeMode(v: unknown): SshAiMode {
  return v === 'standard' || v === 'full' ? v : 'suggest'
}

/** 待用户确认执行的命令卡片(写操作 / 危险操作 / 强制拒绝)。 */
export interface SshAiCommand {
  command: string
  /** normal | write | destructive | deny */
  risk: string
  note?: string
}

/** 自动执行的命令步骤(建议模式只读查询 / 标准模式全部执行 / 技能加载步骤 / 插件 AI 工具调用 / 能力包调用)。 */
export interface SshAiStep {
  /** 步骤唯一标识(流式事件用于原位上更新) */
  id?: string
  /** exec(shell 命令, 默认) | skill(加载技能步骤, command 为技能名称) | plugin(插件 AI 工具, command 为工具标题) | capability(能力包发现/预览/执行, command 为能力名称) */
  kind?: string
  /** 技能步骤对应的技能 ID */
  skillId?: string
  /** 插件工具步骤所属插件 ID / 名称 */
  pluginId?: string
  pluginName?: string
  /** 插件工具短名(不含宿主前缀) */
  toolName?: string
  /** 能力包步骤对应的能力 ID / 名称 */
  capabilityId?: string
  capabilityName?: string
  /** 能力预览步骤(只读, 不产生实际变更) */
  preview?: boolean
  command: string
  risk?: string
  /** 建议模式下自动执行的只读查询 */
  readOnly?: boolean
  status: string
  output?: string
  error?: string
  durationMs?: number
}

/** 界面上展示的一条消息。 */
export interface SshAiMsg {
  id: number
  role: 'user' | 'assistant'
  content: string
  /** 推理/中间过程文本(折叠展示, 与最终回答分开) */
  process?: string
  /** 用户消息显式选择的技能名称(仅用于气泡展示) */
  skill?: string
  commands?: SshAiCommand[]
  steps?: SshAiStep[]
  cancelled?: boolean
  providerName?: string
  model?: string
}

/** 一个独立的 AI 对话任务。 */
export interface SshAiTask {
  id: string
  title: string
  createdAt: number
  updatedAt: number
  messages: SshAiMsg[]
  mode: SshAiMode
  providerId: string
  model: string
  includeContext: boolean
}

/** 单会话最多保留的任务数(超出时丢弃最旧的)。 */
export const SSH_AI_MAX_TASKS = 20
/** 单个任务持久化时最多保留的消息条数(超出时丢弃最早的)。 */
export const SSH_AI_MAX_PERSIST_MSGS = 60
/** 持久化时单条命令脚本的最大字符数。 */
const PERSIST_COMMAND_LIMIT = 8000
/** 持久化时单条命令输出的最大字符数。 */
const PERSIST_OUTPUT_LIMIT = 3000
/** 持久化时单条文本回复的最大字符数。 */
const PERSIST_CONTENT_LIMIT = 12000
/** 持久化时保留的最近步骤数。 */
const PERSIST_STEP_LIMIT = 20

const TASK_STORAGE_PREFIX = 'termlink.ssh-ai.tasks.v1:'
const ACTIVE_STORAGE_PREFIX = 'termlink.ssh-ai.active.v1:'

function storageKey(prefix: string, scope: string): string {
  return prefix + (scope || 'default')
}

/** 生成任务唯一 ID。 */
function newTaskId(): string {
  return `task-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`
}

/** 新建空白任务(默认建议模式)。 */
export function newSshAiTask(defaults: Partial<Pick<SshAiTask, 'mode' | 'providerId' | 'model' | 'includeContext'>> = {}): SshAiTask {
  const now = Date.now()
  return {
    id: newTaskId(),
    title: '新任务',
    createdAt: now,
    updatedAt: now,
    messages: [],
    mode: normalizeMode(defaults.mode),
    providerId: defaults.providerId || '',
    model: defaults.model || '',
    includeContext: defaults.includeContext !== false
  }
}

/** 按首条用户输入生成任务标题(压缩空白并截断, 过长加省略号)。 */
export function defaultTaskTitle(prompt: string): string {
  const text = (prompt || '').replace(/\s+/g, ' ').trim()
  if (!text) return '新任务'
  const runes = Array.from(text)
  return runes.length > 18 ? runes.slice(0, 18).join('') + '…' : text
}

function clipText(v: unknown, limit: number): string {
  const s = typeof v === 'string' ? v : ''
  if (s.length <= limit) return s
  return s.slice(0, limit) + '\n...(内容过长已截断)'
}

/** 规范化从存储读出的消息(容错处理旧数据/损坏字段)。 */
function normalizeMsg(raw: unknown, fallbackId: number): SshAiMsg | null {
  if (!raw || typeof raw !== 'object') return null
  const r = raw as Record<string, unknown>
  const role = r.role === 'assistant' ? 'assistant' : r.role === 'user' ? 'user' : null
  if (!role) return null
  const id = typeof r.id === 'number' && Number.isFinite(r.id) ? r.id : fallbackId
  const msg: SshAiMsg = {
    id,
    role,
    content: typeof r.content === 'string' ? r.content : ''
  }
  if (Array.isArray(r.commands)) {
    msg.commands = r.commands
      .filter((c): c is Record<string, unknown> => !!c && typeof c === 'object')
      .map((c) => ({
        command: typeof c.command === 'string' ? c.command : '',
        risk: typeof c.risk === 'string' ? c.risk : 'normal',
        note: typeof c.note === 'string' ? c.note : ''
      }))
      .filter((c) => !!c.command)
  }
  if (Array.isArray(r.steps)) {
    msg.steps = r.steps
      .filter((s): s is Record<string, unknown> => !!s && typeof s === 'object')
      .map((s) => ({
        id: typeof s.id === 'string' ? s.id : '',
        kind: typeof s.kind === 'string' ? s.kind : '',
        skillId: typeof s.skillId === 'string' ? s.skillId : '',
        pluginId: typeof s.pluginId === 'string' ? s.pluginId : '',
        pluginName: typeof s.pluginName === 'string' ? s.pluginName : '',
        toolName: typeof s.toolName === 'string' ? s.toolName : '',
        capabilityId: typeof s.capabilityId === 'string' ? s.capabilityId : '',
        capabilityName: typeof s.capabilityName === 'string' ? s.capabilityName : '',
        preview: !!s.preview,
        command: typeof s.command === 'string' ? s.command : '',
        risk: typeof s.risk === 'string' ? s.risk : '',
        readOnly: !!s.readOnly,
        status: typeof s.status === 'string' ? s.status : '',
        output: typeof s.output === 'string' ? s.output : '',
        error: typeof s.error === 'string' ? s.error : '',
        durationMs: typeof s.durationMs === 'number' ? s.durationMs : 0
      }))
  }
  if (r.cancelled) msg.cancelled = true
  if (typeof r.process === 'string' && r.process) msg.process = r.process
  if (typeof r.skill === 'string' && r.skill) msg.skill = r.skill
  if (typeof r.providerName === 'string') msg.providerName = r.providerName
  if (typeof r.model === 'string') msg.model = r.model
  return msg
}

/** 规范化从存储读出的任务。 */
function normalizeTask(raw: unknown): SshAiTask | null {
  if (!raw || typeof raw !== 'object') return null
  const r = raw as Record<string, unknown>
  const id = typeof r.id === 'string' && r.id.trim() ? r.id : newTaskId()
  const now = Date.now()
  const msgsRaw = Array.isArray(r.messages) ? r.messages : []
  const messages: SshAiMsg[] = []
  msgsRaw.forEach((m, i) => {
    const msg = normalizeMsg(m, i + 1)
    if (msg) messages.push(msg)
  })
  return {
    id,
    title: typeof r.title === 'string' && r.title.trim() ? r.title.trim() : '新任务',
    createdAt: typeof r.createdAt === 'number' ? r.createdAt : now,
    updatedAt: typeof r.updatedAt === 'number' ? r.updatedAt : now,
    messages,
    mode: normalizeMode(r.mode),
    providerId: typeof r.providerId === 'string' ? r.providerId : '',
    model: typeof r.model === 'string' ? r.model : '',
    includeContext: r.includeContext !== false
  }
}

/** 裁剪单个任务后返回可持久化的副本(不修改原任务)。 */
function taskForPersist(t: SshAiTask): SshAiTask {
  const messages = t.messages.slice(-SSH_AI_MAX_PERSIST_MSGS).map((m) => {
    const out: SshAiMsg = {
      id: m.id,
      role: m.role,
      content: clipText(m.content, PERSIST_CONTENT_LIMIT)
    }
    if (m.commands?.length) {
      out.commands = m.commands.map((c) => ({
        command: clipText(c.command, PERSIST_COMMAND_LIMIT),
        risk: c.risk,
        note: c.note || ''
      }))
    }
    if (m.steps?.length) {
      out.steps = m.steps.slice(-PERSIST_STEP_LIMIT).map((s) => ({
        id: s.id || '',
        kind: s.kind || '',
        skillId: s.skillId || '',
        pluginId: s.pluginId || '',
        pluginName: s.pluginName || '',
        toolName: s.toolName || '',
        capabilityId: s.capabilityId || '',
        capabilityName: s.capabilityName || '',
        preview: !!s.preview,
        command: clipText(s.command, PERSIST_COMMAND_LIMIT),
        risk: s.risk || '',
        readOnly: !!s.readOnly,
        status: s.status,
        output: clipText(s.output || '', PERSIST_OUTPUT_LIMIT),
        error: clipText(s.error || '', 1000),
        durationMs: s.durationMs || 0
      }))
    }
    if (m.cancelled) out.cancelled = true
    if (m.process) out.process = clipText(m.process, PERSIST_CONTENT_LIMIT)
    if (m.skill) out.skill = m.skill
    if (m.providerName) out.providerName = m.providerName
    if (m.model) out.model = m.model
    return out
  })
  return {
    ...t,
    messages
  }
}

/** 把后端返回的任务(JSON)规范化为前端任务对象, 供任务加载/迁移共用。 */
export function hydrateSshAiTask(raw: unknown): SshAiTask | null {
  return normalizeTask(raw)
}

/** 从 localStorage 载入某会话的任务列表(无数据或损坏时返回空数组)。 */
export function loadSshAiTasks(scope: string): SshAiTask[] {
  try {
    const raw = localStorage.getItem(storageKey(TASK_STORAGE_PREFIX, scope))
    if (!raw) return []
    const parsed = JSON.parse(raw)
    if (!Array.isArray(parsed)) return []
    const out: SshAiTask[] = []
    const seen = new Set<string>()
    for (const item of parsed) {
      const task = normalizeTask(item)
      if (!task || seen.has(task.id)) continue
      seen.add(task.id)
      out.push(task)
    }
    return out.slice(0, SSH_AI_MAX_TASKS)
  } catch {
    return []
  }
}

/**
 * 保存某会话的任务列表(自动裁剪数量与长内容)。
 * 配额不足时再降级为只保存最近 10 条消息且清空步骤输出, 仍失败则静默忽略。
 */
export function saveSshAiTasks(scope: string, tasks: SshAiTask[]): void {
  const key = storageKey(TASK_STORAGE_PREFIX, scope)
  const base = tasks.slice(0, SSH_AI_MAX_TASKS).map(taskForPersist)
  try {
    localStorage.setItem(key, JSON.stringify(base))
    return
  } catch {
    /* 尝试降级保存 */
  }
  try {
    const light = base.map((t) => ({
      ...t,
      messages: t.messages.slice(-10).map((m) => ({
        ...m,
        content: clipText(m.content, 2000),
        steps: m.steps?.map((s) => ({...s, output: ''})),
        commands: m.commands?.map((c) => ({...c, command: clipText(c.command, 2000)}))
      }))
    }))
    localStorage.setItem(key, JSON.stringify(light))
  } catch {
    /* localStorage 不可用或配额仍不足: 放弃持久化, 不影响当前会话使用 */
  }
}

/** 清除旧版 localStorage 中某会话的任务与激活记录(迁移到后端成功后调用)。 */
export function clearSshAiLegacy(scope: string): void {
  try {
    localStorage.removeItem(storageKey(TASK_STORAGE_PREFIX, scope))
    localStorage.removeItem(storageKey(ACTIVE_STORAGE_PREFIX, scope))
  } catch {
    /* 忽略清理失败 */
  }
}

/** 读取某会话上次激活的任务 ID。 */
export function loadSshAiActiveTask(scope: string): string {
  try {
    return localStorage.getItem(storageKey(ACTIVE_STORAGE_PREFIX, scope)) || ''
  } catch {
    return ''
  }
}

/** 记住某会话当前激活的任务 ID。 */
export function saveSshAiActiveTask(scope: string, taskId: string): void {
  try {
    localStorage.setItem(storageKey(ACTIVE_STORAGE_PREFIX, scope), taskId || '')
  } catch {
    /* 忽略存储失败 */
  }
}
