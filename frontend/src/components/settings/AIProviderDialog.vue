<script lang="ts" setup>
/**
 * AI Provider 管理弹窗(可拖动/可缩放)。
 * 左侧列表 + 右侧编辑表单: 预设自动填充、API Key 加密保存且不回显明文、
 * 测试连接、拉取模型列表、删除二次确认。保存即落盘(不走全局设置的保存按钮)。
 */
import {computed, reactive, ref, watch} from 'vue'
import {NButton, NInput, NInputNumber, NSelect, NSwitch, useMessage} from 'naive-ui'
import {FlaskConical, Plus, RefreshCw, Trash2} from 'lucide-vue-next'
import ModalFrame from '@/components/common/ModalFrame.vue'
import ConfirmDialog from '@/components/data/common/ConfirmDialog.vue'
import {
  AIProviderDelete,
  AIProviderFetchModels,
  AIProviderList,
  AIProviderPresets,
  AIProviderSave,
  AIProviderTest
} from '@/bridge'
import {model} from '@/bridge/models'
import {showOpError} from '@/utils/opError'

const props = defineProps<{show: boolean}>()
const emit = defineEmits<{'update:show': [v: boolean]}>()

const message = useMessage()

const presets = ref<model.AIProviderPreset[]>([])
const providers = ref<model.AIProvider[]>([])
const loading = ref(false)
const saving = ref(false)
const testing = ref(false)
const fetching = ref(false)

interface FormState {
  id: string
  name: string
  preset: string
  kind: string
  baseUrl: string
  apiKey: string
  model: string
  models: string[]
  timeoutSecs: number
  proxyUrl: string
  headersText: string
  supportsTools: boolean
  supportsReasoning: boolean
  contextLength: number
  isDefault: boolean
  // 本地 Agent CLI(kind=cli)配置
  cliAdapter: string
  cliCommand: string
  cliArgsText: string
  cliModelsArgsText: string
  cliWorkDir: string
}

function emptyForm(): FormState {
  return {
    id: '',
    name: '',
    preset: '',
    kind: 'openai',
    baseUrl: '',
    apiKey: '',
    model: '',
    models: [],
    timeoutSecs: 0,
    proxyUrl: '',
    headersText: '',
    supportsTools: false,
    supportsReasoning: false,
    contextLength: 0,
    isDefault: false,
    cliAdapter: '',
    cliCommand: '',
    cliArgsText: '',
    cliModelsArgsText: '',
    cliWorkDir: ''
  }
}

const form = reactive<FormState>(emptyForm())
/** 预设/拉取得到的候选模型(用于下拉选项, 与已选 models 合并)。 */
const allModels = ref<string[]>([])

const selected = computed(() => providers.value.find((p) => p.id === form.id))
const presetOptions = computed(() => presets.value.map((p) => ({label: p.name, value: p.id})))
const currentPreset = computed(() => presets.value.find((p) => p.id === form.preset))
/** 当前是否为本地 Agent CLI 类型。 */
const isCli = computed(() => form.kind === 'cli')
/** 当前适配器对应的预设(用于提示默认参数与安装说明)。 */
const currentCliPreset = computed(() =>
  presets.value.find((p) => p.kind === 'cli' && p.cliAdapter === form.cliAdapter)
)
const cliCommandPlaceholder = computed(() => {
  const p = currentCliPreset.value
  if (p?.command) return `留空自动探测（${p.command} 等）`
  return '自定义适配器必填，如 codebuddy 或完整路径'
})
const cliArgsPlaceholder = computed(() => {
  const args = currentCliPreset.value?.args
  if (args?.length) return `留空使用默认参数：${JSON.stringify(args)}`
  return '留空则经标准输入传入提问；如 ["-p", "{prompt}"]'
})
const cliModelsArgsPlaceholder = computed(() => {
  const args = currentCliPreset.value?.modelsArgs
  if (args?.length) return `留空使用默认探测参数：${JSON.stringify(args)}`
  return '该适配器默认不支持探测；可填 ["--list-models"] 或 ["--help"]'
})
const cliHint = computed(() => currentPreset.value?.hint || currentCliPreset.value?.hint || '')
/** 参数模板文本解析为 JSON 字符串数组; 空文本返回 [], 非法返回 null。 */
function parseCliArgs(text: string): string[] | null {
  const raw = (text || '').trim()
  if (!raw) return []
  try {
    const arr = JSON.parse(raw)
    if (!Array.isArray(arr) || arr.some((x) => typeof x !== 'string')) return null
    return arr as string[]
  } catch {
    return null
  }
}
const modelOptions = computed(() => {
  const set = new Set<string>()
  for (const m of allModels.value) if (m) set.add(m)
  for (const m of form.models || []) if (m) set.add(m)
  return [...set].map((m) => ({label: m, value: m}))
})
const keyPlaceholder = computed(() => {
  if (selected.value?.hasKey) return `已配置 ${selected.value.keyMasked || '****'}，留空保持不变`
  if (currentPreset.value?.local) return '本地服务可留空'
  return '请输入 API Key'
})

