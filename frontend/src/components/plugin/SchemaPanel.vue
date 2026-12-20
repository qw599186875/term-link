<script lang="ts" setup>
/**
 * 插件声明式面板通用渲染器(schema DSL v1)。
 * 按插件清单中的 layout.columns 渲染多列、页签、字段、列表与动作按钮;
 * 动作通过 PluginCall 调用插件后端方法, 结果中的 state 合并回本地面板状态,
 * clipboard 写入系统剪贴板, file 弹出保存对话框落盘。
 * 本组件不包含任何具体插件的业务逻辑, 新插件只需提供 plugin.json schema。
 */
import {computed, onBeforeUnmount, onMounted, reactive, ref} from 'vue'
import {NButton, NRadioButton, NRadioGroup, NSelect, useDialog, useMessage} from 'naive-ui'
import {Eye, EyeOff, Info, Loader2} from 'lucide-vue-next'
import {ClipboardSetText, PluginCall, PluginPickFile, PluginReadTextFile, PluginSaveTextFile} from '@/bridge'
import {model} from '@/bridge/models'
import {promptForInput} from '@/utils/prompt'
import {
  actionDisabled, applyStatePatch, groupActions, normalizeSchema, promptDefault, selectedListTitle,
  type PluginSchema, type SchemaAction, type SchemaField, type SchemaList
} from '@/utils/pluginSchema'

const props = defineProps<{
  pluginId: string
  /** 面板 ui.schema 原始对象 */
  rawSchema: any
}>()

const dialog = useDialog()
const message = useMessage()

const schema = computed<PluginSchema>(() => normalizeSchema(props.rawSchema))
const columns = computed(() => schema.value.layout?.columns || [])

/** 面板状态(初始值来自 schema.state, 之后由插件返回的 state 补丁合并更新)。 */
const state = reactive<Record<string, any>>(cloneState(schema.value.state || {}))
/** 密钥类字段的显示/隐藏状态(默认隐藏)。 */
const revealed = reactive<Record<string, boolean>>({})

const busy = ref(false)
const busyMethod = ref('')
/** 底部内联状态栏: 最近一次操作结果(配合 toast 保证可回看)。 */
const notice = ref<{kind: 'success' | 'error' | 'info'; text: string} | null>(null)
/** 拖入文件高亮的字段 key。 */
const dragKey = ref('')

let disposed = false
onBeforeUnmount(() => {
  disposed = true
})

function cloneState(src: Record<string, any>): Record<string, any> {
  try {
    return JSON.parse(JSON.stringify(src))
  } catch {
    return {...src}
  }
}

function setNotice(kind: 'success' | 'error' | 'info', text: string) {
  notice.value = {kind, text}
}

/** 统一提取 Wails 绑定抛出的错误文本(后端 error 可能是字符串或 Error 对象)。 */
function extractErr(e: any): string {
  if (!e) return '操作失败'
  if (typeof e === 'string') return e
  if (typeof e.message === 'string' && e.message) return e.message
  return String(e)
}

/** 执行动作: 需要确认/输入/选文件时先完成交互, 再调用插件方法。 */
async function runAction(a: SchemaAction) {
  if (busy.value) return
  // 1) 二次确认(破坏性/敏感操作)
  if (a.confirm) {
    const ok = await confirmAction(a.label || '确认操作', a.confirm)
    if (!ok) return
  }
  const extra: {prompt?: string; file?: model.PluginFile} = {}
  // 2) 文本输入(配置名称 / 分享码等)
  if (a.prompt) {
    const def = promptDefault(a, schema.value, state)
    const val = await promptForInput({
      title: a.prompt.title || a.label,
      message: a.prompt.message,
      defaultValue: def,
      placeholder: a.prompt.placeholder
    })
    if (val === null) return
    extra.prompt = val
  }
  // 3) 选择本地文件(导入配置)
  if (a.openFile) {
    try {
      const path = await PluginPickFile(a.fileTitle || `${a.label} - 选择文件`, a.fileExtensions || ['json', 'txt'])
      if (!path) return
      extra.file = await PluginReadTextFile(path)
    } catch (e) {
      const err = extractErr(e)
      setNotice('error', err)
      message.error(err)
      return
    }
  }
  await invoke(a.method, extra)
}

/** 弹出二次确认, 返回用户是否确认。 */
function confirmAction(title: string, content: string): Promise<boolean> {
  return new Promise((resolve) => {
    let done = false
    const finish = (v: boolean) => {
      if (done) return
      done = true
      resolve(v)
    }
    dialog.warning({
      title,
      content,
      positiveText: '确定',
      negativeText: '取消',
      onPositiveClick: () => finish(true),
      onNegativeClick: () => finish(false),
      onClose: () => finish(false),
      onMaskClick: () => finish(false)
    })
  })
}

