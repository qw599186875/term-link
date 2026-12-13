<script lang="ts" setup>
// 内置远程文件编辑器标签页: 加载远端文本 → CodeMirror 编辑 → 防抖自动保存 / Ctrl+S。
// 保存前比对远端 mtime+size 基线, 冲突时暂停自动保存并给出覆盖/重新加载/取消。
import {computed, onBeforeUnmount, onMounted, reactive, ref} from 'vue'
import {AlertTriangle, Loader2, RefreshCw, Save} from 'lucide-vue-next'
import {useDialog, useMessage} from 'naive-ui'
import {model} from '../../../wailsjs/go/models'
import {GetSettings, SftpReadTextFile, SftpSaveTextFile} from '@/bridge'
import {useTabStore} from '@/stores/tab'
import type {TabPane} from '@/stores/tab'
import {isSessionClosedError, requestSshReconnect} from '@/utils/sshErrors'
import {formatBytes} from '@/utils/textFile'
import {LANG_LABELS, languageIdForFile, type LangId} from '@/utils/editorLang'
import CodeMirrorEditor from './CodeMirrorEditor.vue'

const props = defineProps<{pane: TabPane}>()
const tabStore = useTabStore()
const message = useMessage()
const dialog = useDialog()

const connId = computed(() => props.pane.connectionId || '')
const remotePath = computed(() => props.pane.filePath || '')
const fileName = computed(() => remotePath.value.split('/').pop() || remotePath.value)

const content = ref('')
/** 远端基线: 保存时用于冲突检测。 */
const baseline = reactive({modified: '', size: 0})
const meta = reactive({bom: false, crlf: false, size: 0, permissions: '', maxBytes: 5 * 1024 * 1024})

const loading = ref(false)
const loaded = ref(false)
const loadError = ref('')
const saving = ref(false)
const dirty = ref(false)
const saveState = ref<'idle' | 'saving' | 'saved' | 'error' | 'conflict'>('idle')
const saveError = ref('')
const lastSaved = ref('')
const conflict = ref<{modified: string; size: number; message: string} | null>(null)

/* ---- 设置(自动保存/延迟/大小上限), 打开时读取一次 ---- */
const autoSave = ref(true)
const autoSaveMs = ref(1200)
const editorMaxBytes = ref(5 * 1024 * 1024)

function clamp(n: number, min: number, max: number): number {
  return Math.max(min, Math.min(max, n))
}

async function loadSettings() {
  try {
    const s = await GetSettings()
    if (typeof s.sftpEditorAutoSave === 'boolean') autoSave.value = s.sftpEditorAutoSave
    if (s.sftpEditorAutoSaveMs) autoSaveMs.value = clamp(Number(s.sftpEditorAutoSaveMs), 500, 5000)
    if (s.sftpEditorMaxBytes) editorMaxBytes.value = clamp(Number(s.sftpEditorMaxBytes), 1 << 20, 20 << 20)
  } catch {
    /* 读取失败时使用内置默认值 */
  }
}

/* ---- 语言与状态栏 ---- */
/** 超过 1MB 关闭语法高亮, 避免大文件解析卡顿。 */
const langId = computed<LangId>(() =>
  content.value.length > 1024 * 1024 ? 'text' : languageIdForFile(fileName.value)
)
const lineCount = computed(() => (content.value ? content.value.split('\n').length : 0))
const stateText = computed(() => {
  if (loading.value) return '加载中…'
  if (saving.value || saveState.value === 'saving') return '保存中…'
  if (conflict.value) return '冲突: 远端已变更'
  if (saveState.value === 'error') return '保存失败'
  if (dirty.value) return '未保存'
  if (saveState.value === 'saved') return lastSaved.value ? `已保存 ${lastSaved.value}` : '已保存'
  return loaded.value ? '已同步' : '未加载'
})
const stateClass = computed(() => {
  if (conflict.value || saveState.value === 'error') return 'text-danger'
  if (dirty.value) return 'text-warn'
  if (saveState.value === 'saving') return 'text-accent'
  return 'text-text-dim'
})

function reconnect(action: string) {
  requestSshReconnect({sessionId: props.pane.sessionId || '', connId: connId.value, action})
}

