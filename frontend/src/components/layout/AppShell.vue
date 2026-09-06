<script lang="ts" setup>
import {onMounted, reactive, ref} from 'vue'
import TitleBar from './TitleBar.vue'
import MenuBar from './MenuBar.vue'
import FavoriteToolbar from './FavoriteToolbar.vue'
import SidePanel from './SidePanel.vue'
import StatusBar from './StatusBar.vue'
import QuickConnectBar from './QuickConnectBar.vue'
import WelcomeView from '@/views/WelcomeView.vue'
import TabArea from '@/components/tab/TabArea.vue'
import BatchExecuteDialog from '@/components/tab/BatchExecuteDialog.vue'
import SessionEditDialog from '@/components/session/SessionEditDialog.vue'
import TransferDrawer from '@/components/transfer/TransferDrawer.vue'
import TunnelManagerDialog from '@/components/tunnel/TunnelManagerDialog.vue'
import NetToolsDialog from '@/components/net/NetToolsDialog.vue'
import MonitorDialog from '@/components/monitor/MonitorDialog.vue'
import {useUiStore} from '@/stores/ui'
import {useSessionStore} from '@/stores/session'
import {useTabStore} from '@/stores/tab'
import {useTransferStore} from '@/stores/transfer'
import {model} from '../../../wailsjs/go/models'

type Session = model.SessionConfig

const ui = useUiStore()
const session = useSessionStore()
const tabStore = useTabStore()
const transfer = useTransferStore()

const newSessionOpen = ref(false)
const editSession = ref<Session | null>(null)
const batchOpen = ref(false)
const tunnelOpen = ref(false)
const netOpen = ref(false)
const monitorOpen = ref(false)

function openNewSession() {
  editSession.value = null
  newSessionOpen.value = true
}

function onMenuAction(action: string) {
  if (action === 'tools-tunnel') tunnelOpen.value = true
  else if (action === 'tools-network') netOpen.value = true
  else if (action === 'tools-monitor') monitorOpen.value = true
}

onMounted(() => {
  void ui.init()
  void session.loadAll().catch(() => undefined)
  void transfer.init()
})
</script>

<template>
  <!-- 绝对定位三段式: 顶栏 126px(34标题+30菜单+28收藏工具+34快捷) / 中部自适应 / 底部状态栏 26px -->
  <div class="relative h-screen w-screen overflow-hidden bg-canvas text-text-main">
    <!-- 顶部堆叠(标题/菜单/收藏工具栏/快捷) -->
    <div class="absolute inset-x-0 top-0 z-10 h-[126px]">
      <TitleBar/>
      <MenuBar @action="onMenuAction"/>
      <FavoriteToolbar/>
      <QuickConnectBar @new-session="openNewSession" @batch="batchOpen = true"/>
    </div>

    <!-- 中部工作区 -->
    <div class="absolute inset-x-0 bottom-[26px] top-[126px] flex min-h-0">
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

    <BatchExecuteDialog v-model:show="batchOpen"/>
    <TunnelManagerDialog v-model:show="tunnelOpen"/>
    <NetToolsDialog v-model:show="netOpen"/>
    <MonitorDialog v-model:show="monitorOpen"/>

    <SessionEditDialog
      v-model:show="newSessionOpen"
      :session="editSession"
      parent-folder-id=""
      @saved="void session.refreshSessions()"
    />
  </div>
</template>
