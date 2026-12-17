<script lang="ts" setup>
/**
 * 监控-指标不可用提示条(折叠/可关闭)。
 * 默认只显示一行「N 项指标不可用（inode、ipmi） 展开」, 展开后逐项给出原因与原始错误摘要;
 * 关闭由父级记录(按连接), 重新开启监控/断开重连后重新展示。
 */
import {computed, ref, watch} from 'vue'
import {AlertTriangle, ChevronDown, ChevronRight, X} from 'lucide-vue-next'
import type {model} from '@/bridge/models'

const props = defineProps<{
  /** 不可用指标段 key 列表(与后端 unavailable 字段一致) */
  sections: string[]
  /** 诊断明细(旧后端可能没有该字段, 此时仅按 section 展示) */
  details?: model.UnavailableItem[]
}>()
const emit = defineEmits<{'dismiss': []}>()

const sectionLabels: Record<string, string> = {
  cpu: 'CPU', memory: '内存', uptime: '负载/运行时长', disk: '磁盘', inode: 'inode',
  network: '网络', processes: '进程', services: '服务', nics: '网卡', ports: '端口',
  firewall: '防火墙', system: '系统信息', hardware: '硬件设备', ipmi: 'IPMI'
}
const reasonLabels: Record<string, string> = {
  permission: '权限不足',
  'missing-command': '缺少命令',
  unsupported: '系统/文件系统不支持',
  'parse-failed': '输出解析失败',
  'no-data': '未采集到数据'
}

const expanded = ref(false)
/** 防止明细为空时展开无内容 */
const hasDetails = computed(() => (props.details || []).length > 0)
/** 展开时展示的条目: 优先用明细, 无明细则回退为 section 列表 */
const items = computed(() => {
  if (hasDetails.value) return props.details!
  return props.sections.map((s) => ({section: s, reason: 'no-data', detail: ''}))
})
const summary = computed(() => props.sections.map((s) => sectionLabels[s] || s).join('、'))

// 指标段列表变化(重新采样)时若不再有明细则收起, 避免停留在空展开态
watch(() => props.sections.join(','), () => {
  if (!hasDetails.value) expanded.value = false
})

function labelOf(section: string): string {
  return sectionLabels[section] || section
}
function reasonOf(reason: string): string {
  return reasonLabels[reason] || '未采集到数据'
}
</script>

<template>
  <div class="mb-1.5 rounded border border-warn/40 bg-warn/10 text-[10px] text-warn">
    <div class="flex items-center gap-1.5 px-2 py-1">
      <AlertTriangle :size="11" class="shrink-0"/>
      <span class="shrink-0">{{ sections.length }} 项指标不可用（{{ summary }}）</span>
      <button
        class="ml-1 flex shrink-0 items-center gap-0.5 text-warn/90 hover:text-warn"
        :title="expanded ? '收起原因' : '展开查看原因'"
        @click="expanded = !expanded"
      >
        {{ expanded ? '收起' : '展开' }}
        <ChevronDown v-if="expanded" :size="11"/>
        <ChevronRight v-else :size="11"/>
      </button>
      <span class="min-w-0 flex-1"/>
      <button class="shrink-0 rounded p-0.5 text-warn/80 hover:bg-warn/15 hover:text-warn" title="关闭提示(本次连接内不再弹出)" @click="emit('dismiss')">
        <X :size="11"/>
      </button>
    </div>
    <div v-if="expanded" class="space-y-0.5 border-t border-warn/25 px-2 py-1 text-text-2">
      <div v-for="it in items" :key="it.section" class="flex items-start gap-1.5 leading-4">
        <span class="w-[92px] shrink-0 truncate font-semibold text-text-main" :title="labelOf(it.section)">{{ labelOf(it.section) }}</span>
        <span class="w-[104px] shrink-0 text-warn">{{ reasonOf(it.reason) }}</span>
        <span class="min-w-0 flex-1 break-all text-text-sub">{{ it.detail || '未返回详细原因' }}</span>
      </div>
      <div class="pt-0.5 text-[9px] text-text-dim">不可用指标已在对应页面自动隐藏或提示, 不影响其余指标采集。</div>
    </div>
  </div>
</template>