/* ---- 加载 ---- */
async function load() {
  if (!connId.value) {
    loadError.value = '连接尚未就绪, 请稍后重试'
    return
  }
  loading.value = true
  loadError.value = ''
  conflict.value = null
  try {
    const f = await SftpReadTextFile(connId.value, remotePath.value, editorMaxBytes.value)
    content.value = f.content
    meta.size = f.size
    meta.bom = f.bom
    meta.crlf = f.crlf
    meta.permissions = f.permissions
    meta.maxBytes = f.maxBytes || editorMaxBytes.value
    baseline.modified = f.modified
    baseline.size = f.size
    dirty.value = false
    saveState.value = 'idle'
    saveError.value = ''
    loaded.value = true
    tabStore.patchPane(props.pane.id, {dirty: false})
  } catch (e) {
    loadError.value = String(e)
    loaded.value = false
    if (isSessionClosedError(e)) {
      message.warning('SSH 连接已断开, 正在尝试自动重连(打开文件)…')
      reconnect('打开文件')
    }
  } finally {
    loading.value = false
  }
}

/* ---- 保存 ---- */
let timer: ReturnType<typeof setTimeout> | null = null
/** 保存过程中又有修改时, 结束后补一次保存。 */
let pending = false

function clearTimer() {
  if (timer) {
    clearTimeout(timer)
    timer = null
  }
}

function scheduleAutoSave() {
  clearTimer()
  if (!autoSave.value || conflict.value || saving.value || !loaded.value) return
  timer = setTimeout(() => {
    timer = null
    void save(false)
  }, autoSaveMs.value)
}

async function save(force: boolean) {
  if (saving.value) {
    pending = true
    return
  }
  clearTimer()
  if (!connId.value || !loaded.value) return
  saving.value = true
  saveState.value = 'saving'
  saveError.value = ''
  try {
    const res = await SftpSaveTextFile(new model.SftpSaveRequest({
      connId: connId.value,
      remotePath: remotePath.value,
      content: content.value,
      expectedModified: baseline.modified,
      expectedSize: baseline.size,
      bom: meta.bom,
      crlf: meta.crlf,
      force
    }))
    if (res.conflict) {
      conflict.value = {
        modified: res.modified || '',
        size: res.size || 0,
        message: res.message || '远端文件已被修改'
      }
      saveState.value = 'conflict'
      return
    }
    baseline.modified = res.modified || ''
    baseline.size = res.size
    meta.size = res.size
    dirty.value = false
    saveState.value = 'saved'
    lastSaved.value = new Date().toLocaleTimeString()
    tabStore.patchPane(props.pane.id, {dirty: false})
    if (res.message) message.warning(res.message)
  } catch (e) {
    saveState.value = 'error'
    saveError.value = String(e)
    if (isSessionClosedError(e)) {
      message.warning('SSH 连接已断开, 正在尝试自动重连(保存)…')
      reconnect('保存文件')
    } else {
      message.error(`保存失败: ${String(e)}`)
    }
  } finally {
    saving.value = false
    if (pending) {
      pending = false
      void save(false)
    } else if (dirty.value && !conflict.value) {
      scheduleAutoSave()
    }
  }
}

function onChange(v: string) {
  content.value = v
  dirty.value = true
  if (saveState.value !== 'conflict') saveState.value = 'idle'
  tabStore.patchPane(props.pane.id, {dirty: true})
  scheduleAutoSave()
}

/* ---- 冲突/重新加载 ---- */
function overwriteRemote() {
  conflict.value = null
  void save(true)
}

function reloadAfterConflict() {
  conflict.value = null
  void reload()
}

function cancelConflict() {
  conflict.value = null
  saveState.value = 'idle'
}

/** 重新加载: 有未保存修改时二次确认, 避免误丢本地编辑。 */
function reload() {
  if (!dirty.value) {
    void load()
    return
  }
  dialog.warning({
    title: '重新加载',
    content: '将丢弃当前未保存的修改并从远端重新读取, 确定继续?',
    positiveText: '重新加载',
    negativeText: '取消',
    onPositiveClick: () => void load()
  })
}

onMounted(async () => {
  await loadSettings()
  await load()
})

onBeforeUnmount(() => {
  clearTimer()
})
</script>