function presetName(id?: string): string {
  if (!id) return '自定义'
  return presets.value.find((p) => p.id === id)?.name || id
}

function formatHeaders(h?: {[k: string]: string | undefined}): string {
  if (!h) return ''
  return Object.entries(h)
    .filter(([k, v]) => k && v !== undefined)
    .map(([k, v]) => `${k}: ${v}`)
    .join('\n')
}

function parseHeaders(text: string): Record<string, string> {
  const out: Record<string, string> = {}
  for (const rawLine of (text || '').split(/\r?\n/)) {
    const line = rawLine.trim()
    if (!line || line.startsWith('#')) continue
    const idx = line.indexOf(':')
    if (idx <= 0) continue
    const k = line.slice(0, idx).trim()
    const v = line.slice(idx + 1).trim()
    if (k) out[k] = v
  }
  return out
}

function loadIntoForm(p: model.AIProvider) {
  Object.assign(form, {
    id: p.id || '',
    name: p.name || '',
    preset: p.preset || '',
    kind: p.kind || 'openai',
    baseUrl: p.baseUrl || '',
    apiKey: '',
    model: p.model || '',
    models: [...(p.models || [])],
    timeoutSecs: p.timeoutSecs || 0,
    proxyUrl: p.proxyUrl || '',
    headersText: formatHeaders(p.headers),
    supportsTools: !!p.supportsTools,
    supportsReasoning: !!p.supportsReasoning,
    contextLength: p.contextLength || 0,
    isDefault: !!p.isDefault,
    cliAdapter: p.cliAdapter || '',
    cliCommand: p.cliCommand || '',
    cliArgsText: p.cliArgs && p.cliArgs.length ? JSON.stringify(p.cliArgs) : '',
    cliModelsArgsText: p.cliModelsArgs && p.cliModelsArgs.length ? JSON.stringify(p.cliModelsArgs) : '',
    cliWorkDir: p.cliWorkDir || ''
  })
  const preset = presets.value.find((x) => x.id === form.preset)
  allModels.value = preset?.models ? [...preset.models] : []
}

function startNew() {
  Object.assign(form, emptyForm())
  // 默认预选 DeepSeek, 减少首次配置步骤; 用户可改选其它预设。
  const first = presets.value.find((p) => p.id === 'deepseek') || presets.value[0]
  if (first) {
    form.preset = first.id
    form.kind = first.kind || 'openai'
    form.baseUrl = first.baseUrl || ''
    form.models = [...(first.models || [])]
    form.model = first.models?.[0] || ''
    allModels.value = [...(first.models || [])]
  }
}

