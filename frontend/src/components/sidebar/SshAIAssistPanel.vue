<script lang="ts" setup>
/**
 * SSH 会话 AI 助手面板(右侧栏 AI tab)。
 *
 * 布局参考 CodeBuddy: 上方任务栏(多任务管理) + 中间消息流 + 底部输入卡片(下方切换模式与模型)。
 * 三种模式(切换模式/模型均保留当前任务的多轮对话，不清空):
 *  - 建议模式(默认): AI 自动执行只读查询命令(步骤标注「只读」)并读取输出;
 *    写操作/危险操作不自动执行, 生成脚本卡片由用户决定复制、填入终端或确认执行; deny 规则强制拒绝。
 *  - 标准模式: 只读直接执行; 写操作/高危命令弹窗二次确认; deny 规则直接拒绝。
 *  - 全权限模式: 除硬性禁止清单外全部直接执行; 硬性禁止清单逐条确认后仅放行本次。
 * 多任务: 每个任务各自保存消息、模式、模型与上下文开关, 支持新建/切换/重命名/删除/清空;
 *    任务数据按 SSH 会话配置落盘到后端数据目录, 后端模型上下文同样按任务持久化;
 *    前端订阅 ai-ssh-stream 实时展示文本增量与步骤状态。
 * 终端最近输出由 TerminalView 经 getTerminalContext 提供, 仅在勾选「附带终端输出」时附带(不可信上下文)。
 */
import {computed, nextTick, onBeforeUnmount, onMounted, ref, watch} from 'vue'
import {NInput, NSelect, useMessage} from 'naive-ui'
import {
  ArrowUp, BookOpen, Bot, ChevronDown, Copy, Eraser, Layers, ListTodo, LoaderCircle, Pencil, PencilLine,
  Plus, Puzzle, ShieldAlert, Square, Terminal, Trash2
} from 'lucide-vue-next'
import ModalFrame from '@/components/common/ModalFrame.vue'
import ConfirmDialog from '@/components/data/common/ConfirmDialog.vue'
import {
  AIProviderList, AISkillsList, AISshCancel, AISshChat, AISshConfirm, AISshReset,
  AISshTaskCreate, AISshTaskDelete, AISshTaskImport, AISshTaskList, AISshTaskLoad,
  AISshTaskResetConversation, AISshTaskSave, AISshTaskSetActive,
  ClipboardSetText, onAISshStream
} from '@/bridge'
import type {AISshStreamPayload} from '@/types/events'
import {model} from '@/bridge/models'
import {useTabStore} from '@/stores/tab'
import {execOnPane, execRawOnPane, paneLive} from '@/utils/exec'
import {aiReplyToHtmlCached} from '@/utils/markdown'
import {
  SSH_AI_MAX_TASKS, clearSshAiLegacy, defaultTaskTitle, hydrateSshAiTask,
  loadSshAiTasks, newSshAiTask
} from '@/utils/sshAiTasks'
import type {
  SshAiCommand as UiCommand, SshAiMode as Mode, SshAiMsg as UiMsg, SshAiStep as UiStep, SshAiTask
} from '@/utils/sshAiTasks'

/** 模型下拉选项(值为 "providerId::model", 同时保存 Provider 与模型)。 */
type ModelOption = {
  label: string
  value: string
  providerId: string
  model: string
}

const props = defineProps<{
  sessionId: string
  connId?: string
  /** 取当前终端最近输出(由 TerminalView 提供) */
  getTerminalContext?: () => string
  /** 命令/脚本发送到终端后聚焦终端(由 TerminalView 提供) */
  focusTerminal?: () => void
}>()

const message = useMessage()
const tabStore = useTabStore()

/** 后端会话上下文 key 前缀: 以窗格连接 ID 为准, 同会话多开时互不串话。 */
const sessionKey = computed(() => props.connId || props.sessionId)
/** 任务持久化作用域: 按会话配置 ID 隔离。 */
const taskScope = computed(() => props.sessionId || sessionKey.value || 'default')

/** 当前窗格(用于判断连接状态与向终端写入)。 */
function ownPane() {
  return tabStore.tabs.flatMap((t) => t.panes).find((p) => p.id === props.connId) || null
}
const connected = computed(() => paneLive(ownPane()))

/* ===================== 任务管理(多对话线程) ===================== */

const tasks = ref<SshAiTask[]>([])
const activeTaskId = ref('')
/** 当前任务(找不到时回退到第一个, 保证总有可用任务)。 */
const activeTask = computed<SshAiTask | undefined>(
  () => tasks.value.find((t) => t.id === activeTaskId.value) || tasks.value[0]
)
const messages = computed<UiMsg[]>(() => activeTask.value?.messages || [])
const taskMenuOpen = ref(false)
const renaming = ref(false)
const renameText = ref('')
const renameInputRef = ref<InstanceType<typeof NInput> | null>(null)

/** 消息 ID 递增序号(同一面板内跨任务唯一, 用于展开状态 key)。 */
let msgSeq = 1
/** 载入期间暂停 watch 写回, 避免把空列表写入存储。 */
let hydrated = false
/** 当前流式运行标识: 仅处理与本任务、本次请求匹配的事件。 */
let activeRunId = ''
/** 持久化防抖定时器(流式高频更新合并落盘)。 */
let saveTimer: ReturnType<typeof setTimeout> | null = null

/** 转成后端任务结构(模型上下文由后端独立维护, 这里只传展示数据)。 */
function toBackendTask(t: SshAiTask): any {
  return {
    id: t.id,
    title: t.title,
    createdAt: t.createdAt,
    updatedAt: t.updatedAt,
    mode: t.mode,
    providerId: t.providerId,
    model: t.model,
    includeContext: t.includeContext,
    messages: t.messages.map((m) => ({
      id: m.id,
      role: m.role,
      content: m.content,
      process: m.process || '',
      skill: m.skill || '',
      commands: m.commands || [],
      steps: m.steps || [],
      cancelled: !!m.cancelled,
      providerName: m.providerName || '',
      model: m.model || ''
    }))
  }
}

/** 立即把单个任务保存到后端数据目录(按会话隔离)。 */
async function saveTaskNow(t: SshAiTask | undefined | null): Promise<void> {
  if (!t || !hydrated) return
  try {
    await AISshTaskSave(taskScope.value, toBackendTask(t))
  } catch (e) {
    err.value = '保存对话失败: ' + errText(e)
  }
}

/** 防抖保存(文本流式更新时避免每个增量都写盘)。 */
function scheduleSave(t: SshAiTask | undefined | null): void {
  if (!t || !hydrated) return
  if (saveTimer) clearTimeout(saveTimer)
  saveTimer = setTimeout(() => {
    saveTimer = null
    void saveTaskNow(t)
  }, 500)
}

/** 把任务列表与激活任务同步到后端(任务切换/卸载前调用)。 */
/** 切换任务/重新载入后滚动到底部。 */
function scrollToBottom() {
  void nextTick(() => {
    const el = scrollRef.value
    if (el) el.scrollTop = el.scrollHeight
  })
}

/** 后端上下文 key: 窗格 key + 任务 ID, 各任务独立多轮历史。 */
function backendKeyFor(taskId: string): string {
  return `${sessionKey.value}#${taskId}`
}

/** 当前默认 Provider ID(优先默认项, 否则第一个)。 */
function defaultProviderId(): string {
  return (providers.value.find((p) => p.isDefault) || providers.value[0])?.id || ''
}

/**
 * 校正任务的 Provider/模型: Provider 不存在时回落默认 Provider; 模型为空或不在该 Provider 的
 * 模型列表中时回落其默认模型(Provider 未配置模型列表时保留用户自选模型)。
 */
function ensureTaskModel(t: SshAiTask) {
  if (!providers.value.length) return
  let p = providers.value.find((x) => x.id === t.providerId)
  if (!p) {
    p = providers.value.find((x) => x.isDefault) || providers.value[0]
    t.providerId = p.id
    t.model = ''
  }
  const models = new Set<string>()
  for (const m of p.models || []) if (m) models.add(m)
  if (p.model) models.add(p.model)
  // 本地 Agent CLI: 允许空模型(使用 CLI 默认模型); 配置了候选模型时按列表校正。
  if (p.kind === 'cli' && models.size === 0) {
    t.model = ''
    return
  }
  if (!t.model) {
    t.model = p.model || [...models][0] || ''
  } else if (models.size && !models.has(t.model)) {
    t.model = p.model || [...models][0] || ''
  }
}

function normalizeAllTaskModels() {
  for (const t of tasks.value) ensureTaskModel(t)
}

