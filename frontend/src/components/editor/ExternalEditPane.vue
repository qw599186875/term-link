<script lang="ts" setup>
// 本机编辑器编辑会话标签页: 展示同步状态, 提供再次打开/立即同步/重新加载/结束编辑。
// 本地副本的变更由后端轮询检测并自动同步, 这里只负责状态展示与人工干预。
import {computed, ref, watch} from 'vue'
import {AlertTriangle, CheckCircle2, FileText, FolderOpen, Loader2, RefreshCw, RotateCcw, Trash2, Upload} from 'lucide-vue-next'
import {useDialog, useMessage} from 'naive-ui'
import {RevealInFolder} from '@/bridge'
import {useTabStore} from '@/stores/tab'
import type {TabPane} from '@/stores/tab'
import {useEditorStore} from '@/stores/editor'
import {isSessionClosedError, requestSshReconnect} from '@/utils/sshErrors'

const props = defineProps<{pane: TabPane}>()
const tabStore = useTabStore()
const store = useEditorStore()
const message = useMessage()
const dialog = useDialog()

const session = computed(() => store.byId(props.pane.editId))
const status = computed(() => session.value?.status || 'editing')
const dismissed = ref(false)

const statusText = computed(() => {
  switch (status.value) {
    case 'syncing': return '同步中'
    case 'synced': return '已同步'
    case 'conflict': return '冲突: 远端已变更'
    case 'failed': return '同步失败'
    default: return '编辑中'
  }
})
const statusClass = computed(() => {
  if (status.value === 'conflict' || status.value === 'failed') return 'text-danger'
  if (status.value === 'synced') return 'text-success'
  if (status.value === 'syncing') return 'text-accent'
  return 'text-text-sub'
})
const showConflict = computed(() => status.value === 'conflict' && !dismissed.value)

watch(status, (v) => {
  if (v !== 'conflict') dismissed.value = false
})

/** 统一处理本机编辑器相关调用: 断连时提示并派发重连。 */
async function run<T>(fn: () => Promise<T>, action: string): Promise<T | undefined> {
  try {
    return await fn()
  } catch (e) {
    if (isSessionClosedError(e)) {
      message.warning(`SSH 连接已断开, 正在尝试自动重连(${action})…`)
      requestSshReconnect({sessionId: props.pane.sessionId || '', connId: props.pane.connectionId, action})
    } else {
      message.error(String(e))
    }
    return undefined
  }
}

async function syncNow() {
  if (!session.value) return
  await run(() => store.sync(session.value!.id, false), '同步文件')
}

async function overwrite() {
  if (!session.value) return
  await run(() => store.sync(session.value!.id, true), '覆盖远端')
}

/** 重新加载会丢弃本地副本的未保存修改, 需二次确认。 */
function reloadRemote() {
  if (!session.value) return
  dialog.warning({
    title: '重新加载',
    content: '将用远端内容覆盖本地副本, 本地未同步的修改会丢失。确定继续?',
    positiveText: '重新加载',
    negativeText: '取消',
    onPositiveClick: () => void run(() => store.reload(session.value!.id), '重新加载')
  })
}

async function reopen() {
  if (!session.value) return
  await run(() => store.reopen(session.value!.id), '再次打开')
}

async function reveal() {
  if (!session.value?.localPath) return
  await run(() => RevealInFolder(session.value!.localPath), '打开本地目录')
}

/** 结束编辑: 后端删除本地副本, 同时关闭当前标签。 */
function endEdit() {
  const s = session.value
  if (!s) return
  dialog.warning({
    title: '结束编辑',
    content: '结束后将停止同步并删除本地临时副本, 确定继续?',
    positiveText: '结束编辑',
    negativeText: '取消',
    onPositiveClick: async () => {
      await run(() => store.close(s.id), '结束编辑')
      const tab = tabStore.tabs.find((t) => t.panes.some((p) => p.id === props.pane.id))
      if (tab) tabStore.closeTab(tab.key)
    }
  })
}
</script>

