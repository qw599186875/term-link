<script lang="ts" setup>
/**
 * 密钥管理弹窗(可拖动)。
 * 支持生成 ed25519/rsa(口令加密/注释)、导入私钥/公钥(文本或文件)、查看/复制/导出公钥与私钥、
 * 编辑名称与注释、删除(二次确认)、一键部署公钥。
 */
import {computed, reactive, ref, watch} from 'vue'
import {NButton, NInput, NInputNumber, NModal, NRadioButton, NRadioGroup, NSelect, useDialog, useMessage} from 'naive-ui'
import {Clipboard, Download, Eye, EyeOff, FileUp, GripVertical, KeyRound, Plus, Save, Trash2, Upload, UploadCloud} from 'lucide-vue-next'
import {
  ClipboardSetText, KeyDelete, KeyDeploy, KeyExportToFile, KeyGenerate, KeyGetPath, KeyGetPrivate,
  KeyGetPublic, KeyImportFromFile, KeyImportWithOptions, KeyList, KeyReorder, KeyUpdateMeta
} from '@/bridge'
import {useUiStore} from '@/stores/ui'
import {model} from '@/bridge/models'
import {startPointerDrag, type DropDetail} from '@/utils/pointerDrag'

type KeyMeta = model.KeyMeta
type Mode = 'detail' | 'generate' | 'import' | 'deploy'

const props = defineProps<{show: boolean}>()
const emit = defineEmits<{'update:show': [v: boolean]}>()

const message = useMessage()
const dialog = useDialog()
const ui = useUiStore()

const keys = ref<KeyMeta[]>([])
const selectedId = ref('')
const mode = ref<Mode>('generate')
const loading = ref(false)
const drag = reactive({x: 0, y: 0, active: false, sx: 0, sy: 0})

const selected = computed(() => keys.value.find((k) => k.id === selectedId.value) || null)
const keyPath = ref('')
const gen = reactive({name: '', keyType: 'ed25519', bits: 3072, comment: '', passphrase: ''})
const imp = reactive({source: 'text' as 'text' | 'file', name: '', content: '', passphrase: '', comment: ''})
const dep = reactive({host: '', port: 22, username: 'root', password: ''})
const edit = reactive({name: '', comment: ''})
const editDirty = computed(() => !!selected.value && (edit.name !== selected.value.name || edit.comment !== (selected.value.comment || '')))
const priv = reactive({visible: false, loading: false, content: ''})
const saving = ref(false)

const keyTypeOptions = [
  {label: 'ed25519', value: 'ed25519'},
  {label: 'RSA', value: 'rsa'}
]
const bitsOptions = [2048, 3072, 4096].map((v) => ({label: String(v), value: v}))

watch(
  () => props.show,
  async (v) => {
    if (!v) return
    drag.x = 0
    drag.y = 0
    await reload()
  }
)

async function reload() {
  loading.value = true
  try {
    keys.value = (await KeyList()) ?? []
    if (selectedId.value && !keys.value.some((k) => k.id === selectedId.value)) selectedId.value = ''
    if (!selectedId.value && keys.value.length) await selectKey(keys.value[0].id)
    if (!keys.value.length) mode.value = 'generate'
  } catch (e) {
    message.error(String(e))
  } finally {
    loading.value = false
  }
}

async function selectKey(id: string) {
  selectedId.value = id
  mode.value = 'detail'
  priv.visible = false
  priv.content = ''
  const k = keys.value.find((x) => x.id === id)
  edit.name = k?.name || ''
  edit.comment = k?.comment || ''
  try {
    keyPath.value = await KeyGetPath(id)
  } catch {
    keyPath.value = ''
  }
}

function openGenerate() {
  selectedId.value = ''
  mode.value = 'generate'
  gen.name = ''
  gen.keyType = 'ed25519'
  gen.bits = 3072
  gen.comment = ''
  gen.passphrase = ''
}

function openImport() {
  selectedId.value = ''
  mode.value = 'import'
  imp.source = 'text'
  imp.name = ''
  imp.content = ''
  imp.passphrase = ''
  imp.comment = ''
}

function openDeploy() {
  if (!selected.value) return
  mode.value = 'deploy'
  dep.host = ''
  dep.port = 22
  dep.username = 'root'
  dep.password = ''
}

async function generate() {
  if (!gen.name.trim()) return message.warning('请输入密钥名称')
  try {
    const meta = await KeyGenerate(new model.KeyGenerateRequest({
      name: gen.name.trim(),
      keyType: gen.keyType,
      bits: gen.keyType === 'rsa' ? Number(gen.bits) : 0,
      comment: gen.comment,
      passphrase: gen.passphrase
    }))
    await reload()
    if (meta?.id) await selectKey(meta.id)
    message.success('密钥已生成')
  } catch (e) {
    message.error(String(e))
  }
}