/** 从后端数据目录载入当前会话的任务列表(首次访问时迁移旧版 localStorage 数据)。 */
async function loadTasksForScope() {
  hydrated = false
  const scope = taskScope.value
  taskMenuOpen.value = false
  renaming.value = false
  skillMenuOpen.value = false
  selectedSkillId.value = ''
  err.value = ''
  expandedSteps.value = {}
  filledCommand.value = ''
  activeRunId = ''
  runSeq++
  busy.value = false
  resolveConfirm('stop')

  let listRes: {tasks?: Array<{id: string}>; activeId?: string} = {tasks: []}
  try {
    listRes = await AISshTaskList(scope)
  } catch (e) {
    err.value = '加载对话记录失败: ' + errText(e)
  }
  let summaries = listRes.tasks || []

  // 旧版 localStorage 数据一次性导入: 仅当后端该会话域为空时执行。
  if (!summaries.length) {
    const legacy = loadSshAiTasks(scope)
    if (legacy.length) {
      try {
        await AISshTaskImport({sessionId: scope, tasks: legacy.map(toBackendTask)} as any)
        clearSshAiLegacy(scope)
        listRes = await AISshTaskList(scope)
        summaries = listRes.tasks || []
      } catch (e) {
        err.value = '迁移旧对话失败: ' + errText(e)
      }
    }
  }
  if (!summaries.length) {
    try {
      const created = await AISshTaskCreate(scope, {mode: 'suggest', includeContext: true} as any)
      summaries = [created as any]
      listRes = {tasks: summaries, activeId: created.id}
    } catch (e) {
      err.value = '创建任务失败: ' + errText(e)
    }
  }

  const loaded: SshAiTask[] = []
  for (const s of summaries) {
    try {
      const raw = await AISshTaskLoad(scope, s.id)
      const task = hydrateSshAiTask(raw)
      if (task) loaded.push(task)
    } catch {
      /* 单个任务损坏时跳过, 不影响其他任务 */
    }
  }
  if (!loaded.length) {
    const blank = newSshAiTask({mode: 'suggest', providerId: defaultProviderId(), includeContext: true})
    loaded.push(blank)
  }
  tasks.value = loaded
  normalizeAllTaskModels()
  const saved = listRes.activeId || ''
  activeTaskId.value = loaded.some((t) => t.id === saved) ? saved : loaded[0].id
  msgSeq = Math.max(0, ...loaded.flatMap((t) => t.messages.map((m) => m.id))) + 1
  hydrated = true
  if (activeTaskId.value) {
    void AISshTaskSetActive(scope, activeTaskId.value).catch(() => undefined)
  }
  scheduleSave(activeTask.value)
  scrollToBottom()
}

