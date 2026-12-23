<script lang="ts" setup>
import {computed, nextTick, onBeforeUnmount, onMounted, ref, watch} from 'vue'
import {
  ArrowLeftToLine, ArrowRightToLine, ChevronDown, Columns2, Copy, Layers, List, Palette, Pencil, PlugZap,
  Rows2, Search, X
} from 'lucide-vue-next'
import {NModal, NButton, NInput, useMessage} from 'naive-ui'
import {useTabStore} from '@/stores/tab'
import {useSessionStore} from '@/stores/session'
import type {TabItem, TabPane} from '@/stores/tab'
import {useMultiExecStore} from '@/stores/multiExec'
import ContextMenu from '@/components/common/ContextMenu.vue'
import type {MenuItem} from '@/components/common/ContextMenu.vue'
import HoverInfoCard from '@/components/common/HoverInfoCard.vue'
import PaneView from '@/components/tab/PaneView.vue'
import MultiExecToolbar from '@/components/multi/MultiExecToolbar.vue'
import MultiPaneFooter from '@/components/multi/MultiPaneFooter.vue'
import {cellStyle} from '@/utils/multiLayout'
import {promptForInput} from '@/utils/prompt'
import {useTabClose} from '@/composables/useTabClose'
import {accountsOf} from '@/utils/sessionAccounts'
import {resolveTabInfo, tabHoverData, tabSearchText} from '@/utils/tabInfo'

const tabStore = useTabStore()
const sessionStore = useSessionStore()
const multi = useMultiExecStore()
const {closeTab: closeTabWithConfirm, closeTabs} = useTabClose()
const menuRef = ref<InstanceType<typeof ContextMenu>>()
const hoverRef = ref<InstanceType<typeof HoverInfoCard> | null>(null)
const message = useMessage()

interface PaneRenderItem {
  pane: TabPane
  tabKey: string
  visible: boolean
  active: boolean
  hideSidePanel: boolean
  focused: boolean
  style: Record<string, string>
}

/** 普通标签内单窗格几何: 水平/垂直分屏均分, 单窗格铺满。 */
function normalPaneStyle(t: TabItem, idx: number): Record<string, string> {
  const n = Math.max(1, t.panes.length)
  if (t.splitDir === 'h' && n > 1) {
    return {left: `${(idx * 100) / n}%`, top: '0%', width: `${100 / n}%`, height: '100%'}
  }
  if (t.splitDir === 'v' && n > 1) {
    return {left: '0%', top: `${(idx * 100) / n}%`, width: '100%', height: `${100 / n}%`}
  }
  return {left: '0%', top: '0%', width: '100%', height: '100%'}
}

/**
 * 全部标签的窗格始终在同一层级按 pane.id 常驻渲染,
 * 仅切换绝对定位几何/可见性, 进入或退出多窗口模式不会卸载 TerminalView。
 */
const paneItems = computed<PaneRenderItem[]>(() => {
  const items: PaneRenderItem[] = []
  const multiActive = multi.active
  const selectedIndex = new Map<string, number>()
  if (multiActive) {
    multi.selectedPanes.forEach((p, i) => selectedIndex.set(p.id, i))
  }
  for (const t of tabStore.tabs) {
    const tabActive = t.key === tabStore.activeKey
    t.panes.forEach((p, idx) => {
      if (multiActive) {
        const gi = selectedIndex.get(p.id)
        if (gi !== undefined) {
          items.push({
            pane: p,
            tabKey: t.key,
            visible: true,
            active: true,
            hideSidePanel: true,
            focused: multi.focusedPaneId === p.id,
            style: cellStyle(multi.grid.cells[gi])
          })
        } else {
          items.push({
            pane: p,
            tabKey: t.key,
            visible: false,
            active: false,
            hideSidePanel: true,
            focused: false,
            style: normalPaneStyle(t, idx)
          })
        }
        return
      }
      const paneVisible = tabActive && (t.splitDir !== 'none' || idx === 0)
      const paneActive = tabActive && (t.splitDir !== 'none' || idx === 0)
      items.push({
        pane: p,
        tabKey: t.key,
        visible: paneVisible,
        active: paneActive,
        hideSidePanel: false,
        focused: false,
        style: normalPaneStyle(t, idx)
      })
    })
  }
  return items
})

