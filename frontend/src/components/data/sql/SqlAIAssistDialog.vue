<script lang="ts" setup>
/**
 * SQL AI 助手弹窗(可拖动/可缩放): 生成 / 优化 / 解释 SQL。
 * 只展示模型回复与提取出的 SQL, 由用户点击「替换编辑器内容 / 追加 / 复制」, 不会自动执行。
 */
import {computed, ref, watch} from 'vue'
import {NButton, NInput, NSelect, NSwitch, useMessage} from 'naive-ui'
import {Copy, Sparkles} from 'lucide-vue-next'
import ModalFrame from '@/components/common/ModalFrame.vue'
import {AISqlAssist, AIProviderList, ClipboardSetText} from '@/bridge'
import {aiReplyToHtmlCached} from '@/utils/markdown'
import {model} from '@/bridge/models'

const props = defineProps<{
  show: boolean
  connectionId: string
  protocol?: string
  database?: string
  schema?: string
  /** 编辑器全文 */
  sql: string
  /** 打开弹窗时的编辑器选中内容(选中优先) */
  selectedSql: string
  errorText?: string
  connected: boolean
}>()
const emit = defineEmits<{
  'update:show': [v: boolean]
  replace: [sql: string]
  append: [sql: string]
}>()

const message = useMessage()

type Action = 'generate' | 'optimize' | 'explain'
const action = ref<Action>('generate')
const actionOptions: {label: string; value: Action; hint: string}[] = [
  {label: '生成 SQL', value: 'generate', hint: '根据自然语言需求生成 SQL'},
  {label: '优化 SQL', value: 'optimize', hint: '分析正确性与性能问题并给出优化后的 SQL'},
  {label: '解释 SQL', value: 'explain', hint: '解释 SQL 的作用、执行逻辑与潜在风险'}
]
const actionHint = computed(() => actionOptions.find((x) => x.value === action.value)?.hint || '')
const runLabel = computed(() => {
  if (action.value === 'optimize') return '开始优化'
  if (action.value === 'explain') return '开始解释'
  return '开始生成'
})

const providers = ref<model.AIProvider[]>([])
const providerId = ref('')
const prompt = ref('')
const includeSchema = ref(true)
const busy = ref(false)
const err = ref('')
const result = ref<model.AISqlAssistResult | null>(null)

const providerOptions = computed(() =>
  providers.value.map((p) => ({
    label: `${p.name}${p.model ? ' · ' + p.model : ''}${p.isDefault ? '（默认）' : ''}`,
    value: p.id
  }))
)

/** 优化/解释目标 SQL: 打开时有选中用选中, 否则用全文。 */
const targetSql = computed(() => (props.selectedSql || '').trim() || (props.sql || '').trim())
const usingSelection = computed(() => Boolean((props.selectedSql || '').trim()))

function errText(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
}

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

watch(
  () => props.show,
  (v) => {
    if (!v) return
    err.value = ''
    result.value = null
    prompt.value = ''
    includeSchema.value = props.connected
    void loadProviders()
  }
)

async function run() {
  if (busy.value) return
  if (!providerId.value) {
    message.warning('尚未配置 AI Provider，请先到 设置 → AI 助手 中添加')
    return
  }
  if (action.value === 'generate' && !prompt.value.trim()) {
    message.warning('请输入要生成的 SQL 需求')
    return
  }
  if (action.value !== 'generate' && !targetSql.value) {
    message.warning('编辑器中还没有可处理的 SQL')
    return
  }
  busy.value = true
  err.value = ''
  result.value = null
  try {
    const req = new model.AISqlAssistRequest({
      connectionId: props.connectionId,
      action: action.value,
      prompt: action.value === 'generate' ? prompt.value.trim() : '',
      sql: action.value === 'generate' ? '' : targetSql.value,
      errorText: props.errorText || '',
      protocol: props.protocol || '',
      database: props.database || '',
      schema: props.schema || '',
      providerId: providerId.value,
      includeSchema: includeSchema.value && props.connected
    })
    result.value = await AISqlAssist(req)
  } catch (e) {
    err.value = errText(e)
    message.error(err.value)
  } finally {
    busy.value = false
  }
}

