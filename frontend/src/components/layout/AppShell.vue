<script lang="ts" setup>
import {onBeforeUnmount, onMounted, ref} from 'vue'
import {useDialog, useMessage} from 'naive-ui'
import {CygwinDetect, ExportAllDataToFile, GitBashDetect, ImportAllDataFromFile, Quit, SaveFolders} from '@/bridge'
import {onMonitorWindowClosed} from '@/bridge'
import TitleBar from './TitleBar.vue'
import MenuBar from './MenuBar.vue'
import FavoriteToolbar from './FavoriteToolbar.vue'
import SidePanel from './SidePanel.vue'
import StatusBar from './StatusBar.vue'
import WelcomeView from '@/views/WelcomeView.vue'
import TabArea from '@/components/tab/TabArea.vue'
import BatchExecuteDialog from '@/components/tab/BatchExecuteDialog.vue'
import MultiExecDialog from '@/components/multi/MultiExecDialog.vue'
import SessionEditDialog from '@/components/session/SessionEditDialog.vue'
import TransferDrawer from '@/components/transfer/TransferDrawer.vue'
import TunnelManagerDialog from '@/components/tunnel/TunnelManagerDialog.vue'
import NetToolsDialog from '@/components/net/NetToolsDialog.vue'
import MonitorDialog from '@/components/monitor/MonitorDialog.vue'
import ServerManagerDialog from '@/components/server/ServerManagerDialog.vue'
import PluginManagerDialog from '@/components/plugin/PluginManagerDialog.vue'
import CryptoGate from '@/components/crypto/CryptoGate.vue'
import CryptoSetupDialog from '@/components/crypto/CryptoSetupDialog.vue'
import CredentialManagerDialog from '@/components/credential/CredentialManagerDialog.vue'
import GlobalSettingsDialog from '@/components/settings/GlobalSettingsDialog.vue'
import KeyManagerDialog from '@/components/settings/KeyManagerDialog.vue'
import HelpDialog from '@/components/settings/HelpDialog.vue'
import DataDirDialog from '@/components/settings/DataDirDialog.vue'
import AboutDialog from '@/components/settings/AboutDialog.vue'
import UpdateDialog from '@/components/settings/UpdateDialog.vue'
import {useUiStore} from '@/stores/ui'
import {useCredentialStore} from '@/stores/credential'
import {useMonitorStore} from '@/stores/monitor'
import {useSessionStore} from '@/stores/session'
import {useTabStore} from '@/stores/tab'
import {useMultiExecStore} from '@/stores/multiExec'
import {useTransferStore} from '@/stores/transfer'
import {useCryptoStore} from '@/stores/crypto'
import {usePluginStore} from '@/stores/plugin'
import {CryptoAutoUnlock} from '@/bridge'
import {reconcileFolderPaths} from '@/utils/tree'
import {promptForInput} from '@/utils/prompt'
import {matchShortcut} from '@/utils/shortcuts'
import {hasOpenModal, isEditingFocus, isTypingFocus} from '@/utils/focusGuard'
import {useTabClose} from '@/composables/useTabClose'
import {createSessionOpener} from '@/utils/sessionOpen'
import {useMultiPaste} from '@/composables/useMultiPaste'
import {useXshellLaunch} from '@/composables/useXshellLaunch'
import {registerTarget} from '@/utils/transient'
import {uid} from '@/utils/uid'
import {model} from '@/bridge/models'

type Session = model.SessionConfig
type Folder = model.SessionFolder

const ui = useUiStore()
const session = useSessionStore()
const monitorStore = useMonitorStore()
/** 独立监控窗口关闭事件订阅的取消函数 */
let offMonitorWindowClosed: (() => void) | null = null
const tabStore = useTabStore()
const multi = useMultiExecStore()
const {pasteToGroup: pasteToMultiGroup} = useMultiPaste()
const transfer = useTransferStore()
const cryptoStore = useCryptoStore()
const pluginStore = usePluginStore()
const credentialStore = useCredentialStore()
const dialog = useDialog()
const message = useMessage()
const {closeTab: closeTabWithConfirm} = useTabClose()
const sessionOpener = createSessionOpener(message)

// .xsh 临时会话支持(兼容 xshell.exe xxx.xsh 调用): 挂载时取走待处理队列并监听后续推送。
useXshellLaunch()

