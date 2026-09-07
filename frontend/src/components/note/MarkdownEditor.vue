<script lang="ts" setup>
/**
 * Markdown 三模式编辑器。
 * 供笔记编辑弹窗使用, 实现三种编辑体验:
 *   1. 源码编辑       (source):   textarea 直编 markdown, 工具栏基于选区插入语法;
 *   2. 实时渲染编辑   (wysiwyg):  contenteditable 所见即所得, 工具栏走 execCommand;
 *   3. 源码实时预览   (split):    左 textarea + 右实时渲染, 支持拖拽分栏。
 *
 * 数据流:
 *   - modelValue 始终是 markdown 源码(v-model 双向绑定)。
 *   - source/split 直接编辑源码; split 右侧与 wysiwyg 经 mdToHtml 渲染(DOMPurify 清洗)。
 *   - wysiwyg 编辑的是 DOM, 输入防抖后经 htmlToMd 转回源码并同步 modelValue;
 *     切离模式/保存前调用 flush() 强制同步, 避免最后一击丢失。
 */
import {computed, nextTick, ref, watch} from 'vue'
import {
  Bold, Braces, Code2, Columns2, Heading1, Heading2, Heading3, Image as ImageIcon,
  Italic, Link2, List, ListOrdered, Minus, Quote, Strikethrough, Table as TableIcon,
  Undo2, Redo2, PenTool
} from 'lucide-vue-next'
import {htmlToMd, mdToHtml} from '@/utils/markdown'
import {promptForInput} from '@/utils/prompt'

const props = defineProps<{
  modelValue: string
  placeholder?: string
  /** 编辑器内容区高度(px) */
  height?: number
}>()
const emit = defineEmits<{'update:modelValue': [v: string]}>()

/* ---------- 模式 ---------- */
type Mode = 'source' | 'wysiwyg' | 'split'
// 默认「源码实时预览」: 编辑与渲染同屏, 运维信息密度高; 可一键切源码/所见即所得
const mode = ref<Mode>('split')
const modeList: {key: Mode; label: string; icon: typeof Code2; title: string}[] = [
  {key: 'source', label: '源码', icon: Code2, title: '源码编辑'},
  {key: 'wysiwyg', label: '渲染', icon: PenTool, title: '实时渲染编辑(所见即所得)'},
  {key: 'split', label: '分屏', icon: Columns2, title: '源码实时预览'}
]

const contentHeight = computed(() => props.height || 340)

/* ---------- 源码侧(textarea)双向绑定 ---------- */
const sourceRef = ref<HTMLTextAreaElement | null>(null)
const source = computed({
  get: () => props.modelValue,
  set: (v: string) => emit('update:modelValue', v)
})

/* ---------- WYSIWYG 侧 ---------- */
const wysRef = ref<HTMLDivElement | null>(null)
const dirty = ref(false)
let syncTimer: ReturnType<typeof setTimeout> | null = null

/** 以当前 modelValue 重建 wysiwyg 内容(仅在进入该模式时调用, 防光标跳动) */
function loadWysiwygHtml() {
  if (!wysRef.value) return
  const html = mdToHtml(props.modelValue || '')
  if (wysRef.value.innerHTML !== html) wysRef.value.innerHTML = html
  dirty.value = false
}

/** 把 wysiwyg 的 DOM 内容同步为 markdown 源码 */
function syncWysiwygToModel() {
  if (!wysRef.value) return
  if (syncTimer) {
    clearTimeout(syncTimer)
    syncTimer = null
  }
  const md = htmlToMd(wysRef.value.innerHTML)
  dirty.value = false
  if (md !== props.modelValue) emit('update:modelValue', md)
}

function onWysiwygInput() {
  dirty.value = true
  if (syncTimer) clearTimeout(syncTimer)
  syncTimer = setTimeout(syncWysiwygToModel, 400)
}

/** 粘贴内容一律转纯文本, 防止样式/脚本进入 contenteditable 与源码 */
function onWysiwygPaste(e: ClipboardEvent) {
  const text = e.clipboardData?.getData('text/plain')
  e.preventDefault()
  if (text === undefined) return
  document.execCommand('insertText', false, text)
}

watch(mode, (v, old) => {
  if (old === 'wysiwyg') syncWysiwygToModel() // 离开渲染模式前先同步
  if (v === 'wysiwyg') {
    void nextTick(loadWysiwygHtml)
  }
})

/** 供父组件(保存弹窗)调用: 强制同步 wysiwyg 到 modelValue */
function flush() {
  if (mode.value === 'wysiwyg') syncWysiwygToModel()
}
defineExpose({flush, mode})

/* ---------- 预览渲染(split 右侧) ---------- */
const previewHtml = computed(() => mdToHtml(props.modelValue || ''))