const activeTab = computed<TabItem | undefined>(() =>
  tabStore.tabs.find((t) => t.key === tabStore.activeKey)
)

/** 复制选项卡: 克隆后激活新标签并把标签条滚动到可见(多标签时最右的新标签会落在视口外)。 */
function cloneCurrent(t: TabItem) {
  try {
    const newKey = tabStore.cloneTab(t.key)
    if (!newKey) {
      message.warning('复制失败: 未找到源选项卡')
      return
    }
    message.success(`已复制「${t.title}」`)
    void nextTick(() => {
      document.querySelector(`[data-tab-key="${newKey}"]`)?.scrollIntoView({block: 'nearest', inline: 'end'})
    })
  } catch (e) {
    message.error('复制选项卡失败: ' + String(e))
  }
}

/* ---- 标签悬停信息卡 ---- */
function onTabHover(ev: MouseEvent, t: TabItem) {
  const data = tabHoverData(t)
  if (data) hoverRef.value?.open(ev, data)
  else hoverRef.value?.closeNow()
}

function onTabLeave() {
  hoverRef.value?.close()
}

/* ---- 全部标签下拉: 支持搜索, 点击/回车跳转 ---- */
const allTabsOpen = ref(false)
const allTabsQuery = ref('')
const allTabsRef = ref<HTMLElement | null>(null)
const allTabsFiltered = computed(() => {
  const q = allTabsQuery.value.trim().toLowerCase()
  if (!q) return tabStore.tabs
  return tabStore.tabs.filter((t) => tabSearchText(t).includes(q))
})

function toggleAllTabs() {
  allTabsOpen.value = !allTabsOpen.value
  if (!allTabsOpen.value) return
  allTabsQuery.value = ''
  void nextTick(() => {
    allTabsRef.value?.querySelector('input')?.focus()
  })
}

function closeAllTabsMenu() {
  allTabsOpen.value = false
}

function jumpTab(key: string) {
  tabStore.activate(key)
  allTabsOpen.value = false
  hoverRef.value?.closeNow()
  void nextTick(() => {
    const el = tabBarScrollRef.value?.querySelector(`[data-tab-key="${key}"]`) as HTMLElement | null
    el?.scrollIntoView({block: 'nearest', inline: 'center'})
  })
}

function onAllTabsKeydown(ev: KeyboardEvent) {
  if (ev.key === 'Escape') {
    ev.preventDefault()
    allTabsOpen.value = false
  } else if (ev.key === 'Enter') {
    const first = allTabsFiltered.value[0]
    if (first) {
      ev.preventDefault()
      jumpTab(first.key)
    }
  }
}

/** 全部标签下拉副标题: 协议 · 地址 · 用户名(或非会话面板类型)。 */
function tabSubtitle(t: TabItem): string {
  const p = t.panes[0]
  const info = resolveTabInfo(t)
  if (!p || p.kind !== 'session') {
    const kindLabels: Record<string, string> = {
      local: '本地终端', sftp: 'SFTP', note: '便签', monitor: '监控',
      'net-tools': '网络工具', editor: '编辑器', plugin: '插件面板'
    }
    return kindLabels[p?.kind || ''] || '面板'
  }
  return [
    info.protocolLabel,
    info.host ? info.addr : '',
    info.username ? `用户 ${info.username}` : ''
  ].filter(Boolean).join(' · ') || info.path
}

function onDocMouseDown(ev: MouseEvent) {
  if (!allTabsOpen.value) return
  const el = allTabsRef.value
  const target = ev.target as Node | null
  if (el && target && !el.contains(target)) allTabsOpen.value = false
}

/* ---- 标签栏横向滚动: 鼠标滚轮滚动标签 + 底部进度条/滑块拖动 ---- */
const tabBarScrollRef = ref<HTMLElement | null>(null)
const scrollMetrics = ref({left: 0, width: 0, client: 0})
const scrollOverflow = computed(() => scrollMetrics.value.width - scrollMetrics.value.client > 1)
/** 进度条滑块位置/宽度百分比(按可见宽度/总宽度与滚动比例计算)。 */
const scrollThumb = computed(() => {
  const {left, width, client} = scrollMetrics.value
  if (width <= 0 || client <= 0) return {widthPct: 100, leftPct: 0}
  const w = Math.max(8, Math.min(100, (client / width) * 100))
  const max = width - client
  const l = max > 0 ? Math.min(100 - w, Math.max(0, (left / max) * (100 - w))) : 0
  return {widthPct: w, leftPct: l}
})

