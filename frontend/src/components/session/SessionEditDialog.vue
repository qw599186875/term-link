<script lang="ts" setup>
import {computed, nextTick, reactive, ref, watch} from 'vue'
import {NButton, NInput, NRadioButton, NRadioGroup, NSelect, NSwitch, useDialog} from 'naive-ui'
import {ArrowDown, ArrowUp, CircleCheck, CircleX, Copy, GripVertical, PlugZap, Plus, ShieldCheck, X} from 'lucide-vue-next'
import {categoryKeyOf, PROTOCOL_CATEGORIES, protocolMeta, protocolsOfCategory} from '@/utils/protocol'
import {useMessage} from 'naive-ui'
import {useSessionStore} from '@/stores/session'
import {useCredentialStore} from '@/stores/credential'
import {useUiStore} from '@/stores/ui'
import SessionAdvancedPanel from './SessionAdvancedPanel.vue'
import PropSwitchRow from './PropSwitchRow.vue'
import SqlConnFields from './config/SqlConnFields.vue'
import NosqlConnFields from './config/NosqlConnFields.vue'
import MqConnFields from './config/MqConnFields.vue'
import PropsEditor from './config/PropsEditor.vue'
import ModalFrame from '@/components/common/ModalFrame.vue'
import TreePickerDialog from '@/components/common/TreePickerDialog.vue'
import {sessionPickerData} from '@/utils/sessionPicker'
import {startPointerDrag, type DropDetail} from '@/utils/pointerDrag'
import {effectiveProxyChain, validateProxyChain} from '@/utils/proxyChain'
import {AddSession, ClipboardSetText, MqTestConnection, NosqlTestConnection, SaveFolders, SaveSessions, SqlTestConnection, SshTestConnection, UpdateSession} from '@/bridge'
import {buildSSHRequest} from '@/utils/sshreq'
import {accountsOf, type SessionAccountLike} from '@/utils/sessionAccounts'
import {buildMqConnectDraft, buildNosqlConnectDraft, buildSqlConnectDraft} from '@/utils/datareq'
import {
  buildMqManagedExtra, buildNosqlManagedExtra, buildPropPayload, buildSqlManagedExtra, compactStringMap, dataFamilyOf,
  loadMqFields, loadNosqlFields, loadSqlFields, parsePropRows, preserveUnknownExtra, resetMqFields, resetNosqlFields,
  resetSqlFields, validateMqDraft, validateNosqlDraft, validateSqlDraft, type PropRow
} from '@/utils/dataProtocols'
import {model} from '@/bridge/models'
import {nowISO, uid} from '@/utils/uid'
import {
  RDP_AUDIO_CAPTURE, RDP_AUDIO_MODES, RDP_AUTH_LEVELS, RDP_BPP_OPTIONS, RDP_GATEWAY_CREDS, RDP_GATEWAY_USAGES,
  RDP_RESOLUTION_PRESETS, RDP_SCREEN_MODES, defaultRdpOptions, encodeRdpOptions, parseRdpOptions, type RdpOptions
} from '@/utils/rdp'
import {
  VNC_AUTH_MODES, VNC_COLOR_DEPTHS, VNC_SCALE_MODES, defaultVncOptions, encodeVncOptions, levelOptions,
  parseVncOptions, type VncOptions
} from '@/utils/vnc'

type Session = model.SessionConfig
type Folder = model.SessionFolder

const props = defineProps<{
  show: boolean
  session: Session | null
  parentFolderId?: string
  /** 快速连接模式: 不落盘, 点击「连接」直接返回会话配置。 */
  quick?: boolean
}>()

const emit = defineEmits<{
  'update:show': [v: boolean]
  saved: [s: Session]
  connect: [s: Session]
}>()

const sessionStore = useSessionStore()
const credentialStore = useCredentialStore()
const ui = useUiStore()
const message = useMessage()
const dialog = useDialog()

/** 打开时的表单快照, 用于「有未保存修改」判断与新表单脏检查。 */
const baseline = ref('')

function formSnapshot(): string {
  return JSON.stringify(form)
}

/** 与打开时快照对比是否已修改(新建会话未填写任何内容时为 false)。 */
function isDirty(): boolean {
  return formSnapshot() !== baseline.value
}

/** 连接测试(不落盘): 逐步诊断报告与弹窗状态(SSH 与数据库共用展示结构)。 */
const testing = ref(false)
const testOpen = ref(false)
interface TestReportView {
  ok: boolean
  steps: model.TestConnStep[]
  serverVersion?: string
  clientVersion?: string
  hostKeyType?: string
  hostKeyFingerprint?: string
}
const testReport = ref<TestReportView | null>(null)

const categories = PROTOCOL_CATEGORIES
const activeCategory = ref(categoryKeyOf('ssh'))
const categoryProtocols = computed(() => protocolsOfCategory(activeCategory.value))

function selectCategory(key: string) {
  activeCategory.value = key
  const list = protocolsOfCategory(key)
  if (list.length && !list.some((p) => p.key === form.protocol)) {
    onProtocolChange(list[0].key)
  }
}
const authOptions = [
  {label: '密码', value: 'password'},
  {label: '公钥', value: 'publickey'},
  {label: '键盘交互', value: 'keyboard-interactive'}
]
const passwordOptions = computed(() => credentialStore.options('password'))
const privateKeyOptions = computed(() => credentialStore.options('privateKey'))
/** 全局默认密码/私钥凭据是否已配置(账号表单提示与校验用)。 */
const hasPwdGlobalDefault = computed(() => Boolean(ui.settings?.sshPasswordCredentialId))
const hasKeyGlobalDefault = computed(() => Boolean(ui.settings?.sshPrivateKeyCredentialId))

const serialBaud = [110, 300, 600, 1200, 2400, 4800, 9600, 19200, 38400, 57600, 115200, 230400]
const serialParity = ['none', 'odd', 'even'].map((v) => ({label: v, value: v}))
const serialStop = [1, 2].map((v) => ({label: String(v), value: String(v)}))
const serialFlow = ['none', 'hardware', 'software'].map((v) => ({label: v, value: v}))
/** 提权方式: 推荐 su(普通用户通常不在 sudoers 中, 直接切换目标用户); sudo 覆盖终端/监控/SFTP 但需 sudoers 授权。 */
const elevateModes = [
  {label: 'su (推荐 · 仅终端)', value: 'su'},
  {label: 'sudo (需 sudoers 授权)', value: 'sudo'}
]

/** 代理/跳板: 树形选择 SSH 会话(排除当前会话自身)。 */
const proxyPicker = reactive({show: false})
const proxyPickerData = computed(() => sessionPickerData({
  sshOnly: true,
  excludeId: props.session?.id || undefined
}))
/** 是否允许多级代理: 仅 SSH/SFTP 支持, 其他协议只支持单代理。 */
const proxyMulti = computed(() => form.protocol === 'ssh' || form.protocol === 'sftp')
/** 代理显示名: 多级时按顺序拼接, 单代理时显示单个名字。 */
const proxyName = computed(() => {
  const chain = form.proxyChain.length ? form.proxyChain : (form.proxySessionId ? [form.proxySessionId] : [])
  return chain.map((id) => sessionStore.sessionById(id)?.name || id).join(' → ')
})
/** 当前选择器初始值: 多级链优先, 否则单代理。 */
const proxyPickerSelected = computed(() =>
  form.proxyChain.length ? form.proxyChain : (form.proxySessionId ? [form.proxySessionId] : [])
)
/** 选择器确认: SSH/SFTP 写多级链并同步末级到 proxySessionId; 其他协议仅单代理。 */
function onProxyConfirm(ids: string[]) {
  if (proxyMulti.value) {
    setProxyChain(ids)
  } else {
    form.proxyChain = []
    form.proxySessionId = ids[0] || ''
  }
}

/** 已选代理链条目(展示序号/名称/地址, 旧单代理自动视为单元素链)。 */
const proxyChainItems = computed(() =>
  effectiveProxyChain(form).map((id) => {
    const s = sessionStore.sessionById(id)
    return {
      id,
      name: s?.name || id,
      addr: s ? `${s.host || '-'}:${s.port || 22}` : '会话不存在或已删除',
      missing: !s
    }
  })
)

/** 写入代理链并同步末级到旧字段 proxySessionId。 */
function setProxyChain(next: string[]) {
  form.proxyChain = [...next]
  form.proxySessionId = next[next.length - 1] || ''
}

/** 移除指定序号的代理。 */
function removeProxyAt(index: number) {
  const next = form.proxyChain.length ? [...form.proxyChain] : effectiveProxyChain(form)
  if (index < 0 || index >= next.length) return
  next.splice(index, 1)
  setProxyChain(next)
}

/** 上移/下移指定序号的代理(delta=-1 上移, +1 下移)。 */
function moveProxy(index: number, delta: number) {
  const next = form.proxyChain.length ? [...form.proxyChain] : effectiveProxyChain(form)
  const target = index + delta
  if (index < 0 || index >= next.length || target < 0 || target >= next.length) return
  const [id] = next.splice(index, 1)
  next.splice(target, 0, id)
  setProxyChain(next)
}

/** 开始拖动代理链中的某一级(复用通用指针拖拽)。 */
function startProxyChainDrag(id: string, ev: PointerEvent) {
  const name = sessionStore.sessionById(id)?.name || id
  startPointerDrag(ev, {type: 'proxy-chain', id, label: `代理: ${name}`})
}

/** 拖拽落点: 按松手位置把代理移到目标条目前/后。 */
function onProxyChainDrop(targetId: string, ev: Event) {
  const detail = (ev as CustomEvent<DropDetail>).detail
  const payload = detail?.payload
  if (!payload || payload.type !== 'proxy-chain') return
  const srcId = typeof payload.id === 'string' ? payload.id : ''
  if (!srcId || srcId === targetId) return
  const next = effectiveProxyChain(form)
  const from = next.indexOf(srcId)
  if (from < 0) return
  next.splice(from, 1)
  let to = next.indexOf(targetId)
  if (to < 0) to = next.length
  if (detail.position === 'after') to += 1
  next.splice(Math.max(0, Math.min(to, next.length)), 0, srcId)
  setProxyChain(next)
}

/** 添加登录账号(默认密码认证; 密码与私钥两套数据独立保存, 切换认证方式不丢)。 */
function addAccount() {
  form.accounts.push(newAccountForm())
}

/** 账号是否已填写过数据(删除前二次确认用)。 */
function accountHasData(a: AccountForm): boolean {
  return Boolean(a.username || a.password || a.privateKey || a.passphrase
    || a.passwordCredentialId || a.privateKeyCredentialId)
}

/** 删除账号: 至少保留一个; 已有数据时二次确认防误删。 */
function removeAccount(index: number) {
  if (form.accounts.length <= 1) {
    message.warning('至少保留一个登录账号')
    return
  }
  const acc = form.accounts[index]
  if (!acc) return
  if (!accountHasData(acc)) {
    form.accounts.splice(index, 1)
    return
  }
  const label = acc.username || `第 ${index + 1} 个账号`
  dialog.warning({
    title: '删除登录账号',
    content: `确认删除账号「${label}」及其保存的密码/私钥配置?`,
    positiveText: '删除',
    negativeText: '取消',
    onPositiveClick: () => {
      const i = form.accounts.indexOf(acc)
      if (i >= 0) form.accounts.splice(i, 1)
    }
  })
}

