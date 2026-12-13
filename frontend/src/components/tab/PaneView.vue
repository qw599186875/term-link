<script lang="ts" setup>
import {computed} from 'vue'
import TerminalView from '@/components/terminal/TerminalView.vue'
import SftpPanel from '@/components/sftp/SftpPanel.vue'
import FtpView from '@/components/ftp/FtpView.vue'
import RdpView from '@/components/rdp/RdpView.vue'
import RemoteEditorPane from '@/components/editor/RemoteEditorPane.vue'
import ExternalEditPane from '@/components/editor/ExternalEditPane.vue'
import ExternalPaneView from '@/components/tab/ExternalPaneView.vue'
import type {TabPane} from '@/stores/tab'

const props = defineProps<{pane: TabPane; active: boolean}>()

/** 窗格视图类型: term=终端族 | sftp/ftp/rdp=专有视图 | editor=远程编辑器 | ext=外部/待接入 */
const view = computed<'term' | 'sftp' | 'ftp' | 'rdp' | 'editor' | 'ext'>(() => {
  const p = props.pane
  if (p.kind === 'editor') return 'editor'
  if (p.kind === 'sftp') return 'sftp'
  if (p.kind === 'local') return 'term'
  if (p.kind === 'session') {
    const pr = p.protocol || ''
    if (pr === 'ssh' || pr === 'telnet' || pr === 'serial') return 'term'
    if (pr === 'ftp') return 'ftp'
    if (pr === 'rdp') return 'rdp'
    return 'ext' // vnc/sftp/mosh/…
  }
  return 'ext'
})
</script>

<template>
  <TerminalView v-if="view === 'term'" :pane="pane" :active="active"/>
  <SftpPanel v-else-if="view === 'sftp'" :session-id="pane.sessionId || ''" :conn-id="pane.connectionId"/>
  <RemoteEditorPane v-else-if="view === 'editor' && pane.editorMode !== 'external'" :pane="pane"/>
  <ExternalEditPane v-else-if="view === 'editor'" :pane="pane"/>
  <FtpView v-else-if="view === 'ftp'" :pane="pane"/>
  <RdpView v-else-if="view === 'rdp'" :pane="pane"/>
  <ExternalPaneView v-else :pane="pane"/>
</template>