function syncScrollMetrics() {
  const el = tabBarScrollRef.value
  if (!el) return
  scrollMetrics.value = {left: el.scrollLeft, width: el.scrollWidth, client: el.clientWidth}
}

function onTabWheel(ev: WheelEvent) {
  const el = tabBarScrollRef.value
  if (!el || el.scrollWidth <= el.clientWidth) return
  const raw = Math.abs(ev.deltaX) > Math.abs(ev.deltaY) ? ev.deltaX : ev.deltaY
  if (!raw) return
  const step = ev.deltaMode === 1 ? raw * 16 : (ev.deltaMode === 2 ? raw * el.clientWidth : raw)
  const before = el.scrollLeft
  el.scrollLeft = Math.max(0, Math.min(el.scrollWidth - el.clientWidth, before + step))
  if (el.scrollLeft !== before) {
    ev.preventDefault()
    syncScrollMetrics()
  }
}

let thumbDrag: {startX: number; startLeft: number; maxScroll: number; trackW: number} | null = null

function startThumbDrag(ev: PointerEvent) {
  const el = tabBarScrollRef.value
  const track = ev.currentTarget as HTMLElement | null
  if (!el || !track) return
  ev.preventDefault()
  thumbDrag = {
    startX: ev.clientX,
    startLeft: el.scrollLeft,
    maxScroll: Math.max(0, el.scrollWidth - el.clientWidth),
    trackW: Math.max(1, track.clientWidth)
  }
  window.addEventListener('pointermove', onThumbMove)
  window.addEventListener('pointerup', onThumbUp, {once: true})
}

function onThumbMove(ev: PointerEvent) {
  if (!thumbDrag) return
  const el = tabBarScrollRef.value
  if (!el) return
  const {startX, startLeft, maxScroll, trackW} = thumbDrag
  const travel = Math.max(1, trackW * (1 - scrollThumb.value.widthPct / 100))
  const dx = ev.clientX - startX
  el.scrollLeft = Math.max(0, Math.min(maxScroll, startLeft + (dx / travel) * maxScroll))
  syncScrollMetrics()
}

function onThumbUp() {
  thumbDrag = null
  window.removeEventListener('pointermove', onThumbMove)
}

let tabBarRO: ResizeObserver | null = null

onMounted(() => {
  document.addEventListener('mousedown', onDocMouseDown)
  if (typeof ResizeObserver !== 'undefined' && tabBarScrollRef.value) {
    tabBarRO = new ResizeObserver(syncScrollMetrics)
    tabBarRO.observe(tabBarScrollRef.value)
  }
  void nextTick(syncScrollMetrics)
})

onBeforeUnmount(() => {
  document.removeEventListener('mousedown', onDocMouseDown)
  window.removeEventListener('pointermove', onThumbMove)
  tabBarRO?.disconnect()
  tabBarRO = null
  hoverRef.value?.closeNow()
})

watch(() => tabStore.tabs.length, () => {
  void nextTick(syncScrollMetrics)
})
watch(() => tabStore.tabs.map((t) => t.title).join('|'), () => {
  void nextTick(syncScrollMetrics)
})

/** 停止态多账号 SSH/SFTP 窗格的按账号重连菜单项。 */
function paneAccountSwitchItems(p: TabPane): MenuItem[] {
  const s = p.sessionId ? sessionStore.sessionById(p.sessionId) : undefined
  if (!s) return []
  const accs = accountsOf(s as never)
  if (accs.length <= 1) return []
  return accs.map((acc, i) => ({
    label: `以账号 ${acc.username || `#${i + 1}`} 重连${i === 0 ? '（默认）' : ''}`,
    icon: PlugZap,
    onClick: () => {
      tabStore.patchPane(p.id, {accountIndex: i})
      tabStore.requestReconnect(p.id)
    }
  }))
}

