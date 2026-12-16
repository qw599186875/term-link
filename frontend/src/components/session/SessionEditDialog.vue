<script lang="ts" setup>
import {computed, nextTick, reactive, ref, watch} from 'vue'
import {NButton, NInput, NRadioButton, NRadioGroup, NSelect, NSwitch, useDialog} from 'naive-ui'
import {CircleCheck, CircleX, Copy, PlugZap, ShieldCheck} from 'lucide-vue-next'
import {categoryKeyOf, PROTOCOL_CATEGORIES, protocolMeta, protocolsOfCategory} from '@/utils/protocol'
import {useMessage} from 'naive-ui'
import {useSessionStore} from '@/stores/session'
import {useCredentialStore} from '@/stores/credential'
import {useUiStore} from '@/stores/ui'
import SessionAdvancedPanel from './SessionAdvancedPanel.vue'
import SqlConnFields from './config/SqlConnFields.vue'
import NosqlConnFields from './config/NosqlConnFields.vue'
import MqConnFields from './config/MqConnFields.vue'
import PropsEditor from './config/PropsEditor.vue'
import ModalFrame from '@/components/common/ModalFrame.vue'
import TreePickerDialog from '@/components/common/TreePickerDialog.vue'
import {sessionPickerData} from '@/utils/sessionPicker'
import {AddSession, ClipboardSetText, MqTestConnection, NosqlTestConnection, SaveFolders, SaveSessions, SqlTestConnection, SshTestConnection, UpdateSession} from '@/bridge'
import {buildSSHRequest} from '@/utils/sshreq'
import {buildMqConnectDraft, buildNosqlConnectDraft, buildSqlConnectDraft} from '@/utils/datareq'
import {
  buildMqManagedExtra, buildNosqlManagedExtra, buildPropPayload, buildSqlManagedExtra, compactStringMap, dataFamilyOf,
  loadMqFields, loadNosqlFields, loadSqlFields, parsePropRows, preserveUnknownExtra, resetMqFields, resetNosqlFields,
  resetSqlFields, validateMqDraft, validateNosqlDraft, validateSqlDraft, type PropRow
} from '@/utils/dataProtocols'
import {model} from '@/bridge/models'
import {nowISO, uid} from '@/utils/uid'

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
/** 当前认证方式下全局默认凭据是否已配置(用于提示与校验)。 */
const hasGlobalDefault = computed(() => {
  if (form.authMethod === 'password') return Boolean(ui.settings?.sshPasswordCredentialId)
  if (form.authMethod === 'publickey') return Boolean(ui.settings?.sshPrivateKeyCredentialId)
  return false
})

const serialBaud = [110, 300, 600, 1200, 2400, 4800, 9600, 19200, 38400, 57600, 115200, 230400]
const serialParity = ['none', 'odd', 'even'].map((v) => ({label: v, value: v}))
const serialStop = [1, 2].map((v) => ({label: String(v), value: String(v)}))
const serialFlow = ['none', 'hardware', 'software'].map((v) => ({label: v, value: v}))
/** 提权方式: sudo 覆盖终端/监控/SFTP, su 仅终端(无 tty 无法校验结果)。 */
const elevateModes = [
  {label: 'sudo (推荐)', value: 'sudo'},
  {label: 'su (仅终端)', value: 'su'}
]

/** 代理/跳板: 树形选择 SSH 会话(排除当前会话自身)。 */
const proxyPicker = reactive({show: false})
const proxyPickerData = computed(() => sessionPickerData({
  sshOnly: true,
  excludeId: props.session?.id || undefined
}))
const proxyName = computed(() => sessionStore.sessionById(form.proxySessionId)?.name || '')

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
  /** 凭据来源: manual=会话内手动填写, global=选择全局凭据库条目。 */
  credentialSource: 'manual' | 'global'
  loginScripts: model.LoginScriptRef[]
  proxySessionId: string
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
  credentialSource: 'manual',
  loginScripts: [],
  proxySessionId: '',
  sftpInitialDir: '',
  elevateEnabled: false,
  elevateMode: 'sudo',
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
  propRows: []
})

