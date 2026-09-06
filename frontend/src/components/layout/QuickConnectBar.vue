<script lang="ts" setup>
import {computed, ref} from 'vue'
import {History, Link2, Plus, Trash2, SendHorizontal} from 'lucide-vue-next'
import {useTabStore} from '@/stores/tab'
import {useSessionStore} from '@/stores/session'
import {registerTarget, type ConnTarget} from '@/utils/transient'
import {addHistory, clearHistory, listHistory, parseQuick, removeHistory} from '@/utils/quick'
import {uid} from '@/utils/uid'
import {protocolMeta} from '@/utils/protocol'
import SessionEditDialog from '@/components/session/SessionEditDialog.vue'
import {model} from '../../../wailsjs/go/models'

type Session = model.SessionConfig

const emit = defineEmits<{'new-session': []; batch: []}>()

const tabStore = useTabStore()
const sessionStore = useSessionStore()
const input = ref('')
const historyOpen = ref(false)
const saveOpen = ref(false)
const saveSession = ref<Session | null>(null)

const history = computed(() => listHistory())
const parsed = computed(() => parseQuick(input.value))

function connectRaw(raw: string) {
  const t = parseQuick(raw)
  if (!t) return
  const connId = uid()
  const target: ConnTarget = {
    protocol: t.protocol,
    host: t.host,
    port: t.port,
    username: t.username || 'root',
    password: ''
  }
  registerTarget(connId, target)
  addHistory(t)
  tabStore.openTab({
    kind: 'session',
    title: `${t.protocol.toUpperCase()} — ${t.host}:${t.port}`,
    sessionId: connId,
    protocol: t.protocol
  })
}

function onConnect() {
  const raw = input.value.trim()
  if (!raw) return
  connectRaw(raw)
  input.value = ''
  historyOpen.value = false
}

function onPick(h: {raw: string}) {
  input.value = h.raw
  historyOpen.value = false
  connectRaw(h.raw)
}

function onSaveAs() {
  const t = parsed.value
  if (!t) return
  const meta = protocolMeta(t.protocol)
  const now = new Date().toISOString()
  const draft: Session = {
    id: uid(),
    name: `${t.protocol.toUpperCase()} ${t.host}:${t.port}`,
    protocol: t.protocol,
    host: t.protocol === 'serial' ? '' : t.host,
    port: t.protocol === 'serial' ? 0 : t.port,
    username: t.username || 'root',
    authMethod: 'password',
    folderPath: '',
    sortOrder: 0,
    keepAliveInterval: 30,
    enableX11: false,
    createdAt: now,
    updatedAt: now
  }
  saveSession.value = draft
  saveOpen.value = true
}

function onSaved() {
  saveOpen.value = false
  void sessionStore.refreshSessions()
}

function protocolBadge(p: string) {
  return protocolMeta(p).color
}
</script>

<template>
  <div class="relative flex h-[34px] shrink-0 items-center gap-2 border-b border-line bg-panel px-3">
    <button
      class="flex shrink-0 items-center gap-1.5 rounded-md bg-primary/10 px-2.5 py-1 text-xs text-primary transition hover:bg-primary/20"
      title="新建会话"
      @click="emit('new-session')"
    >
      <Plus :size="13"/> 会话
    </button>
    <button
      class="flex shrink-0 items-center gap-1.5 rounded-md px-2.5 py-1 text-xs text-text-sub transition hover:bg-white/5 hover:text-accent"
      title="批量执行(向多个 SSH 会话发送命令)"
      @click="emit('batch')"
    >
      <SendHorizontal :size="13"/> 批量
    </button>

    <!-- 输入 -->
    <div
      class="relative flex min-w-0 flex-1 items-center rounded-md border border-line bg-canvas px-2.5 transition focus-within:border-primary/50"
      @keydown.enter="onConnect"
    >
      <Link2 :size="13" class="mr-1.5 shrink-0 text-text-dim"/>
      <input
        v-model="input"
        class="h-6 min-w-0 flex-1 bg-transparent text-xs text-text-main outline-none placeholder:text-text-dim"
        placeholder="快速连接: ssh://user@host:port / user@host / host，回车连接"
      />
      <button
        v-if="input"
        class="shrink-0 rounded px-1.5 py-0.5 text-[11px] text-text-dim hover:bg-white/10 hover:text-text-sub"
        title="转存为会话"
        @click="onSaveAs"
      >转存</button>
      <button
        class="shrink-0 rounded px-1.5 py-0.5 text-[11px] text-accent hover:bg-white/10"
        :title="parsed ? `连接 ${parsed.protocol}://${parsed.host}:${parsed.port}` : '连接'"
        @click="onConnect"
      >连接</button>
    </div>

    <!-- 历史 -->
    <div class="relative shrink-0">
      <button
        class="flex h-6 items-center gap-1 rounded-md px-2 text-xs text-text-sub hover:bg-white/5 hover:text-text-main"
        title="连接历史"
        @click="historyOpen = !historyOpen"
      >
        <History :size="13"/>
      </button>
      <div
        v-if="historyOpen"
        class="absolute right-0 top-8 z-[900] max-h-72 w-[320px] overflow-y-auto rounded-lg border border-line bg-raised p-1 shadow-2xl shadow-black/50"
      >
        <div class="flex items-center justify-between px-2 py-1 text-[11px] text-text-dim">
          <span>最近 {{ history.length }} 条</span>
          <button
            class="flex items-center gap-1 rounded px-1 text-text-dim hover:text-danger"
            @click="clearHistory()"
          >
            <Trash2 :size="11"/> 清空
          </button>
        </div>
        <template v-if="history.length">
          <div
            v-for="h in history"
            :key="h.raw"
            class="group flex items-center gap-2 rounded px-2 py-1.5 text-xs hover:bg-primary/10"
            @click="onPick(h)"
          >
            <span class="h-2 w-2 shrink-0 rounded-full" :style="{background: protocolBadge(h.protocol)}"/>
            <span class="tl-ellipsis min-w-0 flex-1 text-text-main">{{ h.raw }}</span>
            <button
              class="shrink-0 text-text-dim opacity-0 hover:text-danger group-hover:opacity-100"
              title="删除该条"
              @click.stop="removeHistory(h.raw)"
            >
              <Trash2 :size="11"/>
            </button>
          </div>
        </template>
        <div v-else class="px-2 py-4 text-center text-[11px] text-text-dim">暂无历史</div>
      </div>
    </div>
  </div>

  <!-- 转存会话: 以预填草稿进入编辑对话框, 由对话框完成新增 -->
  <SessionEditDialog
    v-model:show="saveOpen"
    :session="saveSession"
    parent-folder-id=""
    @saved="onSaved"
  />
</template>
