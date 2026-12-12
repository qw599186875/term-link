<script lang="ts" setup>
import {computed, reactive, ref, watch} from 'vue'
import {NButton, NForm, NFormItem, NInput, NModal} from 'naive-ui'
import FolderPickerDialog from '@/components/common/FolderPickerDialog.vue'
import {model} from '../../../wailsjs/go/models'

type Command = model.Command

const props = defineProps<{
  show: boolean
  item: Command | null
  folderPaths: string[]
  defaultFolder?: string
}>()
const emit = defineEmits<{
  'update:show': [v: boolean]
  save: [payload: Command, isNew: boolean]
}>()

const form = reactive({
  name: '',
  command: '',
  note: '',
  folderPath: '' as string
})
const saving = ref(false)

const isNew = computed(() => !props.item)

watch(
  () => props.show,
  (open) => {
    if (!open) return
    const it = props.item
    form.name = it?.name || ''
    form.command = it?.command || ''
    form.note = it?.note || ''
    form.folderPath = it?.folderPath || props.defaultFolder || ''
  }
)

const folderPicker = reactive({show: false})

function submit() {
  if (!form.name.trim()) return
  saving.value = true
  try {
    const it = props.item
    const payload = new model.Command({
      id: it?.id || '',
      name: form.name.trim(),
      command: form.command,
      note: form.note,
      folderPath: form.folderPath || '',
      sortOrder: it?.sortOrder || 0,
      createdAt: it?.createdAt || new Date().toISOString()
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
    style="width: 460px"
    :title="isNew ? '新建命令' : '编辑命令'"
    @update:show="emit('update:show', $event)"
  >
    <NForm label-placement="top" size="small">
      <NFormItem label="名称">
        <NInput v-model:value="form.name" placeholder="命令名称" autofocus @keydown.enter="submit"/>
      </NFormItem>
      <NFormItem label="命令内容">
        <NInput
          v-model:value="form.command"
          type="textarea"
          :rows="4"
          placeholder="将发送到终端(自动附加回车)"
          style="font-family: Consolas, monospace"
        />
      </NFormItem>
      <NFormItem label="目标文件夹">
        <NButton size="small" class="w-full justify-start" @click="folderPicker.show = true">
          <span class="tl-ellipsis">{{ form.folderPath || '根目录' }}</span>
        </NButton>
      </NFormItem>
      <NFormItem label="备注">
        <NInput v-model:value="form.note" type="textarea" :rows="2" placeholder="可选"/>
      </NFormItem>
    </NForm>
    <template #footer>
      <div class="flex justify-end gap-2">
        <NButton size="small" @click="emit('update:show', false)">取消</NButton>
        <NButton size="small" type="primary" :loading="saving" @click="submit">保存</NButton>
      </div>
    </template>
  </NModal>

  <FolderPickerDialog
    v-model:show="folderPicker.show"
    title="选择目标文件夹"
    :folders="props.folderPaths"
    :initial-path="form.folderPath"
    @confirm="(p: string) => (form.folderPath = p)"
  />
</template>
