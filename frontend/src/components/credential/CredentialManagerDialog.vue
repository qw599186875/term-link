<script lang="ts" setup>
import {computed, reactive, ref, watch} from 'vue'
import {NButton, NInput, NModal, NSelect, useDialog, useMessage} from 'naive-ui'
import {GripVertical, KeyRound, LockKeyhole, Plus, ShieldCheck, Trash2} from 'lucide-vue-next'
import {useCredentialStore} from '@/stores/credential'
import {model} from '@/bridge/models'
import {startPointerDrag, type DropDetail} from '@/utils/pointerDrag'
import {nowISO, uid} from '@/utils/uid'

const props = defineProps<{show: boolean}>()
const emit = defineEmits<{'update:show': [v: boolean]}>()

const store = useCredentialStore()
const dialog = useDialog()
const message = useMessage()

const typeOptions = [
  {label: '密码', value: 'password'},
  {label: '私钥', value: 'privateKey'}
]
const filterType = ref('password')
const selectedId = ref('')
const draft = reactive({name: '', type: 'password', value: '', passphrase: ''})
const drag = reactive({x: 0, y: 0, active: false, sx: 0, sy: 0})

const filtered = computed(() => store.items.filter((c) => c.type === filterType.value))
const isDirty = computed(() => Boolean(draft.name.trim() && draft.value.trim()))

watch(() => props.show, (v) => {
  if (!v) return
  drag.x = 0
  drag.y = 0
  void store.load().then(() => {
    if (filtered.value.length) select(filtered.value[0].id)
    else clearDraft()
  })
})

function select(id: string) {
  const c = store.byId(id)
  if (!c) return
  selectedId.value = id
  draft.name = c.name
  draft.type = c.type
  draft.value = c.value
  draft.passphrase = c.passphrase || ''
}

function clearDraft() {
  selectedId.value = ''
  draft.name = ''
  draft.type = filterType.value
  draft.value = ''
  draft.passphrase = ''
}

function onFilterChange(type: string) {
  filterType.value = type
  if (filtered.value.length) select(filtered.value[0].id)
  else clearDraft()
}

function onTypeChange() {
  draft.value = ''
  draft.passphrase = ''
}

function create() {
  // 新建只在表单中草稿, 点击保存后才真正落盘, 避免空记录残留。
  clearDraft()
  message.info('请填写凭据内容后点击保存')
}

async function save() {
  if (!isDirty.value) {
    message.warning('请填写凭据名称与值')
    return
  }
  const existing = selectedId.value ? store.byId(selectedId.value) : undefined
  const now = nowISO()
  const c = new model.Credential({
    id: existing?.id || uid(),
    name: draft.name.trim(),
    type: draft.type,
    value: draft.value,
    passphrase: draft.type === 'privateKey' ? draft.passphrase : '',
    createdAt: existing?.createdAt || now,
    updatedAt: now
  })
  if (existing) await store.update(c)
  else await store.add(c)
  select(c.id)
  message.success('凭据已保存')
}

