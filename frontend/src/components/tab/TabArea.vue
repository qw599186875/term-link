<script lang="ts" setup>
import {computed, ref} from 'vue'
import {Columns2, Rows2, X} from 'lucide-vue-next'
import {useTabStore} from '@/stores/tab'
import type {TabItem} from '@/stores/tab'
import ContextMenu from '@/components/common/ContextMenu.vue'
import type {MenuItem} from '@/components/common/ContextMenu.vue'
import PaneView from '@/components/tab/PaneView.vue'

const tabStore = useTabStore()
const menuRef = ref<InstanceType<typeof ContextMenu>>()

const activeTab = computed<TabItem | undefined>(() =>
  tabStore.tabs.find((t) => t.key === tabStore.activeKey)
)

function dotColor(t: TabItem) {
  const anyConnected = t.panes.some((p) => p.status === 'connected')
  const anyConnecting = t.panes.some((p) => p.status === 'connecting')
  if (anyConnected) return 'bg-success'
  if (anyConnecting) return 'bg-warn tl-breathe'
  return 'bg-danger'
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
  items.push(
    {divider: true},
    {label: '关闭标签', icon: X, danger: true, onClick: () => tabStore.closeTab(t.key)}
  )
  void menuRef.value?.show(e, items)
}
</script>

<template>
  <div class="flex h-full w-full flex-col">
    <!-- 标签栏 -->
    <div class="flex h-[32px] shrink-0 items-center border-b border-line bg-panel pl-1">
      <div class="flex h-full min-w-0 flex-1 items-end overflow-x-auto">
        <button
          v-for="t in tabStore.tabs"
          :key="t.key"
          class="group relative flex h-[31px] max-w-[180px] shrink-0 cursor-pointer items-center gap-1.5 border-r border-line px-3 text-xs transition-colors"
          :class="t.key === tabStore.activeKey
            ? 'bg-canvas text-text-main'
            : 'text-text-sub hover:bg-white/5 hover:text-text-main'"
          @click="tabStore.activate(t.key)"
          @contextmenu.prevent="tabContext($event, t)"
        >
          <span class="h-2 w-2 shrink-0 rounded-full" :class="dotColor(t)"/>
          <span class="tl-ellipsis">{{ t.title }}</span>
          <span
            class="ml-1 flex h-4 w-4 shrink-0 items-center justify-center rounded text-text-dim opacity-0 transition group-hover:opacity-100 hover:bg-danger/20 hover:text-danger"
            title="关闭"
            @click.stop="tabStore.closeTab(t.key)"
          >
            <X :size="12"/>
          </span>
        </button>
      </div>
    </div>

    <!-- 窗格区: 所有标签常驻挂载, 仅激活标签可见, 保活远程会话 -->
    <div class="relative min-h-0 flex-1 overflow-hidden bg-[#070A0E]">
      <template v-for="t in tabStore.tabs" :key="t.key">
        <div
          v-if="t.splitDir === 'h' && t.panes.length > 1"
          class="absolute inset-0 flex"
          :class="t.key === tabStore.activeKey ? '' : 'invisible'"
        >
          <div
            v-for="p in t.panes"
            :key="p.id"
            class="h-full flex-1 overflow-hidden border-r border-line/50 last:border-r-0"
          >
            <PaneView :pane="p" :active="t.key === tabStore.activeKey"/>
          </div>
        </div>
        <div
          v-else-if="t.splitDir === 'v' && t.panes.length > 1"
          class="absolute inset-0 flex flex-col"
          :class="t.key === tabStore.activeKey ? '' : 'invisible'"
        >
          <div
            v-for="p in t.panes"
            :key="p.id"
            class="w-full flex-1 overflow-hidden border-b border-line/50 last:border-b-0"
          >
            <PaneView :pane="p" :active="t.key === tabStore.activeKey"/>
          </div>
        </div>
        <div
          v-else
          class="absolute inset-0"
          :class="t.key === tabStore.activeKey ? '' : 'invisible'"
        >
          <PaneView :pane="t.panes[0]" :active="t.key === tabStore.activeKey"/>
        </div>
      </template>
    </div>
    <ContextMenu ref="menuRef"/>
  </div>
</template>