const isSerial = computed(() => form.protocol === 'serial')
const needProxy = computed(() => form.protocol === 'ssh')
const isSQL = computed(() => dataFamilyOf(form.protocol) === 'sql')
const isNosql = computed(() => dataFamilyOf(form.protocol) === 'nosql')
const isMq = computed(() => dataFamilyOf(form.protocol) === 'mq')
const isData = computed(() => isSQL.value || isNosql.value || isMq.value)
const canTest = computed(() => form.protocol === 'ssh' || isData.value)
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
      form.passwordCredentialId = s.passwordCredentialId || ''
      form.privateKeyCredentialId = s.privateKeyCredentialId || ''
      // 已有全局凭据引用时默认进入「全局凭据」, 否则手动填写。
      form.credentialSource = (form.authMethod === 'password'
        ? form.passwordCredentialId
        : form.privateKeyCredentialId) ? 'global' : 'manual'
      form.loginScripts = (s.loginScripts || []).map(
        (x) => new model.LoginScriptRef({id: x.id, type: x.type, refId: x.refId, content: x.content || ''})
      )
      form.proxySessionId = s.proxySessionId || ''
      form.sftpInitialDir = s.sftpInitialDir || ''
      // 提权配置: 旧会话无这些字段时按「未启用」处理, 作用范围默认全部勾选。
      form.elevateEnabled = !!s.elevateEnabled
      form.elevateMode = s.elevateMode === 'su' ? 'su' : 'sudo'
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
      form.keepAliveInterval = 30
      form.passwordCredentialId = ''
      form.privateKeyCredentialId = ''
      form.credentialSource = 'manual'
      form.loginScripts = []
      form.proxySessionId = ''
      form.sftpInitialDir = ''
      form.elevateEnabled = false
      form.elevateMode = 'sudo'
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

/** 切换认证方式时重置凭据来源与另一类凭据 ID, 避免串用密码/私钥。 */
watch(
  () => form.authMethod,
  () => {
    form.credentialSource = 'manual'
    form.passwordCredentialId = ''
    form.privateKeyCredentialId = ''
  },
  {flush: 'sync'}
)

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
}

