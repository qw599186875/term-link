<script lang="ts" setup>
/**
 * 监控-进程页(REQ-09): 全量进程 + 轻量虚拟滚动。
 * - 后端最多返回 2000 条(超出时 processesTruncated=true 提示);
 * - 过滤词防抖后触发远端过滤(先过滤后截断, 避免本地过滤漏数据), 本地仅做即时回显;
 * - 表头点击按 CPU/MEM/PID/进程名 排序, 置顶项始终在最前;
 * - 支持 PID/父PID/进程名/用户/命令 过滤; 点击行查看完整命令行, 支持复制命令行、
 *   发送到当前 SSH 终端(不自动回车)、结束进程(SIGTERM)/强制结束(SIGKILL, 二次确认);
 * - 系统关键进程由后端标记 Protected, 按钮置灰并阻止操作(后端二次校验)。
 */
import {computed, onBeforeUnmount, onMounted, ref, watch} from 'vue'
import {Copy, Pin, Search} from 'lucide-vue-next'
import {useDialog, useMessage} from 'naive-ui'
import {ClipboardSetText, MonitorProcessAction, SshWrite} from '@/bridge'
import {fmtBytes} from '@/utils/monfmt'
import {model} from '@/bridge/models'
import MonitorSummaryBar, {type SummaryItem} from './MonitorSummaryBar.vue'

type ProcessInfo = model.ProcessInfo
type SortKey = 'cpu' | 'mem' | 'pid' | 'name'

const props = defineProps<{
  /** 当前连接 id(发送到 SSH 终端/结束进程使用) */
  connId?: string
  /** 当前生效的远端过滤词(与 store 保持同步) */
  filter?: string
  processes: ProcessInfo[]
  truncated?: boolean
  loading?: boolean
  error?: string
  lastAt?: number
  pins?: string[]
}>()
const emit = defineEmits<{
  /** 切换某个进程名的置顶状态(按会话持久化)。 */
  'toggle-pin': [name: string]
  /** 远端过滤词变化(已防抖)。 */
  'filter-change': [value: string]
  refresh: []
}>()
const message = useMessage()
const dialog = useDialog()

const kw = ref((props.filter || '').trim())
let filterTimer: number | undefined
/** 防抖后通知外层发起远端过滤请求 */
watch(kw, (v) => {
  if (filterTimer) window.clearTimeout(filterTimer)
  filterTimer = window.setTimeout(() => {
    filterTimer = undefined
    const next = v.trim()
    if (next !== (props.filter || '').trim()) emit('filter-change', next)
  }, 300)
})
/** 外部重置过滤词时同步输入框 */
watch(() => props.filter, (v) => {
  const next = (v || '').trim()
  if (next !== kw.value.trim()) kw.value = next
})
const sortKey = ref<SortKey>('cpu')
const sortAsc = ref(false)
const selPid = ref<number | null>(null)
/** 正在执行的结束进程操作状态 */
const actionBusy = ref(false)
const busyPid = ref<number | null>(null)

/** 置顶集合: 进程名(comm) 相同的所有进程一起置顶。 */
const pinSet = computed(() => new Set(props.pins || []))

const filtered = computed(() => {
  const q = kw.value.trim().toLowerCase()
  if (!q) return props.processes
  // 与远端 awk 整行匹配口径保持一致(覆盖 PID/父PID/用户/进程名/状态/命令行等); 远端响应到达前做即时回显
  return props.processes.filter((p) => {
    const line = [p.pid, p.ppid ?? '', p.user, p.name, p.state, p.cpu, p.mem, p.rssKb, p.vszKb, p.elapsed, p.startTime, p.command]
      .join(' ')
      .toLowerCase()
    return line.includes(q)
  })
})