async function doImport() {
  if (imp.source === 'file') {
    if (!imp.passphrase && !imp.comment && !imp.name.trim()) {
      // 允许全部留空, 由文件对话框选择文件后自动命名
    }
    try {
      const meta = await KeyImportFromFile(imp.name.trim(), imp.passphrase, imp.comment.trim())
      if (!meta) return
      await reload()
      if (meta.id) await selectKey(meta.id)
      message.success('密钥文件已导入')
    } catch (e) {
      message.error(String(e))
    }
    return
  }
  if (!imp.name.trim()) return message.warning('请输入密钥名称')
  if (!imp.content.trim()) return message.warning('请粘贴私钥/公钥内容')
  try {
    const meta = await KeyImportWithOptions(new model.KeyImportRequest({
      name: imp.name.trim(),
      content: imp.content.trim(),
      passphrase: imp.passphrase,
      comment: imp.comment.trim()
    }))
    await reload()
    if (meta?.id) await selectKey(meta.id)
    message.success(meta?.publicOnly ? '公钥已导入' : '私钥已导入')
  } catch (e) {
    message.error(String(e))
  }
}

async function saveMeta() {
  const k = selected.value
  if (!k) return
  if (!edit.name.trim()) return message.warning('名称不能为空')
  saving.value = true
  try {
    await KeyUpdateMeta(k.id, edit.name.trim(), edit.comment.trim())
    await reload()
    if (k.id) await selectKey(k.id)
    message.success('密钥信息已保存')
  } catch (e) {
    message.error(String(e))
  } finally {
    saving.value = false
  }
}

async function copyPublic() {
  if (!selected.value) return
  try {
    const text = await KeyGetPublic(selected.value.id)
    await ClipboardSetText(text)
    message.success('公钥已复制')
  } catch (e) {
    message.error(String(e))
  }
}

async function copyPrivate() {
  if (!selected.value) return
  if (selected.value.publicOnly) return message.warning('该条目仅包含公钥，没有私钥')
  dialog.warning({
    title: '复制私钥',
    content: '私钥为敏感信息, 确定复制到剪贴板?',
    positiveText: '复制',
    negativeText: '取消',
    onPositiveClick: async () => {
      try {
        const text = await KeyGetPrivate(selected.value!.id)
        await ClipboardSetText(text)
        message.success('私钥已复制')
      } catch (e) {
        message.error(String(e))
      }
    }
  })
}

async function togglePrivate() {
  const k = selected.value
  if (!k) return
  if (priv.visible) {
    priv.visible = false
    priv.content = ''
    return
  }
  priv.loading = true
  try {
    priv.content = await KeyGetPrivate(k.id)
    priv.visible = true
  } catch (e) {
    message.error(String(e))
  } finally {
    priv.loading = false
  }
}

async function exportKey(includePrivate: boolean) {
  const k = selected.value
  if (!k) return
  if (includePrivate && k.publicOnly) return message.warning('该条目仅包含公钥，没有私钥可导出')
  try {
    const path = await KeyExportToFile(k.id, includePrivate)
    if (!path) return
    message.success(`已导出到 ${path}`)
  } catch (e) {
    message.error(String(e))
  }
}

function removeKey() {
  const k = selected.value
  if (!k) return
  dialog.warning({
    title: '删除密钥',
    content: `确定删除「${k.name}」? 密钥文件将一并删除, 部署过该公钥的服务器不受影响。`,
    positiveText: '删除',
    negativeText: '取消',
    onPositiveClick: async () => {
      try {
        await KeyDelete(k.id)
        selectedId.value = ''
        await reload()
        message.success('密钥已删除')
      } catch (e) {
        message.error(String(e))
      }
    }
  })
}

async function deploy() {
  if (!selected.value) return
  if (!dep.host.trim() || !dep.username.trim() || !dep.password) {
    return message.warning('请填写主机、用户名和密码')
  }
  const target = `${dep.username}@${dep.host}:${dep.port}`
  dialog.warning({
    title: '部署公钥',
    content: `将把「${selected.value.name}」的公钥追加到 ${target} 的 ~/.ssh/authorized_keys, 确定继续?`,
    positiveText: '部署',
    negativeText: '取消',
    onPositiveClick: async () => {
      try {
        await KeyDeploy(new model.KeyDeployRequest({
          keyId: selected.value!.id,
          host: dep.host.trim(),
          port: Number(dep.port || 22),
          username: dep.username.trim(),
          password: dep.password,
          // 跟随全局主机密钥校验开关(默认关闭)。
          verifyHostKey: ui.settings?.verifySshHostKey === true
        }))
        message.success('公钥已部署到目标服务器')
      } catch (e) {
        message.error(String(e))
      }
    }
  })
}

