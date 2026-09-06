<script lang="ts" setup>
import {computed, ref} from 'vue'
import type {Component} from 'vue'
import {ChevronDown, FileText, Keyboard, Plug, Star, Terminal, X} from 'lucide-vue-next'
import {useMessage} from 'naive-ui'
import NoteEditDialog from '@/components/note/NoteEditDialog.vue'
import {useSessionStore} from '@/stores/session'
import {useTabStore} from '@/stores/tab'
import {activePaneTarget, execOnPane, execRawOnPane, paneEngine} from '@/utils/exec'
import {protocolMeta} from '@/utils/protocol'
import {NoteUpdate} from '@/bridge'
import {model} from '../../../wailsjs/go/models'

type Favorite = model.Favorite
type Session = model.SessionConfig
type Macro = model.MacroRecord

const session = useSessionStore()
const tabStore = useTabStore()
const message = useMessage()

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
async function runMacro(refId: string) {
  const m: Macro | undefined = session.macros.find((x) => x.id === refId)
  if (!m || !m.events?.length) return message.warning('该宏没有可回放内容')
  const t = activePaneTarget()
  if (!t.pane || !paneEngine(t.pane)) return message.warning('请先打开终端会话再回放')
  if (!t.live) return message.warning(`「${t.pane.title}」尚未连接`)
  for (const ev of m.events) {
    if (!ev.keyChar) continue
    if (Number(ev.delayMs) > 0) await new Promise((r) => setTimeout(r, Number(ev.delayMs)))
    await execRawOnPane(t.pane, ev.keyChar)
  }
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

// ---- 列表拖拽排序(同类型内) ----
const dragId = ref('')
const dropId = ref('')
const dropAt = ref<'before' | 'after'>('before')

function onDragStart(it: Item, ev: DragEvent) {
  dragId.value = it.id
  ev.dataTransfer?.setData('text/x-tl-fav', it.id)
  if (ev.dataTransfer) ev.dataTransfer.effectAllowed = 'move'
}
function onDragOver(it: Item, ev: DragEvent) {
  if (!dragId.value || dragId.value === it.id) return
  ev.preventDefault()
  const rect = (ev.currentTarget as HTMLElement).getBoundingClientRect()
  dropId.value = it.id
  dropAt.value = ev.clientY - rect.top < rect.height / 2 ? 'before' : 'after'
}
function clearDrop() {
  dropId.value = ''
}
async function onDrop(it: Item, ev: DragEvent) {
  ev.preventDefault()
  ev.stopPropagation()
  const srcId = ev.dataTransfer?.getData('text/x-tl-fav') || dragId.value
  if (!srcId || srcId === it.id) {
    clearDrop()
    return
  }
  const type = it.type
  const list = [...listOf(type)]
  const from = list.findIndex((x) => x.id === srcId)
  if (from < 0) {
    clearDrop()
    return
  }
  const [src] = list.splice(from, 1)
  let to = list.findIndex((x) => x.id === it.id)
  if (to < 0) to = list.length
  if (dropAt.value === 'after') to += 1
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
  clearDrop()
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
            class="group flex cursor-pointer items-center gap-1 rounded px-1.5 py-1 text-[11px] transition"
            :class="[
              dropId === it.id ? (dropAt === 'before' ? 'shadow-[inset_0_2px_0_var(--tl-primary)]' : 'shadow-[inset_0_-2px_0_var(--tl-primary)]') : '',
              'hover:bg-white/5'
            ]"
            draggable="true"
            @click="onClick(it)"
            @dragstart="onDragStart(it, $event)"
            @dragover="onDragOver(it, $event)"
            @drop="onDrop(it, $event)"
            @dragend="clearDrop"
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
  </div>

  <NoteEditDialog
    v-model:show="noteDialog.show"
    :item="noteDialog.item"
    :folder-paths="session.noteFolders"
    @save="onNoteSave"
  />
</template>