/** 上移/下移账号(delta=-1 上移, +1 下移); 第一个账号始终为默认账号。 */
function moveAccount(index: number, delta: number) {
  const target = index + delta
  if (index < 0 || index >= form.accounts.length || target < 0 || target >= form.accounts.length) return
  const [item] = form.accounts.splice(index, 1)
  form.accounts.splice(target, 0, item)
}

/** 开始拖动账号排序(复用通用指针拖拽)。 */
function startAccountDrag(index: number, ev: PointerEvent) {
  const acc = form.accounts[index]
  startPointerDrag(ev, {
    type: 'session-account',
    id: String(index),
    label: `账号: ${acc?.username || `第 ${index + 1} 个`}`
  })
}

/** 账号拖拽落点: 按松手位置插入目标条目前/后。 */
function onAccountDrop(targetIndex: number, ev: Event) {
  const detail = (ev as CustomEvent<DropDetail>).detail
  const payload = detail?.payload
  if (!payload || payload.type !== 'session-account') return
  const from = Number(payload.id)
  if (!Number.isInteger(from) || from < 0 || from >= form.accounts.length || from === targetIndex) return
  let insert = targetIndex + (detail.position === 'after' ? 1 : 0)
  const [item] = form.accounts.splice(from, 1)
  if (from < insert) insert -= 1
  insert = Math.max(0, Math.min(insert, form.accounts.length))
  form.accounts.splice(insert, 0, item)
}

/** SSH/SFTP 登录账号表单: 密码与私钥各自独立来源, 切换认证方式只切换显示块, 不清空任何一边的数据。 */
interface AccountForm {
  username: string
  authMethod: string
  password: string
  privateKey: string
  passphrase: string
  passwordSource: 'manual' | 'global'
  passwordCredentialId: string
  keySource: 'manual' | 'global'
  privateKeyCredentialId: string
}

/** 新账号默认值: 手动密码认证, 两套来源均手动, 用户可切换认证方式(数据互不影响)。 */
function newAccountForm(over?: Partial<AccountForm>): AccountForm {
  return {
    username: '',
    authMethod: ui.settings?.sshDefaultAuthMethod || 'password',
    password: '',
    privateKey: '',
    passphrase: '',
    passwordSource: 'manual',
    passwordCredentialId: '',
    keySource: 'manual',
    privateKeyCredentialId: '',
    ...over
  }
}

/** 会话账号 → 账号表单(密码与私钥分别按各自凭据引用决定来源, 切换认证方式不丢数据)。 */
function toAccountForm(a?: SessionAccountLike | null): AccountForm {
  return {
    username: a?.username || '',
    authMethod: a?.authMethod || 'password',
    password: a?.password || '',
    privateKey: a?.privateKey || '',
    passphrase: a?.passphrase || '',
    passwordSource: a?.passwordCredentialId ? 'global' : 'manual',
    passwordCredentialId: a?.passwordCredentialId || '',
    keySource: a?.privateKeyCredentialId ? 'global' : 'manual',
    privateKeyCredentialId: a?.privateKeyCredentialId || ''
  }
}

interface FormState {
  protocol: string
  name: string
  host: string
  port: number
  /** SSH/SFTP 登录账号列表(第一个为默认账号); 其他协议沿用下方单账号字段。 */
  accounts: AccountForm[]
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
  /** 空闲连接保活开关: 空闲时每 5 分钟执行一次 cat 命令, 避免服务器空闲断开。 */
  keepAliveIdle: boolean
  passwordCredentialId: string
  privateKeyCredentialId: string
  /** 凭据来源(仅数据库/RDP/VNC 单账号表单使用): manual=手填, global=选择全局凭据库条目。 */
  credentialSource: 'manual' | 'global'
  loginScripts: model.LoginScriptRef[]
  proxySessionId: string
  /** 多级代理链(SSH/SFTP), 从最外层到最内层; 单代理仍用 proxySessionId。 */
  proxyChain: string[]
  /** SFTP 面板起始目录(会话级, 留空表示登录用户家目录)。 */
  sftpInitialDir: string
  // 自动提权(SSH): 登录后用 sudo/su 切换到目标用户(通常 root)
  elevateEnabled: boolean
  elevateMode: string
  elevateUser: string
  elevatePassword: string
  elevatePasswordCredentialId: string
  elevateTerminal: boolean
  elevateMonitor: boolean
  elevateSftp: boolean
  // serial
  portName: string
  baudRate: number
  dataBits: string
  parity: string
  stopBits: string
  flowControl: string
  // 数据库(SQL)专属字段(写入 Extra 受管键)
  sqlDatabase: string
  sqlSchema: string
  sqlCharset: string
  sqlTlsMode: string
  sqlSslMode: string
  sqlAppName: string
  sqlInstance: string
  sqlEncrypt: string
  sqlTrustCert: boolean
  sqlConnectType: string
  sqlServiceName: string
  sqlSid: string
  sqlSsl: boolean
  // NoSQL 专属字段(写入 Extra 受管键)
  nosqlTimeout: number
  redisDB: number
  redisTLS: boolean
  redisInsecureTLS: boolean
  redisClientName: string
  redisScanCount: number
  mongoAuthSource: string
  mongoReplicaSet: string
  mongoReadPreference: string
  mongoAuthMechanism: string
  mongoDirectConnection: boolean
  mongoTLS: boolean
  mongoSrv: boolean
  esScheme: string
  esPathPrefix: string
  esInsecureTLS: boolean
  // 消息队列(MQ)专属字段(写入 Extra 受管键)
  mqTimeout: number
  mqClientId: string
  emqxCleanStart: boolean
  emqxKeepAlive: number
  emqxQoS: number
  emqxVersion: string
  mqTLS: boolean
  mqInsecureTLS: boolean
  mqEnableMgmt: boolean
  mqMgmtPort: number
  mqMgmtScheme: string
  mqVhost: string
  mqHeartbeat: number
  mqSaslMechanism: string
  rmqProducerGroup: string
  activeMqVirtualHost: string
  zmqMode: string
  zmqBind: boolean
  /** 扩展属性键值行(普通项→Extra.props JSON, 敏感项→ExtraSecrets) */
  propRows: PropRow[]
  /** 未启用的可选项属性 key 列表(存 extra._disabled, 缺省=全启用) */
  propDisabled: string[]
  /** RDP 专属参数(存 extra.rdp JSON; gatewayPassword 存 extraSecrets) */
  rdp: RdpOptions
  /** VNC 专属参数(存 extra.vnc JSON; 密码沿用会话密码字段/全局凭据) */
  vnc: VncOptions
}

const form = reactive<FormState>({
  protocol: 'ssh',
  name: '',
  host: '',
  port: 22,
  accounts: [],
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
  keepAliveIdle: false,
  passwordCredentialId: '',
  privateKeyCredentialId: '',
  credentialSource: 'manual',
  loginScripts: [],
  proxySessionId: '',
  proxyChain: [],
  sftpInitialDir: '',
  elevateEnabled: false,
  // 推荐默认 su: 普通用户通常不在 sudoers 中, su 可直接自动切换目标用户
  elevateMode: 'su',
  elevateUser: 'root',
  elevatePassword: '',
  elevatePasswordCredentialId: '',
  elevateTerminal: true,
  elevateMonitor: true,
  elevateSftp: true,
  portName: 'COM1',
  baudRate: 115200,
  dataBits: '8',
  parity: 'none',
  stopBits: '1',
  flowControl: 'none',
  sqlDatabase: '',
  sqlSchema: '',
  sqlCharset: 'utf8mb4',
  sqlTlsMode: 'prefer',
  sqlSslMode: 'prefer',
  sqlAppName: '',
  sqlInstance: '',
  sqlEncrypt: 'disable',
  sqlTrustCert: true,
  sqlConnectType: 'service',
  sqlServiceName: '',
  sqlSid: '',
  sqlSsl: false,
  nosqlTimeout: 10,
  redisDB: 0,
  redisTLS: false,
  redisInsecureTLS: false,
  redisClientName: '',
  redisScanCount: 200,
  mongoAuthSource: '',
  mongoReplicaSet: '',
  mongoReadPreference: 'primary',
  mongoAuthMechanism: '',
  mongoDirectConnection: false,
  mongoTLS: false,
  mongoSrv: false,
  esScheme: 'http',
  esPathPrefix: '',
  esInsecureTLS: false,
  mqTimeout: 10,
  mqClientId: '',
  emqxCleanStart: true,
  emqxKeepAlive: 60,
  emqxQoS: 0,
  emqxVersion: '3.1.1',
  mqTLS: false,
  mqInsecureTLS: false,
  mqEnableMgmt: false,
  mqMgmtPort: 0,
  mqMgmtScheme: 'http',
  mqVhost: '/',
  mqHeartbeat: 0,
  mqSaslMechanism: 'none',
  rmqProducerGroup: '',
  activeMqVirtualHost: '',
  zmqMode: 'pub',
  zmqBind: false,
  propRows: [],
  propDisabled: [],
  rdp: defaultRdpOptions(),
  vnc: defaultVncOptions()
})

const isSerial = computed(() => form.protocol === 'serial')
const isRdp = computed(() => form.protocol === 'rdp')
const isVnc = computed(() => form.protocol === 'vnc')
/** 全局默认密码凭据是否已配置(VNC 表单提示/校验用)。 */
const hasPasswordGlobalDefault = computed(() => Boolean(ui.settings?.sshPasswordCredentialId))
/** SSH 与独立 SFTP 共用连接配置(代理/跳板、SFTP 默认路径、保活等)。 */
const needProxy = computed(() => form.protocol === 'ssh' || form.protocol === 'sftp')

/** 解析会话 extra._disabled(JSON 数组优先, 兼容逗号分隔)。 */
function parseDisabled(raw?: string): string[] {
  const t = (raw || '').trim()
  if (!t) return []
  if (t.startsWith('[')) {
    try {
      const arr = JSON.parse(t)
      return Array.isArray(arr) ? arr.filter((x): x is string => typeof x === 'string') : []
    } catch {
      return []
    }
  }
  return t.split(',').map((x) => x.trim()).filter(Boolean)
}

/** 属性是否启用(不在 _disabled 列表中即启用; 旧数据无该字段=全启用)。 */
function enabled(key: string): boolean {
  return !form.propDisabled.includes(key)
}

/** 切换属性启用状态: 仅改 _disabled 列表, 原值保留不清空。 */
function toggleProp(key: string, on: boolean) {
  const i = form.propDisabled.indexOf(key)
  if (on && i >= 0) form.propDisabled.splice(i, 1)
  if (!on && i < 0) form.propDisabled.push(key)
}
const isSQL = computed(() => dataFamilyOf(form.protocol) === 'sql')
const isNosql = computed(() => dataFamilyOf(form.protocol) === 'nosql')
const isMq = computed(() => dataFamilyOf(form.protocol) === 'mq')
const isData = computed(() => isSQL.value || isNosql.value || isMq.value)
const canTest = computed(() => form.protocol === 'ssh' || form.protocol === 'sftp' || isData.value)
/** 会话 Extra 中不属于当前数据协议受管键的其他键(编辑时原样保留)。 */
let extraKeep: Record<string, string> = {}

