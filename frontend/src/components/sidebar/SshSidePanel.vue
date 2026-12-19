<script lang="ts" setup>
import {computed, ref} from 'vue'
import {Bot, FolderOpen, FolderSync, Zap} from 'lucide-vue-next'
import SftpPanel from '@/components/sftp/SftpPanel.vue'
import LocalMappingPanel from '@/components/sidebar/LocalMappingPanel.vue'
import QuickPanel from '@/components/sidebar/QuickPanel.vue'
import SshAIAssistPanel from '@/components/sidebar/SshAIAssistPanel.vue'
import ResizableSplit from '@/components/common/ResizableSplit.vue'
import {useUiStore} from '@/stores/ui'

type TabKey = 'sftp' | 'map' | 'quick' | 'ai'
const tab = ref<TabKey>('sftp')
const ui = useUiStore()
/** SFTP 面板当前停留的远端目录(供「文件映射」上传目标联动) */
const sftpDir = ref('')

const tabs: {key: TabKey; label: string; icon: typeof FolderOpen; title: string}[] = [
  {key: 'sftp', label: 'SFTP', icon: FolderOpen, title: '文件管理(SFTP)'},
  {key: 'map', label: '映射', icon: FolderSync, title: '文件映射(关联本机文件/文件夹快捷入口)'},
  {key: 'quick', label: '快速', icon: Zap, title: '快速处理(命令/宏/笔记快捷入口)'},
  {key: 'ai', label: 'AI', icon: Bot, title: 'AI 助手'}
]

defineProps<{
  sessionId: string
  connId?: string
  /** 取当前终端最近输出(AI 助手上下文, 由 TerminalView 提供) */
  getTerminalContext?: () => string
  /** 命令填入终端后聚焦终端(由 TerminalView 提供) */
  focusTerminal?: () => void
}>()

const visible = computed(() => ui.sftpPanelVisible)
const contentWidth = computed(() => ui.sftpPanelWidth)

/** 激活态：仅当面板展开且为当前 tab（与原版折叠时无高亮一致）。 */
function isActive(k: TabKey): boolean {
  return visible.value && tab.value === k
}

function selectTab(k: TabKey) {
  if (visible.value && tab.value === k) {
    // 再次点击当前 tab → 折叠为仅竖条
    ui.toggleSftpPanel()
  } else {
    tab.value = k
    if (!visible.value) ui.toggleSftpPanel()
  }
}
</script>

<template>
  <div class="flex h-full shrink-0 items-stretch">
    <!-- 拖拽把手(仅展开, 常驻挂载); 右停靠面板, reverse 使拖动方向跟随鼠标 -->
    <ResizableSplit
      v-show="visible"
      orientation="h"
      :model-value="ui.sftpPanelWidth"
      storage-key="sftpWidth"
      :min="280"
      :max="900"
      reverse
      @update:model-value="ui.setSftpPanelWidth($event)"
    />

    <!-- 内容面板(常驻挂载, v-show 仅控制显隐, 保留文件路径/列表等状态) -->
    <div
      v-show="visible"
      class="flex h-full min-w-0 flex-col border-l border-line bg-panel"
      :style="{width: contentWidth + 'px'}"
    >
      <!-- SFTP 内容: 始终挂载, 避免切换 tab / 折叠后重新加载回根路径 -->
      <div v-show="tab === 'sftp'" class="h-full min-h-0 flex-1 overflow-hidden">
        <SftpPanel :session-id="sessionId" :conn-id="connId" @dir-change="sftpDir = $event"/>
      </div>
      <!-- 文件映射: 本机文件/文件夹快捷入口, 随会话持久化 -->
      <div v-show="tab === 'map'" class="h-full min-h-0 flex-1 overflow-hidden">
        <LocalMappingPanel
          :session-id="sessionId"
          :conn-id="connId"
          :remote-dir="sftpDir"
          @need-sftp="tab = 'sftp'"
        />
      </div>
      <!-- 快速处理: 数据存于会话配置, 切换 tab 不丢状态 -->
      <div v-show="tab === 'quick'" class="h-full min-h-0 flex-1 overflow-hidden">
        <QuickPanel :session-id="sessionId" :conn-id="connId"/>
      </div>
      <!-- AI 助手: 建议模式(只生成命令) / 标准模式(直接执行, 危险命令二次确认) -->
      <div v-show="tab === 'ai'" class="h-full min-h-0 flex-1 overflow-hidden">
        <SshAIAssistPanel
          :session-id="sessionId"
          :conn-id="connId"
          :get-terminal-context="getTerminalContext"
          :focus-terminal="focusTerminal"
        />
      </div>
    </div>

    <!-- 最右缘垂直 tab 条(恒显) -->
    <div
      class="flex w-[36px] shrink-0 flex-col items-stretch border-l border-line bg-panel py-2"
      title="SFTP / 映射 / 快速 / AI 切换"
    >
      <button
        v-for="t in tabs"
        :key="t.key"
        class="vtab"
        :class="isActive(t.key) ? 'active' : ''"
        :title="t.title"
        @click="selectTab(t.key)"
      >
        <component :is="t.icon" :size="15"/>
        <span>{{ t.label }}</span>
      </button>
    </div>
  </div>
</template>

<style scoped>
.vtab {
  position: relative;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 3px;
  width: 100%;
  height: 48px;
  flex: none;
  background: transparent;
  border: 0;
  border-left: 2px solid transparent;
  color: var(--tl-text-sub);
  cursor: pointer;
  user-select: none;
}
.vtab span {
  font-size: 10px;
  line-height: 1;
}
.vtab:hover {
  color: var(--tl-text-main);
  background: rgba(255, 255, 255, 0.05);
}
.vtab.active {
  border-left-color: var(--tl-primary);
  background: linear-gradient(90deg, rgb(var(--tl-primary-rgb) / 0.16), rgb(var(--tl-primary-rgb) / 0.04));
  color: var(--tl-primary);
}
</style>