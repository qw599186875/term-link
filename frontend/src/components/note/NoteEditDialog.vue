<script lang="ts" setup>
import {computed, reactive, ref, watch} from 'vue'
import {NButton, NForm, NFormItem, NInput, NModal, NSelect} from 'naive-ui'
import {model} from '../../../wailsjs/go/models'

type NoteRecord = model.NoteRecord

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
  folderPath: '' as string
})
const saving = ref(false)

const isNew = computed(() => !props.item)
const folderOptions = computed(() => [
  {label: '根目录（不分组）', value: ''},
  ...props.folderPaths
    .filter((p) => p && p !== '/')
    .map((p) => ({label: p, value: p}))
])

watch(
  () => props.show,
  (open) => {
    if (!open) return
    const it = props.item
    form.title = it?.title || ''
    form.content = it?.content || ''
    form.folderPath = it?.folderPath || props.defaultFolder || ''
  }
)

function submit() {
  if (!form.title.trim()) return
  saving.value = true
  try {
    const it = props.item
    const payload = new model.NoteRecord({
      id: it?.id || '',
      title: form.title.trim(),
      content: form.content,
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
</script>

<template>
  <NModal
    :show="show"
    :mask-closable="false"
    preset="card"
    style="width: 640px"
    :title="isNew ? '新建笔记' : '编辑笔记'"
    @update:show="emit('update:show', $event)"
  >
    <NForm label-placement="top" size="small">
      <NFormItem label="标题">
        <NInput v-model:value="form.title" placeholder="笔记标题" autofocus/>
      </NFormItem>
      <NFormItem label="目标文件夹">
        <NSelect v-model:value="form.folderPath" :options="folderOptions" filterable/>
      </NFormItem>
      <NFormItem label="内容(Markdown)">
        <NInput
          v-model:value="form.content"
          type="textarea"
          :rows="14"
          placeholder="# 标题&#10;&#10;正文…"
          style="font-family: Consolas, 'Cascadia Mono', monospace; font-size: 12px"
        />
      </NFormItem>
    </NForm>
    <template #footer>
      <div class="flex justify-end gap-2">
        <NButton size="small" @click="emit('update:show', false)">取消</NButton>
        <NButton size="small" type="primary" :loading="saving" @click="submit">保存</NButton>
      </div>
    </template>
  </NModal>
</template>
