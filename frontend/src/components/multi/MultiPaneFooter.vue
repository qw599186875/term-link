<script lang="ts" setup>
/** 单个平铺窗口底部控制条: 标题 / 同步分组 A-D / 排除独立。 */
import {computed} from 'vue'
import {SYNC_GROUPS, useMultiExecStore} from '@/stores/multiExec'
import type {SyncGroup} from '@/stores/multiExec'
import type {TabPane} from '@/stores/tab'

const props = defineProps<{pane: TabPane; focused: boolean}>()
const multi = useMultiExecStore()

const cfg = computed(() => multi.configOf(props.pane.id))

/** 分组配色全部走主题语义色, 切换皮肤保持一致。 */
const GROUP_ACTIVE_CLASS: Record<SyncGroup, string> = {
  A: 'border-primary/60 bg-primary/20 text-primary',
  B: 'border-accent/60 bg-accent/20 text-accent',
  C: 'border-violet/60 bg-violet/20 text-violet',
  D: 'border-warn/60 bg-warn/20 text-warn'
}

function dotClass(): string {
  if (props.pane.status === 'connected') return 'bg-success'
  if (props.pane.status === 'connecting') return 'bg-warn tl-breathe'
  return 'bg-danger'
}
</script>

<template>
  <div
    class="flex h-[24px] shrink-0 items-center gap-1.5 border-t border-line bg-panel px-1.5 text-[11px] select-none"
  >
    <span class="h-1.5 w-1.5 shrink-0 rounded-full" :class="dotClass()"/>
    <span
      class="min-w-0 flex-1 truncate"
      :class="focused ? 'text-primary' : 'text-text-main'"
      :title="pane.title"
    >{{ pane.title }}</span>
    <span class="shrink-0 text-[10px] text-text-dim">组</span>
    <div class="flex shrink-0 items-center gap-0.5">
      <button
        v-for="g in SYNC_GROUPS"
        :key="g"
        type="button"
        class="flex h-4 w-4 items-center justify-center rounded border text-[10px] leading-none transition-colors"
        :class="[
          cfg.group === g && !cfg.excluded ? GROUP_ACTIVE_CLASS[g] : 'border-line text-text-dim hover:bg-white/5 hover:text-text-main',
          cfg.excluded ? 'cursor-not-allowed opacity-40' : ''
        ]"
        :disabled="cfg.excluded"
        :title="cfg.excluded ? '已排除, 取消排除后可切换分组' : `同步分组 ${g}`"
        @click="multi.setGroup(pane.id, g)"
      >{{ g }}</button>
    </div>
    <label
      class="ml-1 flex shrink-0 cursor-pointer items-center gap-1 text-text-sub hover:text-text-main"
      title="排除后该窗口独立: 不发送也不接收输入同步与多重粘贴"
    >
      <input
        type="checkbox"
        class="h-3 w-3 cursor-pointer accent-primary"
        :checked="cfg.excluded"
        @change="multi.setExcluded(pane.id, ($event.target as HTMLInputElement).checked)"
      >
      <span :class="cfg.excluded ? 'text-warn' : ''">排除</span>
    </label>
  </div>
</template>
