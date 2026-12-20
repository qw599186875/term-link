<script lang="ts" setup>
/**
 * 网页面板宿主: 在受控 iframe 中加载插件自带网页(与主界面不同源，无 Wails 运行时)。
 * 通过 postMessage 桥接 window.termlink 的:
 *  - call        调用插件后端方法(复用 PluginCall，结果原样返回给页面)
 *  - hostCall    调用宿主能力(storage/clipboard/sessions，后端统一校验权限与审计)
 *  - pickTextFile / saveTextFile  宿主文件选择/保存对话框
 *  - notify      宿主消息提示
 * 同时向 iframe 注入上下文与主题 CSS 变量(切换皮肤自动推送)。
 */
import {computed, onBeforeUnmount, onMounted, ref, watch} from 'vue'
import {useMessage} from 'naive-ui'
import {TriangleAlert} from 'lucide-vue-next'
import {
  ClipboardSetText, PluginCall, PluginHostCall, PluginPickFile, PluginReadTextFile,
  PluginSaveTextFile, PluginWebURL
} from '@/bridge'
import {useUiStore} from '@/stores/ui'
import {paletteToCssVars} from '@/theme'

const props = defineProps<{
  pluginId: string
  panelId: string
  pluginName?: string
  pluginVersion?: string
}>()

const ui = useUiStore()
const message = useMessage()
const iframeRef = ref<HTMLIFrameElement | null>(null)
const url = ref('')
/** iframe 来源(用于校验 postMessage 来源与 targetOrigin)。 */
const origin = ref('')
const loading = ref(false)
const error = ref('')
const frameLoaded = ref(false)

/** 当前皮肤 CSS 变量(与主界面一致，注入到 iframe 的 :root)。 */
const themeVars = computed<Record<string, string>>(() => paletteToCssVars(ui.activePalette))
const themeMode = computed<'dark' | 'light'>(() => (ui.isDark ? 'dark' : 'light'))

/** 发送消息给 iframe(限定 targetOrigin，避免泄露给其它来源)。 */
function sendToFrame(msg: Record<string, any>) {
  const win = iframeRef.value?.contentWindow
  if (!win || !origin.value) return
  win.postMessage({source: 'termlink-host', ...msg}, origin.value)
}

/** 推送上下文与主题(iframe 的 SDK 收到后标记就绪)。 */
function sendInit() {
  sendToFrame({
    type: 'init',
    context: {
      pluginId: props.pluginId,
      panelId: props.panelId,
      pluginName: props.pluginName || '',
      pluginVersion: props.pluginVersion || '',
      theme: themeMode.value,
      vars: themeVars.value
    }
  })
}

/** 主题变化时推送新的 CSS 变量(不重载页面)。 */
function sendTheme() {
  sendToFrame({type: 'theme', theme: themeMode.value, vars: themeVars.value})
}

watch([themeMode, themeVars], () => {
  if (frameLoaded.value) sendTheme()
})

function reply(id: string, ok: boolean, result?: any, err?: string) {
  if (!id) return
  const msg: Record<string, any> = {type: 'reply', id, ok}
  if (ok) msg.result = result === undefined ? null : result
  else msg.error = err || '操作失败'
  sendToFrame(msg)
}

function errText(e: unknown): string {
  if (e instanceof Error) return e.message || String(e)
  return String(e ?? '操作失败')
}

/** 规范化 iframe 传来的 params(必须是普通对象，否则按空对象处理)。 */
function asParams(v: any): Record<string, any> {
  return v && typeof v === 'object' && !Array.isArray(v) ? v : {}
}

/** 调用插件后端方法(JSON-RPC)，结果对象原样回传给页面。 */
async function handleCall(id: string, method: string, params: Record<string, any>) {
  try {
    const res = await PluginCall(props.pluginId, method, params || {})
    // 结果夹带的剪贴板内容由宿主写入系统剪贴板(后端只在插件拥有 clipboard 权限时返回该字段)
    if (res.clipboard && res.ok !== false) {
      const copied = await ClipboardSetText(res.clipboard)
      if (!copied) {
        reply(id, true, {...res, ok: false, error: '写入系统剪贴板失败'})
        return
      }
    }
    reply(id, true, res)
  } catch (e) {
    reply(id, false, undefined, errText(e))
  }
}

/** 调用宿主能力(storage/clipboard/sessions)，权限校验与审计在后端完成。 */
async function handleHostCall(id: string, cap: string, method: string, params: Record<string, any>) {
  try {
    const result = await PluginHostCall(props.pluginId, cap, method, params || {})
    reply(id, true, result)
  } catch (e) {
    reply(id, false, undefined, errText(e))
  }
}