<template>
  <div class="flex h-full w-full flex-col bg-panel text-text-main">
    <!-- 工具条: 路径 + 保存/重新加载 -->
    <div class="flex shrink-0 items-center gap-1 border-b border-line px-1.5 py-1">
      <span class="min-w-0 flex-1 truncate text-[11px] text-text-sub" :title="remotePath">{{ remotePath }}</span>
      <button
        class="flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] text-text-sub hover:bg-white/10 hover:text-text-main disabled:opacity-40"
        title="保存 (Ctrl+S)"
        :disabled="!loaded || saving"
        @click="save(false)"
      >
        <Loader2 v-if="saving" :size="12" class="animate-spin"/>
        <Save v-else :size="12"/>
        <span>保存</span>
      </button>
      <button
        class="flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] text-text-sub hover:bg-white/10 hover:text-text-main disabled:opacity-40"
        title="从远端重新读取"
        :disabled="loading"
        @click="reload"
      >
        <RefreshCw :size="12"/>
        <span>重新加载</span>
      </button>
    </div>

    <!-- 冲突条 -->
    <div
      v-if="conflict"
      class="flex shrink-0 flex-wrap items-center gap-2 border-b border-warn/40 bg-warn/10 px-2 py-1 text-[11px] text-warn"
    >
      <AlertTriangle :size="12" class="shrink-0"/>
      <span class="min-w-0 flex-1">
        {{ conflict.message }}
        <span class="text-[10px] text-text-dim">
          (远端 {{ conflict.modified || '未知' }} / {{ formatBytes(conflict.size) }})
        </span>
      </span>
      <button class="rounded px-1.5 py-0.5 text-danger hover:bg-white/10" @click="overwriteRemote">覆盖远端</button>
      <button class="rounded px-1.5 py-0.5 text-text-main hover:bg-white/10" @click="reloadAfterConflict">重新加载</button>
      <button class="rounded px-1.5 py-0.5 text-text-sub hover:bg-white/10" @click="cancelConflict">取消</button>
    </div>

    <!-- 加载失败条 -->
    <div
      v-if="loadError"
      class="flex shrink-0 items-start gap-2 border-b border-danger/40 bg-danger/10 px-2 py-1 text-[11px] text-danger"
    >
      <AlertTriangle :size="12" class="mt-0.5 shrink-0"/>
      <span class="min-w-0 flex-1">{{ loadError }}</span>
      <button class="shrink-0 rounded px-1.5 py-0.5 hover:bg-white/10" @click="load">重试</button>
    </div>

    <!-- 编辑区 -->
    <div class="relative min-h-0 flex-1 overflow-hidden">
      <div v-if="loading" class="absolute inset-0 z-10 flex items-center justify-center gap-2 bg-panel text-[11px] text-text-dim">
        <Loader2 :size="14" class="animate-spin"/>
        <span>正在读取远端文件…</span>
      </div>
      <CodeMirrorEditor
        v-if="loaded"
        :model-value="content"
        :language="langId"
        @change="onChange"
        @save="save(false)"
      />
      <div v-else-if="!loadError" class="flex h-full items-center justify-center text-[11px] text-text-dim">未加载</div>
    </div>

    <!-- 状态栏 -->
    <div class="flex h-[20px] shrink-0 items-center gap-2 overflow-hidden border-t border-line/60 px-2 text-[10px] text-text-dim">
      <span class="shrink-0">{{ LANG_LABELS[langId] }}</span>
      <span class="shrink-0">行 {{ lineCount }}</span>
      <span class="shrink-0">{{ formatBytes(meta.size) }}</span>
      <span class="shrink-0">{{ meta.crlf ? 'CRLF' : 'LF' }}</span>
      <span v-if="meta.bom" class="shrink-0">BOM</span>
      <span v-if="meta.permissions" class="shrink-0" :title="'权限'">{{ meta.permissions }}</span>
      <span v-if="baseline.modified" class="min-w-0 truncate" :title="'远端修改时间'">mtime {{ baseline.modified }}</span>
      <span class="ml-auto shrink-0" :class="stateClass" :title="saveError || stateText">{{ stateText }}</span>
    </div>
  </div>
</template>