/** 批量关闭公共包装: 统一走二次确认(含活动连接时), 失败给出提示。 */
function doBatch(action: 'left' | 'right' | 'other' | 'all', key: string) {
  try {
    closeTabs(action, key)
  } catch (e) {
    message.error('操作失败: ' + String(e))
  }
}

function dotColor(t: TabItem) {
  // 编辑器/便签/监控等面板没有连接态, 用中性圆点避免误显示"连接中"。
  const connPanes = t.panes.filter((p) => p.kind === 'session' || p.kind === 'local' || p.kind === 'sftp')
  if (!connPanes.length) return 'bg-primary'
  const anyConnected = connPanes.some((p) => p.status === 'connected')
  const anyConnecting = connPanes.some((p) => p.status === 'connecting')
  if (anyConnected) return 'bg-success'
  if (anyConnecting) return 'bg-warn tl-breathe'
  return 'bg-danger'
}

/** 标签颜色预设: 与"帮助→自定义主色"色调一致, 方便视觉分组。 */
const COLOR_PRESETS = [
  '#3D8BFF', '#10B981', '#F97316', '#EC4899', '#7C5CFF',
  '#FBBF24', '#60A5FA', '#34D399'
]

const colorPicker = ref<{open: boolean; key: string; color: string}>({open: false, key: '', color: ''})

/** 重命名(走统一 Naive 输入弹窗)。 */
async function renameCurrent(t: TabItem) {
  const v = await promptForInput({title: '重命名选项卡', defaultValue: t.title, placeholder: '输入新名称'})
  if (v) tabStore.renameTab(t.key, v)
}

/** 打开标签颜色选择(预设 + 自定义)。 */
function openColorPicker(t: TabItem) {
  colorPicker.value = {
    open: true,
    key: t.key,
    color: t.panes[0]?.color || COLOR_PRESETS[0]
  }
}

function confirmColor() {
  if (colorPicker.value.key && colorPicker.value.color) {
    tabStore.setTabColor(colorPicker.value.key, colorPicker.value.color)
  }
  colorPicker.value.open = false
}

function tabContext(e: MouseEvent, t: TabItem) {
  const items: MenuItem[] = [
    {label: '水平分屏', icon: Columns2, onClick: () => tabStore.split('h', {})},
    {label: '垂直分屏', icon: Rows2, onClick: () => tabStore.split('v', {})}
  ]
  if (t.splitDir !== 'none' && t.panes.length > 1) {
    items.push({divider: true}, {
      label: '退出分屏(窗格独立为标签)',
      onClick: () => tabStore.unsplit()
    })
  }
  // 停止态 SSH 窗格支持原标签重连(复用 pane.id 与会话配置)
  const stoppedSshPanes = t.panes.filter((p) =>
    p.kind === 'session' && (p.status === 'disconnected' || p.status === 'error')
  )
  if (stoppedSshPanes.length) {
    items.push({divider: true})
    for (const p of stoppedSshPanes) {
      const accItems = paneAccountSwitchItems(p)
      if (accItems.length) {
        items.push(...accItems)
      } else {
        items.push({
          label: '重新连接',
          icon: PlugZap,
          onClick: () => tabStore.requestReconnect(p.id)
        })
      }
    }
  }
  // 复制(必备) / 重命名 / 颜色
  items.push(
    {divider: true},
    {label: '复制选项卡', icon: Copy, onClick: () => cloneCurrent(t)},
    {label: '重命名选项卡', icon: Pencil, onClick: () => void renameCurrent(t)},
    {label: '设置标签颜色', icon: Palette, onClick: () => openColorPicker(t)}
  )
  // 批量关闭系列
  const idx = tabStore.tabs.findIndex((x) => x.key === t.key)
  const hasLeft = idx > 0
  const hasRight = idx >= 0 && idx < tabStore.tabs.length - 1
  const hasOthers = tabStore.tabs.length > 1
  items.push(
    {divider: true},
    {label: '关闭标签', icon: X, danger: true, onClick: () => closeTabWithConfirm(t.key)},
    {label: '关闭左侧所有选项卡', icon: ArrowLeftToLine, disabled: !hasLeft, onClick: () => doBatch('left', t.key)},
    {label: '关闭右侧所有选项卡', icon: ArrowRightToLine, disabled: !hasRight, onClick: () => doBatch('right', t.key)},
    {label: '关闭除此选项卡以外的所有选项卡', icon: Layers, disabled: !hasOthers, onClick: () => doBatch('other', t.key)},
    {label: '关闭所有选项卡', icon: X, danger: true, disabled: !hasOthers, onClick: () => doBatch('all', t.key)}
  )
  void menuRef.value?.show(e, items)
}
</script>

