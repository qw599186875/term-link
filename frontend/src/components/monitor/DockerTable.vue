<script lang="ts" setup>
/**
 * 远端 Docker 运维页签(REQ-11):
 * - 子页签: 容器 / 镜像 / 命令;
 * - 容器: 状态筛选(全部/running/exited/created/paused/restarting)带计数、搜索、排序(名称/状态/重启策略/重启次数)、
 *   置顶(随会话持久化)、重启策略与健康状态展示、启停/重启/暂停/恢复(二次确认)、详情(env 敏感值打码)、日志;
 * - 镜像: 搜索、全部/悬空/使用中筛选带计数、详情(inspect)、删除(二次确认);
 * - 命令: 选择容器与 shell 执行命令(超时控制、快捷命令、输出与退出码), 执行前二次确认。
 */
import {computed, onBeforeUnmount, onMounted, ref, watch} from 'vue'
import {
  Copy, Eye, Pause, Pin, Play, RefreshCw, RotateCw, ScrollText, Search, Square, Terminal, Trash2, X
} from 'lucide-vue-next'
import {useDialog, useMessage} from 'naive-ui'
import {
  ClipboardSetText, DockerAction, DockerExec, DockerImageInspect, DockerImages, DockerList, DockerLogs, DockerRemoveImage
} from '@/bridge'
import {model} from '@/bridge/models'
import ModalFrame from '@/components/common/ModalFrame.vue'

const props = defineProps<{connId: string; pins?: string[]}>()
const emit = defineEmits<{'toggle-pin': [key: string]}>()

const dialog = useDialog()
const message = useMessage()

/** 子页签 */
const subTab = ref<'containers' | 'images' | 'exec'>('containers')

/* ======================== 容器 ======================== */
const loading = ref(false)
const error = ref('')
const result = ref<model.DockerListResult | null>(null)
const kw = ref('')
const stateFilter = ref('all')
const sortKey = ref<'' | 'name' | 'state' | 'restartPolicy' | 'restartCount'>('')
const sortAsc = ref(true)
const busyId = ref('')

const pinSet = computed(() => new Set(props.pins || []))
const containers = computed(() => result.value?.containers || [])
const runningCount = computed(() => containers.value.filter((c) => c.state === 'running').length)

/** 过滤器可选状态: 固定常用状态 + 实际出现的其他状态 */
const stateKeys = computed(() => {
  const base = ['running', 'exited', 'created', 'paused', 'restarting']
  for (const c of containers.value) {
    if (c.state && !base.includes(c.state)) base.push(c.state)
  }
  return base
})

const stateCounts = computed(() => {
  const m: Record<string, number> = {}
  for (const c of containers.value) m[c.state || 'unknown'] = (m[c.state || 'unknown'] || 0) + 1
  return m
})

const stateOptions = computed(() => [
  {key: 'all', label: '全部', count: containers.value.length},
  ...stateKeys.value.map((s) => ({key: s, label: s, count: stateCounts.value[s] || 0}))
])

function pickState(key: string) {
  if (key !== 'all' && !(stateCounts.value[key] || 0)) return
  stateFilter.value = key
}

function matchContainer(c: model.DockerContainer, q: string): boolean {
  if (!q) return true
  return [c.name, c.image, c.status, c.state, c.id, c.restartPolicy, c.ports, c.health]
    .some((v) => (v || '').toLowerCase().includes(q))
}

const rows = computed(() => {
  const q = kw.value.trim().toLowerCase()
  let list = containers.value.filter((c) => {
    if (stateFilter.value !== 'all' && c.state !== stateFilter.value) return false
    return matchContainer(c, q)
  })
  const key = sortKey.value
  if (key) {
    list = [...list].sort((a, b) => {
      let d = 0
      if (key === 'restartCount') d = Number(a.restartCount || 0) - Number(b.restartCount || 0)
      else d = String((a as any)[key] || '').localeCompare(String((b as any)[key] || ''), 'zh-CN', {numeric: true})
      return sortAsc.value ? d : -d
    })
  }
  // 置顶项始终靠前, 置顶组内保持当前排序
  return [...list].sort((a, b) => {
    const pa = pinSet.value.has(a.id)
    const pb = pinSet.value.has(b.id)
    return pa === pb ? 0 : (pa ? -1 : 1)
  })
})

function toggleSort(key: 'name' | 'state' | 'restartPolicy' | 'restartCount') {
  if (sortKey.value === key) {
    if (sortAsc.value) sortAsc.value = false
    else { sortKey.value = ''; sortAsc.value = true }
  } else {
    sortKey.value = key
    sortAsc.value = true
  }
}

function sortIcon(key: string): string {
  if (sortKey.value !== key) return ''
  return sortAsc.value ? '↑' : '↓'
}

/** 容器状态徽标配色。 */
function stateClass(state: string): string {
  if (state === 'running') return 'bg-success/15 text-success'
  if (state === 'exited' || state === 'dead') return 'bg-danger/15 text-danger'
  if (state === 'paused' || state === 'restarting') return 'bg-warn/15 text-warn'
  return 'bg-line/50 text-text-dim'
}

/** 健康状态徽标配色。 */
function healthClass(h: string): string {
  if (h === 'healthy') return 'bg-success/15 text-success'
  if (h === 'unhealthy') return 'bg-danger/15 text-danger'
  return 'bg-warn/15 text-warn'
}

async function loadContainers() {
  if (!props.connId) return
  loading.value = true
  error.value = ''
  try {
    result.value = await DockerList(props.connId)
  } catch (e) {
    error.value = String(e)
    result.value = null
  } finally {
    loading.value = false
  }
}