const credentialOpen = ref(false)
const newSessionOpen = ref(false)
const quickOpen = ref(false)
const editSession = ref<Session | null>(null)
const batchOpen = ref(false)
const multiDialogOpen = ref(false)
const tunnelOpen = ref(false)
const netOpen = ref(false)
const monitorOpen = ref(false)
const serverOpen = ref(false)
const cryptoSetupOpen = ref(false)
const settingsOpen = ref(false)
const settingsTab = ref<'ssh' | 'terminal' | 'monitor'>('ssh')
const keysOpen = ref(false)
const dataDirOpen = ref(false)
const aboutOpen = ref(false)
const updateOpen = ref(false)
const helpOpen = ref(false)

function openNewSession() {
  editSession.value = null
  newSessionOpen.value = true
}

/** 新建会话保存后自动打开连接(弹窗内已完成 refreshSessions, 这里直接按新会话 id 打开)。 */
function onNewSessionSaved(s: Session) {
  const id = s?.id || editSession.value?.id
  if (id) void sessionOpener.openSession(id)
}

/** 打开本地终端标签(cmd / PowerShell / WSL / Git Bash / Cygwin)。 */
async function openLocal(shell: 'cmd' | 'powershell' | 'wsl' | 'gitbash' | 'cygwin') {
  if (shell === 'cygwin') {
    try {
      const info = await CygwinDetect()
      if (!info?.found || !info.bash) {
        message.warning('未检测到 Cygwin/MSYS2 安装, 请先安装或设置 CYGWIN_ROOT')
        return
      }
      tabStore.openTab({kind: 'local', title: '本地终端 · Cygwin', sessionId: uid(), shell: info.bash})
    } catch (e) {
      message.error(String(e))
    }
    return
  }
  if (shell === 'gitbash') {
    try {
      const info = await GitBashDetect()
      if (!info?.found || !info.path) {
        message.warning('未检测到 Git Bash 安装, 请先安装 Git for Windows 或设置 GIT_BASH 环境变量')
        return
      }
      tabStore.openTab({kind: 'local', title: '本地终端 · Git Bash', sessionId: uid(), shell: 'gitbash'})
    } catch (e) {
      message.error(String(e))
    }
    return
  }
  const titleMap = {
    cmd: '本地终端 · cmd',
    powershell: 'PowerShell',
    wsl: '本地终端 · WSL'
  }
  tabStore.openTab({kind: 'local', title: titleMap[shell], sessionId: uid(), shell})
}

/** 快速连接: 不保存会话, 注册临时目标后直接打开终端标签。 */
function onQuickConnect(s: Session) {
  registerTarget(s.id, {
    protocol: s.protocol,
    host: s.host,
    port: s.port,
    username: s.username,
    password: s.password,
    authMethod: s.authMethod,
    privateKey: s.privateKey,
    passphrase: s.passphrase,
    passwordCredentialId: s.passwordCredentialId,
    privateKeyCredentialId: s.privateKeyCredentialId,
    accounts: s.accounts
  })
  tabStore.openTab({
    kind: 'session',
    sessionId: s.id,
    title: s.name,
    protocol: s.protocol,
    color: '#3D8BFF'
  })
}

/** 在根目录新建会话文件夹并修正 folderPath。 */
async function newSessionFolder() {
  const name = await promptForInput({title: '新建文件夹', placeholder: '文件夹名称'})
  if (!name) return
  const maxOrder = (session.folders as Folder[])
    .filter((f) => !f.parentFolderId)
    .reduce((m, f) => Math.max(m, f.sortOrder || 0), -1)
  const f = {
    id: uid(), name, parentFolderId: undefined, folderPath: '', sortOrder: maxOrder + 1
  } as Folder
  const reconciled = reconcileFolderPaths([...session.folders, f] as Folder[])
  try {
    await SaveFolders(reconciled)
    await session.refreshFolders()
    message.success('文件夹已创建')
  } catch (e) {
    message.error(String(e))
  }
}

async function exportAll() {
  const path = await ExportAllDataToFile()
  if (path) message.success(`已导出到 ${path}`)
  else message.info('已取消导出')
}

/** 导入全部数据: 会整体覆盖会话/文件夹/设置, 先二次确认再选文件。 */
async function importAll() {
  dialog.warning({
    title: '导入确认',
    content: '导入会用文件内容整体覆盖当前会话、文件夹与全局设置(凭据库不受影响, 已打开的连接不会被断开)。此操作不可撤销, 建议先导出备份。确定继续?',
    positiveText: '选择文件并导入',
    negativeText: '取消',
    onPositiveClick: () => {
      void doImport()
    }
  })
}

