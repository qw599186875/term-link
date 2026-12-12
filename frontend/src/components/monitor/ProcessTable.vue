<script lang="ts" setup>
import {computed, ref} from 'vue'
import {Pin, Search} from 'lucide-vue-next'
import {fmtBytes} from '@/utils/monfmt'
import {model} from '../../../wailsjs/go/models'

type ProcessInfo = model.ProcessInfo

const props = defineProps<{processes: ProcessInfo[]; loading?: boolean; pins?: string[]}>()
const emit = defineEmits<{
  /** 切换某个进程名的置顶状态(按会话持久化)。 */
  'toggle-pin': [name: string]
}>()

const kw = ref('')
const sortKey = ref<'cpu' | 'mem'>('cpu')
const sortAsc = ref(false)

/** 置顶集合: 进程名(comm) 相同的所有进程一起置顶。 */
const pinSet = computed(() => new Set(props.pins || []))

const rows = computed(() => {
  const q = kw.value.trim().toLowerCase()
  const list = props.processes.filter(
    (p) =>
      !q ||
      String(p.pid).includes(q) ||
      (p.command || '').toLowerCase().includes(q) ||
      (p.name || '').toLowerCase().includes(q) ||
      (p.user || '').toLowerCase().includes(q)
  )
  const key = sortKey.value
  return [...list].sort((a, b) => {
    // 置顶项始终在最前, 置顶组内仍按所选列排序
    const pa = pinSet.value.has(a.name)
    const pb = pinSet.value.has(b.name)
    if (pa !== pb) return pa ? -1 : 1
    const d = (a[key] ?? 0) - (b[key] ?? 0)
    return sortAsc.value ? d : -d
  })
})

function toggleSort(k: 'cpu' | 'mem') {
  if (sortKey.value === k) sortAsc.value = !sortAsc.value
  else {
    sortKey.value = k
    sortAsc.value = false
  }
}

function sortIcon(k: 'cpu' | 'mem') {
  if (sortKey.value !== k) return ''
  return sortAsc.value ? '↑' : '↓'
}

/** 进程名可置顶(空名不显示按钮, 避免产生无意义置顶项)。 */
function togglePin(p: ProcessInfo) {
  if (!p.name) return
  emit('toggle-pin', p.name)
}
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <!-- 搜索/说明 -->
    <div class="mb-1.5 flex items-center gap-1.5">
      <div class="relative">
        <Search :size="11" class="pointer-events-none absolute left-1.5 top-1/2 -translate-y-1/2 text-text-dim"/>
        <input
          v-model="kw"
          class="h-5.5 w-44 rounded border border-line bg-canvas py-0.5 pl-6 pr-2 text-[11px] text-text-main outline-none placeholder:text-text-dim focus:border-primary/50"
          style="height: 22px"
          placeholder="过滤 PID/进程名/用户/命令…"
        />
      </div>
      <span class="text-[10px] text-text-dim">共 {{ rows.length }} 个进程</span>
      <span v-if="pins?.length" class="text-[10px] text-primary">置顶 {{ pins.length }} 项</span>
      <button
        v-if="loading"
        class="ml-auto flex items-center gap-1 text-[10px] text-text-dim"
      >
        <span class="h-1.5 w-1.5 animate-pulse rounded-full bg-primary"/> 采集中
      </button>
    </div>

    <!-- 表头 -->
    <div class="flex items-center gap-1 rounded border border-line bg-raised/60 px-2 py-1 text-[10px] text-text-dim">
      <span class="w-4 shrink-0"/>
      <span class="w-6 shrink-0 text-right">#</span>
      <span class="w-10 shrink-0 text-right cursor-pointer select-none hover:text-text-main" @click="toggleSort('cpu')">CPU {{ sortIcon('cpu') }}</span>
      <span class="w-10 shrink-0 text-right cursor-pointer select-none hover:text-text-main" @click="toggleSort('mem')">MEM {{ sortIcon('mem') }}</span>
      <span class="w-12 shrink-0 text-right">PID</span>
      <span class="w-12 shrink-0 text-right">RSS</span>
      <span class="w-10 shrink-0 text-center">状态</span>
      <span class="w-14 shrink-0 text-right">运行时长</span>
      <span class="min-w-0 flex-1 truncate text-left">进程名</span>
      <span class="w-12 shrink-0 truncate text-left">用户</span>
      <span class="min-w-0 flex-[2] truncate text-left">命令</span>
    </div>

    <!-- 数据 -->
    <div class="min-h-0 flex-1 overflow-y-auto">
      <div
        v-for="(p, i) in rows"
        :key="p.pid"
        class="flex items-center gap-1 rounded border-b border-line/30 px-2 py-[3px] text-[11px] hover:bg-white/5"
        :class="pinSet.has(p.name) ? 'bg-primary/5' : ''"
        :title="p.command"
      >
        <button
          class="flex w-4 shrink-0 items-center justify-center rounded text-text-dim hover:text-primary"
          :class="pinSet.has(p.name) ? 'text-primary' : ''"
          :title="pinSet.has(p.name) ? '取消置顶' : '置顶该进程名'"
          @click.stop="togglePin(p)"
        ><Pin :size="10" :fill="pinSet.has(p.name) ? 'currentColor' : 'none'"/></button>
        <span class="w-6 shrink-0 text-right text-text-dim">{{ i + 1 }}</span>
        <span class="w-10 shrink-0 text-right" :class="(p.cpu ?? 0) > 5 ? 'text-danger' : 'text-text-2'">{{ (p.cpu ?? 0).toFixed(1) }}%</span>
        <span class="w-10 shrink-0 text-right text-text-2">{{ (p.mem ?? 0).toFixed(1) }}%</span>
        <span class="w-12 shrink-0 text-right text-text-2">{{ p.pid }}</span>
        <span class="w-12 shrink-0 text-right text-text-sub">{{ fmtBytes((p.rssKb || 0) * 1024) }}</span>
        <span class="w-10 shrink-0 text-center">
          <span class="rounded px-1 text-[9px]" :class="(p.state || '').startsWith('R') ? 'bg-success/15 text-success' : 'text-text-dim'">{{ p.state || '-' }}</span>
        </span>
        <span class="w-14 shrink-0 text-right text-text-dim">{{ p.elapsed || '-' }}</span>
        <span class="min-w-0 flex-1 truncate text-text-main">{{ p.name || '-' }}</span>
        <span class="w-12 shrink-0 truncate text-text-sub">{{ p.user || '-' }}</span>
        <span class="min-w-0 flex-[2] truncate font-mono text-text-2">{{ p.command || '-' }}</span>
      </div>
      <div v-if="!rows.length" class="py-6 text-center text-xs text-text-dim">
        {{ props.processes.length ? '未找到匹配进程' : '无进程数据(需 /proc 可读)' }}
      </div>
    </div>
  </div>
</template>
