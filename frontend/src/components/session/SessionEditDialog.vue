<script lang="ts" setup>
import {computed, reactive, watch} from 'vue'
import {NButton, NInput, NModal, NSelect, NSwitch} from 'naive-ui'
import {PROTOCOLS, protocolMeta} from '@/utils/protocol'
import {useMessage} from 'naive-ui'
import {useSessionStore} from '@/stores/session'
import SessionAdvancedPanel from './SessionAdvancedPanel.vue'
import {AddSession, SaveFolders, SaveSessions, UpdateSession} from '@/bridge'
import {model} from '../../../wailsjs/go/models'
import {nowISO, uid} from '@/utils/uid'

type Session = model.SessionConfig
type Folder = model.SessionFolder

const props = defineProps<{
  show: boolean
  session: Session | null
  parentFolderId?: string
}>()

const emit = defineEmits<{
  'update:show': [v: boolean]
  saved: [s: Session]
}>()

const sessionStore = useSessionStore()
const message = useMessage()

const protocols = PROTOCOLS
const authOptions = [
  {label: '密码', value: 'password'},
  {label: '公钥', value: 'publickey'},
  {label: '键盘交互', value: 'keyboard-interactive'}
]

const serialBaud = [110, 300, 600, 1200, 2400, 4800, 9600, 19200, 38400, 57600, 115200, 230400]
const serialParity = ['none', 'odd', 'even'].map((v) => ({label: v, value: v}))
const serialStop = [1, 2].map((v) => ({label: String(v), value: String(v)}))
const serialFlow = ['none', 'hardware', 'software'].map((v) => ({label: v, value: v}))

const sshSessionOptions = computed(() =>
  sessionStore.sessions
    .filter((s) => s.protocol === 'ssh')
    .map((s) => ({label: s.name, value: s.id}))
)

interface FormState {
  protocol: string
  name: string
  host: string
  port: number
  username: string
  authMethod: string
  password: string
  privateKey: string
  passphrase: string
  tagColor: string
  enableX11: boolean
  keepAliveInterval: number
  keepAliveMode: string
  keepAliveMethod: string
  passwordCredentialId: string
  privateKeyCredentialId: string
  loginScripts: model.LoginScriptRef[]
  proxySessionId: string
  // serial
  portName: string
  baudRate: number
  dataBits: string
  parity: string
  stopBits: string
  flowControl: string
}

const form = reactive<FormState>({
  protocol: 'ssh',
  name: '',
  host: '',
  port: 22,
  username: 'root',
  authMethod: 'password',
  password: '',
  privateKey: '',
  passphrase: '',
  tagColor: '',
  enableX11: false,
  keepAliveInterval: 30,
  keepAliveMode: '',
  keepAliveMethod: '',
  passwordCredentialId: '',
  privateKeyCredentialId: '',
  loginScripts: [],
  proxySessionId: '',
  portName: 'COM1',
  baudRate: 115200,
  dataBits: '8',
  parity: 'none',
  stopBits: '1',
  flowControl: 'none'
})

const isSerial = computed(() => form.protocol === 'serial')
const needKey = computed(
  () => form.protocol === 'ssh' && form.authMethod === 'publickey'
)
const needProxy = computed(() => form.protocol === 'ssh')

watch(
  () => props.show,
  (v) => {
    if (!v) return
    const s = props.session
    const defProto = s?.protocol || 'ssh'
    if (s) {
      form.protocol = defProto
      form.name = s.name || ''
      form.host = s.host || ''
      form.port = s.port || 22
      form.username = s.username || ''
      form.authMethod = s.authMethod || 'password'
      form.password = s.password || ''
      form.privateKey = s.privateKey || ''
      form.passphrase = s.passphrase || ''
      form.tagColor = s.tagColor || ''
      form.enableX11 = !!s.enableX11
      form.keepAliveInterval = s.keepAliveInterval || 30
      form.keepAliveMode = s.keepAliveMode || ''
      form.keepAliveMethod = s.keepAliveMethod || ''
      form.passwordCredentialId = s.passwordCredentialId || ''
      form.privateKeyCredentialId = s.privateKeyCredentialId || ''
      form.loginScripts = (s.loginScripts || []).map(
        (x) => new model.LoginScriptRef({id: x.id, type: x.type, refId: x.refId})
      )
      form.proxySessionId = s.proxySessionId || ''
      form.portName = s.extra?.['portName'] || 'COM1'
      form.baudRate = Number(s.extra?.['baudRate'] || 115200)
      form.dataBits = s.extra?.['dataBits'] || '8'
      form.parity = s.extra?.['parity'] || 'none'
      form.stopBits = s.extra?.['stopBits'] || '1'
      form.flowControl = s.extra?.['flowControl'] || 'none'
    } else {
      const proto = protocolMeta(defProto)
      form.protocol = proto.key
      form.name = ''
      form.host = ''
      form.port = proto.defaultPort
      form.username = proto.key === 'serial' ? '' : 'root'
      form.authMethod = 'password'
      form.password = ''
      form.privateKey = ''
      form.passphrase = ''
      form.tagColor = ''
      form.keepAliveMode = ''
      form.keepAliveMethod = ''
      form.keepAliveInterval = 30
      form.passwordCredentialId = ''
      form.privateKeyCredentialId = ''
      form.loginScripts = []
      form.proxySessionId = ''
    }
  }
)