watch(
  () => props.show,
  (v) => {
    if (!v) return
    void credentialStore.load().catch(() => undefined)
    const s = props.session
    const defProto = s?.protocol || 'ssh'
    if (s) {
      form.protocol = defProto
      form.name = s.name || ''
      form.host = s.host || ''
      form.port = s.port || protocolMeta(defProto).defaultPort || 22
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
      form.keepAliveIdle = !!s.keepAliveIdle
      form.passwordCredentialId = s.passwordCredentialId || ''
      form.privateKeyCredentialId = s.privateKeyCredentialId || ''
      // 已有全局凭据引用时默认进入「全局凭据」, 否则手动填写(仅非 SSH 单账号表单使用)。
      form.credentialSource = (form.authMethod === 'password'
        ? form.passwordCredentialId
        : form.privateKeyCredentialId) ? 'global' : 'manual'
      // SSH/SFTP 多账号: 旧会话无 accounts 时由顶层字段合成默认账号; 两套凭据数据分别回填不丢失。
      if (defProto === 'ssh' || defProto === 'sftp') {
        const list = accountsOf(s)
        form.accounts = (list.length ? list : [{
          username: s.username || 'root',
          authMethod: s.authMethod || ui.settings?.sshDefaultAuthMethod || 'password',
          password: s.password || '',
          privateKey: s.privateKey || '',
          passphrase: s.passphrase || '',
          passwordCredentialId: s.passwordCredentialId || '',
          privateKeyCredentialId: s.privateKeyCredentialId || ''
        }]).map(toAccountForm)
        // 同步旧单账号字段, 兼容模板提示与快捷连接名称等零散读取
        const def = form.accounts[0]
        form.username = def?.username || ''
        form.authMethod = def?.authMethod || 'password'
        form.password = def?.password || ''
        form.privateKey = def?.privateKey || ''
        form.passphrase = def?.passphrase || ''
        form.passwordCredentialId = def?.passwordCredentialId || ''
        form.privateKeyCredentialId = def?.privateKeyCredentialId || ''
      } else {
        form.accounts = []
      }
      form.loginScripts = (s.loginScripts || []).map(
        (x) => new model.LoginScriptRef({id: x.id, type: x.type, refId: x.refId, content: x.content || ''})
      )
      form.proxySessionId = s.proxySessionId || ''
      form.proxyChain = [...(s.proxyChain || [])]
      form.sftpInitialDir = s.sftpInitialDir || ''
      // 提权配置: 旧会话无这些字段时按「未启用」处理, 作用范围默认全部勾选; 提权方式缺省推荐 su。
      form.elevateEnabled = !!s.elevateEnabled
      form.elevateMode = s.elevateMode === 'sudo' ? 'sudo' : 'su'
      form.elevateUser = s.elevateUser || 'root'
      form.elevatePassword = s.elevatePassword || ''
      form.elevatePasswordCredentialId = s.elevatePasswordCredentialId || ''
      form.elevateTerminal = s.elevateTerminal !== false
      form.elevateMonitor = s.elevateMonitor !== false
      form.elevateSftp = s.elevateSftp !== false
      form.portName = s.extra?.['portName'] || 'COM1'
      form.baudRate = Number(s.extra?.['baudRate'] || 115200)
      form.dataBits = s.extra?.['dataBits'] || '8'
      form.parity = s.extra?.['parity'] || 'none'
      form.stopBits = s.extra?.['stopBits'] || '1'
      form.flowControl = s.extra?.['flowControl'] || 'none'
      resetSqlFields(form)
      loadSqlFields(form, form.protocol, s.extra)
      resetNosqlFields(form)
      loadNosqlFields(form, form.protocol, s.extra)
      resetMqFields(form)
      loadMqFields(form, form.protocol, s.extra)
      form.propRows = parsePropRows(s.extra, s.extraSecrets)
      form.propDisabled = parseDisabled(s.extra?.['_disabled'])
      form.rdp = parseRdpOptions(s.extra?.['rdp'])
      form.rdp.gatewayPassword = s.extraSecrets?.['rdpGatewayPassword'] || ''
      form.vnc = parseVncOptions(s.extra?.['vnc'])
      extraKeep = preserveUnknownExtra(s.extra)
    } else {
      const proto = protocolMeta(defProto)
      form.protocol = proto.key
      form.name = ''
      form.host = ''
      form.port = proto.defaultPort
      form.username = proto.key === 'serial' ? '' : 'root'
      // 新建会话跟随全局默认认证方式(全局设置中可改)。
      form.authMethod = ui.settings?.sshDefaultAuthMethod || 'password'
      form.password = ''
      form.privateKey = ''
      form.passphrase = ''
      form.tagColor = ''
      form.keepAliveMode = ''
      form.keepAliveMethod = ''
      form.keepAliveIdle = false
      form.keepAliveInterval = 30
      form.passwordCredentialId = ''
      form.privateKeyCredentialId = ''
      form.credentialSource = 'manual'
      // SSH/SFTP 新建时默认带一个默认账号(第一个账号), 认证方式跟随全局默认; 其他协议不启用多账号。
      if (proto.key === 'ssh' || proto.key === 'sftp') {
        form.accounts = [newAccountForm({username: 'root'})]
        const def = form.accounts[0]
        form.username = def.username
        form.authMethod = def.authMethod
        form.password = ''
        form.privateKey = ''
        form.passphrase = ''
      } else {
        form.accounts = []
      }
      form.loginScripts = []
      form.proxySessionId = ''
      form.proxyChain = []
      form.sftpInitialDir = ''
      form.elevateEnabled = false
      form.elevateMode = 'su'
      form.elevateUser = 'root'
      form.elevatePassword = ''
      form.elevatePasswordCredentialId = ''
      form.elevateTerminal = true
      form.elevateMonitor = true
      form.elevateSftp = true
      resetSqlFields(form)
      resetNosqlFields(form)
      resetMqFields(form)
      form.propRows = []
      form.enableX11 = false
      form.propDisabled = []
      form.rdp = defaultRdpOptions()
      form.vnc = defaultVncOptions()
      extraKeep = {}
    }
    activeCategory.value = categoryKeyOf(form.protocol)
    // 等联动 watch(authMethod/elevateMode)执行完再记快照, 避免刚打开就判为已修改
    void nextTick(() => {
      baseline.value = formSnapshot()
    })
  },
  {immediate: true}
)

// 说明: 切换认证方式时不再重置凭据来源与凭据引用(密码与私钥分字段保存, 来回切换数据不丢失)。

/** su 无 tty 无法校验, 只能作用于交互终端: 切换到 su 时强制关闭监控/SFTP 提权。 */
watch(
  () => form.elevateMode,
  (m) => {
    if (m === 'su') {
      form.elevateMonitor = false
      form.elevateSftp = false
    }
  },
  {flush: 'sync'}
)

function onProtocolChange(key: string) {
  form.protocol = key
  form.port = protocolMeta(key).defaultPort
  activeCategory.value = categoryKeyOf(key)
  // 切换到 SSH/SFTP 时确保至少有一个默认账号; 切到其他协议时清空多账号列表(避免残留数据误保存)
  if (key === 'ssh' || key === 'sftp') {
    if (!form.accounts.length) {
      form.accounts = [newAccountForm({username: form.username || 'root'})]
      const def = form.accounts[0]
      form.username = def.username
      form.authMethod = def.authMethod
    }
  } else {
    form.accounts = []
  }
}

/** 选择 RDP 分辨率预置: 解析 "1280×800" 写入宽高。 */
function onRdpResolutionPick(e: Event) {
  const el = e.target as HTMLSelectElement
  const m = /^(\d+)×(\d+)$/.exec(el.value)
  if (m) {
    form.rdp.desktopWidth = Number(m[1])
    form.rdp.desktopHeight = Number(m[2])
  }
  el.value = ''
}

/** 按属性启用开关计算实际保存的 RDP 参数: 未启用的分组回落到默认值。 */
function effectiveRdp(): RdpOptions {
  const o: RdpOptions = {...form.rdp}
  const d = defaultRdpOptions()
  if (!enabled('rdpDisplay')) {
    Object.assign(o, {
      screenMode: d.screenMode, desktopWidth: d.desktopWidth, desktopHeight: d.desktopHeight,
      useMultimon: d.useMultimon, sessionBpp: d.sessionBpp, smartSizing: d.smartSizing, dynamicResolution: d.dynamicResolution
    })
  }
  if (!enabled('rdpResources')) {
    Object.assign(o, {
      redirectClipboard: d.redirectClipboard, redirectPrinters: d.redirectPrinters, driveStoreDirect: d.driveStoreDirect,
      audioMode: d.audioMode, audioCaptureMode: d.audioCaptureMode
    })
  }
  if (!enabled('rdpExperience')) {
    Object.assign(o, {
      autoReconnection: d.autoReconnection, bitmapCachePersist: d.bitmapCachePersist, disableWallpaper: d.disableWallpaper,
      allowFontSmoothing: d.allowFontSmoothing, allowDesktopComp: d.allowDesktopComp, disableWindowDrag: d.disableWindowDrag,
      disableMenuAnims: d.disableMenuAnims, disableThemes: d.disableThemes
    })
  }
  if (!enabled('rdpGateway')) {
    Object.assign(o, {gatewayHostname: '', gatewayUsage: 0, gatewayCredSource: 0, gatewayUsername: '', gatewayPassword: ''})
  }
  if (!enabled('rdpAdvanced')) {
    Object.assign(o, {
      administrativeSession: d.administrativeSession, alternateShell: d.alternateShell, shellWorkingDir: d.shellWorkingDir,
      enableCredssp: d.enableCredssp, authLevel: d.authLevel
    })
  }
  return o
}

