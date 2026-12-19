<script lang="ts" setup>
import {computed, ref} from 'vue'
import type {Component} from 'vue'
import {ChevronDown, FileText, Globe, KeyRound, Layers3, Keyboard, Plug, Star, Terminal, X} from 'lucide-vue-next'
import {useMessage} from 'naive-ui'
import NoteEditDialog from '@/components/note/NoteEditDialog.vue'
import {useSessionStore} from '@/stores/session'
import {useTabStore} from '@/stores/tab'
import {activePaneTarget, execOnPane, paneEngine} from '@/utils/exec'
import {useMacroReplay} from '@/composables/useMacroReplay'
import {protocolMeta} from '@/utils/protocol'
import {NoteUpdate} from '@/bridge'
import {model} from '@/bridge/models'
import {startPointerDrag, type DropDetail} from '@/utils/pointerDrag'

type Favorite = model.Favorite
type Session = model.SessionConfig
type Macro = model.MacroRecord

const session = useSessionStore()
const tabStore = useTabStore()
const message = useMessage()
const {replayMacro} = useMacroReplay()

/** 快捷区入口: 复用 AppShell 的菜单 action 分发, 避免重复实现弹窗开关。 */
const emit = defineEmits<{action: [key: string]}>()
const quickActions = [
  {key: 'terminal-multiexec', label: '多窗口批量执行', icon: Layers3},
  {key: 'tools-tunnel', label: 'SSH 隧道', icon: Globe},
  {key: 'tools-credential', label: '凭证管理', icon: KeyRound}
] as const

const typeDefs: {type: Favorite['type']; label: string; icon: Component; color: string}[] = [
  {type: 'session', label: '会话', icon: Plug, color: '#3D8BFF'},
  {type: 'command', label: '命令', icon: Terminal, color: '#2DD4BF'},
  {type: 'macro', label: '宏', icon: Keyboard, color: '#FBBF24'},
  {type: 'note', label: '笔记', icon: FileText, color: '#A78BFA'}
]

interface Item {
  id: string
  type: Favorite['type']
  refId: string
  title: string
  subtitle?: string
}

const items = computed<Item[]>(() =>
  session.starred.map((f) => {
    let title = '未命名'
    let subtitle = ''
    if (f.type === 'session') {
      const s: Session | undefined = session.sessionById(f.refId)
      title = s?.name || '会话'
      subtitle = s ? s.host || '' : ''
    } else if (f.type === 'command') {
      title = session.commands.find((c) => c.id === f.refId)?.name || '命令'
    } else if (f.type === 'macro') {
      title = session.macros.find((x) => x.id === f.refId)?.name || '宏'
    } else if (f.type === 'note') {
      title = session.notes.find((n) => n.id === f.refId)?.title || '笔记'
    }
    return {id: f.id, type: f.type as Favorite['type'], refId: f.refId, title, subtitle}
  })
)

const listOf = (type: string) => items.value.filter((x) => x.type === type)
const countOf = (type: string) => listOf(type).length

// ---- 下拉开关 ----
const openType = ref<Favorite['type'] | ''>('')
function toggle(type: Favorite['type']) {
  openType.value = openType.value === type ? '' : type
}

// ---- 执行 ----
function runSession(id: string) {
  const s = session.sessionById(id)
  if (!s) return
  tabStore.openTab({
    kind: 'session',
    sessionId: s.id,
    title: s.name,
    protocol: s.protocol,
    color: s.protocol === 'ssh' && s.username === 'root' ? '#F87171' : protocolMeta(s.protocol).color
  })
}
async function send(text: string) {
  const t = activePaneTarget()
  if (!t.pane || !paneEngine(t.pane)) return message.warning('请先打开终端会话再执行')
  if (!t.live) return message.warning(`「${t.pane.title}」尚未连接`)
  await execOnPane(t.pane, text)
}
async function runCommand(refId: string) {
  const c = session.commands.find((x) => x.id === refId)
  if (!c || !c.command) return message.warning('该命令内容为空')
  await send(c.command)
}
function runMacro(refId: string) {
  const m: Macro | undefined = session.macros.find((x) => x.id === refId)
  if (!m) return message.warning('该宏不存在或已删除')
  void replayMacro(m)
}

const noteDialog = ref<{show: boolean; item: model.NoteRecord | null}>({show: false, item: null})
function openNote(refId: string) {
  const x = session.notes.find((n) => n.id === refId)
  if (!x) return message.warning('笔记不存在或已删除')
  noteDialog.value = {show: true, item: x}
}
async function onNoteSave(payload: model.NoteRecord, isNew: boolean) {
  if (isNew) return
  try {
    payload.updatedAt = new Date().toISOString()
    await NoteUpdate(payload)
    await session.refreshNotes()
    noteDialog.value.show = false
  } catch (e) {
    message.error(String(e))
  }
}

function onClick(it: Item) {
  if (it.type === 'session') runSession(it.refId)
  else if (it.type === 'command') void runCommand(it.refId)
  else if (it.type === 'macro') void runMacro(it.refId)
  else openNote(it.refId)
  openType.value = ''
}
function unstar(it: Item) {
  void session.toggleStar(it.type, it.refId)
}

