<script lang="ts" setup>
import {nextTick, ref} from 'vue'
import {NButton, NInput, NModal} from 'naive-ui'

const show = ref(false)
const title = ref('')
const message = ref('')
const defaultValue = ref('')
const placeholder = ref('')
let resolveFn: ((v: string | null) => void) | null = null
const inputRef = ref<InstanceType<typeof NInput> | null>(null)

function open(opts: {title: string; message?: string; defaultValue?: string; placeholder?: string}): Promise<string | null> {
  return new Promise((res) => {
    title.value = opts.title
    message.value = opts.message || ''
    defaultValue.value = opts.defaultValue || ''
    placeholder.value = opts.placeholder || ''
    show.value = true
    resolveFn = res
    nextTick(() => {
      const input = inputRef.value as unknown as {focus?: () => void} | null
      input?.focus?.()
    })
  })
}

function ok() {
  const v = defaultValue.value.trim()
  show.value = false
  resolveFn?.(v ? v : null)
  resolveFn = null
}

function cancel() {
  show.value = false
  resolveFn?.(null)
  resolveFn = null
}

defineExpose({open})
</script>

<template>
  <n-modal
    v-model:show="show"
    preset="card"
    :title="title"
    style="width: 360px"
    :bordered="false"
    :mask-closable="false"
    @update:show="(v: boolean) => !v && cancel()"
  >
    <div v-if="message" class="mb-3 text-xs leading-5 text-text-sub">{{ message }}</div>
    <n-input
      ref="inputRef"
      v-model:value="defaultValue"
      :placeholder="placeholder"
      size="small"
      @keydown.enter="ok"
    />
    <template #footer>
      <div class="flex justify-end gap-2">
        <n-button size="small" @click="cancel">取消</n-button>
        <n-button size="small" type="primary" @click="ok">确定</n-button>
      </div>
    </template>
  </n-modal>
</template>