<script lang="ts" setup>
// CodeMirror 6 编辑器外壳: 受控内容 + 皮肤跟随 + 语言懒加载 + Ctrl+S 保存事件。
// 主题全部取自 ui.activePalette, 不写死颜色, 保证切换皮肤后配色正确。
import {onBeforeUnmount, onMounted, ref, watch} from 'vue'
import {Compartment, EditorState} from '@codemirror/state'
import {
  EditorView, crosshairCursor, drawSelection, dropCursor, highlightActiveLine, highlightActiveLineGutter,
  highlightSpecialChars, keymap, lineNumbers, rectangularSelection
} from '@codemirror/view'
import {defaultKeymap, history, historyKeymap, indentWithTab} from '@codemirror/commands'
import {HighlightStyle, bracketMatching, indentOnInput, syntaxHighlighting} from '@codemirror/language'
import {highlightSelectionMatches, searchKeymap} from '@codemirror/search'
import {tags} from '@lezer/highlight'
import {useUiStore} from '@/stores/ui'
import {loadLanguage, type LangId} from '@/utils/editorLang'

const props = defineProps<{
  modelValue: string
  language: LangId
  readonly?: boolean
  /** 超过屏幕宽度的行是否逻辑换行(行号保持不变) */
  wrap?: boolean
  /** 是否启用语法高亮 */
  highlight?: boolean
  /** 字号(px) */
  fontSize?: number
}>()
const emit = defineEmits<{
  change: [v: string]
  save: []
  /** Ctrl/Cmd+Enter 执行: 携带当前选区文本(空串表示未选中)。 */
  run: [selected: string]
  /** 光标位置(1 起行列), 供状态栏展示。 */
  cursor: [line: number, col: number]
}>()

const ui = useUiStore()
const host = ref<HTMLDivElement | null>(null)
const themeComp = new Compartment()
const langComp = new Compartment()
const readonlyComp = new Compartment()
const wrapComp = new Compartment()
let view: EditorView | null = null
/** 语言异步加载序号: 只应用最后一次切换, 避免快速切换时旧结果覆盖新语言。 */
let langSeq = 0

/** hex → rgba, 用于选区/高亮淡色层。 */
function withAlpha(hex: string, alpha: number): string {
  const m = hex.replace('#', '').match(/[0-9a-fA-F]{2}/g)
  if (!m || m.length < 3) return hex
  const [r, g, b] = m.map((x) => parseInt(x, 16))
  return `rgba(${r}, ${g}, ${b}, ${alpha})`
}

/** 按当前皮肤生成编辑器主题与语法高亮配色。 */
function buildTheme() {
  const p = ui.activePalette
  return [
    EditorView.theme({
      '&': {height: '100%', backgroundColor: p.panel, color: p.text},
      '.cm-scroller': {
        fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Consolas, "Courier New", monospace',
        fontSize: (props.fontSize || 12) + 'px',
        lineHeight: '1.55',
        overflow: 'auto'
      },
      '.cm-content': {caretColor: p.primary, padding: '6px 0'},
      '.cm-cursor, .cm-dropCursor': {borderLeftColor: p.primary},
      '&.cm-focused .cm-selectionBackground, .cm-selectionBackground, .cm-content ::selection': {
        backgroundColor: withAlpha(p.primary, 0.28)
      },
      '.cm-gutters': {backgroundColor: p.bg, color: p.textDim, borderRight: '1px solid ' + p.line},
      '.cm-lineNumbers .cm-gutterElement': {padding: '0 6px 0 8px'},
      '.cm-activeLine': {backgroundColor: withAlpha(p.primary, 0.06)},
      '.cm-activeLineGutter': {backgroundColor: p.raised, color: p.textSub},
      '.cm-selectionMatch': {backgroundColor: withAlpha(p.warn, 0.18)},
      '.cm-matchingBracket, &.cm-focused .cm-matchingBracket': {
        backgroundColor: withAlpha(p.primary, 0.2),
        color: p.text
      }
    }, {dark: ui.isDark}),
    syntaxHighlighting(HighlightStyle.define([
      {tag: tags.comment, color: p.textDim, fontStyle: 'italic'},
      {tag: [tags.keyword, tags.controlKeyword, tags.moduleKeyword], color: p.primary},
      {tag: [tags.string, tags.special(tags.string), tags.regexp], color: p.success},
      {tag: [tags.number, tags.bool, tags.atom, tags.null], color: p.warn},
      {tag: [tags.typeName, tags.className, tags.namespace], color: p.accent},
      {tag: [tags.function(tags.variableName), tags.labelName], color: p.violet},
      {tag: [tags.definition(tags.variableName), tags.propertyName], color: p.info},
      {tag: [tags.tagName], color: p.primary},
      {tag: [tags.attributeName], color: p.warn},
      {tag: [tags.operator, tags.punctuation], color: p.textSub},
      {tag: tags.heading, color: p.primary, fontWeight: '600'},
      {tag: tags.link, color: p.accent, textDecoration: 'underline'},
      {tag: tags.invalid, color: p.danger}
    ]))
  ]
}