/** 启停/重启/暂停/恢复统一二次确认后执行。 */
const ACT_META: Record<string, {label: string; title: string}> = {
  start: {label: '启动', title: '启动容器'},
  stop: {label: '停止', title: '停止容器'},
  restart: {label: '重启', title: '重启容器'},
  pause: {label: '暂停', title: '暂停容器'},
  unpause: {label: '恢复', title: '恢复容器'}
}

function act(action: 'start' | 'stop' | 'restart' | 'pause' | 'unpause', c: model.DockerContainer) {
  const meta = ACT_META[action]
  dialog.warning({
    title: meta.title,
    content: `确认${meta.label}容器「${c.name}」(${c.image})?`,
    positiveText: meta.label,
    negativeText: '取消',
    onPositiveClick: () => runAction(action, c)
  })
}

async function runAction(action: string, c: model.DockerContainer) {
  busyId.value = c.id
  try {
    const out = await DockerAction(props.connId, action, c.id)
    message.success(out ? `${ACT_META[action]?.label || action} 完成: ${out}` : `${ACT_META[action]?.label || action} 完成`)
    await loadContainers()
  } catch (e) {
    message.error(String(e))
  } finally {
    busyId.value = ''
  }
}

/* ---- 容器详情 ---- */
const detailOpen = ref(false)
const detailRow = ref<model.DockerContainer | null>(null)
const showEnv = ref(false)
const SENSITIVE_ENV = /(pass(word)?|secret|token|key|credential|auth)/i

function openDetail(c: model.DockerContainer) {
  detailRow.value = c
  showEnv.value = false
  detailOpen.value = true
}

/** 环境变量打码: 敏感键名值替换为 ******(勾选「显示明文」后展示原值)。 */
function envText(e: string): string {
  if (showEnv.value) return e
  const i = e.indexOf('=')
  if (i < 0) return e
  const k = e.slice(0, i)
  return SENSITIVE_ENV.test(k) ? `${k}=******` : e
}

async function copyText(text: string, tip: string) {
  try {
    await ClipboardSetText(text || '')
    message.success(tip)
  } catch (e) {
    message.error(String(e))
  }
}

/* ---- 容器日志 ---- */
const logOpen = ref(false)
const logTitle = ref('')
const logText = ref('')
const logLoading = ref(false)
let logContainer = ''

function openLogs(c: model.DockerContainer) {
  logContainer = c.id
  logTitle.value = `容器日志 — ${c.name}`
  logText.value = ''
  logOpen.value = true
  void loadLogs()
}

async function loadLogs() {
  if (!logContainer) return
  logLoading.value = true
  try {
    logText.value = (await DockerLogs(props.connId, logContainer, 300)) || '(无输出)'
  } catch (e) {
    logText.value = String(e)
  } finally {
    logLoading.value = false
  }
}

/* ======================== 镜像 ======================== */
const imgLoading = ref(false)
const imgError = ref('')
const imgResult = ref<model.DockerImagesResult | null>(null)
const imgKw = ref('')
const imgFilter = ref<'all' | 'dangling' | 'used'>('all')

const images = computed(() => imgResult.value?.images || [])
const imgCounts = computed(() => {
  let dangling = 0
  let used = 0
  for (const im of images.value) {
    if (im.dangling) dangling++
    if (im.used) used++
  }
  return {all: images.value.length, dangling, used}
})

const imgOptions = computed(() => [
  {key: 'all' as const, label: '全部', count: imgCounts.value.all},
  {key: 'dangling' as const, label: '悬空', count: imgCounts.value.dangling},
  {key: 'used' as const, label: '使用中', count: imgCounts.value.used}
])

function pickImgFilter(key: 'all' | 'dangling' | 'used') {
  if (key !== 'all' && !imgCounts.value[key]) return
  imgFilter.value = key
}

const imgRows = computed(() => {
  const q = imgKw.value.trim().toLowerCase()
  return images.value.filter((im) => {
    if (imgFilter.value === 'dangling' && !im.dangling) return false
    if (imgFilter.value === 'used' && !im.used) return false
    if (!q) return true
    return [im.repository, im.tag, im.id, im.usedBy, im.size, im.createdAt]
      .some((v) => (v || '').toLowerCase().includes(q))
  })
})

function imgName(im: model.DockerImage): string {
  return `${im.repository || '<none>'}:${im.tag || '<none>'}`
}

function shortId(id: string): string {
  return (id || '').replace(/^sha256:/, '').slice(0, 12)
}

async function loadImages() {
  if (!props.connId) return
  imgLoading.value = true
  imgError.value = ''
  try {
    imgResult.value = await DockerImages(props.connId)
  } catch (e) {
    imgError.value = String(e)
    imgResult.value = null
  } finally {
    imgLoading.value = false
  }
}

/* ---- 镜像详情 ---- */
const inspectOpen = ref(false)
const inspectTitle = ref('')
const inspectText = ref('')
const inspectLoading = ref(false)

async function openInspect(im: model.DockerImage) {
  inspectTitle.value = `镜像详情 — ${imgName(im)}`
  inspectText.value = ''
  inspectOpen.value = true
  inspectLoading.value = true
  try {
    inspectText.value = (await DockerImageInspect(props.connId, im.id || imgName(im))) || '(无输出)'
  } catch (e) {
    inspectText.value = String(e)
  } finally {
    inspectLoading.value = false
  }
}

