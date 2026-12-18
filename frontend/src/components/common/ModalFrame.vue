<script lang="ts" setup>
/**
 * 通用可拖动弹窗外壳: 统一的标题栏、关闭按钮、拖动行为, 可选「固定默认尺寸 + 可拖拽调整大小 + 记忆」。
 * 系统规则要求所有弹窗可移动, 新弹窗优先复用本组件, 避免各自复制拖动逻辑。
 * - 默认(resizable=false): 行为与原实现一致(固定宽度、高度随内容, 仅内存拖动位置);
 * - resizable=true: 打开时为固定默认尺寸(切换内容不跳变), 支持四边/四角拖拽缩放、
 *   标题栏拖动、标题栏双击或复位按钮恢复默认, 按 storageKey 记忆尺寸与位置(localStorage)。
 */
import {computed, reactive, ref, watch} from 'vue'
import {NModal} from 'naive-ui'
import {RotateCcw} from 'lucide-vue-next'

const props = withDefaults(defineProps<{
  show: boolean
  title: string
  width?: number
  /** 内容区最大高度(仅非 resizable 模式生效)。 */
  maxHeight?: string
  /** 是否启用固定尺寸 + 拖拽调整大小。 */
  resizable?: boolean
  /** resizable 模式的默认宽/高(未传时宽度取 width, 高度取视口 70%)。 */
  defaultWidth?: number
  defaultHeight?: number
  minWidth?: number
  minHeight?: number
  /** 尺寸/位置持久化标识(相同标识共用一份记忆); 不传时仅本次运行内有效。 */
  storageKey?: string
}>(), {
  width: 480,
  maxHeight: '70vh',
  resizable: false,
  minWidth: 480,
  minHeight: 360
})

const emit = defineEmits<{
  'update:show': [v: boolean]
}>()

/** 视口尺寸(实时读取, 避免窗口大小变化后边界判断失真)。 */
function viewport() {
  return {vw: Math.max(640, window.innerWidth), vh: Math.max(480, window.innerHeight)}
}

/** 几何状态: w/h 仅 resizable 模式使用; x/y 为相对居中位置的偏移。 */
const geo = reactive({w: 0, h: 0, x: 0, y: 0})
/** 弹窗根元素(拖动/缩放时读取实际屏幕位置, 兼容非 resizable 的自适应高度)。 */
const frameRef = ref<HTMLElement | null>(null)
const interacting = ref(false)
/** 当前交互类型: move 拖动位置 / 缩放 */
const mode = ref<'' | 'move' | 'resize'>('')
/** 交互开始时的指针、几何快照与屏幕绝对位置 */
const snap = reactive({
  px: 0, py: 0, x: 0, y: 0, w: 0, h: 0,
  left: 0, top: 0, right: 0, bottom: 0,
  /** 居中布局基准(绝对坐标 = 基准 + geo 偏移), 拖动过程中保持不变 */
  baseLeft: 0, baseTop: 0
})
/** 缩放方向: 左/上边为 -1, 右/下边为 +1(仅对应轴参与) */
const dir = reactive({x: 0, y: 0})
/** 交互期间遮罩光标 */
const cursor = ref('default')

const maxW = () => Math.round(viewport().vw * 0.95)
const maxH = () => Math.round(viewport().vh * 0.92)

function clampSize(w: number, h: number) {
  const loW = Math.min(props.minWidth, maxW())
  const loH = Math.min(props.minHeight, maxH())
  return {w: Math.max(loW, Math.min(maxW(), Math.round(w))), h: Math.max(loH, Math.min(maxH(), Math.round(h)))}
}

/**
 * 绝对位置钳制(视口坐标): 水平方向至少保留 80px 在视口内, 竖直方向标题栏不出视口。
 * 说明: geo.x/geo.y 是相对居中位置的偏移(可为负), 不能直接与视口坐标比较,
 * 因此统一换算为屏幕绝对 left/top 再钳制, 避免「拖不回左/上」以及首次拖动跳位。
 */
function clampAbs(left: number, top: number, w: number) {
  const {vw, vh} = viewport()
  return {
    left: Math.max(80 - w, Math.min(vw - 80, Math.round(left))),
    top: Math.max(0, Math.min(vh - 44, Math.round(top)))
  }
}

/** 按居中基准把绝对位置换算回 geo 偏移并钳制(用于读取历史记忆位置)。 */
function clampOffset(x: number, y: number, w: number, h: number) {
  const {vw, vh} = viewport()
  const bx = (vw - w) / 2
  const by = (vh - h) / 2
  const pos = clampAbs(bx + x, by + y, w)
  return {x: pos.left - bx, y: pos.top - by}
}

