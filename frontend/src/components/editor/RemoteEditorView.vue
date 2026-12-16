<script lang="ts" setup>
// 远程文本编辑器视图: 加载远端文本 → CodeMirror 编辑 → 防抖自动保存 / Ctrl+S。
// 数据通道由 io 注入(独立编辑窗口经编辑器绑定适配), 组件本身不依赖主窗口标签/Store。
// 保存前比对远端 mtime+size 基线, 冲突时暂停自动保存并给出覆盖/重新加载/取消。
import {computed, onBeforeUnmount, onMounted, reactive, ref, watch} from 'vue'
import {AlignLeft, AlertTriangle, Highlighter, Loader2, Minus, Plus, RefreshCw, Save, WrapText} from 'lucide-vue-next'
import {useDialog, useMessage} from 'naive-ui'
import {model} from '@/bridge/models'
import {isSessionClosedError} from '@/utils/sshErrors'
import {formatBytes} from '@/utils/textFile'
import {normalizeErrorReason, showOpError} from '@/utils/opError'
import {LANG_LABELS, languageIdForFile, type LangId} from '@/utils/editorLang'
import {formatContent} from '@/utils/editorFormat'
import CodeMirrorEditor from './CodeMirrorEditor.vue'
import type {EditorIO} from './editorTypes'

const props = defineProps<{
  /** 远端连接 id(独立窗口内仅用于展示/错误判定, 读写由 io 决定)。 */
  connId: string
  remotePath: string
  /** 数据通道(读取/保存/设置)。 */
  io: EditorIO
}>()

const emit = defineEmits<{
  /** 未保存修改状态变化(独立窗口用于 SetDirty 拦截关闭)。 */
  dirtyChange: [dirty: boolean]
}>()

const message = useMessage()
const dialog = useDialog()

const fileName = computed(() => props.remotePath.split('/').pop() || props.remotePath)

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
    const s = await props.io.settings()
    if (typeof s.sftpEditorAutoSave === 'boolean') autoSave.value = s.sftpEditorAutoSave
    if (s.sftpEditorAutoSaveMs) autoSaveMs.value = clamp(Number(s.sftpEditorAutoSaveMs), 500, 5000)
    if (s.sftpEditorMaxBytes) editorMaxBytes.value = clamp(Number(s.sftpEditorMaxBytes), 1 << 20, 20 << 20)
  } catch {
    /* 读取失败时使用内置默认值 */
  }
}

/* ---- 编辑器工具: 自动换行 / 语法高亮 / 语言 / 格式化 / 字号 / 跳转行 ---- */
const editorRef = ref<InstanceType<typeof CodeMirrorEditor> | null>(null)
function readPref(key: string, def: boolean): boolean {
  try {
    const v = localStorage.getItem('tl.editor.' + key)
    return v === null ? def : v === '1'
  } catch { return def }
}
function writePref(key: string, v: boolean) {
  try { localStorage.setItem('tl.editor.' + key, v ? '1' : '0') } catch { /* ignore */ }
}
const wrap = ref(readPref('wrap', true))
const highlight = ref(readPref('highlight', true))
const fontSize = ref(Number(localStorage.getItem('tl.editor.fontSize')) || 12)
const languageOverride = ref<LangId | ''>('')
const gotoLine = ref('')
const langId = computed<LangId>(() => {
  if (languageOverride.value) return languageOverride.value
  // 超过 1MB 关闭语法高亮, 避免大文件解析卡顿。
  return content.value.length > 1024 * 1024 ? 'text' : languageIdForFile(fileName.value)
})
const langOptions = Object.keys(LANG_LABELS) as LangId[]
watch(wrap, (v) => writePref('wrap', v))
watch(highlight, (v) => writePref('highlight', v))
watch(fontSize, (v) => {
  const n = clamp(v, 10, 24)
  if (n !== v) fontSize.value = n
  try { localStorage.setItem('tl.editor.fontSize', String(n)) } catch { /* ignore */ }
})
function formatNow() {
  if (!loaded.value) return
  const res = formatContent(content.value, langId.value)
  if (!res.ok) {
    message.warning(res.error || '当前内容无法格式化')
    return
  }
  if (res.text === content.value) {
    message.info('内容已是格式化状态')
    return
  }
  content.value = res.text
  onChange(res.text)
  message.success('已格式化')
}
function doGotoLine() {
  const n = Number(gotoLine.value)
  if (!Number.isFinite(n) || n < 1) return
  editorRef.value?.goToLine(n)
  gotoLine.value = ''
}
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

/* ---- 加载 ---- */
async function load() {
  if (!props.connId) {
    loadError.value = '连接尚未就绪, 请稍后重试'
    return
  }
  loading.value = true
  loadError.value = ''
  conflict.value = null
  try {
    const f = await props.io.read(editorMaxBytes.value)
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
  } catch (e) {
    loadError.value = normalizeErrorReason(e)
    loaded.value = false
    if (isSessionClosedError(e)) {
      message.warning('SSH 连接已断开, 请在主窗口重新连接后重试(打开文件)…')
    }
  } finally {
    loading.value = false
  }
}

