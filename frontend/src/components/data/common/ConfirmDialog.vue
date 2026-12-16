<script lang="ts" setup>
// 通用确认弹窗(可拖动): 破坏性操作/写操作 SQL 预览统一复用。
import {NButton} from 'naive-ui'
import ModalFrame from '@/components/common/ModalFrame.vue'

const props = withDefaults(defineProps<{
  show: boolean
  title: string
  message?: string
  confirmText?: string
  cancelText?: string
  danger?: boolean
  busy?: boolean
  width?: number
  maxHeight?: string
}>(), {
  confirmText: '确认',
  cancelText: '取消',
  danger: false,
  busy: false,
  width: 520,
  maxHeight: '72vh'
})
const emit = defineEmits<{
  'update:show': [v: boolean]
  confirm: []
  cancel: []
}>()

function cancel() {
  if (props.busy) return
  emit('cancel')
  emit('update:show', false)
}

function confirm() {
  if (props.busy) return
  emit('confirm')
}
</script>

<template>
  <ModalFrame
    :show="props.show"
    :title="props.title"
    :width="props.width"
    :max-height="props.maxHeight"
    @update:show="(v: boolean) => !v && cancel()"
  >
    <div class="flex flex-col gap-2">
      <div v-if="props.message" class="text-[12px] leading-5 text-text-sub">{{ props.message }}</div>
      <slot/>
    </div>
    <template #footer>
      <NButton size="small" :disabled="props.busy" @click="cancel">{{ props.cancelText }}</NButton>
      <NButton size="small" :type="props.danger ? 'error' : 'primary'" :loading="props.busy" @click="confirm">
        {{ props.confirmText }}
      </NButton>
    </template>
  </ModalFrame>
</template>
