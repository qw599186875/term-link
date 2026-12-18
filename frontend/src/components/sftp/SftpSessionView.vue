<script lang="ts" setup>
/**
 * 独立 SFTP 会话外壳: 负责建连/断线重连/失败重试, 成功后渲染 SftpPanel。
 * - 首次连接失败: 原位错误面板显示原因 + 「重试」; 主机密钥未确认时弹统一指纹确认框;
 * - 连接中断: 覆盖断线提示 + 「重连」, SftpPanel 保持挂载(保留当前目录/书签);
 * - 卸载(关闭标签)时释放该独立连接。
 */
import {computed, onBeforeUnmount, onMounted, ref} from 'vue'
import {AlertTriangle, FolderSync, Loader2, RefreshCw} from 'lucide-vue-next'
import SftpPanel from '@/components/sftp/SftpPanel.vue'
import HostKeyTrustDialog from '@/components/common/HostKeyTrustDialog.vue'
import {SftpSessionConnect, SshDisconnect, onSshStatus} from '@/bridge'
import {useSessionStore} from '@/stores/session'
import {useTabStore} from '@/stores/tab'
import type {TabPane} from '@/stores/tab'
import {buildSSHRequest} from '@/utils/sshreq'
import {setSessionConn} from '@/utils/sessionConn'
import {useHostKeyTrust} from '@/composables/useHostKeyTrust'
import {normalizeErrorReason} from '@/utils/opError'

const props = defineProps<{pane: TabPane}>()

const sessionStore = useSessionStore()
const tabStore = useTabStore()
const {visible: hostKeyOpen, busy: hostKeyBusy, state: hostKeyState, openPending: promptPendingHostKey, trust: trustHostKey} = useHostKeyTrust()

const session = computed(() => sessionStore.sessionById(props.pane.sessionId || ''))
/** 独立 SFTP 连接 id: 建连前后保持不变, 重连时复用同一 id 让 SftpPanel 保留路径。 */
const connId = computed(() => props.pane.connectionId || `sftp-${props.pane.id}`)
/** 实际可用连接 id(建连成功后写入; 失败时为空, SftpPanel 不挂载) */
const activeConn = ref('')
/** 初始建连阶段: connecting=建连中, ready=SftpPanel 已挂载, error=首次建连失败 */
const phase = ref<'connecting' | 'ready' | 'error'>('connecting')
const connecting = ref(false)
const errorMsg = ref('')
/** 已建连后的断线状态: 覆盖 SftpPanel 显示断线提示与重连按钮 */
const linkDown = ref(false)
const downMsg = ref('')

let disposed = false
let offStatus: (() => void) | null = null

const hostLabel = computed(() => {
  const s = session.value
  if (!s) return ''
  const u = s.username ? `${s.username}@` : ''
  return `${u}${s.host || ''}:${s.port || 22}`
})

/** 标记标签页连接状态(影响关闭确认/状态显示)。 */
function setPaneStatus(status: TabPane['status']) {
  tabStore.patchPane(props.pane.id, {status})
}

/** 发起连接(首次连接与重试/重连共用)。 */
async function connect() {
  if (connecting.value || disposed) return
  const s = session.value
  if (!s) {
    phase.value = 'error'
    errorMsg.value = '会话不存在或已删除'
    return
  }
  connecting.value = true
  errorMsg.value = ''
  if (phase.value !== 'ready') phase.value = 'connecting'
  setPaneStatus('connecting')
  try {
    const cid = (await SftpSessionConnect(connId.value, props.pane.sessionId || s.id, buildSSHRequest(s))) || connId.value
    if (disposed) return
    activeConn.value = cid
    setSessionConn(props.pane.sessionId || s.id, cid)
    phase.value = 'ready'
    linkDown.value = false
    downMsg.value = ''
    setPaneStatus('connected')
  } catch (e) {
    if (disposed) return
    // 首次连接主机密钥未确认: 弹指纹确认框, 信任后自动重试同一连接 id
    const pending = await promptPendingHostKey(connId.value, () => void connect())
    if (disposed) return
    const msg = pending ? '待确认主机密钥指纹' : normalizeErrorReason(e)
    if (pending) {
      if (phase.value === 'ready') {
        linkDown.value = true
        downMsg.value = msg
      } else {
        phase.value = 'error'
        errorMsg.value = msg
      }
      setPaneStatus('error')
      return
    }
    if (phase.value === 'ready') {
      linkDown.value = true
      downMsg.value = msg
    } else {
      phase.value = 'error'
      errorMsg.value = msg
    }
    setPaneStatus('error')
  } finally {
    connecting.value = false
  }
}