function remove(id: string = selectedId.value) {
  const c = store.byId(id)
  if (!c) return
  dialog.warning({
    title: '删除凭据',
    content: `确定删除「${c.name}」? 引用该凭据的会话将回退到自身填写的凭据。`,
    positiveText: '删除',
    negativeText: '取消',
    onPositiveClick: () => {
      void store.remove(c.id).then(() => {
        clearDraft()
        message.success('凭据已删除')
      })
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

// ---- 左侧列表拖动排序: 仅调整当前筛选类型内部的相对顺序, 另一类型条目保持原位置 ----
function startCredDrag(c: model.Credential, ev: PointerEvent) {
  startPointerDrag(ev, {type: 'credential', id: c.id, label: c.name || '凭据'})
}

async function onCredDrop(target: model.Credential, ev: Event) {
  const detail = (ev as CustomEvent<DropDetail>).detail
  const payload = detail?.payload
  if (!payload || payload.type !== 'credential') return
  const srcId = typeof payload.id === 'string' ? payload.id : ''
  if (!srcId || srcId === target.id) return
  const visible = filtered.value.map((c) => c.id)
  const from = visible.indexOf(srcId)
  if (from < 0) return
  visible.splice(from, 1)
  let to = visible.indexOf(target.id)
  if (to < 0) to = visible.length
  if (detail.position === 'after') to += 1
  visible.splice(Math.max(0, Math.min(to, visible.length)), 0, srcId)
  // 可见类型在完整列表中的槽位按重排结果依次回填, 另一类型条目位置不变
  const visibleSet = new Set(visible)
  let vi = 0
  const fullIds = store.items.map((c) => (visibleSet.has(c.id) ? visible[vi++] : c.id))
  try {
    await store.reorder(fullIds)
  } catch (e) {
    message.error('保存排序失败: ' + String(e).slice(0, 200))
  }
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
      class="flex h-[440px] w-[680px] flex-col overflow-hidden rounded-lg border border-line bg-panel shadow-2xl shadow-black/50"
      :style="{transform: `translate(${drag.x}px, ${drag.y}px)`}"
    >
      <div
        class="flex h-9 shrink-0 cursor-move items-center gap-2 border-b border-line bg-raised px-3 select-none"
        @mousedown="startDrag"
      >
        <KeyRound :size="14" class="text-primary"/>
        <span class="text-[13px] font-semibold text-text-main">凭据管理</span>
        <span class="text-[11px] text-text-dim">{{ store.items.length }} 项</span>
        <button class="ml-auto text-text-dim hover:text-text-main" @click="emit('update:show', false)">✕</button>
      </div>

      <div class="flex h-10 shrink-0 items-center gap-2 border-b border-line px-3">
        <n-select v-model:value="filterType" :options="typeOptions" size="small" style="width: 110px" @update:value="onFilterChange"/>
        <span class="text-[11px] text-text-dim">筛选类型</span>
        <n-button size="small" type="primary" secondary class="ml-auto" @click="create">
          <template #icon><Plus :size="12"/></template>
          新建
        </n-button>
      </div>

      <div class="flex min-h-0 flex-1">
        <div class="w-[210px] shrink-0 overflow-y-auto border-r border-line p-1.5">
          <div
            v-for="c in filtered"
            :key="c.id"
            class="flex w-full cursor-pointer items-center gap-1 rounded px-1.5 py-1.5 text-left text-xs transition-colors"
            :class="c.id === selectedId ? 'bg-primary/15 text-primary' : 'text-text-main hover:bg-white/5'"
            data-tl-drop="credential"
            data-tl-drop-accept="credential"
            data-tl-drop-sort="y"
            title="按住左侧把手拖动排序"
            @pointerdown="startCredDrag(c, $event)"
            @click="select(c.id)"
            @tl-drop="onCredDrop(c, $event)"
          >
            <GripVertical :size="12" class="shrink-0 cursor-grab text-text-dim"/>
            <component :is="c.type === 'privateKey' ? KeyRound : LockKeyhole" :size="12" class="shrink-0 opacity-70"/>
            <span class="min-w-0 flex-1 truncate">{{ c.name || '(未命名)' }}</span>
            <button
              type="button"
              class="shrink-0 p-0 text-text-dim hover:text-danger"
              title="删除凭据"
              @click.stop="remove(c.id)"
            ><Trash2 :size="12"/></button>
          </div>
          <div v-if="!filtered.length" class="px-2 py-4 text-center text-[11px] text-text-dim">暂无该类型凭据</div>
        </div>

        <div class="min-w-0 flex-1 space-y-3 overflow-y-auto p-3">
          <div>
            <label class="mb-1 block text-[11px] text-text-sub">名称</label>
            <n-input v-model:value="draft.name" size="small" placeholder="例如：生产环境 root 密码"/>
          </div>
          <div>
            <label class="mb-1 block text-[11px] text-text-sub">类型</label>
            <n-select v-model:value="draft.type" :options="typeOptions" size="small" @update:value="onTypeChange"/>
          </div>
          <div>
            <label class="mb-1 block text-[11px] text-text-sub">{{ draft.type === 'privateKey' ? '私钥内容(PEM)' : '密码' }}</label>
            <n-input
              v-model:value="draft.value"
              size="small"
              :type="draft.type === 'privateKey' ? 'textarea' : 'password'"
              :rows="draft.type === 'privateKey' ? 6 : 1"
              :show-password-on="draft.type === 'password' ? 'click' : undefined"
              :placeholder="draft.type === 'privateKey' ? '粘贴 PEM 私钥文本' : '输入密码'"
            />
          </div>
          <div v-if="draft.type === 'privateKey'">
            <label class="mb-1 block text-[11px] text-text-sub">私钥口令(可选)</label>
            <n-input v-model:value="draft.passphrase" size="small" type="password" show-password-on="click" placeholder="加密私钥时填写"/>
          </div>
        </div>
      </div>

      <div class="flex h-11 shrink-0 items-center gap-2 border-t border-line px-3">
        <span class="flex items-center gap-1 text-[11px] text-text-dim"><ShieldCheck :size="12"/>敏感值已加密存储</span>
        <div class="ml-auto flex gap-2">
          <n-button size="small" @click="emit('update:show', false)">取消</n-button>
          <n-button size="small" type="primary" :disabled="!isDirty" @click="save">保存</n-button>
        </div>
      </div>
    </div>
  </n-modal>
</template>
