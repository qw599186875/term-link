<script lang="ts" setup>
// 扩展属性编辑器: 通用键值表格(键/值/敏感开关/删除/新增) + 普通属性 JSON 视图。
// 敏感项由父组件写入 extraSecrets 加密存储; JSON 解析失败时不覆盖已有行。
import {computed, ref} from 'vue'
import {NButton, NInput, useMessage} from 'naive-ui'
import {Plus, Trash2} from 'lucide-vue-next'
import type {PropRow} from '@/utils/dataProtocols'

const props = defineProps<{
  modelValue: PropRow[]
  /** 协议名称, 用于文案提示(如 MySQL / Kafka)。 */
  protocolLabel?: string
}>()
const emit = defineEmits<{'update:modelValue': [rows: PropRow[]]}>()

const message = useMessage()
const mode = ref<'table' | 'json'>('table')
const jsonText = ref('')
const jsonError = ref('')

function updateRows(rows: PropRow[]) {
  emit('update:modelValue', rows)
}

function addRow() {
  updateRows([...props.modelValue, {key: '', value: '', secret: false}])
}

function removeRow(idx: number) {
  const next = props.modelValue.slice()
  next.splice(idx, 1)
  updateRows(next)
}

function patchRow(idx: number, patch: Partial<PropRow>) {
  const next = props.modelValue.map((r, i) => (i === idx ? {...r, ...patch} : r))
  updateRows(next)
}

function propsObject(): Record<string, string> {
  const obj: Record<string, string> = {}
  for (const r of props.modelValue) {
    const k = (r.key || '').trim()
    if (!k || r.secret) continue
    obj[k] = r.value || ''
  }
  return obj
}

function parseJsonRows(text: string): {rows?: PropRow[]; error?: string} {
  let parsed: unknown
  try {
    parsed = JSON.parse(text || '{}')
  } catch (e) {
    return {error: `JSON 格式错误: ${e instanceof Error ? e.message : String(e)}`}
  }
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    return {error: 'JSON 必须为对象(键值对)'}
  }
  const secretRows = props.modelValue.filter((r) => r.secret)
  const rows: PropRow[] = []
  for (const [k, v] of Object.entries(parsed as Record<string, unknown>)) {
    const key = k.trim()
    if (!key) continue
    rows.push({
      key,
      value: typeof v === 'string' ? v : (v === null || v === undefined ? '' : JSON.stringify(v)),
      secret: false
    })
  }
  return {rows: [...rows, ...secretRows]}
}

function toJsonMode() {
  jsonText.value = JSON.stringify(propsObject(), null, 2)
  jsonError.value = ''
  mode.value = 'json'
}

function validateJson() {
  const res = parseJsonRows(jsonText.value)
  jsonError.value = res.error || ''
  return res
}

function applyJson(): boolean {
  const res = validateJson()
  if (res.error || !res.rows) {
    message.warning(res.error || 'JSON 格式错误')
    return false
  }
  updateRows(res.rows)
  return true
}

function toTableMode() {
  if (!applyJson()) return
  mode.value = 'table'
}

const secretCount = computed(() => props.modelValue.filter((r) => r.secret).length)
</script>

<template>
  <div class="rounded border border-line/60 bg-canvas/40 px-2 py-1.5">
    <div class="mb-1.5 flex items-center gap-2">
      <span class="text-[12px] font-semibold text-text-main">高级属性</span>
      <span class="text-[10px] text-text-dim">
        {{ props.protocolLabel ? props.protocolLabel + ' 驱动扩展参数' : '驱动扩展参数' }}
        <template v-if="secretCount"> · 敏感项 {{ secretCount }} 个(加密存储)</template>
      </span>
      <div class="ml-auto flex overflow-hidden rounded border border-line text-[11px]">
        <button
          type="button"
          class="px-2 py-0.5 transition"
          :class="mode === 'table' ? 'bg-primary/15 text-primary' : 'text-text-sub hover:bg-white/5'"
          @click="mode === 'json' ? toTableMode() : undefined"
        >键值表格</button>
        <button
          type="button"
          class="px-2 py-0.5 transition"
          :class="mode === 'json' ? 'bg-primary/15 text-primary' : 'text-text-sub hover:bg-white/5'"
          @click="mode === 'table' ? toJsonMode() : undefined"
        >JSON</button>
      </div>
    </div>

    <template v-if="mode === 'table'">
      <div v-if="!props.modelValue.length" class="mb-1.5 text-[10px] text-text-dim">
        暂无扩展属性; 可添加连接超时、TLS、编码等驱动参数, 敏感项(如 Token/Secret)勾选「敏感」后加密保存。
      </div>
      <div class="space-y-1">
        <div v-for="(row, i) in props.modelValue" :key="i" class="flex items-center gap-1">
          <n-input
            :value="row.key"
            size="tiny"
            placeholder="键名"
            class="w-[150px] shrink-0"
            @update:value="(v: string) => patchRow(i, {key: v})"
          />
          <n-input
            :value="row.value"
            size="tiny"
            :type="row.secret ? 'password' : 'text'"
            :show-password-on="row.secret ? 'click' : undefined"
            :placeholder="row.secret ? '敏感值(加密存储)' : '值'"
            class="min-w-0 flex-1"
            @update:value="(v: string) => patchRow(i, {value: v})"
          />
          <label class="flex shrink-0 cursor-pointer items-center gap-1 px-1 text-[10px] text-text-dim" title="勾选后写入 extraSecrets 加密存储">
            <input
              type="checkbox"
              class="accent-primary"
              :checked="row.secret"
              @change="(e: Event) => patchRow(i, {secret: (e.target as HTMLInputElement).checked})"
            />
            敏感
          </label>
          <button
            type="button"
            class="flex h-6 w-6 shrink-0 items-center justify-center rounded border border-line text-text-dim transition hover:border-danger/50 hover:text-danger"
            title="删除该属性"
            @click="removeRow(i)"
          >
            <Trash2 :size="12"/>
          </button>
        </div>
      </div>
      <div class="mt-1.5">
        <n-button size="tiny" secondary @click="addRow">
          <template #icon><Plus :size="12"/></template>
          添加属性
        </n-button>
      </div>
    </template>

    <template v-else>
      <textarea
        v-model="jsonText"
        spellcheck="false"
        class="h-[96px] w-full resize-y rounded border border-line bg-canvas px-2 py-1 font-mono text-[11px] text-text-main outline-none placeholder:text-text-dim focus:border-primary/50"
        placeholder='{"tlsMode":"require"}'
        @input="validateJson"
      />
      <div class="mt-1 flex items-center gap-2">
        <span v-if="jsonError" class="min-w-0 flex-1 truncate text-[10px] text-danger" :title="jsonError">{{ jsonError }}</span>
        <span v-else class="min-w-0 flex-1 text-[10px] text-text-dim">仅编辑普通属性(JSON 对象); 敏感项请切回键值表格编辑, JSON 解析失败时不会覆盖原属性。</span>
        <n-button size="tiny" type="primary" :disabled="Boolean(jsonError)" @click="applyJson">应用 JSON</n-button>
      </div>
    </template>
  </div>
</template>
