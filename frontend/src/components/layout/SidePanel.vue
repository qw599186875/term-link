<script lang="ts" setup>
import {computed} from 'vue'
import type {Component} from 'vue'
import {ChevronLeft, ChevronRight, File, Folder, Keyboard, Terminal} from 'lucide-vue-next'
import SessionTree from '@/components/session/SessionTree.vue'
import CommandTree from '@/components/command/CommandTree.vue'
import MacroTree from '@/components/macro/MacroTree.vue'
import NoteTree from '@/components/note/NoteTree.vue'
import {useUiStore} from '@/stores/ui'
import {useSessionStore} from '@/stores/session'
import type {LeftTab} from '@/stores/ui'

const ui = useUiStore()
const session = useSessionStore()

const tabs: {key: LeftTab; label: string; icon: Component}[] = [
  {key: 'session', label: '会话', icon: Folder},
  {key: 'command', label: '命令', icon: Terminal},
  {key: 'macro', label: '宏', icon: Keyboard},
  {key: 'note', label: '笔记', icon: File}
]

const statText = computed(() => {
  switch (ui.leftTab) {
    case 'session':
      return `${session.sessions.length} 个会话 / ${session.folders.length} 个文件夹`
    case 'command':
      return `${session.commands.length} 条命令`
    case 'macro':
      return `${session.macros.length} 个宏`
    case 'note':
      return `${session.notes.length} 篇笔记`
    default:
      return ''
  }
})
</script>

<template>
  <!-- 左侧整体: 垂直图标栏 + 树形面板区(单一根, 保证不参与外层 flex 拆项) -->
  <div class="flex h-full shrink-0">
    <!-- 垂直图标栏 -->
    <div class="flex w-[52px] flex-col items-center border-r border-line bg-raised py-1.5">
      <button
        v-for="t in tabs"
        :key="t.key"
        class="mb-1 flex h-[44px] w-[44px] items-center justify-center rounded-md transition-all"
        :class="ui.leftTab === t.key
          ? 'bg-primary/20 text-primary ring-1 ring-primary/40'
          : 'text-text-dim hover:bg-white/10 hover:text-text-main'"
        :title="t.label"
        @click="ui.setLeftTab(t.key)"
      >
        <component :is="t.icon" :size="20"/>
      </button>
      <button
        class="mt-auto mb-1 flex h-[44px] w-[44px] items-center justify-center rounded-md text-text-dim hover:bg-white/10 hover:text-text-main"
        :title="ui.leftCollapsed ? '展开面板' : '收起面板'"
        @click="ui.toggleLeft"
      >
        <ChevronRight v-if="ui.leftCollapsed" :size="18"/>
        <ChevronLeft v-else :size="18"/>
      </button>
    </div>

    <!-- 树形面板区 -->
    <div
      v-show="!ui.leftCollapsed"
      class="flex w-[232px] flex-col border-r border-line bg-panel"
    >
      <!-- 顶栏: 4 个分类标签 -->
      <div class="flex h-[34px] shrink-0 items-center gap-1 overflow-x-auto border-b border-line px-2">
        <button
          v-for="t in tabs"
          :key="t.key"
          class="flex shrink-0 items-center gap-1 rounded px-2 py-1 text-xs transition"
          :class="ui.leftTab === t.key
            ? 'bg-primary/15 text-primary font-semibold'
            : 'text-text-sub hover:bg-white/5 hover:text-text-main'"
          @click="ui.setLeftTab(t.key)"
        >{{ t.label }}</button>
      </div>
      <div v-if="ui.leftTab === 'session'" class="min-h-0 flex-1">
        <SessionTree/>
      </div>
      <div v-else-if="ui.leftTab === 'command'" class="min-h-0 flex-1">
        <CommandTree/>
      </div>
      <div v-else-if="ui.leftTab === 'macro'" class="min-h-0 flex-1">
        <MacroTree/>
      </div>
      <div v-else class="min-h-0 flex-1">
        <NoteTree/>
      </div>
      <div class="shrink-0 border-t border-line px-3 py-2 text-[11px] text-text-dim">
        {{ statText }}
      </div>
    </div>
  </div>
</template>