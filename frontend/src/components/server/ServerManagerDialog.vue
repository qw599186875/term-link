<script lang="ts" setup>
import {computed, onBeforeUnmount, ref, watch} from 'vue'
import {NButton, NModal} from 'naive-ui'
import {useMessage} from 'naive-ui'
import {Folder, Globe, LayoutGrid, Power, Server, TerminalSquare, Wifi} from 'lucide-vue-next'
import type {Component} from 'vue'
import {ServerList, ServerLogs, ServerRunning, ServerStart, ServerStop, ServerStopAll} from '@/bridge'
import {model} from '../../../wailsjs/go/models'

type ServerConfig = model.ServerConfig
const props = defineProps<{show: boolean}>()
const emit = defineEmits<{'update:show': [v: boolean]}>()
const message = useMessage()

const list = ref<ServerConfig[]>([])
const runningIds = ref<Set<string>>(new Set())
const selectedLog = ref('')
const logMap = ref<Record<string, string[]>>({})
let timer: number | undefined

const TYPE_ICON: Record<string, Component> = {
  http: Globe, ftp: Folder, tftp: Folder, ssh: TerminalSquare,
  telnet: TerminalSquare, nfs: Folder, vnc: LayoutGrid, cron: Power, iperf: Wifi
}
const SUPPORTED = new Set(['http', 'iperf', 'telnet'])

const runningCount = computed(() => runningIds.value.size)

async function refresh() {
  try {
    list.value = (await ServerList()) ?? []
    const ids = (await ServerRunning()) ?? []
    runningIds.value = new Set(ids)
    for (const id of ids) logMap.value[id] = (await ServerLogs(id)) ?? []
  } catch (e) {
    /* ignore transient */
  }
}

async function toggle(s: ServerConfig) {
  try {
    if (runningIds.value.has(s.id)) {
      await ServerStop(s.id)
      message.success(`${s.name} 已停止`)
    } else {
      await ServerStart(s.id)
      message.success(`${s.name} 已启动`)
    }
    await refresh()
  } catch (e) {
    message.error(String(e))
  }
}

watch(
  () => props.show,
  (open) => {
    if (open) {
      void refresh()
      timer = window.setInterval(() => void refresh(), 1500)
    } else if (timer) {
      clearInterval(timer)
      timer = undefined
    }
  },
  {immediate: true}
)
onBeforeUnmount(() => {
  if (timer) clearInterval(timer)
})
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    style="width: 760px"
    title="内置服务器"
    @update:show="emit('update:show', $event)"
  >
    <div class="mb-2 flex items-center gap-2">
      <NButton size="small" :disabled="runningCount === 0" @click="ServerStopAll().then(() => { message.success('已全部停止'); return refresh() }).catch((e) => message.error(String(e)))">
        全部停止
      </NButton>
      <NButton size="small" @click="refresh">刷新</NButton>
      <span class="ml-auto text-[11px] text-text-dim">{{ runningCount }}/{{ list.length }} 运行</span>
    </div>

    <div class="max-h-[300px] space-y-1 overflow-y-auto">
      <div
        v-for="s in list"
        :key="s.id"
        class="flex items-center gap-2 rounded border border-line/50 bg-raised/40 px-2 py-1.5 text-xs"
      >
        <span
          class="h-2 w-2 shrink-0 rounded-full"
          :class="runningIds.has(s.id) ? 'bg-success shadow-[0_0_6px_var(--tl-success)]' : 'bg-text-dim/40'"
        />
        <component :is="TYPE_ICON[s.serverType] || Server" :size="13" class="shrink-0 text-primary"/>
        <span class="min-w-[120px] shrink-0 truncate font-semibold text-text-main">{{ s.name }}</span>
        <span class="shrink-0 rounded bg-primary/10 px-1.5 py-0.5 text-[10px] uppercase text-primary">{{ s.serverType }}</span>
        <span class="min-w-0 flex-1 truncate text-text-sub">
          {{ s.serverType === 'http' ? `:${s.port} (${s.httpRoot || '默认根'})` : s.serverType === 'iperf' ? `:${s.port} TCP` : s.serverType === 'telnet' ? `:${s.port} 调试` : '运行时待接入' }}
        </span>
        <button
          class="shrink-0 rounded px-2 py-0.5 transition"
          :class="runningIds.has(s.id)
            ? 'text-warn hover:bg-warn/10'
            : SUPPORTED.has(s.serverType) ? 'text-success hover:bg-success/10' : 'cursor-not-allowed text-text-dim'"
          :disabled="!SUPPORTED.has(s.serverType) && !runningIds.has(s.id)"
          :title="!SUPPORTED.has(s.serverType) ? '该类型运行时尚未接入' : runningIds.has(s.id) ? '停止' : '启动'"
          @click="toggle(s)"
        >{{ runningIds.has(s.id) ? '停止' : '启动' }}</button>
      </div>
      <div v-if="!list.length" class="py-8 text-center text-xs text-text-dim">未找到内置服务器配置</div>
    </div>

    <!-- 日志区 -->
    <div v-if="runningIds.size" class="mt-2 border-t border-line pt-2">
      <div class="mb-1 flex flex-wrap items-center gap-1 text-[11px]">
        <span class="mr-1 text-text-sub">日志:</span>
        <button
          v-for="id in runningIds"
          :key="id"
          class="rounded px-1.5 py-0.5"
          :class="selectedLog === id ? 'bg-primary/15 text-primary' : 'text-text-sub hover:bg-white/5'"
          @click="selectedLog = id"
        >{{ list.find((x) => x.id === id)?.name }}</button>
      </div>
      <div class="max-h-[150px] overflow-y-auto rounded border border-line bg-overlay/20 p-2 text-[10px] text-text-sub">
        <div v-for="(l, i) in (selectedLog ? logMap[selectedLog] || [] : [])" :key="i" style="font-family: Consolas, monospace">{{ l }}</div>
        <div v-if="!selectedLog" class="py-4 text-center text-text-dim">选择左侧运行中的服务器查看日志</div>
      </div>
    </div>
  </NModal>
</template>