function buildSession(): Session {
  const now = nowISO()
  const ssh = form.protocol === 'ssh'
  // SFTP 会话与 SSH 共用凭据/保活/代理配置, 但不保存终端专属字段(X11/提权/登录脚本)
  const sshLike = ssh || form.protocol === 'sftp'
  const sql = isSQL.value
  const nosql = isNosql.value
  const mq = isMq.value
  const data = sql || nosql || mq
  const rdp = isRdp.value
  const vnc = isVnc.value
  const useGlobal = form.credentialSource === 'global'
  // 仅数据库/NoSQL/MQ/RDP/VNC 沿用顶层单账号凭据逻辑; SSH/SFTP 顶层字段由 accounts[0] 镜像。
  const passwordEnabled = data || rdp || vnc
  // SSH/SFTP 多账号: 账号同时保存密码与私钥/口令(与当前认证方式无关), 切换认证方式不丢数据;
  // 每个账号也可引用全局密码/私钥凭据, 引用时不写对应明文。第一个账号镜像到顶层旧字段。
  const accounts: model.SessionAccount[] | undefined = sshLike
    ? form.accounts.map((a) => new model.SessionAccount({
        username: a.username || '',
        authMethod: a.authMethod || 'password',
        password: a.passwordSource === 'manual' ? a.password : '',
        privateKey: a.keySource === 'manual' ? a.privateKey : '',
        passphrase: a.keySource === 'manual' ? a.passphrase : '',
        passwordCredentialId: a.passwordSource === 'global' ? (a.passwordCredentialId || undefined) : undefined,
        privateKeyCredentialId: a.keySource === 'global' ? (a.privateKeyCredentialId || undefined) : undefined
      }))
    : undefined
  const defaultAcc = accounts?.[0]
  // 属性启用开关(未启用=按默认处理, 保存时不写入对应字段)
  const aliveOn = enabled('keepAlive')
  const scriptsOn = enabled('loginScripts')
  const x11On = enabled('x11')
  const proxyOn = enabled('proxy')
  const sftpOn = enabled('sftpDir')
  const elevOn = ssh && enabled('elevate') && form.elevateEnabled

  // 扩展属性: 串口保持固定键; 数据协议表单受管键 + 保留的未知键 + 高级属性; 其余协议保留原值。
  let extra: Record<string, string> | undefined
  let extraSecrets: Record<string, string> | undefined
  if (isSerial.value) {
    extra = {
      portName: form.portName,
      baudRate: String(form.baudRate),
      dataBits: form.dataBits,
      parity: form.parity,
      stopBits: form.stopBits,
      flowControl: form.flowControl
    }
  } else if (sql) {
    const payload = buildPropPayload(form.propRows)
    extra = {...extraKeep, ...buildSqlManagedExtra(form)}
    if (payload.props) extra['props'] = payload.props
    extraSecrets = payload.secrets
  } else if (nosql) {
    const payload = buildPropPayload(form.propRows)
    extra = {...extraKeep, ...buildNosqlManagedExtra(form)}
    if (payload.props) extra['props'] = payload.props
    extraSecrets = payload.secrets
  } else if (mq) {
    const payload = buildPropPayload(form.propRows)
    extra = {...extraKeep, ...buildMqManagedExtra(form)}
    if (payload.props) extra['props'] = payload.props
    extraSecrets = payload.secrets
  } else {
    extra = compactStringMap(props.session?.extra)
    extraSecrets = compactStringMap(props.session?.extraSecrets)
  }

  // RDP 参数: 展示/资源/体验/网关/高级参数整体写 extra["rdp"]; 网关密码仅存 extraSecrets
  if (rdp) {
    const rdpOut = effectiveRdp()
    extra = {...(extra || {}), rdp: encodeRdpOptions(rdpOut)}
    if (rdpOut.gatewayPassword) {
      extraSecrets = {...(extraSecrets || {}), rdpGatewayPassword: rdpOut.gatewayPassword}
    } else if (extraSecrets) {
      delete extraSecrets['rdpGatewayPassword']
    }
  }
  // VNC 参数: 认证/显示/剪贴板/画质整体写 extra["vnc"]; 密码沿用会话密码字段/全局凭据
  if (vnc) {
    extra = {...(extra || {}), vnc: encodeVncOptions(form.vnc)}
  } else if (extra) {
    delete extra['vnc']
  }
  // 属性启用开关: 仅记录未启用项(缺省=全部启用), 旧会话无该键天然兼容
  if (form.propDisabled.length) {
    extra = {...(extra || {}), _disabled: JSON.stringify(form.propDisabled)}
  } else if (extra) {
    delete extra['_disabled']
  }

  const base = new model.SessionConfig({
    id: props.session?.id || uid(),
    name: form.name,
    protocol: form.protocol,
    host: isSerial.value ? '' : form.host,
    port: isSerial.value ? 0 : form.port,
    username: sshLike ? (defaultAcc?.username || '') : form.username,
    // SSH/SFTP 认证方式取默认账号; 数据库/RDP/VNC 固定密码认证; 其他协议保持原行为。
    authMethod: sshLike
      ? (defaultAcc?.authMethod || 'password')
      : (data || rdp || vnc ? 'password' : form.authMethod),
    // SSH/SFTP 顶层字段镜像默认账号(密码与私钥各取所属来源, 不因当前认证方式清空);
    // 数据库/RDP/VNC 仍按原规则写入(全局凭据时不写明文)。
    password: sshLike
      ? (defaultAcc?.password || '')
      : (passwordEnabled && !useGlobal ? form.password : ''),
    privateKey: sshLike ? (defaultAcc?.privateKey || '') : '',
    passphrase: sshLike ? (defaultAcc?.passphrase || '') : '',
    accounts,
    parentFolderId: props.session?.parentFolderId ?? props.parentFolderId ?? '',
    folderPath: props.session?.folderPath ?? '',
    sortOrder: props.session?.sortOrder ?? 0,
    tagColor: form.tagColor || undefined,
    enableX11: ssh && x11On ? form.enableX11 : false,
    keepAliveInterval: sshLike && aliveOn ? form.keepAliveInterval : 0,
    keepAliveMode: sshLike && aliveOn ? (form.keepAliveMode || undefined) : undefined,
    keepAliveMethod: sshLike && aliveOn ? (form.keepAliveMethod || undefined) : undefined,
    keepAliveIdle: sshLike && aliveOn ? form.keepAliveIdle : false,
    passwordCredentialId: sshLike
      ? (defaultAcc?.passwordCredentialId || undefined)
      : (passwordEnabled && useGlobal ? (form.passwordCredentialId || undefined) : undefined),
    privateKeyCredentialId: sshLike ? (defaultAcc?.privateKeyCredentialId || undefined) : undefined,
    loginScripts: ssh && scriptsOn
      ? form.loginScripts
          .filter((x) => x.type === 'inline' ? Boolean((x.content || '').trim()) : Boolean(x.refId))
          .map((x) => new model.LoginScriptRef({
            id: x.id, type: x.type, refId: x.refId, content: x.type === 'inline' ? x.content : ''
          }))
      : undefined,
    proxySessionId: needProxy.value && proxyOn ? form.proxySessionId : '',
    // 多级代理链仅 SSH/SFTP 写; 其他协议只保留单代理(proxySessionId)。
    proxyChain: needProxy.value && proxyOn ? [...form.proxyChain] : undefined,
    // SFTP 起始目录仅 SSH 会话有效; 留空表示登录用户家目录。
    sftpInitialDir: needProxy.value && sftpOn ? (form.sftpInitialDir.trim() || undefined) : undefined,
    // 提权仅对 SSH 生效; su 只作用于终端, 其余作用范围一律写 false。
    elevateEnabled: elevOn,
    elevateMode: elevOn ? form.elevateMode : undefined,
    elevateUser: elevOn ? (form.elevateUser.trim() || 'root') : undefined,
    elevatePassword: elevOn && !form.elevatePasswordCredentialId
      ? form.elevatePassword
      : '',
    elevatePasswordCredentialId: elevOn
      ? (form.elevatePasswordCredentialId || undefined)
      : undefined,
    elevateTerminal: elevOn ? form.elevateTerminal : false,
    elevateMonitor: elevOn && form.elevateMode === 'sudo' ? form.elevateMonitor : false,
    elevateSftp: elevOn && form.elevateMode === 'sudo' ? form.elevateSftp : false,
    // 快速面板数据不在此弹窗维护, 原样回写避免编辑会话时丢失
    quickFolders: props.session?.quickFolders,
    quickItems: props.session?.quickItems,
    // 文件映射面板条目同样原样回写, 避免编辑会话后丢失
    localMappings: props.session?.localMappings,
    // 监控详情页置顶项同样原样回写, 避免编辑会话后置顶丢失
    monitorPinnedProcesses: props.session?.monitorPinnedProcesses,
    monitorPinnedServices: props.session?.monitorPinnedServices,
    monitorTablePins: props.session?.monitorTablePins,
    extra,
    extraSecrets,
    createdAt: props.session?.createdAt || now,
    updatedAt: now
  })
  return base
}

function validate(): string {
  if (!form.name.trim()) return '请输入会话名称'
  if (!isSerial.value && !form.host.trim()) return '请输入主机地址'
  if (isSerial.value && !form.portName.trim()) return '请输入串口号'
  if (!isSerial.value && (!form.port || form.port < 1 || form.port > 65535)) return '请输入有效端口(1-65535)'
  if (needProxy.value && enabled('keepAlive') && (form.keepAliveInterval < 1 || form.keepAliveInterval > 3600)) {
    return '保活间隔需在 1–3600 秒之间'
  }
  if (needProxy.value && enabled('proxy')) {
    // 多级链校验: 禁止自身/重复/循环引用(旧单代理自动视为单元素链)。
    const chain = effectiveProxyChain(form)
    const proxyErr = validateProxyChain(props.session?.id || '', chain, sessionStore.sessions)
    if (proxyErr) return proxyErr
  }
  if (form.protocol === 'rdp') {
    const o = form.rdp
    if (enabled('rdpDisplay')) {
      if (o.desktopWidth < 200 || o.desktopWidth > 8192 || o.desktopHeight < 200 || o.desktopHeight > 8192) {
        return 'RDP 分辨率宽高需在 200–8192 之间'
      }
      if (o.screenMode === 1 && (o.desktopWidth < 640 || o.desktopHeight < 400)) {
        return '窗口模式分辨率不能小于 640×400(可改用全屏或调大分辨率)'
      }
    }
    if (enabled('rdpGateway')) {
      if (o.gatewayUsage !== 0 && !o.gatewayHostname.trim()) return '已启用 RD 网关, 请填写网关主机'
      if (o.gatewayUsage !== 0 && o.gatewayCredSource === 1 && !o.gatewayUsername.trim()) {
        return '网关单独凭据需填写网关用户名'
      }
    }
    if (form.credentialSource === 'global') {
      const picked = form.passwordCredentialId
      if (picked && !passwordOptions.value.some((opt) => opt.value === picked)) {
        return '所选的全局密码凭据已不存在, 请重新选择或删除该引用'
      }
      if (!picked && !ui.settings?.sshPasswordCredentialId) {
        return '请选择全局密码凭据(或在全局设置中配置默认密码凭据)'
      }
    }
  }
  if (isVnc.value) {
    if (form.vnc.scaleMode === 'custom' && (!(form.vnc.customScale >= 25) || form.vnc.customScale > 400)) {
      return 'VNC 自定义缩放需在 25–400(%) 之间'
    }
    if (form.credentialSource === 'global') {
      const picked = form.passwordCredentialId
      if (picked && !passwordOptions.value.some((opt) => opt.value === picked)) {
        return '所选的全局密码凭据已不存在, 请重新选择或删除该引用'
      }
      if (!picked && !ui.settings?.sshPasswordCredentialId) {
        return '请选择全局密码凭据(或在全局设置中配置默认密码凭据)'
      }
    }
  }
  if (isSQL.value || isNosql.value || isMq.value) {
    const draftErr = isSQL.value ? validateSqlDraft(form) : (isNosql.value ? validateNosqlDraft(form) : validateMqDraft(form))
    if (draftErr) return draftErr
    if (!form.port || form.port < 1 || form.port > 65535) return '请输入有效端口(1-65535)'
    const payload = buildPropPayload(form.propRows)
    if (payload.error) return payload.error
    if (form.credentialSource === 'global') {
      if (!form.passwordCredentialId) return '请选择全局密码凭据'
      if (!passwordOptions.value.some((o) => o.value === form.passwordCredentialId)) {
        return '所选的全局密码凭据已不存在, 请重新选择或删除该引用'
      }
    }
  }
  // SSH/SFTP 逐账号校验: 密码与私钥分字段保存, 只要求当前认证方式所需数据完整;
  // 已引用的全局凭据必须仍然存在(未选时回退全局默认凭据)。
  if (needProxy.value) {
    if (!form.accounts.length) return '请至少配置一个登录账号'
    for (let i = 0; i < form.accounts.length; i++) {
      const a = form.accounts[i]
      const label = form.accounts.length > 1 ? `第 ${i + 1} 个账号` : '账号'
      if (a.passwordSource === 'global' && a.passwordCredentialId
        && !passwordOptions.value.some((o) => o.value === a.passwordCredentialId)) {
        return `${label}所选的全局密码凭据已不存在, 请重新选择或删除该引用`
      }
      if (a.keySource === 'global' && a.privateKeyCredentialId
        && !privateKeyOptions.value.some((o) => o.value === a.privateKeyCredentialId)) {
        return `${label}所选的全局私钥凭据已不存在, 请重新选择或删除该引用`
      }
      const method = a.authMethod || 'password'
      if (method === 'publickey') {
        if (a.keySource === 'manual') {
          if (!a.privateKey.trim()) return `${label}请填写私钥(PEM 文本或路径), 或改用全局私钥`
        } else if (!a.privateKeyCredentialId && !hasKeyGlobalDefault.value) {
          return `${label}请选择全局私钥凭据(或在全局设置中配置默认私钥凭据)`
        }
      } else if (method === 'password') {
        if (a.passwordSource === 'global' && !a.passwordCredentialId && !hasPwdGlobalDefault.value) {
          return `${label}请选择全局密码凭据(或在全局设置中配置默认密码凭据)`
        }
      }
    }
  }
  // 提权校验: 目标用户必须有值; su 的密码可手填/引用凭据/全局默认密码; 引用凭据需仍存在。
  if (form.protocol === 'ssh' && form.elevateEnabled) {
    if (!form.elevateUser.trim()) return '请输入提权目标用户(通常为 root)'
    if (form.elevateMode === 'su') {
      const hasManual = Boolean(form.elevatePassword.trim())
      const hasCredential = Boolean(form.elevatePasswordCredentialId)
      const hasGlobalPwd = Boolean(ui.settings?.sshPasswordCredentialId)
      if (!hasManual && !hasCredential && !hasGlobalPwd) {
        return 'su 需要密码: 可手动填写、引用密码凭据, 或先在全局设置中配置默认密码凭据'
      }
    }
    if (form.elevatePasswordCredentialId
      && !passwordOptions.value.some((o) => o.value === form.elevatePasswordCredentialId)) {
      return '所选的提权密码凭据已不存在, 请重新选择或改为手动输入'
    }
    if (!form.elevateTerminal && !form.elevateMonitor && !form.elevateSftp) {
      return '启用提权后至少需要勾选一个作用范围(终端/监控/SFTP)'
    }
  }
  return ''
}

