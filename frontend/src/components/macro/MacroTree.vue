<script lang="ts" setup>
import {computed, reactive, ref, watch} from 'vue'
import {CircleDot, Keyboard, Play, Plus, Save, Trash2} from 'lucide-vue-next'
import {NButton, NForm, NFormItem, NInput, NInputNumber, NModal, NSelect} from 'naive-ui'
import ContentTree, {type LeafLike} from '@/components/content/ContentTree.vue'
import FolderPickerDialog from '@/components/common/FolderPickerDialog.vue'
import {useMessage} from 'naive-ui'
import {useSessionStore} from '@/stores/session'
import {useMacroStore} from '@/stores/macro'
import {
  DELAY_MODE_OPTIONS, useMacroReplay, type MacroDelayMode
} from '@/composables/useMacroReplay'
import {
  MacroAdd, MacroDelete, MacroFolderAdd, MacroFolderDelete, MacroFolderRename, MacroUpdate,
  PickLocalFile, PickSaveFile, ReadTextFile, SaveTextFile
} from '@/bridge'
import {model} from '../../../wailsjs/go/models'
import {uid} from '@/utils/uid'
import {escapeMacroKey} from '@/utils/macroKey'

type Macro = model.MacroRecord
interface EvRow {key: string; keyChar: string; delayMs: number}

const session = useSessionStore()
const macroRec = useMacroStore()
const message = useMessage()
const {replayMacro} = useMacroReplay()

const dialog = reactive<{show: boolean; item: Macro | null}>({show: false, item: null})
const defaultFolder = ref('')
const rows = ref<EvRow[]>([])
const form = reactive({name: '', note: '', replayDelayMode: '' as MacroDelayMode, folderPath: ''})
const folderPicker = reactive({show: false})

const leaves = computed<LeafLike[]>(() =>
  session.macros.map((m) => ({
    id: m.id, name: m.name, folderPath: m.folderPath || '', sortOrder: m.sortOrder ?? 0
  }))
)

function joinFolder(parent: string, name: string): string {
  const n = '/' + name.trim().replace(/^\/+|\/+$/g, '')
  return parent ? parent + n : n
}
function parentOf(p: string): string {
  if (!p || p === '/') return ''
  const i = p.replace(/\/+$/, '').lastIndexOf('/')
  return i <= 0 ? '' : p.slice(0, i)
}

const folderApi = {
  async create(parentPath: string, name: string) {
    await MacroFolderAdd(joinFolder(parentPath, name))
    await session.refreshMacros()
  },
  async move(path: string, toPath: string) {
    await MacroFolderRename(path, toPath)
    await session.refreshMacros()
  },
  async remove(path: string) {
    await MacroFolderDelete(path)
    await session.refreshMacros()
  }
}

async function renameLeaf(l: LeafLike, newName: string) {
  const m = session.macros.find((x) => x.id === l.id)
  if (!m) return
  await MacroUpdate(new model.MacroRecord({...m, name: newName}))
  await session.refreshMacros()
}
async function moveLeaf(id: string, folderPath: string) {
  const m = session.macros.find((x) => x.id === id)
  if (!m) return
  await MacroUpdate(new model.MacroRecord({...m, folderPath: folderPath || ''}))
  await session.refreshMacros()
}

// ---- 导入/导出(单域 JSON) ----
async function exportDomain() {
  const path = await PickSaveFile('导出宏', 'macros.json')
  if (!path) return
  const text = JSON.stringify({items: session.macros, folders: session.macroFolders}, null, 2)
  await SaveTextFile(path, text)
  message.success(`已导出 ${session.macros.length} 个宏`)
}
async function importDomain() {
  const path = await PickLocalFile('选择宏 JSON')
  if (!path) return
  let obj: {items?: Macro[]; folders?: string[]}
  try {
    obj = JSON.parse(await ReadTextFile(path))
  } catch (e) {
    message.error('文件不是有效的 JSON: ' + String(e))
    return
  }
  const items: Macro[] = Array.isArray(obj.items) ? obj.items : []
  const folders: string[] = Array.isArray(obj.folders) ? obj.folders : []
  const need = new Set<string>()
  for (const f of folders) need.add(f)
  for (const m of items) {
    for (let p = normPath(m.folderPath); p; p = parentOf(p)) need.add(p)
  }
  try {
    for (const p of need) await MacroFolderAdd(p)
    for (const m of items) {
      await MacroAdd(new model.MacroRecord({
        ...m, id: m.id || uid(), folderPath: m.folderPath || '',
        createdAt: m.createdAt || new Date().toISOString(),
        updatedAt: m.updatedAt || new Date().toISOString()
      }))
    }
    await session.refreshMacros()
    message.success(`已导入 ${items.length} 个宏`)
  } catch (e) {
    message.error(String(e))
  }
}
function normPath(p?: string): string {
  const s = (p || '').trim().replace(/\/+/g, '/').replace(/^\/+|\/+$/g, '')
  return s ? '/' + s : ''
}