/** 任务更新时间展示(MM-DD HH:mm)。 */
function timeText(ts: number): string {
  const d = new Date(ts)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

/** 切换到指定任务(保留各任务自己的消息与后端上下文; 运行中禁止切换)。 */
function switchTask(id: string) {
  taskMenuOpen.value = false
  if (busy.value) {
    message.warning('请等待当前请求完成或先停止后再切换任务')
    return
  }
  if (id === activeTaskId.value) return
  const next = tasks.value.find((t) => t.id === id)
  if (!next) return
  activeTaskId.value = id
  ensureTaskModel(next)
  expandedSteps.value = {}
  err.value = ''
  filledCommand.value = ''
  skillMenuOpen.value = false
  selectedSkillId.value = ''
  void AISshTaskSetActive(taskScope.value, id).catch(() => undefined)
  scrollToBottom()
}

/** 新建任务(默认建议模式, 沿用当前 Provider 与上下文开关)。 */
async function createTask() {
  if (busy.value) {
    message.warning('请等待当前请求完成或先停止后再新建任务')
    return
  }
  const cur = activeTask.value
  let task: SshAiTask | null = null
  try {
    const created = await AISshTaskCreate(taskScope.value, {
      mode: 'suggest',
      providerId: cur?.providerId || defaultProviderId(),
      includeContext: cur?.includeContext !== false
    } as any)
    task = hydrateSshAiTask(created)
    if (!task) throw new Error('后端返回的任务数据无效')
  } catch (e) {
    message.error('新建任务失败: ' + errText(e))
    return
  }
  if (!task) return
  ensureTaskModel(task)
  hydrateTaskMessageSeq(task)
  tasks.value.unshift(task)
  if (tasks.value.length > SSH_AI_MAX_TASKS) tasks.value = tasks.value.slice(0, SSH_AI_MAX_TASKS)
  activeTaskId.value = task.id
  taskMenuOpen.value = false
  renaming.value = false
  expandedSteps.value = {}
  err.value = ''
  filledCommand.value = ''
  skillMenuOpen.value = false
  selectedSkillId.value = ''
  void AISshTaskSetActive(taskScope.value, task.id).catch(() => undefined)
  void saveTaskNow(task)
  message.success('已新建任务')
  scrollToBottom()
}

/** 开始内联重命名当前任务。 */
function startRename() {
  if (busy.value || renaming.value) return
  const t = activeTask.value
  if (!t) return
  renameText.value = t.title
  renaming.value = true
  taskMenuOpen.value = false
  void nextTick(() => renameInputRef.value?.focus())
}

/** 提交重命名(空名忽略)。 */
function commitRename() {
  if (!renaming.value) return
  const t = activeTask.value
  const name = renameText.value.trim()
  if (t && name) {
    t.title = name
    t.updatedAt = Date.now()
    void saveTaskNow(t)
  }
  renaming.value = false
}

/** 维护消息 ID 递增序号, 避免与后端载入的消息冲突。 */
function hydrateTaskMessageSeq(t: SshAiTask) {
  msgSeq = Math.max(msgSeq, ...t.messages.map((m) => m.id || 0)) + 1
}

function cancelRename() {
  renaming.value = false
}

/* ---- 删除任务 / 清空对话(均需二次确认) ---- */
const deleteOpen = ref(false)
const deleteTarget = ref<SshAiTask | null>(null)
const clearOpen = ref(false)

function askDeleteTask(t: SshAiTask) {
  if (busy.value) {
    message.warning('请等待当前请求完成或先停止后再删除任务')
    return
  }
  taskMenuOpen.value = false
  deleteTarget.value = t
  deleteOpen.value = true
}

function cancelDeleteTask() {
  deleteOpen.value = false
  deleteTarget.value = null
}

/** 删除任务: 释放后端上下文, 删除后自动切到相邻任务; 全部删空时补一个空白任务。 */
async function doDeleteTask() {
  const t = deleteTarget.value
  deleteOpen.value = false
  deleteTarget.value = null
  if (!t) return
  try {
    await AISshTaskDelete(taskScope.value, t.id)
  } catch (e) {
    message.error('删除任务失败: ' + errText(e))
    return
  }
  const idx = tasks.value.findIndex((x) => x.id === t.id)
  if (idx < 0) return
  tasks.value.splice(idx, 1)
  if (!tasks.value.length) {
    let blank: SshAiTask | null = null
    try {
      const created = await AISshTaskCreate(taskScope.value, {
        mode: 'suggest', providerId: defaultProviderId(), includeContext: true
      } as any)
      blank = hydrateSshAiTask(created)
    } catch {
      blank = null
    }
    if (!blank) blank = newSshAiTask({mode: 'suggest', providerId: defaultProviderId()})
    ensureTaskModel(blank)
    hydrateTaskMessageSeq(blank)
    tasks.value.push(blank)
  }
  if (t.id === activeTaskId.value) {
    const next = tasks.value[Math.min(idx, tasks.value.length - 1)] || tasks.value[0]
    activeTaskId.value = next.id
    ensureTaskModel(next)
    expandedSteps.value = {}
    filledCommand.value = ''
    err.value = ''
    scrollToBottom()
  }
  void AISshTaskSetActive(taskScope.value, activeTaskId.value).catch(() => undefined)
  message.success('任务已删除')
}

function askClear() {
  if (busy.value || !activeTask.value?.messages.length) return
  clearOpen.value = true
}

/** 清空当前任务的消息与后端上下文(保留任务本身, 标题复位)。 */
async function doClear() {
  clearOpen.value = false
  const t = activeTask.value
  if (!t) return
  runSeq++
  try {
    await AISshTaskResetConversation(taskScope.value, t.id)
  } catch (e) {
    message.error('清空对话失败: ' + errText(e))
    return
  }
  t.messages = []
  t.title = '新任务'
  t.updatedAt = Date.now()
  expandedSteps.value = {}
  filledCommand.value = ''
  selectedSkillId.value = ''
  skillMenuOpen.value = false
  err.value = ''
  void saveTaskNow(t)
  message.success('已清空当前对话')
  scrollToBottom()
}

/* ===================== Provider / 模型 ===================== */

const providers = ref<model.AIProvider[]>([])
const modelOptions = computed<ModelOption[]>(() => {
  const out: ModelOption[] = []
  for (const p of providers.value) {
    const set = new Set<string>()
    for (const m of p.models || []) if (m) set.add(m)
    if (p.model) set.add(p.model)
    if (!set.size) {
      const label = p.kind === 'cli' ? `${p.name}（CLI 默认模型）` : `${p.name}（未设置模型）`
      out.push({ label, value: `${p.id}::`, providerId: p.id, model: '' })
    }
    for (const m of set) {
      // 配置多个 Provider 时在选项里带上名称, 避免同名模型混淆。
      const label = providers.value.length > 1 ? `${m} · ${p.name}` : m
      out.push({ label, value: `${p.id}::${m}`, providerId: p.id, model: m })
    }
  }
  // 当前任务保存的模型不在 Provider 列表中(如历史自选模型)时补一项, 避免下拉显示为空。
  const t = activeTask.value
  if (t?.providerId && t.model) {
    const val = `${t.providerId}::${t.model}`
    if (!out.some((o) => o.value === val)) {
      const pn = providers.value.find((p) => p.id === t.providerId)?.name || t.providerId
      out.unshift({ label: `${t.model}（${pn}）`, value: val, providerId: t.providerId, model: t.model })
    }
  }
  return out
})
const selectedModelValue = computed(() => {
  const t = activeTask.value
  if (!t || !t.providerId) return ''
  return `${t.providerId}::${t.model || ''}`
})

async function loadProviders() {
  try {
    providers.value = await AIProviderList()
  } catch {
    providers.value = []
  }
  normalizeAllTaskModels()
}

/** 切换模型: 只更新当前任务的模型并保留对话(运行中不可切换)。 */
function onModelChange(v: string) {
  const t = activeTask.value
  if (!t || !v) return
  const opt = modelOptions.value.find((o) => o.value === v)
  if (!opt) return
  if (t.providerId === opt.providerId && t.model === opt.model) return
  t.providerId = opt.providerId
  t.model = opt.model
  t.updatedAt = Date.now()
}

/* ===================== 技能(操作手册)选择 ===================== */

const skills = ref<model.AISkillInfo[]>([])
const skillMenuOpen = ref(false)
const selectedSkillId = ref('')
const selectedSkill = computed(() => skills.value.find((s) => s.id === selectedSkillId.value) || null)

async function loadSkills() {
  try {
    skills.value = await AISkillsList()
  } catch {
    skills.value = []
  }
  if (selectedSkillId.value && !skills.value.some((s) => s.id === selectedSkillId.value)) {
    selectedSkillId.value = ''
  }
}

function toggleSkillMenu() {
  if (busy.value || !skills.value.length) return
  skillMenuOpen.value = !skillMenuOpen.value
}

function chooseSkill(id: string) {
  skillMenuOpen.value = false
  if (!id) return
  const s = skills.value.find((x) => x.id === id)
  if (!s) return
  selectedSkillId.value = id
  message.info(`已选择技能：${s.name}（仅本条消息生效，将由 AI 按步骤执行）`)
}

function clearSkill() {
  skillMenuOpen.value = false
  selectedSkillId.value = ''
}

/* ===================== 模式 / 上下文开关 ===================== */

/** 切换模式: 不清空当前对话、不重置后端历史, 仅更新任务模式(下一轮使用新系统提示词)。 */
function switchMode(next: Mode) {
  if (busy.value) return
  const t = activeTask.value
  if (!t || t.mode === next) return
  t.mode = next
  t.updatedAt = Date.now()
  if (next === 'full') {
    message.warning('已切换到全权限模式：命令会直接执行，仅硬性禁止操作需逐条确认，对话已保留')
  } else if (next === 'standard') {
    message.info('已切换到标准模式（只读直接执行，写操作与危险命令需确认），对话已保留')
  } else {
    message.info('已切换到建议模式（只读查询自动执行，写操作生成脚本），对话已保留')
  }
  void saveTaskNow(t)
}

function toggleIncludeContext() {
  const t = activeTask.value
  if (!t || busy.value) return
  t.includeContext = !t.includeContext
  t.updatedAt = Date.now()
}

const modeHint = computed(() => {
  const m = activeTask.value?.mode
  if (m === 'full') return '全权限模式：命令直接执行，硬性禁止操作需逐条确认'
  if (m === 'standard') return '标准模式：只读直接执行，写操作与危险命令需确认'
  return '建议模式：只读查询自动执行，写操作生成脚本由你确认'
})

const inputPlaceholder = computed(() => {
  const m = activeTask.value?.mode
  if (m === 'full') return '全权限模式：描述要执行的运维任务（Ctrl+Enter 发送）'
  if (m === 'standard') return '标准模式：描述要执行的运维任务（Ctrl+Enter 发送）'
  return '建议模式：描述你要排查的问题（Ctrl+Enter 发送）'
})

const emptyTitle = computed(() => {
  const m = activeTask.value?.mode
  if (m === 'full') return '全权限模式：AI 会直接执行命令并汇报结果（硬性禁止操作仍需确认）'
  if (m === 'standard') return '标准模式：只读查询直接执行，写操作与危险操作确认后执行'
  if (connected.value) return '描述你要排查的问题：只读查询自动执行，写操作生成脚本由你确认'
  return '当前会话未连接：AI 只生成命令脚本，连接后可自动执行只读查询'
})

const quickPrompts = computed(() => activeTask.value?.mode === 'suggest'
  ? ['查看磁盘占用前 5 的目录', '检查系统负载与内存使用', '查看最近的系统错误日志']
  : ['检查 nginx 服务状态', '查看系统负载与磁盘使用', '查看最近的系统错误日志'])

/* ===================== 对话状态 ===================== */

const prompt = ref('')
const busy = ref(false)
const err = ref('')
const scrollRef = ref<HTMLElement | null>(null)
/** 请求世代号: 清空/切换作用域/卸载时自增, 使进行中的回调结果失效。 */
let runSeq = 0
/** 已填入终端的单行命令(用于显示"已填入, 按回车执行"提示)。 */
const filledCommand = ref('')
/** 步骤输出展开状态: key = `${msgId}:${stepIndex}`。 */
const expandedSteps = ref<Record<string, boolean>>({})
/** 「过程」折叠区展开状态: key = msgId。 */
const expandedProcess = ref<Record<number, boolean>>({})

function toggleProcess(msgId: number) {
  expandedProcess.value = {...expandedProcess.value, [msgId]: !expandedProcess.value[msgId]}
}

function isProcessOpen(msgId: number): boolean {
  return !!expandedProcess.value[msgId]
}

function errText(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
}

/** 把输入框示例填入(不自动发送, 方便用户修改)。 */
function useQuickPrompt(q: string) {
  if (busy.value) return
  prompt.value = q
}

/* ===================== 危险命令确认弹窗(标准模式) ===================== */

const confirmOpen = ref(false)
/** 三档模式确认弹窗状态: risk=deny 表示全权限下命中硬性禁止清单。 */
const confirmState = ref({command: '', reason: '', kind: '', risk: '', mode: ''})
let confirmResolve: ((v: 'approve' | 'reject' | 'stop') => void) | null = null

/** 确认弹窗文案(按操作类型、风险与当前模式区分)。 */
const confirmTitle = computed(() => {
  if (confirmState.value.risk === 'deny') return '全权限模式：确认执行硬性禁止操作'
  if (confirmState.value.kind === 'plugin') return '确认执行插件工具'
  if (confirmState.value.kind === 'capability') return '确认执行能力包'
  return confirmState.value.risk === 'destructive' ? '确认执行高危命令' : '确认执行写操作'
})
const confirmDesc = computed(() => {
  if (confirmState.value.risk === 'deny') {
    return '当前为全权限模式，AI 请求执行命中硬性禁止清单的操作。该操作可能造成不可恢复的破坏，确认后仅本次放行。'
  }
  if (confirmState.value.kind === 'plugin') return '标准模式下 AI 请求调用会改变状态的插件工具（在本机插件进程中执行，不会访问 SSH 服务器），请确认是否允许执行。'
  if (confirmState.value.kind === 'capability') return '标准模式下 AI 请求执行会改变状态的插件能力包（在本机插件进程中执行，不会访问 SSH 服务器），请确认是否允许执行。'
  if (confirmState.value.risk === 'destructive') return '标准模式下 AI 请求在服务器上执行以下高危命令，请确认是否允许执行。'
  return '标准模式下 AI 请求在服务器上执行会改变状态的写操作，请确认是否允许执行。'
})
const confirmHint = computed(() => {
  if (confirmState.value.risk === 'deny') {
    return '允许：仅本次执行该操作并把结果交给 AI；拒绝：不执行，让 AI 换方案；停止：结束当前任务。'
  }
  if (confirmState.value.kind === 'plugin') return '允许：立即调用该插件工具并把结果交给 AI 继续处理；拒绝：不执行，让 AI 换一种方案；停止：结束当前任务。'
  if (confirmState.value.kind === 'capability') return '允许：立即执行该能力包并把结果交给 AI 继续处理；拒绝：不执行，让 AI 换一种方案；停止：结束当前任务。'
  return '允许：立即执行该命令并把结果交给 AI 继续处理；拒绝：不执行，让 AI 换一种方案；停止：结束当前任务。'
})

function askDangerConfirm(command: string, reason: string, kind = '', risk = '', mode = ''): Promise<'approve' | 'reject' | 'stop'> {
  confirmState.value = {command, reason, kind, risk, mode}
  confirmOpen.value = true
  return new Promise((resolve) => {
    confirmResolve = resolve
  })
}

function resolveConfirm(v: 'approve' | 'reject' | 'stop') {
  confirmOpen.value = false
  const fn = confirmResolve
  confirmResolve = null
  fn?.(v)
}

function onConfirmShowChange(v: boolean) {
  if (!v) resolveConfirm('stop')
}

/* ===================== 多行脚本执行确认 ===================== */

const scriptConfirm = ref<UiCommand | null>(null)

function askRunScript(c: UiCommand) {
  if (c.risk === 'deny') return
  if (!connected.value) {
    message.warning('会话尚未连接，无法执行脚本')
    return
  }
  scriptConfirm.value = c
}

function cancelRunScript() {
  scriptConfirm.value = null
}

/** 确认后把多行脚本整体发送到当前终端并回车执行。 */
async function confirmRunScript() {
  const c = scriptConfirm.value
  scriptConfirm.value = null
  if (!c) return
  const pane = ownPane()
  if (!pane || !paneLive(pane)) {
    message.warning('会话尚未连接，无法执行脚本')
    return
  }
  try {
    await execOnPane(pane, c.command)
    props.focusTerminal?.()
    message.success('脚本已发送到终端执行，请查看终端输出')
  } catch (e) {
    message.error('执行脚本失败: ' + errText(e))
  }
}

async function copyScriptAndClose() {
  const c = scriptConfirm.value
  scriptConfirm.value = null
  if (c) await copyText(c.command, '脚本')
}

/* ===================== 结果映射 ===================== */

function mergeCommands(prev: UiCommand[] | undefined, next: UiCommand[]): UiCommand[] {
  const out = [...(prev || [])]
  for (const c of next) {
    if (c.command && !out.some((x) => x.command === c.command)) out.push(c)
  }
  return out
}

function mapSteps(list: model.AISshStep[] | null | undefined): UiStep[] {
  return (list || []).map((s) => ({
    id: s.id || '',
    kind: s.kind || '',
    skillId: s.skillId || '',
    pluginId: s.pluginId || '',
    pluginName: s.pluginName || '',
    toolName: s.toolName || '',
    capabilityId: s.capabilityId || '',
    capabilityName: s.capabilityName || '',
    preview: !!s.preview,
    command: s.command || '',
    risk: s.risk || '',
    readOnly: !!s.readOnly,
    status: s.status || '',
    output: s.output || '',
    error: s.error || '',
    durationMs: s.durationMs || 0
  }))
}

function mapCommands(list: model.AISshCommand[] | null | undefined): UiCommand[] {
  return (list || []).map((c) => ({
    command: c.command || '',
    risk: c.risk || 'normal',
    note: c.note || ''
  }))
}

/** 应用一次请求(首轮或确认后)的最终结果: 用返回值校准流式内容与步骤, 避免重复。 */
function applyRunResult(msg: UiMsg, res: model.AISshResult, stepBase: UiStep[]) {
  if (res.content && !res.cancelled) msg.content = res.content
  if (res.commands?.length) msg.commands = mergeCommands(msg.commands, mapCommands(res.commands))
  // 本次请求的 steps 覆盖该请求流式阶段产生的 running/中间步骤。
  if (res.steps) msg.steps = [...stepBase, ...mapSteps(res.steps)]
  if (res.providerName) msg.providerName = res.providerName
  if (res.model) msg.model = res.model
  if (res.cancelled) msg.cancelled = true
  scrollToBottom()
}

/* ===================== 流式过程事件 ===================== */

let streamUnsub: (() => void) | null = null
let runCounter = 0

function nextRunId(): string {
  runCounter++
  return `fe-${Date.now().toString(36)}-${runCounter}`
}

/** 把流式事件应用到当前任务的最后一条助手消息(仅处理 key 与 runId 都匹配的事件)。 */
function handleStreamEvent(p: AISshStreamPayload) {
  if (!hydrated || !p || !p.sessionKey) return
  if (activeRunId && p.runId && p.runId !== activeRunId) return
  const t = activeTask.value
  if (!t || p.sessionKey !== backendKeyFor(t.id)) return
  if (p.runId && activeRunId && p.runId !== activeRunId) return
  let msg: UiMsg | undefined
  for (let i = t.messages.length - 1; i >= 0; i--) {
    if (t.messages[i].role === 'assistant') {
      msg = t.messages[i]
      break
    }
  }
  if (!msg) return

  if (p.kind === 'round_start') {
    // 新一轮开始: 上一轮的 answer 文本其实是工具调用前的中间说明, 折叠进「过程」。
    if ((p.round || 0) > 1 && msg.content) {
      msg.process = (msg.process ? msg.process + '\n\n' : '') + msg.content
      msg.content = ''
    }
  } else if (p.kind === 'text_delta') {
    const delta = p.delta || ''
    if (!delta) return
    if ((p.channel || 'answer') === 'answer') {
      msg.content = (msg.content || '') + delta
    } else {
      msg.process = (msg.process || '') + delta
    }
  } else if (p.kind === 'step_upsert' && p.step) {
    const st = mapSteps([p.step as any])[0]
    if (!st) return
    const steps = msg.steps || (msg.steps = [])
    let idx = -1
    if (st.id) idx = steps.findIndex((s) => s.id === st.id)
    if (idx >= 0) steps[idx] = st
    else steps.push(st)
  } else {
    return
  }
  t.updatedAt = Date.now()
  scheduleSave(t)
  scrollToBottom()
}

/* ===================== 发送 ===================== */

async function send() {
  if (busy.value) return
  const text = prompt.value.trim()
  if (!text) return
  const t = activeTask.value
  if (!t) return
  if (!providers.value.length) {
    message.warning('尚未配置 AI Provider，请先到 设置 → AI 助手 中添加')
    return
  }
  ensureTaskModel(t)
  if (!t.providerId || !providers.value.some((p) => p.id === t.providerId)) {
    message.warning('请选择可用的 AI Provider')
    return
  }
  if (!t.model && providers.value.find((p) => p.id === t.providerId)?.kind !== 'cli') {
    message.warning('当前 Provider 未配置模型，请先在 设置 → AI 助手 中填写默认模型')
    return
  }
  if (t.mode !== 'suggest' && !connected.value) {
    message.warning('当前 SSH 会话尚未连接，标准/全权限模式不可用；可切换到建议模式生成脚本')
    return
  }

  const token = ++runSeq
  const key = backendKeyFor(t.id)
  const scope = taskScope.value
  // 本条消息显式选择的技能(仅本条生效): 发送后清除选择, 用户气泡保留技能名称标记。
  const chosenSkill = selectedSkill.value
  const userMsg: UiMsg = {id: ++msgSeq, role: 'user', content: text}
  if (chosenSkill) userMsg.skill = chosenSkill.name
  const aiMsg: UiMsg = {id: ++msgSeq, role: 'assistant', content: '', steps: []}
  t.messages.push(userMsg, aiMsg)
  t.updatedAt = Date.now()
  if (!t.title || t.title === '新任务') t.title = defaultTaskTitle(text)
  prompt.value = ''
  selectedSkillId.value = ''
  skillMenuOpen.value = false
  err.value = ''
  filledCommand.value = ''
  busy.value = true
  // 先落盘用户消息与助手占位, 再发起请求; 流式/最终结果更新后继续防抖保存。
  void saveTaskNow(t)
  scrollToBottom()

  try {
    const includeCtx = t.includeContext
    const runId = nextRunId()
    activeRunId = runId
    const req = new model.AISshRequest({
      // 每个任务独立的上下文 key; 未连接时建议模式不携带 connId(后端退化为纯文本建议)
      sessionKey: key,
      connId: connected.value ? (props.connId || '') : '',
      sessionId: scope,
      providerId: t.providerId,
      model: t.model,
      mode: t.mode,
      prompt: text,
      runId,
      skills: chosenSkill ? [chosenSkill.id] : [],
      context: includeCtx ? (props.getTerminalContext?.() || '') : '',
      includeContext: includeCtx
    } as any)
    let stepBase: UiStep[] = []
    let res = await AISshChat(req)
    if (token !== runSeq) return
    applyRunResult(aiMsg, res, stepBase)
    void saveTaskNow(t)

    // 进入确认节点说明本轮是工具调用轮: 已流出的文字属于中间过程, 折叠后等待确认。
    if (res.pending && aiMsg.content) {
      aiMsg.process = (aiMsg.process ? aiMsg.process + '\n\n' : '') + aiMsg.content
      aiMsg.content = ''
    }
    // 标准/全权限模式: 写操作、高危或硬性禁止操作二次确认; 确认/拒绝后继续推进, 直到完成或停止。
    while (res.pending) {
      activeRunId = ''
      const pending = res.pending
      const answer = await askDangerConfirm(
        pending.command || '', pending.reason || '', pending.kind || '', pending.risk || '', pending.mode || t.mode
      )
      if (token !== runSeq) return
      if (answer === 'stop') {
        // 停止整个流程: 清理后端挂起命令与该任务模型上下文(保留前端已展示记录)。
        await AISshReset(key).catch(() => undefined)
        await AISshTaskResetConversation(scope, t.id).catch(() => undefined)
        aiMsg.cancelled = true
        break
      }
      stepBase = [...(aiMsg.steps || [])]
      const confirmRunId = nextRunId()
      activeRunId = confirmRunId
      const confirmReq = new model.AISshConfirmRequest({
        sessionKey: key,
        sessionId: scope,
        approve: answer === 'approve',
        runId: confirmRunId
      } as any)
      res = await AISshConfirm(confirmReq)
      if (token !== runSeq) return
      applyRunResult(aiMsg, res, stepBase)
      void saveTaskNow(t)
    }
  } catch (e) {
    if (token === runSeq) {
      err.value = errText(e)
      message.error(err.value)
      void saveTaskNow(t)
    }
  } finally {
    if (token === runSeq) {
      activeRunId = ''
      busy.value = false
      t.updatedAt = Date.now()
      void saveTaskNow(t)
      scrollToBottom()
    }
  }
}

/** 停止当前请求(模型调用与正在执行的命令会随之中断)。 */
async function stopRun() {
  if (!busy.value) return
  const t = activeTask.value
  if (!t) return
  try {
    await AISshCancel(backendKeyFor(t.id))
  } catch (e) {
    message.error('停止失败: ' + errText(e))
  }
}

/* ===================== 命令卡片操作 ===================== */

async function copyText(text: string, label = '命令') {
  if (!text) return
  try {
    await ClipboardSetText(text)
    message.success(`已复制${label}`)
  } catch (e) {
    message.error('复制失败: ' + errText(e))
  }
}

/** 渲染 AI 回复(自动识别 Markdown / JSON, 已清洗, 带缓存)。 */
function renderMarkdown(text: string): string {
  return aiReplyToHtmlCached(text || '')
}

/** 拦截回复中的链接点击: 阻止 WebView 直接跳转, 改为复制链接。 */
async function onMarkdownClick(e: MouseEvent) {
  const target = e.target as HTMLElement | null
  const link = target?.closest?.('a[href]') as HTMLAnchorElement | null
  if (!link) return
  e.preventDefault()
  const href = link.getAttribute('href') || ''
  if (href) await copyText(href, '链接')
}

/** 单行命令填入当前终端命令行(不回车), 之后聚焦终端, 由用户确认后按回车执行。 */
async function fillTerminal(cmd: string) {
  if (cmd.includes('\n')) {
    message.warning('多行脚本请复制或点击「执行脚本」确认后执行')
    return
  }
  const pane = ownPane()
  if (!pane || !paneLive(pane)) {
    message.warning('会话尚未连接，无法填入终端')
    return
  }
  try {
    await execRawOnPane(pane, cmd)
    filledCommand.value = cmd
    props.focusTerminal?.()
    message.success('已填入当前终端（未回车），确认后按回车执行')
  } catch (e) {
    message.error('填入终端失败: ' + errText(e))
  }
}

/* ===================== 展示辅助 ===================== */

function stepLabel(status: string): string {
  switch (status) {
    case 'done': return '已执行'
    case 'failed': return '执行失败'
    case 'denied': return '强制拒绝'
    case 'rejected': return '已拒绝'
    case 'blocked': return '未执行'
    case 'running': return '执行中'
    default: return status || '—'
  }
}

function stepBadgeClass(status: string): string {
  switch (status) {
    case 'done': return 'border-success/40 bg-success/10 text-success'
    case 'failed': return 'border-danger/40 bg-danger/10 text-danger'
    case 'denied': return 'border-danger/40 bg-danger/10 text-danger'
    case 'rejected': return 'border-warn/40 bg-warn/10 text-warn'
    case 'running': return 'border-primary/40 bg-primary/10 text-primary'
    default: return 'border-line bg-canvas text-text-dim'
  }
}

function stepKey(msgId: number, idx: number): string {
  return `${msgId}:${idx}`
}

function toggleStep(msgId: number, idx: number) {
  const k = stepKey(msgId, idx)
  expandedSteps.value = {...expandedSteps.value, [k]: !expandedSteps.value[k]}
}

function isStepOpen(msgId: number, idx: number): boolean {
  return !!expandedSteps.value[stepKey(msgId, idx)]
}

/** 判断是否为最后一条 AI 消息(用于显示 loading 提示)。 */
function isLiveAssistant(m: UiMsg): boolean {
  if (!busy.value || m.role !== 'assistant') return false
  const list = messages.value
  return m.id === list[list.length - 1]?.id
}

/* ===================== 生命周期 ===================== */

watch(
  tasks,
  () => {
    if (hydrated) scheduleSave(activeTask.value)
  },
  {deep: true}
)

watch(activeTaskId, (id) => {
  if (hydrated && id) {
    void AISshTaskSetActive(taskScope.value, id).catch(() => undefined)
  }
})

watch(taskScope, () => {
  void loadTasksForScope()
})

// 渲染前确认任务 ID 序号已提升, 避免新建消息 ID 与载入消息冲突(见 loadTasksForScope)。

onMounted(() => {
  streamUnsub = onAISshStream(handleStreamEvent)
  void loadTasksForScope()
  void loadProviders()
  void loadSkills()
})

onBeforeUnmount(() => {
  runSeq++
  activeRunId = ''
  if (streamUnsub) {
    streamUnsub()
    streamUnsub = null
  }
  if (saveTimer) {
    clearTimeout(saveTimer)
    saveTimer = null
  }
  resolveConfirm('stop')
  scriptConfirm.value = null
  // 离开面板只中断进行中的请求; 对话数据已按会话落盘, 不再清空后端上下文。
  for (const t of tasks.value) {
    const k = backendKeyFor(t.id)
    if (t.id === activeTaskId.value) void saveTaskNow(t)
    if (busy.value) void AISshCancel(k).catch(() => undefined)
  }
})
</script>

<template>
  <div class="flex h-full min-h-0 min-w-0 flex-col bg-panel">
    <!-- 顶部: 任务(对话线程)管理 -->
    <div class="relative z-30 flex shrink-0 flex-col border-b border-line/60 bg-panel px-2 py-1.5">
      <div class="flex items-center gap-1">
        <NInput
          v-if="renaming"
          ref="renameInputRef"
          v-model:value="renameText"
          size="tiny"
          maxlength="40"
          placeholder="任务名称"
          class="min-w-0 flex-1"
          @keydown.enter="commitRename"
          @keydown.esc="cancelRename"
          @blur="commitRename"
        />
        <button
          v-else
          type="button"
          class="flex min-w-0 flex-1 items-center gap-1 rounded border border-line/60 bg-canvas/40 px-1.5 py-1 text-left text-[11px] text-text-sub transition hover:border-primary/40 hover:text-text-main disabled:cursor-not-allowed disabled:opacity-50"
          :disabled="busy"
          :title="`对话任务（${tasks.length}）— 点击切换/管理`"
          @click="taskMenuOpen = !taskMenuOpen"
        >
          <ListTodo :size="12" class="shrink-0"/>
          <span class="min-w-0 flex-1 truncate font-medium">{{ activeTask?.title || '新任务' }}</span>
          <ChevronDown :size="11" class="shrink-0 text-text-dim"/>
        </button>
        <button
          type="button"
          class="flex h-6 w-6 shrink-0 items-center justify-center rounded text-text-dim transition hover:bg-raised hover:text-text-main disabled:opacity-40"
          title="新建任务（默认建议模式）"
          :disabled="busy"
          @click="createTask"
        >
          <Plus :size="13"/>
        </button>
        <button
          type="button"
          class="flex h-6 w-6 shrink-0 items-center justify-center rounded text-text-dim transition hover:bg-raised hover:text-text-main disabled:opacity-40"
          title="重命名当前任务"
          :disabled="busy || renaming"
          @click="startRename"
        >
          <Pencil :size="12"/>
        </button>
        <button
          type="button"
          class="flex h-6 w-6 shrink-0 items-center justify-center rounded text-text-dim transition hover:bg-raised hover:text-text-main disabled:opacity-40"
          title="清空当前对话（保留任务）"
          :disabled="busy || !messages.length"
          @click="askClear"
        >
          <Eraser :size="12"/>
        </button>
      </div>

      <!-- 任务列表(点击遮罩关闭) -->
      <template v-if="taskMenuOpen">
        <div class="fixed inset-0 z-30" @click="taskMenuOpen = false"></div>
        <div class="absolute left-2 right-2 top-full z-40 mt-1 max-h-72 overflow-y-auto rounded-md border border-line bg-panel p-1 shadow-xl">
          <div class="flex items-center justify-between px-1.5 py-1 text-[10px] text-text-dim">
            <span>对话任务（{{ tasks.length }} / {{ SSH_AI_MAX_TASKS }}）</span>
            <button
              type="button"
              class="rounded px-1 text-primary transition hover:bg-primary/10"
              :disabled="busy"
              @click="createTask"
            >
              + 新建
            </button>
          </div>
          <div
            v-for="t in tasks"
            :key="t.id"
            class="flex items-center gap-1 rounded px-1 py-1"
            :class="t.id === activeTaskId ? 'bg-primary/15' : 'hover:bg-raised/70'"
          >
            <button
              type="button"
              class="min-w-0 flex-1 text-left"
              :disabled="busy"
              :title="`切换到：${t.title}`"
              @click="switchTask(t.id)"
            >
              <div class="flex items-center gap-1">
                <span
                  class="min-w-0 flex-1 truncate text-[11px]"
                  :class="t.id === activeTaskId ? 'text-primary' : 'text-text-main'"
                >{{ t.title }}</span>
                <span
                  v-if="t.mode !== 'suggest'"
                  class="shrink-0 rounded border px-0.5 text-[9px] leading-3"
                  :class="t.mode === 'full' ? 'border-danger/40 text-danger' : 'border-warn/40 text-warn'"
                >{{ t.mode === 'full' ? '全权限' : '标准' }}</span>
              </div>
              <div class="mt-0.5 truncate text-[9px] text-text-dim">{{ t.messages.length }} 条消息 · {{ timeText(t.updatedAt) }}</div>
            </button>
            <button
              type="button"
              class="flex h-5 w-5 shrink-0 items-center justify-center rounded text-text-dim transition hover:bg-danger/15 hover:text-danger disabled:opacity-40"
              title="删除任务"
              :disabled="busy"
              @click.stop="askDeleteTask(t)"
            >
              <Trash2 :size="11"/>
            </button>
          </div>
        </div>
      </template>
    </div>

    <!-- 消息区 -->
    <div ref="scrollRef" class="min-h-0 min-w-0 flex-1 space-y-3 overflow-y-auto overflow-x-hidden p-2">
      <div
        v-if="!messages.length && !busy"
        class="flex h-full flex-col items-center justify-center gap-2 px-3 text-center text-[11px] leading-5 text-text-dim"
      >
        <Bot :size="30" class="text-text-dim"/>
        <div>{{ emptyTitle }}</div>
        <div class="flex flex-wrap justify-center gap-1">
          <button
            v-for="q in quickPrompts"
            :key="q"
            type="button"
            class="rounded border border-line/70 bg-canvas/50 px-1.5 py-0.5 text-[10px] text-text-sub transition hover:border-primary/40 hover:text-primary"
            title="填入输入框"
            @click="useQuickPrompt(q)"
          >
            {{ q }}
          </button>
        </div>
      </div>

      <template v-for="m in messages" :key="m.id">
        <!-- 用户消息 -->
        <div v-if="m.role === 'user'" class="flex justify-end">
          <div class="flex max-w-[92%] flex-col items-end gap-0.5">
            <div
              v-if="m.skill"
              class="flex items-center gap-1 rounded border border-primary/35 bg-primary/10 px-1.5 py-0.5 text-[9px] leading-3 text-primary"
              :title="`本条消息已启用技能：${m.skill}`"
            >
              <BookOpen :size="9" class="shrink-0"/>
              <span class="truncate">技能 · {{ m.skill }}</span>
            </div>
            <div class="max-w-full rounded-md rounded-tr-sm border border-primary/30 bg-primary/10 px-2 py-1.5 text-[12px] leading-5 whitespace-pre-wrap break-words text-text-main select-text">{{ m.content }}</div>
          </div>
        </div>

        <!-- AI 消息 -->
        <div v-else class="min-w-0">
          <div class="mb-1 flex items-center gap-1 text-[10px] text-text-dim">
            <Bot :size="11" class="text-primary"/>
            <span class="truncate">{{ m.providerName || 'AI' }}<template v-if="m.model"> / {{ m.model }}</template></span>
            <span v-if="isLiveAssistant(m)" class="ml-auto flex shrink-0 items-center gap-1 text-text-dim">
              <LoaderCircle :size="10" class="animate-spin text-primary"/>
              {{ activeTask?.mode === 'suggest' ? '分析中…' : '执行中…' }}
            </span>
          </div>

          <!-- 推理/工具调用前的中间文字: 折叠展示, 与最终回答分开 -->
          <div v-if="m.process" class="mb-1.5 rounded border border-line/50 bg-canvas/30">
            <button
              type="button"
              class="flex w-full items-center gap-1 px-1.5 py-1 text-left text-[10px] text-text-dim transition hover:text-text-main"
              @click="toggleProcess(m.id)"
            >
              <span class="shrink-0">{{ isProcessOpen(m.id) ? '收起过程' : '查看过程' }}</span>
              <span class="min-w-0 flex-1 truncate">{{ m.process.slice(0, 80) }}</span>
            </button>
            <pre
              v-if="isProcessOpen(m.id)"
              class="max-h-48 overflow-auto whitespace-pre-wrap break-words border-t border-line/40 px-1.5 py-1 font-mono text-[10px] leading-4 text-text-sub select-text"
            >{{ m.process }}</pre>
          </div>

          <!-- 自动执行的步骤(建议模式只读查询 / 标准模式执行) -->
          <div v-if="m.steps?.length" class="mb-1.5 space-y-1">
            <div
              v-for="(s, i) in m.steps"
              :key="s.id || i"
              class="rounded border px-1.5 py-1"
              :class="s.kind === 'skill' || s.kind === 'plugin' || s.kind === 'capability' ? 'border-primary/25 bg-primary/5' : 'border-line/60 bg-canvas/40'"
            >
              <div class="flex min-w-0 items-center gap-1">
                <span class="shrink-0 rounded border px-1 text-[9px] leading-4" :class="stepBadgeClass(s.status)">{{ stepLabel(s.status) }}</span>
                <!-- 技能加载步骤(本地读取技能步骤说明, 不访问服务器) -->
                <template v-if="s.kind === 'skill'">
                  <span
                    class="flex shrink-0 items-center gap-0.5 rounded border border-primary/40 bg-primary/10 px-1 text-[9px] leading-4 text-primary"
                    title="按需加载技能步骤说明（本地读取，不访问服务器）"
                  >
                    <BookOpen :size="9"/>技能
                  </span>
                  <span class="min-w-0 flex-1 truncate text-[11px] font-medium text-text-main" :title="`已加载技能：${s.command}（${s.skillId || ''}）`">{{ s.command }}</span>
                  <span v-if="s.skillId" class="shrink-0 truncate text-[9px] text-text-dim">{{ s.skillId }}</span>
                </template>
                <!-- 插件 AI 工具步骤(本机插件进程执行, 不访问服务器) -->
                <template v-else-if="s.kind === 'plugin'">
                  <span
                    class="flex shrink-0 items-center gap-0.5 rounded border border-primary/40 bg-primary/10 px-1 text-[9px] leading-4 text-primary"
                    title="本机插件提供的 AI 工具（在插件进程中执行，不访问 SSH 服务器）"
                  >
                    <Puzzle :size="9"/>插件
                  </span>
                  <span
                    class="min-w-0 flex-1 truncate text-[11px] font-medium text-text-main"
                    :title="`${s.pluginName || s.pluginId || '插件'} · ${s.command}${s.toolName ? '（' + s.toolName + '）' : ''}`"
                  >{{ s.command }}</span>
                  <span
                    v-if="s.pluginName"
                    class="max-w-[88px] shrink-0 truncate text-[9px] text-text-dim"
                    :title="`来源插件：${s.pluginName}${s.pluginId ? '（' + s.pluginId + '）' : ''}`"
                  >{{ s.pluginName }}</span>
                  <span v-if="s.durationMs" class="shrink-0 text-[9px] text-text-dim">{{ s.durationMs }}ms</span>
                  <button
                    v-if="s.output"
                    type="button"
                    class="shrink-0 rounded px-1 text-[9px] text-text-dim hover:bg-raised hover:text-text-main"
                    :title="isStepOpen(m.id, i) ? '收起结果' : '展开结果'"
                    @click="toggleStep(m.id, i)"
                  >
                    {{ isStepOpen(m.id, i) ? '收起' : '结果' }}
                  </button>
                </template>
                <!-- 能力包步骤(本机插件进程执行, 不访问 SSH 服务器) -->
                <template v-else-if="s.kind === 'capability'">
                  <span
                    class="flex shrink-0 items-center gap-0.5 rounded border border-primary/40 bg-primary/10 px-1 text-[9px] leading-4 text-primary"
                    title="本机插件提供的能力包（在插件进程中执行，不访问 SSH 服务器）"
                  >
                    <Layers :size="9"/>能力
                  </span>
                  <span
                    v-if="s.preview"
                    class="shrink-0 rounded border border-primary/40 bg-primary/10 px-1 text-[9px] leading-4 text-primary"
                    title="能力预览步骤（只读，不产生实际变更）"
                  >预览</span>
                  <span
                    class="min-w-0 flex-1 truncate text-[11px] font-medium text-text-main"
                    :title="`${s.pluginName || s.pluginId || '插件'} · ${s.command}${s.capabilityId ? '（' + s.capabilityId + '）' : ''}`"
                  >{{ s.command }}</span>
                  <span
                    v-if="s.pluginName"
                    class="max-w-[88px] shrink-0 truncate text-[9px] text-text-dim"
                    :title="`来源插件：${s.pluginName}${s.pluginId ? '（' + s.pluginId + '）' : ''}`"
                  >{{ s.pluginName }}</span>
                  <span v-if="s.durationMs" class="shrink-0 text-[9px] text-text-dim">{{ s.durationMs }}ms</span>
                  <button
                    v-if="s.output"
                    type="button"
                    class="shrink-0 rounded px-1 text-[9px] text-text-dim hover:bg-raised hover:text-text-main"
                    :title="isStepOpen(m.id, i) ? '收起结果' : '展开结果'"
                    @click="toggleStep(m.id, i)"
                  >
                    {{ isStepOpen(m.id, i) ? '收起' : '结果' }}
                  </button>
                </template>
                <template v-else>
                  <span
                    v-if="s.readOnly"
                    class="shrink-0 rounded border border-primary/40 bg-primary/10 px-1 text-[9px] leading-4 text-primary"
                    title="建议模式自动执行的只读查询命令"
                  >只读</span>
                  <code class="min-w-0 flex-1 truncate font-mono text-[11px] text-text-main" :title="s.command">{{ s.command }}</code>
                  <span v-if="s.durationMs" class="shrink-0 text-[9px] text-text-dim">{{ s.durationMs }}ms</span>
                  <button
                    v-if="s.output"
                    type="button"
                    class="shrink-0 rounded px-1 text-[9px] text-text-dim hover:bg-raised hover:text-text-main"
                    :title="isStepOpen(m.id, i) ? '收起输出' : '展开输出'"
                    @click="toggleStep(m.id, i)"
                  >
                    {{ isStepOpen(m.id, i) ? '收起' : '输出' }}
                  </button>
                </template>
              </div>
              <div v-if="s.error" class="mt-1 whitespace-pre-wrap break-all text-[10px] leading-4 text-danger">{{ s.error }}</div>
              <pre
                v-if="s.output && isStepOpen(m.id, i)"
                class="mt-1 max-h-40 overflow-auto whitespace-pre-wrap break-all rounded bg-canvas p-1.5 font-mono text-[10px] leading-4 text-text-sub select-text"
              >{{ s.output }}</pre>
            </div>
          </div>

          <!-- 文本回复(自动识别 Markdown / JSON 渲染, DOMPurify 清洗; 链接点击改为复制不跳转) -->
          <div
            v-if="m.content"
            class="md-body md-chat min-w-0 break-words select-text"
            @click="onMarkdownClick"
            v-html="renderMarkdown(m.content)"
          ></div>

          <!-- 待确认执行的命令/脚本卡片(写操作、危险操作、强制拒绝) -->
          <div v-if="m.commands?.length" class="mt-1.5 space-y-1.5">
            <div
              v-for="(c, i) in m.commands"
              :key="i"
              class="rounded border bg-canvas px-1.5 py-1.5"
              :class="c.risk === 'deny' ? 'border-danger/50' : c.risk === 'destructive' ? 'border-warn/50' : c.risk === 'write' ? 'border-primary/35' : 'border-line/70'"
            >
              <div class="mb-1 flex items-center gap-1 text-[10px] leading-4">
                <template v-if="c.risk === 'deny'">
                  <ShieldAlert :size="11" class="shrink-0 text-danger"/>
                  <span class="text-danger">强制拒绝 · 不允许执行{{ c.note ? '（' + c.note + '）' : '' }}</span>
                </template>
                <template v-else-if="c.risk === 'destructive'">
                  <ShieldAlert :size="11" class="shrink-0 text-warn"/>
                  <span class="text-warn">危险操作 · 未自动执行，建议确认后执行{{ c.note ? '（' + c.note + '）' : '' }}</span>
                </template>
                <template v-else-if="c.risk === 'write'">
                  <PencilLine :size="11" class="shrink-0 text-primary"/>
                  <span class="text-text-sub">写操作 · 未自动执行，由你确认是否执行</span>
                </template>
                <template v-else>
                  <Terminal :size="11" class="shrink-0 text-text-dim"/>
                  <span class="text-text-dim">命令 {{ i + 1 }}</span>
                </template>
              </div>
              <pre class="max-h-36 overflow-auto whitespace-pre-wrap break-all font-mono text-[11px] leading-4 text-text-main select-text">{{ c.command }}</pre>
              <div class="mt-1 flex flex-wrap items-center gap-1">
                <button
                  type="button"
                  class="flex items-center gap-1 rounded border border-line px-1.5 py-0.5 text-[10px] text-text-sub transition hover:border-primary/50 hover:text-primary"
                  @click="copyText(c.command)"
                >
                  <Copy :size="10"/>复制
                </button>
                <!-- 单行命令: 填入终端命令行(不回车), 由用户按回车执行 -->
                <button
                  v-if="c.risk !== 'deny' && !c.command.includes('\n')"
                  type="button"
                  class="flex items-center gap-1 rounded border border-line px-1.5 py-0.5 text-[10px] text-text-sub transition hover:border-primary/50 hover:text-primary disabled:cursor-not-allowed disabled:opacity-40"
                  :disabled="!connected"
                  :title="'只写入终端命令行，不回车；确认后按回车执行'"
                  @click="fillTerminal(c.command)"
                >
                  <Terminal :size="10"/>填入终端
                </button>
                <!-- 多行脚本: 二次确认后整体发送到终端并回车执行 -->
                <button
                  v-if="c.risk !== 'deny' && c.command.includes('\n')"
                  type="button"
                  class="flex items-center gap-1 rounded border border-line px-1.5 py-0.5 text-[10px] text-text-sub transition hover:border-primary/50 hover:text-primary disabled:cursor-not-allowed disabled:opacity-40"
                  :disabled="!connected"
                  title="预览并向当前终端发送多行脚本执行（需二次确认）"
                  @click="askRunScript(c)"
                >
                  <Terminal :size="10"/>执行脚本
                </button>
                <span v-if="filledCommand && filledCommand === c.command" class="text-[10px] text-success">已填入，按回车执行</span>
              </div>
            </div>
          </div>

          <div v-if="m.cancelled" class="mt-1 text-[10px] text-text-dim">对话已停止</div>
        </div>
      </template>

      <!-- 错误提示 -->
      <div
        v-if="err"
        class="rounded border border-danger/40 bg-danger/10 px-2 py-1.5 text-[11px] leading-4 break-all text-danger"
      >{{ err }}</div>

      <!-- 运行中提示 -->
      <div v-if="busy" class="flex items-center gap-1.5 px-0.5 text-[11px] text-text-dim">
        <LoaderCircle :size="12" class="shrink-0 animate-spin text-primary"/>
        <span>{{ activeTask?.mode === 'suggest'
          ? 'AI 正在分析（只读查询自动执行，写操作会生成脚本）…'
          : activeTask?.mode === 'full'
            ? 'AI 正在分析并执行命令（仅硬性禁止操作会暂停确认）…'
            : 'AI 正在分析，写操作与危险命令会暂停请求确认…' }}</span>
      </div>
    </div>

    <!-- 底部输入卡片(参考 CodeBuddy: 输入框 + 下方模式/模型工具栏) -->
    <div class="shrink-0 border-t border-line/60 bg-panel p-2">
      <div
        v-if="!providers.length"
        class="mb-1.5 rounded border border-warn/40 bg-warn/10 px-2 py-1 text-[10px] leading-4 text-warn"
      >
        尚未配置 AI Provider，请先到「设置 → AI 助手」中添加。
      </div>
      <div
        v-if="activeTask && activeTask.mode !== 'suggest' && !connected && providers.length"
        class="mb-1.5 rounded border border-warn/40 bg-warn/10 px-2 py-1 text-[10px] leading-4 text-warn"
      >
        当前 SSH 会话尚未连接，标准/全权限模式不可用；可切换到建议模式生成脚本。
      </div>

      <div class="rounded-lg border border-line bg-canvas/50 transition focus-within:border-primary/50">
        <!-- 已选技能提示(仅本条消息生效, 发送后自动清除) -->
        <div v-if="selectedSkill" class="flex items-center gap-1 px-2 pt-1.5">
          <span
            class="flex min-w-0 items-center gap-1 rounded border border-primary/40 bg-primary/10 px-1.5 py-0.5 text-[10px] leading-4 text-primary"
            :title="selectedSkill.description"
          >
            <BookOpen :size="10" class="shrink-0"/>
            <span class="truncate">技能：{{ selectedSkill.name }}</span>
            <button
              type="button"
              class="shrink-0 rounded px-0.5 leading-3 transition hover:bg-primary/20"
              title="移除技能"
              @click="clearSkill"
            >×</button>
          </span>
          <span class="truncate text-[9px] text-text-dim">仅本条消息生效</span>
        </div>
        <NInput
          v-model:value="prompt"
          type="textarea"
          size="small"
          :autosize="{minRows: 2, maxRows: 6}"
          :disabled="busy"
          :bordered="false"
          :placeholder="inputPlaceholder"
          @keydown.ctrl.enter="send"
          @keydown.meta.enter="send"
        />
        <div class="relative flex items-center gap-1 px-1.5 pb-1.5">
          <!-- 模式切换(仅切换当前任务模式, 不清空对话) -->
          <div
            class="flex shrink-0 overflow-hidden rounded border border-line/80 bg-canvas p-0.5 text-[10px] leading-none"
            title="切换模式不会清空对话"
          >
            <button
              type="button"
              class="rounded-sm px-1.5 py-1 transition disabled:opacity-40"
              :class="activeTask?.mode === 'suggest' ? 'bg-primary/20 text-primary' : 'text-text-dim hover:text-text-main'"
              :disabled="busy"
              title="建议模式：只读查询自动执行，写操作生成脚本"
              @click="switchMode('suggest')"
            >
              建议
            </button>
            <button
              type="button"
              class="rounded-sm px-1.5 py-1 transition disabled:opacity-40"
              :class="activeTask?.mode === 'standard' ? 'bg-warn/20 text-warn' : 'text-text-dim hover:text-text-main'"
              :disabled="busy"
              title="标准模式：只读直接执行，写操作与危险命令需确认"
              @click="switchMode('standard')"
            >
              标准
            </button>
            <button
              type="button"
              class="rounded-sm px-1.5 py-1 transition disabled:opacity-40"
              :class="activeTask?.mode === 'full' ? 'bg-danger/20 text-danger' : 'text-text-dim hover:text-text-main'"
              :disabled="busy"
              title="全权限模式：命令直接执行，硬性禁止操作需逐条确认"
              @click="switchMode('full')"
            >
              全权限
            </button>
          </div>
          <!-- 附带终端输出开关 -->
          <button
            type="button"
            class="flex h-6 w-6 shrink-0 items-center justify-center rounded border transition disabled:opacity-40"
            :class="activeTask?.includeContext ? 'border-primary/50 bg-primary/15 text-primary' : 'border-line/70 text-text-dim hover:text-text-main'"
            :disabled="busy"
            :title="activeTask?.includeContext ? '已附带终端最近 120 行输出作为上下文（点击关闭）' : '未附带终端输出（点击开启）'"
            @click="toggleIncludeContext"
          >
            <Terminal :size="12"/>
          </button>
          <!-- 技能选择(操作手册, 仅本条消息生效; 也可由 AI 按任务自动调用 skill_load) -->
          <div class="shrink-0">
            <button
              type="button"
              class="flex h-6 w-6 items-center justify-center rounded border transition disabled:opacity-40"
              :class="selectedSkillId ? 'border-primary/50 bg-primary/15 text-primary' : 'border-line/70 text-text-dim hover:text-text-main'"
              :disabled="busy || !skills.length"
              :title="selectedSkill ? `已选择技能：${selectedSkill.name}（点击更换）` : '选择技能（按需加载操作手册步骤）'"
              @click="toggleSkillMenu"
            >
              <BookOpen :size="12"/>
            </button>
          </div>
          <!-- 模型选择(同时切换 Provider 与模型, 不清空对话) -->
          <div class="min-w-0 flex-1" title="选择模型（切换不会清空对话）">
            <NSelect
              :value="selectedModelValue"
              size="tiny"
              :options="modelOptions"
              :disabled="busy || !providers.length"
              :placeholder="providers.length ? '选择模型' : '未配置 Provider'"
              filterable
              class="w-full"
              @update:value="onModelChange"
            />
          </div>
          <!-- 停止 / 发送 -->
          <button
            v-if="busy"
            type="button"
            class="flex h-6 w-6 shrink-0 items-center justify-center rounded-full border border-danger/50 bg-danger/15 text-danger transition hover:bg-danger/25"
            title="停止当前请求（会中断正在执行的命令）"
            @click="stopRun"
          >
            <Square :size="10"/>
          </button>
          <button
            v-else
            type="button"
            class="flex h-6 w-6 shrink-0 items-center justify-center rounded-full border border-primary/50 bg-primary text-white transition hover:bg-primary/85 disabled:cursor-not-allowed disabled:opacity-40"
            :disabled="!prompt.trim() || !providers.length"
            title="发送（Ctrl+Enter）"
            @click="send"
          >
            <ArrowUp :size="13"/>
          </button>
          <!-- 技能列表(向上展开, 与输入卡片等宽; 点击遮罩关闭) -->
          <template v-if="skillMenuOpen">
            <div class="fixed inset-0 z-30" @click="skillMenuOpen = false"></div>
            <div class="absolute bottom-full left-0 right-0 z-40 mb-1 max-h-64 overflow-y-auto rounded-md border border-line bg-panel p-1 shadow-xl">
              <div class="flex items-center justify-between gap-1 px-1.5 py-1 text-[10px] text-text-dim">
                <span class="truncate">技能（{{ skills.length }}）· 仅本条消息生效</span>
                <button
                  v-if="selectedSkillId"
                  type="button"
                  class="shrink-0 rounded px-1 text-text-dim transition hover:bg-raised hover:text-text-main"
                  @click="clearSkill"
                >不使用技能</button>
              </div>
              <button
                v-for="sk in skills"
                :key="sk.id"
                type="button"
                class="block w-full rounded px-1.5 py-1 text-left transition"
                :class="sk.id === selectedSkillId ? 'bg-primary/15' : 'hover:bg-raised/70'"
                :title="sk.description"
                @click="chooseSkill(sk.id)"
              >
                <div class="flex items-center gap-1">
                  <span
                    class="min-w-0 flex-1 truncate text-[11px]"
                    :class="sk.id === selectedSkillId ? 'text-primary' : 'text-text-main'"
                  >{{ sk.name }}</span>
                  <span v-if="sk.source === 'user'" class="shrink-0 rounded border border-line px-0.5 text-[9px] leading-3 text-text-dim">自定义</span>
                </div>
                <div class="mt-0.5 truncate text-[9px] leading-3 text-text-dim">{{ sk.description }}</div>
              </button>
              <div v-if="!skills.length" class="px-1.5 py-2 text-[10px] text-text-dim">暂无可用技能</div>
            </div>
          </template>
        </div>
      </div>
      <div class="mt-1 flex items-center gap-1 px-0.5 text-[10px] leading-4 text-text-dim">
        <span class="min-w-0 truncate">{{ modeHint }}</span>
        <span class="ml-auto shrink-0">
          {{ activeTask?.mode === 'suggest'
            ? (connected ? '只读可自动执行' : '未连接：仅生成脚本')
            : activeTask?.mode === 'full'
              ? (connected ? '命令直接执行' : '未连接')
              : (connected ? '只读直接执行 · 写操作确认' : '未连接') }}
        </span>
      </div>
    </div>

    <!-- 标准模式: 危险命令二次确认弹窗(可拖动) -->
    <ModalFrame
      :show="confirmOpen"
      :title="confirmTitle"
      :width="440"
      @update:show="onConfirmShowChange"
    >
      <div class="flex flex-col gap-2">
        <div class="text-[12px] leading-5 text-text-sub">
          {{ confirmDesc }}
        </div>
        <pre class="max-h-32 overflow-auto whitespace-pre-wrap break-all rounded border border-danger/40 bg-danger/10 p-2 font-mono text-[11px] leading-4 text-danger select-text">{{ confirmState.command }}</pre>
        <div v-if="confirmState.reason" class="flex items-start gap-1 text-[11px] leading-4 text-warn">
          <ShieldAlert :size="12" class="mt-0.5 shrink-0"/>
          <span>风险提示：{{ confirmState.reason }}</span>
        </div>
        <div class="text-[10px] leading-4 text-text-dim">
          {{ confirmHint }}
        </div>
      </div>
      <template #footer>
        <button
          type="button"
          class="rounded border border-line px-2.5 py-1 text-[12px] text-text-sub transition hover:bg-raised hover:text-text-main"
          @click="resolveConfirm('stop')"
        >
          停止任务
        </button>
        <button
          type="button"
          class="rounded border border-warn/50 bg-warn/10 px-2.5 py-1 text-[12px] text-warn transition hover:bg-warn/20"
          @click="resolveConfirm('reject')"
        >
          拒绝执行
        </button>
        <button
          type="button"
          class="rounded border border-danger/50 bg-danger/15 px-2.5 py-1 text-[12px] text-danger transition hover:bg-danger/25"
          @click="resolveConfirm('approve')"
        >
          允许执行
        </button>
      </template>
    </ModalFrame>

    <!-- 多行脚本执行确认弹窗(可拖动) -->
    <ModalFrame
      :show="!!scriptConfirm"
      title="确认执行脚本"
      :width="480"
      @update:show="(v: boolean) => { if (!v) cancelRunScript() }"
    >
      <div v-if="scriptConfirm" class="flex flex-col gap-2">
        <div class="text-[12px] leading-5 text-text-sub">
          {{ scriptConfirm.risk === 'destructive' ? '该脚本被标记为危险操作' : '该脚本包含写操作' }}，建议模式下不会自动执行。
          确认后将把脚本发送到当前终端并回车执行，请先检查内容。
        </div>
        <pre class="max-h-56 overflow-auto whitespace-pre-wrap break-all rounded border p-2 font-mono text-[11px] leading-4 text-text-main select-text" :class="scriptConfirm.risk === 'destructive' ? 'border-warn/50 bg-warn/5' : 'border-primary/35 bg-canvas'">{{ scriptConfirm.command }}</pre>
        <div v-if="scriptConfirm.note" class="flex items-start gap-1 text-[11px] leading-4 text-warn">
          <ShieldAlert :size="12" class="mt-0.5 shrink-0"/>
          <span>风险提示：{{ scriptConfirm.note }}</span>
        </div>
      </div>
      <template #footer>
        <button
          type="button"
          class="rounded border border-line px-2.5 py-1 text-[12px] text-text-sub transition hover:bg-raised hover:text-text-main"
          @click="cancelRunScript"
        >
          取消
        </button>
        <button
          type="button"
          class="rounded border border-line px-2.5 py-1 text-[12px] text-text-sub transition hover:border-primary/50 hover:text-primary"
          @click="copyScriptAndClose"
        >
          复制脚本
        </button>
        <button
          type="button"
          class="rounded border px-2.5 py-1 text-[12px] transition"
          :class="scriptConfirm?.risk === 'destructive'
            ? 'border-danger/50 bg-danger/15 text-danger hover:bg-danger/25'
            : 'border-primary/50 bg-primary/15 text-primary hover:bg-primary/25'"
          @click="confirmRunScript"
        >
          确认执行
        </button>
      </template>
    </ModalFrame>

    <!-- 删除任务确认 -->
    <ConfirmDialog
      v-model:show="deleteOpen"
      title="删除任务"
      :message="`确认删除任务「${deleteTarget?.title || '新任务'}」？该任务的对话记录与上下文会被移除，无法恢复。`"
      confirm-text="确认删除"
      danger
      :width="420"
      @confirm="doDeleteTask"
      @cancel="cancelDeleteTask"
    />

    <!-- 清空当前对话确认 -->
    <ConfirmDialog
      v-model:show="clearOpen"
      title="清空当前对话"
      message="确认清空当前任务的全部消息与 AI 上下文？任务会保留但内容无法恢复。"
      confirm-text="确认清空"
      danger
      :width="420"
      @confirm="doClear"
      @cancel="clearOpen = false"
    />
  </div>
</template>
