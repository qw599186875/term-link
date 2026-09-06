<script lang="ts" setup>
import {computed, onBeforeUnmount, ref} from 'vue'
import {ArrowUp, Download, File, Folder, LoaderCircle, Pencil, Plus, RefreshCw, Trash2, Upload, Wifi, WifiOff} from 'lucide-vue-next'
import {useMessage, useDialog} from 'naive-ui'
import {
  FtpConnect, FtpCwd, FtpDelete, FtpDisconnect, FtpDownload, FtpList, FtpMkdir, FtpPwd,
  FtpRename, FtpUpload,
  PickLocalFile, PickSaveFile
} from '@/bridge'
import {getTarget} from '@/utils/transient'
import {useSessionStore} from '@/stores/session'
import {promptForInput} from '@/utils/prompt'
import type {TabPane} from '@/stores/tab'
import {model} from '../../../wailsjs/go/models'

type FileEntry = model.FileEntry

const props = defineProps<{pane: TabPane}>()
const sessionStore = useSessionStore()
const message = useMessage()
const dialog = useDialog()

const connId = props.pane.id
const s = computed(() => sessionStore.sessionById(props.pane.sessionId || '') || null)
const t = getTarget(props.pane.sessionId || props.pane.id) || null

const host = computed(() => s.value?.host || t?.host || '')
const port = computed(() => Number(s.value?.port || t?.port || 21))
const user = computed(() => s.value?.username || t?.username || 'anonymous')
const password = computed(() => s.value?.password || t?.password || '')

const state = ref<'idle' | 'connecting' | 'connected' | 'error'>('idle')
const errText = ref('')
const pwd = ref('/')
const entries = ref<FileEntry[]>([])
const selected = ref('')
const loading = ref(false)

async function connect() {
  state.value = 'connecting'
  errText.value = ''
  try {
    await FtpConnect(connId, {
      host: host.value, port: port.value, username: user.value,
      password: password.value, timeoutSecs: 15
    })
    state.value = 'connected'
    pwd.value = await FtpPwd(connId)
    await refresh()
  } catch (e) {
    state.value = 'error'
    errText.value = String(e)
    message.error(String(e))
  }
}
async function refresh() {
  if (state.value !== 'connected') return
  loading.value = true
  try {
    entries.value = (await FtpList(connId, pwd.value)) || []
    selected.value = ''
  } catch (e) {
    message.error(String(e))
  } finally {
    loading.value = false
  }
}
async function enterDir(d: FileEntry) {
  try {
    await FtpCwd(connId, d.path)
    pwd.value = await FtpPwd(connId)
    await refresh()
  } catch (e) {
    message.error(String(e))
  }
}
async function goUp() {
  if (!pwd.value || pwd.value === '/') return
  const up = pwd.value.replace(/\/+$/, '').replace(/[^/]*$/, '') || '/'
  try {
    await FtpCwd(connId, up)
    pwd.value = await FtpPwd(connId)
    await refresh()
  } catch (e) {
    message.error(String(e))
  }
}
async function mkdir() {
  const name = await promptForInput({title: '新建文件夹', placeholder: '名称'})
  if (!name) return
  try {
    await FtpMkdir(connId, pwd.value === '/' ? '/' + name : pwd.value + '/' + name)
    await refresh()
  } catch (e) {
    message.error(String(e))
  }
}
const selectedEntry = computed(() => entries.value.find((x) => x.path === selected.value) || null)

async function download() {
  const e = selectedEntry.value
  if (!e || e.isDir) return
  const local = await PickSaveFile('保存到…', e.name)
  if (!local) return
  try {
    await FtpDownload(connId, e.path, local)
    message.success('下载完成')
  } catch (err) {
    message.error(String(err))
  }
}
async function upload() {
  const local = await PickLocalFile('选择上传文件')
  if (!local) return
  const name = local.split(/[\\/]/).pop() || 'file'
  try {
    await FtpUpload(connId, local, name)
    await refresh()
    message.success('上传完成')
  } catch (e) {
    message.error(String(e))
  }
}
function remove() {
  const e = selectedEntry.value
  if (!e) return
  dialog.warning({
    title: '删除',
    content: `删除 ${e.isDir ? '文件夹' : '文件'} ${e.name}?`,
    positiveText: '删除',
    negativeText: '取消',
    onPositiveClick: () =>
      FtpDelete(connId, e.path, e.isDir)
        .then(() => refresh())
        .catch((err: unknown) => message.error(String(err)))
  })
}
async function rename() {
  const e = selectedEntry.value
  if (!e) return
  const name = await promptForInput({title: '重命名', defaultValue: e.name})
  if (!name || name === e.name) return
  const to = pwd.value === '/' ? '/' + name : pwd.value + '/' + name
  try {
    await FtpRename(connId, e.path, to)
    await refresh()
  } catch (err) {
    message.error(String(err))
  }
}
function disconnect() {
  void FtpDisconnect(connId)
  state.value = 'idle'
  entries.value = []
}
onBeforeUnmount(() => {
  void FtpDisconnect(connId)
})
void connect()
</script>