// ---- 录制 ----
async function toggleRecord() {
  if (macroRec.recording) {
    const evs = macroRec.stop()
    if (!evs.length) {
      message.warning('未录制到按键')
      return
    }
    openSaveDialog(evs.map((e) => ({key: uid(), keyChar: e.keyChar, delayMs: e.delayMs})))
    message.success(`录制结束, 共 ${evs.length} 个按键`)
  } else {
    macroRec.start()
    message.info('开始录制 — 请切换到目标终端输入操作')
  }
}

// ---- 新建/编辑对话框 ----
function openSaveDialog(evs?: EvRow[], m?: Macro | null, folderPath = '') {
  dialog.item = m ?? null
  defaultFolder.value = folderPath || ''
  rows.value = evs ?? m?.events?.map((e) => ({
    key: uid(), keyChar: escapeMacroKey(e.keyChar), delayMs: Number(e.delayMs) || 0
  })) ?? []
  form.name = m?.name || ''
  form.note = m?.note || ''
  form.replayDelayMode = (m?.replayDelayMode || '') as MacroDelayMode
  form.folderPath = m?.folderPath || folderPath || ''
  dialog.show = true
}
function createIn(folderPath: string) {
  openSaveDialog([], null, folderPath)
}
function edit(m: Macro) {
  openSaveDialog(undefined, m)
}
function editLeaf(l: LeafLike) {
  const m = session.macros.find((x) => x.id === l.id)
  if (m) edit(m)
}
function remove(l: LeafLike) {
  return MacroDelete(l.id).then(() => session.refreshMacros())
}

function addRow() {
  rows.value.push({key: uid(), keyChar: '', delayMs: 200})
}
/** 编辑框内敲物理回车: 插入字面 "\r"(回放时还原成回车), 不触发弹窗默认提交。 */
function insertEnter(row: EvRow) {
  row.keyChar += '\\r'
}
function delRow(key: string) {
  rows.value = rows.value.filter((r) => r.key !== key)
}
function rowsTotalMs() {
  return rows.value.reduce((s, r) => s + (Number(r.delayMs) || 0), 0)
}

async function saveMacro() {
  if (!form.name.trim()) {
    message.warning('请填写宏名称')
    return
  }
  const isNew = !dialog.item
  const now = new Date().toISOString()
  const payload = new model.MacroRecord({
    id: dialog.item?.id || uid(),
    name: form.name.trim(),
    note: form.note,
    events: rows.value
      .filter((r) => r.keyChar !== '')
      .map((r) => new model.MacroEvent({
        keyChar: escapeMacroKey(r.keyChar), delayMs: Number(r.delayMs) || 0
      })),
    folderPath: form.folderPath || '',
    sortOrder: dialog.item?.sortOrder || 0,
    createdAt: dialog.item?.createdAt || now,
    updatedAt: now,
    replayDelayMode: form.replayDelayMode || undefined
  })
  try {
    if (isNew) await MacroAdd(payload)
    else await MacroUpdate(payload)
    await session.refreshMacros()
    dialog.show = false
    message.success('已保存')
  } catch (e) {
    message.error(String(e))
  }
}

// ---- 回放(延时模式逻辑在 composable 中统一处理) ----
function replay(l: LeafLike) {
  const m = session.macros.find((x) => x.id === l.id)
  if (m) void replayMacro(m)
}