/** 默认几何: 固定默认尺寸(不超过视口 95%), 居中(x=y=0)。 */
function defaultGeo() {
  const {vw, vh} = viewport()
  const wantW = props.defaultWidth ?? props.width
  const wantH = props.defaultHeight ?? Math.round(vh * 0.7)
  const size = clampSize(wantW, wantH)
  return {w: size.w, h: size.h, x: 0, y: 0}
}

function loadGeo() {
  const d = defaultGeo()
  if (!props.storageKey) return d
  try {
    const raw = JSON.parse(localStorage.getItem('tl.modal.' + props.storageKey) || 'null')
    if (raw && Number.isFinite(raw.w) && Number.isFinite(raw.h)) {
      const size = clampSize(Number(raw.w), Number(raw.h))
      const pos = clampOffset(Number(raw.x) || 0, Number(raw.y) || 0, size.w, size.h)
      return {w: size.w, h: size.h, x: pos.x, y: pos.y}
    }
  } catch { /* 本地配置损坏时回退默认 */ }
  return d
}

function saveGeo() {
  if (!props.resizable || !props.storageKey) return
  try {
    localStorage.setItem('tl.modal.' + props.storageKey, JSON.stringify({w: geo.w, h: geo.h, x: geo.x, y: geo.y}))
  } catch { /* 存储不可用不影响弹窗功能 */ }
}

/** 复位为默认尺寸/位置 */
function resetGeo() {
  const d = defaultGeo()
  geo.w = d.w
  geo.h = d.h
  geo.x = 0
  geo.y = 0
  saveGeo()
}

// 每次打开时: resizable 模式恢复记忆(或默认)几何; 非 resizable 模式保持偏移归零
watch(() => props.show, (open) => {
  if (!open) return
  if (props.resizable) {
    const g = loadGeo()
    geo.w = g.w
    geo.h = g.h
    geo.x = g.x
    geo.y = g.y
  } else {
    geo.x = 0
    geo.y = 0
  }
  interacting.value = false
  mode.value = ''
}, {immediate: true})

/* ---- 拖动 / 缩放交互 ---- */
function begin(m: 'move' | 'resize', e: PointerEvent) {
  if (e.button !== 0) return
  const el = frameRef.value
  if (!el) return
  const r = el.getBoundingClientRect()
  mode.value = m
  interacting.value = true
  snap.px = e.clientX
  snap.py = e.clientY
  snap.x = geo.x
  snap.y = geo.y
  snap.w = props.resizable ? geo.w : r.width
  snap.h = props.resizable ? geo.h : r.height
  snap.left = r.left
  snap.top = r.top
  snap.right = r.right
  snap.bottom = r.bottom
  // 组件由 NModal 居中布局, 记录「居中基准」: 绝对坐标 = 基准 + geo 偏移
  snap.baseLeft = r.left - geo.x
  snap.baseTop = r.top - geo.y
  cursor.value = m === 'move' ? 'move'
    : dir.x !== 0 && dir.y !== 0 ? 'nwse-resize'
      : dir.x !== 0 ? 'ew-resize' : 'ns-resize'
  window.addEventListener('pointermove', onMove)
  window.addEventListener('pointerup', onUp, {once: true})
  window.addEventListener('pointercancel', onUp, {once: true})
}

function onMove(e: PointerEvent) {
  if (!mode.value) return
  const dx = e.clientX - snap.px
  const dy = e.clientY - snap.py
  if (mode.value === 'move') {
    const pos = clampAbs(snap.left + dx, snap.top + dy, snap.w)
    geo.x = pos.left - snap.baseLeft
    geo.y = pos.top - snap.baseTop
    return
  }
  // 缩放: 左/上边拖动 = 改尺寸同时移动位置(对边不动); 右/下边拖动 = 仅改尺寸
  const size = clampSize(
    snap.w + (dir.x > 0 ? dx : dir.x < 0 ? -dx : 0),
    snap.h + (dir.y > 0 ? dy : dir.y < 0 ? -dy : 0)
  )
  const left = dir.x < 0 ? snap.right - size.w : snap.left
  const top = dir.y < 0 ? snap.bottom - size.h : snap.top
  const pos = clampAbs(left, top, size.w)
  // 尺寸变化后居中基准随宽度/高度偏移半个差值
  const baseLeft = snap.baseLeft + (snap.w - size.w) / 2
  const baseTop = snap.baseTop + (snap.h - size.h) / 2
  geo.w = size.w
  geo.h = size.h
  geo.x = pos.left - baseLeft
  geo.y = pos.top - baseTop
}

function onUp() {
  window.removeEventListener('pointermove', onMove)
  mode.value = ''
  interacting.value = false
  saveGeo()
}

/** 标题栏按下: 拖动窗口位置 */
function startDrag(e: PointerEvent) {
  if ((e.target as HTMLElement)?.closest('button')) return
  // 阻止标题栏按下时的默认文本选择/指针行为
  e.preventDefault()
  dir.x = 0
  dir.y = 0
  begin('move', e)
}

