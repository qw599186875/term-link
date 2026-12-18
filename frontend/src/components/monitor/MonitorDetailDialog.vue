<script lang="ts" setup>
/**
 * 监控详情弹窗壳: 复用 MonitorPanelBody。
 * - 传入 connId: 直接展示指定会话(SSH 停靠面板「弹出为窗口」走此模式);
 * - 不传 connId: 顶部提供已连接 SSH 会话下拉选择(「工具→远程监控」入口)。
 */
import {computed, ref, watch} from 'vue'
import {NButton, NSelect} from 'naive-ui'
import {useMonitorStore} from '@/stores/monitor'
import {useTabStore} from '@/stores/tab'
import ModalFrame from '@/components/common/ModalFrame.vue'
import MonitorPanelBody from './MonitorPanelBody.vue'

const props = defineProps<{
  show: boolean
  connId?: string
  sessionId?: string
  title?: string
}>()
const emit = defineEmits<{'update:show': [v: boolean]}>()

const monitor = useMonitorStore()
const tabStore = useTabStore()

const menuTarget = ref('')
const targets = computed(() => {
  const out: {label: string; value: string; sessionId: string; title: string}[] = []
  for (const t of tabStore.tabs) {
    const p = t.panes[0]
    if (p.kind !== 'session' || p.status !== 'connected') continue
    if (p.protocol && p.protocol !== 'ssh') continue
    out.push({label: t.title, value: p.id, sessionId: p.sessionId || p.id, title: t.title})
  }
  return out
})

const activeConn = ref('')
const activeSessionId = ref('')
const activeTitle = ref('')
const prevEnabled = new Map<string, boolean>()

function activate(connId: string, sessionId: string, title: string) {
  if (activeConn.value === connId) return
  restorePrev()
  const st = monitor.openMonitor(connId, sessionId)
  prevEnabled.set(connId, st.enabled)
  if (!st.enabled) monitor.setEnabled(connId, true)
  monitor.setVisible(connId, true)
  activeConn.value = connId
  activeSessionId.value = sessionId
  activeTitle.value = title || targets.value.find((x) => x.value === connId)?.label || ''
}

function restorePrev() {
  if (!activeConn.value) return
  const was = prevEnabled.get(activeConn.value)
  if (was !== undefined && was !== true) monitor.setEnabled(activeConn.value, false)
  prevEnabled.delete(activeConn.value)
}

watch(() => props.show, (open) => {
  if (open) {
    menuTarget.value = ''
    if (props.connId) {
      activate(props.connId, props.sessionId || props.connId, props.title || '')
    } else {
      const first = targets.value[0]
      if (first) {
        menuTarget.value = first.value
        activate(first.value, first.sessionId, first.title)
      }
    }
  } else {
    restorePrev()
    activeConn.value = ''
    activeSessionId.value = ''
    menuTarget.value = ''
  }
})

watch(() => props.connId, (v, o) => {
  if (!props.show || !v || v === o) return
  activate(v, props.sessionId || v, props.title || '')
})

function onPickTarget(val: string) {
  if (!val) return
  menuTarget.value = val
  const t = targets.value.find((x) => x.value === val)
  if (t) activate(val, t.sessionId, t.title)
}

function onClose() {
  emit('update:show', false)
}
</script>

<template>
  <ModalFrame
    :show="props.show"
    :title="props.title ? `监控详情 — ${props.title}` : '远程监控'"
    :width="1180"
    max-height="88vh"
    @update:show="(v: boolean) => !v && onClose()"
  >
    <div class="flex h-[560px] min-h-0 flex-col">
      <div v-if="!props.connId" class="mb-2 flex shrink-0 items-center gap-2">
        <span class="text-[11px] text-text-dim">目标会话</span>
        <NSelect
          :value="menuTarget"
          :options="targets"
          placeholder="选择已连接的 SSH 会话"
          style="width: 280px"
          size="small"
          @update:value="onPickTarget"
        />
      </div>
      <MonitorPanelBody
        v-if="activeConn && activeSessionId"
        class="min-h-0 flex-1"
        :conn-id="activeConn"
        :session-id="activeSessionId"
        :title="activeTitle"
      />
      <div v-else class="py-10 text-center text-xs text-text-dim">请选择已连接的 SSH 会话</div>
    </div>
    <template #footer>
      <NButton size="small" @click="onClose">关闭</NButton>
    </template>
  </ModalFrame>
</template>