// ---- 列表拖拽排序(同类型内, 指针拖拽) ----
function onPointerDown(it: Item, ev: PointerEvent) {
  startPointerDrag(ev, {type: 'favorite', id: it.id, itemType: it.type, label: it.title})
}

async function onDrop(it: Item, ev: Event) {
  const detail = (ev as CustomEvent<DropDetail>).detail
  const payload = detail?.payload
  if (!payload || payload.type !== 'favorite') return
  const srcId = typeof payload.id === 'string' ? payload.id : ''
  if (!srcId || srcId === it.id) return
  const type = it.type
  const list = [...listOf(type)]
  const from = list.findIndex((x) => x.id === srcId)
  if (from < 0) return
  const [src] = list.splice(from, 1)
  let to = list.findIndex((x) => x.id === it.id)
  if (to < 0) to = list.length
  if (detail.position === 'after') to += 1
  list.splice(Math.max(0, to), 0, src)
  // 组装全局顺序: 固定四段(会话/命令/宏/笔记), 当前类型用重排后的 list
  const groupOrder = ['session', 'command', 'macro', 'note'] as const
  const out: string[] = []
  for (const t of groupOrder) {
    if (t === type) {
      for (const x of list) out.push(x.id)
    } else {
      for (const cur of items.value) {
        if (cur.type === t) out.push(cur.id)
      }
    }
  }
  try {
    await session.reorderFavorites(out)
  } catch (e) {
    message.error(String(e))
  }
}
</script>

<template>
  <div class="relative flex h-[28px] shrink-0 items-center gap-0.5 border-b border-line bg-panel px-2">
    <!-- 标题 -->
    <span class="mr-2 flex shrink-0 items-center gap-1 text-[11px] font-semibold text-text-sub">
      <Star :size="12" class="fill-warn text-warn"/>
      收藏
    </span>
    <!-- 四个类型按钮(各自下拉) -->
    <div
      v-for="d in typeDefs"
      :key="d.type"
      class="relative"
    >
      <button
        class="flex items-center gap-1 rounded px-2 py-[3px] text-[11px] transition"
        :class="openType === d.type
          ? 'bg-primary/15 font-semibold text-primary'
          : 'text-text-sub hover:bg-white/5 hover:text-text-main'"
        @click="toggle(d.type)"
      >
        <component :is="d.icon" :size="12" :style="{color: d.color}"/>
        {{ d.label }}
        <span v-if="countOf(d.type)" class="text-text-dim">{{ countOf(d.type) }}</span>
        <ChevronDown :size="10" class="text-text-dim"/>
      </button>

      <!-- 下拉面板 -->
      <div
        v-if="openType === d.type"
        class="absolute left-0 top-full z-[60] mt-1 w-[260px] overflow-hidden rounded-md border border-line bg-panel shadow-xl shadow-black/40"
      >
        <div class="border-b border-line bg-raised/60 px-2 py-1 text-[11px] font-semibold text-text-sub">
          {{ d.label }}收藏
        </div>
        <div class="max-h-[320px] min-h-[48px] overflow-y-auto p-1">
          <div
            v-for="it in listOf(d.type)"
            :key="it.id"
            class="group flex cursor-pointer items-center gap-1 rounded px-1.5 py-1 text-[11px] transition hover:bg-white/5"
            data-tl-drop="favorite"
            data-tl-drop-accept="favorite"
            data-tl-drop-sort="y"
            @pointerdown="onPointerDown(it, $event)"
            @click="onClick(it)"
            @tl-drop="onDrop(it, $event)"
          >
            <span class="flex min-w-0 flex-1 items-center gap-1">
              <span class="truncate text-text-main">{{ it.title }}</span>
              <span v-if="it.subtitle" class="truncate text-text-dim">· {{ it.subtitle }}</span>
            </span>
            <span class="cursor-grab text-text-dim opacity-0 group-hover:opacity-100" title="拖拽排序">⋮⋮</span>
            <button
              class="text-text-dim opacity-0 transition hover:!text-danger group-hover:opacity-100"
              title="取消收藏"
              @click.stop="unstar(it)"
            ><X :size="10"/></button>
          </div>
          <div v-if="!listOf(d.type).length" class="px-2 py-4 text-center text-[11px] text-text-dim">
            暂无{{ d.label }}收藏
          </div>
        </div>
      </div>
    </div>

    <!-- 快捷区(与收藏分栏): 常用功能直接入口, 复用菜单 action -->
    <div class="ml-auto flex shrink-0 items-center gap-0.5 border-l border-line pl-2">
      <span class="mr-1 flex shrink-0 items-center gap-1 text-[11px] font-semibold text-text-sub">
        <Layers3 :size="12" class="text-primary"/>
        快捷
      </span>
      <button
        v-for="q in quickActions"
        :key="q.key"
        class="flex items-center gap-1 rounded px-2 py-[3px] text-[11px] text-text-sub transition hover:bg-primary/10 hover:text-primary"
        :title="q.label"
        @click="emit('action', q.key)"
      >
        <component :is="q.icon" :size="12"/>
        {{ q.label }}
      </button>
    </div>
  </div>

  <NoteEditDialog
    v-model:show="noteDialog.show"
    :item="noteDialog.item"
    :folder-paths="session.noteFolders"
    @save="onNoteSave"
  />
</template>