/** 双击标题栏恢复默认尺寸/位置 */
function onTitleDblClick() {
  if (props.resizable) resetGeo()
}

/** 缩放手柄按下: dx/dy 取值 -1(左/上) / 0(不参与) / 1(右/下) */
function startResize(e: PointerEvent, dx: -1 | 0 | 1, dy: -1 | 0 | 1) {
  if (!props.resizable) return
  dir.x = dx
  dir.y = dy
  begin('resize', e)
}

const handles: {dx: -1 | 0 | 1; dy: -1 | 0 | 1; cls: string}[] = [
  {dx: -1, dy: 0, cls: 'left-0 top-2 bottom-2 w-[5px]'},
  {dx: 1, dy: 0, cls: 'right-0 top-2 bottom-2 w-[5px]'},
  {dx: 0, dy: -1, cls: 'top-0 left-2 right-2 h-[5px]'},
  {dx: 0, dy: 1, cls: 'bottom-0 left-2 right-2 h-[5px]'},
  {dx: -1, dy: -1, cls: 'left-0 top-0 h-2.5 w-2.5'},
  {dx: 1, dy: 1, cls: 'right-0 bottom-0 h-2.5 w-2.5'},
  {dx: 1, dy: -1, cls: 'right-0 top-0 h-2.5 w-2.5'},
  {dx: -1, dy: 1, cls: 'left-0 bottom-0 h-2.5 w-2.5'}
]

const frameStyle = computed(() => {
  const base: Record<string, string> = {transform: `translate(${geo.x}px, ${geo.y}px)`}
  if (props.resizable) {
    base.width = geo.w + 'px'
    base.height = geo.h + 'px'
  } else {
    base.width = props.width + 'px'
  }
  return base
})

function close() {
  emit('update:show', false)
}
</script>

<template>
  <n-modal
    :show="props.show"
    :mask-closable="false"
    :auto-focus="false"
    @update:show="(v: boolean) => emit('update:show', v)"
  >
    <div
      ref="frameRef"
      class="relative flex flex-col overflow-hidden rounded-lg border border-line bg-panel shadow-2xl shadow-black/50"
      :style="frameStyle"
    >
      <!-- 标题栏(可拖动; 双击复位) -->
      <div
        class="flex h-9 shrink-0 cursor-move items-center gap-2 border-b border-line bg-raised px-3 select-none"
        :title="props.resizable ? '按住拖动窗口 · 双击恢复默认尺寸/位置' : '按住拖动窗口'"
        @pointerdown="startDrag"
        @dblclick="onTitleDblClick"
      >
        <span class="min-w-0 truncate text-[13px] font-semibold text-text-main">{{ props.title }}</span>
        <button
          v-if="props.resizable"
          class="ml-auto shrink-0 rounded p-0.5 text-text-dim hover:bg-white/10 hover:text-text-main"
          title="恢复默认尺寸/位置"
          @pointerdown.stop
          @click="resetGeo"
        ><RotateCcw :size="13"/></button>
        <button
          class="shrink-0 rounded p-0.5 text-text-dim hover:bg-white/10 hover:text-text-main"
          :class="props.resizable ? '' : 'ml-auto'"
          title="关闭"
          @pointerdown.stop
          @click="close"
        >✕</button>
      </div>
      <!-- 内容区: resizable 模式下占满剩余高度内部滚动; 否则沿用 maxHeight -->
      <div
        class="min-h-0 overflow-y-auto p-3"
        :class="props.resizable ? 'flex-1' : ''"
        :style="props.resizable ? undefined : {maxHeight: props.maxHeight}"
      >
        <slot/>
      </div>
      <div v-if="$slots.footer" class="flex shrink-0 items-center justify-end gap-2 border-t border-line px-3 py-2">
        <slot name="footer"/>
      </div>

      <!-- 缩放手柄(仅 resizable): 四边 + 四角 -->
      <template v-if="props.resizable">
        <div
          v-for="(h, i) in handles"
          :key="i"
          class="absolute z-10"
          :class="[h.cls, h.dx !== 0 && h.dy !== 0 ? (h.dx === h.dy ? 'cursor-nwse-resize' : 'cursor-nesw-resize') : h.dx !== 0 ? 'cursor-ew-resize' : 'cursor-ns-resize']"
          @pointerdown.stop="startResize($event, h.dx, h.dy)"
        />
      </template>

      <!-- 交互遮罩: 拖动/缩放期间接管指针事件, 避免输入框/iframe 吞事件。
           必须留在根节点内(经 Teleport 挂到 body): NModal 仅渲染 slot 的第一个子节点,
           若作为 n-modal 的第二个根节点会在 interacting=true 时让整个弹窗被丢弃。 -->
      <Teleport to="body">
        <div v-if="interacting" class="fixed inset-0 z-[10000]" :style="{cursor}"/>
      </Teleport>
    </div>
  </n-modal>
</template>