async function doImport() {
  const path = await ImportAllDataFromFile()
  if (!path) {
    message.info('已取消导入')
    return
  }
  try {
    // 导入包含 settings: 同步刷新界面设置与凭据列表, 避免仍显示旧配置
    await session.loadAll()
    await ui.init()
    await credentialStore.load()
    message.success(`已导入 ${path}`)
  } catch (e) {
    message.error('导入后刷新数据失败: ' + String(e))
  }
}

/** 宏管理: 切到左侧宏分类并展开面板。 */
function openMacroManage() {
  ui.setLeftTab('macro')
  if (ui.leftCollapsed) ui.toggleLeft()
}

function openSettings(tab: 'ssh' | 'terminal' | 'monitor') {
  settingsTab.value = tab
  settingsOpen.value = true
}

/** 数据目录迁移后重新加载各 store, 避免界面仍显示旧目录数据。 */
function onDataDirChanged() {
  void ui.init()
  void session.loadAll().catch(() => undefined)
  void credentialStore.load().catch(() => undefined)
  void transfer.init()
}

/** 关闭当前标签: 走统一入口, 有活动连接时二次确认, 避免误断会话。 */
function closeActiveTab() {
  if (multi.active) {
    message.info('当前处于批量执行模式, 请先退出批量执行模式再关闭标签')
    return
  }
  const key = tabStore.activeKey
  if (!key) return message.info('当前没有打开的标签')
  closeTabWithConfirm(key)
}

function openMultiExecDialog() {
  if (multi.active) {
    message.info('已在批量执行模式, 请先退出批量执行模式再重新选择窗口')
    return
  }
  multiDialogOpen.value = true
}

function onMenuAction(action: string) {
  if (action === 'terminal-new-ssh') openNewSession()
  else if (action === 'terminal-batch') batchOpen.value = true
  else if (action === 'terminal-multiexec') openMultiExecDialog()
  else if (action === 'terminal-close-tab') closeActiveTab()
  else if (action.startsWith('local-')) {
    void openLocal(action.slice('local-'.length) as 'cmd' | 'powershell' | 'wsl' | 'gitbash' | 'cygwin')
  } else if (action === 'session-new') openNewSession()
  else if (action === 'session-new-folder') void newSessionFolder()
  else if (action === 'session-import') void importAll()
  else if (action === 'session-export') void exportAll()
  else if (action === 'session-quick') quickOpen.value = true
  else if (action === 'tools-tunnel') tunnelOpen.value = true
  else if (action === 'tools-network') netOpen.value = true
  else if (action === 'tools-monitor') monitorOpen.value = true
  else if (action === 'tools-server') serverOpen.value = true
  else if (action === 'tools-macro') openMacroManage()
  else if (action === 'tools-plugin') pluginStore.openManager()
  else if (action === 'tools-credential') credentialOpen.value = true
  else if (action === 'view-font') openSettings('terminal')
  else if (action === 'view-toggle-left') ui.toggleLeft()
  else if (action === 'settings-global') openSettings('ssh')
  else if (action === 'settings-keys') keysOpen.value = true
  else if (action === 'settings-datadir') dataDirOpen.value = true
  else if (action === 'crypto-lock') void cryptoStore.lock().catch(() => undefined)
  else if (action === 'crypto-setup') cryptoSetupOpen.value = true
  else if (action === 'help-about') aboutOpen.value = true
  else if (action === 'help-guide') helpOpen.value = true
  else if (action === 'help-update') updateOpen.value = true
  else if (action === 'app-quit') requestQuit()
}

function requestQuit() {
  const count = tabStore.tabs.length
  if (count === 0) {
    void Quit()
    return
  }
  dialog.warning({
    title: '退出确认',
    content: `当前有 ${count} 个活动会话标签, 退出将断开全部连接。确定退出?`,
    positiveText: '退出',
    negativeText: '取消',
    onPositiveClick: () => void Quit()
  })
}

/* ---- 全局快捷键: 与菜单栏标注同源(utils/shortcuts), 避免文案与行为不一致 ---- */