/* ---- 保存 ---- */
let timer: ReturnType<typeof setTimeout> | null = null
/** 正在进行的保存 Promise(用于"保存并关闭"等待与补存)。 */
let savingPromise: Promise<boolean> | null = null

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

/** 保存入口: 串行化, 保存期间又有修改时结束后自动再保存一次; 返回是否成功落盘。 */
function save(force: boolean): Promise<boolean> {
  if (savingPromise) {
    return savingPromise.then((ok) => (force || dirty.value ? save(force) : ok))
  }
  clearTimer()
  const p = doSave(force)
  savingPromise = p
  void p.finally(() => {
    if (savingPromise === p) savingPromise = null
  })
  return p
}

async function doSave(force: boolean): Promise<boolean> {
  if (!props.connId || !loaded.value) return false
  const snapshot = content.value
  saving.value = true
  saveState.value = 'saving'
  saveError.value = ''
  let ok = false
  try {
    const res = await props.io.save(new model.SftpSaveRequest({
      connId: props.connId,
      remotePath: props.remotePath,
      content: snapshot,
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
      return false
    }
    baseline.modified = res.modified || ''
    baseline.size = res.size
    meta.size = res.size
    // 保存期间若又有输入, 保持 dirty 以便补存/自动保存
    dirty.value = content.value !== snapshot
    saveState.value = 'saved'
    lastSaved.value = new Date().toLocaleTimeString()
    ok = true
    if (res.message) message.warning(res.message)
  } catch (e) {
    saveState.value = 'error'
    saveError.value = normalizeErrorReason(e)
    if (isSessionClosedError(e)) {
      message.warning('SSH 连接已断开, 请在主窗口重新连接后重试(保存)…')
    } else {
      showOpError('保存失败', e, {target: props.remotePath})
    }
  } finally {
    saving.value = false
    if (dirty.value && !conflict.value) scheduleAutoSave()
  }
  return ok
}

function onChange(v: string) {
  content.value = v
  dirty.value = true
  if (saveState.value !== 'conflict') saveState.value = 'idle'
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

/** 未保存状态同步给外层(独立窗口据此 SetDirty 拦截关闭)。 */
watch(dirty, (v) => emit('dirtyChange', v))

onMounted(async () => {
  await loadSettings()
  await load()
})

onBeforeUnmount(() => {
  clearTimer()
})

defineExpose({
  /** 保存并返回是否成功(供独立窗口关闭确认流程使用)。 */
  saveNow: (force = false) => save(force)
})
</script>

<template>
  <div class="flex h-full w-full flex-col bg-panel text-text-main">
    <!-- 工具条: 路径 + 保存/重新加载 -->
    <div class="flex shrink-0 items-center gap-1 border-b border-line px-1.5 py-1">
      <button
        class="flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] disabled:opacity-40"
        :class="wrap ? 'text-primary bg-primary/10' : 'text-text-sub hover:bg-white/10 hover:text-text-main'"
        title="逻辑换行(超长行折行显示, 行号保持对应)"
        @click="wrap = !wrap"
      >
        <WrapText :size="12"/><span>换行</span>
      </button>
      <button
        class="flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] disabled:opacity-40"
        :class="highlight ? 'text-primary bg-primary/10' : 'text-text-sub hover:bg-white/10 hover:text-text-main'"
        title="语法高亮开关"
        @click="highlight = !highlight"
      >
        <Highlighter :size="12"/>
      </button>
      <select
        class="h-6 rounded border border-line bg-canvas px-1 text-[11px] text-text-sub outline-none"
        :value="languageOverride || langId"
        title="语法语言"
        @change="languageOverride = ($event.target as HTMLSelectElement).value as LangId"
      >
        <option v-for="l in langOptions" :key="l" :value="l">{{ LANG_LABELS[l] }}</option>
      </select>
      <button
        class="flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] text-text-sub hover:bg-white/10 hover:text-text-main disabled:opacity-40"
        title="格式化当前内容"
        :disabled="!loaded || langId === 'text' || langId === 'markdown'"
        @click="formatNow"
      >
        <AlignLeft :size="12"/><span>格式化</span>
      </button>
      <button class="rounded px-1 text-[11px] text-text-sub hover:bg-white/10" title="减小字号" @click="fontSize--">
        <Minus :size="11"/>
      </button>
      <span class="text-[10px] text-text-dim">{{ fontSize }}px</span>
      <button class="rounded px-1 text-[11px] text-text-sub hover:bg-white/10" title="增大字号" @click="fontSize++">
        <Plus :size="11"/>
      </button>
      <input
        v-model="gotoLine"
        class="h-6 w-12 rounded border border-line bg-canvas px-1 text-[11px] text-text-main outline-none placeholder:text-text-dim"
        placeholder="行号"
        title="输入行号回车跳转"
        @keydown.enter="doGotoLine"
      >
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
        ref="editorRef"
        :model-value="content"
        :language="langId"
        :wrap="wrap"
        :highlight="highlight"
        :font-size="fontSize"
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
