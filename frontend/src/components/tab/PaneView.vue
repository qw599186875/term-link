<script lang="ts" setup>
import {computed} from 'vue'
import TerminalView from '@/components/terminal/TerminalView.vue'
import SftpSessionView from '@/components/sftp/SftpSessionView.vue'
import FtpView from '@/components/ftp/FtpView.vue'
import RdpView from '@/components/rdp/RdpView.vue'
import VncView from '@/components/vnc/VncView.vue'
import ExternalEditPane from '@/components/editor/ExternalEditPane.vue'
import ExternalPaneView from '@/components/tab/ExternalPaneView.vue'
import PluginPanelView from '@/components/plugin/PluginPanelView.vue'
import DatabaseWorkbench from '@/components/data/DatabaseWorkbench.vue'
import NosqlWorkbench from '@/components/data/NosqlWorkbench.vue'
import MqWorkbench from '@/components/data/MqWorkbench.vue'
import {dataFamilyOf} from '@/utils/dataProtocols'
import type {TabPane} from '@/stores/tab'

const props = defineProps<{pane: TabPane; active: boolean; hideSidePanel?: boolean}>()

/** 窗格视图类型: term=终端族 | sftp/ftp/rdp/vnc=专有视图 | editor=远程编辑器 | data=数据库工作台 | nosql=NoSQL工作台 | mq=消息队列工作台 | ext=外部/待接入 */
const view = computed<'term' | 'sftp' | 'ftp' | 'rdp' | 'vnc' | 'editor' | 'data' | 'nosql' | 'mq' | 'plugin' | 'ext'>(() => {
  const p = props.pane
  if (p.kind === 'editor') return 'editor'
  if (p.kind === 'plugin') return 'plugin'
  if (p.kind === 'sftp') return 'sftp'
  if (p.kind === 'local') return 'term'
  if (p.kind === 'session') {
    const pr = p.protocol || ''
    if (pr === 'ssh' || pr === 'telnet' || pr === 'serial') return 'term'
    if (pr === 'ftp') return 'ftp'
    if (pr === 'rdp') return 'rdp'
    if (pr === 'vnc') return 'vnc'
    if (dataFamilyOf(pr) === 'sql') return 'data'
    if (dataFamilyOf(pr) === 'nosql') return 'nosql'
    if (dataFamilyOf(pr) === 'mq') return 'mq'
    return 'ext' // mosh/…
  }
  return 'ext'
})
</script>

<template>
  <TerminalView v-if="view === 'term'" :pane="pane" :active="active" :hide-side-panel="props.hideSidePanel"/>
  <SftpSessionView v-else-if="view === 'sftp'" :pane="pane"/>
  <ExternalEditPane v-else-if="view === 'editor'" :pane="pane"/>
  <FtpView v-else-if="view === 'ftp'" :pane="pane"/>
  <RdpView v-else-if="view === 'rdp'" :pane="pane"/>
  <VncView v-else-if="view === 'vnc'" :pane="pane" :active="active"/>
  <DatabaseWorkbench v-else-if="view === 'data'" :pane="pane" :active="active"/>
  <NosqlWorkbench v-else-if="view === 'nosql'" :pane="pane" :active="active"/>
  <MqWorkbench v-else-if="view === 'mq'" :pane="pane" :active="active"/>
  <PluginPanelView
    v-else-if="view === 'plugin' && pane.pluginId && pane.panelId"
    :plugin-id="pane.pluginId"
    :panel-id="pane.panelId"
  />
  <ExternalPaneView v-else :pane="pane"/>
</template>
