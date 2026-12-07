<script lang="ts" setup>
import {onMounted, reactive, ref} from 'vue'
import {useDialog} from 'naive-ui'
import {Quit} from '@/bridge'
import TitleBar from './TitleBar.vue'
import MenuBar from './MenuBar.vue'
import FavoriteToolbar from './FavoriteToolbar.vue'
import SidePanel from './SidePanel.vue'
import StatusBar from './StatusBar.vue'
import WelcomeView from '@/views/WelcomeView.vue'
import TabArea from '@/components/tab/TabArea.vue'
import BatchExecuteDialog from '@/components/tab/BatchExecuteDialog.vue'
import SessionEditDialog from '@/components/session/SessionEditDialog.vue'
import TransferDrawer from '@/components/transfer/TransferDrawer.vue'
import TunnelManagerDialog from '@/components/tunnel/TunnelManagerDialog.vue'
import NetToolsDialog from '@/components/net/NetToolsDialog.vue'
import MonitorDialog from '@/components/monitor/MonitorDialog.vue'
import ServerManagerDialog from '@/components/server/ServerManagerDialog.vue'
import CryptoGate from '@/components/crypto/CryptoGate.vue'
import CryptoSetupDialog from '@/components/crypto/CryptoSetupDialog.vue'
import CredentialManagerDialog from '@/components/credential/CredentialManagerDialog.vue'
import {useUiStore} from '@/stores/ui'
import {useCredentialStore} from '@/stores/credential'
import {useSessionStore} from '@/stores/session'
import {useTabStore} from '@/stores/tab'
import {useTransferStore} from '@/stores/transfer'
import {useCryptoStore} from '@/stores/crypto'
import {CryptoAutoUnlock} from '@/bridge'
import {model} from '../../../wailsjs/go/models'

type Session = model.SessionConfig

const ui = useUiStore()
const session = useSessionStore()
const tabStore = useTabStore()
const transfer = useTransferStore()
const cryptoStore = useCryptoStore()
const credentialStore = useCredentialStore()
const dialog = useDialog()

const credentialOpen = ref(false)
const newSessionOpen = ref(false)
const editSession = ref<Session | null>(null)
const batchOpen = ref(false)
const tunnelOpen = ref(false)
const netOpen = ref(false)
const monitorOpen = ref(false)
const serverOpen = ref(false)
const cryptoSetupOpen = ref(false)

function openNewSession() {
  editSession.value = null
  newSessionOpen.value = true
}

function onMenuAction(action: string) {
  if (action === 'tools-tunnel') tunnelOpen.value = true
  else if (action === 'tools-network') netOpen.value = true
  else if (action === 'tools-monitor') monitorOpen.value = true
  else if (action === 'tools-server') serverOpen.value = true
  else if (action === 'tools-credential') credentialOpen.value = true
  else if (action === 'crypto-lock') void cryptoStore.lock().catch(() => undefined)
  else if (action === 'crypto-setup') cryptoSetupOpen.value = true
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

onMounted(() => {
  void ui.init()
  void session.loadAll().catch(() => undefined)
  void credentialStore.load().catch(() => undefined)
  void transfer.init()
  // 启动时尝试自动解锁(设置过"记住密码"时), 未设置则进入锁屏门
  void CryptoAutoUnlock().catch(() => undefined)
  void cryptoStore.refresh()
})
</script>

<template>
  <!-- 绝对定位三段式: 顶栏 92px(34标题+30菜单+28收藏工具) / 中部自适应 / 底部状态栏 26px -->
  <div class="relative h-screen w-screen overflow-hidden bg-canvas text-text-main">
    <!-- 顶部堆叠(标题/菜单/收藏工具栏) -->
    <div class="absolute inset-x-0 top-0 z-10 h-[92px]">
      <TitleBar/>
      <MenuBar @action="onMenuAction"/>
      <FavoriteToolbar/>
    </div>

    <!-- 中部工作区 -->
    <div class="absolute inset-x-0 bottom-[26px] top-[92px] flex min-h-0">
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
    <TunnelManagerDialog v-model:show="tunnelOpen"/>
    <NetToolsDialog v-model:show="netOpen"/>
    <MonitorDialog v-model:show="monitorOpen"/>
    <ServerManagerDialog v-model:show="serverOpen"/>
    <CredentialManagerDialog v-model:show="credentialOpen"/>

    <SessionEditDialog
      v-model:show="newSessionOpen"
      :session="editSession"
      parent-folder-id=""
      @saved="void session.refreshSessions()"
    />
  </div>
</template>