/**
 * 调用插件方法并处理统一结果:
 * state 合并; ok=false 提示错误; clipboard 写入系统剪贴板; file 弹出保存对话框。
 * silent=true 时用于面板初始化静默加载列表(不弹 toast, 不写状态栏)。
 */
async function invoke(method: string, extra?: {prompt?: string; file?: model.PluginFile}, silent = false) {
  if (busy.value) return
  busy.value = true
  busyMethod.value = method
  try {
    const params: Record<string, any> = {state: cloneState(state)}
    if (extra?.prompt !== undefined) params.prompt = extra.prompt
    if (extra?.file) params.file = extra.file
    const res = await PluginCall(props.pluginId, method, params)
    if (disposed) return
    if (res.state) applyStatePatch(state, res.state)
    if (res.ok === false) {
      const err = res.error || res.message || '操作失败'
      setNotice('error', err)
      message.error(err)
      return
    }
    let okMsg = res.message || ''
    // 剪贴板内容由前端写入(插件已通过 clipboard 权限校验)
    if (res.clipboard) {
      const copied = await ClipboardSetText(res.clipboard)
      if (!copied && !okMsg) {
        okMsg = '写入系统剪贴板失败'
        setNotice('error', okMsg)
        message.error(okMsg)
        return
      }
    }
    // 导出文件: 弹保存对话框落盘
    if (res.file) {
      try {
        const saved = await PluginSaveTextFile('保存导出文件', res.file.name || 'termlink-export.json', res.file.content || '')
        if (saved) {
          okMsg = okMsg ? `${okMsg}，已保存到 ${saved}` : `已保存到 ${saved}`
        } else {
          okMsg = '已取消保存'
        }
      } catch (e) {
        const err = extractErr(e)
        setNotice('error', err)
        message.error(err)
        return
      }
    }
    if (!silent && okMsg) {
      setNotice('success', okMsg)
      message.success(okMsg)
    }
  } catch (e) {
    if (disposed) return
    const err = extractErr(e)
    setNotice('error', err)
    message.error(err)
  } finally {
    if (!disposed) {
      busy.value = false
      busyMethod.value = ''
    }
  }
}

/** 选择列表项(点击行)。 */
function selectRow(list: SchemaList, id: string) {
  if (busy.value) return
  state[list.selectKey] = id
}

/** 列表项快捷动作(先选中该项再调用, 如「加载」配置)。 */
async function onItemAction(list: SchemaList, row: any) {
  if (busy.value || !row?.id) return
  state[list.selectKey] = row.id
  if (list.itemAction) await invoke(list.itemAction.method)
}

/** 取列表数据数组。 */
function listRows(list: SchemaList): any[] {
  const v = state[list.stateKey]
  return Array.isArray(v) ? v : []
}

function isSelected(list: SchemaList, row: any): boolean {
  return String(state[list.selectKey] ?? '') === String(row?.id ?? '')
}

/** 字段值安全读写(兼容非字符串初值)。 */
function fieldText(f: SchemaField): string {
  const v = state[f.key || '']
  if (v === null || v === undefined) return ''
  return typeof v === 'string' ? v : String(v)
}

function onFieldInput(f: SchemaField, v: string) {
  if (f.key) state[f.key] = v
}

function toggleSecret(key: string) {
  revealed[key] = !revealed[key]
}

function isSecretVisible(f: SchemaField): boolean {
  return !f.secret || !!revealed[f.key || '']
}

/** 拖入文本文件到输入框: 读取文本内容填入对应字段。 */
async function onDropTextFile(e: DragEvent, f: SchemaField) {
  dragKey.value = ''
  const files = e.dataTransfer?.files
  if (!files || !files.length || !f.key) return
  const file = files[0]
  if (file.size > 2 << 20) {
    message.warning('文件过大（超过 2MB），请直接粘贴文本')
    return
  }
  try {
    const text = await file.text()
    state[f.key] = text
    setNotice('info', `已从文件「${file.name}」读取 ${text.length} 个字符`)
  } catch (err) {
    message.error(`读取文件失败: ${extractErr(err)}`)
  }
}

function btnType(a: SchemaAction): 'primary' | 'error' | 'default' {
  if (a.variant === 'primary') return 'primary'
  if (a.variant === 'danger') return 'error'
  return 'default'
}

