<script lang="ts" setup>
/**
 * 数据目录弹窗(可拖动)。
 * 查看当前数据目录, 迁移到新目录(迁移前二次确认), 并可在资源管理器中打开。
 */
import {reactive, ref, watch} from 'vue'
import {NButton, NInput, NModal, useDialog, useMessage} from 'naive-ui'
import {FolderOpen, HardDrive} from 'lucide-vue-next'
import {GetDataDir, OpenLocalPath, SetDataDir} from '@/bridge'

const props = defineProps<{show: boolean}>()
const emit = defineEmits<{'update:show': [v: boolean]; changed: []}>()

const message = useMessage()
const dialog = useDialog()

const current = ref('')
const target = ref('')
const busy = ref(false)
const drag = reactive({x: 0, y: 0, active: false, sx: 0, sy: 0})

watch(
  () => props.show,
  async (v) => {
    if (!v) return
    drag.x = 0
    drag.y = 0
    try {
      current.value = await GetDataDir()
      target.value = current.value
    } catch (e) {
      message.error(String(e))
    }
  }
)

function openCurrent() {
  if (!current.value) return
  void OpenLocalPath(current.value).catch((e) => message.error(String(e)))
}

function migrate() {
  const dir = target.value.trim()
  if (!dir) return message.warning('请输入新的数据目录')
  if (dir === current.value) return message.info('新目录与当前目录相同')
  dialog.warning({
    title: '迁移数据目录',
    content: `将把 sessions/keys/settings 等数据迁移到:\n${dir}\n迁移完成后应用使用新目录, 原目录文件保留。确定继续?`,
    positiveText: '开始迁移',
    negativeText: '取消',
    onPositiveClick: async () => {
      busy.value = true
      try {
        const r = await SetDataDir(dir)
        current.value = dir
        emit('changed')
        message.success(`迁移完成, 已迁移 ${r.migrated ?? 0} 个文件${r.alreadyHasData ? ' (目标目录已有数据, 未覆盖同名文件)' : ''}`)
      } catch (e) {
        message.error(String(e))
      } finally {
        busy.value = false
      }
    }
  })
}

function startDrag(e: MouseEvent) {
  drag.active = true
  drag.sx = e.clientX - drag.x
  drag.sy = e.clientY - drag.y
  window.addEventListener('mousemove', onDrag)
  window.addEventListener('mouseup', endDrag)
}
function onDrag(e: MouseEvent) {
  if (!drag.active) return
  drag.x = e.clientX - drag.sx
  drag.y = e.clientY - drag.sy
}
function endDrag() {
  drag.active = false
  window.removeEventListener('mousemove', onDrag)
  window.removeEventListener('mouseup', endDrag)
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
      class="flex w-[560px] flex-col overflow-hidden rounded-lg border border-line bg-panel shadow-2xl shadow-black/50"
      :style="{transform: `translate(${drag.x}px, ${drag.y}px)`}"
    >
      <div
        class="flex h-9 shrink-0 cursor-move items-center gap-2 border-b border-line bg-raised px-3 select-none"
        @mousedown="startDrag"
      >
        <HardDrive :size="14" class="text-primary"/>
        <span class="text-[13px] font-semibold text-text-main">数据目录</span>
        <button class="ml-auto text-text-dim hover:text-text-main" @click="emit('update:show', false)">✕</button>
      </div>

      <div class="space-y-3 p-3">
        <div>
          <div class="mb-1 text-[11px] text-text-sub">当前目录</div>
          <div class="flex items-center gap-2">
            <n-input :value="current" size="small" readonly/>
            <n-button size="small" secondary @click="openCurrent">
              <template #icon><FolderOpen :size="12"/></template>
              打开
            </n-button>
          </div>
        </div>
        <div>
          <div class="mb-1 text-[11px] text-text-sub">迁移到</div>
          <n-input v-model:value="target" size="small" placeholder="输入新的绝对路径, 如 D:\\TermLinkData"/>
        </div>
        <div class="text-[10px] text-text-dim">
          迁移会把会话、密钥、凭据、设置等数据复制到新目录; 目标目录已有数据时不会覆盖同名文件。
          迁移完成后请确认新目录数据完整, 再自行清理旧目录。
        </div>
      </div>

      <div class="flex h-11 shrink-0 items-center justify-end gap-2 border-t border-line px-3">
        <n-button size="small" @click="emit('update:show', false)">关闭</n-button>
        <n-button size="small" type="primary" :loading="busy" @click="migrate">迁移</n-button>
      </div>
    </div>
  </n-modal>
</template>