/* ---------- 源码分栏宽度 ---------- */
const splitRatio = ref(50) // 左栏百分比
const splitContainer = ref<HTMLDivElement | null>(null)
function onSplitDrag(e: PointerEvent) {
  const container = splitContainer.value?.parentElement
  const rect = container?.getBoundingClientRect()
  if (!rect || rect.width === 0) return
  const pct = ((e.clientX - rect.left) / rect.width) * 100
  splitRatio.value = Math.max(20, Math.min(80, pct))
}
function startSplitDrag(e: PointerEvent) {
  e.preventDefault()
  onSplitDrag(e)
  window.addEventListener('pointermove', onSplitDrag)
  const up = () => {
    window.removeEventListener('pointermove', onSplitDrag)
  }
  window.addEventListener('pointerup', up, {once: true})
}

/* ---------- 工具栏: 统一命令, 按模式分发 ---------- */
type Action =
  | 'bold' | 'italic' | 'strike'
  | 'h1' | 'h2' | 'h3'
  | 'quote' | 'ul' | 'ol'
  | 'codeblock' | 'link' | 'image' | 'table' | 'hr'
  | 'undo' | 'redo'

interface ToolItem {
  key: Action
  icon: typeof Bold
  title: string
}

// 富文本(execCommand)与源码都适用的常规命令集; link/image/table 差异大, 单独实现
const toolItems: ToolItem[] = [
  {key: 'h1', icon: Heading1, title: '一级标题'},
  {key: 'h2', icon: Heading2, title: '二级标题'},
  {key: 'h3', icon: Heading3, title: '三级标题'},
  {key: 'bold', icon: Bold, title: '加粗'},
  {key: 'italic', icon: Italic, title: '斜体'},
  {key: 'strike', icon: Strikethrough, title: '删除线'},
  {key: 'quote', icon: Quote, title: '引用'},
  {key: 'ul', icon: List, title: '无序列表'},
  {key: 'ol', icon: ListOrdered, title: '有序列表'},
  {key: 'codeblock', icon: Braces, title: '代码块'},
  {key: 'link', icon: Link2, title: '插入链接'},
  {key: 'image', icon: ImageIcon, title: '插入图片'},
  {key: 'table', icon: TableIcon, title: '插入表格'},
  {key: 'hr', icon: Minus, title: '分隔线'},
  {key: 'undo', icon: Undo2, title: '撤销'},
  {key: 'redo', icon: Redo2, title: '重做'}
]

function onAction(a: Action) {
  if (mode.value === 'wysiwyg') wysiwygAction(a)
  else sourceAction(a)
}

/* ---------- WYSIWYG execCommand ---------- */
function wysiwygAction(a: Action) {
  const el = wysRef.value
  if (!el) return
  el.focus()
  switch (a) {
    case 'bold': document.execCommand('bold'); break
    case 'italic': document.execCommand('italic'); break
    case 'strike': document.execCommand('strikeThrough'); break
    case 'h1': document.execCommand('formatBlock', false, 'h1'); break
    case 'h2': document.execCommand('formatBlock', false, 'h2'); break
    case 'h3': document.execCommand('formatBlock', false, 'h3'); break
    case 'quote': document.execCommand('formatBlock', false, 'blockquote'); break
    case 'ul': document.execCommand('insertUnorderedList'); break
    case 'ol': document.execCommand('insertOrderedList'); break
    case 'codeblock': insertCodeblock(el); break
    case 'link': void insertLinkWys(el); break
    case 'image': void insertImageWys(el); break
    case 'table': insertTableWys(el); break
    case 'hr': document.execCommand('insertHorizontalRule'); break
    case 'undo': document.execCommand('undo'); break
    case 'redo': document.execCommand('redo'); break
  }
  onWysiwygInput()
}

function insertCodeblock(el: HTMLDivElement) {
  const sel = window.getSelection()
  const txt = sel?.toString()?.trim() || 'code'
  const snippet = '<pre><code class="language-text">' + escapeHtml(txt) + '\n</code></pre>'
  document.execCommand('insertHTML', false, snippet + '<p><br></p>')
}

function escapeHtml(s: string): string {
  return s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
}

async function insertLinkWys(el: HTMLDivElement) {
  const url = await promptForInput({title: '插入链接', message: '输入链接地址', placeholder: 'https://…'})
  if (!url) return
  el.focus()
  document.execCommand('createLink', false, url)
  // 让链接新窗口打开
  const a = window.getSelection()?.anchorNode?.parentElement?.closest?.('a') as HTMLAnchorElement | null
  if (a) a.target = '_blank'
}

async function insertImageWys(el: HTMLDivElement) {
  const url = await promptForInput({title: '插入图片', message: '输入图片地址', placeholder: 'https://…/img.png'})
  if (!url) return
  el.focus()
  document.execCommand('insertImage', false, url)
}

