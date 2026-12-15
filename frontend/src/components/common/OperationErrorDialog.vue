<script lang="ts" setup>
// 全局操作失败弹窗(可拖动): 展示操作名、失败对象与具体原因, 支持复制错误信息。
// 由 App.vue 挂载一次; 任意模块通过 utils/opError 的 showOperationError/showOpError 触发。
import {computed} from 'vue'
import {AlertTriangle} from 'lucide-vue-next'
import {NButton, useMessage} from 'naive-ui'
import {ClipboardSetText} from '@/bridge'
import ModalFrame from './ModalFrame.vue'
import {
  activeOperationError,
  dismissOperationError,
  pendingOperationErrorCount
} from '@/utils/opError'

const message = useMessage()
const current = computed(() => activeOperationError.value)
const show = computed(() => Boolean(current.value))

function close() {
  dismissOperationError()
}

/** 复制完整错误信息, 便于运维人员反馈/排查。 */
async function copyAll() {
  const c = current.value
  if (!c) return
  const lines = [c.title, c.target ? `对象: ${c.target}` : '', `原因: ${c.reason}`, c.detail ? `说明: ${c.detail}` : '']
    .filter(Boolean)
  try {
    await ClipboardSetText(lines.join('\n'))
    message.success('错误信息已复制')
  } catch (e) {
    message.error(`复制失败: ${String(e)}`)
  }
}
</script>

<template>
  <ModalFrame
    :show="show"
    :title="current?.title || '操作失败'"
    :width="460"
    @update:show="(v: boolean) => { if (!v) close() }"
  >
    <div v-if="current" class="space-y-2 text-xs leading-5">
      <div class="flex items-start gap-2 rounded border border-danger/40 bg-danger/10 px-2 py-2 text-danger">
        <AlertTriangle :size="14" class="mt-0.5 shrink-0"/>
        <div class="min-w-0 flex-1 select-text whitespace-pre-wrap break-all">{{ current.reason }}</div>
      </div>
      <div v-if="current.target" class="flex gap-2">
        <span class="w-10 shrink-0 text-text-dim">对象</span>
        <span class="min-w-0 flex-1 select-text break-all font-mono text-[11px] text-text-main">{{ current.target }}</span>
      </div>
      <div v-if="current.detail" class="flex gap-2">
        <span class="w-10 shrink-0 text-text-dim">说明</span>
        <span class="min-w-0 flex-1 select-text whitespace-pre-wrap break-all text-[11px] text-text-sub">{{ current.detail }}</span>
      </div>
      <div v-if="pendingOperationErrorCount > 0" class="text-[10px] text-text-dim">
        另有 {{ pendingOperationErrorCount }} 条失败提示待查看, 确认后依次显示。
      </div>
    </div>
    <template #footer>
      <div class="flex justify-end gap-2">
        <n-button size="small" @click="copyAll">复制错误信息</n-button>
        <n-button size="small" type="primary" @click="close">确定</n-button>
      </div>
    </template>
  </ModalFrame>
</template>