/** 保存: 先校验, 再二次确认(防误操作), 最后落盘。 */
function onSave() {
  const err = validate()
  if (err) {
    message.warning(err)
    return
  }
  dialog.success({
    title: '保存会话',
    content: `确认保存「${form.name || '未命名会话'}」的配置?`,
    positiveText: '保存',
    negativeText: '取消',
    onPositiveClick: () => saveNow()
  })
}

/** 实际落盘(校验与确认已由 onSave 完成)。 */
async function saveNow() {
  try {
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
  } catch (e) {
    message.error(String(e))
  }
}

/** 关闭: 有未保存修改时二次确认, 避免误关丢失编辑。 */
function requestClose() {
  if (!isDirty()) {
    emit('update:show', false)
    return
  }
  dialog.warning({
    title: '放弃未保存的修改?',
    content: '当前会话有未保存的修改, 关闭后将丢失。',
    positiveText: '放弃并关闭',
    negativeText: '继续编辑',
    onPositiveClick: () => emit('update:show', false)
  })
}

/** 快速连接: 不保存会话, 直接回传配置由外层注册临时目标并打开标签。 */
function onQuickConnect() {
  const defaultUser = form.accounts[0]?.username || form.username || 'user'
  if (!form.name.trim()) form.name = `${defaultUser}@${form.host || ''}`
  const err = validate()
  if (err) {
    message.warning(err)
    return
  }
  emit('connect', buildSession())
  emit('update:show', false)
}

/** 测试连接: 用当前表单(未保存)构造草稿请求, 逐步展示诊断结果(SSH / 数据库)。 */
async function onTest() {
  if (!form.host.trim()) return message.warning('请先填写主机地址')
  if (isSQL.value) {
    const sqlErr = validateSqlDraft(form)
    if (sqlErr) return message.warning(sqlErr)
    testing.value = true
    testReport.value = null
    testOpen.value = true
    try {
      const s = buildSession()
      const res = await SqlTestConnection(buildSqlConnectDraft(s))
      testReport.value = res
        ? {
            ok: res.ok,
            steps: res.steps || [],
            serverVersion: res.serverVersion || '',
            hostKeyType: '',
            hostKeyFingerprint: ''
          }
        : null
    } catch (e) {
      message.error(String(e))
      testOpen.value = false
    } finally {
      testing.value = false
    }
    return
  }
  if (isNosql.value) {
    const nosqlErr = validateNosqlDraft(form)
    if (nosqlErr) return message.warning(nosqlErr)
    testing.value = true
    testReport.value = null
    testOpen.value = true
    try {
      const s = buildSession()
      const res = await NosqlTestConnection(buildNosqlConnectDraft(s))
      testReport.value = res
        ? {
            ok: res.ok,
            steps: res.steps || [],
            serverVersion: res.serverVersion || '',
            hostKeyType: '',
            hostKeyFingerprint: ''
          }
        : null
    } catch (e) {
      message.error(String(e))
      testOpen.value = false
    } finally {
      testing.value = false
    }
    return
  }
  if (isMq.value) {
    const mqErr = validateMqDraft(form)
    if (mqErr) return message.warning(mqErr)
    testing.value = true
    testReport.value = null
    testOpen.value = true
    try {
      const s = buildSession()
      const res = await MqTestConnection(buildMqConnectDraft(s))
      testReport.value = res
        ? {
            ok: res.ok,
            steps: res.steps || [],
            serverVersion: res.serverVersion || '',
            hostKeyType: '',
            hostKeyFingerprint: ''
          }
        : null
    } catch (e) {
      message.error(String(e))
      testOpen.value = false
    } finally {
      testing.value = false
    }
    return
  }
  if (form.protocol !== 'ssh' && form.protocol !== 'sftp') return message.warning('仅 SSH/SFTP 与数据库会话支持测试连接')
  testing.value = true
  testReport.value = null
  testOpen.value = true
  try {
    const s = buildSession()
    const rep = await SshTestConnection(buildSSHRequest(s))
    testReport.value = rep
      ? {
          ok: rep.ok,
          steps: rep.steps || [],
          serverVersion: rep.serverVersion,
          clientVersion: rep.clientVersion,
          hostKeyType: rep.hostKeyType,
          hostKeyFingerprint: rep.hostKeyFingerprint
        }
      : null
  } catch (e) {
    message.error(String(e))
    testOpen.value = false
  } finally {
    testing.value = false
  }
}

async function copyTestReport() {
  const rep = testReport.value
  if (!rep) return
  const lines = [
    `连接测试: ${rep.ok ? '成功' : '失败'}`,
    rep.serverVersion ? `服务端: ${rep.serverVersion}` : '',
    rep.hostKeyFingerprint ? `主机密钥: ${rep.hostKeyType} ${rep.hostKeyFingerprint}` : '',
    ...(rep.steps || []).map(
      (x) => `${x.ok ? '[OK]' : '[FAIL]'} ${x.name} (${x.durationMs}ms)${x.detail ? ' - ' + x.detail : ''}`
    )
  ].filter(Boolean)
  try {
    await ClipboardSetText(lines.join('\n'))
    message.success('测试报告已复制')
  } catch (e) {
    message.error(String(e))
  }
}
</script>