async function copyText(text: string, label = '内容') {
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

function onReplace() {
  if (!result.value?.sql) return
  emit('replace', result.value.sql)
  message.success('已替换编辑器内容（不会自动执行）')
}

function onAppend() {
  if (!result.value?.sql) return
  emit('append', result.value.sql)
  message.success('已追加到编辑器末尾（不会自动执行）')
}
</script>

<template>
  <ModalFrame
    :show="props.show"
    title="SQL AI 助手"
    resizable
    :default-width="780"
    :default-height="560"
    :min-width="620"
    :min-height="420"
    storage-key="sql-ai-assist"
    @update:show="(v: boolean) => emit('update:show', v)"
  >
    <div class="flex h-full min-h-0 flex-col gap-2.5">
      <!-- 配置行 -->
      <div class="flex shrink-0 flex-wrap items-center gap-2">
        <span class="text-[11px] text-text-dim">Provider</span>
        <NSelect
          v-model:value="providerId"
          size="small"
          :options="providerOptions"
          placeholder="未配置 AI Provider"
          style="width: 240px"
        />
        <label class="flex items-center gap-1.5 text-[11px] text-text-sub" title="勾选后会把当前库表结构 DDL 作为上下文发送给模型">
          <NSwitch v-model:value="includeSchema" size="small" :disabled="!props.connected"/>
          附带表结构
        </label>
        <span class="ml-auto text-[10px] text-text-dim">{{ actionHint }}</span>
      </div>

      <!-- 动作切换 -->
      <div class="flex shrink-0 items-center gap-1 rounded border border-line/60 bg-canvas/40 p-1">
        <button
          v-for="a in actionOptions"
          :key="a.value"
          type="button"
          class="flex-1 rounded px-2 py-1 text-[12px] transition"
          :class="action === a.value ? 'bg-primary/20 text-primary' : 'text-text-sub hover:bg-raised hover:text-text-main'"
          @click="action = a.value"
        >
          {{ a.label }}
        </button>
      </div>

      <div
        v-if="!providers.length && !busy"
        class="shrink-0 rounded border border-warn/40 bg-warn/10 px-2 py-1.5 text-[11px] leading-4 text-warn"
      >
        尚未配置 AI Provider，请先到「设置 → AI 助手」中添加并测试连接。
      </div>

      <!-- 输入区 -->
      <div v-if="action === 'generate'" class="shrink-0">
        <div class="mb-1 text-[11px] text-text-dim">需求描述（Ctrl+Enter 生成）</div>
        <NInput
          v-model:value="prompt"
          type="textarea"
          size="small"
          :autosize="{minRows: 2, maxRows: 4}"
          placeholder="例如：查询最近 7 天每个用户的订单数量，按数量倒序，只取前 20 条"
          @keydown.ctrl.enter="run"
        />
      </div>
      <div v-else class="shrink-0">
        <div class="mb-1 flex items-center gap-1.5 text-[11px] text-text-dim">
          <span>{{ action === 'optimize' ? '待优化 SQL' : '待解释 SQL' }}</span>
          <span class="text-[10px]">({{ usingSelection ? '使用编辑器选中内容' : '使用编辑器全文' }})</span>
        </div>
        <pre class="max-h-28 overflow-auto whitespace-pre-wrap break-all rounded border border-line bg-canvas p-2 font-mono text-[11px] leading-4 text-text-sub">{{ targetSql || '（编辑器中没有 SQL）' }}</pre>
      </div>

      <!-- 错误 -->
      <div
        v-if="err"
        class="shrink-0 rounded border border-danger/40 bg-danger/10 px-2 py-1.5 text-[11px] leading-4 break-all text-danger"
      >
        {{ err }}
      </div>

      <!-- 结果区 -->
      <div v-if="result" class="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden">
        <div class="flex shrink-0 flex-wrap items-center gap-1.5 text-[11px]">
          <Sparkles :size="12" class="text-primary"/>
          <span class="text-text-sub">{{ result.providerName || 'AI' }} / {{ result.model || '-' }}</span>
          <span v-if="result.usage?.totalTokens" class="text-[10px] text-text-dim">{{ result.usage.totalTokens }} tokens</span>
          <button
            type="button"
            class="ml-auto flex items-center gap-1 rounded border border-line px-1.5 py-0.5 text-[10px] text-text-sub hover:border-primary/50 hover:text-primary"
            @click="copyText(result.content || '', '回复')"
          >
            <Copy :size="10"/>复制回复
          </button>
        </div>
        <template v-if="result.sql">
          <div class="flex shrink-0 flex-wrap items-center gap-1.5">
            <span class="text-[11px] font-semibold text-text-sub">提取的 SQL</span>
            <NButton size="tiny" type="primary" secondary @click="onReplace">替换编辑器内容</NButton>
            <NButton size="tiny" secondary @click="onAppend">追加到末尾</NButton>
            <NButton size="tiny" secondary @click="copyText(result.sql || '', ' SQL')">
              <template #icon><Copy :size="10"/></template>
              复制 SQL
            </NButton>
          </div>
          <pre class="max-h-44 shrink-0 overflow-auto whitespace-pre-wrap break-all rounded border border-primary/30 bg-canvas p-2 font-mono text-[11px] leading-4 text-text-main select-text">{{ result.sql }}</pre>
        </template>
        <div class="flex min-h-0 flex-1 flex-col">
          <div class="mb-1 shrink-0 text-[11px] text-text-dim">模型回复</div>
          <!-- 自动识别 Markdown / JSON 渲染(DOMPurify 清洗; 链接点击改为复制不跳转) -->
          <div
            class="min-h-0 flex-1 overflow-auto rounded border border-line/60 bg-canvas/40 p-2 select-text"
            @click="onMarkdownClick"
          >
            <div class="md-body md-chat break-words" v-html="renderMarkdown(result.content)"></div>
          </div>
        </div>
      </div>
      <div v-else-if="busy" class="flex flex-1 items-center justify-center gap-2 text-[12px] text-text-dim">
        <Sparkles :size="16" class="animate-pulse text-primary"/>
        正在请求模型…（较长 SQL 可能需要几十秒）
      </div>
    </div>

    <template #footer>
      <span class="mr-auto text-[10px] text-text-dim">仅提供 SQL 建议，不会自动执行</span>
      <NButton size="small" @click="emit('update:show', false)">关闭</NButton>
      <NButton size="small" type="primary" :loading="busy" :disabled="!providers.length" @click="run">{{ runLabel }}</NButton>
    </template>
  </ModalFrame>
</template>