// ---- 左侧列表拖动排序: 乐观更新本地顺序并持久化, 失败后重新加载恢复 ----
function startKeyDrag(k: KeyMeta, ev: PointerEvent) {
  startPointerDrag(ev, {type: 'key', id: k.id, label: k.name || '密钥'})
}

async function onKeyDrop(target: KeyMeta, ev: Event) {
  const detail = (ev as CustomEvent<DropDetail>).detail
  const payload = detail?.payload
  if (!payload || payload.type !== 'key') return
  const srcId = typeof payload.id === 'string' ? payload.id : ''
  if (!srcId || srcId === target.id) return
  const ids = keys.value.map((k) => k.id)
  const from = ids.indexOf(srcId)
  if (from < 0) return
  ids.splice(from, 1)
  let to = ids.indexOf(target.id)
  if (to < 0) to = ids.length
  if (detail.position === 'after') to += 1
  ids.splice(Math.max(0, Math.min(to, ids.length)), 0, srcId)
  const byId = new Map(keys.value.map((k) => [k.id, k]))
  keys.value = ids.map((id) => byId.get(id)).filter((k): k is KeyMeta => Boolean(k))
  try {
    await KeyReorder(ids)
    await reload()
  } catch (e) {
    message.error('保存排序失败: ' + String(e).slice(0, 200))
    await reload()
  }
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
      class="flex h-[560px] w-[800px] flex-col overflow-hidden rounded-lg border border-line bg-panel shadow-2xl shadow-black/50"
      :style="{transform: `translate(${drag.x}px, ${drag.y}px)`}"
    >
      <div
        class="flex h-9 shrink-0 cursor-move items-center gap-2 border-b border-line bg-raised px-3 select-none"
        @mousedown="startDrag"
      >
        <KeyRound :size="14" class="text-primary"/>
        <span class="text-[13px] font-semibold text-text-main">密钥管理</span>
        <span class="text-[11px] text-text-dim">{{ keys.length }} 个托管密钥</span>
        <button class="ml-auto text-text-dim hover:text-text-main" @click="emit('update:show', false)">✕</button>
      </div>

      <div class="flex min-h-0 flex-1">
        <div class="flex w-[216px] shrink-0 flex-col border-r border-line">
          <div class="flex shrink-0 items-center gap-1 border-b border-line px-1.5 py-1">
            <n-button size="tiny" secondary @click="openGenerate">
              <template #icon><Plus :size="11"/></template>
              生成
            </n-button>
            <n-button size="tiny" secondary @click="openImport">
              <template #icon><Upload :size="11"/></template>
              导入
            </n-button>
          </div>
          <div class="min-h-0 flex-1 overflow-y-auto p-1.5">
            <div
              v-for="k in keys"
              :key="k.id"
              class="mb-0.5 flex w-full cursor-pointer items-center gap-1 rounded px-1.5 py-1.5 text-left text-xs transition-colors"
              :class="k.id === selectedId ? 'bg-primary/15 text-primary' : 'text-text-main hover:bg-white/5'"
              :title="k.comment ? `${k.name} — ${k.comment}` : k.name"
              data-tl-drop="key"
              data-tl-drop-accept="key"
              data-tl-drop-sort="y"
              @pointerdown="startKeyDrag(k, $event)"
              @click="selectKey(k.id)"
              @tl-drop="onKeyDrop(k, $event)"
            >
              <GripVertical :size="12" class="shrink-0 cursor-grab text-text-dim"/>
              <KeyRound :size="12" class="shrink-0 opacity-70"/>
              <span class="min-w-0 flex-1 truncate">{{ k.name || '(未命名)' }}</span>
              <span v-if="k.publicOnly" class="shrink-0 rounded border border-line px-0.5 text-[9px] text-text-dim">公</span>
              <span class="shrink-0 text-[10px] text-text-dim">{{ k.keyType }}</span>
            </div>
            <div v-if="!keys.length && !loading" class="px-2 py-6 text-center text-[11px] text-text-dim">暂无密钥, 可生成或导入</div>
          </div>
        </div>

        <div class="min-w-0 flex-1 space-y-3 overflow-y-auto p-3">
          <!-- 生成 -->
          <template v-if="mode === 'generate'">
            <div class="text-[11px] font-semibold text-text-sub">生成新密钥</div>
            <label class="block">
              <span class="text-[11px] text-text-dim">名称</span>
              <n-input v-model:value="gen.name" size="small" placeholder="如 生产环境-运维"/>
            </label>
            <div class="flex items-center gap-2">
              <label class="w-[150px]">
                <span class="text-[11px] text-text-dim">类型</span>
                <n-select v-model:value="gen.keyType" :options="keyTypeOptions" size="small"/>
              </label>
              <label v-if="gen.keyType === 'rsa'" class="w-[150px]">
                <span class="text-[11px] text-text-dim">位数</span>
                <n-select v-model:value="gen.bits" :options="bitsOptions" size="small"/>
              </label>
              <label class="min-w-0 flex-1">
                <span class="text-[11px] text-text-dim">注释</span>
                <n-input v-model:value="gen.comment" size="small" placeholder="写入公钥末尾, 可选"/>
              </label>
            </div>
            <label class="block">
              <span class="text-[11px] text-text-dim">私钥口令(可选)</span>
              <n-input v-model:value="gen.passphrase" type="password" show-password-on="click" size="small" placeholder="留空则不加密私钥"/>
            </label>
            <n-button size="small" type="primary" @click="generate">生成密钥</n-button>
          </template>

          <!-- 导入 -->
          <template v-else-if="mode === 'import'">
            <div class="text-[11px] font-semibold text-text-sub">导入密钥</div>
            <div class="flex items-center gap-1.5">
              <span class="text-[11px] text-text-dim">来源</span>
              <n-radio-group v-model:value="imp.source" size="small">
                <n-radio-button value="text">文本粘贴</n-radio-button>
                <n-radio-button value="file">本地文件</n-radio-button>
              </n-radio-group>
              <span class="ml-auto text-[10px] text-text-dim">自动识别私钥(PEM/OpenSSH)或公钥</span>
            </div>
            <label class="block">
              <span class="text-[11px] text-text-dim">名称{{ imp.source === 'file' ? '(留空则使用文件名)' : '' }}</span>
              <n-input v-model:value="imp.name" size="small" placeholder="如 旧服务器密钥"/>
            </label>
            <label v-if="imp.source === 'text'" class="block">
              <span class="text-[11px] text-text-dim">密钥内容(私钥 PEM 或公钥 authorized_keys 行)</span>
              <n-input
                v-model:value="imp.content"
                type="textarea"
                :rows="9"
                size="small"
                placeholder="-----BEGIN OPENSSH PRIVATE KEY----- …&#10;或 ssh-ed25519 AAAA… user@host"
              />
            </label>
            <div v-else class="rounded border border-line/60 bg-canvas/30 px-2 py-2.5 text-[11px] text-text-dim">
              点击下方「选择文件并导入」，选择本地私钥或公钥文件，导入时自动识别类型并解析可见性/指纹。
            </div>
            <div class="flex items-center gap-2">
              <label class="min-w-0 flex-1">
                <span class="text-[11px] text-text-dim">私钥口令(已加密私钥需要)</span>
                <n-input v-model:value="imp.passphrase" type="password" show-password-on="click" size="small" placeholder="可选"/>
              </label>
              <label class="min-w-0 flex-1">
                <span class="text-[11px] text-text-dim">注释(留空则沿用公钥原注释)</span>
                <n-input v-model:value="imp.comment" size="small" placeholder="可选"/>
              </label>
            </div>
            <n-button size="small" type="primary" @click="doImport">
              <template #icon>
                <FileUp v-if="imp.source === 'file'" :size="12"/>
                <UploadCloud v-else :size="12"/>
              </template>
              {{ imp.source === 'file' ? '选择文件并导入' : '导入' }}
            </n-button>
          </template>

          <!-- 部署 -->
          <template v-else-if="mode === 'deploy' && selected">
            <div class="text-[11px] font-semibold text-text-sub">部署公钥「{{ selected.name }}」</div>
            <div class="flex items-center gap-2">
              <label class="min-w-0 flex-[2]">
                <span class="text-[11px] text-text-dim">主机</span>
                <n-input v-model:value="dep.host" size="small" placeholder="IP 或域名"/>
              </label>
              <label class="w-[92px]">
                <span class="text-[11px] text-text-dim">端口</span>
                <n-input-number v-model:value="dep.port" size="small" :min="1" :max="65535" style="width: 92px"/>
              </label>
            </div>
            <div class="flex items-center gap-2">
              <label class="w-[180px]">
                <span class="text-[11px] text-text-dim">用户名</span>
                <n-input v-model:value="dep.username" size="small"/>
              </label>
              <label class="min-w-0 flex-1">
                <span class="text-[11px] text-text-dim">密码</span>
                <n-input v-model:value="dep.password" type="password" show-password-on="click" size="small"/>
              </label>
            </div>
            <div class="text-[10px] text-text-dim">通过密码登录目标服务器, 把公钥追加到 ~/.ssh/authorized_keys。SSH 已连接会话建议在终端右上角使用「部署公钥」进行存在性检查。</div>
            <div class="flex gap-2">
              <n-button size="small" @click="mode = 'detail'">返回</n-button>
              <n-button size="small" type="primary" @click="deploy">开始部署</n-button>
            </div>
          </template>

          <!-- 详情 -->
          <template v-else-if="selected">
            <div class="flex items-center gap-2">
              <span class="text-[13px] font-semibold text-text-main">{{ selected.name }}</span>
              <span class="rounded border border-line px-1 text-[10px] text-text-dim">{{ selected.keyType }}</span>
              <span v-if="selected.bits" class="text-[10px] text-text-dim">{{ selected.bits }} bit</span>
              <span v-if="selected.publicOnly" class="rounded border border-amber-400/40 px-1 text-[10px] text-amber-400">仅公钥</span>
              <span class="ml-auto text-[10px] text-text-dim">{{ selected.filename }}</span>
            </div>
            <div class="text-[11px] text-text-dim">{{ selected.fingerprint }}</div>

            <!-- 编辑名称/注释 -->
            <div class="flex items-end gap-2">
              <label class="w-[200px] shrink-0">
                <span class="text-[11px] text-text-dim">名称</span>
                <n-input v-model:value="edit.name" size="small"/>
              </label>
              <label class="min-w-0 flex-1">
                <span class="text-[11px] text-text-dim">注释</span>
                <n-input v-model:value="edit.comment" size="small" placeholder="公钥末尾注释"/>
              </label>
              <n-button size="small" type="primary" :disabled="!editDirty" :loading="saving" @click="saveMeta">
                <template #icon><Save :size="12"/></template>
                保存
              </n-button>
            </div>

            <label class="block">
              <span class="text-[11px] text-text-dim">公钥</span>
              <n-input :value="selected.publicKey" type="textarea" :rows="3" size="small" readonly/>
            </label>

            <div v-if="!selected.publicOnly" class="block">
              <div class="flex items-center gap-1.5">
                <span class="text-[11px] text-text-dim">私钥</span>
                <n-button size="tiny" secondary :loading="priv.loading" @click="togglePrivate">
                  <template #icon>
                    <EyeOff v-if="priv.visible" :size="11"/>
                    <Eye v-else :size="11"/>
                  </template>
                  {{ priv.visible ? '隐藏私钥' : '查看私钥' }}
                </n-button>
              </div>
              <n-input
                v-if="priv.visible"
                :value="priv.content"
                type="textarea"
                :rows="5"
                size="small"
                readonly
                class="mt-1"
              />
            </div>
            <label class="block">
              <span class="text-[11px] text-text-dim">密钥文件路径</span>
              <n-input :value="keyPath" size="small" readonly/>
            </label>

            <div class="flex flex-wrap gap-1.5">
              <n-button size="small" secondary @click="copyPublic">
                <template #icon><Clipboard :size="12"/></template>
                复制公钥
              </n-button>
              <n-button v-if="!selected.publicOnly" size="small" secondary @click="copyPrivate">
                <template #icon><Clipboard :size="12"/></template>
                复制私钥
              </n-button>
              <n-button size="small" secondary @click="exportKey(false)">
                <template #icon><Download :size="12"/></template>
                导出公钥
              </n-button>
              <n-button v-if="!selected.publicOnly" size="small" secondary @click="exportKey(true)">
                <template #icon><Download :size="12"/></template>
                导出私钥
              </n-button>
              <n-button size="small" secondary @click="openDeploy">
                <template #icon><UploadCloud :size="12"/></template>
                部署公钥
              </n-button>
              <n-button size="small" quaternary type="error" class="ml-auto" @click="removeKey">
                <template #icon><Trash2 :size="12"/></template>
                删除
              </n-button>
            </div>
            <div class="rounded border border-line/60 bg-canvas/40 px-2 py-1.5 text-[10px] text-text-dim">
              生成或导入的私钥保存在数据目录 keys/ 下; 仅公钥条目仅保存 .pub 文件, 可用于部署与指纹核对。
              SSH 已连接会话中可在终端右上角直接「部署公钥」并检查是否已存在。
            </div>
          </template>
          <div v-else class="py-10 text-center text-xs text-text-dim">在左侧选择密钥, 或生成/导入新密钥</div>
        </div>
      </div>
    </div>
  </n-modal>
</template>
