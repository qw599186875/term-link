<script lang="ts" setup>
import {computed, ref} from 'vue'
import {NButton, NCheckbox, NCheckboxGroup, NInput, NModal, useMessage} from 'naive-ui'
import {SendHorizontal} from 'lucide-vue-next'
import {useSessionStore} from '@/stores/session'

const props = defineProps<{show: boolean}>()
const emit = defineEmits<{'update:show': [v: boolean]}>()

const sessionStore = useSessionStore()
const message = useMessage()
const targets = ref<string[]>([])
const command = ref('')
const sending = ref(false)

const sshSessions = computed(() => sessionStore.sessions.filter((s) => s.protocol === 'ssh'))

async function onSend() {
  if (!command.value.trim()) {
    message.warning('请输入要发送的命令')
    return
  }
  if (!targets.value.length) {
    message.warning('请选择目标会话')
    return
  }
  sending.value = true
  await new Promise((r) => setTimeout(r, 500))
  sending.value = false
  message.success(`已加入执行队列(引擎接入后生效)\n命令: ${command.value}\n目标: ${targets.value.length} 个会话`)
  emit('update:show', false)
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
        <div class="mb-1.5 text-xs text-text-dim">选择目标会话(SSH)</div>
        <n-checkbox-group v-model:value="targets" class="max-h-40 overflow-y-auto rounded border border-line p-2">
          <div v-for="s in sshSessions" :key="s.id" class="py-0.5">
            <n-checkbox :value="s.id" :label="`${s.name}  (${s.host}:${s.port})`"/>
          </div>
        </n-checkbox-group>
        <div v-if="!sshSessions.length" class="py-2 text-center text-[11px] text-text-dim">
          暂无 SSH 会话, 请先创建会话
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
        说明: 批量执行面向 SSH 会话的活跃终端。执行引擎将在连接里程碑(M5)接入。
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
