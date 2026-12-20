<script lang="ts" setup>
/** 多窗口批量执行顶部栏: 状态提示 / 多重粘贴 / 列数切换 / 退出模式。 */
import {ClipboardPaste, Columns2, Layers, X} from 'lucide-vue-next'
import {SYNC_GROUPS, useMultiExecStore} from '@/stores/multiExec'
import type {ColumnPref} from '@/utils/multiLayout'
import {useMultiPaste} from '@/composables/useMultiPaste'

const multi = useMultiExecStore()
const {pasting, pasteToGroup} = useMultiPaste()

const COLUMN_OPTIONS: {value: ColumnPref; label: string; title: string}[] = [
  {value: 'auto', label: '自动', title: '按窗口数自动平铺'},
  {value: 1, label: '1', title: '1 列'},
  {value: 2, label: '2', title: '2 列'},
  {value: 3, label: '3', title: '3 列'},
  {value: 4, label: '4', title: '4 列'}
]
</script>

<template>
  <div class="flex h-[32px] shrink-0 items-center gap-2 border-b border-line bg-panel px-2 text-xs">
    <span class="flex shrink-0 items-center gap-1 font-semibold text-primary">
      <Layers :size="13"/>
      批量执行模式
    </span>
    <span class="shrink-0 text-text-dim">· {{ multi.selectedCount }} 个窗口</span>
    <span class="hidden min-w-0 truncate text-[11px] text-text-dim xl:inline">
      输入同步到同组窗口 · 各组独立
      <template v-for="g in SYNC_GROUPS" :key="g"> · {{ g }}</template>
    </span>
    <div class="ml-auto flex shrink-0 items-center gap-1.5">
      <span class="flex items-center gap-1 text-[11px] text-text-dim">
        <Columns2 :size="12"/>列
      </span>
      <div class="flex items-center overflow-hidden rounded border border-line">
        <button
          v-for="opt in COLUMN_OPTIONS"
          :key="String(opt.value)"
          type="button"
          class="h-5 min-w-[24px] border-r border-line px-1.5 text-[11px] transition-colors last:border-r-0"
          :class="multi.columnPref === opt.value
            ? 'bg-primary/20 text-primary'
            : 'text-text-dim hover:bg-white/5 hover:text-text-main'"
          :title="opt.title"
          @click="multi.setColumnPref(opt.value)"
        >{{ opt.label }}</button>
      </div>
      <button
        type="button"
        class="flex h-6 items-center gap-1 rounded border border-primary/40 bg-primary/15 px-2 text-[11px] text-primary transition-colors hover:bg-primary/25 disabled:opacity-50"
        :disabled="pasting"
        title="粘贴剪贴板内容到当前焦点窗口所在同步组 (Ctrl+Shift+Insert)"
        @click="pasteToGroup"
      >
        <ClipboardPaste :size="12"/>
        多重粘贴
      </button>
      <button
        type="button"
        class="flex h-6 items-center gap-1 rounded border border-line px-2 text-[11px] text-text-sub transition-colors hover:border-danger/50 hover:bg-danger/15 hover:text-danger"
        title="退出批量执行模式(窗口与连接保留)"
        @click="multi.exit()"
      >
        <X :size="12"/>
        退出批量执行模式
      </button>
    </div>
  </div>
</template>