<template>
  <div class="flex h-full w-full flex-col">
    <!-- 顶部栏: 多窗口模式显示批量执行工具栏, 普通模式显示标签栏 -->
    <MultiExecToolbar v-if="multi.active"/>
    <div v-else class="flex h-[32px] shrink-0 items-center gap-1 border-b border-line bg-panel pl-1">
      <div class="relative h-full min-w-0 flex-1">
        <div
          ref="tabBarScrollRef"
          class="tl-tab-scroll flex h-full items-end overflow-x-auto"
          @scroll="syncScrollMetrics"
          @wheel="onTabWheel"
        >
          <button
            v-for="t in tabStore.tabs"
            :key="t.key"
            :data-tab-key="t.key"
            class="group relative flex h-[31px] max-w-[180px] shrink-0 cursor-pointer items-center gap-1.5 border-r border-line px-3 text-xs transition-colors"
            :class="t.key === tabStore.activeKey
              ? 'bg-canvas text-text-main'
              : 'text-text-sub hover:bg-white/5 hover:text-text-main'"
            @click="tabStore.activate(t.key)"
            @contextmenu.prevent="tabContext($event, t)"
            @mouseenter="onTabHover($event, t)"
            @mouseleave="onTabLeave"
          >
            <span
              v-if="t.panes[0]?.color"
              class="h-2.5 w-1 shrink-0 rounded-sm"
              :style="{background: t.panes[0].color}"
              :title="'标签颜色: ' + t.panes[0].color"
            />
            <span class="h-2 w-2 shrink-0 rounded-full" :class="dotColor(t)"/>
            <span class="tl-ellipsis">{{ t.title }}</span>
            <span
              class="ml-1 flex h-4 w-4 shrink-0 items-center justify-center rounded text-text-dim opacity-0 transition group-hover:opacity-100 hover:bg-danger/20 hover:text-danger"
              title="关闭"
              @click.stop="closeTabWithConfirm(t.key)"
            >
              <X :size="12"/>
            </span>
          </button>
        </div>
        <!-- 标签溢出时的滚动进度条/滑块: 滚轮横向滚动标签或拖动滑块 -->
        <div
          v-if="scrollOverflow"
          class="absolute inset-x-1 bottom-0 z-10 h-[3px] cursor-pointer rounded-full bg-line/40"
          title="滚动或拖动移动标签条"
          @pointerdown="startThumbDrag"
        >
          <div
            class="absolute inset-y-0 rounded-full bg-primary/80 hover:bg-primary"
            :style="{left: scrollThumb.leftPct + '%', width: scrollThumb.widthPct + '%'}"
          />
        </div>
      </div>
      <!-- 全部标签: 支持搜索的下拉列表, 点击/回车跳转到对应标签 -->
      <div ref="allTabsRef" class="relative flex h-full shrink-0 items-center pr-1">
        <button
          type="button"
          class="flex h-6 items-center gap-1 rounded border px-1.5 text-[11px] transition"
          :class="allTabsOpen
            ? 'border-primary/60 bg-primary/15 text-primary'
            : 'border-line bg-canvas text-text-sub hover:border-primary/40 hover:text-text-main'"
          title="查看全部标签并搜索跳转"
          @click="toggleAllTabs"
        >
          <List :size="13"/>
          <span class="hidden sm:inline">全部标签</span>
          <span class="rounded bg-panel px-1 text-[10px] text-text-dim">{{ tabStore.tabs.length }}</span>
          <ChevronDown :size="12" class="transition" :class="allTabsOpen ? 'rotate-180' : ''"/>
        </button>
        <div
          v-if="allTabsOpen"
          class="absolute right-0 top-[31px] z-[960] w-[360px] overflow-hidden rounded-md border border-line bg-panel shadow-2xl shadow-black/50"
        >
          <div class="border-b border-line p-2">
            <n-input
              v-model:value="allTabsQuery"
              size="small"
              clearable
              placeholder="搜索标签: 名称 / IP:端口 / 用户名 / 所属层级"
              @keydown="onAllTabsKeydown"
            >
              <template #prefix><Search :size="12" class="text-text-dim"/></template>
            </n-input>
          </div>
          <div class="max-h-[320px] overflow-y-auto p-1">
            <div v-if="!allTabsFiltered.length" class="px-2 py-4 text-center text-[11px] text-text-dim">
              没有匹配的标签
            </div>
            <button
              v-for="t in allTabsFiltered"
              :key="t.key"
              type="button"
              class="flex w-full items-center gap-2 rounded px-2 py-1.5 text-left transition"
              :class="t.key === tabStore.activeKey
                ? 'bg-primary/15 text-text-main'
                : 'text-text-sub hover:bg-white/5 hover:text-text-main'"
              @click="jumpTab(t.key)"
            >
              <span class="h-2 w-2 shrink-0 rounded-full" :class="dotColor(t)"/>
              <span class="min-w-0 flex-1">
                <span class="block truncate text-xs">{{ t.title }}</span>
                <span class="block truncate text-[10px] text-text-dim">{{ tabSubtitle(t) }}</span>
              </span>
              <span v-if="t.key === tabStore.activeKey" class="shrink-0 text-[10px] text-primary">当前</span>
            </button>
          </div>
          <div class="border-t border-line px-2 py-1 text-[10px] text-text-dim">
            Enter 打开首个匹配 · Esc 关闭 · 点击跳转并滚动到可见
          </div>
        </div>
      </div>
    </div>

    <!-- 窗格区: 所有标签的窗格常驻挂载于同一层, 仅切换几何与可见性, 保活远程会话 -->
    <div class="relative min-h-0 flex-1 overflow-hidden bg-term-bg">
      <div
        v-for="it in paneItems"
        :key="it.pane.id"
        class="absolute flex flex-col overflow-hidden border border-line/40"
        :class="[
          it.visible ? '' : 'invisible pointer-events-none',
          multi.active && it.focused ? 'z-[1] ring-1 ring-inset ring-primary' : ''
        ]"
        :style="it.style"
      >
        <div class="min-h-0 flex-1 overflow-hidden">
          <PaneView :pane="it.pane" :active="it.active" :hide-side-panel="it.hideSidePanel"/>
        </div>
        <MultiPaneFooter v-if="multi.active" :pane="it.pane" :focused="it.focused"/>
      </div>
    </div>
    <ContextMenu ref="menuRef"/>
    <HoverInfoCard ref="hoverRef"/>

    <!-- 标签颜色选择(预设 + 自定义) -->
    <NModal
      v-model:show="colorPicker.open"
      preset="card"
      title="设置标签颜色"
      style="width: 360px"
      :bordered="false"
      @update:show="(v: boolean) => !v && (colorPicker.open = false)"
    >
      <div class="mb-3 grid grid-cols-8 gap-2">
        <button
          v-for="c in COLOR_PRESETS"
          :key="c"
          class="h-6 w-6 rounded border border-line"
          :class="colorPicker.color === c ? 'ring-2 ring-primary' : ''"
          :style="{background: c}"
          :title="c"
          @click="colorPicker.color = c"
        />
      </div>
      <div class="flex items-center gap-2">
        <span class="shrink-0 text-xs text-text-dim">自定义</span>
        <input
          v-model="colorPicker.color"
          type="color"
          class="h-7 w-12 cursor-pointer rounded border border-line bg-canvas"
        />
        <input
          v-model="colorPicker.color"
          type="text"
          placeholder="#3D8BFF"
          class="flex-1 rounded border border-line bg-canvas px-2 py-1 text-xs text-text-main outline-none placeholder:text-text-dim focus:border-primary/50"
        />
      </div>
      <template #footer>
        <div class="flex justify-end gap-2">
          <NButton size="small" @click="colorPicker.open = false">取消</NButton>
          <NButton size="small" type="primary" @click="confirmColor">应用</NButton>
        </div>
      </template>
    </NModal>
  </div>
</template>