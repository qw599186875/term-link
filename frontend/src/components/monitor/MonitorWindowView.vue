<script lang="ts" setup>
/**
 * 独立监控窗口主体: 按 URL 窗口名向后端取得连接上下文, 在本窗口自己的 Pinia store 中
 * 启动监控采样(独立轮询, 不影响主窗口简版监控条), 复用 MonitorPanelBody 展示详情。
 * 会话断开/采集失败时保留窗口并展示错误提示, 由用户手动关闭。
 */
import {computed, onBeforeUnmount, onMounted, ref} from 'vue'
import {NButton, useDialog} from 'naive-ui'
import {MonitorWindowClose, MonitorWindowInfo} from '@/bridge'
import {model} from '@/bridge/models'
import {useMonitorStore} from '@/stores/monitor'
import {useSessionStore} from '@/stores/session'
import MonitorPanelBody from './MonitorPanelBody.vue'

const monitor = useMonitorStore()
const sessionStore = useSessionStore()
const dialog = useDialog()
/** 当前窗口名(后端生成并写入窗口 URL)。 */
const win = new URLSearchParams(window.location.search).get('win') || ''
const info = ref<model.MonitorWindowInfo | null>(null)
const error = ref('')
const ready = ref(false)
const closing = ref(false)

const state = computed(() => (info.value ? monitor.states[info.value.connId] : undefined))
const sampleError = computed(() => state.value?.error || '')

async function init() {
  if (!win) {
    error.value = '缺少监控窗口标识'
    ready.value = true
    return
  }
  try {
    const i = await MonitorWindowInfo(win)
    // 独立窗口的 Pinia 是新实例, 需先加载会话数据再挂载监控面板, 保证置顶项能读取与回写。
    try {
      await sessionStore.refreshSessions()
    } catch {
      // 会话列表读取失败不阻断监控窗口打开, 置顶项按空处理
    }
    info.value = i
    // 独立窗口启动自己的采样循环; 关闭窗口时组件卸载并清理定时器。
    monitor.openMonitor(i.connId, i.sessionId)
    monitor.setVisible(i.connId, true)
    monitor.setEnabled(i.connId, true)
  } catch (e) {
    error.value = String(e)
  } finally {
    ready.value = true
  }
}

/** 关闭窗口前二次确认(防误关闭), 确认按钮文案固定为「关闭窗口」。 */
function closeWindow() {
  if (!win || closing.value) return
  dialog.warning({
    title: '关闭窗口',
    content: '确认关闭该监控窗口? 关闭后主窗口对应连接的监控状态也会一并停止。',
    positiveText: '关闭窗口',
    negativeText: '取消',
    onPositiveClick: () => {
      void doCloseWindow()
    }
  })
}

/** 真正关闭原生窗口: 停止本窗口采样并通知后端关闭, 后端广播事件让主窗口清理「监控中」。 */
async function doCloseWindow() {
  if (!win || closing.value) return
  closing.value = true
  try {
    await MonitorWindowClose(win)
    // 窗口销毁时可能立即卸载组件, 这里与 onBeforeUnmount 双重兜底清理定时器
    if (info.value) monitor.stopMonitor(info.value.connId)
  } catch (e) {
    error.value = '关闭窗口失败: ' + String(e)
    closing.value = false
  }
}

onMounted(() => { void init() })
onBeforeUnmount(() => {
  if (info.value) monitor.stopMonitor(info.value.connId)
})
</script>

<template>
  <div class="flex h-full min-h-0 w-full flex-col overflow-hidden bg-panel">
    <!-- 窗口顶部栏: 标题 + 连接标识 + 手动关闭(会话断开时不强制关闭窗口) -->
    <div class="flex shrink-0 items-center gap-2 border-b border-line bg-canvas px-2 py-1">
      <span class="max-w-[420px] truncate text-[12px] font-semibold text-text-main">
        {{ info ? `监控 — ${info.title}` : '远程监控' }}
      </span>
      <span v-if="info" class="min-w-0 flex-1 truncate font-mono text-[10px] text-text-dim" :title="info.connId">{{ info.connId }}</span>
      <span v-else class="flex-1"/>
      <NButton size="tiny" :disabled="closing" @click="closeWindow">关闭窗口</NButton>
    </div>

    <!-- 采集失败/会话断开提示(窗口保留, 可稍后重试或手动关闭) -->
    <div
      v-if="sampleError && info"
      class="shrink-0 border-b border-danger/30 bg-danger/10 px-2 py-1 text-[11px] leading-4 text-danger"
      :title="sampleError"
    >
      监控采集失败或会话已断开: {{ sampleError }}
      <span class="text-text-dim">（窗口保持打开，可点击面板内刷新重试或点击底部「关闭窗口」）</span>
    </div>

    <div class="min-h-0 flex-1 p-2">
      <MonitorPanelBody
        v-if="info"
        :conn-id="info.connId"
        :session-id="info.sessionId"
        :title="info.title"
        :show-title="false"
        class="h-full"
      />
      <div v-else-if="!ready" class="flex h-full items-center justify-center text-[12px] text-text-dim">正在加载监控窗口…</div>
      <div v-else class="flex h-full flex-col items-center justify-center gap-2 p-6 text-center">
        <div class="text-[13px] font-semibold text-text-main">无法打开监控窗口</div>
        <div class="max-w-[460px] break-all text-[11px] leading-4 text-text-sub">{{ error || '监控窗口上下文不存在' }}</div>
        <div class="text-[11px] text-text-dim">请关闭本窗口后从主窗口重新打开监控</div>
      </div>
    </div>

    <!-- 底部固定操作栏: 容器等长列表滚动时无需回到顶部, 醒目文字「关闭窗口」随时可点 -->
    <div class="flex shrink-0 items-center justify-end gap-2 border-t border-line bg-canvas px-2 py-1.5">
      <span class="mr-auto truncate text-[10px] text-text-dim">关闭窗口会停止该连接的监控并清理主窗口「监控中」状态</span>
      <NButton type="error" size="small" :disabled="closing" @click="closeWindow">关闭窗口</NButton>
    </div>
  </div>
</template>