const rows = computed(() => {
  const key = sortKey.value
  return [...filtered.value].sort((a, b) => {
    // 置顶项始终在最前, 置顶组内仍按所选列排序
    const pa = pinSet.value.has(a.name)
    const pb = pinSet.value.has(b.name)
    if (pa !== pb) return pa ? -1 : 1
    let d = 0
    if (key === 'name') {
      d = (a.name || '').localeCompare(b.name || '', 'zh-CN')
      return sortAsc.value ? d : -d
    }
    if (key === 'pid') {
      d = Number(a.pid) - Number(b.pid)
    } else {
      d = Number(a[key] ?? 0) - Number(b[key] ?? 0)
    }
    return sortAsc.value ? d : -d
  })
})

function toggleSort(k: SortKey) {
  if (sortKey.value === k) {
    sortAsc.value = !sortAsc.value
  } else {
    sortKey.value = k
    sortAsc.value = k === 'pid' || k === 'name'
  }
}

function sortIcon(k: SortKey) {
  if (sortKey.value !== k) return ''
  return sortAsc.value ? '↑' : '↓'
}

/** 进程名可置顶(空名不显示按钮, 避免产生无意义置顶项)。 */
function togglePin(p: ProcessInfo) {
  if (!p.name) return
  emit('toggle-pin', p.name)
}

/* ---- 虚拟滚动: 固定行高 22px, 只渲染可视区域 + 上下缓冲 ---- */
const ROW_H = 22
const listRef = ref<HTMLElement | null>(null)
const scrollTop = ref(0)
const viewH = ref(360)
let ro: ResizeObserver | null = null

const startIdx = computed(() => Math.max(0, Math.floor(scrollTop.value / ROW_H) - 6))
const renderCount = computed(() => Math.ceil(viewH.value / ROW_H) + 12)
const visibleRows = computed(() => {
  const s = startIdx.value
  return rows.value.slice(s, s + renderCount.value).map((p, i) => ({p, idx: s + i}))
})
const totalHeight = computed(() => rows.value.length * ROW_H)

function onScroll() {
  scrollTop.value = listRef.value?.scrollTop || 0
}

onMounted(() => {
  if (!listRef.value) return
  viewH.value = Math.max(120, listRef.value.clientHeight)
  if (typeof ResizeObserver !== 'undefined') {
    ro = new ResizeObserver(() => {
      if (listRef.value) viewH.value = Math.max(120, listRef.value.clientHeight)
    })
    ro.observe(listRef.value)
  }
})
onBeforeUnmount(() => {
  ro?.disconnect()
  ro = null
  if (filterTimer) {
    window.clearTimeout(filterTimer)
    filterTimer = undefined
  }
})

// 过滤/排序变化后滚回顶部, 避免虚拟列表定位错乱
watch(() => [kw.value, sortKey.value, sortAsc.value], () => {
  if (listRef.value) listRef.value.scrollTop = 0
  scrollTop.value = 0
})

/* ---- 选中行详情 ---- */
const selected = computed(() => (selPid.value == null ? null : props.processes.find((p) => p.pid === selPid.value) || null))
function selectRow(p: ProcessInfo) {
  selPid.value = selPid.value === p.pid ? null : p.pid
}
async function copyCommand() {
  if (!selected.value) return
  try {
    await ClipboardSetText(selected.value.command || '')
    message.success('命令行已复制')
  } catch (e) {
    message.error(String(e))
  }
}
async function copy(text: string, label: string) {
  try {
    await ClipboardSetText(text)
    message.success(`${label}已复制`)
  } catch (e) {
    message.error(String(e))
  }
}

/** 发送命令行到当前 SSH 终端(不自动回车, 由用户确认后执行; 失败回退复制到剪贴板)。 */
async function sendToTerminal(p: ProcessInfo) {
  const cmd = p.command || p.name
  if (!cmd) {
    message.warning('该进程无可用命令行')
    return
  }
  if (!props.connId) {
    message.warning('当前未绑定 SSH 连接, 无法发送到终端')
    return
  }
  try {
    await SshWrite(props.connId, cmd)
    message.success('已发送到终端(未执行, 请确认后按回车)')
  } catch (e) {
    try {
      await ClipboardSetText(cmd)
      message.warning('发送到终端失败, 已复制到剪贴板: ' + String(e).slice(0, 200))
    } catch {
      message.error(String(e).slice(0, 300))
    }
  }
}

