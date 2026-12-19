<script lang="ts" setup>
/**
 * SSH 会话 AI 助手面板(右侧栏 AI tab)。
 * 两种模式:
 *  - 建议模式(默认): 只生成命令脚本, 不执行; 支持复制或填入当前终端(不回车)。
 *  - 标准模式: AI 通过 ssh_exec 直接在当前 SSH 连接执行命令并汇报结果;
 *    危险命令(rm/chmod 777/重启关键服务等)弹窗二次确认, 强制拒绝类命令直接拒绝。
 * 终端最近输出由 TerminalView 经 getTerminalContext 提供, 作为不可信上下文附带发送。
 */
import {computed, nextTick, onBeforeUnmount, onMounted, ref} from 'vue'
import {NInput, NSelect, NSwitch, useMessage} from 'naive-ui'
import {
  Bot, Copy, Eraser, LoaderCircle, Send, ShieldAlert, Square, Terminal
} from 'lucide-vue-next'
import ModalFrame from '@/components/common/ModalFrame.vue'
import {
  AIProviderList, AISshCancel, AISshChat, AISshConfirm, AISshReset, ClipboardSetText
} from '@/bridge'
import {model} from '@/bridge/models'
import {useTabStore} from '@/stores/tab'
import {execRawOnPane, paneLive} from '@/utils/exec'

type Mode = 'suggest' | 'standard'

/** 界面展示的执行步骤(由后端 AISshStep 映射)。 */
interface UiStep {
  command: string
  risk?: string
  status: string
  output?: string
  error?: string
  durationMs?: number
}

/** 界面展示的命令建议(由后端 AISshCommand 映射)。 */
interface UiCommand {
  command: string
  risk: string
  note?: string
}

/** 一条对话消息(用户或 AI)。 */
interface UiMsg {
  id: number
  role: 'user' | 'assistant'
  content: string
  commands?: UiCommand[]
  steps?: UiStep[]
  cancelled?: boolean
  providerName?: string
  model?: string
}

const props = defineProps<{
  sessionId: string
  connId?: string
  /** 取当前终端最近输出(由 TerminalView 提供) */
  getTerminalContext?: () => string
  /** 命令填入终端后聚焦终端(由 TerminalView 提供) */
  focusTerminal?: () => void
}>()

const message = useMessage()
const tabStore = useTabStore()

/** 后端会话上下文 key: 以窗格连接 ID 为准, 同会话多开时互不串话。 */
const sessionKey = computed(() => props.connId || props.sessionId)

/** 当前窗格(用于判断连接状态与写入命令)。 */
function ownPane() {
  return tabStore.tabs.flatMap((t) => t.panes).find((p) => p.id === props.connId) || null
}
const connected = computed(() => paneLive(ownPane()))

/* ---- 模式 / Provider ---- */
const mode = ref<Mode>('suggest')
const providers = ref<model.AIProvider[]>([])
const providerId = ref('')
const includeContext = ref(true)
const providerOptions = computed(() =>
  providers.value.map((p) => ({
    label: `${p.name}${p.model ? ' · ' + p.model : ''}${p.isDefault ? '（默认）' : ''}`,
    value: p.id
  }))
)

async function loadProviders() {
  try {
    providers.value = await AIProviderList()
  } catch {
    providers.value = []
  }
  if (providerId.value && providers.value.some((p) => p.id === providerId.value)) return
  const def = providers.value.find((p) => p.isDefault) || providers.value[0]
  providerId.value = def?.id || ''
}

/* ---- 对话状态 ---- */
const messages = ref<UiMsg[]>([])
const prompt = ref('')
const busy = ref(false)
const err = ref('')
const scrollRef = ref<HTMLElement | null>(null)
/** 请求世代号: 清空/切换模式/卸载时自增, 使进行中的回调结果失效。 */
let runSeq = 0
let msgSeq = 0
/** 已填入终端的命令(用于显示"已填入, 按回车执行"提示)。 */
const filledCommand = ref('')
/** 步骤输出展开状态: key = `${msgId}:${stepIndex}`。 */
const expandedSteps = ref<Record<string, boolean>>({})

function errText(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
}

function scrollToBottom() {
  void nextTick(() => {
    const el = scrollRef.value
    if (el) el.scrollTop = el.scrollHeight
  })
}

onMounted(() => {
  void loadProviders()
})

onBeforeUnmount(() => {
  // 释放后端会话与挂起请求, 避免残留上下文占用内存。
  runSeq++
  void AISshCancel(sessionKey.value).catch(() => undefined)
  void AISshReset(sessionKey.value).catch(() => undefined)
})