function buildSession(): Session {
  const now = nowISO()
  const ssh = form.protocol === 'ssh'
  const sql = isSQL.value
  const nosql = isNosql.value
  const mq = isMq.value
  const data = sql || nosql || mq
  const auth = ssh ? form.authMethod : (data ? 'password' : '')
  const useGlobal = form.credentialSource === 'global'
  // 数据库/NoSQL 会话沿用密码/全局凭据逻辑; 其他非 SSH 协议保持原有行为(不保存密码)。
  const passwordEnabled = ssh ? auth === 'password' : data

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

  const base = new model.SessionConfig({
    id: props.session?.id || uid(),
    name: form.name,
    protocol: form.protocol,
    host: isSerial.value ? '' : form.host,
    port: isSerial.value ? 0 : form.port,
    username: form.username,
    authMethod: data ? 'password' : form.authMethod,
    // 凭据按认证方式写入: 密码认证只留密码, 公钥认证只留私钥/口令; 全局凭据时不写明文。
    password: passwordEnabled && !useGlobal ? form.password : '',
    privateKey: ssh && auth === 'publickey' && !useGlobal ? form.privateKey : '',
    passphrase: ssh && auth === 'publickey' && !useGlobal ? form.passphrase : '',
    parentFolderId: props.session?.parentFolderId ?? props.parentFolderId ?? '',
    folderPath: props.session?.folderPath ?? '',
    sortOrder: props.session?.sortOrder ?? 0,
    tagColor: form.tagColor || undefined,
    enableX11: isSerial.value ? false : form.enableX11,
    keepAliveInterval: form.keepAliveInterval,
    keepAliveMode: form.keepAliveMode || undefined,
    keepAliveMethod: form.keepAliveMethod || undefined,
    passwordCredentialId: passwordEnabled && useGlobal ? (form.passwordCredentialId || undefined) : undefined,
    privateKeyCredentialId: ssh && auth === 'publickey' && useGlobal ? (form.privateKeyCredentialId || undefined) : undefined,
    loginScripts: form.protocol === 'ssh'
      ? form.loginScripts
          .filter((x) => x.type === 'inline' ? Boolean((x.content || '').trim()) : Boolean(x.refId))
          .map((x) => new model.LoginScriptRef({
            id: x.id, type: x.type, refId: x.refId, content: x.type === 'inline' ? x.content : ''
          }))
      : undefined,
    proxySessionId: needProxy.value ? form.proxySessionId : '',
    // SFTP 起始目录仅 SSH 会话有效; 留空表示登录用户家目录。
    sftpInitialDir: needProxy.value ? (form.sftpInitialDir.trim() || undefined) : undefined,
    // 提权仅对 SSH 生效; su 只作用于终端, 其余作用范围一律写 false。
    elevateEnabled: needProxy.value && form.elevateEnabled,
    elevateMode: needProxy.value && form.elevateEnabled ? form.elevateMode : undefined,
    elevateUser: needProxy.value && form.elevateEnabled ? (form.elevateUser.trim() || 'root') : undefined,
    elevatePassword: needProxy.value && form.elevateEnabled && !form.elevatePasswordCredentialId
      ? form.elevatePassword
      : '',
    elevatePasswordCredentialId: needProxy.value && form.elevateEnabled
      ? (form.elevatePasswordCredentialId || undefined)
      : undefined,
    elevateTerminal: needProxy.value && form.elevateEnabled ? form.elevateTerminal : false,
    elevateMonitor: needProxy.value && form.elevateEnabled && form.elevateMode === 'sudo' ? form.elevateMonitor : false,
    elevateSftp: needProxy.value && form.elevateEnabled && form.elevateMode === 'sudo' ? form.elevateSftp : false,
    // 快速面板数据不在此弹窗维护, 原样回写避免编辑会话时丢失
    quickFolders: props.session?.quickFolders,
    quickItems: props.session?.quickItems,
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
  if (form.protocol === 'ssh' && form.authMethod === 'publickey' && form.credentialSource === 'manual') {
    if (!form.privateKey.trim()) return '请填写私钥(PEM 文本或路径), 或改用全局私钥'
  }
  if (form.protocol === 'ssh' && form.credentialSource === 'global') {
    const picked = form.authMethod === 'password' ? form.passwordCredentialId : form.privateKeyCredentialId
    // 凭据可能在选择后被删除: 已选但不在列表中时明确提示, 避免保存出无效引用
    if (picked) {
      const opts = form.authMethod === 'password' ? passwordOptions.value : privateKeyOptions.value
      if (!opts.some((o) => o.value === picked)) {
        return '所选的全局凭据已不存在, 请重新选择或删除该引用'
      }
    }
    if (!picked && !hasGlobalDefault.value) {
      return form.authMethod === 'password'
        ? '请选择全局密码凭据(或在全局设置中配置默认密码凭据)'
        : '请选择全局私钥凭据(或在全局设置中配置默认私钥凭据)'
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
  if (!form.name.trim()) form.name = `${form.username || 'user'}@${form.host || ''}`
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
  if (form.protocol !== 'ssh') return message.warning('仅 SSH 与数据库会话支持测试连接')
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
    :width="740"
    max-height="78vh"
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
                class="h-7 w-[92px] rounded border border-line bg-canvas px-2 text-[12px] text-text-main outline-none placeholder:text-text-dim focus:border-primary/50"
              />
            </label>
          </div>
          <div class="flex gap-2.5">
            <label class="flex-1">
              <span class="text-text-dim">用户名</span>
              <n-input v-model:value="form.username" size="small" :placeholder="isSQL ? '数据库用户名' : (isNosql ? '数据库/NoSQL 用户名(可留空)' : (isMq ? 'MQ 用户名/访问密钥(可留空)' : 'root'))"/>
            </label>
            <label v-if="form.protocol === 'ssh'" class="w-[150px]">
              <span class="text-text-dim">认证方式(SSH)</span>
              <n-select v-model:value="form.authMethod" :options="authOptions" size="small"/>
            </label>
            <span v-else-if="!isData" class="w-[150px] self-end pb-1.5 text-xs text-text-dim">连接参数</span>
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
          <template v-else-if="form.protocol === 'ssh'">
            <!-- 密码认证: 手动填写或选择全局密码凭据 -->
            <div v-if="form.authMethod === 'password'" class="space-y-1.5">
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
                placeholder="可留空, 连接时输入"
              />
              <div v-else class="text-[10px] text-text-dim">
                {{ passwordOptions.length ? '密码取自全局凭据库, 不再保存到会话中。' : '凭据库暂无密码凭据, 可在 工具 → 凭据管理 中新增。' }}
                <span v-if="hasGlobalDefault"> 未选择时使用全局设置中的默认密码凭据。</span>
              </div>
            </div>

            <!-- 公钥认证: 手动填写或选择全局私钥凭据 -->
            <div v-else-if="form.authMethod === 'publickey'" class="space-y-1.5">
              <div class="flex items-center gap-2">
                <n-radio-group v-model:value="form.credentialSource" size="small">
                  <n-radio-button value="manual">手动填写</n-radio-button>
                  <n-radio-button value="global">全局私钥</n-radio-button>
                </n-radio-group>
                <n-select
                  v-if="form.credentialSource === 'global'"
                  v-model:value="form.privateKeyCredentialId"
                  :options="privateKeyOptions"
                  size="small"
                  clearable
                  placeholder="选择私钥凭据"
                  class="min-w-0 flex-1"
                />
              </div>
              <div v-if="form.credentialSource === 'manual'" class="flex gap-2.5">
                <label class="flex-[2]">
                  <span class="text-text-dim">私钥</span>
                  <n-input v-model:value="form.privateKey" size="small" placeholder="PEM 内容或文件路径"/>
                </label>
                <label class="flex-1">
                  <span class="text-text-dim">口令</span>
                  <n-input v-model:value="form.passphrase" type="password" size="small" placeholder="可选"/>
                </label>
              </div>
              <div v-else class="text-[10px] text-text-dim">
                {{ privateKeyOptions.length ? '私钥与口令取自全局凭据库, 不再保存到会话中。' : '凭据库暂无私钥凭据, 可在 工具 → 凭据管理 中新增。' }}
                <span v-if="hasGlobalDefault"> 未选择时使用全局设置中的默认私钥凭据。</span>
              </div>
            </div>

            <!-- 键盘交互: 连接时逐项应答, 不保存密码 -->
            <div v-else class="rounded border border-line/60 bg-canvas/40 px-2 py-1.5 text-[10px] text-text-dim">
              键盘交互认证: 连接时由服务器逐项提问, 在终端弹出的认证框中输入答复, 密码不会保存。
            </div>

            <div class="flex gap-2.5">
              <div class="flex-1">
                <span class="text-text-dim">代理/跳板(SSH 会话)</span>
                <div class="flex items-center gap-1">
                  <button
                    type="button"
                    class="h-7 min-w-0 flex-1 truncate rounded border border-line bg-canvas px-2 text-left text-[12px] text-text-main hover:border-primary/50"
                    :title="proxyName || '直连'"
                    @click="proxyPicker.show = true"
                  >{{ proxyName || '直连' }}</button>
                  <button
                    v-if="form.proxySessionId"
                    type="button"
                    class="h-7 w-6 shrink-0 rounded border border-line text-[12px] text-text-dim hover:text-danger"
                    title="清除代理"
                    @click="form.proxySessionId = ''"
                  >✕</button>
                </div>
              </div>
              <label class="flex w-[180px] items-center justify-between px-1 text-text-dim">
                <span>X11 转发</span>
                <n-switch v-model:value="form.enableX11" size="small"/>
              </label>
            </div>

            <!-- SFTP 起始目录: 会话级生效, 留空跟随登录用户家目录 -->
            <div class="flex items-center gap-2">
              <span class="w-[92px] shrink-0 text-text-dim">SFTP 默认路径</span>
              <n-input
                v-model:value="form.sftpInitialDir"
                size="small"
                placeholder="留空=用户家目录, 可填 /var/log 或 ~/logs"
              />
            </div>
            <div class="text-[10px] text-text-dim">
              仅影响本会话的 SFTP 面板起始目录; 支持绝对路径、~/ 或相对家目录的路径, 无效时自动回退家目录。
            </div>

            <TreePickerDialog
              v-model:show="proxyPicker.show"
              title="选择代理/跳板会话"
              :items="proxyPickerData.items"
              :folders="proxyPickerData.folders"
              :initial-selected="form.proxySessionId ? [form.proxySessionId] : []"
              empty-text="没有可用的 SSH 会话"
              @confirm="(ids: string[]) => (form.proxySessionId = ids[0] || '')"
            />

            <!-- 登录后自动提权: sudo 覆盖终端/监控/SFTP, su 仅作用于终端 -->
            <div class="rounded border border-line/60 bg-canvas/40 px-2 py-1.5">
              <div class="flex items-center justify-between">
                <span class="flex items-center gap-1.5 text-[12px] text-text-main">
                  <ShieldCheck :size="13" class="text-primary"/>
                  登录后自动提权
                  <span class="text-[10px] text-text-dim">(切换 root 执行)</span>
                </span>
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
            </div>
          </template>
        </template>

        <SessionAdvancedPanel v-if="form.protocol === 'ssh' && !props.quick" :form="form"/>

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