function onProtocolChange(key: string) {
  form.protocol = key
  form.port = protocolMeta(key).defaultPort
}

function buildSession(): Session {
  const now = nowISO()
  const base = new model.SessionConfig({
    id: props.session?.id || uid(),
    name: form.name,
    protocol: form.protocol,
    host: isSerial.value ? '' : form.host,
    port: isSerial.value ? 0 : form.port,
    username: form.username,
    authMethod: form.authMethod,
    password: form.password,
    privateKey: needKey.value ? form.privateKey : '',
    passphrase: needKey.value ? form.passphrase : '',
    parentFolderId: props.session?.parentFolderId ?? props.parentFolderId ?? '',
    folderPath: props.session?.folderPath ?? '',
    sortOrder: props.session?.sortOrder ?? 0,
    tagColor: form.tagColor || undefined,
    enableX11: isSerial.value ? false : form.enableX11,
    keepAliveInterval: form.keepAliveInterval,
    keepAliveMode: form.keepAliveMode || undefined,
    keepAliveMethod: form.keepAliveMethod || undefined,
    passwordCredentialId: form.passwordCredentialId || undefined,
    privateKeyCredentialId: form.privateKeyCredentialId || undefined,
    loginScripts: form.protocol === 'ssh'
      ? form.loginScripts.map((x) => new model.LoginScriptRef({id: x.id, type: x.type, refId: x.refId}))
      : undefined,
    proxySessionId: needProxy.value ? form.proxySessionId : '',
    extra: isSerial.value
      ? {
          portName: form.portName,
          baudRate: String(form.baudRate),
          dataBits: form.dataBits,
          parity: form.parity,
          stopBits: form.stopBits,
          flowControl: form.flowControl
        }
      : undefined,
    createdAt: props.session?.createdAt || now,
    updatedAt: now
  })
  return base
}

function validate(): string {
  if (!form.name.trim()) return '请输入会话名称'
  if (!isSerial.value && !form.host.trim()) return '请输入主机地址'
  if (isSerial.value && !form.portName.trim()) return '请输入串口号'
  if (needKey.value && !form.privateKey.trim()) return '请填写私钥(PEM 文本或路径)'
  return ''
}

async function onSave() {
  const err = validate()
  if (err) {
    message.warning(err)
    return
  }
  const s = buildSession()
  const parent = props.parentFolderId
  if (!props.session && parent) {
    // 新建于文件夹下: 保证 folders 里有该父节点路径字段, 后端以 parentFolderId 为准
    const folder = sessionStore.folderById(parent)
    if (folder) s.folderPath = folder.folderPath || ''
  }
  if (props.session) {
    await UpdateSession(s)
  } else {
    await AddSession(s)
  }
  await sessionStore.refreshSessions()
  emit('saved', s)
  emit('update:show', false)
}

function close() {
  emit('update:show', false)
}
</script>