/** 切换模式: 清空前后端上下文, 避免不同模式的提示词/工具混用。 */
function switchMode(next: Mode) {
  if (mode.value === next || busy.value) return
  mode.value = next
  void (async () => {
    runSeq++
    try {
      await AISshReset(sessionKey.value)
    } catch {
      /* 忽略重置失败 */
    }
    messages.value = []
    err.value = ''
    expandedSteps.value = {}
    message.info(next === 'standard' ? '已切换到标准模式（AI 可直接执行命令）' : '已切换到建议模式（只生成命令，不执行）')
  })()
}

/** 清空当前对话(同时停止进行中的请求与挂起的确认弹窗)。 */
async function clearChat() {
  runSeq++
  busy.value = false
  resolveConfirm('stop')
  try {
    await AISshReset(sessionKey.value)
  } catch {
    /* 忽略重置失败 */
  }
  messages.value = []
  err.value = ''
  expandedSteps.value = {}
  filledCommand.value = ''
}

/* ---- 危险命令确认弹窗 ---- */
const confirmOpen = ref(false)
const confirmState = ref({command: '', reason: ''})
let confirmResolve: ((v: 'approve' | 'reject' | 'stop') => void) | null = null

function askDangerConfirm(command: string, reason: string): Promise<'approve' | 'reject' | 'stop'> {
  confirmState.value = {command, reason}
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

/* ---- 结果映射 ---- */
function mapSteps(list: model.AISshStep[] | null | undefined): UiStep[] {
  return (list || []).map((s) => ({
    command: s.command || '',
    risk: s.risk || '',
    status: s.status || '',
    output: s.output || '',
    error: s.error || '',
    durationMs: s.durationMs || 0
  }))
}

/** 首次应用一轮结果(文本/命令/步骤)。中途中止时只显示"对话已停止", 不重复展示占位文本。 */
function applyResult(msg: UiMsg, res: model.AISshResult) {
  if (res.content && !res.cancelled) msg.content = res.content
  if (res.commands?.length) {
    msg.commands = res.commands.map((c) => ({
      command: c.command || '',
      risk: c.risk || 'normal',
      note: c.note || ''
    }))
  }
  if (res.steps?.length) msg.steps = [...(msg.steps || []), ...mapSteps(res.steps)]
  if (res.providerName) msg.providerName = res.providerName
  if (res.model) msg.model = res.model
  if (res.cancelled) msg.cancelled = true
  scrollToBottom()
}

/** 追加确认后的后续结果(可能再有步骤/文本/取消)。 */
function appendResult(msg: UiMsg, res: model.AISshResult) {
  if (res.steps?.length) msg.steps = [...(msg.steps || []), ...mapSteps(res.steps)]
  if (res.content && !res.cancelled) msg.content = res.content
  if (res.providerName) msg.providerName = res.providerName
  if (res.model) msg.model = res.model
  if (res.cancelled) msg.cancelled = true
  scrollToBottom()
}

/* ---- 发送 ---- */
async function send() {
  if (busy.value) return
  const text = prompt.value.trim()
  if (!text) return
  if (!providerId.value) {
    message.warning('尚未配置 AI Provider，请先到 设置 → AI 助手 中添加')
    return
  }
  if (mode.value === 'standard' && !connected.value) {
    message.warning('当前 SSH 会话尚未连接，无法使用标准模式')
    return
  }
  const token = ++runSeq
  const userMsg: UiMsg = {id: ++msgSeq, role: 'user', content: text}
  const aiMsg: UiMsg = {id: ++msgSeq, role: 'assistant', content: '', steps: [], commands: []}
  messages.value.push(userMsg, aiMsg)
  prompt.value = ''
  err.value = ''
  filledCommand.value = ''
  busy.value = true
  scrollToBottom()

  try {
    const req = new model.AISshRequest({
      sessionKey: sessionKey.value,
      connId: props.connId || '',
      sessionId: props.sessionId || '',
      providerId: providerId.value,
      mode: mode.value,
      prompt: text,
      context: includeContext.value ? (props.getTerminalContext?.() || '') : '',
      includeContext: includeContext.value
    })
    let res = await AISshChat(req)
    if (token !== runSeq) return
    applyResult(aiMsg, res)

    // 危险命令二次确认: 确认/拒绝后继续推进, 直到完成或用户停止。
    while (res.pending) {
      const pending = res.pending
      const answer = await askDangerConfirm(pending.command || '', pending.reason || '')
      if (token !== runSeq) return
      if (answer === 'stop') {
        // 停止整个流程: 清理后端挂起命令与上下文(保留前端已展示的记录)。
        await AISshReset(sessionKey.value).catch(() => undefined)
        aiMsg.cancelled = true
        break
      }
      const confirmReq = new model.AISshConfirmRequest({
        sessionKey: sessionKey.value,
        approve: answer === 'approve'
      })
      res = await AISshConfirm(confirmReq)
      if (token !== runSeq) return
      appendResult(aiMsg, res)
    }
  } catch (e) {
    if (token === runSeq) {
      err.value = errText(e)
      message.error(err.value)
    }
  } finally {
    if (token === runSeq) {
      busy.value = false
      scrollToBottom()
    }
  }
}

/** 停止当前请求(模型调用与正在执行的命令会随之中断)。 */
async function stopRun() {
  if (!busy.value) return
  try {
    await AISshCancel(sessionKey.value)
  } catch (e) {
    message.error('停止失败: ' + errText(e))
  }
}

/* ---- 命令卡片操作 ---- */
async function copyText(text: string, label = '命令') {
  if (!text) return
  try {
    await ClipboardSetText(text)
    message.success(`已复制${label}`)
  } catch (e) {
    message.error('复制失败: ' + errText(e))
  }
}

/** 填入当前终端命令行(不回车), 之后聚焦终端, 由用户确认后按回车执行。 */
async function fillTerminal(cmd: string) {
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

/* ---- 展示辅助 ---- */
function stepLabel(status: string): string {
  switch (status) {
    case 'done': return '已执行'
    case 'failed': return '执行失败'
    case 'denied': return '强制拒绝'
    case 'rejected': return '已拒绝'
    case 'blocked': return '未执行'
    default: return status || '—'
  }
}

function stepBadgeClass(status: string): string {
  switch (status) {
    case 'done': return 'border-success/40 bg-success/10 text-success'
    case 'failed': return 'border-danger/40 bg-danger/10 text-danger'
    case 'denied': return 'border-danger/40 bg-danger/10 text-danger'
    case 'rejected': return 'border-warn/40 bg-warn/10 text-warn'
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
  return m.id === messages.value[messages.value.length - 1]?.id
}
</script>

<template>
  <div class="flex h-full min-h-0 min-w-0 flex-col bg-panel">
    <!-- 顶部: 模式切换 + Provider + 清空 -->
    <div class="flex shrink-0 flex-col gap-1.5 border-b border-line/60 px-2 py-2">
      <div class="flex items-center gap-1">
        <div class="flex min-w-0 flex-1 items-center gap-0.5 rounded border border-line/60 bg-canvas/40 p-0.5">
          <button
            type="button"
            class="flex-1 rounded px-1.5 py-1 text-[11px] transition disabled:opacity-50"
            :class="mode === 'suggest' ? 'bg-primary/20 text-primary' : 'text-text-sub hover:bg-raised hover:text-text-main'"
            title="只生成命令脚本，不执行；可复制或填入终端"
            :disabled="busy"
            @click="switchMode('suggest')"
          >
            建议模式
          </button>
          <button
            type="button"
            class="flex-1 rounded px-1.5 py-1 text-[11px] transition disabled:opacity-50"
            :class="mode === 'standard' ? 'bg-warn/20 text-warn' : 'text-text-sub hover:bg-raised hover:text-text-main'"
            title="AI 可直接在当前服务器执行命令；危险命令需二次确认"
            :disabled="busy"
            @click="switchMode('standard')"
          >
            标准模式
          </button>
        </div>
        <button
          type="button"
          class="flex h-6 w-6 shrink-0 items-center justify-center rounded text-text-dim transition hover:bg-raised hover:text-text-main disabled:opacity-40"
          title="清空对话"
          :disabled="!messages.length && !busy"
          @click="clearChat"
        >
          <Eraser :size="13"/>
        </button>
      </div>
      <div class="flex items-center gap-1.5">
        <NSelect
          v-model:value="providerId"
          size="tiny"
          :options="providerOptions"
          placeholder="选择 AI Provider"
          :disabled="busy || !providers.length"
          class="min-w-0 flex-1"
        />
      </div>
      <div class="text-[10px] leading-4 text-text-dim">
        <template v-if="mode === 'suggest'">建议模式：只生成命令与说明，不自动执行；可复制或填入终端。</template>
        <template v-else>标准模式：AI 在当前 SSH 连接直接执行命令；危险命令弹窗确认，强制拒绝类直接拒绝。</template>
      </div>
      <div
        v-if="!providers.length"
        class="rounded border border-warn/40 bg-warn/10 px-2 py-1 text-[10px] leading-4 text-warn"
      >
        尚未配置 AI Provider，请先到「设置 → AI 助手」中添加。
      </div>
      <div
        v-if="mode === 'standard' && !connected"
        class="rounded border border-warn/40 bg-warn/10 px-2 py-1 text-[10px] leading-4 text-warn"
      >
        当前 SSH 会话尚未连接，标准模式不可用。
      </div>
    </div>

    <!-- 消息区 -->
    <div ref="scrollRef" class="min-h-0 min-w-0 flex-1 space-y-3 overflow-y-auto overflow-x-hidden p-2">
      <div
        v-if="!messages.length && !busy"
        class="flex h-full flex-col items-center justify-center gap-2 px-3 text-center text-[11px] leading-5 text-text-dim"
      >
        <Bot :size="30" class="text-text-dim"/>
        <div>{{ mode === 'suggest' ? '描述你要做什么，AI 会给出命令和简短说明' : '描述要完成的运维任务，AI 会直接执行并汇报结果' }}</div>
        <div class="text-[10px]">例如：“查看磁盘占用最大的前 5 个目录”、“检查 nginx 服务状态”</div>
      </div>

      <template v-for="m in messages" :key="m.id">
        <!-- 用户消息 -->
        <div v-if="m.role === 'user'" class="flex justify-end">
          <div class="max-w-[92%] rounded-md rounded-tr-sm border border-primary/30 bg-primary/10 px-2 py-1.5 text-[12px] leading-5 whitespace-pre-wrap break-words text-text-main select-text">{{ m.content }}</div>
        </div>

        <!-- AI 消息 -->
        <div v-else class="min-w-0">
          <div class="mb-1 flex items-center gap-1 text-[10px] text-text-dim">
            <Bot :size="11" class="text-primary"/>
            <span class="truncate">{{ m.providerName || 'AI' }}<template v-if="m.model"> / {{ m.model }}</template></span>
            <span v-if="isLiveAssistant(m)" class="ml-auto flex shrink-0 items-center gap-1 text-text-dim">
              <LoaderCircle :size="10" class="animate-spin text-primary"/>
              {{ mode === 'suggest' ? '生成中…' : '执行中…' }}
            </span>
          </div>

          <!-- 标准模式: 执行步骤 -->
          <div v-if="m.steps?.length" class="mb-1.5 space-y-1">
            <div
              v-for="(s, i) in m.steps"
              :key="i"
              class="rounded border border-line/60 bg-canvas/40 px-1.5 py-1"
            >
              <div class="flex min-w-0 items-center gap-1">
                <span class="shrink-0 rounded border px-1 text-[9px] leading-4" :class="stepBadgeClass(s.status)">{{ stepLabel(s.status) }}</span>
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
              </div>
              <div v-if="s.error" class="mt-1 whitespace-pre-wrap break-all text-[10px] leading-4 text-danger">{{ s.error }}</div>
              <pre
                v-if="s.output && isStepOpen(m.id, i)"
                class="mt-1 max-h-40 overflow-auto whitespace-pre-wrap break-all rounded bg-canvas p-1.5 font-mono text-[10px] leading-4 text-text-sub select-text"
              >{{ s.output }}</pre>
            </div>
          </div>

          <!-- 文本回复 -->
          <div
            v-if="m.content"
            class="text-[12px] leading-5 whitespace-pre-wrap break-words text-text-sub select-text"
          >{{ m.content }}</div>

          <!-- 建议模式: 命令卡片 -->
          <div v-if="m.commands?.length" class="mt-1.5 space-y-1.5">
            <div
              v-for="(c, i) in m.commands"
              :key="i"
              class="rounded border bg-canvas px-1.5 py-1.5"
              :class="c.risk === 'deny' ? 'border-danger/50' : c.risk === 'destructive' ? 'border-warn/50' : 'border-line/70'"
            >
              <div class="mb-1 flex items-center gap-1 text-[10px] leading-4">
                <template v-if="c.risk === 'deny'">
                  <ShieldAlert :size="11" class="shrink-0 text-danger"/>
                  <span class="text-danger">强制拒绝{{ c.note ? ' · ' + c.note : '' }}</span>
                </template>
                <template v-else-if="c.risk === 'destructive'">
                  <ShieldAlert :size="11" class="shrink-0 text-warn"/>
                  <span class="text-warn">危险命令{{ c.note ? ' · ' + c.note : '' }}</span>
                </template>
                <template v-else>
                  <Terminal :size="11" class="shrink-0 text-text-dim"/>
                  <span class="text-text-dim">命令 {{ i + 1 }}</span>
                </template>
              </div>
              <pre class="max-h-32 overflow-auto whitespace-pre-wrap break-all font-mono text-[11px] leading-4 text-text-main select-text">{{ c.command }}</pre>
              <div class="mt-1 flex flex-wrap items-center gap-1">
                <button
                  type="button"
                  class="flex items-center gap-1 rounded border border-line px-1.5 py-0.5 text-[10px] text-text-sub transition hover:border-primary/50 hover:text-primary"
                  @click="copyText(c.command)"
                >
                  <Copy :size="10"/>复制
                </button>
                <button
                  type="button"
                  class="flex items-center gap-1 rounded border border-line px-1.5 py-0.5 text-[10px] text-text-sub transition hover:border-primary/50 hover:text-primary disabled:cursor-not-allowed disabled:opacity-40"
                  :disabled="c.risk === 'deny' || !connected"
                  :title="c.risk === 'deny' ? '命中强制拒绝规则的命令不允许填入终端' : '只写入终端命令行，不回车'"
                  @click="fillTerminal(c.command)"
                >
                  <Terminal :size="10"/>填入终端
                </button>
                <span v-if="filledCommand === c.command" class="text-[10px] text-success">已填入，按回车执行</span>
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
        <span>{{ mode === 'suggest' ? 'AI 正在生成建议…' : 'AI 正在分析并执行命令，请稍候（危险命令会暂停请求确认）…' }}</span>
      </div>
    </div>

    <!-- 输入区 -->
    <div class="shrink-0 border-t border-line/60 bg-panel p-2">
      <NInput
        v-model:value="prompt"
        type="textarea"
        size="small"
        :autosize="{minRows: 2, maxRows: 5}"
        :disabled="busy"
        :placeholder="mode === 'suggest' ? '描述需求，AI 生成命令建议（Ctrl+Enter 发送）' : '描述要执行的运维任务（Ctrl+Enter 发送）'"
        @keydown.ctrl.enter="send"
      />
      <div class="mt-1.5 flex items-center gap-1.5">
        <label
          class="flex cursor-pointer items-center gap-1 text-[10px] text-text-dim"
          title="发送时附带当前终端最近 120 行输出作为上下文（按不可信数据处理）"
        >
          <NSwitch v-model:value="includeContext" size="small" :disabled="busy"/>
          附带终端输出
        </label>
        <div class="ml-auto flex items-center gap-1">
          <button
            v-if="busy"
            type="button"
            class="flex items-center gap-1 rounded border border-danger/50 bg-danger/10 px-2 py-1 text-[11px] text-danger transition hover:bg-danger/20"
            title="停止当前请求（会中断正在执行的命令）"
            @click="stopRun"
          >
            <Square :size="10"/>停止
          </button>
          <button
            type="button"
            class="flex items-center gap-1 rounded border border-primary/50 bg-primary/15 px-2 py-1 text-[11px] text-primary transition hover:bg-primary/25 disabled:cursor-not-allowed disabled:opacity-40"
            :disabled="busy || !prompt.trim() || !providerId"
            @click="send"
          >
            <Send :size="11"/>发送
          </button>
        </div>
      </div>
    </div>

    <!-- 危险命令二次确认弹窗(可拖动) -->
    <ModalFrame
      :show="confirmOpen"
      title="确认执行危险命令"
      :width="440"
      @update:show="onConfirmShowChange"
    >
      <div class="flex flex-col gap-2">
        <div class="text-[12px] leading-5 text-text-sub">
          标准模式下 AI 请求在服务器上执行以下危险命令，请确认是否允许执行。
        </div>
        <pre class="max-h-32 overflow-auto whitespace-pre-wrap break-all rounded border border-danger/40 bg-danger/10 p-2 font-mono text-[11px] leading-4 text-danger select-text">{{ confirmState.command }}</pre>
        <div v-if="confirmState.reason" class="flex items-start gap-1 text-[11px] leading-4 text-warn">
          <ShieldAlert :size="12" class="mt-0.5 shrink-0"/>
          <span>风险提示：{{ confirmState.reason }}</span>
        </div>
        <div class="text-[10px] leading-4 text-text-dim">
          允许：立即执行该命令并把结果交给 AI 继续处理；拒绝：不执行，让 AI 换一种方案；停止：结束当前任务。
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
  </div>
</template>
