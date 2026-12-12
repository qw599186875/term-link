<script lang="ts" setup>
/**
 * 目标文件夹选择弹窗: 文件夹树单选(含根目录), 供命令/笔记/宏编辑选择归属。
 * 文件夹层级由 folderPath 推导, 不做折叠, 层级较深时用搜索定位。
 */
import {computed, ref, watch} from 'vue'
import {NButton} from 'naive-ui'
import {ChevronRight, Folder, Search} from 'lucide-vue-next'
import ModalFrame from './ModalFrame.vue'
import {buildFolderRows, normalizeFolderPath} from '@/utils/folderTree'

const props = withDefaults(defineProps<{
  show: boolean
  title: string
  folders: string[]
  initialPath?: string
  width?: number
}>(), {
  initialPath: '',
  width: 440
})

const emit = defineEmits<{
  'update:show': [v: boolean]
  confirm: [path: string]
}>()

const filter = ref('')
const picked = ref('')

watch(
  () => props.show,
  (v) => {
    if (!v) return
    filter.value = ''
    picked.value = normalizeFolderPath(props.initialPath)
  },
  {immediate: true}
)

const rows = computed(() => {
  const q = filter.value.trim().toLowerCase()
  return buildFolderRows(props.folders).filter((r) => !q || r.path.toLowerCase().includes(q))
})

function close() {
  emit('update:show', false)
}

function confirm() {
  emit('confirm', picked.value)
  emit('update:show', false)
}
</script>

<template>
  <ModalFrame
    :show="props.show"
    :title="props.title"
    :width="props.width"
    max-height="80vh"
    @update:show="(v: boolean) => emit('update:show', v)"
  >
    <div class="mb-2">
      <div class="relative">
        <Search :size="12" class="pointer-events-none absolute left-2 top-1/2 -translate-y-1/2 text-text-dim"/>
        <input
          v-model="filter"
          class="h-6 w-full rounded border border-line bg-canvas pl-7 pr-2 text-xs text-text-main outline-none placeholder:text-text-dim focus:border-primary/50"
          placeholder="搜索文件夹路径…"
        >
      </div>
    </div>
    <div class="h-[340px] overflow-y-auto rounded border border-line/60 py-1">
      <!-- 根目录 -->
      <div
        v-if="!filter.trim()"
        class="flex cursor-pointer items-center gap-1 rounded px-2 py-[3px] text-xs hover:bg-white/5"
        :class="picked === '' ? 'bg-primary/15 text-primary' : ''"
        @click="picked = ''"
      >
        <span class="h-2.5 w-2.5 shrink-0 rounded-full border" :class="picked === '' ? 'border-primary bg-primary' : 'border-line'"/>
        <Folder :size="13" class="shrink-0 text-warn/90"/>
        <span class="font-semibold">根目录</span>
      </div>
      <div
        v-for="r in rows"
        :key="r.path"
        class="flex cursor-pointer items-center gap-1 rounded px-2 py-[3px] text-xs hover:bg-white/5"
        :class="picked === r.path ? 'bg-primary/15 text-primary' : ''"
        :style="{paddingLeft: 8 + r.depth * 14 + 'px'}"
        :title="r.path"
        @click="picked = r.path"
      >
        <span class="h-2.5 w-2.5 shrink-0 rounded-full border" :class="picked === r.path ? 'border-primary bg-primary' : 'border-line'"/>
        <ChevronRight :size="10" class="shrink-0 text-text-dim"/>
        <Folder :size="13" class="shrink-0 text-warn/90"/>
        <span class="tl-ellipsis min-w-0 flex-1">{{ r.name }}</span>
      </div>
      <div v-if="filter.trim() && !rows.length" class="px-2 py-8 text-center text-xs text-text-dim">未找到匹配项</div>
    </div>
    <div class="mt-1 text-[10px] text-text-dim">当前选择: {{ picked || '根目录' }}</div>
    <template #footer>
      <div class="flex gap-2">
        <NButton size="small" @click="close">取消</NButton>
        <NButton size="small" type="primary" @click="confirm">确定</NButton>
      </div>
    </template>
  </ModalFrame>
</template>