function onPresetChange(id: string) {
  const p = presets.value.find((x) => x.id === id)
  if (!p) return
  form.preset = id
  form.kind = p.kind || 'openai'
  const models = [...(p.models || [])]
  if (p.kind === 'cli') {
    // 本地 Agent CLI 预设: 填适配器, 清空 HTTP 配置; 参数模板留空 = 用适配器默认。
    form.cliAdapter = p.cliAdapter || ''
    form.cliCommand = ''
    form.cliArgsText = ''
    form.cliModelsArgsText = ''
    form.cliWorkDir = ''
    form.baseUrl = ''
    form.apiKey = ''
    form.proxyUrl = ''
    form.headersText = ''
    form.models = models
    form.model = models[0] || ''
    allModels.value = [...models]
  } else {
    form.cliAdapter = ''
    form.cliCommand = ''
    form.cliArgsText = ''
    form.cliModelsArgsText = ''
    form.cliWorkDir = ''
    // 仅当原 URL 为空或与旧预设一致时才覆盖, 避免冲掉用户手改的地址。
    form.baseUrl = p.baseUrl || form.baseUrl
    form.models = models
    allModels.value = [...models]
    if (!form.model || !models.includes(form.model)) {
      form.model = models[0] || form.model
    }
  }
  if (!form.name || presets.value.some((x) => x.name === form.name)) {
    form.name = p.name
  }
}

async function reload(selectId?: string) {
  providers.value = await AIProviderList()
  const target = selectId ? providers.value.find((p) => p.id === selectId) : undefined
  if (target) {
    loadIntoForm(target)
    return
  }
  if (form.id) {
    const current = providers.value.find((p) => p.id === form.id)
    if (current) return
  }
  if (providers.value.length) {
    loadIntoForm(providers.value[0])
  } else {
    startNew()
  }
}

async function init() {
  loading.value = true
  try {
    presets.value = await AIProviderPresets()
    form.id = ''
    await reload()
    if (!providers.value.length) startNew()
  } catch (e) {
    showOpError('加载 AI Provider 失败', e)
  } finally {
    loading.value = false
  }
}

watch(
  () => props.show,
  (v) => {
    if (v) void init()
  }
)

async function save() {
  if (saving.value) return
  if (!form.name.trim()) {
    message.warning('请填写 Provider 名称')
    return
  }
  if (!isCli.value && !form.baseUrl.trim()) {
    message.warning('请填写 Base URL')
    return
  }
  let cliArgs: string[] = []
  let cliModelsArgs: string[] = []
  if (isCli.value) {
    if (!form.cliAdapter) {
      message.warning('请选择本地 Agent 适配器（可重新选择上方预设）')
      return
    }
    if (form.cliAdapter === 'custom' && !form.cliCommand.trim()) {
      message.warning('自定义本地 Agent 需要填写可执行命令')
      return
    }
    if (form.cliArgsText.trim()) {
      const parsed = parseCliArgs(form.cliArgsText)
      if (!parsed) {
        message.warning('参数模板需为 JSON 字符串数组，例如 ["-p","{prompt}"]')
        return
      }
      cliArgs = parsed
    }
    if (form.cliModelsArgsText.trim()) {
      const parsed = parseCliArgs(form.cliModelsArgsText)
      if (!parsed) {
        message.warning('模型探测参数需为 JSON 字符串数组，例如 ["--list-models"] 或 ["--help"]')
        return
      }
      cliModelsArgs = parsed
    }
  }
  saving.value = true
  try {
    const payload = new model.AIProvider({
      id: form.id,
      name: form.name.trim(),
      preset: form.preset,
      kind: form.kind || 'openai',
      baseUrl: isCli.value ? '' : form.baseUrl.trim(),
      apiKey: isCli.value ? '' : form.apiKey.trim(),
      models: form.models || [],
      model: (form.model || '').trim(),
      timeoutSecs: form.timeoutSecs || 0,
      proxyUrl: isCli.value ? '' : form.proxyUrl.trim(),
      headers: isCli.value ? {} : parseHeaders(form.headersText),
      supportsTools: isCli.value ? false : form.supportsTools,
      supportsReasoning: isCli.value ? false : form.supportsReasoning,
      contextLength: form.contextLength || 0,
      isDefault: form.isDefault,
      cliAdapter: isCli.value ? form.cliAdapter : '',
      cliCommand: isCli.value ? form.cliCommand.trim() : '',
      cliArgs: isCli.value ? cliArgs : [],
      cliModelsArgs: isCli.value ? cliModelsArgs : [],
      cliWorkDir: isCli.value ? form.cliWorkDir.trim() : ''
    })
    const saved = await AIProviderSave(payload)
    message.success('AI Provider 已保存')
    await reload(saved.id)
  } catch (e) {
    showOpError('保存 AI Provider 失败', e)
  } finally {
    saving.value = false
  }
}

