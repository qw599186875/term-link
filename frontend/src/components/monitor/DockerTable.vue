<script lang="ts" setup>
/** 远端 Docker 轻量运维页签: 列表(只读) + 启停/重启(二次确认) + 日志查看。 */
import {computed, onBeforeUnmount, onMounted, ref, watch} from 'vue'
import {Copy, Play, RefreshCw, RotateCw, ScrollText, Search, Square, X} from 'lucide-vue-next'
import {useDialog, useMessage} from 'naive-ui'
import {ClipboardSetText, DockerAction, DockerList, DockerLogs} from '@/bridge'
import {model} from '../../../wailsjs/go/models'
import ModalFrame from '@/components/common/ModalFrame.vue'

const props = defineProps<{connId: string}>()

const dialog = useDialog()
const message = useMessage()

const loading = ref(false)
const result = ref<model.DockerListResult | null>(null)
const error = ref('')
const kw = ref('')
const busyId = ref('')

const logOpen = ref(false)
const logTitle = ref('')
const logText = ref('')
const logLoading = ref(false)
let logContainer = ''

const rows = computed(() => {
  const list = result.value?.containers || []
  const q = kw.value.trim().toLowerCase()
  if (!q) return list
  return list.filter(
    (c) =>
      (c.name || '').toLowerCase().includes(q) ||
      (c.image || '').toLowerCase().includes(q) ||
      (c.status || '').toLowerCase().includes(q) ||
      (c.id || '').toLowerCase().includes(q)
  )
})

const runningCount = computed(() => (result.value?.containers || []).filter((c) => c.state === 'running').length)

/** 容器状态徽标配色。 */
function stateClass(state: string): string {
  if (state === 'running') return 'bg-success/15 text-success'
  if (state === 'exited' || state === 'dead') return 'bg-danger/15 text-danger'
  if (state === 'paused' || state === 'restarting') return 'bg-warn/15 text-warn'
  return 'bg-line/50 text-text-dim'
}

async function load() {
  if (!props.connId) return
  loading.value = true
  error.value = ''
  try {
    result.value = await DockerList(props.connId)
  } catch (e) {
    error.value = String(e)
    result.value = null
  } finally {
    loading.value = false
  }
}

/** 启停/重启统一二次确认后执行。 */
function act(action: 'start' | 'stop' | 'restart', c: model.DockerContainer) {
  const label = action === 'start' ? '启动' : action === 'stop' ? '停止' : '重启'
  dialog.warning({
    title: `${label}容器`,
    content: `确认${label}容器「${c.name}」(${c.image})?`,
    positiveText: label,
    negativeText: '取消',
    onPositiveClick: () => runAction(action, c)
  })
}

async function runAction(action: 'start' | 'stop' | 'restart', c: model.DockerContainer) {
  busyId.value = c.id
  try {
    const out = await DockerAction(props.connId, action, c.id)
    message.success(out ? `${action} 完成: ${out}` : `${action} 完成`)
    await load()
  } catch (e) {
    message.error(String(e))
  } finally {
    busyId.value = ''
  }
}

function openLogs(c: model.DockerContainer) {
  logContainer = c.id
  logTitle.value = `容器日志 — ${c.name}`
  logText.value = ''
  logOpen.value = true
  void loadLogs()
}

async function loadLogs() {
  if (!logContainer) return
  logLoading.value = true
  try {
    logText.value = (await DockerLogs(props.connId, logContainer, 300)) || '(无输出)'
  } catch (e) {
    logText.value = String(e)
  } finally {
    logLoading.value = false
  }
}

async function copyLogs() {
  try {
    await ClipboardSetText(logText.value)
    message.success('日志已复制')
  } catch (e) {
    message.error(String(e))
  }
}

