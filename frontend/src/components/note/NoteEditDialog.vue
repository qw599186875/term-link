<script lang="ts" setup>
/**
 * 笔记新建/编辑弹窗。
 * 支持两种内容类型(切换后内容区随类型变化):
 *   - 文本文档(text):     纯文本多行输入;
 *   - Markdown(markdown):  MarkdownEditor 三模式编辑器(源码/所见即所得/分屏预览)。
 * 新建默认「文本文档」; 编辑沿用记录类型(旧数据缺失时为 markdown, 由后端迁移保证)。
 */
import {computed, reactive, ref, watch} from 'vue'
import {NButton, NInput, NModal} from 'naive-ui'
import {FileCode, FileText, Folder} from 'lucide-vue-next'
import MarkdownEditor from '@/components/note/MarkdownEditor.vue'
import FolderPickerDialog from '@/components/common/FolderPickerDialog.vue'
import {model} from '../../../wailsjs/go/models'

type NoteRecord = model.NoteRecord
type ContentType = 'text' | 'markdown'

const props = defineProps<{
  show: boolean
  item: NoteRecord | null
  folderPaths: string[]
  defaultFolder?: string
}>()
const emit = defineEmits<{
  'update:show': [v: boolean]
  save: [payload: NoteRecord, isNew: boolean]
}>()

const form = reactive({
  title: '',
  content: '',
  contentType: 'text' as ContentType,
  folderPath: '' as string
})
const saving = ref(false)
const mdEditorRef = ref<InstanceType<typeof MarkdownEditor> | null>(null)
/** 每次打开递增, 用作 MarkdownEditor key 以强制重建, 避免复用上次 DOM 残留 */
const editorKey = ref(0)

const isNew = computed(() => !props.item)

/** 弹窗宽度: Markdown 编辑器需要更宽的分屏/预览空间 */
const dialogWidth = computed(() => (form.contentType === 'markdown' ? 860 : 620))

const folderPicker = reactive({show: false})

watch(
  () => props.show,
  (open) => {
    if (!open) return
    const it = props.item
    form.title = it?.title || ''
    form.content = it?.content || ''
    // 新建默认「文本文档」; 编辑沿用记录类型, 缺失字段按旧数据语义 markdown(与后端迁移一致)
    form.contentType = it ? ((it.contentType as ContentType) || 'markdown') : 'text'
    form.folderPath = it?.folderPath || props.defaultFolder || ''
    editorKey.value += 1
  }
)

/** 保存前若停留在所见即所得模式, 先把 DOM 内容转回 markdown 源码 */
function beforeSaveSync() {
  mdEditorRef.value?.flush?.()
}

function submit() {
  if (!form.title.trim()) return
  beforeSaveSync()
  saving.value = true
  try {
    const it = props.item
    const payload = new model.NoteRecord({
      id: it?.id || '',
      title: form.title.trim(),
      content: form.content,
      contentType: form.contentType,
      folderPath: form.folderPath || '',
      sortOrder: it?.sortOrder || 0,
      createdAt: it?.createdAt || '',
      updatedAt: it?.updatedAt || ''
    })
    emit('save', payload, isNew.value)
    emit('update:show', false)
  } finally {
    saving.value = false
  }
}

/** 类型切换分段按钮样式(全局主题变量) */
const typeItems: {value: ContentType; label: string; hint: string}[] = [
  {value: 'text', label: '文本文档', hint: '纯文本, 不做渲染'},
  {value: 'markdown', label: 'Markdown', hint: '源码 / 实时渲染 / 分屏预览'}
]
</script>

<template>
  <NModal
    :show="show"
    :mask-closable="false"
    preset="card"
    :style="{width: dialogWidth + 'px', maxWidth: '92vw'}"
    :content-style="{maxHeight: 'calc(100vh - 160px)', overflow: 'auto'}"
    :title="isNew ? '新建笔记' : '编辑笔记'"
    @update:show="emit('update:show', $event)"
  >
    <div
      class="flex min-h-0 flex-col gap-2"
      @keydown.ctrl.enter.prevent="submit"
      @keydown.meta.enter.prevent="submit"
    >
      <!-- 顶部: 标题 / 目标文件夹 / 内容类型 -->
      <div class="flex items-center gap-2">
        <div class="flex min-w-0 flex-1 flex-col gap-0.5">
          <NInput
            v-model:value="form.title"
            size="small"
            placeholder="笔记标题"
            autofocus
            @keydown.enter="submit"
          />
        </div>
        <NButton
          size="small"
          class="w-[180px] shrink-0 justify-start"
          :title="form.folderPath || '根目录'"
          @click="folderPicker.show = true"
        >
          <Folder :size="12" class="mr-1 shrink-0 text-warn/90"/>
          <span class="tl-ellipsis">{{ form.folderPath || '根目录' }}</span>
        </NButton>
      </div>

      <!-- 类型切换(分段按钮) -->
      <div class="flex items-center gap-2">
        <div class="flex items-center gap-0.5 rounded border border-line bg-panel p-0.5">
          <button
            v-for="t in typeItems"
            :key="t.value"
            class="flex h-6 items-center gap-1 rounded px-2 text-xs transition-colors"
            :class="form.contentType === t.value
              ? 'bg-primary/20 text-primary ring-1 ring-primary/40'
              : 'text-text-sub hover:bg-white/5 hover:text-text-main'"
            :title="t.hint"
            @click="form.contentType = t.value"
          >
            <FileText v-if="t.value === 'text'" :size="13"/>
            <FileCode v-else :size="13"/>
            {{ t.label }}
          </button>
        </div>
        <span class="text-[11px] text-text-dim">{{ typeItems.find((t) => t.value === form.contentType)?.hint }}</span>
      </div>

      <!-- 内容编辑区 -->
      <div class="min-h-0 flex-1">
        <!-- 文本文档: 纯文本输入 -->
        <NInput
          v-if="form.contentType === 'text'"
          v-model:value="form.content"
          type="textarea"
          :rows="16"
          placeholder="纯文本内容…"
          style="font-family: Consolas, 'Cascadia Mono', monospace; font-size: 12px"
        />
        <!-- Markdown: 三模式编辑器 -->
        <MarkdownEditor
          v-else
          :key="editorKey"
          ref="mdEditorRef"
          v-model="form.content"
          :height="360"
          placeholder="在此输入 Markdown 内容…"
        />
      </div>
    </div>
    <template #footer>
      <div class="flex items-center justify-end gap-2">
        <span class="mr-auto text-[11px] text-text-dim">Ctrl+Enter 保存</span>
        <NButton size="small" @click="emit('update:show', false)">取消</NButton>
        <NButton size="small" type="primary" :loading="saving" @click="submit">保存</NButton>
      </div>
    </template>
  </NModal>

  <FolderPickerDialog
    v-model:show="folderPicker.show"
    title="选择笔记目标文件夹"
    :folders="props.folderPaths"
    :initial-path="form.folderPath"
    @confirm="(p: string) => (form.folderPath = p)"
  />
</template>