watch(() => dialog.show, (open) => {
  if (open && !dialog.item && defaultFolder.value === '' && rows.value.length === 0) {
    // 首次弹出填充一个事件行
    rows.value = [{key: uid(), keyChar: '', delayMs: 200}]
  }
})
</script>

<template>
  <div class="flex h-full flex-col">
    <ContentTree
      :leaves="leaves"
      :folders="session.macroFolders"
      :star-kind="'macro'"
      :leaf-icon="Keyboard"
      :folder-api="folderApi"
      :on-create="createIn"
      :on-edit="editLeaf"
      :on-rename="renameLeaf"
      :on-run="replay"
      :on-remove="remove"
      :on-move-leaf="moveLeaf"
      :on-import="importDomain"
      :on-export="exportDomain"
      :on-refresh="() => session.refreshMacros()"
      empty-text="暂无宏 — 点击 ● 录制后保存"
    >
      <!-- 录制工具行(叠加在树工具行上方) -->
      <template #toolbar>
        <button
          class="flex h-6 shrink-0 items-center gap-1 rounded px-1.5 text-xs transition"
          :class="macroRec.recording
            ? 'bg-danger/20 text-danger animate-pulse'
            : 'text-text-sub hover:bg-white/10 hover:text-text-main'"
          :title="macroRec.recording ? '停止录制并保存' : '开始录制键盘操作'"
          @click="toggleRecord"
        >
          <CircleDot :size="12"/>
          <span v-if="macroRec.recording">{{ macroRec.events.length }}</span>
        </button>
      </template>
    </ContentTree>

    <NModal
      :show="dialog.show"
      :mask-closable="false"
      preset="card"
      style="width: 600px"
      :title="dialog.item ? '编辑宏' : '保存宏'"
      @update:show="dialog.show = $event"
    >
      <NForm label-placement="top" size="small">
        <div class="flex gap-3">
          <div class="flex-1">
            <NFormItem label="名称">
              <NInput v-model:value="form.name" placeholder="宏名称"/>
            </NFormItem>
          </div>
          <div class="w-28 shrink-0 pt-[22px] text-right text-[11px] text-text-dim">
            约 {{ (rowsTotalMs() / 1000).toFixed(1) }}s
          </div>
        </div>
        <NFormItem label="按键事件(回放间隔)">
          <div class="max-h-[220px] w-full space-y-1 overflow-y-auto">
            <div
              v-for="(r, i) in rows"
              :key="r.key"
              class="flex items-center gap-1 text-xs"
            >
              <span class="w-5 shrink-0 text-center text-text-dim">{{ i + 1 }}</span>
              <NInput
                v-model:value="r.keyChar"
                class="flex-1"
                placeholder="按键字符(回车=\\r, 按 Enter 插入)"
                style="font-family: Consolas, monospace"
                @keydown.enter.prevent.stop="insertEnter(r)"
              />
              <NInputNumber v-model:value="r.delayMs" :min="0" :step="50" style="width: 140px">
                <template #suffix>ms</template>
              </NInputNumber>
              <button class="icon-btn" title="删除该事件" @click="delRow(r.key)">
                <Trash2 :size="12"/>
              </button>
            </div>
            <NButton size="tiny" dashed block @click="addRow">
              <template #icon><Plus :size="12"/></template>
              添加事件
            </NButton>
          </div>
        </NFormItem>
        <NFormItem label="回放延时处理">
          <NSelect v-model:value="form.replayDelayMode" :options="DELAY_MODE_OPTIONS"/>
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
          <NButton size="small" @click="dialog.show = false">取消</NButton>
          <NButton size="small" type="primary" @click="saveMacro">
            <template #icon><Save :size="12"/></template>
            保存
          </NButton>
        </div>
      </template>
    </NModal>

    <FolderPickerDialog
      v-model:show="folderPicker.show"
      title="选择宏目标文件夹"
      :folders="session.macroFolders"
      :initial-path="form.folderPath"
      @confirm="(p: string) => (form.folderPath = p)"
    />
  </div>
</template>

<style scoped>
.icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 20px;
  height: 20px;
  border-radius: 3px;
  color: var(--tl-text-sub);
  background: transparent;
  border: 0;
}
.icon-btn:hover {
  background: rgb(var(--tl-primary-rgb) / 0.15);
  color: var(--tl-primary);
}
</style>
