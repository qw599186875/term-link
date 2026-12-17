<script lang="ts" setup>
/**
 * RDP 会话面板: 展示会话配置的主参数摘要, 启动系统 mstsc(REQ-06)。
 * 参数全部来自会话 extra["rdp"]; 密码由后端解析(会话明文或全局凭据), 不在此明文展示。
 */
import {computed, ref} from 'vue'
import {ExternalLink, LoaderCircle, Monitor, RefreshCw, Settings2, X} from 'lucide-vue-next'
import {useDialog, useMessage} from 'naive-ui'
import {RdpConnect, RdpDisconnect} from '@/bridge'
import {getTarget} from '@/utils/transient'
import {useSessionStore} from '@/stores/session'
import {useTabStore} from '@/stores/tab'
import type {TabPane} from '@/stores/tab'
import {rdpx} from '@/bridge/models'
import {parseRdpOptions, rdpSummaryLines} from '@/utils/rdp'

const props = defineProps<{pane: TabPane}>()
const sessionStore = useSessionStore()
const tabStore = useTabStore()
const message = useMessage()
const dialog = useDialog()

const s = computed(() => sessionStore.sessionById(props.pane.sessionId || '') || null)
const t = getTarget(props.pane.sessionId || props.pane.id) || null
const host = computed(() => s.value?.host || t?.host || '')
const port = computed(() => Number(s.value?.port || t?.port || 3389))
const username = computed(() => s.value?.username || t?.username || '')
const password = computed(() => s.value?.password || t?.password || '')
/** 会话级 RDP 参数(旧会话无 rdp 键时取默认值)。 */
const opt = computed(() => parseRdpOptions(s.value?.extra?.['rdp']))
const summary = computed(() => rdpSummaryLines(opt.value))
const credentialHint = computed(() => {
  if (password.value) return '已配置密码(经系统 cmdkey 保存, 不写入 .rdp)'
  if (s.value?.passwordCredentialId) return '使用全局密码凭据'
  return '未配置密码, 连接时由 mstsc 弹框输入'
})

const launching = ref(false)
const launched = ref(false)

async function launch() {
  if (!host.value) return message.warning('目标主机为空')
  launching.value = true
  try {
    const o = opt.value
    await RdpConnect(props.pane.id, new rdpx.Request({
      host: host.value,
      port: port.value,
      username: username.value,
      password: password.value,
      domain: o.domain,
      fullscreen: o.screenMode === 2,
      options: new rdpx.Options(o)
    }))
    launched.value = true
    message.success('已启动远程桌面窗口')
    tabStore.patchPane(props.pane.id, {status: 'connected'})
  } catch (e) {
    launched.value = false
    message.error(String(e))
  } finally {
    launching.value = false
  }
}

async function clearCred() {
  try {
    await RdpDisconnect(host.value)
    message.success('已清除该主机凭据')
  } catch (e) {
    message.error(String(e))
  }
}

/** 清除主机凭据属于关键操作: 二次确认。 */
function confirmClearCred() {
  dialog.warning({
    title: '清除该主机凭据',
    content: `确认清除「${host.value}」在本机保存的 RDP 凭据? 清除后下次连接需要重新输入密码。`,
    positiveText: '清除',
    negativeText: '取消',
    onPositiveClick: () => {
      void clearCred()
    }
  })
}
</script>

<template>
  <div class="flex h-full w-full flex-col items-center justify-center gap-3 bg-[#0A0E13] p-6">
    <div class="flex items-center gap-2 text-xl font-semibold text-text-main">
      <Monitor :size="22" class="text-primary"/>
      远程桌面 RDP
    </div>
    <div class="flex items-center gap-2 rounded bg-raised px-3 py-1.5 text-xs text-text-sub">
      <span class="text-text-main">{{ username || '(未填)' }}<template v-if="opt.domain">@{{ opt.domain }}</template>@{{ host }}:{{ port }}</span>
    </div>

    <!-- 主参数摘要(只读, 修改入口在会话编辑) -->
    <div class="w-[420px] max-w-full rounded border border-line/60 bg-raised/30 px-3 py-2 text-[11px] text-text-sub">
      <div class="mb-1 flex items-center justify-between text-[11px] text-text-dim">
        <span>连接参数摘要</span>
        <span class="flex items-center gap-1" title="参数在「编辑会话 → 远程桌面 RDP」中修改">
          <Settings2 :size="11"/> 会话编辑中可修改
        </span>
      </div>
      <div class="flex flex-wrap gap-1.5">
        <span
          v-for="line in summary"
          :key="line"
          class="rounded border border-line/60 bg-canvas/50 px-1.5 py-0.5 text-[10px] text-text-sub"
        >{{ line }}</span>
      </div>
      <div class="mt-1.5 text-[10px]" :class="password ? 'text-text-dim' : 'text-warn'">{{ credentialHint }}</div>
    </div>

    <button
      class="flex items-center gap-2 rounded-md bg-primary px-4 py-2 text-sm text-white transition hover:bg-primary/80 disabled:opacity-60"
      :disabled="launching"
      @click="launch"
    >
      <LoaderCircle v-if="launching" :size="15" class="animate-spin"/>
      <ExternalLink v-else :size="15"/>
      {{ launched ? '再次打开远程桌面窗口' : '启动远程桌面(mstsc)' }}
    </button>

    <div class="max-w-[480px] text-center text-[11px] leading-5 text-text-dim">
      <p>将使用 cmdkey 保存凭据并调用系统 mstsc 打开独立窗口(不嵌入本应用), 临时 .rdp 文件 15 秒后自动清理。</p>
      <p>连接失败时请检查主机可达性; 若需清理已保存的凭据, 可点下方按钮。</p>
    </div>

    <div class="flex items-center gap-2 text-[11px] text-text-dim">
      <button class="flex items-center gap-1 text-text-sub hover:text-text-main" @click="confirmClearCred">
        <X :size="12"/> 清除该主机凭据
      </button>
      <span class="text-line">|</span>
      <button class="flex items-center gap-1 text-text-sub hover:text-text-main" @click="launch">
        <RefreshCw :size="12"/> 重试
      </button>
    </div>
  </div>
</template>
