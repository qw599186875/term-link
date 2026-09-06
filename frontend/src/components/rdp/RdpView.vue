<script lang="ts" setup>
import {computed, ref} from 'vue'
import {ExternalLink, LoaderCircle, Monitor, RefreshCw, X} from 'lucide-vue-next'
import {useMessage} from 'naive-ui'
import {RdpConnect, RdpDisconnect} from '@/bridge'
import {getTarget} from '@/utils/transient'
import {useSessionStore} from '@/stores/session'
import {useTabStore} from '@/stores/tab'
import type {TabPane} from '@/stores/tab'
import {rdpx} from '../../../wailsjs/go/models'

const props = defineProps<{pane: TabPane}>()
const sessionStore = useSessionStore()
const tabStore = useTabStore()
const message = useMessage()

const s = computed(() => sessionStore.sessionById(props.pane.sessionId || '') || null)
const t = getTarget(props.pane.sessionId || props.pane.id) || null
const host = computed(() => s.value?.host || t?.host || '')
const port = computed(() => Number(s.value?.port || t?.port || 3389))
const username = computed(() => s.value?.username || t?.username || '')
const password = computed(() => s.value?.password || t?.password || '')

const launching = ref(false)
const launched = ref(false)
const fullscreen = ref(false)

async function launch() {
  if (!host.value) return message.warning('目标主机为空')
  launching.value = true
  try {
    await RdpConnect(props.pane.id, new rdpx.Request({
      host: host.value, port: port.value, username: username.value,
      password: password.value, fullscreen: fullscreen.value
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
</script>

<template>
  <div class="flex h-full w-full flex-col items-center justify-center gap-4 bg-[#0A0E13] p-6">
    <div class="flex items-center gap-2 text-xl font-semibold text-text-main">
      <Monitor :size="22" class="text-primary"/>
      远程桌面 RDP
    </div>
    <div class="flex items-center gap-2 rounded bg-raised px-3 py-1.5 text-xs text-text-sub">
      <span class="text-text-main">{{ username || '(未填)' }}@{{ host }}:{{ port }}</span>
    </div>

    <label class="flex cursor-pointer items-center gap-1.5 text-xs text-text-sub">
      <input v-model="fullscreen" type="checkbox" class="accent-[var(--tl-primary)]"/>
      全屏模式
    </label>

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
      <p>将使用 cmdkey 保存凭据并调用系统 mstsc 打开独立窗口(不嵌入本应用)。</p>
      <p>连接失败时请检查主机可达性; 若需清理已保存的凭据, 可点下方按钮。</p>
    </div>

    <div class="flex items-center gap-2 text-[11px] text-text-dim">
      <button class="flex items-center gap-1 text-text-sub hover:text-text-main" @click="clearCred">
        <X :size="12"/> 清除该主机凭据
      </button>
      <span class="text-line">|</span>
      <button class="flex items-center gap-1 text-text-sub hover:text-text-main" @click="launch">
        <RefreshCw :size="12"/> 重试
      </button>
    </div>
  </div>
</template>
