<script lang="ts" setup>
/**
 * 检查更新弹窗(可拖动)。
 * 更新源优先 Gitee、备源 GitHub; 只展示版本与更新说明,
 * 下载安装包、运行安装程序、打开发布页等关键操作均先二次确认。
 */
import {computed, onBeforeUnmount, onMounted, reactive, ref, watch} from 'vue'
import {NButton, NModal, NProgress, NSpin, useDialog, useMessage} from 'naive-ui'
import {
  CheckUpdate,
  DownloadUpdate,
  OpenExternalURL,
  RunUpdateInstaller,
  onUpdateProgress
} from '@/bridge'
import type {updater} from '@/bridge/models'

const props = defineProps<{show: boolean}>()
const emit = defineEmits<{'update:show': [v: boolean]}>()

const dialog = useDialog()
const message = useMessage()

const drag = reactive({x: 0, y: 0, active: false, sx: 0, sy: 0})
const checking = ref(false)
const info = ref<updater.Info | null>(null)
const errorMsg = ref('')

const downloading = ref(false)
const downloadedPath = ref('')
const downloadPercent = ref(0)
const downloadBytes = ref(0)
const downloadTotal = ref(0)

const GITEE_RELEASES = 'https://gitee.com/juede/term-link/releases'
const GITHUB_RELEASES = 'https://github.com/qw599186875/term-link/releases'

let offProgress: (() => void) | null = null

/** 当前更新源显示名。 */
const sourceLabel = computed(() => {
  if (info.value?.source === 'gitee') return 'Gitee'
  if (info.value?.source === 'github') return 'GitHub'
  return '更新源'
})

/** 是否提供可直接下载运行的 Windows 安装包(.exe)。 */
const canAutoInstall = computed(() => {
  const i = info.value
  if (!i?.downloadUrl) return false
  const name = (i.assetName || i.downloadUrl.split('?')[0]).toLowerCase()
  return name.endsWith('.exe')
})

/** 发布页地址: 优先后端返回值, 兜底 Gitee 发布页。 */
const releaseUrl = computed(() => info.value?.releaseUrl || GITEE_RELEASES)

/** 重置下载状态。 */
function resetDownload() {
  downloading.value = false
  downloadedPath.value = ''
  downloadPercent.value = 0
  downloadBytes.value = 0
  downloadTotal.value = 0
}

/** 调用后端检查更新。 */
async function runCheck() {
  if (checking.value) return
  checking.value = true
  errorMsg.value = ''
  info.value = null
  resetDownload()
  try {
    const r = await CheckUpdate()
    if (r) info.value = r
    else errorMsg.value = '未获取到版本信息'
  } catch (e) {
    errorMsg.value = String(e)
  } finally {
    checking.value = false
  }
}

/** 二次确认后在系统浏览器打开发布页。 */
function openRelease() {
  const url = releaseUrl.value
  dialog.warning({
    title: '打开发布页',
    content: `将在系统浏览器打开 TermLink 发布页:\n${url}`,
    positiveText: '打开',
    negativeText: '取消',
    onPositiveClick: () => {
      void OpenExternalURL(url)
    }
  })
}

/** 二次确认后开始下载安装包(应用内下载, 推送进度)。 */
function startDownload() {
  const i = info.value
  if (!i?.downloadUrl || downloading.value) return
  dialog.warning({
    title: '下载更新包',
    content: `将从 ${sourceLabel.value} 下载 ${i.assetName || '更新包'}(版本 ${i.latest})。\n下载完成后由你确认是否运行安装程序。确定继续?`,
    positiveText: '开始下载',
    negativeText: '取消',
    onPositiveClick: () => {
      void doDownload()
    }
  })
}

/** 执行下载并更新进度。 */
async function doDownload() {
  const i = info.value
  if (!i?.downloadUrl) return
  resetDownload()
  downloading.value = true
  try {
    const path = await DownloadUpdate(i.downloadUrl, i.assetName || 'TermLink-update.exe')
    downloadedPath.value = path
    downloadPercent.value = 100
    message.success('更新包下载完成，可以运行安装程序')
  } catch (e) {
    resetDownload()
    message.error(`下载更新包失败: ${String(e)}`)
  } finally {
    downloading.value = false
  }
}