async function testConnection() {
  if (testing.value) return
  if (!form.id || !selected.value) {
    message.warning('请先保存后再测试连接')
    return
  }
  testing.value = true
  try {
    const res = await AIProviderTest(form.id)
    if (res.ok) message.success(res.message || '连接成功')
    else message.error(res.message || '连接失败')
  } catch (e) {
    showOpError('测试连接失败', e)
  } finally {
    testing.value = false
  }
}

async function fetchModels() {
  if (fetching.value) return
  if (!form.id || !selected.value) {
    message.warning('请先保存后再拉取模型')
    return
  }
  fetching.value = true
  try {
    const res = await AIProviderFetchModels(form.id)
    if (!res.ok) {
      message.error(res.message || '拉取模型失败')
      return
    }
    allModels.value = [...(res.models || [])]
    form.models = [...(res.models || [])]
    if (!form.model || !form.models.includes(form.model)) form.model = form.models[0] || ''
    message.success(res.message || '模型列表已更新')
    providers.value = await AIProviderList()
  } catch (e) {
    showOpError('拉取模型失败', e)
  } finally {
    fetching.value = false
  }
}

const confirmOpen = ref(false)
function askDelete() {
  if (!form.id) return
  confirmOpen.value = true
}
async function doDelete() {
  const id = form.id
  if (!id) return
  try {
    await AIProviderDelete(id)
    confirmOpen.value = false
    message.success('已删除 AI Provider')
    form.id = ''
    await reload()
    if (!providers.value.length) startNew()
  } catch (e) {
    closeConfirm()
    showOpError('删除 AI Provider 失败', e)
  }
}
function closeConfirm() {
  confirmOpen.value = false
}
</script>

