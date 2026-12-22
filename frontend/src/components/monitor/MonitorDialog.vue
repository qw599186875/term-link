<script lang="ts" setup>
/**
 * 「工具→远程监控」入口弹窗: 选择已连接的 SSH 会话后打开独立监控窗口(同进程原生窗口)。
 * 详情采集与页签切换只在独立窗口中进行, 主窗口仅保留底部简版监控条。
 */
import {computed, ref, watch} from 'vue'
import {NButton, NSelect, useMessage} from 'naive-ui'
import {MonitorWindowOpen} from '@/bridge'
import {useTabStore} from '@/stores/tab'
import ModalFrame from '@/components/common/ModalFrame.vue'

const props = defineProps<{show: boolean}>()
const emit = defineEmits<{'update:show': [v: boolean]}>()

const tabStore = useTabStore()
const message = useMessage()

const target = ref('')
const opening = ref(false)

/** 可监控目标: 已连接且协议为 SSH 的终端窗格(connId 即 pane.id)。 */
const targets = computed(() => {
  const out: {label: string; value: string; sessionId: string; title: string}[] = []
  for (const t of tabStore.tabs) {
    const p = t.panes[0]
    if (!p || p.kind !== 'session' || p.status !== 'connected') continue
    if (p.protocol && p.protocol !== 'ssh') continue
    out.push({label: t.title, value: p.id, sessionId: p.sessionId || p.id, title: t.title})
  }
  return out
})

watch(() => props.show, (open) => {
  if (open && !targets.value.some((t) => t.value === target.value)) {
    target.value = targets.value[0]?.value || ''
  }
})

async function openWindow() {
  const t = targets.value.find((x) => x.value === target.value)
  if (!t) {
    message.warning('请选择已连接的 SSH 会话')
    return
  }
  if (opening.value) return
  opening.value = true
  try {
    await MonitorWindowOpen(t.value, t.sessionId, t.title)
    emit('update:show', false)
  } catch (e) {
    message.error('打开监控窗口失败: ' + String(e).slice(0, 400))
  } finally {
    opening.value = false
  }
}
</script>

<template>
  <ModalFrame
    :show="props.show"
    title="远程监控"
    :width="520"
    @update:show="(v: boolean) => emit('update:show', v)"
  >
    <div class="flex flex-col gap-2 text-[11px]">
      <div class="text-text-dim">监控详情将在独立窗口中打开(与主窗口底部简版监控条互不干涉), 关闭窗口即停止该窗口采样。</div>
      <div class="flex items-center gap-2">
        <span class="shrink-0 text-text-sub">目标会话</span>
        <NSelect
          :value="target || null"
          :options="targets"
          placeholder="选择已连接的 SSH 会话"
          class="min-w-0 flex-1"
          size="small"
          @update:value="(v: string) => (target = v)"
        />
      </div>
      <div v-if="!targets.length" class="rounded border border-warn/40 bg-warn/10 px-2 py-1.5 text-[10px] text-warn">
        当前没有已连接的 SSH 会话, 请先连接服务器。
      </div>
    </div>
    <template #footer>
      <div class="flex items-center justify-end gap-2">
        <NButton size="small" @click="emit('update:show', false)">取消</NButton>
        <NButton size="small" type="primary" :loading="opening" :disabled="!targets.length" @click="openWindow">打开监控窗口</NButton>
      </div>
    </template>
  </ModalFrame>
</template>