function removeImage(im: model.DockerImage) {
  const name = imgName(im)
  const usedTip = im.used ? `\n该镜像正被容器使用: ${im.usedBy || '未知'}，删除可能失败或影响容器。` : ''
  dialog.warning({
    title: '删除镜像',
    content: `确认删除镜像「${name}」(${shortId(im.id)})?${usedTip}`,
    positiveText: '删除',
    negativeText: '取消',
    onPositiveClick: () => doRemoveImage(im)
  })
}

async function doRemoveImage(im: model.DockerImage) {
  try {
    const out = await DockerRemoveImage(props.connId, im.id || imgName(im))
    message.success(out ? out.slice(0, 300) : `已删除镜像 ${imgName(im)}`)
    await loadImages()
  } catch (e) {
    message.error(String(e))
  }
}

/* ======================== 命令(exec) ======================== */
const execId = ref('')
const execShell = ref('/bin/sh')
const execCmd = ref('')
const execTimeout = ref(30)
const execRunning = ref(false)
const execResult = ref<model.DockerExecResult | null>(null)
const execError = ref('')

const SHELLS = ['/bin/sh', '/bin/bash', '/bin/ash', '/bin/zsh']
const QUICK_CMDS: {label: string; cmd: string}[] = [
  {label: '系统版本', cmd: 'cat /etc/os-release'},
  {label: '主机名', cmd: 'hostname'},
  {label: '当前用户', cmd: 'id'},
  {label: '目录列表', cmd: 'ls -la /'},
  {label: '磁盘占用', cmd: 'df -h'},
  {label: '环境变量', cmd: 'env'},
  {label: '进程', cmd: 'ps aux'},
  {label: '网络', cmd: 'ip addr 2>/dev/null || ifconfig'}
]

/** 命令页可选容器: 默认优先 running 容器 */
const execTargets = computed(() =>
  containers.value.map((c) => ({value: c.id, label: `${c.name} (${c.state || '-'})`, state: c.state}))
)

function ensureExecTarget() {
  if (execId.value && containers.value.some((c) => c.id === execId.value)) return
  const running = containers.value.find((c) => c.state === 'running')
  execId.value = running?.id || containers.value[0]?.id || ''
}

function applyQuick(cmd: string) {
  execCmd.value = cmd
}

function runExec() {
  const target = containers.value.find((c) => c.id === execId.value)
  if (!target) {
    message.warning('请选择目标容器')
    return
  }
  const cmd = execCmd.value.trim()
  if (!cmd) {
    message.warning('请输入要执行的命令')
    return
  }
  const timeout = Math.min(60, Math.max(1, Number(execTimeout.value) || 30))
  dialog.warning({
    title: '在容器内执行命令',
    content: `确认在容器「${target.name}」内以 ${execShell.value} 执行命令?\n${cmd}\n超时: ${timeout}s`,
    positiveText: '执行',
    negativeText: '取消',
    onPositiveClick: () => doExec(target, cmd, timeout)
  })
}

async function doExec(target: model.DockerContainer, cmd: string, timeoutSec: number) {
  execRunning.value = true
  execError.value = ''
  try {
    execResult.value = await DockerExec(props.connId, target.id, execShell.value, cmd, timeoutSec)
  } catch (e) {
    execError.value = String(e)
    execResult.value = null
  } finally {
    execRunning.value = false
  }
}

/** 切换子页签: 切入命令页时补齐目标容器, 切入镜像页按需刷新。 */
async function switchSub(tab: 'containers' | 'images' | 'exec') {
  subTab.value = tab
  if (tab === 'exec') {
    if (!containers.value.length) await loadContainers()
    ensureExecTarget()
  } else if (tab === 'images') {
    if (!imgResult.value) await loadImages()
  }
}

function refreshCurrent() {
  if (subTab.value === 'containers') void loadContainers()
  else if (subTab.value === 'images') void loadImages()
  else {
    void loadContainers().then(() => ensureExecTarget())
  }
}

watch(() => props.connId, () => {
  result.value = null
  imgResult.value = null
  execResult.value = null
  execError.value = ''
  execError.value = ''
  execId.value = ''
  void loadContainers()
  void loadImages()
})

watch(containers, () => {
  if (subTab.value === 'exec') ensureExecTarget()
})

onMounted(() => {
  void loadContainers()
  void loadImages()
})