<template>
  <div class="flex h-full w-full flex-col bg-panel text-text-main">
    <!-- 工具条 -->
    <div class="flex shrink-0 items-center gap-1 border-b border-line px-1.5 py-1">
      <span class="min-w-0 flex-1 truncate text-[11px] text-text-sub" :title="session?.remotePath">
        {{ session?.remotePath || '编辑会话' }}
      </span>
      <button
        class="flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] text-text-sub hover:bg-white/10 hover:text-text-main disabled:opacity-40"
        title="立即同步本地副本到远端"
        :disabled="!session || status === 'syncing'"
        @click="syncNow"
      >
        <Loader2 v-if="status === 'syncing'" :size="12" class="animate-spin"/>
        <Upload v-else :size="12"/>
        <span>立即同步</span>
      </button>
      <button
        class="flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] text-text-sub hover:bg-white/10 hover:text-text-main disabled:opacity-40"
        title="再次用本机编辑器打开本地副本"
        :disabled="!session"
        @click="reopen"
      >
        <RefreshCw :size="12"/>
        <span>再次打开</span>
      </button>
      <button
        class="flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] text-text-sub hover:bg-white/10 hover:text-text-main disabled:opacity-40"
        title="结束编辑并删除本地副本"
        :disabled="!session"
        @click="endEdit"
      >
        <Trash2 :size="12"/>
        <span>结束编辑</span>
      </button>
    </div>

    <!-- 冲突条 -->
    <div
      v-if="showConflict"
      class="flex shrink-0 flex-wrap items-center gap-2 border-b border-warn/40 bg-warn/10 px-2 py-1 text-[11px] text-warn"
    >
      <AlertTriangle :size="12" class="shrink-0"/>
      <span class="min-w-0 flex-1">{{ session?.error || '远端文件已被修改' }}</span>
      <button class="rounded px-1.5 py-0.5 text-danger hover:bg-white/10" @click="overwrite">覆盖远端</button>
      <button class="rounded px-1.5 py-0.5 text-text-main hover:bg-white/10" @click="reloadRemote">重新加载</button>
      <button class="rounded px-1.5 py-0.5 text-text-sub hover:bg-white/10" @click="dismissed = true">取消</button>
    </div>

    <!-- 失败提示 -->
    <div
      v-if="status === 'failed'"
      class="flex shrink-0 items-start gap-2 border-b border-danger/40 bg-danger/10 px-2 py-1 text-[11px] text-danger"
    >
      <AlertTriangle :size="12" class="mt-0.5 shrink-0"/>
      <span class="min-w-0 flex-1">{{ session?.error || '同步失败' }}</span>
      <button class="shrink-0 rounded px-1.5 py-0.5 hover:bg-white/10" @click="syncNow">重试</button>
    </div>

    <!-- 会话信息 -->
    <div class="min-h-0 flex-1 overflow-auto px-3 py-2 text-[11px]">
      <div v-if="!session" class="py-6 text-center text-text-dim">编辑会话已不存在, 可重新从 SFTP 右键打开。</div>
      <template v-else>
        <div class="mb-2 flex items-center gap-1.5">
          <CheckCircle2 v-if="status === 'synced'" :size="14" class="text-success"/>
          <Loader2 v-else-if="status === 'syncing'" :size="14" class="animate-spin text-accent"/>
          <AlertTriangle v-else-if="status === 'conflict' || status === 'failed'" :size="14" class="text-danger"/>
          <FileText v-else :size="14" class="text-text-sub"/>
          <span :class="statusClass">{{ statusText }}</span>
          <span v-if="session.lastSync" class="text-[10px] text-text-dim">最近同步 {{ session.lastSync }}</span>
        </div>

        <div class="grid grid-cols-[76px_minmax(0,1fr)] gap-x-2 gap-y-1 text-text-sub">
          <span class="text-text-dim">远端</span>
          <span class="truncate" :title="session.remotePath">{{ session.remotePath }}</span>
          <span class="text-text-dim">本地副本</span>
          <span class="flex min-w-0 items-center gap-1">
            <span class="truncate" :title="session.localPath">{{ session.localPath }}</span>
            <button class="shrink-0 text-primary hover:underline" title="在资源管理器中定位" @click="reveal">
              <FolderOpen :size="11"/>
            </button>
          </span>
          <span class="text-text-dim">大小</span>
          <span>{{ session.size }} B</span>
          <span class="text-text-dim">换行</span>
          <span>{{ session.crlf ? 'CRLF' : 'LF' }}{{ session.bom ? ' · BOM' : '' }}</span>
          <span class="text-text-dim">远端修改</span>
          <span>{{ session.remoteModified || '-' }}</span>
          <span class="text-text-dim">本地修改</span>
          <span>{{ session.localModified || '-' }}</span>
        </div>

        <div class="mt-3 flex flex-wrap items-center gap-1.5">
          <button class="rounded border border-line px-2 py-0.5 text-text-sub hover:bg-white/10 hover:text-text-main" @click="reloadRemote">
            <RotateCcw :size="11" class="inline"/> 用远端内容重置本地副本
          </button>
        </div>

        <div class="mt-3 rounded border border-line/60 bg-canvas/40 px-2 py-1.5 text-[10px] text-text-dim">
          在本机编辑器中保存后, 后端会自动检测变更并同步回远端; 关闭该标签会结束编辑并删除本地临时副本。
        </div>
      </template>
    </div>
  </div>
</template>