/** 二次确认后启动安装程序, 后端会在稍后自动退出当前应用。 */
function installUpdate() {
  const path = downloadedPath.value
  if (!path) return
  dialog.warning({
    title: '运行安装程序',
    content: `即将启动安装程序并退出当前 TermLink。\n安装包: ${path}\n安装完成后从开始菜单或桌面重新打开即可。确定继续?`,
    positiveText: '启动安装并退出',
    negativeText: '取消',
    onPositiveClick: async () => {
      try {
        await RunUpdateInstaller(path)
        message.success('安装程序即将启动，应用将自动退出')
        emit('update:show', false)
      } catch (e) {
        message.error(String(e))
      }
    }
  })
}

/** 格式化发布时间。 */
function formatDate(raw: string): string {
  if (!raw) return ''
  const d = new Date(raw)
  if (Number.isNaN(d.getTime())) return raw
  return d.toLocaleString('zh-CN', {hour12: false})
}

/** 格式化字节大小。 */
function formatBytes(n: number): string {
  if (n <= 0) return ''
  if (n >= 1048576) return `${(n / 1048576).toFixed(1)} MB`
  return `${Math.max(1, Math.round(n / 1024))} KB`
}

/** 根据是否正在下载输出进度条提示文字。 */
const progressText = computed(() => {
  const total = downloadTotal.value
  const got = formatBytes(downloadBytes.value)
  if (total > 0) return `${got} / ${formatBytes(total)} · ${downloadPercent.value}%`
  return `${got}${got ? ' · ' : ''}下载中…`
})

watch(
  () => props.show,
  (v) => {
    if (!v) return
    drag.x = 0
    drag.y = 0
    void runCheck()
  }
)

onMounted(() => {
  offProgress = onUpdateProgress((p) => {
    if (!downloading.value) return
    downloadBytes.value = p.downloaded
    downloadTotal.value = p.total
    downloadPercent.value = Math.max(0, Math.min(100, p.percent))
  })
})

onBeforeUnmount(() => {
  if (offProgress) {
    offProgress()
    offProgress = null
  }
})

function startDrag(e: MouseEvent) {
  drag.active = true
  drag.sx = e.clientX - drag.x
  drag.sy = e.clientY - drag.y
  window.addEventListener('mousemove', onDrag)
  window.addEventListener('mouseup', endDrag)
}
function onDrag(e: MouseEvent) {
  if (!drag.active) return
  drag.x = e.clientX - drag.sx
  drag.y = e.clientY - drag.sy
}
function endDrag() {
  drag.active = false
  window.removeEventListener('mousemove', onDrag)
  window.removeEventListener('mouseup', endDrag)
}
</script>