// 离开页签时关闭弹层(避免旧连接弹层残留)
onBeforeUnmount(() => {
  logOpen.value = false
  detailOpen.value = false
  inspectOpen.value = false
})
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <!-- 子页签 -->
    <div class="mb-1.5 flex shrink-0 items-center gap-1">
      <button
        class="flex items-center gap-1 rounded-t border-b-2 px-2 py-0.5 text-[11px] transition"
        :class="subTab === 'containers' ? 'border-primary text-primary' : 'border-transparent text-text-sub hover:text-text-main'"
        @click="switchSub('containers')"
      >容器 <span class="text-[10px] opacity-70">{{ containers.length }}</span></button>
      <button
        class="flex items-center gap-1 rounded-t border-b-2 px-2 py-0.5 text-[11px] transition"
        :class="subTab === 'images' ? 'border-primary text-primary' : 'border-transparent text-text-sub hover:text-text-main'"
        @click="switchSub('images')"
      >镜像 <span class="text-[10px] opacity-70">{{ images.length }}</span></button>
      <button
        class="flex items-center gap-1 rounded-t border-b-2 px-2 py-0.5 text-[11px] transition"
        :class="subTab === 'exec' ? 'border-primary text-primary' : 'border-transparent text-text-sub hover:text-text-main'"
        @click="switchSub('exec')"
      ><Terminal :size="11"/> 命令</button>
      <button
        class="ml-auto flex items-center gap-1 rounded px-1.5 py-0.5 text-[10px] text-text-sub hover:bg-white/5 hover:text-text-main"
        title="刷新当前子页签"
        :disabled="loading || imgLoading"
        @click="refreshCurrent"
      ><RefreshCw :size="11" :class="(subTab === 'images' ? imgLoading : loading) ? 'animate-spin' : ''"/> 刷新</button>
    </div>

    <!-- ======================== 容器子页签 ======================== -->
    <template v-if="subTab === 'containers'">
      <!-- 状态筛选 + 搜索 -->
      <div class="mb-1.5 flex flex-wrap items-center gap-1">
        <button
          v-for="opt in stateOptions"
          :key="opt.key"
          class="flex items-center gap-0.5 rounded border px-1.5 py-0.5 text-[10px] transition disabled:cursor-not-allowed disabled:opacity-40"
          :class="stateFilter === opt.key
            ? 'border-primary/60 bg-primary/15 text-primary'
            : 'border-line bg-raised/40 text-text-sub hover:border-primary/40 hover:text-text-main'"
          :disabled="opt.key !== 'all' && !opt.count"
          :title="`只看 ${opt.label} 状态的容器(${opt.count})`"
          @click="pickState(opt.key)"
        >{{ opt.label }}<span class="opacity-70">{{ opt.count }}</span></button>
        <div class="relative ml-auto">
          <Search :size="11" class="pointer-events-none absolute left-1.5 top-1/2 -translate-y-1/2 text-text-dim"/>
          <input
            v-model="kw"
            class="w-48 rounded border border-line bg-canvas py-0.5 pl-6 pr-2 text-[11px] text-text-main outline-none placeholder:text-text-dim focus:border-primary/50"
            style="height: 22px"
            placeholder="过滤容器名/镜像/状态/ID…"
          >
        </div>
        <span v-if="busyId" class="text-[10px] text-primary">正在执行…</span>
      </div>

      <!-- 错误/不可用兜底 -->
      <div v-if="error" class="mb-1.5 rounded border border-danger/40 bg-danger/10 px-2 py-1.5 text-[11px] text-danger">{{ error }}</div>
      <div v-else-if="result && !result.available" class="mb-1.5 rounded border border-warn/40 bg-warn/10 px-2 py-1.5 text-[11px] text-warn">
        {{ result.message || '远端 Docker 不可用' }}
        <span class="text-text-dim">(如需管理容器, 可在会话中启用 sudo 提权并勾选「监控」)</span>
      </div>

      <!-- 摘要 -->
      <div class="mb-1 flex shrink-0 flex-wrap items-center gap-x-2 gap-y-0.5 text-[10px] text-text-dim">
        <span>共 <span class="font-semibold text-text-main">{{ containers.length }}</span> 个容器</span>
        <span v-if="rows.length !== containers.length">· 筛选后 <span class="font-semibold text-primary">{{ rows.length }}</span> 个</span>
        <span>· 运行中 <span class="font-semibold text-success">{{ runningCount }}</span></span>
        <span v-if="pins?.length">· 置顶 <span class="font-semibold text-primary">{{ pins.length }}</span> 项</span>
        <span class="ml-auto">点击表头排序(名称/状态/重启策略/重启次数)</span>
      </div>

      <!-- 表头 -->
      <div class="flex shrink-0 items-center gap-1.5 rounded border border-line bg-raised/60 px-2 py-1 text-[10px] text-text-dim select-none">
        <span class="w-4 shrink-0"/>
        <span class="min-w-0 flex-1 cursor-pointer truncate hover:text-text-main" @click="toggleSort('name')">容器 {{ sortIcon('name') }}</span>
        <span class="w-28 shrink-0 truncate">镜像</span>
        <span class="w-[108px] shrink-0 cursor-pointer text-center hover:text-text-main" @click="toggleSort('state')">状态 {{ sortIcon('state') }}</span>
        <span class="w-[104px] shrink-0 cursor-pointer text-center hover:text-text-main" @click="toggleSort('restartPolicy')">重启策略 {{ sortIcon('restartPolicy') }}</span>
        <span class="w-12 shrink-0 cursor-pointer text-right hover:text-text-main" @click="toggleSort('restartCount')">重启 {{ sortIcon('restartCount') }}</span>
        <span class="w-[112px] shrink-0 truncate">运行信息</span>
        <span class="w-[248px] shrink-0 text-center">操作</span>
      </div>

      <!-- 容器行 -->
      <div class="min-h-0 flex-1 overflow-y-auto">
        <div
          v-for="c in rows"
          :key="c.id"
          class="flex items-center gap-1.5 rounded border-b border-line/30 px-2 py-[3px] text-[11px] hover:bg-white/5"
          :class="pinSet.has(c.id) ? 'bg-primary/5' : ''"
        >
          <button
            class="flex w-4 shrink-0 items-center justify-center rounded text-text-dim hover:text-primary"
            :class="pinSet.has(c.id) ? 'text-primary' : ''"
            :title="pinSet.has(c.id) ? '取消置顶' : '置顶该容器'"
            @click.stop="emit('toggle-pin', c.id)"
          ><Pin :size="10" :fill="pinSet.has(c.id) ? 'currentColor' : 'none'"/></button>
          <span class="min-w-0 flex-1 truncate text-text-main" :title="`${c.name} · ${c.id}`">{{ c.name }}</span>
          <span class="w-28 shrink-0 truncate text-text-sub" :title="c.image">{{ c.image }}</span>
          <span class="flex w-[108px] shrink-0 items-center justify-center gap-1">
            <span class="rounded px-1 text-[9px]" :class="stateClass(c.state)">{{ c.state || '-' }}</span>
            <span v-if="c.health" class="rounded px-1 text-[9px]" :class="healthClass(c.health)">{{ c.health }}</span>
          </span>
          <span class="w-[104px] shrink-0 truncate text-center text-text-sub" :title="`重启策略: ${c.restartPolicy || '-'}`">{{ c.restartPolicy || '-' }}</span>
          <span class="w-12 shrink-0 text-right font-mono" :class="(c.restartCount || 0) > 0 ? 'text-warn' : 'text-text-dim'">{{ c.restartCount || 0 }}</span>
          <span class="w-[112px] shrink-0 truncate text-text-dim" :title="`${c.status || '-'} · 端口 ${c.ports || '-'}`">{{ c.status || '-' }}</span>
          <span class="flex w-[248px] shrink-0 items-center justify-center gap-0.5">
            <button
              v-if="c.state !== 'running' && c.state !== 'paused'"
              class="flex h-5 shrink-0 items-center gap-0.5 rounded px-1 text-[10px] text-primary hover:bg-primary/10 disabled:opacity-40"
              :disabled="!!busyId"
              title="启动容器(确认)"
              @click="act('start', c)"
            ><Play :size="10"/>启动</button>
            <button
              v-if="c.state === 'paused'"
              class="flex h-5 shrink-0 items-center gap-0.5 rounded px-1 text-[10px] text-success hover:bg-success/10 disabled:opacity-40"
              :disabled="!!busyId"
              title="恢复容器(确认)"
              @click="act('unpause', c)"
            ><Play :size="10"/>恢复</button>
            <button
              v-if="c.state === 'running' || c.state === 'paused'"
              class="flex h-5 shrink-0 items-center gap-0.5 rounded px-1 text-[10px] text-warn hover:bg-warn/10 disabled:opacity-40"
              :disabled="!!busyId"
              title="停止容器(确认)"
              @click="act('stop', c)"
            ><Square :size="9"/>停止</button>
            <button
              class="flex h-5 shrink-0 items-center gap-0.5 rounded px-1 text-[10px] text-text-sub hover:bg-white/5 hover:text-text-main disabled:opacity-40"
              :disabled="!!busyId"
              title="重启容器(确认)"
              @click="act('restart', c)"
            ><RotateCw :size="10"/>重启</button>
            <button
              v-if="c.state === 'running'"
              class="flex h-5 w-5 shrink-0 items-center justify-center rounded text-text-sub hover:bg-warn/10 hover:text-warn disabled:opacity-40"
              :disabled="!!busyId"
              title="暂停容器(确认)"
              @click="act('pause', c)"
            ><Pause :size="10"/></button>
            <button
              class="flex h-5 items-center gap-0.5 rounded px-1 text-[10px] text-text-sub hover:bg-white/5 hover:text-text-main"
              title="容器详情(环境变量/挂载/网络/命令)"
              @click="openDetail(c)"
            ><Eye :size="10"/>详情</button>
            <button
              class="flex h-5 w-5 shrink-0 items-center justify-center rounded text-text-sub hover:bg-white/5 hover:text-text-main"
              title="查看最近 300 行日志"
              @click="openLogs(c)"
            ><ScrollText :size="10"/></button>
            <button
              class="flex h-5 w-5 shrink-0 items-center justify-center rounded text-text-sub hover:bg-white/5 hover:text-text-main"
              title="在容器内执行命令"
              @click="execId = c.id; switchSub('exec')"
            ><Terminal :size="10"/></button>
          </span>
        </div>
        <div v-if="!rows.length" class="py-6 text-center text-xs text-text-dim">
          {{ loading ? '正在读取容器列表…' : (containers.length ? '未找到匹配容器' : (result?.available ? '暂无容器' : 'Docker 不可用')) }}
        </div>
      </div>
    </template>

    <!-- ======================== 镜像子页签 ======================== -->
    <template v-else-if="subTab === 'images'">
      <div class="mb-1.5 flex flex-wrap items-center gap-1">
        <button
          v-for="opt in imgOptions"
          :key="opt.key"
          class="flex items-center gap-0.5 rounded border px-1.5 py-0.5 text-[10px] transition disabled:cursor-not-allowed disabled:opacity-40"
          :class="imgFilter === opt.key
            ? 'border-primary/60 bg-primary/15 text-primary'
            : 'border-line bg-raised/40 text-text-sub hover:border-primary/40 hover:text-text-main'"
          :disabled="opt.key !== 'all' && !opt.count"
          @click="pickImgFilter(opt.key)"
        >{{ opt.label }}<span class="opacity-70">{{ opt.count }}</span></button>
        <div class="relative ml-auto">
          <Search :size="11" class="pointer-events-none absolute left-1.5 top-1/2 -translate-y-1/2 text-text-dim"/>
          <input
            v-model="imgKw"
            class="w-48 rounded border border-line bg-canvas py-0.5 pl-6 pr-2 text-[11px] text-text-main outline-none placeholder:text-text-dim focus:border-primary/50"
            style="height: 22px"
            placeholder="过滤仓库/标签/ID/使用容器…"
          >
        </div>
      </div>

      <div v-if="imgError" class="mb-1.5 rounded border border-danger/40 bg-danger/10 px-2 py-1.5 text-[11px] text-danger">{{ imgError }}</div>
      <div v-else-if="imgResult && !imgResult.available" class="mb-1.5 rounded border border-warn/40 bg-warn/10 px-2 py-1.5 text-[11px] text-warn">
        {{ imgResult.message || '镜像列表不可用' }}
      </div>

      <div class="mb-1 flex shrink-0 flex-wrap items-center gap-x-2 text-[10px] text-text-dim">
        <span>共 <span class="font-semibold text-text-main">{{ images.length }}</span> 个镜像</span>
        <span v-if="imgRows.length !== images.length">· 筛选后 <span class="font-semibold text-primary">{{ imgRows.length }}</span> 个</span>
        <span>· 悬空 <span class="font-semibold text-warn">{{ imgCounts.dangling }}</span></span>
        <span>· 使用中 <span class="font-semibold text-success">{{ imgCounts.used }}</span></span>
        <template v-if="images.length">
          <span class="ml-auto">删除镜像会先做二次确认; 使用中的镜像可能删除失败</span>
        </template>
      </div>

      <div class="flex shrink-0 items-center gap-1.5 rounded border border-line bg-raised/60 px-2 py-1 text-[10px] text-text-dim select-none">
        <span class="min-w-0 flex-1 truncate">镜像 (仓库:标签)</span>
        <span class="w-[112px] shrink-0 truncate">镜像 ID</span>
        <span class="w-[88px] shrink-0 text-right">大小</span>
        <span class="w-[136px] shrink-0 truncate">创建时间</span>
        <span class="w-[150px] shrink-0 truncate">使用容器</span>
        <span class="w-[104px] shrink-0 text-center">操作</span>
      </div>
      <div class="min-h-0 flex-1 overflow-y-auto">
        <div
          v-for="im in imgRows"
          :key="im.id + im.repository + im.tag"
          class="flex items-center gap-1.5 rounded border-b border-line/30 px-2 py-[3px] text-[11px] hover:bg-white/5"
        >
          <span class="flex min-w-0 flex-1 items-center gap-1">
            <span class="truncate text-text-main" :title="imgName(im)">{{ imgName(im) }}</span>
            <span v-if="im.dangling" class="shrink-0 rounded bg-warn/15 px-1 text-[9px] text-warn">悬空</span>
          </span>
          <span class="w-[112px] shrink-0 truncate font-mono text-text-dim" :title="im.id">{{ shortId(im.id) }}</span>
          <span class="w-[88px] shrink-0 text-right text-text-sub">{{ im.size || '-' }}</span>
          <span class="w-[136px] shrink-0 truncate text-text-dim" :title="im.createdAt">{{ im.createdAt || '-' }}</span>
          <span class="w-[150px] shrink-0 truncate" :class="im.used ? 'text-success' : 'text-text-dim'" :title="im.usedBy || ''">
            {{ im.used ? (im.usedBy || '使用中') : '-' }}
          </span>
          <span class="flex w-[104px] shrink-0 items-center justify-center gap-0.5">
            <button
              class="flex h-5 items-center gap-0.5 rounded px-1 text-[10px] text-text-sub hover:bg-white/5 hover:text-text-main"
              title="查看镜像详情(docker image inspect)"
              @click="openInspect(im)"
            ><Eye :size="10"/>详情</button>
            <button
              class="flex h-5 items-center gap-0.5 rounded px-1 text-[10px] text-danger hover:bg-danger/10"
              title="删除镜像(确认)"
              @click="removeImage(im)"
            ><Trash2 :size="10"/>删除</button>
          </span>
        </div>
        <div v-if="!imgRows.length" class="py-6 text-center text-xs text-text-dim">
          {{ imgLoading ? '正在读取镜像列表…' : (images.length ? '未找到匹配镜像' : (imgResult?.available ? '暂无镜像' : '镜像列表不可用')) }}
        </div>
      </div>
    </template>

    <!-- ======================== 命令(exec)子页签 ======================== -->
    <template v-else>
      <div class="mb-1.5 flex shrink-0 flex-wrap items-center gap-1.5">
        <span class="text-[10px] text-text-dim">目标容器</span>
        <select
          v-model="execId"
          class="h-[24px] max-w-[260px] rounded border border-line bg-canvas px-1.5 text-[11px] text-text-main outline-none"
        >
          <option v-for="t in execTargets" :key="t.value" :value="t.value">{{ t.label }}</option>
        </select>
        <span class="text-[10px] text-text-dim">Shell</span>
        <select
          v-model="execShell"
          class="h-[24px] rounded border border-line bg-canvas px-1.5 text-[11px] text-text-main outline-none"
        >
          <option v-for="s in SHELLS" :key="s" :value="s">{{ s }}</option>
        </select>
        <span class="text-[10px] text-text-dim">超时(秒)</span>
        <input
          v-model.number="execTimeout"
          type="number"
          min="1"
          max="60"
          class="h-[24px] w-14 rounded border border-line bg-canvas px-1.5 text-[11px] text-text-main outline-none"
        >
        <button
          class="ml-auto flex items-center gap-1 rounded border border-primary/50 bg-primary/15 px-2 py-0.5 text-[11px] text-primary hover:bg-primary/25 disabled:opacity-40"
          :disabled="execRunning || !execTargets.length"
          title="在所选容器内执行命令(确认)"
          @click="runExec"
        ><Terminal :size="11"/> 执行命令</button>
      </div>

      <div v-if="!execTargets.length" class="rounded border border-warn/40 bg-warn/10 px-2 py-1.5 text-[11px] text-warn">
        暂无可选容器(请确认远端 Docker 可用且容器列表已加载)
      </div>

      <!-- 快捷命令 -->
      <div class="mb-1.5 flex shrink-0 flex-wrap items-center gap-1">
        <span class="text-[10px] text-text-dim">快捷命令</span>
        <button
          v-for="q in QUICK_CMDS"
          :key="q.label"
          class="rounded border border-line bg-raised/40 px-1.5 py-0.5 text-[10px] text-text-sub transition hover:border-primary/40 hover:text-primary"
          :title="q.cmd"
          @click="applyQuick(q.cmd)"
        >{{ q.label }}</button>
      </div>

      <!-- 命令输入 -->
      <div class="mb-1.5 flex shrink-0 items-center gap-1.5">
        <span class="shrink-0 font-mono text-[11px] text-text-dim">$</span>
        <input
          v-model="execCmd"
          class="h-[26px] min-w-0 flex-1 rounded border border-line bg-canvas px-2 font-mono text-[11px] text-text-main outline-none placeholder:text-text-dim focus:border-primary/50"
          placeholder="输入在容器内执行的命令(如 nginx -t / cat /etc/hosts)，回车执行"
          @keydown.enter="runExec"
        >
        <button
          class="flex h-[26px] shrink-0 items-center gap-1 rounded border border-line px-2 text-[10px] text-text-sub hover:bg-white/5 hover:text-text-main"
          :disabled="execRunning || !execCmd.trim()"
          title="清空命令与输出"
          @click="execCmd = ''; execResult = null; execError = ''"
        ><X :size="10"/> 清空</button>
      </div>

      <!-- 输出 -->
      <div class="flex min-h-0 flex-1 flex-col rounded border border-line bg-canvas">
        <div class="flex shrink-0 items-center gap-2 border-b border-line/60 px-2 py-1 text-[10px] text-text-dim">
          <span class="font-semibold text-text-sub">执行输出</span>
          <template v-if="execResult">
            <span :class="execResult.exitCode === 0 ? 'text-success' : 'text-danger'">退出码 {{ execResult.exitCode }}</span>
            <span v-if="execResult.timedOut" class="rounded bg-warn/15 px-1 text-warn">执行超时, 已强制结束</span>
          </template>
          <span v-else-if="execRunning" class="flex items-center gap-1 text-primary">
            <span class="h-1.5 w-1.5 animate-pulse rounded-full bg-primary"/> 执行中…
          </span>
          <span v-else>尚未执行</span>
          <button
            v-if="execResult?.output"
            class="ml-auto flex items-center gap-0.5 rounded px-1 py-0.5 text-text-sub hover:bg-white/5 hover:text-text-main"
            title="复制输出"
            @click="copyText(execResult.output, '命令输出已复制')"
          ><Copy :size="10"/> 复制输出</button>
        </div>
        <div v-if="execError" class="m-2 rounded border border-danger/40 bg-danger/10 px-2 py-1.5 text-[11px] text-danger">{{ execError }}</div>
        <pre
          v-else
          class="min-h-0 flex-1 select-text overflow-auto whitespace-pre-wrap break-all p-2 font-mono text-[11px] leading-4 text-text-2"
        >{{ execResult ? (execResult.output || '(无输出)') : (execRunning ? '' : '选择容器并输入命令后, 点击「执行命令」查看输出; 执行前会二次确认。') }}</pre>
      </div>
      <div class="mt-1 shrink-0 text-[10px] text-text-dim">
        说明: 通过 docker exec 在该容器内执行, stdout/stderr 合并输出; 单次输出上限约 200KB, 超时范围 1~60 秒。
      </div>
    </template>

    <!-- 容器详情弹层(可拖动) -->
    <ModalFrame v-model:show="detailOpen" :title="`容器详情 — ${detailRow?.name || ''}`" :width="680" max-height="82vh">
      <div v-if="detailRow" class="space-y-1.5 text-[11px]">
        <div class="grid grid-cols-2 gap-x-4 gap-y-1">
          <div class="flex gap-2"><span class="w-[72px] shrink-0 text-text-dim">容器 ID</span><span class="min-w-0 flex-1 break-all font-mono text-text-sub">{{ detailRow.id }}</span></div>
          <div class="flex gap-2"><span class="w-[72px] shrink-0 text-text-dim">状态</span><span class="min-w-0 flex-1 text-text-sub">{{ detailRow.state || '-' }} / {{ detailRow.status || '-' }}</span></div>
          <div class="flex gap-2"><span class="w-[72px] shrink-0 text-text-dim">镜像</span><span class="min-w-0 flex-1 break-all text-text-sub">{{ detailRow.image || '-' }}</span></div>
          <div class="flex gap-2"><span class="w-[72px] shrink-0 text-text-dim">健康检查</span><span class="min-w-0 flex-1" :class="detailRow.health === 'unhealthy' ? 'text-danger' : detailRow.health === 'healthy' ? 'text-success' : 'text-text-sub'">{{ detailRow.health || '未配置' }}</span></div>
          <div class="flex gap-2"><span class="w-[72px] shrink-0 text-text-dim">重启策略</span><span class="min-w-0 flex-1 text-text-sub">{{ detailRow.restartPolicy || '-' }}</span></div>
          <div class="flex gap-2"><span class="w-[72px] shrink-0 text-text-dim">重启/退出码</span><span class="min-w-0 flex-1 text-text-sub">{{ detailRow.restartCount || 0 }} 次 / {{ detailRow.exitCode ?? 0 }}</span></div>
          <div class="flex gap-2"><span class="w-[72px] shrink-0 text-text-dim">创建时间</span><span class="min-w-0 flex-1 truncate text-text-sub" :title="detailRow.createdAt">{{ detailRow.createdAt || '-' }}</span></div>
          <div class="flex gap-2"><span class="w-[72px] shrink-0 text-text-dim">端口</span><span class="min-w-0 flex-1 break-all font-mono text-text-sub">{{ detailRow.ports || '-' }}</span></div>
        </div>
        <div class="flex gap-2">
          <span class="w-[72px] shrink-0 text-text-dim">启动命令</span>
          <span class="min-w-0 flex-1 break-all font-mono text-text-sub">{{ detailRow.command || '-' }}</span>
        </div>
        <div class="flex gap-2">
          <span class="w-[72px] shrink-0 text-text-dim">网络</span>
          <span class="min-w-0 flex-1 break-all text-text-sub">{{ (detailRow.networks || []).join(', ') || '-' }}</span>
        </div>
        <div>
          <div class="mb-0.5 text-text-dim">挂载卷 ({{ (detailRow.mounts || []).length }})</div>
          <div v-if="detailRow.mounts?.length" class="max-h-[110px] overflow-auto rounded border border-line/60 bg-canvas p-1.5 font-mono text-[10px] leading-4 text-text-sub">
            <div v-for="(m, i) in detailRow.mounts" :key="i" class="break-all">{{ m }}</div>
          </div>
          <div v-else class="text-[10px] text-text-dim">无挂载</div>
        </div>
        <div>
          <div class="mb-0.5 flex items-center gap-2 text-text-dim">
            <span>环境变量 ({{ (detailRow.env || []).length }})</span>
            <span class="text-[10px] text-text-dim/70">敏感键值默认打码</span>
            <label class="ml-auto flex cursor-pointer items-center gap-1 text-[10px] text-text-sub">
              <input v-model="showEnv" type="checkbox" class="accent-[var(--tl-primary)]"/> 显示明文
            </label>
          </div>
          <div v-if="detailRow.env?.length" class="max-h-[160px] overflow-auto rounded border border-line/60 bg-canvas p-1.5 font-mono text-[10px] leading-4 text-text-sub">
            <div v-for="(e, i) in detailRow.env" :key="i" class="break-all">{{ envText(e) }}</div>
          </div>
          <div v-else class="text-[10px] text-text-dim">无环境变量</div>
        </div>
      </div>
      <template #footer>
        <button
          v-if="detailRow"
          class="flex items-center gap-1 rounded border border-line px-2 py-1 text-[11px] text-text-sub hover:text-text-main"
          @click="copyText(JSON.stringify(detailRow, null, 2), '容器信息已复制')"
        ><Copy :size="11"/> 复制信息</button>
        <button class="flex items-center gap-1 rounded border border-line px-2 py-1 text-[11px] text-text-sub hover:text-text-main" @click="detailOpen = false">
          <X :size="11"/> 关闭
        </button>
      </template>
    </ModalFrame>

    <!-- 日志弹层(可拖动) -->
    <ModalFrame v-model:show="logOpen" :title="logTitle" :width="820" max-height="62vh">
      <div class="flex items-center gap-2 pb-1.5">
        <span class="text-[10px] text-text-dim">最近 300 行(含 stderr)</span>
        <button
          class="ml-auto flex items-center gap-1 rounded px-1.5 py-0.5 text-[10px] text-text-sub hover:bg-white/5 hover:text-text-main"
          :disabled="logLoading"
          @click="loadLogs"
        ><RefreshCw :size="10" :class="logLoading ? 'animate-spin' : ''"/> 刷新</button>
      </div>
      <pre class="max-h-[48vh] select-text overflow-auto whitespace-pre-wrap break-all rounded border border-line bg-canvas p-2 font-mono text-[11px] leading-4 text-text-2">{{ logText || (logLoading ? '读取中…' : '(无输出)') }}</pre>
      <template #footer>
        <button class="flex items-center gap-1 rounded border border-line px-2 py-1 text-[11px] text-text-sub hover:text-text-main" @click="copyText(logText, '日志已复制')">
          <Copy :size="11"/> 复制日志
        </button>
        <button class="flex items-center gap-1 rounded border border-line px-2 py-1 text-[11px] text-text-sub hover:text-text-main" @click="logOpen = false">
          <X :size="11"/> 关闭
        </button>
      </template>
    </ModalFrame>

    <!-- 镜像详情弹层(可拖动) -->
    <ModalFrame v-model:show="inspectOpen" :title="inspectTitle" :width="760" max-height="78vh">
      <pre class="max-h-[58vh] select-text overflow-auto whitespace-pre-wrap break-all rounded border border-line bg-canvas p-2 font-mono text-[11px] leading-4 text-text-2">{{ inspectLoading ? '读取中…' : (inspectText || '(无输出)') }}</pre>
      <template #footer>
        <button class="flex items-center gap-1 rounded border border-line px-2 py-1 text-[11px] text-text-sub hover:text-text-main" @click="copyText(inspectText, '镜像信息已复制')">
          <Copy :size="11"/> 复制
        </button>
        <button class="flex items-center gap-1 rounded border border-line px-2 py-1 text-[11px] text-text-sub hover:text-text-main" @click="inspectOpen = false">
          <X :size="11"/> 关闭
        </button>
      </template>
    </ModalFrame>
  </div>
</template>
