<script lang="ts" setup>
import {ref} from 'vue'
import {NButton, NInput, NModal, NSpace} from 'naive-ui'
import {Globe, LoaderCircle, Send} from 'lucide-vue-next'
import {NetNslookup, NetPing, NetTraceroute} from '@/bridge'
import {useMessage} from 'naive-ui'

const props = defineProps<{show: boolean}>()
const emit = defineEmits<{'update:show': [v: boolean]}>()
const message = useMessage()

const host = ref('')
const busy = ref<'ping' | 'trace' | 'ns' | ''>('')
const output = ref('')

async function run(kind: 'ping' | 'trace' | 'ns') {
  if (!host.value.trim()) return message.warning('请输入目标主机或 IP')
  busy.value = kind
  output.value = ''
  try {
    if (kind === 'ping') output.value = await NetPing(host.value.trim())
    else if (kind === 'trace') output.value = await NetTraceroute(host.value.trim())
    else output.value = await NetNslookup(host.value.trim())
  } catch (e) {
    output.value = String(e)
  } finally {
    busy.value = ''
  }
}
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    style="width: 640px"
    title="网络工具"
    @update:show="emit('update:show', $event)"
  >
    <div class="flex items-center gap-2">
      <NInput
        v-model:value="host"
        placeholder="目标主机 / IP / 域名, 如 8.8.8.8"
        style="flex: 1"
        @keydown.enter="busy || run('ping')"
      />
      <NButton :loading="busy === 'ping'" @click="run('ping')">Ping</NButton>
      <NButton :loading="busy === 'trace'" @click="run('trace')">Traceroute</NButton>
      <NButton :loading="busy === 'ns'" @click="run('ns')">Nslookup</NButton>
    </div>
    <div class="mt-2 rounded border border-line bg-overlay/20 p-2" style="min-height: 320px">
      <pre class="whitespace-pre-wrap text-[11px] leading-5 text-text-main" style="font-family: Consolas, monospace">{{ output }}</pre>
      <div v-if="!output" class="flex h-[300px] items-center justify-center text-xs text-text-dim">
        <NSpace align="center">
          <LoaderCircle v-if="busy" :size="14" class="animate-spin"/>
          <span>{{ busy ? '执行中…' : '选择工具后输出显示在此' }}</span>
        </NSpace>
      </div>
    </div>
  </NModal>
</template>