function insertTableWys(el: HTMLDivElement) {
  const html =
    '<table><thead><tr><th>列1</th><th>列2</th></tr></thead>' +
    '<tbody><tr><td><br></td><td><br></td></tr><tr><td><br></td><td><br></td></tr></tbody></table>'
  document.execCommand('insertHTML', false, html)
}

/* ---------- 源码(textarea)插入 markdown ---------- */
function sourceAction(a: Action) {
  const ta = sourceRef.value
  if (!ta) return
  ta.focus()
  const {selectionStart: s, selectionEnd: e} = ta
  const sel = ta.value.slice(s, e)
  switch (a) {
    case 'bold': return wrap(ta, s, e, '**', '**')
    case 'italic': return wrap(ta, s, e, '*', '*')
    case 'strike': return wrap(ta, s, e, '~~', '~~')
    case 'h1': return linePrefix(ta, s, e, '# ')
    case 'h2': return linePrefix(ta, s, e, '## ')
    case 'h3': return linePrefix(ta, s, e, '### ')
    case 'quote': return linePrefix(ta, s, e, '> ')
    case 'ul': return linePrefix(ta, s, e, '- ')
    case 'ol': return numPrefix(ta, s, e)
    case 'codeblock': return codeblock(ta, s, e, sel)
    case 'link': return link(ta, s, e, sel)
    case 'image': return image(ta, s, e, sel)
    case 'table': return table(ta, s, e)
    case 'hr': return wrapBlock(ta, s, e, '\n---\n')
    // textarea 保持浏览器原生撤销/重做栈
    case 'undo': return document.execCommand('undo')
    case 'redo': return document.execCommand('redo')
  }
}

function applyEdit(ta: HTMLTextAreaElement, s: number, e: number, value: string, caret: number) {
  ta.value = value
  emit('update:modelValue', value)
  requestAnimationFrame(() => {
    ta.focus()
    ta.setSelectionRange(caret, caret)
  })
}

/** 包裹选中文本: **x** / [x](url) 等 */
function wrap(ta: HTMLTextAreaElement, s: number, e: number, pre: string, post: string) {
  const sel = ta.value.slice(s, e) || '文字'
  const value = ta.value.slice(0, s) + pre + sel + post + ta.value.slice(e)
  applyEdit(ta, s, e, value, s + pre.length + sel.length + post.length)
}

/** 每行前缀(# / > / -) */
function linePrefix(ta: HTMLTextAreaElement, s: number, e: number, prefix: string) {
  const startLine = ta.value.lastIndexOf('\n', s - 1) + 1
  const end = ta.value.indexOf('\n', e)
  const endLine = end === -1 ? ta.value.length : end
  const block = ta.value.slice(startLine, endLine)
  const lines = block.split('\n')
  let caretShift = 0
  const out = lines.map((ln) => {
    if (ln.startsWith(prefix)) return ln // 已有则跳过, 保持幂等
    caretShift += prefix.length
    return prefix + ln
  }).join('\n')
  const value = ta.value.slice(0, startLine) + out + ta.value.slice(endLine)
  applyEdit(ta, s, e, value, Math.min(s + caretShift, value.length))
}

/** 有序列表逐行编号 */
function numPrefix(ta: HTMLTextAreaElement, s: number, e: number) {
  const startLine = ta.value.lastIndexOf('\n', s - 1) + 1
  const end = ta.value.indexOf('\n', e)
  const endLine = end === -1 ? ta.value.length : end
  const block = ta.value.slice(startLine, endLine)
  const lines = block.split('\n')
  let caretShift = 0
  const out = lines.map((ln, i) => {
    if (/^\d+\.\s/.test(ln)) return ln
    const prefix = `${i + 1}. `
    caretShift += prefix.length
    return prefix + ln
  }).join('\n')
  const value = ta.value.slice(0, startLine) + out + ta.value.slice(endLine)
  applyEdit(ta, s, e, value, Math.min(s + caretShift, value.length))
}

/** 代码块: 包成 ```lang ... ``` */
function codeblock(ta: HTMLTextAreaElement, s: number, e: number, sel: string) {
  const body = sel || 'code'
  const value = ta.value.slice(0, s) + '\n```text\n' + body + '\n```\n' + ta.value.slice(e)
  // 光标落到代码内容之后("\n```text\n" 长度=9)
  applyEdit(ta, s, e, value, s + 9 + body.length)
}

/** 链接: [选中文字](url) */
function link(ta: HTMLTextAreaElement, s: number, e: number, sel: string) {
  const text = sel || '链接文字'
  const value = ta.value.slice(0, s) + `[${text}](https://)` + ta.value.slice(e)
  applyEdit(ta, s, e, value, s + text.length + 8)
}