/** 面板打开: 自动执行列表声明的初始化方法(如 configs.list)。 */
onMounted(async () => {
  const methods: string[] = []
  for (const col of columns.value) {
    for (const list of col.lists || []) {
      if (list.loadMethod && !methods.includes(list.loadMethod)) methods.push(list.loadMethod)
    }
  }
  for (const m of methods) {
    if (disposed) return
    await invoke(m, undefined, true)
  }
})

/** 选中项标题(供模板/调试显示)。 */
const selectedTitle = computed(() => selectedListTitle(schema.value, state))

const noticeClass = computed(() => {
  switch (notice.value?.kind) {
    case 'error': return 'text-danger'
    case 'success': return 'text-success'
    default: return 'text-text-sub'
  }
})
</script>

<template>
  <div class="flex h-full min-h-0 flex-col bg-canvas text-text-main">
    <!-- 三栏(按 schema.layout.columns 动态列宽) -->
    <div
      class="grid min-h-0 flex-1 gap-2 overflow-hidden p-2"
      :style="{gridTemplateColumns: columns.map((c) => c.width || '1fr').join(' ')}"
    >
      <section
        v-for="(col, ci) in columns"
        :key="ci"
        class="flex min-h-0 min-w-0 flex-col overflow-hidden rounded-md border border-line bg-panel"
      >
        <!-- 列标题 -->
        <div
          v-if="col.title"
          class="flex h-7 shrink-0 items-center gap-1.5 border-b border-line bg-raised/60 px-2.5 text-[11px] font-semibold text-text-sub"
        >
          <span>{{ col.title }}</span>
        </div>

        <!-- 页签(如 SM2/SM3/SM4) -->
        <template v-if="col.tabs">
          <div class="flex shrink-0 items-center gap-1 border-b border-line px-2 pt-1.5">
            <button
              v-for="t in col.tabs.items"
              :key="t.id"
              class="rounded-t-md border-b-2 px-2.5 pb-1.5 text-[11px] transition-colors"
              :class="state[col.tabs.stateKey] === t.id
                ? 'border-primary bg-primary/10 font-semibold text-primary'
                : 'border-transparent text-text-sub hover:bg-white/5 hover:text-text-main'"
              @click="state[col.tabs!.stateKey] = t.id"
            >
              {{ t.label }}
            </button>
          </div>
          <div class="min-h-0 flex-1 overflow-y-auto p-2">
            <template v-for="t in col.tabs.items" :key="t.id">
              <div v-if="state[col.tabs.stateKey] === t.id" class="flex flex-col gap-2">
                <!-- 页签字段 -->
                <div v-for="(f, fi) in t.fields || []" :key="f.key || `h-${fi}`">
                  <div
                    v-if="f.type === 'hint'"
                    class="flex items-start gap-1.5 rounded border border-line/70 bg-canvas/40 px-2 py-1.5 text-[11px] leading-4 text-text-sub"
                  >
                    <Info :size="13" class="mt-0.5 shrink-0 text-primary"/>
                    <span>{{ f.text }}</span>
                  </div>
                  <div v-else class="flex flex-col gap-1">
                    <div v-if="f.label" class="text-[11px] text-text-sub">{{ f.label }}</div>
                    <div class="relative flex items-center">
                      <input
                        v-if="f.type === 'text'"
                        :value="fieldText(f)"
                        :type="isSecretVisible(f) ? 'text' : 'password'"
                        :readonly="f.readonly"
                        :placeholder="f.placeholder"
                        :class="[
                          'w-full rounded border border-line bg-canvas px-2 py-1 text-[12px] text-text-main outline-none placeholder:text-text-dim focus:border-primary/60',
                          f.mono ? 'font-mono text-[11px]' : '',
                          f.secret ? 'pr-7' : ''
                        ]"
                        spellcheck="false"
                        autocomplete="off"
                        @input="onFieldInput(f, ($event.target as HTMLInputElement).value)"
                      />
                      <button
                        v-if="f.type === 'text' && f.secret"
                        class="absolute right-1 flex h-6 w-6 items-center justify-center rounded text-text-dim hover:bg-white/10 hover:text-text-main"
                        :title="isSecretVisible(f) ? '隐藏' : '显示'"
                        type="button"
                        @click="toggleSecret(f.key || '')"
                      >
                        <component :is="isSecretVisible(f) ? Eye : EyeOff" :size="13"/>
                      </button>
                      <NSelect
                        v-else-if="f.type === 'select'"
                        class="w-full"
                        size="small"
                        :value="state[f.key || '']"
                        :options="(f.options || []) as any"
                        @update:value="(v: string) => onFieldInput(f, v)"
                      />
                    </div>
                  </div>
                </div>
                <!-- 页签动作 -->
                <div v-if="t.actions && t.actions.length" class="mt-1 flex flex-col gap-1.5">
                  <div v-for="g in groupActions(t.actions)" :key="g.row" class="flex flex-wrap items-center gap-1.5">
                    <NButton
                      v-for="a in g.items"
                      :key="a.method"
                      size="tiny"
                      :type="btnType(a)"
                      :secondary="a.variant !== 'primary'"
                      :disabled="busy || actionDisabled(a, state)"
                      @click="runAction(a)"
                    >
                      {{ busyMethod === a.method ? '执行中…' : a.label }}
                    </NButton>
                  </div>
                </div>
              </div>
            </template>
          </div>
        </template>

        <!-- 普通字段列(输入/输出); 仅列表的列由下方列表块 + 底部动作块渲染 -->
        <template v-else-if="!col.lists || !col.lists.length">
          <div class="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden p-2">
            <div
              v-for="(f, fi) in col.fields || []"
              :key="f.key || `h-${fi}`"
              class="min-w-0"
              :class="f.grow ? 'flex min-h-0 flex-1 flex-col' : ''"
            >
              <div
                v-if="f.type === 'hint'"
                class="flex items-start gap-1.5 rounded border border-line/70 bg-canvas/40 px-2 py-1.5 text-[11px] leading-4 text-text-sub"
              >
                <Info :size="13" class="mt-0.5 shrink-0 text-primary"/>
                <span>{{ f.text }}</span>
              </div>
              <div v-else class="flex min-h-0 flex-col gap-1" :class="f.grow ? 'flex-1' : ''">
                <div v-if="f.label" class="flex shrink-0 items-center gap-1 text-[11px] text-text-sub">
                  <span>{{ f.label }}</span>
                </div>
                <div v-if="f.type === 'textarea'" class="flex min-h-0 flex-1 flex-col">
                  <textarea
                    :value="fieldText(f)"
                    :readonly="f.readonly"
                    :placeholder="f.placeholder"
                    :rows="f.rows || 4"
                    :class="[
                      'w-full resize-none rounded border border-line bg-canvas px-2 py-1.5 text-[12px] leading-5 text-text-main outline-none placeholder:text-text-dim focus:border-primary/60',
                      f.mono ? 'font-mono text-[11px]' : '',
                      f.grow ? 'min-h-[96px] flex-1' : '',
                      f.dropFile && dragKey === f.key ? 'border-primary ring-1 ring-primary/40' : '',
                      f.readonly ? 'text-text-sub' : ''
                    ]"
                    spellcheck="false"
                    @input="onFieldInput(f, ($event.target as HTMLTextAreaElement).value)"
                    @dragover.prevent="f.dropFile ? (dragKey = f.key || '') : undefined"
                    @dragleave="f.dropFile ? (dragKey = '') : undefined"
                    @drop.prevent="f.dropFile ? onDropTextFile($event, f) : undefined"
                  />
                </div>
                <div v-else-if="f.type === 'text'" class="relative flex items-center">
                  <input
                    :value="fieldText(f)"
                    :type="isSecretVisible(f) ? 'text' : 'password'"
                    :readonly="f.readonly"
                    :placeholder="f.placeholder"
                    :class="[
                      'w-full rounded border border-line bg-canvas px-2 py-1 text-[12px] text-text-main outline-none placeholder:text-text-dim focus:border-primary/60',
                      f.mono ? 'font-mono text-[11px]' : '',
                      f.secret ? 'pr-7' : ''
                    ]"
                    spellcheck="false"
                    autocomplete="off"
                    @input="onFieldInput(f, ($event.target as HTMLInputElement).value)"
                  />
                  <button
                    v-if="f.secret"
                    class="absolute right-1 flex h-6 w-6 items-center justify-center rounded text-text-dim hover:bg-white/10 hover:text-text-main"
                    :title="isSecretVisible(f) ? '隐藏' : '显示'"
                    type="button"
                    @click="toggleSecret(f.key || '')"
                  >
                    <component :is="isSecretVisible(f) ? Eye : EyeOff" :size="13"/>
                  </button>
                </div>
                <NSelect
                  v-else-if="f.type === 'select'"
                  size="small"
                  :value="state[f.key || '']"
                  :options="(f.options || []) as any"
                  @update:value="(v: string) => onFieldInput(f, v)"
                />
                <NRadioGroup
                  v-else-if="f.type === 'radio'"
                  size="small"
                  :value="state[f.key || '']"
                  @update:value="(v: string) => onFieldInput(f, v)"
                >
                  <NRadioButton v-for="o in f.options || []" :key="o.value" :value="o.value" :label="o.label"/>
                </NRadioGroup>
              </div>
            </div>

            <!-- 列动作(输入/输出操作按钮) -->
            <div v-if="col.actions && col.actions.length" class="flex shrink-0 flex-col gap-1.5 border-t border-line/60 pt-2">
              <div v-for="g in groupActions(col.actions)" :key="g.row" class="flex flex-wrap items-center gap-1.5">
                <NButton
                  v-for="a in g.items"
                  :key="a.method"
                  size="small"
                  :type="btnType(a)"
                  :secondary="a.variant !== 'primary'"
                  :disabled="busy || actionDisabled(a, state)"
                  @click="runAction(a)"
                >
                  {{ busyMethod === a.method ? '执行中…' : a.label }}
                </NButton>
              </div>
            </div>
          </div>
        </template>

        <!-- 配置列表(占满剩余高度) -->
        <div v-if="col.lists && col.lists.length" class="flex min-h-0 flex-1 flex-col gap-2 px-2 pb-2">
          <div
            v-for="l in col.lists"
            :key="l.stateKey"
            class="flex min-h-0 flex-1 flex-col overflow-hidden rounded border border-line bg-canvas/50"
          >
            <div class="min-h-0 flex-1 overflow-y-auto p-1">
              <div
                v-if="!listRows(l).length"
                class="px-2 py-4 text-center text-[11px] text-text-dim"
              >
                {{ l.emptyText || '暂无数据' }}
              </div>
              <div
                v-for="row in listRows(l)"
                :key="row.id"
                class="group mb-0.5 flex cursor-pointer items-center gap-1.5 rounded px-1.5 py-1 text-[11px] transition-colors"
                :class="isSelected(l, row)
                  ? 'bg-primary/15 text-primary ring-1 ring-primary/30'
                  : 'text-text-main hover:bg-white/5'"
                @click="selectRow(l, row.id)"
              >
                <div class="min-w-0 flex-1">
                  <div class="truncate font-medium">{{ row[l.titleField || 'name'] }}</div>
                  <div v-if="l.subtitleField && row[l.subtitleField]" class="truncate text-[10px] text-text-dim">
                    {{ row[l.subtitleField] }}
                  </div>
                </div>
                <span
                  v-if="l.tagField && row[l.tagField]"
                  class="shrink-0 rounded bg-primary/10 px-1.5 py-0.5 text-[10px] text-primary"
                >{{ row[l.tagField] }}</span>
                <button
                  v-if="l.itemAction"
                  class="shrink-0 rounded border border-line px-1.5 py-0.5 text-[10px] text-text-sub transition-colors hover:border-primary/60 hover:text-primary disabled:opacity-40"
                  type="button"
                  :disabled="busy"
                  @click.stop="onItemAction(l, row)"
                >{{ l.itemAction.label }}</button>
              </div>
            </div>
            <div v-if="selectedTitle || l.itemAction" class="flex h-6 shrink-0 items-center gap-1 border-t border-line/60 bg-raised/40 px-2 text-[10px] text-text-dim">
              <span class="truncate">共 {{ listRows(l).length }} 项</span>
              <span v-if="selectedTitle" class="ml-auto truncate">已选: {{ selectedTitle }}</span>
            </div>
          </div>
        </div>

        <!-- 配置列动作(无 tabs 时显示; 与列表同一列) -->
        <div
          v-if="!col.tabs && col.lists && col.lists.length && col.actions && col.actions.length"
          class="flex shrink-0 flex-col gap-1.5 border-t border-line px-2 py-2"
        >
          <div v-for="g in groupActions(col.actions)" :key="g.row" class="flex flex-wrap items-center gap-1.5">
            <NButton
              v-for="a in g.items"
              :key="a.method"
              size="tiny"
              :type="btnType(a)"
              :secondary="a.variant !== 'primary'"
              :disabled="busy || actionDisabled(a, state)"
              @click="runAction(a)"
            >
              {{ busyMethod === a.method ? '执行中…' : a.label }}
            </NButton>
          </div>
        </div>
      </section>
    </div>

    <!-- 底部内联状态栏: 执行中 / 最近一次操作反馈 -->
    <div class="flex h-6 shrink-0 items-center gap-1.5 border-t border-line bg-panel px-2.5 text-[11px]">
      <Loader2 v-if="busy" :size="12" class="animate-spin text-primary"/>
      <span v-if="busy" class="truncate text-text-sub">正在执行 {{ busyMethod }} …</span>
      <span v-else-if="notice" class="truncate" :class="noticeClass">{{ notice.text }}</span>
      <span v-else class="truncate text-text-dim">就绪</span>
    </div>
  </div>
</template>