/** 连接状态事件: 已建立连接后断开/重连时更新断线提示; SftpPanel 自身会按事件重载目录。 */
function onStatus(p: {connectionId: string; status: string; message?: string}) {
  if (p.connectionId !== connId.value) return
  if (phase.value !== 'ready') return
  if (p.status === 'disconnected' || p.status === 'error') {
    linkDown.value = true
    downMsg.value = p.message || '连接已断开'
    setPaneStatus('disconnected')
  } else if (p.status === 'connected') {
    linkDown.value = false
    downMsg.value = ''
    setPaneStatus('connected')
  }
}

onMounted(() => {
  offStatus = onSshStatus((p) => onStatus(p))
  void connect()
})

onBeforeUnmount(() => {
  disposed = true
  offStatus?.()
  offStatus = null
  // 关闭独立 SFTP 标签时释放后端连接资源(无残留连接)
  if (activeConn.value) void SshDisconnect(activeConn.value).catch(() => undefined)
})
</script>

<template>
  <div class="relative flex h-full min-h-0 w-full flex-col bg-panel">
    <!-- 首次建连中 -->
    <div
      v-if="phase === 'connecting'"
      class="flex h-full flex-col items-center justify-center gap-2.5 p-6 text-center"
    >
      <Loader2 :size="30" class="animate-spin text-primary"/>
      <div class="text-xs text-text-main">正在建立 SFTP 连接…</div>
      <div class="flex items-center gap-1 text-[11px] text-text-dim">
        <FolderSync :size="11"/>{{ session?.name || 'SFTP' }}<span v-if="hostLabel"> · {{ hostLabel }}</span>
      </div>
    </div>

    <!-- 首次建连失败: 原位错误面板 + 重试 -->
    <div
      v-else-if="phase === 'error'"
      class="flex h-full flex-col items-center justify-center gap-2.5 p-6 text-center"
    >
      <AlertTriangle :size="32" class="text-danger"/>
      <div class="text-xs font-semibold text-text-main">SFTP 连接失败</div>
      <div class="flex items-center gap-1 text-[11px] text-text-dim">
        <FolderSync :size="11"/>{{ session?.name || 'SFTP' }}<span v-if="hostLabel"> · {{ hostLabel }}</span>
      </div>
      <div class="max-h-[140px] w-full max-w-[560px] overflow-auto whitespace-pre-wrap break-all rounded border border-danger/40 bg-danger/10 px-2.5 py-1.5 text-left text-[11px] leading-relaxed text-danger">
        {{ errorMsg || '未知错误' }}
      </div>
      <div class="mt-1 flex items-center gap-2">
        <button
          class="flex h-7 items-center gap-1 rounded bg-primary px-3 text-xs text-white hover:opacity-90 disabled:opacity-50"
          :disabled="connecting"
          @click="connect"
        ><Loader2 v-if="connecting" :size="12" class="animate-spin"/><RefreshCw v-else :size="12"/>重试连接</button>
      </div>
    </div>

    <!-- 已建连: SftpPanel 常驻挂载(断线重连保留当前目录), 断线时覆盖提示与重连按钮 -->
    <template v-else>
      <SftpPanel :session-id="pane.sessionId || ''" :conn-id="activeConn"/>
      <div
        v-if="linkDown"
        class="absolute inset-0 z-20 flex flex-col items-center justify-center gap-2.5 bg-overlay/75 p-6 text-center backdrop-blur-sm"
      >
        <AlertTriangle :size="30" class="text-warn"/>
        <div class="text-xs font-semibold text-text-main">SFTP 连接已断开</div>
        <div class="max-h-[120px] w-full max-w-[520px] overflow-auto whitespace-pre-wrap break-all rounded border border-warn/40 bg-warn/10 px-2.5 py-1.5 text-left text-[11px] leading-relaxed text-warn">
          {{ downMsg || '连接已中断' }}
        </div>
        <div class="text-[10px] text-text-dim">重连成功后将保持当前目录</div>
        <button
          class="mt-1 flex h-7 items-center gap-1 rounded bg-primary px-3 text-xs text-white hover:opacity-90 disabled:opacity-50"
          :disabled="connecting"
          @click="connect"
        ><Loader2 v-if="connecting" :size="12" class="animate-spin"/><RefreshCw v-else :size="12"/>重连</button>
      </div>
    </template>

    <!-- 主机密钥指纹确认(首次信任 / 密钥变更拒绝) -->
    <HostKeyTrustDialog
      v-model:show="hostKeyOpen"
      :host="hostKeyState?.host || ''"
      :fingerprint="hostKeyState?.fingerprint || ''"
      :key-type="hostKeyState?.keyType || ''"
      :changed="!!hostKeyState?.changed"
      :busy="hostKeyBusy"
      @trust="trustHostKey"
    />
  </div>
</template>
