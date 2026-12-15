<script lang="ts" setup>
// 独立编辑窗口主体: 读取窗口上下文 → 经本机 RPC 适配编辑器数据通道;
// 跟踪未保存状态通知主进程拦截关闭, 并定时探测主窗口是否在线。
import {onBeforeUnmount, onMounted, ref} from 'vue'
import {AlertTriangle, WifiOff} from 'lucide-vue-next'
import {NButton, useMessage} from 'naive-ui'
import {EVT, on} from '@/bridge'
import {ConfirmClose, Info, Ping, Quit, ReadFile, SaveFile, SetDirty, Settings} from '@/bridge/editorwin'
import type {EditorWindowInfo} from '@/bridge/editorwin'
import ModalFrame from '@/components/common/ModalFrame.vue'
import RemoteEditorView from './RemoteEditorView.vue'
import type {EditorIO} from './editorTypes'

const message = useMessage()

const info = ref<EditorWindowInfo | null>(null)
const initError = ref('')
const ready = ref(false)
/** 当前是否有未保存修改(与编辑器视图同步, 用于关闭确认)。 */
const dirty = ref(false)
/** 主窗口 RPC 不可达(主程序已关闭/失联), 此时无法读取或保存。 */
const mainOffline = ref(false)
const showCloseConfirm = ref(false)
const closing = ref(false)
const viewRef = ref<{saveNow: (force?: boolean) => Promise<boolean>} | null>(null)

/** 数据通道: 连接与路径由主进程固定在窗口上下文, 这里只传读写参数。 */
const io: EditorIO = {
  read: (maxBytes) => ReadFile(maxBytes),
  save: (req) => SaveFile(req),
  settings: () => Settings()
}

/* ---- 窗口上下文 ---- */
async function init() {
  try {
    info.value = await Info()
    ready.value = true
  } catch (e) {
    initError.value = String(e)
  }
}

/* ---- 未保存状态与关闭流程 ---- */
function onDirtyChange(v: boolean) {
  dirty.value = v
  try {
    void SetDirty(v)
  } catch {
    /* 绑定异常时仍由主进程关闭拦截兜底 */
  }
}

/** 真正关闭窗口: 先放行 OnBeforeClose 拦截再退出。 */
async function forceClose() {
  closing.value = true
  try {
    await ConfirmClose()
    await Quit()
  } catch (e) {
    closing.value = false
    message.error(`关闭窗口失败: ${String(e)}`)
  }
}

/** 主进程拦截关闭后通知前端: 无修改直接关闭, 有修改弹出确认。 */
function requestClose() {
  if (!dirty.value) {
    void forceClose()
    return
  }
  showCloseConfirm.value = true
}

async function saveAndClose() {
  if (closing.value) return
  const v = viewRef.value
  if (!v) {
    showCloseConfirm.value = false
    void forceClose()
    return
  }
  closing.value = true
  try {
    const ok = await v.saveNow(false)
    if (!ok) {
      // 保存失败会设置错误/冲突状态, 关闭确认框让用户查看冲突条或错误提示
      showCloseConfirm.value = false
      message.warning('文件尚未保存成功(可能存在远端冲突或连接异常), 请处理后重试关闭')
      return
    }
    showCloseConfirm.value = false
    await ConfirmClose()
    await Quit()
  } catch (e) {
    message.error(`保存并关闭失败: ${String(e)}`)
  } finally {
    closing.value = false
  }
}

function discardAndClose() {
  showCloseConfirm.value = false
  void forceClose()
}

/* ---- 主窗口在线探测 ---- */
let pingTimer: ReturnType<typeof setInterval> | null = null
let offClose: (() => void) | null = null

async function pingOnce() {
  try {
    const ok = await Ping()
    mainOffline.value = !ok
  } catch {
    mainOffline.value = true
  }
}

onMounted(() => {
  void init()
  offClose = on(EVT.editorCloseRequest, () => requestClose())
  void pingOnce()
  pingTimer = setInterval(() => void pingOnce(), 5000)
})

onBeforeUnmount(() => {
  if (pingTimer) clearInterval(pingTimer)
  if (offClose) offClose()
})
</script>

<template>
  <div class="flex h-full w-full flex-col bg-panel text-text-main">
    <!-- 主窗口失联提示: 此时无法读取/保存远端文件 -->
    <div
      v-if="mainOffline"
      class="flex shrink-0 items-center gap-2 border-b border-danger/40 bg-danger/10 px-2 py-1 text-[11px] text-danger"
    >
      <WifiOff :size="12" class="shrink-0"/>
      <span class="min-w-0 flex-1">主窗口已关闭或失联, 当前无法保存远端文件; 请勿关闭本窗口, 重新打开主程序后再试</span>
    </div>

    <!-- 初始化失败提示 -->
    <div
      v-if="initError"
      class="flex shrink-0 items-start gap-2 border-b border-danger/40 bg-danger/10 px-2 py-1 text-[11px] text-danger"
    >
      <AlertTriangle :size="12" class="mt-0.5 shrink-0"/>
      <span class="min-w-0 flex-1">初始化编辑窗口失败: {{ initError }}</span>
    </div>

    <div class="min-h-0 flex-1 overflow-hidden">
      <RemoteEditorView
        v-if="ready && info"
        ref="viewRef"
        :conn-id="info.connId"
        :remote-path="info.remotePath"
        :io="io"
        @dirty-change="onDirtyChange"
      />
      <div v-else-if="!initError" class="flex h-full items-center justify-center text-[11px] text-text-dim">
        正在初始化编辑窗口…
      </div>
    </div>

    <!-- 关闭确认: 有未保存修改时由 OnBeforeClose 拦截后弹出 -->
    <ModalFrame
      :show="showCloseConfirm"
      title="关闭编辑窗口"
      :width="420"
      @update:show="(v: boolean) => { if (!v && !closing) showCloseConfirm = false }"
    >
      <div class="space-y-2 text-xs leading-5">
        <div class="text-text-main">当前文件有未保存的修改, 关闭前要保存到远端吗?</div>
        <div class="min-w-0 break-all text-[11px] text-text-dim">{{ info?.remotePath }}</div>
      </div>
      <template #footer>
        <n-button size="small" :disabled="closing" @click="showCloseConfirm = false">取消</n-button>
        <n-button size="small" type="error" secondary :disabled="closing" @click="discardAndClose">放弃修改并关闭</n-button>
        <n-button size="small" type="primary" :loading="closing" :disabled="closing" @click="saveAndClose">保存并关闭</n-button>
      </template>
    </ModalFrame>
  </div>
</template>