<template>
  <n-modal
    :show="props.show"
    :mask-closable="false"
    :auto-focus="false"
    @update:show="(v: boolean) => { if (!v && downloading) return; emit('update:show', v) }"
  >
    <div
      class="flex w-[480px] flex-col overflow-hidden rounded-lg border border-line bg-panel shadow-2xl shadow-black/50"
      :style="{transform: `translate(${drag.x}px, ${drag.y}px)`}"
    >
      <div
        class="flex h-9 shrink-0 cursor-move items-center gap-2 border-b border-line bg-raised px-3 select-none"
        @mousedown="startDrag"
      >
        <span class="text-[13px] font-semibold text-text-main">检查更新</span>
        <span class="text-[11px] text-text-dim">优先 Gitee</span>
        <button
          class="ml-auto text-text-dim hover:text-text-main disabled:cursor-not-allowed disabled:opacity-40"
          :disabled="downloading"
          @click="emit('update:show', false)"
        >✕</button>
      </div>

      <div class="min-h-[132px] space-y-3 p-4">
        <!-- 检查中 -->
        <div v-if="checking" class="flex items-center gap-2 py-6 text-[12px] text-text-sub">
          <n-spin :size="16"/>
          <span>正在检查更新…</span>
        </div>

        <!-- 检查失败 -->
        <div v-else-if="errorMsg" class="space-y-2">
          <div class="text-[13px] font-semibold text-text-main">检查更新失败</div>
          <div class="text-[12px] leading-5 text-text-sub break-all">{{ errorMsg }}</div>
          <div class="text-[11px] text-text-dim">请检查网络后重试，或手动打开发布页查看最新版本。</div>
        </div>

        <!-- 检查结果 -->
        <template v-else-if="info">
          <div class="flex items-start justify-between gap-3">
            <div>
              <div class="text-[15px] font-semibold text-text-main">
                {{ info.hasUpdate ? `发现新版本 v${info.latest}` : '当前已是最新版本' }}
              </div>
              <div class="mt-1 text-[11px] text-text-dim">
                当前版本 {{ info.current }} · 最新版本 {{ info.latest }} · 来源 {{ sourceLabel }}
                <template v-if="info.publishedAt"> · 发布于 {{ formatDate(info.publishedAt) }}</template>
              </div>
            </div>
            <span
              v-if="info.hasUpdate"
              class="mt-0.5 shrink-0 rounded border border-primary/60 bg-primary/10 px-1.5 py-0.5 text-[10px] text-primary"
            >可升级</span>
          </div>

          <template v-if="info.hasUpdate">
            <div class="text-[12px] text-text-sub">
              <span class="font-medium text-text-main">{{ info.title || `TermLink ${info.latest}` }}</span>
              <span v-if="info.assetName" class="ml-2 text-[11px] text-text-dim">安装包: {{ info.assetName }}</span>
            </div>
            <div
              v-if="info.notes"
              class="max-h-48 overflow-auto rounded border border-line bg-canvas p-2 text-[12px] leading-5 whitespace-pre-wrap text-text-sub select-text"
            >{{ info.notes }}</div>
            <div v-else class="text-[12px] text-text-dim">该版本未填写更新说明，可打开发布页查看详情。</div>
          </template>
          <div v-else class="text-[12px] leading-5 text-text-sub">
            当前版本 {{ info.current }} 已是 {{ sourceLabel }} 上的最新正式版本，暂无需升级。
          </div>

          <!-- 下载进度 -->
          <div v-if="downloading || downloadedPath" class="space-y-1 rounded border border-line bg-canvas p-2">
            <div class="flex items-center justify-between text-[11px] text-text-sub">
              <span>{{ downloadedPath ? '更新包已下载完成' : '正在下载更新包…' }}</span>
              <span v-if="!downloadedPath">{{ progressText }}</span>
            </div>
            <n-progress
              type="line"
              :percentage="downloadedPath ? 100 : downloadPercent"
              :show-indicator="false"
              :height="6"
              :processing="downloading"
              :status="downloadedPath ? 'success' : 'info'"
            />
            <div v-if="downloadedPath" class="text-[11px] text-text-dim break-all">{{ downloadedPath }}</div>
          </div>
        </template>
      </div>

      <div class="flex min-h-11 shrink-0 flex-wrap items-center justify-end gap-2 border-t border-line px-3 py-2">
        <template v-if="errorMsg">
          <n-button size="small" @click="openRelease">打开发布页</n-button>
          <n-button size="small" @click="runCheck">重试</n-button>
        </template>
        <template v-else-if="info">
          <template v-if="info.hasUpdate">
            <n-button size="small" quaternary @click="openRelease">打开发布页</n-button>
            <template v-if="downloadedPath">
              <n-button size="small" type="primary" @click="installUpdate">运行安装程序</n-button>
            </template>
            <template v-else-if="canAutoInstall">
              <n-button size="small" type="primary" :loading="downloading" :disabled="downloading" @click="startDownload">
                {{ downloading ? '下载中…' : '立即更新' }}
              </n-button>
            </template>
            <template v-else>
              <n-button size="small" type="primary" @click="openRelease">前往下载</n-button>
            </template>
          </template>
          <template v-else>
            <n-button size="small" @click="openRelease">打开 Gitee 发布页</n-button>
            <n-button size="small" @click="runCheck">重新检查</n-button>
          </template>
        </template>
        <n-button size="small" :disabled="downloading" @click="emit('update:show', false)">关闭</n-button>
      </div>
    </div>
  </n-modal>
</template>
