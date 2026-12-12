<script lang="ts" setup>
/**
 * 密钥管理弹窗(可拖动)。
 * 支持生成 ed25519/rsa、粘贴 PEM 导入、查看/复制公钥与私钥、删除、一键部署公钥。
 */
import {computed, reactive, ref, watch} from 'vue'
import {NButton, NInput, NInputNumber, NModal, NSelect, useDialog, useMessage} from 'naive-ui'
import {Clipboard, KeyRound, Plus, Trash2, Upload, UploadCloud} from 'lucide-vue-next'
import {
  ClipboardSetText, KeyDelete, KeyDeploy, KeyGenerate, KeyGetPath, KeyGetPrivate,
  KeyGetPublic, KeyImport, KeyList
} from '@/bridge'
import {useUiStore} from '@/stores/ui'
import {model} from '../../../wailsjs/go/models'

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
const imp = reactive({name: '', content: ''})
const dep = reactive({host: '', port: 22, username: 'root', password: ''})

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
  imp.name = ''
  imp.content = ''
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
  if (!imp.name.trim()) return message.warning('请输入密钥名称')
  if (!imp.content.trim()) return message.warning('请粘贴 PEM 私钥内容')
  try {
    const meta = await KeyImport(imp.name.trim(), imp.content.trim())
    await reload()
    if (meta?.id) await selectKey(meta.id)
    message.success('私钥已导入')
  } catch (e) {
    message.error(String(e))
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

function removeKey() {
  const k = selected.value
  if (!k) return
  dialog.warning({
    title: '删除密钥',
    content: `确定删除「${k.name}」? 私钥文件将一并删除, 部署过该公钥的服务器不受影响。`,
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
      class="flex h-[500px] w-[760px] flex-col overflow-hidden rounded-lg border border-line bg-panel shadow-2xl shadow-black/50"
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
            <button
              v-for="k in keys"
              :key="k.id"
              class="mb-0.5 flex w-full items-center gap-1.5 rounded px-2 py-1.5 text-left text-xs transition-colors"
              :class="k.id === selectedId ? 'bg-primary/15 text-primary' : 'text-text-main hover:bg-white/5'"
              @click="selectKey(k.id)"
            >
              <KeyRound :size="12" class="shrink-0 opacity-70"/>
              <span class="min-w-0 flex-1 truncate">{{ k.name || '(未命名)' }}</span>
              <span class="shrink-0 text-[10px] text-text-dim">{{ k.keyType }}</span>
            </button>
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
                <span class="text-[11px] text-text-dim">备注</span>
                <n-input v-model:value="gen.comment" size="small" placeholder="可选"/>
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
            <div class="text-[11px] font-semibold text-text-sub">导入 PEM 私钥</div>
            <label class="block">
              <span class="text-[11px] text-text-dim">名称</span>
              <n-input v-model:value="imp.name" size="small" placeholder="如 旧服务器密钥"/>
            </label>
            <label class="block">
              <span class="text-[11px] text-text-dim">私钥内容(PEM)</span>
              <n-input v-model:value="imp.content" type="textarea" :rows="9" size="small" placeholder="-----BEGIN OPENSSH PRIVATE KEY----- …"/>
            </label>
            <n-button size="small" type="primary" @click="doImport">
              <template #icon><UploadCloud :size="12"/></template>
              导入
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
            <div class="text-[10px] text-text-dim">通过密码登录目标服务器, 把公钥追加到 ~/.ssh/authorized_keys。</div>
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
              <span class="ml-auto text-[10px] text-text-dim">{{ selected.filename }}</span>
            </div>
            <div class="text-[11px] text-text-dim">{{ selected.fingerprint }}</div>
            <label class="block">
              <span class="text-[11px] text-text-dim">公钥</span>
              <n-input :value="selected.publicKey" type="textarea" :rows="3" size="small" readonly/>
            </label>
            <label class="block">
              <span class="text-[11px] text-text-dim">私钥路径</span>
              <n-input :value="keyPath" size="small" readonly/>
            </label>
            <div class="flex flex-wrap gap-2">
              <n-button size="small" secondary @click="copyPublic">
                <template #icon><Clipboard :size="12"/></template>
                复制公钥
              </n-button>
              <n-button size="small" secondary @click="copyPrivate">
                <template #icon><Clipboard :size="12"/></template>
                复制私钥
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
              生成或导入的私钥保存在数据目录 keys/ 下; 会话引用时请使用私钥文件路径或直接粘贴 PEM。
            </div>
          </template>
          <div v-else class="py-10 text-center text-xs text-text-dim">在左侧选择密钥, 或生成/导入新密钥</div>
        </div>
      </div>
    </div>
  </n-modal>
</template>
