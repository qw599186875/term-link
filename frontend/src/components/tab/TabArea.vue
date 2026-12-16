<script lang="ts" setup>
import {computed, nextTick, ref} from 'vue'
import {
  ArrowLeftToLine, ArrowRightToLine, Columns2, Copy, Layers, Palette, Pencil, PlugZap,
  Rows2, X
} from 'lucide-vue-next'
import {NModal, NButton, useMessage} from 'naive-ui'
import {useTabStore} from '@/stores/tab'
import type {TabItem, TabPane} from '@/stores/tab'
import {useMultiExecStore} from '@/stores/multiExec'
import ContextMenu from '@/components/common/ContextMenu.vue'
import type {MenuItem} from '@/components/common/ContextMenu.vue'
import PaneView from '@/components/tab/PaneView.vue'
import MultiExecToolbar from '@/components/multi/MultiExecToolbar.vue'
import MultiPaneFooter from '@/components/multi/MultiPaneFooter.vue'
import {cellStyle} from '@/utils/multiLayout'
import {promptForInput} from '@/utils/prompt'
import {useTabClose} from '@/composables/useTabClose'

const tabStore = useTabStore()
const multi = useMultiExecStore()
const {closeTab: closeTabWithConfirm, closeTabs} = useTabClose()
const menuRef = ref<InstanceType<typeof ContextMenu>>()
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
    items.push({divider: true}, {
      label: '重新连接',
      icon: PlugZap,
      onClick: () => {
        for (const p of stoppedSshPanes) tabStore.requestReconnect(p.id)
      }
    })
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
    <div v-else class="flex h-[32px] shrink-0 items-center border-b border-line bg-panel pl-1">
      <div class="flex h-full min-w-0 flex-1 items-end overflow-x-auto">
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