/** 图片: ![alt](url) */
function image(ta: HTMLTextAreaElement, s: number, e: number, sel: string) {
  const alt = sel || '图片描述'
  const value = ta.value.slice(0, s) + `![${alt}](https://)` + ta.value.slice(e)
  applyEdit(ta, s, e, value, s + alt.length + 9)
}

/** 表格模板 */
function table(ta: HTMLTextAreaElement, s: number, e: number) {
  const tpl = '\n| 列1 | 列2 |\n| --- | --- |\n| 值 | 值 |\n'
  const value = ta.value.slice(0, s) + tpl + ta.value.slice(e)
  applyEdit(ta, s, e, value, s + tpl.length)
}

/** 独立段块(分隔线) */
function wrapBlock(ta: HTMLTextAreaElement, s: number, e: number, body: string) {
  const value = ta.value.slice(0, s) + body + ta.value.slice(e)
  applyEdit(ta, s, e, value, s + body.length)
}
</script>

<template>
  <div class="flex h-full min-h-0 flex-col" :style="{height: contentHeight + 'px'}">
    <!-- 工具栏 -->
    <div class="flex shrink-0 items-center gap-0.5 border border-line border-b-0 bg-raised/60 px-1 py-0.5">
      <!-- 模式切换 -->
      <div class="flex items-center gap-0.5">
        <button
          v-for="m in modeList"
          :key="m.key"
          class="flex h-[22px] items-center gap-1 rounded border px-1.5 text-[11px] transition-colors"
          :class="mode === m.key
            ? 'border-primary/60 bg-primary/15 text-primary'
            : 'border-transparent text-text-sub hover:bg-white/5 hover:text-text-main'"
          :title="m.title"
          @click="mode = m.key"
        >
          <component :is="m.icon" :size="13"/>
          {{ m.label }}
        </button>
      </div>
      <span class="mx-1 h-3.5 w-px shrink-0 bg-line"/>
      <!-- 格式命令 -->
      <div class="flex flex-wrap items-center gap-0.5">
        <button
          v-for="t in toolItems"
          :key="t.key"
          class="flex h-[22px] w-[22px] items-center justify-center rounded text-text-sub transition-colors hover:bg-white/10 hover:text-text-main"
          :title="t.title"
          @mousedown.prevent
          @click="onAction(t.key)"
        >
          <component :is="t.icon" :size="13"/>
        </button>
      </div>
      <span class="ml-auto shrink-0 pr-0.5 text-[10px] text-text-dim">
        {{ mode === 'wysiwyg' ? '实时渲染编辑' : mode === 'split' ? '源码实时预览' : '源码编辑' }}
      </span>
    </div>

    <!-- 内容区 -->
    <div class="relative min-h-0 flex-1 border border-line bg-canvas">
      <!-- 源码编辑(单栏) -->
      <textarea
        v-if="mode === 'source'"
        ref="sourceRef"
        v-model="source"
        class="h-full w-full resize-none border-0 bg-transparent p-2 font-mono text-xs leading-5 text-text-main outline-none placeholder:text-text-dim"
        :placeholder="placeholder || '在此输入 Markdown 源码…'"
        spellcheck="false"
      />

      <!-- 所见即所得 -->
      <div
        v-else-if="mode === 'wysiwyg'"
        ref="wysRef"
        class="md-body h-full w-full overflow-y-auto px-3 py-2"
        contenteditable="true"
        :data-placeholder="placeholder || '在此输入内容, 所见即所得…'"
        spellcheck="false"
        @input="onWysiwygInput"
        @paste="onWysiwygPaste"
      />

      <!-- 源码 + 实时预览分屏 -->
      <div v-else class="flex h-full">
        <div
          class="min-w-0 flex-col"
          :style="{flexBasis: splitRatio + '%', flexGrow: 0, flexShrink: 1, display: 'flex'}"
        >
          <textarea
            ref="sourceRef"
            v-model="source"
            class="h-full w-full resize-none border-0 bg-transparent p-2 font-mono text-xs leading-5 text-text-main outline-none placeholder:text-text-dim"
            :placeholder="placeholder || '在此输入 Markdown 源码…'"
            spellcheck="false"
          />
        </div>
        <div
          ref="splitContainer"
          class="flex w-1.5 shrink-0 cursor-col-resize items-center justify-center border-x border-line bg-raised/60 hover:bg-primary/40"
          title="拖拽调整分栏比例"
          @pointerdown="startSplitDrag"
        >
          <span class="h-5 w-0.5 rounded bg-text-dim/50"/>
        </div>
        <div class="min-w-0 flex-1 overflow-y-auto bg-canvas/40">
          <div class="md-body px-3 py-2" v-html="previewHtml"/>
        </div>
      </div>
    </div>
  </div>
</template>