/** 结束进程/强制结束: 二次确认, 确认内容展示 PID/用户/进程名/命令行。 */
function confirmKill(p: ProcessInfo, action: 'term' | 'kill') {
  if (p.protected) {
    message.warning(`受保护进程不可操作: ${p.protectReason || '系统关键进程'}`)
    return
  }
  if (actionBusy.value) return
  dialog.warning({
    title: action === 'kill' ? '强制结束进程 (SIGKILL)' : '结束进程 (SIGTERM)',
    content:
      `确认${action === 'kill' ? '强制结束' : '结束'}以下进程?\n` +
      `PID: ${p.pid} · 用户: ${p.user || '-'} · 进程名: ${p.name || '-'}\n` +
      `命令行: ${(p.command || '').slice(0, 300) || '(无)'}` +
      (action === 'kill' ? '\nSIGKILL 不会给进程清理机会, 可能丢失数据。' : ''),
    positiveText: action === 'kill' ? '强制结束' : '结束进程',
    negativeText: '取消',
    onPositiveClick: () => runKill(p, action)
  })
}

async function runKill(p: ProcessInfo, action: 'term' | 'kill') {
  if (!props.connId || actionBusy.value) return
  actionBusy.value = true
  busyPid.value = p.pid
  try {
    const out = await MonitorProcessAction(props.connId, p.pid, action)
    message.success(out || '已发送结束信号')
    if (selPid.value === p.pid) selPid.value = null
    emit('refresh')
  } catch (e) {
    message.error(String(e).slice(0, 500))
  } finally {
    actionBusy.value = false
    busyPid.value = null
  }
}

