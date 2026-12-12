<script lang="ts" setup>
/**
 * 树形选择弹窗: 可拖动外壳 + TreePicker + 确定/取消。
 * 用于命令/宏/笔记/会话的单选或多选, 替换原先的扁平列表。
 */
import {computed, ref, watch} from 'vue'
import {NButton} from 'naive-ui'
import ModalFrame from './ModalFrame.vue'
import TreePicker from './TreePicker.vue'
import type {PickerItem} from './picker'

const props = withDefaults(defineProps<{
  show: boolean
  title: string
  items: PickerItem[]
  folders?: string[]
  multiple?: boolean
  initialSelected?: string[]
  emptyText?: string
  width?: number
  /** 内容区高度(px)。 */
  height?: number
}>(), {
  multiple: false,
  initialSelected: () => [],
  width: 520,
  height: 400
})

const emit = defineEmits<{
  'update:show': [v: boolean]
  confirm: [ids: string[]]
}>()

const picked = ref<string[]>([])

watch(
  () => props.show,
  (v) => {
    if (!v) return
    picked.value = [...(props.initialSelected || [])]
  },
  {immediate: true}
)

const count = computed(() => picked.value.length)

function close() {
  emit('update:show', false)
}

function confirm() {
  if (!picked.value.length) return
  emit('confirm', [...picked.value])
  emit('update:show', false)
}
</script>

<template>
  <ModalFrame
    :show="props.show"
    :title="props.title"
    :width="props.width"
    max-height="80vh"
    @update:show="(v: boolean) => emit('update:show', v)"
  >
    <div class="rounded border border-line/60" :style="{height: props.height + 'px'}">
      <TreePicker
        v-model:selected="picked"
        :items="props.items"
        :folders="props.folders"
        :multiple="props.multiple"
        :empty-text="props.emptyText"
      />
    </div>
    <template #footer>
      <div class="flex w-full items-center justify-between">
        <span class="text-[10px] text-text-dim">
          {{ props.multiple ? `已选 ${count} 项` : (count ? '已选 1 项' : '未选择') }}
        </span>
        <div class="flex gap-2">
          <NButton size="small" @click="close">取消</NButton>
          <NButton size="small" type="primary" :disabled="!count" @click="confirm">确定</NButton>
        </div>
      </div>
    </template>
  </ModalFrame>
</template>
