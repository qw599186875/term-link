<script lang="ts" setup>
import {computed} from 'vue'
import type {Component} from 'vue'
import {ChevronLeft, ChevronRight, File, Folder, Keyboard, Puzzle, Terminal, Trash2} from 'lucide-vue-next'
import SessionTree from '@/components/session/SessionTree.vue'
import CommandTree from '@/components/command/CommandTree.vue'
import MacroTree from '@/components/macro/MacroTree.vue'
import NoteTree from '@/components/note/NoteTree.vue'
import TrashView from '@/components/trash/TrashView.vue'
import PluginTree from '@/components/plugin/PluginTree.vue'
import {useUiStore} from '@/stores/ui'
import {useSessionStore} from '@/stores/session'
import {useTrashStore} from '@/stores/trash'
import {usePluginStore} from '@/stores/plugin'
import type {LeftTab} from '@/stores/ui'

const ui = useUiStore()
const session = useSessionStore()
const trash = useTrashStore()
const plugin = usePluginStore()

const tabs: {key: LeftTab; label: string; icon: Component}[] = [
  {key: 'session', label: '会话', icon: Folder},
  {key: 'command', label: '命令', icon: Terminal},
  {key: 'macro', label: '宏', icon: Keyboard},
  {key: 'note', label: '笔记', icon: File},
  {key: 'plugin', label: '插件', icon: Puzzle},
  {key: 'trash', label: '回收站', icon: Trash2}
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
    case 'plugin': {
      const enabled = plugin.plugins.filter((p) => p.approved && p.enabled).length
      return plugin.plugins.length ? `${enabled} 个已启用 / 共 ${plugin.plugins.length} 个` : '暂无已安装插件'
    }
    case 'trash':
      return trash.entries.length ? `${trash.entries.length} 项在回收站` : '回收站为空'
    default:
      return ''
  }
})

/** 切换左侧分类: 面板收起时先自动展开; 内容区 v-show 常驻, 保留搜索/展开/选中状态。 */
function selectTab(k: LeftTab) {
  if (ui.leftTab !== k) ui.setLeftTab(k)
  if (k === 'trash') void trash.load() // 进入回收站时刷新一次列表
  if (k === 'plugin') void plugin.init()
  if (ui.leftCollapsed) ui.toggleLeft()
}
</script>

<template>
  <!-- 左侧整体: 图标+文字竖排 tab 条 + 树形面板区(内容常驻 v-show, 保留各树状态) -->
  <div class="flex h-full shrink-0">
    <!-- 竖排 tab 条 -->
    <div class="flex w-[56px] shrink-0 flex-col items-center border-r border-line bg-raised py-1.5">
      <button
        v-for="t in tabs"
        :key="t.key"
        class="mb-1 flex h-[46px] w-[52px] flex-col items-center justify-center gap-0.5 rounded-md text-[10px] leading-none transition-all"
        :class="ui.leftTab === t.key
          ? 'bg-primary/20 text-primary ring-1 ring-primary/40'
          : 'text-text-dim hover:bg-white/10 hover:text-text-main'"
        :title="t.label"
        @click="selectTab(t.key)"
      >
        <component :is="t.icon" :size="17"/>
        <span>{{ t.label }}</span>
      </button>
      <button
        class="mt-auto mb-1 flex h-[40px] w-[52px] flex-col items-center justify-center gap-0.5 rounded-md text-[10px] leading-none text-text-dim hover:bg-white/10 hover:text-text-main"
        :title="ui.leftCollapsed ? '展开面板' : '收起面板'"
        @click="ui.toggleLeft"
      >
        <ChevronRight v-if="ui.leftCollapsed" :size="16"/>
        <ChevronLeft v-else :size="16"/>
        <span>{{ ui.leftCollapsed ? '展开' : '收起' }}</span>
      </button>
    </div>

    <!-- 树形面板区: 4 个分类全部常驻挂载, 切换仅改显示 -->
    <div
      v-show="!ui.leftCollapsed"
      class="flex w-[240px] flex-col border-r border-line bg-panel"
    >
      <div v-show="ui.leftTab === 'session'" class="min-h-0 flex-1">
        <SessionTree/>
      </div>
      <div v-show="ui.leftTab === 'command'" class="min-h-0 flex-1">
        <CommandTree/>
      </div>
      <div v-show="ui.leftTab === 'macro'" class="min-h-0 flex-1">
        <MacroTree/>
      </div>
      <div v-show="ui.leftTab === 'note'" class="min-h-0 flex-1">
        <NoteTree/>
      </div>
      <div v-show="ui.leftTab === 'plugin'" class="min-h-0 flex-1">
        <PluginTree/>
      </div>
      <div v-show="ui.leftTab === 'trash'" class="min-h-0 flex-1">
        <TrashView/>
      </div>
      <div class="shrink-0 border-t border-line px-3 py-1.5 text-[11px] text-text-dim">
        {{ statText }}
      </div>
    </div>
  </div>
</template>
