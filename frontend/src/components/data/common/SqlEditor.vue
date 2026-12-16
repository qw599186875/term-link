<script lang="ts" setup>
// SQL 编辑器: 基于 CodeMirror 6, Ctrl/Cmd+Enter 执行(有选区优先执行选中语句)。
import {ref} from 'vue'
import CodeMirrorEditor from '@/components/editor/CodeMirrorEditor.vue'

const props = withDefaults(defineProps<{
  modelValue: string
  readonly?: boolean
  fontSize?: number
}>(), {
  readonly: false,
  fontSize: 13
})
const emit = defineEmits<{
  'update:modelValue': [v: string]
  execute: [payload: {sql: string; selected: boolean}]
  cursor: [line: number, col: number]
}>()

const editor = ref<InstanceType<typeof CodeMirrorEditor> | null>(null)

function onChange(v: string) {
  emit('update:modelValue', v)
}

function onRun(selected: string) {
  const text = selected.trim() ? selected : props.modelValue
  emit('execute', {sql: text, selected: Boolean(selected.trim())})
}

function focus() {
  editor.value?.focus()
}

function selectAll() {
  // 通过 CodeMirror 选区全选: 聚焦后使用浏览器快捷键之外的方式, 此处仅暴露聚焦能力
  editor.value?.focus()
}

defineExpose({focus, selectAll, getSelection: () => editor.value?.getSelection() || ''})
</script>

<template>
  <div class="h-full min-h-0 w-full overflow-hidden">
    <CodeMirrorEditor
      ref="editor"
      :model-value="props.modelValue"
      language="sql"
      :readonly="props.readonly"
      :font-size="props.fontSize"
      @change="onChange"
      @run="onRun"
      @cursor="(line: number, col: number) => emit('cursor', line, col)"
    />
  </div>
</template>