/** 语言 id → 扩展; 纯文本不加载语法高亮。 */
async function applyLanguage(id: LangId) {
  const seq = ++langSeq
  const ext = id === 'text' || props.highlight === false ? [] : await loadLanguage(id).catch(() => [])
  if (seq !== langSeq || !view) return
  view.dispatch({effects: langComp.reconfigure(ext)})
}

onMounted(() => {
  if (!host.value) return
  view = new EditorView({
    parent: host.value,
    state: EditorState.create({
      doc: props.modelValue,
      extensions: [
        lineNumbers(),
        highlightActiveLineGutter(),
        highlightSpecialChars(),
        history(),
        drawSelection(),
        dropCursor(),
        EditorState.allowMultipleSelections.of(true),
        indentOnInput(),
        bracketMatching(),
        rectangularSelection(),
        crosshairCursor(),
        highlightActiveLine(),
        highlightSelectionMatches(),
        keymap.of([
          {key: 'Mod-s', run: () => { emit('save'); return true }},
          {
            key: 'Mod-Enter',
            run: () => {
              const sel = view?.state.selection.main
              const text = sel && view ? view.state.sliceDoc(sel.from, sel.to) : ''
              emit('run', text)
              return true
            }
          },
          ...defaultKeymap,
          ...historyKeymap,
          ...searchKeymap,
          indentWithTab
        ]),
        themeComp.of(buildTheme()),
        wrapComp.of(props.wrap === false ? [] : EditorView.lineWrapping),
        readonlyComp.of([EditorState.readOnly.of(Boolean(props.readonly))]),
        langComp.of([]),
        EditorView.updateListener.of((u) => {
          if (u.docChanged) emit('change', u.state.doc.toString())
          if (u.selectionSet || u.docChanged) {
            const head = u.state.selection.main.head
            const line = u.state.doc.lineAt(head)
            emit('cursor', line.number, head - line.from + 1)
          }
        })
      ]
    })
  })
  void applyLanguage(props.language)
})

watch(() => props.modelValue, (v) => {
  if (!view) return
  if (v === view.state.doc.toString()) return
  view.dispatch({changes: {from: 0, to: view.state.doc.length, insert: v}})
})

watch(() => props.language, (id) => {
  void applyLanguage(id)
})

watch(() => props.readonly, (ro) => {
  view?.dispatch({effects: readonlyComp.reconfigure([EditorState.readOnly.of(Boolean(ro))])})
})

watch(() => props.highlight, () => {
  void applyLanguage(props.language)
})

watch(() => props.wrap, (w) => {
  view?.dispatch({effects: wrapComp.reconfigure(w === false ? [] : EditorView.lineWrapping)})
})

watch(() => props.fontSize, () => {
  view?.dispatch({effects: themeComp.reconfigure(buildTheme())})
})

/** 供外层工具条调用: 聚焦编辑器 / 跳转到指定行(1 起) / 读取选区。 */
function focus() {
  view?.focus()
}
function goToLine(line: number) {
  if (!view) return
  const total = view.state.doc.lines
  const n = Math.max(1, Math.min(total, Math.floor(line)))
  const info = view.state.doc.line(n)
  view.dispatch({selection: {anchor: info.from}, effects: EditorView.scrollIntoView(info.from, {y: 'center'})})
  view.focus()
}
function getSelection(): string {
  if (!view) return ''
  const sel = view.state.selection.main
  return view.state.sliceDoc(sel.from, sel.to)
}
defineExpose({focus, goToLine, getSelection})

watch(() => ui.activePalette, () => {
  view?.dispatch({effects: themeComp.reconfigure(buildTheme())})
})

onBeforeUnmount(() => {
  view?.destroy()
  view = null
})
</script>

<template>
  <div ref="host" class="h-full w-full overflow-hidden"/>
</template>
