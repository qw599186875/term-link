<script lang="ts" setup>
// JSON 编辑器(NoSQL/消息体/DSL/索引定义共用), 复用项目皮肤跟随的 CodeMirror 主题。
import CodeMirrorEditor from '@/components/editor/CodeMirrorEditor.vue'

const props = withDefaults(defineProps<{
  modelValue: string
  readonly?: boolean
  placeholder?: string
  fontSize?: number
}>(), {
  readonly: false,
  fontSize: 12
})
const emit = defineEmits<{'update:modelValue': [v: string]}>()
</script>

<template>
  <div class="relative h-full min-h-0 w-full overflow-hidden">
    <CodeMirrorEditor
      :model-value="props.modelValue"
      language="json"
      :readonly="props.readonly"
      :font-size="props.fontSize"
      wrap
      @change="(v: string) => emit('update:modelValue', v)"
    />
    <div
      v-if="props.placeholder && !props.modelValue"
      class="pointer-events-none absolute top-[6px] left-[52px] font-mono text-[12px] text-text-dim"
    >{{ props.placeholder }}</div>
  </div>
</template>
