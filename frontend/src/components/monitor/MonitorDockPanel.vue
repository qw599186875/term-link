<script lang="ts" setup>
/**
 * SSH 终端底部停靠监控面板(REQ-07):
 * - 复用 MonitorPanelBody, 与弹窗/迷你条共享同一份监控状态;
 * - 默认高度约 50%, 顶边手柄可拖拽调整(25%~85%), 高度记忆到 localStorage;
 * - 支持折叠(仅保留标题栏)/展开、弹出为独立窗口、关闭(不影响监控条);
 * - 面板显隐/高度变化由 TerminalView 的 ResizeObserver 自动触发终端 fit。
 */
import {ref} from 'vue'
import {Activity, ChevronDown, ChevronUp, Maximize2, X} from 'lucide-vue-next'
import MonitorPanelBody from './MonitorPanelBody.vue'

const props = defineProps<{
  connId: string
  sessionId?: string
  title?: string
}>()
const emit = defineEmits<{close: []; popout: []}>()

const MIN_PCT = 25
const MAX_PCT = 85
const DEF_PCT = 50
const STORAGE_KEY = 'tl.monitor.dock.height'

/** 读取记忆高度百分比(越界/非法回退默认 50%) */
function loadPct(): number {
  try {
    const v = Number(localStorage.getItem(STORAGE_KEY))
    if (Number.isFinite(v) && v >= MIN_PCT && v <= MAX_PCT) return v
  } catch { /* ignore */ }
  return DEF_PCT
}

const root = ref<HTMLDivElement | null>(null)
const pct = ref(loadPct())
const collapsed = ref(false)
const dragging = ref(false)

/** 拖动顶边调整高度(限制 25%~85%, 松手写入 localStorage) */
function startDrag(ev: PointerEvent) {
  if (ev.button !== 0) return
  ev.preventDefault()
  const el = root.value
  if (!el) return
  const parentH = el.parentElement?.getBoundingClientRect().height || window.innerHeight
  const startY = ev.clientY
  const startPct = pct.value
  dragging.value = true
  const onMove = (e: PointerEvent) => {
    if (!parentH) return
    const deltaPct = ((startY - e.clientY) / parentH) * 100
    pct.value = Math.min(MAX_PCT, Math.max(MIN_PCT, Math.round((startPct + deltaPct) * 10) / 10))
  }
  const onUp = () => {
    dragging.value = false
    try { localStorage.setItem(STORAGE_KEY, String(pct.value)) } catch { /* ignore */ }
    window.removeEventListener('pointermove', onMove)
  }
  window.addEventListener('pointermove', onMove)
  window.addEventListener('pointerup', onUp, {once: true})
}
</script>

<template>
  <div
    ref="root"
    class="relative flex shrink-0 flex-col border-t border-line bg-panel"
    :class="collapsed ? '' : 'shadow-[0_-4px_12px_rgba(0,0,0,0.18)]'"
    :style="{height: collapsed ? '32px' : pct + '%'}"
  >
    <!-- 顶边拖拽手柄(折叠态也可拖, 自动展开由拖拽外操作) -->
    <div
      v-if="!collapsed"
      class="absolute left-0 right-0 top-0 z-20 h-[5px] cursor-row-resize transition-colors"
      :class="dragging ? 'bg-primary/70' : 'hover:bg-primary/40'"
      :title="`拖动调整监控面板高度(${pct}%, 范围 ${MIN_PCT}%~${MAX_PCT}%)`"
      @pointerdown="startDrag"
    />

    <!-- 折叠态: 仅标题栏 -->
    <div v-if="collapsed" class="flex h-[32px] shrink-0 items-center gap-1.5 px-2 text-[11px] text-text-sub">
      <Activity :size="12" class="shrink-0 text-primary"/>
      <span class="shrink-0 font-semibold text-text-main">监控面板</span>
      <span class="min-w-0 flex-1 truncate text-[10px] text-text-dim">— {{ props.title || props.connId }} (已折叠)</span>
      <button
        class="flex items-center gap-0.5 rounded px-1.5 py-0.5 text-[10px] text-text-sub hover:bg-primary/10 hover:text-primary"
        title="展开监控面板"
        @click="collapsed = false"
      ><ChevronUp :size="12"/> 展开</button>
      <button
        class="flex items-center gap-0.5 rounded px-1.5 py-0.5 text-[10px] text-text-sub hover:bg-primary/10 hover:text-primary"
        title="弹出为独立窗口"
        @click="emit('popout')"
      ><Maximize2 :size="11"/> 弹出</button>
      <button
        class="flex items-center justify-center rounded text-text-dim hover:bg-danger/15 hover:text-danger"
        style="height: 18px; width: 18px"
        title="关闭监控面板(保留底部监控条与采集)"
        @click="emit('close')"
      ><X :size="12"/></button>
    </div>

    <!-- 展开态: 复用监控主体 -->
    <template v-else>
      <MonitorPanelBody
        class="min-h-0 flex-1 pt-[5px]"
        :conn-id="props.connId"
        :session-id="props.sessionId"
        :title="props.title"
        :show-title="false"
      >
        <template #actions>
          <span class="hidden text-[10px] text-text-dim sm:inline">高度 {{ pct }}%</span>
          <button
            class="flex items-center gap-0.5 rounded px-1.5 py-0.5 text-[10px] text-text-sub hover:bg-primary/10 hover:text-primary"
            title="折叠监控面板(仅保留标题栏)"
            @click="collapsed = true"
          ><ChevronDown :size="12"/> 折叠</button>
          <button
            class="flex items-center gap-0.5 rounded px-1.5 py-0.5 text-[10px] text-text-sub hover:bg-primary/10 hover:text-primary"
            title="弹出为独立窗口"
            @click="emit('popout')"
          ><Maximize2 :size="11"/> 弹出为窗口</button>
          <button
            class="flex items-center justify-center rounded text-text-dim hover:bg-danger/15 hover:text-danger"
            style="height: 20px; width: 20px"
            title="关闭监控面板(保留底部监控条与采集)"
            @click="emit('close')"
          ><X :size="12"/></button>
        </template>
      </MonitorPanelBody>
    </template>
  </div>
</template>