/** 弹出宿主文件选择对话框并读取文本文件(上限 2MB)，取消返回 null。 */
async function handlePickTextFile(id: string, payload: any) {
  try {
    const title = typeof payload?.title === 'string' && payload.title ? payload.title : '选择文本文件'
    const exts = Array.isArray(payload?.extensions)
      ? payload.extensions.map((x: any) => String(x))
      : ['txt', 'json', 'md', 'log']
    const path = await PluginPickFile(title, exts)
    if (!path) {
      reply(id, true, null)
      return
    }
    const file = await PluginReadTextFile(path)
    reply(id, true, file)
  } catch (e) {
    reply(id, false, undefined, errText(e))
  }
}

/** 弹出宿主保存对话框并写入文本文件，取消返回 null，成功返回保存路径。 */
async function handleSaveTextFile(id: string, payload: any) {
  try {
    const content = typeof payload?.content === 'string' ? payload.content : ''
    const defaultName = typeof payload?.defaultName === 'string' && payload.defaultName
      ? payload.defaultName
      : 'termlink.txt'
    const title = typeof payload?.title === 'string' && payload.title ? payload.title : '保存文件'
    const saved = await PluginSaveTextFile(title, defaultName, content)
    reply(id, true, saved || null)
  } catch (e) {
    reply(id, false, undefined, errText(e))
  }
}

/** 宿主消息提示(info/success/warning/error)。 */
function handleNotify(id: string, payload: any) {
  const text = String(payload?.message ?? '')
  const level = String(payload?.level || 'info')
  if (text) {
    if (level === 'success') message.success(text)
    else if (level === 'warning' || level === 'warn') message.warning(text)
    else if (level === 'error') message.error(text)
    else message.info(text)
  }
  reply(id, true, null)
}

/** 校验来源(必须是当前 iframe 窗口且来自预期的回环源)后分发消息。 */
function onWindowMessage(ev: MessageEvent) {
  const frameWin = iframeRef.value?.contentWindow
  if (!frameWin || ev.source !== frameWin) return
  if (!origin.value || ev.origin !== origin.value) return
  const data = ev.data
  if (!data || typeof data !== 'object' || data.source !== 'termlink-plugin') return
  switch (data.type) {
    case 'ready':
      sendInit()
      break
    case 'call':
      void handleCall(String(data.id || ''), String(data.method || ''), asParams(data.params))
      break
    case 'hostCall':
      void handleHostCall(String(data.id || ''), String(data.cap || ''), String(data.method || ''), asParams(data.params))
      break
    case 'pickTextFile':
      void handlePickTextFile(String(data.id || ''), data)
      break
    case 'saveTextFile':
      void handleSaveTextFile(String(data.id || ''), data)
      break
    case 'notify':
      handleNotify(String(data.id || ''), data)
      break
    default:
      if (data.id) reply(String(data.id), false, undefined, `不支持的请求类型: ${String(data.type || '')}`)
  }
}

async function load() {
  loading.value = true
  error.value = ''
  frameLoaded.value = false
  try {
    const u = await PluginWebURL(props.pluginId, props.panelId)
    origin.value = new URL(u).origin
    url.value = u
  } catch (e) {
    error.value = errText(e)
    url.value = ''
    origin.value = ''
  } finally {
    loading.value = false
  }
}

function onFrameLoad() {
  frameLoaded.value = true
  // 页面加载完成后主动发一次初始化(与 SDK 的 ready 消息互为兜底)
  sendInit()
}

onMounted(() => {
  window.addEventListener('message', onWindowMessage)
  void load()
})

onBeforeUnmount(() => {
  window.removeEventListener('message', onWindowMessage)
})
</script>

<template>
  <div class="relative flex h-full min-h-0 flex-col bg-canvas">
    <!-- 错误(插件未启用/未授权/网页服务异常) -->
    <div v-if="error" class="flex flex-1 items-center justify-center p-6">
      <div class="flex max-w-[420px] flex-col items-center gap-2 rounded-lg border border-line bg-panel px-5 py-4 text-center">
        <TriangleAlert :size="22" class="text-warn"/>
        <div class="text-[12px] font-semibold text-text-main">网页面板不可用</div>
        <div class="break-all text-[11px] leading-4 text-text-sub">{{ error }}</div>
        <div class="text-[11px] text-text-dim">可前往左侧「插件」分类检查插件是否已授权并启用，或点击上方「刷新」重试</div>
      </div>
    </div>

    <!-- 加载中 -->
    <div v-else-if="!url" class="flex flex-1 items-center justify-center text-[12px] text-text-dim">
      正在加载网页面板…
    </div>

    <!-- 受控 iframe: 允许脚本与同源(仅限本地回环插件源，与主界面不同源) -->
    <iframe
      v-else
      ref="iframeRef"
      :src="url"
      class="min-h-0 w-full flex-1 border-0"
      :style="{background: 'var(--tl-bg)'}"
      sandbox="allow-scripts allow-same-origin"
      referrerpolicy="no-referrer"
      title="插件网页面板"
      @load="onFrameLoad"
    />
  </div>
</template>