const runCount = computed(() => props.processes.filter((p) => (p.state || '').startsWith('R')).length)
const summaryItems = computed<SummaryItem[]>(() => {
  const items: SummaryItem[] = []
  if (props.processes.length) {
    items.push({label: '运行中(R)', value: runCount.value, cls: 'text-success'})
  }
  if (props.pins?.length) items.push({label: '置顶', value: props.pins.length, cls: 'text-primary'})
  if (props.truncated) items.push({label: '超上限', value: kw.value.trim() ? '过滤后仍超 2000 条(按 CPU 排序)' : '仅前 2000 条(按 CPU 排序)', cls: 'text-warn'})
  return items
})
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <MonitorSummaryBar
      :total="processes.length"
      :filtered="rows.length"
      :items="summaryItems"
      :loading="loading"
      :error="error"
      :last-at="lastAt"
      @refresh="emit('refresh')"
    />

    <!-- 过滤/说明 -->
    <div class="mb-1.5 flex shrink-0 flex-wrap items-center gap-1.5">
      <div class="relative">
        <Search :size="11" class="pointer-events-none absolute left-1.5 top-1/2 -translate-y-1/2 text-text-dim"/>
        <input
          v-model="kw"
          class="w-64 rounded border border-line bg-canvas py-0.5 pl-6 pr-2 text-[11px] text-text-main outline-none placeholder:text-text-dim focus:border-primary/50"
          style="height: 22px"
          placeholder="远端过滤 PID/父PID/进程名/用户/命令…"
        />
      </div>
      <span v-if="kw.trim()" class="text-[10px] text-text-dim">远端过滤中(先过滤后截断, 覆盖全部进程)</span>
      <span v-if="truncated" class="rounded bg-warn/15 px-1.5 py-0.5 text-[10px] text-warn">
        {{ kw.trim() ? '过滤结果仍超过上限, 仅显示前 2000 条' : '进程数超过上限, 仅显示前 2000 条' }}(按 CPU 排序)
      </span>
    </div>

    <!-- 表头 -->
    <div class="flex shrink-0 items-center gap-1 overflow-x-auto rounded border border-line bg-raised/60 px-2 py-1 text-[10px] text-text-dim">
      <span class="w-4 shrink-0"/>
      <span class="w-7 shrink-0 text-right">#</span>
      <span class="w-14 shrink-0 cursor-pointer select-none text-right hover:text-text-main" @click="toggleSort('pid')">PID {{ sortIcon('pid') }}</span>
      <span class="w-14 shrink-0 text-right">父PID</span>
      <span class="w-14 shrink-0 truncate text-left">用户</span>
      <span class="w-11 shrink-0 cursor-pointer select-none text-right hover:text-text-main" @click="toggleSort('cpu')">CPU {{ sortIcon('cpu') }}</span>
      <span class="w-11 shrink-0 cursor-pointer select-none text-right hover:text-text-main" @click="toggleSort('mem')">MEM {{ sortIcon('mem') }}</span>
      <span class="w-16 shrink-0 text-right">RSS</span>
      <span class="w-16 shrink-0 text-right">虚拟内存</span>
      <span class="w-10 shrink-0 text-center">状态</span>
      <span class="w-[72px] shrink-0 text-center">启动时间</span>
      <span class="w-[66px] shrink-0 text-right">运行时长</span>
      <span class="w-[110px] shrink-0 cursor-pointer select-none truncate text-left hover:text-text-main" @click="toggleSort('name')">进程名 {{ sortIcon('name') }}</span>
      <span class="min-w-[160px] flex-[2] truncate text-left">命令</span>
    </div>

    <!-- 数据(虚拟滚动) -->
    <div
      ref="listRef"
      class="min-h-0 flex-1 overflow-auto"
      @scroll.passive="onScroll"
    >
      <div class="relative" :style="{height: totalHeight + 'px'}">
        <div :style="{transform: `translateY(${startIdx * ROW_H}px)`}">
          <div
            v-for="row in visibleRows"
            :key="row.p.pid"
            class="flex cursor-pointer items-center gap-1 overflow-x-auto rounded border-b border-line/30 px-2 text-[11px] hover:bg-white/5"
            :style="{height: ROW_H + 'px'}"
            :class="[pinSet.has(row.p.name) ? 'bg-primary/5' : '', selPid === row.p.pid ? '!bg-primary/15' : '']"
            :title="row.p.protected ? `${row.p.protectReason || '系统关键进程(受保护)'}\n${row.p.command || ''}` : row.p.command"
            @click="selectRow(row.p)"
          >
            <button
              class="flex w-4 shrink-0 items-center justify-center rounded text-text-dim hover:text-primary"
              :class="pinSet.has(row.p.name) ? 'text-primary' : ''"
              :title="pinSet.has(row.p.name) ? '取消置顶' : '置顶该进程名'"
              @click.stop="togglePin(row.p)"
            ><Pin :size="10" :fill="pinSet.has(row.p.name) ? 'currentColor' : 'none'"/></button>
            <span class="w-7 shrink-0 text-right text-text-dim">{{ row.idx + 1 }}</span>
            <span class="w-14 shrink-0 text-right text-text-2">{{ row.p.pid }}</span>
            <span class="w-14 shrink-0 text-right text-text-dim">{{ row.p.ppid ?? '-' }}</span>
            <span class="w-14 shrink-0 truncate text-text-sub">{{ row.p.user || '-' }}</span>
            <span class="w-11 shrink-0 text-right" :class="(row.p.cpu ?? 0) > 5 ? 'text-danger' : 'text-text-2'">{{ (row.p.cpu ?? 0).toFixed(1) }}%</span>
            <span class="w-11 shrink-0 text-right text-text-2">{{ (row.p.mem ?? 0).toFixed(1) }}%</span>
            <span class="w-16 shrink-0 text-right text-text-sub">{{ fmtBytes((row.p.rssKb || 0) * 1024) }}</span>
            <span class="w-16 shrink-0 text-right text-text-dim">{{ fmtBytes((row.p.vszKb || 0) * 1024) }}</span>
            <span class="w-10 shrink-0 text-center">
              <span class="rounded px-1 text-[9px]" :class="(row.p.state || '').startsWith('R') ? 'bg-success/15 text-success' : 'bg-line/40 text-text-dim'">{{ row.p.state || '-' }}</span>
            </span>
            <span class="w-[72px] shrink-0 text-center text-text-dim">{{ row.p.startTime || '-' }}</span>
            <span class="w-[66px] shrink-0 text-right text-text-dim">{{ row.p.elapsed || '-' }}</span>
            <span class="w-[110px] shrink-0 truncate font-medium text-text-main">{{ row.p.name || '-' }}</span>
            <span v-if="row.p.protected" class="shrink-0 rounded bg-warn/15 px-1 text-[9px] text-warn" :title="row.p.protectReason">受保护</span>
            <span class="min-w-[160px] flex-[2] truncate font-mono text-text-2">{{ row.p.command || '-' }}</span>
          </div>
        </div>
      </div>
      <div v-if="!rows.length" class="py-6 text-center text-xs text-text-dim">
        {{ (kw.trim() || processes.length) ? '未找到匹配进程' : (loading ? '正在采集进程列表…' : '无进程数据(需 /proc 可读)') }}
      </div>
    </div>

    <!-- 选中行详情: 完整命令行 + 复制/发送到终端/结束进程 -->
    <div v-if="selected" class="mt-1 flex shrink-0 flex-wrap items-center gap-2 rounded border border-primary/30 bg-primary/5 px-2 py-1 text-[10px]">
      <span class="shrink-0 font-semibold text-primary">PID {{ selected.pid }}</span>
      <span class="shrink-0 text-text-dim">{{ selected.user }} · {{ selected.name }} · 父PID {{ selected.ppid ?? '-' }}</span>
      <span
        v-if="selected.protected"
        class="shrink-0 rounded bg-warn/15 px-1 py-0.5 text-[9px] text-warn"
        :title="selected.protectReason || '系统关键进程, 禁止结束'"
      >受保护: {{ selected.protectReason || '系统关键进程' }}</span>
      <span class="min-w-0 flex-1 truncate font-mono text-text-sub" :title="selected.command">{{ selected.command || '(无命令行)' }}</span>
      <button class="flex shrink-0 items-center gap-0.5 rounded px-1 py-0.5 text-text-sub hover:bg-white/10 hover:text-text-main" title="复制完整命令行" @click="copyCommand">
        <Copy :size="10"/> 复制命令行
      </button>
      <button class="shrink-0 rounded px-1 py-0.5 text-text-sub hover:bg-white/10 hover:text-text-main" title="复制 PID" @click="copy(String(selected.pid), 'PID')">复制PID</button>
      <button
        class="shrink-0 rounded px-1 py-0.5 text-text-sub hover:bg-white/10 hover:text-text-main disabled:cursor-not-allowed disabled:opacity-40"
        title="发送命令行到当前 SSH 终端(不自动回车, 确认后由你按回车执行)"
        :disabled="!selected.command && !selected.name || actionBusy"
        @click="sendToTerminal(selected)"
      >发送到终端</button>
      <button
        class="shrink-0 rounded px-1 py-0.5 text-warn hover:bg-warn/15 disabled:cursor-not-allowed disabled:opacity-40"
        :title="selected.protected ? `受保护: ${selected.protectReason || '系统关键进程'}` : '发送 SIGTERM 温和结束进程(需二次确认)'"
        :disabled="selected.protected || actionBusy"
        @click="confirmKill(selected, 'term')"
      >{{ busyPid === selected.pid ? '处理中…' : '结束进程' }}</button>
      <button
        class="shrink-0 rounded px-1 py-0.5 text-danger hover:bg-danger/15 disabled:cursor-not-allowed disabled:opacity-40"
        :title="selected.protected ? `受保护: ${selected.protectReason || '系统关键进程'}` : '发送 SIGKILL 强制结束进程(需二次确认, 可能丢失数据)'"
        :disabled="selected.protected || actionBusy"
        @click="confirmKill(selected, 'kill')"
      >强制结束</button>
      <button class="shrink-0 rounded px-1 py-0.5 text-text-dim hover:bg-white/10 hover:text-text-main" @click="selPid = null">关闭</button>
    </div>
  </div>
</template>