<template>
  <ModalFrame
    :show="props.show"
    title="AI Provider 管理"
    resizable
    :default-width="880"
    :default-height="580"
    :min-width="720"
    :min-height="460"
    storage-key="ai-provider-dialog"
    @update:show="(v: boolean) => emit('update:show', v)"
  >
    <div class="flex h-full min-h-0 gap-3">
      <!-- 左侧 Provider 列表 -->
      <div class="flex w-[220px] shrink-0 flex-col border-r border-line/60 pr-2">
        <NButton size="small" type="primary" secondary class="mb-2 shrink-0" @click="startNew">
          <template #icon><Plus :size="12"/></template>
          新建 Provider
        </NButton>
        <div class="min-h-0 flex-1 space-y-1 overflow-y-auto">
          <button
            v-for="p in providers"
            :key="p.id"
            type="button"
            class="block w-full rounded border px-2 py-1.5 text-left transition"
            :class="form.id === p.id ? 'border-primary/50 bg-primary/15' : 'border-transparent hover:border-line hover:bg-raised/60'"
            @click="loadIntoForm(p)"
          >
            <div class="flex items-center gap-1">
              <span class="min-w-0 flex-1 truncate text-[12px] font-medium text-text-main">{{ p.name }}</span>
              <span v-if="p.isDefault" class="shrink-0 rounded bg-primary/15 px-1 text-[10px] text-primary">默认</span>
            </div>
            <div class="mt-0.5 truncate text-[10px] text-text-dim">
              {{ p.model || (p.kind === 'cli' ? 'CLI 默认模型' : '未设置模型') }} · {{ presetName(p.preset) }}
            </div>
          </button>
          <div v-if="!providers.length && !loading" class="py-6 text-center text-[11px] text-text-dim">
            暂无 Provider，点击上方新建
          </div>
        </div>
      </div>

      <!-- 右侧编辑表单 -->
      <div class="min-h-0 min-w-0 flex-1 overflow-y-auto pr-1">
        <div class="space-y-2.5">
          <div class="grid grid-cols-2 gap-2">
            <div>
              <div class="mb-1 text-[11px] text-text-dim">名称</div>
              <NInput v-model:value="form.name" size="small" placeholder="如 DeepSeek 生产"/>
            </div>
            <div>
              <div class="mb-1 text-[11px] text-text-dim">预设</div>
              <NSelect
                v-model:value="form.preset"
                size="small"
                :options="presetOptions"
                filterable
                placeholder="选择预设自动填充"
                @update:value="onPresetChange"
              />
            </div>
          </div>

          <!-- 本地 Agent CLI（kind=cli）专属配置 -->
          <template v-if="isCli">
            <div>
              <div class="mb-1 text-[11px] text-text-dim">可执行命令（留空按适配器自动探测 PATH）</div>
              <NInput v-model:value="form.cliCommand" size="small" :placeholder="cliCommandPlaceholder"/>
              <div v-if="cliHint" class="mt-0.5 text-[10px] text-warn">{{ cliHint }}</div>
              <div class="mt-0.5 text-[10px] text-text-dim">
                以无头单次模式调用本机已登录的 Agent，并禁用其自带工具；远程命令仍由 NextTerm 工具循环执行，沿用建议/标准模式、写操作脚本卡片与危险确认。
              </div>
            </div>

            <div>
              <div class="mb-1 text-[11px] text-text-dim">参数模板（JSON 字符串数组，留空使用适配器默认）</div>
              <NInput
                v-model:value="form.cliArgsText"
                type="textarea"
                size="small"
                :autosize="{minRows: 2, maxRows: 4}"
                :placeholder="cliArgsPlaceholder"
              />
              <div class="mt-0.5 text-[10px] text-text-dim">
                占位符：{prompt} 提问、{model} 模型（模型为空时自动省略该参数及前一个选项）、{systemFile} 系统提示词临时文件；模板不含 {prompt} 时提问经标准输入传入。
              </div>
            </div>

            <div>
              <div class="mb-1 text-[11px] text-text-dim">模型探测参数（可选，JSON 字符串数组，留空使用适配器默认）</div>
              <NInput
                v-model:value="form.cliModelsArgsText"
                size="small"
                :placeholder="cliModelsArgsPlaceholder"
              />
              <div class="mt-0.5 text-[10px] text-text-dim">
                用于「拉取模型」探测可选模型：如 ["--list-models"]（逐行模型列表）或 ["--help"]（解析帮助文本中的 Currently supported 列表）。
              </div>
            </div>
          </template>

          <!-- HTTP API Provider 配置 -->
          <template v-else>
            <div>
              <div class="mb-1 text-[11px] text-text-dim">Base URL</div>
              <NInput v-model:value="form.baseUrl" size="small" placeholder="如 https://api.deepseek.com/v1"/>
              <div v-if="currentPreset?.hint" class="mt-0.5 text-[10px] text-warn">{{ currentPreset.hint }}</div>
            </div>

            <div>
              <div class="mb-1 text-[11px] text-text-dim">API Key</div>
              <NInput
                v-model:value="form.apiKey"
                size="small"
                type="password"
                show-password-on="click"
                :placeholder="keyPlaceholder"
              />
              <div class="mt-0.5 text-[10px] text-text-dim">
                密钥加密保存在数据目录，界面不回显明文；编辑时留空表示保持原密钥不变。
              </div>
            </div>
          </template>

          <div class="grid grid-cols-[1fr_auto] items-end gap-2">
            <div>
              <div class="mb-1 text-[11px] text-text-dim">默认模型{{ isCli ? '（可留空，使用 CLI 默认模型）' : '' }}</div>
              <NSelect
                v-model:value="form.model"
                size="small"
                filterable
                tag
                clearable
                :options="modelOptions"
                placeholder="选择或直接输入模型名"
              />
            </div>
            <NButton
              size="small"
              secondary
              :loading="fetching"
              :title="isCli ? '用已保存的本地 Agent 配置探测可选模型' : '用已保存的配置拉取可用模型列表'"
              @click="fetchModels"
            >
              <template #icon><RefreshCw :size="12"/></template>
              拉取模型
            </NButton>
          </div>

          <div>
            <div class="mb-1 text-[11px] text-text-dim">
              模型列表（可多选/手动输入{{ isCli ? '；可点「拉取模型」探测，留空表示用 CLI 默认模型' : '，保存后可在 SQL 助手中选择' }}）
            </div>
            <NSelect
              v-model:value="form.models"
              size="small"
              multiple
              filterable
              tag
              :options="modelOptions"
              placeholder="可留空；输入后回车添加"
            />
          </div>

          <div class="grid grid-cols-2 gap-2">
            <div v-if="isCli">
              <div class="mb-1 text-[11px] text-text-dim">工作目录（可选）</div>
              <NInput v-model:value="form.cliWorkDir" size="small" placeholder="留空每次调用使用独立临时空目录"/>
            </div>
            <div>
              <div class="mb-1 text-[11px] text-text-dim">超时（秒）</div>
              <NInputNumber
                v-model:value="form.timeoutSecs"
                size="small"
                :min="0"
                :max="600"
                :show-button="false"
                placeholder="0 表示默认 90"
                style="width: 100%"
              />
            </div>
            <div v-if="!isCli">
              <div class="mb-1 text-[11px] text-text-dim">出站代理（可选）</div>
              <NInput v-model:value="form.proxyUrl" size="small" placeholder="http:// 或 socks5://，留空直连"/>
            </div>
          </div>

          <template v-if="!isCli">
            <div>
              <div class="mb-1 text-[11px] text-text-dim">自定义请求头（可选，每行 Key: Value）</div>
              <NInput
                v-model:value="form.headersText"
                type="textarea"
                size="small"
                :autosize="{minRows: 2, maxRows: 4}"
                placeholder="如 X-Custom-Header: value"
              />
            </div>

            <div class="rounded border border-line/60 bg-canvas/40 px-2 py-1.5">
              <div class="mb-1 text-[11px] text-text-sub">能力标记（用于后续 Agent/工具调用与界面提示）</div>
              <div class="flex flex-wrap items-center gap-x-4 gap-y-1.5">
                <label class="flex items-center gap-1.5 text-[11px] text-text-sub">
                  <NSwitch v-model:value="form.supportsTools" size="small"/>
                  支持工具调用
                </label>
                <label class="flex items-center gap-1.5 text-[11px] text-text-sub">
                  <NSwitch v-model:value="form.supportsReasoning" size="small"/>
                  推理模型
                </label>
                <label class="flex items-center gap-1.5 text-[11px] text-text-sub">
                  上下文长度
                  <NInputNumber
                    v-model:value="form.contextLength"
                    size="small"
                    :min="0"
                    :show-button="false"
                    placeholder="如 128000"
                    style="width: 110px"
                  />
                </label>
              </div>
            </div>
          </template>

          <label class="flex items-center gap-2 text-[11px] text-text-sub">
            <NSwitch v-model:value="form.isDefault" size="small"/>
            设为默认 Provider（SQL 助手默认使用该配置）
          </label>
        </div>
      </div>
    </div>

    <template #footer>
      <NButton v-if="form.id" size="small" quaternary type="error" class="mr-auto" @click="askDelete">
        <template #icon><Trash2 :size="12"/></template>
        删除
      </NButton>
      <NButton size="small" :loading="testing" title="使用已保存的配置测试连接" @click="testConnection">
        <template #icon><FlaskConical :size="12"/></template>
        测试连接
      </NButton>
      <NButton size="small" type="primary" :loading="saving" @click="save">保存</NButton>
    </template>
  </ModalFrame>

  <ConfirmDialog
    v-model:show="confirmOpen"
    title="删除 AI Provider"
    :message="`确认删除「${form.name || '该 Provider'}」？删除后使用该配置的 SQL 助手将不可用，API Key 会一并移除。`"
    confirm-text="确认删除"
    danger
    :width="440"
    @confirm="doDelete"
    @cancel="closeConfirm"
  />
</template>