watch(() => props.connId, () => void load())
onMounted(() => void load())
// 离开页签时停止后台请求状态, 避免旧连接结果覆盖新连接(由 connId watch 重新加载)
onBeforeUnmount(() => {
  logOpen.value = false
})
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <!-- 工具行 -->
    <div class="mb-1.5 flex flex-wrap items-center gap-1.5">
      <div class="relative">
        <Search :size="11" class="pointer-events-none absolute left-1.5 top-1/2 -translate-y-1/2 text-text-dim"/>
        <input
          v-model="kw"
          class="w-44 rounded border border-line bg-canvas py-0.5 pl-6 pr-2 text-[11px] text-text-main outline-none placeholder:text-text-dim focus:border-primary/50"
          style="height: 22px"
          placeholder="过滤容器名/镜像/状态…"
        />
      </div>
      <span class="text-[10px] text-text-dim">
        共 {{ rows.length }} 个容器 · 运行中 {{ runningCount }}
      </span>
      <span v-if="busyId" class="text-[10px] text-primary">正在执行…</span>
      <button
        class="ml-auto flex items-center gap-1 rounded px-1.5 py-0.5 text-[10px] text-text-sub hover:bg-white/5 hover:text-text-main"
        title="重新读取容器列表"
        :disabled="loading"
        @click="load"
      ><RefreshCw :size="11" :class="loading ? 'animate-spin' : ''"/> 刷新</button>
    </div>

    <!-- 不可用/错误兜底 -->
    <div
      v-if="error"
      class="mb-1.5 rounded border border-danger/40 bg-danger/10 px-2 py-1.5 text-[11px] text-danger"
    >
      {{ error }}
    </div>
    <div
      v-else-if="result && !result.available"
      class="mb-1.5 rounded border border-warn/40 bg-warn/10 px-2 py-1.5 text-[11px] text-warn"
    >
      {{ result.message || '远端 Docker 不可用' }}
      <span class="text-text-dim">(如需管理容器, 可在会话中启用 sudo 提权并勾选「监控」)</span>
    </div>

    <!-- 表头 -->
    <div class="flex items-center gap-1.5 rounded border border-line bg-raised/60 px-2 py-1 text-[10px] text-text-dim">
      <span class="min-w-0 flex-1 truncate">容器</span>
      <span class="w-28 shrink-0 truncate">镜像</span>
      <span class="w-14 shrink-0 text-center">状态</span>
      <span class="min-w-0 flex-[2] truncate">运行信息</span>
      <span class="w-[150px] shrink-0 truncate">端口</span>
      <span class="w-[170px] shrink-0 text-center">操作</span>
    </div>

    <!-- 容器行 -->
    <div class="min-h-0 flex-1 overflow-y-auto">
      <div
        v-for="c in rows"
        :key="c.id"
        class="flex items-center gap-1.5 rounded border-b border-line/30 px-2 py-[3px] text-[11px] hover:bg-white/5"
      >
        <span class="min-w-0 flex-1 truncate text-text-main" :title="`${c.name} · ${c.id}`">{{ c.name }}</span>
        <span class="w-28 shrink-0 truncate text-text-sub" :title="c.image">{{ c.image }}</span>
        <span class="flex w-14 shrink-0 justify-center">
          <span class="rounded px-1 text-[9px]" :class="stateClass(c.state)">{{ c.state || '-' }}</span>
        </span>
        <span class="min-w-0 flex-[2] truncate text-text-dim" :title="c.status">{{ c.status || '-' }}</span>
        <span class="w-[150px] shrink-0 truncate font-mono text-text-dim" :title="c.ports">{{ c.ports || '-' }}</span>
        <span class="flex w-[170px] shrink-0 items-center justify-center gap-1">
          <button
            v-if="c.state !== 'running'"
            class="flex h-5 shrink-0 items-center gap-0.5 rounded px-1.5 text-[10px] text-primary hover:bg-primary/10 disabled:opacity-40"
            :disabled="!!busyId"
            title="启动容器(确认)"
            @click="act('start', c)"
          ><Play :size="10"/> 启动</button>
          <button
            v-else
            class="flex h-5 shrink-0 items-center gap-0.5 rounded px-1.5 text-[10px] text-warn hover:bg-warn/10 disabled:opacity-40"
            :disabled="!!busyId"
            title="停止容器(确认)"
            @click="act('stop', c)"
          ><Square :size="9"/> 停止</button>
          <button
            class="flex h-5 shrink-0 items-center gap-0.5 rounded px-1.5 text-[10px] text-text-sub hover:bg-white/5 hover:text-text-main disabled:opacity-40"
            :disabled="!!busyId"
            title="重启容器(确认)"
            @click="act('restart', c)"
          ><RotateCw :size="10"/> 重启</button>
          <button
            class="flex h-5 shrink-0 items-center gap-0.5 rounded px-1.5 text-[10px] text-text-sub hover:bg-white/5 hover:text-text-main"
            title="查看最近 300 行日志"
            @click="openLogs(c)"
          ><ScrollText :size="10"/> 日志</button>
        </span>
      </div>
      <div v-if="!rows.length" class="py-6 text-center text-xs text-text-dim">
        {{ loading ? '正在读取容器列表…' : (result?.available ? '暂无容器' : 'Docker 不可用') }}
      </div>
    </div>

    <!-- 日志弹层(可拖动) -->
    <ModalFrame v-model:show="logOpen" :title="logTitle" :width="820" max-height="62vh">
      <div class="flex items-center gap-2 pb-1.5">
        <span class="text-[10px] text-text-dim">最近 300 行(含 stderr)</span>
        <button
          class="ml-auto flex items-center gap-1 rounded px-1.5 py-0.5 text-[10px] text-text-sub hover:bg-white/5 hover:text-text-main"
          :disabled="logLoading"
          @click="loadLogs"
        ><RefreshCw :size="10" :class="logLoading ? 'animate-spin' : ''"/> 刷新</button>
      </div>
      <pre class="max-h-[48vh] select-text overflow-auto whitespace-pre-wrap break-all rounded border border-line bg-canvas p-2 font-mono text-[11px] leading-4 text-text-2">{{ logText || (logLoading ? '读取中…' : '(无输出)') }}</pre>
      <template #footer>
        <button class="flex items-center gap-1 rounded border border-line px-2 py-1 text-[11px] text-text-sub hover:text-text-main" @click="copyLogs">
          <Copy :size="11"/> 复制日志
        </button>
        <button class="flex items-center gap-1 rounded border border-line px-2 py-1 text-[11px] text-text-sub hover:text-text-main" @click="logOpen = false">
          <X :size="11"/> 关闭
        </button>
      </template>
    </ModalFrame>
  </div>
</template>