<template>
  <n-modal
    :show="show"
    preset="card"
    :title="props.session ? `编辑会话 — ${props.session.name}` : '新建会话'"
    style="width: 680px; max-height: 86vh; overflow-y: auto"
    :bordered="false"
    @update:show="close"
  >
    <div class="flex gap-4">
      <!-- 协议选择 -->
      <div class="flex w-[104px] shrink-0 flex-col gap-1">
        <button
          v-for="p in protocols"
          :key="p.key"
          class="flex items-center gap-2 rounded-md border px-2.5 py-1.5 text-left text-xs transition"
          :class="form.protocol === p.key
            ? 'border-primary/50 bg-primary/10 text-primary'
            : 'border-transparent text-text-sub hover:bg-white/5'"
          @click="onProtocolChange(p.key)"
        >
          <span class="flex h-4 w-4 shrink-0 items-center justify-center" :style="{color: p.color}">
            <component :is="p.icon" :size="15"/>
          </span>
          {{ p.label }}
        </button>
      </div>

      <!-- 表单 -->
      <div class="flex min-w-0 flex-1 flex-col gap-2.5">
        <div class="flex gap-2.5">
          <label class="flex-1">
            <span class="text-text-dim">名称</span>
            <n-input v-model:value="form.name" size="small" placeholder="如 生产跳板机-01"/>
          </label>
        </div>

        <template v-if="!isSerial">
          <div class="flex gap-2.5">
            <label class="flex-[2]">
              <span class="text-text-dim">主机</span>
              <n-input v-model:value="form.host" size="small" placeholder="IP 或域名"/>
            </label>
            <label class="w-[92px]">
              <span class="text-text-dim">端口</span>
              <input
                v-model.number="form.port"
                type="number"
                min="1"
                max="65535"
                step="1"
                placeholder="端口"
                class="h-7 w-[92px] rounded border border-line bg-canvas px-2 text-[12px] text-text-main outline-none placeholder:text-text-dim focus:border-primary/50"
              />
            </label>
          </div>
          <div class="flex gap-2.5">
            <label class="flex-1">
              <span class="text-text-dim">用户名</span>
              <n-input v-model:value="form.username" size="small" placeholder="root"/>
            </label>
            <label class="w-[150px]">
              <span class="text-text-dim">认证方式(SSH)</span>
              <n-select v-if="form.protocol === 'ssh'" v-model:value="form.authMethod" :options="authOptions" size="small"/>
              <span v-else class="text-xs text-text-dim">连接参数</span>
            </label>
          </div>
          <template v-if="form.protocol === 'ssh'">
            <template v-if="needKey">
              <div class="flex gap-2.5">
                <label class="flex-[2]">
                  <span class="text-text-dim">私钥</span>
                  <n-input v-model:value="form.privateKey" size="small" placeholder="PEM 内容或文件路径"/>
                </label>
                <label class="flex-1">
                  <span class="text-text-dim">口令</span>
                  <n-input v-model:value="form.passphrase" type="password" size="small" placeholder="可选"/>
                </label>
              </div>
            </template>
            <template v-else>
              <label>
                <span class="text-text-dim">密码</span>
                <n-input v-model:value="form.password" type="password" show-password-on="click" size="small" placeholder="可留空, 连接时输入"/>
              </label>
            </template>
            <div class="flex gap-2.5">
              <label class="flex-1">
                <span class="text-text-dim">代理/跳板(SSH 会话)</span>
                <n-select v-model:value="form.proxySessionId" :options="sshSessionOptions" size="small" clearable placeholder="直连"/>
              </label>
              <label class="flex w-[180px] items-center justify-between px-1 text-text-dim">
                <span>X11 转发</span>
                <n-switch v-model:value="form.enableX11" size="small"/>
              </label>
            </div>
          </template>
        </template>

        <SessionAdvancedPanel v-if="form.protocol === 'ssh'" :form="form"/>

        <!-- 串口参数 -->
        <template v-else>
          <div class="flex gap-2.5">
            <label class="flex-1">
              <span class="text-text-dim">串口号</span>
              <n-input v-model:value="form.portName" size="small" placeholder="COM1"/>
            </label>
            <label class="w-[150px]">
              <span class="text-text-dim">波特率</span>
              <n-select v-model:value="form.baudRate" :options="serialBaud.map(v => ({label: String(v), value: v}))" size="small"/>
            </label>
          </div>
          <div class="grid grid-cols-4 gap-2.5">
            <label>
              <span class="text-text-dim">数据位</span>
              <n-select v-model:value="form.dataBits" :options="[5,6,7,8].map(v => ({label: String(v), value: String(v)}))" size="small"/>
            </label>
            <label>
              <span class="text-text-dim">停止位</span>
              <n-select v-model:value="form.stopBits" :options="serialStop" size="small"/>
            </label>
            <label>
              <span class="text-text-dim">校验位</span>
              <n-select v-model:value="form.parity" :options="serialParity" size="small"/>
            </label>
            <label>
              <span class="text-text-dim">流控</span>
              <n-select v-model:value="form.flowControl" :options="serialFlow" size="small"/>
            </label>
          </div>
        </template>
      </div>
    </div>

    <template #footer>
      <div class="flex justify-end gap-2">
        <n-button size="small" @click="close">取消</n-button>
        <n-button size="small" type="primary" @click="onSave">保存</n-button>
      </div>
    </template>
  </n-modal>
</template>