function onGlobalKey(ev: KeyboardEvent) {
  // 已被终端/子组件消费(如 xterm 已 preventDefault)或正在输入法组合时不介入。
  if (ev.defaultPrevented || ev.isComposing || ev.repeat) return
  const action = matchShortcut(ev)
  if (!action) return
  // Alt+F4 属于窗口级动作: 终端内也拦截, 走应用内退出确认而非直接关窗。
  if (action === 'app-quit') {
    ev.preventDefault()
    requestQuit()
    return
  }
  // 多窗口批量执行: 多重粘贴在多窗口模式下即使焦点在终端内也要响应; 输入框/弹窗内除外。
  if (action === 'terminal-multi-paste') {
    if (!multi.active || hasOpenModal()) return
    const inXterm = ev.target instanceof Element && ev.target.closest('.xterm') !== null
    if (!inXterm && isTypingFocus(ev.target)) return
    ev.preventDefault()
    void pasteToMultiGroup()
    return
  }
  // 多窗口模式下标签栏已隐藏, 拦截关闭标签快捷键避免误关隐藏标签。
  if (multi.active && action === 'terminal-close-tab') {
    ev.preventDefault()
    message.info('当前处于批量执行模式, 请先退出批量执行模式再关闭标签')
    return
  }
  if (isEditingFocus(ev.target) || hasOpenModal()) return
  ev.preventDefault()
  onMenuAction(action)
}

onMounted(() => {
  window.addEventListener('keydown', onGlobalKey)
  // 独立监控窗口关闭(按钮或标题栏 X)后清理主窗口该连接的监控状态, 避免按钮残留「监控中」
  offMonitorWindowClosed = onMonitorWindowClosed((p) => {
    if (p?.connId) monitorStore.stopMonitor(p.connId)
  })
  void ui.init()
  void session.loadAll().catch(() => undefined)
  void credentialStore.load().catch(() => undefined)
  void transfer.init()
  // 启动时尝试自动解锁(设置过"记住密码"时), 未设置则进入锁屏门;
  // 解锁完成后重载会话/凭据, 避免锁定期加载到密文或空值。
  void CryptoAutoUnlock()
    .catch(() => undefined)
    .finally(() => {
      void cryptoStore.refresh()
      void session.loadAll().catch(() => undefined)
      void credentialStore.load().catch(() => undefined)
    })
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onGlobalKey)
  offMonitorWindowClosed?.()
  offMonitorWindowClosed = null
})
</script>

<template>
  <!-- 绝对定位三段式: 顶栏 92px(34标题+30菜单+28收藏工具) / 中部自适应 / 底部状态栏 26px -->
  <div class="relative h-screen w-screen overflow-hidden bg-canvas text-text-main">
    <!-- 顶部堆叠(标题/菜单/收藏工具栏) -->
    <div class="absolute inset-x-0 top-0 z-10 h-[92px]">
      <TitleBar/>
      <MenuBar @action="onMenuAction"/>
      <FavoriteToolbar @action="onMenuAction"/>
    </div>

    <!-- 中部工作区: z-0 + isolate 建立独立层叠上下文, 工作区内的断开遮罩(z-30)不会盖住顶栏菜单(z-10 内的 z-900) -->
    <div class="absolute inset-x-0 bottom-[26px] top-[92px] z-0 isolate flex min-h-0">
      <SidePanel/>
      <main class="flex min-w-0 flex-1 flex-col overflow-hidden">
        <div class="min-h-0 flex-1">
          <TabArea v-if="tabStore.tabs.length" class="h-full"/>
          <WelcomeView v-else class="h-full"/>
        </div>
      </main>
    </div>

    <!-- 底部状态栏 -->
    <div class="absolute inset-x-0 bottom-0 z-10 h-[26px]">
      <StatusBar/>
    </div>

    <CryptoGate/>
    <CryptoSetupDialog v-model:show="cryptoSetupOpen"/>
    <BatchExecuteDialog v-model:show="batchOpen"/>
    <MultiExecDialog v-model:show="multiDialogOpen"/>
    <TunnelManagerDialog v-model:show="tunnelOpen"/>
    <NetToolsDialog v-model:show="netOpen"/>
    <MonitorDialog v-model:show="monitorOpen"/>
    <ServerManagerDialog v-model:show="serverOpen"/>
    <PluginManagerDialog v-model:show="pluginStore.managerOpen"/>
    <CredentialManagerDialog v-model:show="credentialOpen"/>
    <GlobalSettingsDialog v-model:show="settingsOpen" :initial-tab="settingsTab"/>
    <KeyManagerDialog v-model:show="keysOpen"/>
    <DataDirDialog v-model:show="dataDirOpen" @changed="onDataDirChanged"/>
    <AboutDialog v-model:show="aboutOpen"/>
    <UpdateDialog v-model:show="updateOpen"/>
    <HelpDialog v-model:show="helpOpen"/>

    <SessionEditDialog
      v-model:show="newSessionOpen"
      :session="editSession"
      parent-folder-id=""
      @saved="onNewSessionSaved"
    />
    <SessionEditDialog
      v-model:show="quickOpen"
      :session="null"
      quick
      @connect="onQuickConnect"
    />
  </div>
</template>
