<script lang="ts" setup>
// 独立编辑窗口主体: 从 URL 取窗口名 → 经同一 App 服务读取上下文与远端文本;
// 跟踪未保存状态通知后端拦截关闭; 关闭确认后调用 ConfirmClose 由后端关闭本窗口。
import {onBeforeUnmount, onMounted, ref} from 'vue'
import {AlertTriangle} from 'lucide-vue-next'
import {NButton, useMessage} from 'naive-ui'
import {EVT, on} from '@/bridge'
import {ConfirmClose, Info, ReadFile, SaveFile, SetDirty, Settings} from '@/bridge/editorwin'
import type {EditorWindowInfo} from '@/bridge/editorwin'
import ModalFrame from '@/components/common/ModalFrame.vue'
import RemoteEditorView from './RemoteEditorView.vue'
import type {EditorIO} from './editorTypes'

const message = useMessage()
/** 当前编辑窗口名(后端生成并写入窗口 URL, 用于调用绑定与筛选关闭事件)。 */
const win = new URLSearchParams(window.location.search).get('win') || ''

const info = ref<EditorWindowInfo | null>(null)
const initError = ref('')
const ready = ref(false)
/** 当前是否有未保存修改(与编辑器视图同步, 用于关闭确认)。 */
const dirty = ref(false)
const showCloseConfirm = ref(false)
const closing = ref(false)
const viewRef = ref<{saveNow: (force?: boolean) => Promise<boolean>} | null>(null)

/** 数据通道: 连接与路径由后端按窗口名固定在窗口上下文, 这里只传读写参数。 */
const io: EditorIO = {
  read: (maxBytes) => ReadFile(win, maxBytes),
  save: (req) => SaveFile(win, req),
  settings: () => Settings()
}

/* ---- 窗口上下文 ---- */
async function init() {
  if (!win) {
    initError.value = '缺少编辑窗口标识'
    return
  }
  try {
    info.value = await Info(win)
    ready.value = true
  } catch (e) {
    initError.value = String(e)
  }
}

/* ---- 未保存状态与关闭流程 ---- */
function onDirtyChange(v: boolean) {
  dirty.value = v
  if (!win) return
  try {
    void SetDirty(win, v).catch(() => {
      /* 绑定异常时仍由后端关闭拦截兜底 */
    })
  } catch {
    /* 绑定异常时仍由后端关闭拦截兜底 */
  }
}

/** 真正关闭窗口: 通知后端放行关闭拦截并关闭本窗口。 */
async function forceClose() {
  closing.value = true
  try {
    await ConfirmClose(win)
  } catch (e) {
    closing.value = false
    message.error(`关闭窗口失败: ${String(e)}`)
  }
}

/** 后端拦截关闭后通知前端: 无修改直接关闭, 有修改弹出确认。 */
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
    await ConfirmClose(win)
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

let offClose: (() => void) | null = null

onMounted(() => {
  void init()
  // 关闭请求广播到所有窗口, 仅处理发给当前窗口的事件。
  offClose = on<{window?: string}>(EVT.editorCloseRequest, (p) => {
    if (p?.window && p.window !== win) return
    requestClose()
  })
})

onBeforeUnmount(() => {
  if (offClose) offClose()
})
</script>

<template>
  <div class="flex h-full w-full flex-col bg-panel text-text-main">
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

    <!-- 关闭确认: 有未保存修改时由主进程拦截后弹出 -->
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
