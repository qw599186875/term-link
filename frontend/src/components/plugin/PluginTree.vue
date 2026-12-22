<script lang="ts" setup>
/**
 * 左侧栏「插件」分类: 列出已安装插件与运行状态,
 * 点击已启用插件的面板直接在标签区打开, 未授权/已禁用的插件引导到插件管理弹窗。
 */
import {onMounted} from 'vue'
import {useMessage} from 'naive-ui'
import {ChevronRight, Puzzle, RefreshCw, Settings2} from 'lucide-vue-next'
import {usePluginStore} from '@/stores/plugin'
import {pluginStatusDotClass, pluginStatusText, pluginStatusTextClass} from '@/utils/pluginSchema'

const plugin = usePluginStore()
const message = useMessage()

async function openPanel(pluginID: string, panelID: string, approved: boolean, enabled: boolean) {
  if (!approved || !enabled) {
    plugin.openManager(pluginID)
    return
  }
  try {
    // 按「用户覆盖 > 清单声明 > tab」打开标签页或独立窗口, 打开窗口失败时提示。
    await plugin.openPanel(pluginID, panelID)
  } catch (e) {
    message.error(String(e))
  }
}

onMounted(() => {
  void plugin.init()
})
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <!-- 顶部工具条 -->
    <div class="flex h-8 shrink-0 items-center gap-1 border-b border-line px-2">
      <span class="text-[11px] font-semibold text-text-sub">插件</span>
      <span class="text-[10px] text-text-dim">{{ plugin.plugins.length }}</span>
      <div class="ml-auto flex items-center gap-0.5">
        <button
          class="rounded p-0.5 text-text-dim hover:bg-white/10 hover:text-text-main"
          title="刷新插件列表"
          @click="plugin.refresh()"
        >
          <RefreshCw :size="13" :class="plugin.loading ? 'animate-spin' : ''"/>
        </button>
        <button
          class="rounded p-0.5 text-text-dim hover:bg-white/10 hover:text-text-main"
          title="插件管理（授权/启停/导入/卸载/日志）"
          @click="plugin.openManager()"
        >
          <Settings2 :size="13"/>
        </button>
      </div>
    </div>

    <!-- 列表区 -->
    <div class="min-h-0 flex-1 overflow-y-auto p-1.5">
      <div
        v-if="plugin.lastError"
        class="mb-1.5 rounded border border-danger/40 bg-danger/10 px-2 py-1.5 text-[11px] text-danger"
      >
        加载插件列表失败: {{ plugin.lastError }}
        <button class="ml-1 underline hover:no-underline" @click="plugin.refresh()">重试</button>
      </div>

      <div
        v-if="plugin.loaded && !plugin.plugins.length"
        class="rounded border border-dashed border-line px-2 py-4 text-center text-[11px] text-text-dim"
      >
        暂无已安装插件<br/>
        <button class="mt-1 text-primary hover:underline" @click="plugin.openManager()">打开插件管理导入…</button>
      </div>

      <div
        v-for="p in plugin.plugins"
        :key="p.id"
        class="mb-1.5 rounded-md border border-line bg-canvas/40 p-1.5"
      >
        <!-- 名称 + 版本 + 状态 -->
        <div class="flex items-center gap-1.5">
          <span class="h-1.5 w-1.5 shrink-0 rounded-full" :class="pluginStatusDotClass(p.status)"/>
          <span class="min-w-0 flex-1 truncate text-[12px] font-medium text-text-main" :title="p.name">{{ p.name }}</span>
          <span class="shrink-0 rounded bg-white/5 px-1 text-[10px] text-text-dim">v{{ p.version }}</span>
        </div>
        <div class="mt-0.5 flex items-center gap-1.5 text-[10px]">
          <span :class="pluginStatusTextClass(p.status)">{{ pluginStatusText(p.status) }}</span>
          <span v-if="p.builtin" class="rounded bg-primary/10 px-1 text-primary">内置</span>
          <span v-if="!p.approved" class="rounded bg-warn/10 px-1 text-warn">待授权</span>
          <span v-else-if="!p.enabled" class="rounded bg-white/5 px-1 text-text-dim">已禁用</span>
          <span v-if="p.lastError" class="min-w-0 flex-1 truncate text-right text-danger" :title="p.lastError">
            {{ p.lastError }}
          </span>
        </div>
        <div v-if="p.description" class="mt-1 truncate text-[10px] text-text-dim" :title="p.description">
          {{ p.description }}
        </div>

        <!-- 面板入口(仅已授权且启用时可用) -->
        <div
          v-if="p.approved && p.enabled && p.panels?.length"
          class="mt-1 space-y-0.5 border-t border-line/60 pt-1"
        >
          <button
            v-for="panel in p.panels"
            :key="panel.id"
            class="flex w-full items-center gap-1 rounded px-1 py-1 text-left text-[11px] text-text-sub transition-colors hover:bg-primary/10 hover:text-primary"
            :title="`打开面板: ${panel.title}（${panel.effectiveOpenLocation === 'window' ? '独立窗口' : '标签页'}）`"
            @click="openPanel(p.id, panel.id, p.approved, p.enabled)"
          >
            <Puzzle :size="12" class="shrink-0"/>
            <span class="min-w-0 flex-1 truncate">{{ panel.title }}</span>
            <span
              v-if="panel.ui?.type === 'web'"
              class="shrink-0 rounded bg-primary/10 px-1 text-[9px] leading-4 text-primary"
              title="内嵌网页面板(iframe)"
            >网页</span>
            <ChevronRight :size="12" class="shrink-0 opacity-50"/>
          </button>
        </div>
        <button
          v-else-if="!p.approved || !p.enabled"
          class="mt-1 w-full rounded border border-line px-1.5 py-1 text-[10px] text-text-sub transition-colors hover:border-primary/50 hover:text-primary"
          @click="plugin.openManager(p.id)"
        >
          {{ !p.approved ? '授权并启用…' : '已禁用 · 去启用…' }}
        </button>
      </div>
    </div>
  </div>
</template>
