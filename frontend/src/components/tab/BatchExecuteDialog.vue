<script lang="ts" setup>
import {computed, h, ref} from 'vue'
import {NButton, NCheckbox, NCheckboxGroup, NInput, NModal, useDialog, useMessage} from 'naive-ui'
import {SendHorizontal} from 'lucide-vue-next'
import {useSessionStore} from '@/stores/session'
import {useTabStore} from '@/stores/tab'
import type {TabPane} from '@/stores/tab'
import {execOnPane, paneEngine} from '@/utils/exec'

const props = defineProps<{show: boolean}>()
const emit = defineEmits<{'update:show': [v: boolean]}>()

const sessionStore = useSessionStore()
const tabStore = useTabStore()
const message = useMessage()
const dialog = useDialog()
const targets = ref<string[]>([])
const command = ref('')
const sending = ref(false)

interface BatchTarget {
  pane: TabPane
  name: string
  host: string
  live: boolean
}

/** 可批量执行的终端: 已打开的 SSH 窗格(按窗格 id 区分, 同会话多窗格可分别选择)。 */
const items = computed<BatchTarget[]>(() =>
  tabStore.tabs
    .flatMap((t) => t.panes)
    .filter((p) => paneEngine(p) === 'ssh')
    .map((p) => {
      const s = p.sessionId ? sessionStore.sessionById(p.sessionId) : undefined
      return {
        pane: p,
        name: p.title || s?.name || p.id,
        host: s ? `${s.host}:${s.port}` : '',
        live: p.status === 'connected'
      }
    })
)

function statusText(p: TabPane): string {
  switch (p.status) {
    case 'connected':
      return '已连接'
    case 'connecting':
      return '连接中'
    case 'disconnected':
      return '已断开'
    case 'error':
      return '连接失败'
    default:
      return '未连接'
  }
}

function statusClass(p: TabPane): string {
  if (p.status === 'connected') return 'text-primary'
  if (p.status === 'connecting') return 'text-warn'
  return 'text-danger'
}

async function doSend(list: BatchTarget[], cmd: string, skipped: number) {
  sending.value = true
  let ok = 0
  let failed = 0
  for (const it of list) {
    try {
      await execOnPane(it.pane, cmd)
      ok++
    } catch (e) {
      console.error('批量执行发送失败', it.name, e)
      failed++
    }
    // 轻微间隔, 避免多个会话同一瞬间涌入大量写入
    await new Promise((r) => setTimeout(r, 80))
  }
  sending.value = false
  if (failed) {
    message.warning(`已发送 ${ok} 个终端, ${failed} 个失败${skipped ? `, 跳过 ${skipped} 个未连接` : ''}`)
  } else {
    message.success(`已发送到 ${ok} 个终端${skipped ? `, 跳过 ${skipped} 个未连接` : ''}`)
  }
  emit('update:show', false)
}

function onSend() {
  const cmd = command.value.trim()
  if (!cmd) {
    message.warning('请输入要发送的命令')
    return
  }
  if (!targets.value.length) {
    message.warning('请选择目标终端')
    return
  }
  const picked = items.value.filter((i) => targets.value.includes(i.pane.id))
  const live = picked.filter((i) => i.live)
  const skipped = picked.length - live.length
  if (!live.length) {
    message.warning('所选终端均未连接, 无法发送')
    return
  }
  // 批量写入多个终端属于不可忽略的操作, 发送前二次确认
  dialog.warning({
    title: '确认批量执行',
    // 命令可能多行, 用 pre-wrap 保留换行便于核对
    content: () =>
      h('div', {style: 'white-space: pre-wrap'}, `将向 ${live.length} 个已连接终端发送命令:\n${cmd}${skipped ? `\n(另有 ${skipped} 个未连接终端将被跳过)` : ''}`),
    positiveText: '发送',
    negativeText: '取消',
    onPositiveClick: () => {
      void doSend(live, cmd, skipped)
    }
  })
}
</script>

<template>
  <n-modal
    :show="show"
    preset="card"
    title="批量执行"
    style="width: 560px"
    :bordered="false"
    @update:show="emit('update:show', false)"
  >
    <div class="flex flex-col gap-3">
      <div>
        <div class="mb-1.5 text-xs text-text-dim">选择目标终端(已打开的 SSH 窗格)</div>
        <n-checkbox-group v-model:value="targets" class="max-h-40 overflow-y-auto rounded border border-line p-2">
          <div v-for="it in items" :key="it.pane.id" class="flex items-center gap-2 py-0.5">
            <n-checkbox :value="it.pane.id" :disabled="!it.live" :label="it.name"/>
            <span v-if="it.host" class="text-[10px] text-text-dim">{{ it.host }}</span>
            <span class="ml-auto shrink-0 text-[10px]" :class="statusClass(it.pane)">{{ statusText(it.pane) }}</span>
          </div>
        </n-checkbox-group>
        <div v-if="!items.length" class="py-2 text-center text-[11px] text-text-dim">
          暂无已打开的 SSH 终端, 请先连接 SSH 会话
        </div>
      </div>
      <div>
        <div class="mb-1.5 text-xs text-text-dim">命令内容</div>
        <n-input
          v-model:value="command"
          type="textarea"
          :rows="3"
          placeholder="将发送到所选会话的终端, 如: df -h"
        />
      </div>
      <div class="text-[11px] text-text-dim">
        说明: 命令写入已连接的 SSH 终端并自动回车; 未连接的终端会被跳过, 不采集回显。发送前会二次确认。
      </div>
    </div>
    <template #footer>
      <div class="flex justify-end gap-2">
        <n-button size="small" @click="emit('update:show', false)">取消</n-button>
        <n-button size="small" type="primary" :loading="sending" @click="onSend">
          <template #icon>
            <SendHorizontal :size="13"/>
          </template>
          发送
        </n-button>
      </div>
    </template>
  </n-modal>
</template>
