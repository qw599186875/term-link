<script lang="ts" setup>
/** 多窗口批量执行: 选择已打开的 SSH 窗口。 */
import {computed, ref, watch} from 'vue'
import {NButton, NCheckbox, NCheckboxGroup, useMessage} from 'naive-ui'
import {Layers} from 'lucide-vue-next'
import ModalFrame from '@/components/common/ModalFrame.vue'
import {useSessionStore} from '@/stores/session'
import {useTabStore} from '@/stores/tab'
import type {TabPane} from '@/stores/tab'
import {useMultiExecStore} from '@/stores/multiExec'
import {paneEngine} from '@/utils/exec'
import {getTarget} from '@/utils/transient'

const props = defineProps<{show: boolean}>()
const emit = defineEmits<{'update:show': [v: boolean]}>()

const sessionStore = useSessionStore()
const tabStore = useTabStore()
const multi = useMultiExecStore()
const message = useMessage()

const selected = ref<string[]>([])

interface ExecWindowItem {
  pane: TabPane
  name: string
  host: string
  tabTitle: string
  live: boolean
}

/** 当前已打开的 SSH 窗格(同会话多开/分屏按窗格独立列出)。 */
const items = computed<ExecWindowItem[]>(() => {
  const out: ExecWindowItem[] = []
  for (const t of tabStore.tabs) {
    for (const p of t.panes) {
      if (paneEngine(p) !== 'ssh') continue
      const s = p.sessionId ? sessionStore.sessionById(p.sessionId) : undefined
      const target = !s && p.sessionId ? getTarget(p.sessionId) : undefined
      const host = s
        ? `${s.username ? s.username + '@' : ''}${s.host}:${s.port}`
        : target
          ? `${target.username ? target.username + '@' : ''}${target.host}:${target.port}`
          : ''
      out.push({
        pane: p,
        name: p.title || s?.name || p.id,
        host,
        tabTitle: t.title,
        live: p.status === 'connected'
      })
    }
  }
  return out
})

const liveIds = computed(() => items.value.filter((i) => i.live).map((i) => i.pane.id))

function selectLive() {
  selected.value = [...liveIds.value]
}
function selectAll() {
  selected.value = items.value.map((i) => i.pane.id)
}
function clearAll() {
  selected.value = []
}

function statusText(p: TabPane): string {
  switch (p.status) {
    case 'connected':
      return '已连接'
    case 'connecting':
      return '连接中'
    case 'disconnected':
      return '已断开'
    case 'error':
      return '连接失败'
    default:
      return '未连接'
  }
}

function statusClass(p: TabPane): string {
  if (p.status === 'connected') return 'text-success'
  if (p.status === 'connecting') return 'text-warn'
  return 'text-danger'
}

watch(
  () => props.show,
  (v) => {
    if (!v) return
    const live = liveIds.value
    selected.value = live.length ? live : items.value.map((i) => i.pane.id)
  },
  {immediate: true}
)

function confirm() {
  if (!selected.value.length) {
    message.warning('请至少选择一个已打开的 SSH 窗口')
    return
  }
  if (!multi.enter(selected.value)) {
    message.warning('所选窗口不存在或不是 SSH 会话')
    return
  }
  emit('update:show', false)
  message.success(`已进入多窗口批量执行模式(${multi.selectedCount} 个窗口)`)
}
</script>

<template>
  <ModalFrame
    :show="show"
    title="多窗口批量执行"
    :width="580"
    max-height="70vh"
    @update:show="emit('update:show', $event)"
  >
    <div class="flex flex-col gap-3">
      <div class="flex items-center gap-2">
        <span class="text-xs text-text-sub">选择要平铺的已打开 SSH 窗口</span>
        <span class="text-[11px] text-text-dim">共 {{ items.length }} 个</span>
        <div class="ml-auto flex items-center gap-1">
          <NButton size="tiny" :disabled="!liveIds.length" @click="selectLive">全选已连接</NButton>
          <NButton size="tiny" :disabled="!items.length" @click="selectAll">全选</NButton>
          <NButton size="tiny" :disabled="!selected.length" @click="clearAll">清空</NButton>
        </div>
      </div>

      <div class="max-h-[42vh] overflow-y-auto rounded border border-line bg-canvas/40 p-1.5">
        <NCheckboxGroup v-model:value="selected">
          <div
            v-for="it in items"
            :key="it.pane.id"
            class="flex items-center gap-2 rounded px-1 py-1 text-xs hover:bg-white/5"
          >
            <NCheckbox :value="it.pane.id"/>
            <span class="min-w-0 flex-1 truncate text-text-main" :title="it.name">{{ it.name }}</span>
            <span
              v-if="it.host"
              class="max-w-[190px] shrink-0 truncate text-[10px] text-text-dim"
              :title="it.host"
            >{{ it.host }}</span>
            <span class="max-w-[100px] shrink-0 truncate text-[10px] text-text-dim" :title="it.tabTitle">
              {{ it.tabTitle }}
            </span>
            <span class="w-12 shrink-0 text-right text-[10px]" :class="statusClass(it.pane)">
              {{ statusText(it.pane) }}
            </span>
          </div>
        </NCheckboxGroup>
        <div v-if="!items.length" class="py-4 text-center text-[11px] text-text-dim">
          暂无已打开的 SSH 窗口, 请先连接至少一个 SSH 会话
        </div>
      </div>

      <div class="text-[11px] leading-5 text-text-dim">
        进入后所有选中窗口平铺显示: 默认都在 A 组并同步键盘输入; 每个窗口底部可切换 A/B/C/D 分组或勾选「排除」独立。
        原标签与连接保持不变, 退出多执行模式即可恢复。
      </div>
    </div>

    <template #footer>
      <div class="flex items-center gap-2">
        <span class="mr-auto text-[11px] text-text-dim">已选 {{ selected.length }} 个窗口</span>
        <NButton size="small" @click="emit('update:show', false)">取消</NButton>
        <NButton size="small" type="primary" :disabled="!selected.length" @click="confirm">
          <template #icon>
            <Layers :size="13"/>
          </template>
          进入多窗口执行
        </NButton>
      </div>
    </template>
  </ModalFrame>
</template>