<template>
  <div class="flex h-full w-full flex-col bg-panel text-text-main">
    <!-- 连接状态条 -->
    <div class="flex shrink-0 items-center gap-2 border-b border-line px-2 py-1 text-[11px]">
      <template v-if="state === 'connected'">
        <Wifi :size="12" class="text-success"/>
        <span class="truncate text-text-sub">{{ user }}@{{ host }}:{{ port }} — {{ pwd }}</span>
      </template>
      <template v-else-if="state === 'connecting'">
        <LoaderCircle :size="12" class="animate-spin text-warn"/>
        <span class="text-text-sub">连接 {{ host }}:{{ port }}…</span>
      </template>
      <template v-else>
        <WifiOff :size="12" class="text-danger"/>
        <span class="text-text-sub">{{ state === 'error' ? errText : '未连接' }}</span>
      </template>
      <button v-if="state !== 'connecting'" class="ml-auto text-text-dim hover:text-text-main" @click="state === 'connected' ? disconnect() : connect()">
        {{ state === 'connected' ? '断开' : '重连' }}
      </button>
    </div>

    <!-- 工具栏 -->
    <div v-if="state === 'connected'" class="flex shrink-0 items-center gap-1 border-b border-line px-1.5 py-1">
      <button class="icon-btn" title="上一级" :disabled="pwd === '/'" @click="goUp"><ArrowUp :size="12"/></button>
      <button class="icon-btn" title="刷新" @click="refresh"><RefreshCw :size="12"/></button>
      <span class="flex-1 truncate text-[11px] text-text-sub">{{ pwd }}</span>
      <button class="icon-btn" title="新建文件夹" @click="mkdir"><Plus :size="12"/></button>
      <button class="icon-btn" title="上传" @click="upload"><Upload :size="12"/></button>
      <button class="icon-btn" title="下载选中" :disabled="!selectedEntry || selectedEntry.isDir" @click="download"><Download :size="12"/></button>
      <button class="icon-btn" title="重命名选中" :disabled="!selectedEntry" @click="rename"><Pencil :size="12"/></button>
      <button class="icon-btn" title="删除选中" :disabled="!selectedEntry" @click="remove"><Trash2 :size="12"/></button>
    </div>

    <!-- 列表 -->
    <div class="min-h-0 flex-1 overflow-y-auto">
      <div
        v-for="e in entries"
        :key="e.path"
        class="flex cursor-pointer items-center gap-2 border-b border-line/40 px-3 py-1 text-[11px] transition hover:bg-white/5"
        :class="selected === e.path ? 'bg-primary/10' : ''"
        @click="selected = e.path"
        @dblclick="e.isDir && enterDir(e)"
      >
        <component :is="e.isDir ? Folder : File" :size="14" :class="e.isDir ? 'text-warn' : 'text-text-sub'"/>
        <span class="min-w-0 flex-1 truncate">{{ e.name }}</span>
        <span v-if="!e.isDir" class="shrink-0 text-text-dim">{{ e.size }} B</span>
        <span class="hidden w-40 shrink-0 text-text-dim sm:inline">{{ e.modified || '' }}</span>
        <span class="hidden w-16 shrink-0 text-text-dim md:inline">{{ e.permissions || '' }}</span>
        <button
          v-if="!e.isDir"
          class="shrink-0 text-text-dim opacity-0 transition group-hover:opacity-100 hover:!text-primary"
          :class="{ 'opacity-100': selected === e.path }"
          title="下载"
          @click.stop="selected = e.path; void download()"
        ><Download :size="12"/></button>
      </div>
      <div v-if="!entries.length && state === 'connected'" class="py-10 text-center text-xs text-text-dim">
        {{ loading ? '加载中…' : '空目录' }}
      </div>
      <div v-if="state !== 'connected' && state !== 'connecting'" class="py-10 text-center text-xs text-text-dim">
        FTP 会话 — 显示用户名/密码等从会话配置读取; 连接失败请检查主机与端口
      </div>
    </div>
  </div>
</template>

<style scoped>
.icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 20px;
  height: 20px;
  border-radius: 3px;
  color: var(--tl-text-sub);
  background: transparent;
  border: 0;
}
.icon-btn:hover:not(:disabled) {
  background: rgb(var(--tl-primary-rgb) / 0.15);
  color: var(--tl-primary);
}
.icon-btn:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}
</style>