<template>
  <!-- 可拖动弹窗: 标题栏拖动, 内容区独立滚动; 关闭需确认未保存修改 -->
  <ModalFrame
    :show="props.show"
    :title="props.quick ? '快速连接' : (props.session ? `编辑会话 — ${props.session.name}` : '新建会话')"
    resizable
    :default-width="860"
    :default-height="660"
    :min-width="640"
    :min-height="480"
    :storage-key="props.quick ? 'quickConnect' : 'sessionEdit'"
    @update:show="requestClose"
  >
    <div class="flex gap-3">
      <!-- 左侧大类导航(快速连接固定 SSH, 不显示) -->
      <div v-if="!props.quick" class="flex w-[100px] shrink-0 flex-col gap-1 border-r border-line/60 pr-2">
        <button
          v-for="c in categories"
          :key="c.key"
          class="flex items-center gap-2 rounded-md border px-2 py-2 text-left text-xs transition"
          :class="activeCategory === c.key
            ? 'border-primary/50 bg-primary/10 font-semibold text-primary'
            : 'border-transparent text-text-sub hover:bg-white/5'"
          @click="selectCategory(c.key)"
        >
          <component :is="c.icon" :size="14" class="shrink-0 opacity-80"/>
          <span class="min-w-0 flex-1 truncate">{{ c.label }}</span>
        </button>
      </div>

      <!-- 右侧: 顶部具体会话类型 + 下方配置表单 -->
      <div class="flex min-w-0 flex-1 flex-col gap-2.5">
        <!-- 具体会话类型卡片 -->
        <div v-if="!props.quick" class="flex gap-2">
          <button
            v-for="p in categoryProtocols"
            :key="p.key"
            class="flex min-w-0 flex-1 items-center gap-2 rounded-md border px-2.5 py-2 text-left transition"
            :class="form.protocol === p.key
              ? 'border-primary/60 bg-primary/10 text-primary'
              : 'border-line/60 bg-raised/20 text-text-sub hover:bg-white/5'"
            :title="`${p.label}${p.defaultPort ? ' · 默认端口 ' + p.defaultPort : ''}`"
            @click="onProtocolChange(p.key)"
          >
            <span class="flex h-5 w-5 shrink-0 items-center justify-center" :style="{color: p.color}">
              <component :is="p.icon" :size="16"/>
            </span>
            <span class="min-w-0 flex-1">
              <span class="block truncate text-xs font-semibold">{{ p.label }}</span>
              <span class="block truncate text-[10px] text-text-dim">
                {{ p.defaultPort ? `端口 ${p.defaultPort}` : '本机串口' }}
              </span>
            </span>
          </button>
        </div>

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
                class="tl-input h-7 w-[92px] px-2 text-[12px] text-text-main placeholder:text-text-dim"
              />
            </label>
          </div>
          <!-- SSH/SFTP 多账号(第一个为默认账号): 支持拖拽/按钮排序; 切换认证方式时密码与私钥各自独立保存不丢失 -->
          <div v-if="form.protocol === 'ssh' || form.protocol === 'sftp'" class="space-y-1.5">
            <div class="flex items-center justify-between gap-2">
              <span class="text-xs font-medium text-text-main">登录账号</span>
              <span class="text-[10px] text-text-dim">共 {{ form.accounts.length }} 个 · 第一个为默认账号 · 拖动或上移/下移调整顺序</span>
            </div>
            <div
              v-for="(acc, i) in form.accounts"
              :key="i"
              class="space-y-1.5 rounded border border-line bg-canvas/40 p-1.5"
              data-tl-drop="session-account"
              data-tl-drop-accept="session-account"
              data-tl-drop-sort="y"
              @tl-drop="onAccountDrop(i, $event)"
            >
              <div class="flex items-center gap-1">
                <span
                  class="shrink-0 cursor-grab touch-none text-text-dim"
                  title="按住拖动调整账号顺序"
                  @pointerdown="startAccountDrag(i, $event)"
                ><GripVertical :size="12"/></span>
                <span class="w-4 shrink-0 text-center text-[10px] text-text-dim">{{ i + 1 }}</span>
                <span v-if="i === 0" class="shrink-0 rounded bg-primary/15 px-1 text-[10px] text-primary">默认账号</span>
                <label class="min-w-0 flex-1">
                  <n-input v-model:value="acc.username" size="small" :placeholder="i === 0 ? '默认账号用户名(如 root)' : '用户名'"/>
                </label>
                <label class="w-[116px] shrink-0">
                  <n-select v-model:value="acc.authMethod" :options="authOptions" size="small"/>
                </label>
                <button
                  type="button"
                  class="flex h-5 w-5 shrink-0 items-center justify-center rounded border border-line text-text-dim hover:text-text-main disabled:cursor-not-allowed disabled:opacity-30"
                  title="上移账号"
                  :disabled="i === 0"
                  @click="moveAccount(i, -1)"
                ><ArrowUp :size="10"/></button>
                <button
                  type="button"
                  class="flex h-5 w-5 shrink-0 items-center justify-center rounded border border-line text-text-dim hover:text-text-main disabled:cursor-not-allowed disabled:opacity-30"
                  title="下移账号"
                  :disabled="i === form.accounts.length - 1"
                  @click="moveAccount(i, 1)"
                ><ArrowDown :size="10"/></button>
                <button
                  type="button"
                  class="flex h-5 w-5 shrink-0 items-center justify-center rounded border border-line text-text-dim hover:text-danger"
                  title="移除该账号"
                  @click="removeAccount(i)"
                ><X :size="10"/></button>
              </div>

              <!-- 密码认证: 手动填写或选择全局密码凭据 -->
              <div v-if="acc.authMethod === 'password'" class="space-y-1.5">
                <div class="flex items-center gap-2">
                  <n-radio-group v-model:value="acc.passwordSource" size="small">
                    <n-radio-button value="manual">手动输入</n-radio-button>
                    <n-radio-button value="global">全局密码</n-radio-button>
                  </n-radio-group>
                  <n-select
                    v-if="acc.passwordSource === 'global'"
                    v-model:value="acc.passwordCredentialId"
                    :options="passwordOptions"
                    size="small"
                    clearable
                    placeholder="选择密码凭据"
                    class="min-w-0 flex-1"
                  />
                </div>
                <n-input
                  v-if="acc.passwordSource === 'manual'"
                  v-model:value="acc.password"
                  type="password"
                  show-password-on="click"
                  size="small"
                  placeholder="可留空, 连接时输入"
                />
                <div v-else class="text-[10px] text-text-dim">
                  {{ passwordOptions.length ? '密码取自全局凭据库, 不再保存到会话中。' : '凭据库暂无密码凭据, 可在 工具 → 凭据管理 中新增。' }}
                  <span v-if="hasPwdGlobalDefault"> 未选择时使用全局设置中的默认密码凭据。</span>
                </div>
              </div>

              <!-- 公钥认证: 手动填写或选择全局私钥凭据 -->
              <div v-else-if="acc.authMethod === 'publickey'" class="space-y-1.5">
                <div class="flex items-center gap-2">
                  <n-radio-group v-model:value="acc.keySource" size="small">
                    <n-radio-button value="manual">手动填写</n-radio-button>
                    <n-radio-button value="global">全局私钥</n-radio-button>
                  </n-radio-group>
                  <n-select
                    v-if="acc.keySource === 'global'"
                    v-model:value="acc.privateKeyCredentialId"
                    :options="privateKeyOptions"
                    size="small"
                    clearable
                    placeholder="选择私钥凭据"
                    class="min-w-0 flex-1"
                  />
                </div>
                <div v-if="acc.keySource === 'manual'" class="flex gap-2.5">
                  <label class="flex-[2]">
                    <span class="text-text-dim">私钥</span>
                    <n-input v-model:value="acc.privateKey" size="small" placeholder="PEM 内容或文件路径"/>
                  </label>
                  <label class="flex-1">
                    <span class="text-text-dim">口令</span>
                    <n-input v-model:value="acc.passphrase" type="password" size="small" placeholder="可选"/>
                  </label>
                </div>
                <div v-else class="text-[10px] text-text-dim">
                  {{ privateKeyOptions.length ? '私钥与口令取自全局凭据库, 不再保存到会话中。' : '凭据库暂无私钥凭据, 可在 工具 → 凭据管理 中新增。' }}
                  <span v-if="hasKeyGlobalDefault"> 未选择时使用全局设置中的默认私钥凭据。</span>
                </div>
              </div>

              <!-- 键盘交互: 连接时逐项应答, 不保存密码 -->
              <div v-else class="rounded border border-line/60 bg-canvas/40 px-2 py-1.5 text-[10px] text-text-dim">
                键盘交互认证: 连接时由服务器逐项提问, 在终端弹出的认证框中输入答复, 密码不会保存。
              </div>
            </div>
            <button
              type="button"
              class="flex h-7 w-full items-center justify-center gap-1 rounded border border-dashed border-line text-[11px] text-text-sub hover:border-primary/50 hover:text-primary"
              @click="addAccount()"
            ><Plus :size="11"/> 添加账号</button>
          </div>
          <div v-else class="flex gap-2.5">
            <label class="flex-1">
              <span class="text-text-dim">用户名</span>
              <n-input v-model:value="form.username" size="small" :placeholder="isSQL ? '数据库用户名' : (isNosql ? '数据库/NoSQL 用户名(可留空)' : (isMq ? 'MQ 用户名/访问密钥(可留空)' : (isVnc ? '用户名(可选, 部分认证使用)' : 'root')))"/>
            </label>
            <span v-if="!isData" class="w-[150px] self-end pb-1.5 text-xs text-text-dim">连接参数</span>
          </div>
          <!-- 数据库(SQL/NoSQL)/消息队列(MQ): 协议专属字段 + 密码/全局凭据 + 高级属性 -->
          <template v-if="isData">
            <SqlConnFields v-if="isSQL" :form="form"/>
            <NosqlConnFields v-else-if="isNosql" :form="form"/>
            <MqConnFields v-else :form="form"/>
            <div class="space-y-1.5">
              <div class="flex items-center gap-2">
                <n-radio-group v-model:value="form.credentialSource" size="small">
                  <n-radio-button value="manual">手动输入</n-radio-button>
                  <n-radio-button value="global">全局密码</n-radio-button>
                </n-radio-group>
                <n-select
                  v-if="form.credentialSource === 'global'"
                  v-model:value="form.passwordCredentialId"
                  :options="passwordOptions"
                  size="small"
                  clearable
                  placeholder="选择密码凭据"
                  class="min-w-0 flex-1"
                />
              </div>
              <n-input
                v-if="form.credentialSource === 'manual'"
                v-model:value="form.password"
                type="password"
                show-password-on="click"
                size="small"
                placeholder="密码(可留空)"
              />
              <div v-else class="text-[10px] text-text-dim">
                {{ passwordOptions.length ? '密码取自全局凭据库, 不再保存到会话中。' : '凭据库暂无密码凭据, 可在 工具 → 凭据管理 中新增。' }}
              </div>
            </div>
            <PropsEditor v-model="form.propRows" :protocol-label="protocolMeta(form.protocol).label"/>
            <div v-if="isSQL" class="text-[10px] leading-relaxed text-text-dim">
              保存后双击会话打开数据库工作台; 支持对象树浏览、SQL 编辑器、表数据分页筛选与可视化增删改(写/DDL 均需二次确认, 无主键/唯一键的表只读)。
            </div>
            <div v-else-if="isNosql" class="text-[10px] leading-relaxed text-text-dim">
              保存后双击会话打开 NoSQL 工作台; 支持 Redis 键浏览/编辑/控制台、MongoDB 文档查询/增删改/聚合、Elasticsearch 索引/搜索/文档管理(写/删除均需二次确认)。
            </div>
            <div v-else class="text-[10px] leading-relaxed text-text-dim">
              保存后双击会话打开消息队列工作台; 支持 EMQX/RabbitMQ/Kafka/RocketMQ/ActiveMQ 目标管理、消息发布、订阅消费(实时消息流/手动确认)与 ZeroMQ 端点管理、多帧发送/请求应答、订阅接收(发布/删除/清空/停止订阅等均需二次确认)。
            </div>
          </template>
          <template v-else-if="form.protocol === 'ssh' || form.protocol === 'sftp'">
            <PropSwitchRow
              :enabled="enabled('proxy')"
              label="代理/跳板(SSH 会话)"
              hint="取消勾选=直连, 保存时不写入代理配置。"
              @update:enabled="(v) => toggleProp('proxy', v)"
            >
              <div class="flex items-center gap-1">
                <button
                  type="button"
                  class="h-7 min-w-0 flex-1 truncate rounded border border-line bg-canvas px-2 text-left text-[12px] text-text-main hover:border-primary/50"
                  :title="proxyName || '直连（点击选择代理会话）'"
                  @click="proxyPicker.show = true"
                >{{ proxyName || '直连' }}</button>
                <button
                  v-if="form.proxySessionId || form.proxyChain.length"
                  type="button"
                  class="h-7 w-6 shrink-0 rounded border border-line text-[12px] text-text-dim hover:text-danger"
                  title="清除代理"
                  @click="setProxyChain([])"
                >✕</button>
              </div>
              <div v-if="proxyMulti" class="mt-1 text-[10px] text-text-dim">
                可按「最外层 → 最内层」顺序多选, 确认后在下方列表拖动或上移/下移调整; 其他协议仅支持单代理。
              </div>
              <!-- 已选代理链: 最外层 → 最内层, 支持拖拽与按钮排序 -->
              <div v-if="proxyMulti && proxyChainItems.length" class="mt-2 space-y-1">
                <div class="flex items-center justify-between text-[10px] text-text-dim">
                  <span>已选代理链（最外层 → 最内层，按住拖动排序）</span>
                  <span>{{ proxyChainItems.length }} 级</span>
                </div>
                <div
                  v-for="(item, index) in proxyChainItems"
                  :key="item.id + '-' + index"
                  class="flex items-center gap-1 rounded border border-line/60 bg-canvas/40 px-1.5 py-1 text-[11px]"
                  data-tl-drop="proxy-chain"
                  data-tl-drop-accept="proxy-chain"
                  data-tl-drop-sort="y"
                  :title="item.missing ? '代理会话不存在或已删除, 请移除' : `第 ${index + 1} 级: ${item.name} (${item.addr})`"
                  @pointerdown="startProxyChainDrag(item.id, $event)"
                  @tl-drop="onProxyChainDrop(item.id, $event)"
                >
                  <GripVertical :size="12" class="shrink-0 cursor-grab text-text-dim"/>
                  <span class="w-4 shrink-0 text-center text-[10px] text-text-dim">{{ index + 1 }}</span>
                  <span class="min-w-0 flex-1 truncate" :class="item.missing ? 'text-danger' : 'text-text-main'">{{ item.name }}</span>
                  <span class="hidden shrink-0 text-[10px] text-text-dim sm:inline">{{ item.addr }}</span>
                  <button
                    type="button"
                    class="flex h-5 w-5 shrink-0 items-center justify-center rounded border border-line text-text-dim hover:text-text-main disabled:cursor-not-allowed disabled:opacity-30"
                    title="上移"
                    :disabled="index === 0"
                    @click="moveProxy(index, -1)"
                  ><ArrowUp :size="10"/></button>
                  <button
                    type="button"
                    class="flex h-5 w-5 shrink-0 items-center justify-center rounded border border-line text-text-dim hover:text-text-main disabled:cursor-not-allowed disabled:opacity-30"
                    title="下移"
                    :disabled="index === proxyChainItems.length - 1"
                    @click="moveProxy(index, 1)"
                  ><ArrowDown :size="10"/></button>
                  <button
                    type="button"
                    class="flex h-5 w-5 shrink-0 items-center justify-center rounded border border-line text-text-dim hover:text-danger"
                    title="移除该级代理"
                    @click="removeProxyAt(index)"
                  ><X :size="10"/></button>
                </div>
                <div class="text-[10px] text-text-dim">连接时使用最内层（最后一级）代理拨号目标；拖动行或点击上移/下移调整顺序。</div>
              </div>
            </PropSwitchRow>

            <PropSwitchRow
              v-if="form.protocol === 'ssh'"
              :enabled="enabled('x11')"
              label="X11 转发"
              hint="取消勾选=不开启 X11 转发, 保存时不写入。"
              @update:enabled="(v) => toggleProp('x11', v)"
            >
              <label class="flex items-center gap-2 text-[11px] text-text-dim">
                <n-switch v-model:value="form.enableX11" size="small"/>
                <span>{{ form.enableX11 ? '已开启 X11 转发' : '未开启' }}</span>
              </label>
            </PropSwitchRow>

            <!-- SFTP 起始目录: 会话级生效, 留空跟随登录用户家目录 -->
            <PropSwitchRow
              :enabled="enabled('sftpDir')"
              label="SFTP 默认路径"
              hint="仅影响本会话 SFTP 面板起始目录; 支持绝对路径、~/ 或相对家目录, 无效时回退家目录。"
              @update:enabled="(v) => toggleProp('sftpDir', v)"
            >
              <n-input
                v-model:value="form.sftpInitialDir"
                size="small"
                placeholder="留空=用户家目录, 可填 /var/log 或 ~/logs"
              />
            </PropSwitchRow>

            <TreePickerDialog
              v-model:show="proxyPicker.show"
              :title="proxyMulti ? '选择代理链（最外层 → 最内层）' : '选择代理/跳板会话'"
              :items="proxyPickerData.items"
              :folders="proxyPickerData.folders"
              :multiple="proxyMulti"
              :initial-selected="proxyPickerSelected"
              empty-text="没有可用的 SSH 会话"
              @confirm="onProxyConfirm"
            />

            <!-- 登录后自动提权: sudo 覆盖终端/监控/SFTP, su 仅作用于终端 -->
            <PropSwitchRow
              v-if="form.protocol === 'ssh'"
              :enabled="enabled('elevate')"
              label="登录后自动提权"
              hint="取消勾选=不保存提权配置(按未启用处理); 勾选后由下方开关控制是否启用。"
              @update:enabled="(v) => toggleProp('elevate', v)"
            >
              <div class="flex items-center gap-1.5">
                <ShieldCheck :size="13" class="text-primary"/>
                <span class="text-[11px] text-text-sub">启用提权(切换 root 执行)</span>
                <n-switch v-model:value="form.elevateEnabled" size="small"/>
              </div>
              <template v-if="form.elevateEnabled">
                <div class="mt-1.5 flex gap-2.5">
                  <label class="w-[136px]">
                    <span class="text-text-dim">提权方式</span>
                    <n-select v-model:value="form.elevateMode" :options="elevateModes" size="small"/>
                  </label>
                  <label class="w-[104px]">
                    <span class="text-text-dim">目标用户</span>
                    <n-input v-model:value="form.elevateUser" size="small" placeholder="root"/>
                  </label>
                  <label class="min-w-0 flex-1">
                    <span class="text-text-dim">{{ form.elevateMode === 'su' ? '目标用户密码' : '登录账号密码' }}</span>
                    <n-input
                      v-model:value="form.elevatePassword"
                      type="password"
                      show-password-on="click"
                      size="small"
                      :placeholder="form.elevateMode === 'sudo' ? '留空表示免密 sudo' : 'su 必填(目标用户密码)'"
                    />
                  </label>
                </div>
                <div class="mt-1.5">
                  <n-select
                    v-model:value="form.elevatePasswordCredentialId"
                    :options="passwordOptions"
                    size="small"
                    clearable
                    placeholder="或引用全局密码凭据(优先生效, 不再保存到会话)"
                  />
                </div>
                <div class="mt-1.5 flex flex-wrap items-center gap-3 text-[11px] text-text-dim">
                  <label class="flex cursor-pointer items-center gap-1">
                    <input v-model="form.elevateTerminal" type="checkbox" class="accent-primary"/>
                    终端
                  </label>
                  <label
                    class="flex items-center gap-1"
                    :class="form.elevateMode === 'su' ? 'cursor-not-allowed opacity-40' : 'cursor-pointer'"
                  >
                    <input
                      v-model="form.elevateMonitor"
                      type="checkbox"
                      class="accent-primary"
                      :disabled="form.elevateMode === 'su'"
                    />
                    监控
                  </label>
                  <label
                    class="flex items-center gap-1"
                    :class="form.elevateMode === 'su' ? 'cursor-not-allowed opacity-40' : 'cursor-pointer'"
                  >
                    <input
                      v-model="form.elevateSftp"
                      type="checkbox"
                      class="accent-primary"
                      :disabled="form.elevateMode === 'su'"
                    />
                    SFTP
                  </label>
                </div>
                <div class="mt-1 text-[10px] leading-relaxed text-text-dim">
                  <template v-if="form.elevateMode === 'sudo'">
                    sudo 使用<strong>登录账号</strong>的密码校验(需 sudoers 授权); 密码留空则将尝试免密 sudo。
                    监控与 SFTP 的提权依赖 sudo 启动 sftp-server, 失败时自动回退为普通权限。
                  </template>
                  <template v-else>
                    su 需要<strong>目标用户</strong>(如 root)的密码, 直接向终端发送切换命令, 无法自动校验结果;
                    su 仅对交互终端生效(监控/SFTP 不可用)。
                  </template>
                </div>
              </template>
            </PropSwitchRow>
          </template>

          <!-- RDP 远程桌面参数: 分组属性行(未勾选=该组按默认值保存), 全部落到 .rdp 键值 -->
          <template v-else-if="isRdp">
            <div class="grid grid-cols-2 gap-2.5">
              <label class="min-w-0">
                <span class="text-text-dim">域名 / 域(可选)</span>
                <n-input v-model:value="form.rdp.domain" size="small" placeholder="如 CORP, 留空为本地账号"/>
              </label>
              <div class="min-w-0">
                <span class="text-text-dim">密码凭据</span>
                <div class="flex items-center gap-1.5">
                  <n-radio-group v-model:value="form.credentialSource" size="small">
                    <n-radio-button value="manual">手动</n-radio-button>
                    <n-radio-button value="global">全局密码</n-radio-button>
                  </n-radio-group>
                  <n-input
                    v-if="form.credentialSource === 'manual'"
                    v-model:value="form.password"
                    class="min-w-0 flex-1"
                    type="password"
                    show-password-on="click"
                    size="small"
                    placeholder="可留空, 连接时 mstsc 弹框"
                  />
                  <n-select
                    v-else
                    v-model:value="form.passwordCredentialId"
                    :options="passwordOptions"
                    size="small"
                    clearable
                    placeholder="选择密码凭据"
                    class="min-w-0 flex-1"
                  />
                </div>
              </div>
            </div>
            <div class="text-[10px] text-text-dim">
              密码仅经系统 cmdkey 保存, 不写入 .rdp 临时文件; 全局凭据不保存明文到会话。
              <span v-if="hasPwdGlobalDefault"> 未选择时使用全局设置中的默认密码凭据。</span>
            </div>

            <div class="max-h-[330px] space-y-1 overflow-y-auto pr-1">
              <!-- 显示 -->
              <PropSwitchRow
                :enabled="enabled('rdpDisplay')"
                label="显示"
                hint="取消勾选=窗口 1280×800 · 32 位 · 关闭多显示器/智能缩放/动态分辨率。"
                @update:enabled="(v) => toggleProp('rdpDisplay', v)"
              >
                <div class="flex flex-wrap items-center gap-2">
                  <n-select v-model:value="form.rdp.screenMode" :options="RDP_SCREEN_MODES" size="small" style="width: 88px"/>
                  <template v-if="form.rdp.screenMode === 1">
                    <select
                      class="tl-input h-6 rounded px-1 text-[11px] text-text-sub"
                      title="选择常用分辨率"
                      @change="onRdpResolutionPick"
                    >
                      <option value="">分辨率预置…</option>
                      <option v-for="r in RDP_RESOLUTION_PRESETS" :key="r" :value="r">{{ r }}</option>
                    </select>
                    <input
                      v-model.number="form.rdp.desktopWidth"
                      type="number"
                      min="200"
                      max="8192"
                      class="tl-input h-6 w-[64px] px-1 text-[11px] text-text-main"
                      title="宽度 200–8192"
                    />
                    <span class="text-[10px] text-text-dim">×</span>
                    <input
                      v-model.number="form.rdp.desktopHeight"
                      type="number"
                      min="200"
                      max="8192"
                      class="tl-input h-6 w-[64px] px-1 text-[11px] text-text-main"
                      title="高度 200–8192"
                    />
                    <span class="text-[10px] text-text-dim">(200–8192)</span>
                  </template>
                </div>
                <div class="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-text-sub">
                  <label class="flex items-center gap-1">
                    <input v-model="form.rdp.useMultimon" type="checkbox" class="accent-primary"/>多显示器
                  </label>
                  <label class="flex items-center gap-1">色深
                    <select v-model.number="form.rdp.sessionBpp" class="tl-input h-6 rounded px-1 text-[11px] text-text-sub">
                      <option v-for="b in RDP_BPP_OPTIONS" :key="b.value" :value="b.value">{{ b.label }}</option>
                    </select>
                  </label>
                  <label class="flex items-center gap-1">
                    <input v-model="form.rdp.smartSizing" type="checkbox" class="accent-primary"/>智能缩放
                  </label>
                  <label class="flex items-center gap-1">
                    <input v-model="form.rdp.dynamicResolution" type="checkbox" class="accent-primary"/>动态分辨率
                  </label>
                </div>
              </PropSwitchRow>

              <!-- 本地资源 -->
              <PropSwitchRow
                :enabled="enabled('rdpResources')"
                label="本地资源"
                hint="取消勾选=剪贴板开 · 无打印机/驱动器映射 · 音频本机播放 · 关闭音频录制。"
                @update:enabled="(v) => toggleProp('rdpResources', v)"
              >
                <div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-text-sub">
                  <label class="flex items-center gap-1">
                    <input v-model="form.rdp.redirectClipboard" type="checkbox" class="accent-primary"/>剪贴板重定向
                  </label>
                  <label class="flex items-center gap-1">
                    <input v-model="form.rdp.redirectPrinters" type="checkbox" class="accent-primary"/>打印机重定向
                  </label>
                  <label class="flex items-center gap-1">音频
                    <select v-model.number="form.rdp.audioMode" class="tl-input h-6 rounded px-1 text-[11px] text-text-sub">
                      <option v-for="a in RDP_AUDIO_MODES" :key="a.value" :value="a.value">{{ a.label }}</option>
                    </select>
                  </label>
                  <label class="flex items-center gap-1">
                    <input
                      v-model="form.rdp.audioCaptureMode"
                      type="checkbox"
                      class="accent-primary"
                      :true-value="1"
                      :false-value="0"
                    />音频录制
                  </label>
                  <label class="flex items-center gap-1">驱动器映射
                    <input
                      v-model.trim="form.rdp.driveStoreDirect"
                      class="tl-input h-6 w-[110px] px-1 text-[11px] text-text-main"
                      placeholder="* 或 C:;D:"
                      title="留空不映射; * 映射全部; 多个盘符用分号分隔, 如 C:;D:"
                    />
                  </label>
                </div>
              </PropSwitchRow>

              <!-- 体验 -->
              <PropSwitchRow
                :enabled="enabled('rdpExperience')"
                label="体验"
                hint="取消勾选=恢复默认体验项(自动重连开 · 禁用壁纸/拖动显示/菜单动画 · 字体平滑/桌面合成开)。"
                @update:enabled="(v) => toggleProp('rdpExperience', v)"
              >
                <div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-text-sub">
                  <label class="flex items-center gap-1">
                    <input v-model="form.rdp.disableWallpaper" type="checkbox" class="accent-primary"/>禁用桌面背景
                  </label>
                  <label class="flex items-center gap-1">
                    <input v-model="form.rdp.allowFontSmoothing" type="checkbox" class="accent-primary"/>字体平滑
                  </label>
                  <label class="flex items-center gap-1">
                    <input v-model="form.rdp.allowDesktopComp" type="checkbox" class="accent-primary"/>桌面合成
                  </label>
                  <label class="flex items-center gap-1">
                    <input v-model="form.rdp.disableWindowDrag" type="checkbox" class="accent-primary"/>拖动时隐藏内容
                  </label>
                  <label class="flex items-center gap-1">
                    <input v-model="form.rdp.disableMenuAnims" type="checkbox" class="accent-primary"/>禁用菜单动画
                  </label>
                  <label class="flex items-center gap-1">
                    <input v-model="form.rdp.disableThemes" type="checkbox" class="accent-primary"/>禁用主题
                  </label>
                  <label class="flex items-center gap-1">
                    <input v-model="form.rdp.autoReconnection" type="checkbox" class="accent-primary"/>自动重连
                  </label>
                  <label class="flex items-center gap-1">
                    <input v-model="form.rdp.bitmapCachePersist" type="checkbox" class="accent-primary"/>持久位图缓存
                  </label>
                </div>
              </PropSwitchRow>

              <!-- RD 网关 -->
              <PropSwitchRow
                :enabled="enabled('rdpGateway')"
                label="RD 网关"
                hint="取消勾选=不使用 RD 网关(直连)。"
                @update:enabled="(v) => toggleProp('rdpGateway', v)"
              >
                <div class="flex flex-wrap items-center gap-2">
                  <n-input
                    v-model:value="form.rdp.gatewayHostname"
                    size="small"
                    placeholder="网关主机(选择非直连时必填)"
                    class="min-w-0 flex-1"
                  />
                  <select v-model.number="form.rdp.gatewayUsage" class="tl-input h-6 rounded px-1 text-[11px] text-text-sub">
                    <option v-for="g in RDP_GATEWAY_USAGES" :key="g.value" :value="g.value">{{ g.label }}</option>
                  </select>
                </div>
                <div v-if="form.rdp.gatewayUsage !== 0" class="mt-1 flex flex-wrap items-center gap-2">
                  <select v-model.number="form.rdp.gatewayCredSource" class="tl-input h-6 rounded px-1 text-[11px] text-text-sub">
                    <option v-for="g in RDP_GATEWAY_CREDS" :key="g.value" :value="g.value">{{ g.label }}</option>
                  </select>
                  <template v-if="form.rdp.gatewayCredSource === 1">
                    <n-input v-model:value="form.rdp.gatewayUsername" size="small" placeholder="网关用户名" class="w-[140px]"/>
                    <n-input
                      v-model:value="form.rdp.gatewayPassword"
                      type="password"
                      show-password-on="click"
                      size="small"
                      placeholder="网关密码"
                      class="w-[140px]"
                    />
                  </template>
                </div>
              </PropSwitchRow>

              <!-- 高级 -->
              <PropSwitchRow
                :enabled="enabled('rdpAdvanced')"
                label="高级"
                hint="取消勾选=关闭管理会话 · 高校验级别0 · 开启 NLA/CredSSP · 无备用 Shell。"
                @update:enabled="(v) => toggleProp('rdpAdvanced', v)"
              >
                <div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-text-sub">
                  <label class="flex items-center gap-1">
                    <input v-model="form.rdp.administrativeSession" type="checkbox" class="accent-primary"/>管理会话
                  </label>
                  <label class="flex items-center gap-1">
                    <input v-model="form.rdp.enableCredssp" type="checkbox" class="accent-primary"/>NLA / CredSSP
                  </label>
                  <label class="flex items-center gap-1">身份验证级别
                    <select v-model.number="form.rdp.authLevel" class="tl-input h-6 rounded px-1 text-[11px] text-text-sub">
                      <option v-for="a in RDP_AUTH_LEVELS" :key="a.value" :value="a.value">{{ a.label }}</option>
                    </select>
                  </label>
                </div>
                <div class="mt-1 flex flex-wrap items-center gap-2">
                  <n-input v-model:value="form.rdp.alternateShell" size="small" placeholder="备用 Shell(可留空, 如 C:\cmd.exe)" class="w-[220px]"/>
                  <n-input v-model:value="form.rdp.shellWorkingDir" size="small" placeholder="Shell 工作目录(可留空)" class="w-[220px]"/>
                </div>
              </PropSwitchRow>
            </div>
          </template>

          <!-- VNC(RFB) 参数: 认证、显示/会话、剪贴板与画质, 整体写 extra["vnc"] -->
          <template v-else-if="isVnc">
            <div class="grid grid-cols-2 gap-2.5">
              <label class="min-w-0">
                <span class="text-text-dim">认证方式</span>
                <n-select v-model:value="form.vnc.authMode" :options="VNC_AUTH_MODES" size="small"/>
              </label>
              <div class="min-w-0">
                <span class="text-text-dim">密码凭据</span>
                <div class="flex items-center gap-1.5">
                  <n-radio-group v-model:value="form.credentialSource" size="small">
                    <n-radio-button value="manual">手动</n-radio-button>
                    <n-radio-button value="global">全局密码</n-radio-button>
                  </n-radio-group>
                  <n-input
                    v-if="form.credentialSource === 'manual'"
                    v-model:value="form.password"
                    class="min-w-0 flex-1"
                    type="password"
                    show-password-on="click"
                    size="small"
                    placeholder="留空表示空密码"
                  />
                  <n-select
                    v-else
                    v-model:value="form.passwordCredentialId"
                    :options="passwordOptions"
                    size="small"
                    clearable
                    placeholder="选择密码凭据"
                    class="min-w-0 flex-1"
                  />
                </div>
              </div>
            </div>
            <div class="text-[10px] text-text-dim">
              VNC 密码仅前 8 位有效; 密码沿用会话密码字段(主密码加密存储), 全局凭据不保存明文到会话。
              <span v-if="hasPasswordGlobalDefault"> 未选择时使用全局设置中的默认密码凭据。</span>
            </div>

            <div class="grid grid-cols-2 gap-2.5">
              <label class="min-w-0">
                <span class="text-text-dim">缩放</span>
                <n-select v-model:value="form.vnc.scaleMode" :options="VNC_SCALE_MODES" size="small"/>
              </label>
              <label v-if="form.vnc.scaleMode === 'custom'" class="min-w-0">
                <span class="text-text-dim">缩放比例(%)</span>
                <input
                  v-model.number="form.vnc.customScale"
                  type="number"
                  min="25"
                  max="400"
                  step="5"
                  class="tl-input h-7 w-full px-2 text-[12px] text-text-main placeholder:text-text-dim"
                  placeholder="25-400"
                />
              </label>
              <label class="min-w-0">
                <span class="text-text-dim">颜色深度</span>
                <n-select v-model:value="form.vnc.colorDepth" :options="VNC_COLOR_DEPTHS" size="small"/>
              </label>
              <label class="min-w-0">
                <span class="text-text-dim">Tight 画质</span>
                <n-select v-model:value="form.vnc.quality" :options="levelOptions(9)" size="small"/>
              </label>
              <label class="min-w-0">
                <span class="text-text-dim">压缩等级</span>
                <n-select v-model:value="form.vnc.compression" :options="levelOptions(9)" size="small"/>
              </label>
            </div>
            <div class="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-[11px] text-text-sub">
              <label class="flex items-center gap-1">
                <input v-model="form.vnc.shared" type="checkbox" class="accent-primary"/>共享会话
              </label>
              <label class="flex items-center gap-1">
                <input v-model="form.vnc.readOnly" type="checkbox" class="accent-primary"/>只读模式
              </label>
              <label class="flex items-center gap-1">
                <input v-model="form.vnc.clipboardSync" type="checkbox" class="accent-primary"/>剪贴板自动同步
              </label>
            </div>
            <div class="text-[10px] leading-relaxed text-text-dim">
              内置 RFB 客户端(一期): 支持 RFB 3.3/3.7/3.8、无认证与 VNC 密码(DES)、Tight/ZRLE/Hextile/Raw/CopyRect 编码;
              不支持 TLS/VeNCrypt 与跳板隧道。关闭「共享会话」为独占连接, 会踢掉其它已连接的客户端。
            </div>
          </template>
        </template>

        <SessionAdvancedPanel v-if="(form.protocol === 'ssh' || form.protocol === 'sftp') && !props.quick" :form="form"/>

        <!-- 串口参数: 仅串口协议显示, 避免 Telnet 等协议误显示串口选项 -->
        <template v-else-if="isSerial">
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
      <div class="flex items-center justify-end gap-2">
        <n-button
          v-if="canTest"
          size="small"
          class="mr-auto"
          :loading="testing"
          :disabled="testing"
          @click="onTest"
        >
          <template #icon><PlugZap :size="12"/></template>
          测试连接
        </n-button>
        <n-button size="small" @click="requestClose">取消</n-button>
        <n-button v-if="props.quick" size="small" type="primary" @click="onQuickConnect">连接</n-button>
        <n-button v-else size="small" type="primary" @click="onSave">保存</n-button>
      </div>
    </template>
  </ModalFrame>

  <!-- 连接测试报告(可拖动, 逐步诊断) -->
  <ModalFrame v-model:show="testOpen" title="连接测试" :width="560" max-height="70vh">
    <div class="flex flex-col gap-1.5">
      <div v-if="!testReport" class="py-6 text-center text-xs text-text-dim">正在测试…</div>
      <div
        v-for="(step, i) in testReport?.steps || []"
        :key="i"
        class="flex items-start gap-2 rounded border border-line/50 bg-raised/30 px-2 py-1.5"
      >
        <component
          :is="step.ok ? CircleCheck : CircleX"
          :size="13"
          class="mt-0.5 shrink-0"
          :class="step.ok ? 'text-success' : 'text-danger'"
        />
        <div class="min-w-0 flex-1">
          <div class="flex items-center gap-2 text-[12px] text-text-main">
            <span class="min-w-0 truncate">{{ step.name }}</span>
            <span class="ml-auto shrink-0 text-[10px] text-text-dim">{{ step.durationMs }}ms</span>
          </div>
          <div v-if="step.detail" class="mt-0.5 break-all text-[11px] leading-4 text-text-sub select-text">
            {{ step.detail }}
          </div>
        </div>
      </div>
      <div v-if="testReport && !testReport.ok" class="mt-1 text-[11px] text-text-dim">
        失败步骤已在上面标红; 可复制报告后排查网络、认证或跳板配置。
      </div>
    </div>
    <template #footer>
      <n-button size="small" :disabled="!testReport" @click="copyTestReport">
        <template #icon><Copy :size="12"/></template>
        复制报告
      </n-button>
      <n-button size="small" type="primary" @click="testOpen = false">关闭</n-button>
    </template>
  </ModalFrame>
</template>
