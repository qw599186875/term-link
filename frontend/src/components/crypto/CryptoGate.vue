<script lang="ts" setup>
import {onBeforeUnmount, onMounted, ref} from 'vue'
import {Lock, ShieldCheck, Terminal} from 'lucide-vue-next'
import {NButton, NInput} from 'naive-ui'
import {useMessage, useDialog} from 'naive-ui'
import {CryptoResetForget} from '@/bridge'
import {useCryptoStore} from '@/stores/crypto'
import {useSessionStore} from '@/stores/session'
import {useCredentialStore} from '@/stores/credential'

const cryptoStore = useCryptoStore()
const sessionStore = useSessionStore()
const credentialStore = useCredentialStore()
const message = useMessage()
const dialog = useDialog()
const password = ref('')
const remember = ref(false)
const busy = ref(false)
let timer: number | undefined

const blocked = ref(false) // 初始化前避免闪现
async function tick() {
  await cryptoStore.refresh()
  const st = cryptoStore.status
  blocked.value = st.hasMaster && !st.isUnlocked
}
onMounted(() => {
  void tick()
  timer = window.setInterval(() => {
    if (cryptoStore.status.hasMaster && !cryptoStore.status.isUnlocked) {
      void tick()
    }
  }, 1000)
})
onBeforeUnmount(() => {
  if (timer) clearInterval(timer)
})

async function doUnlock() {
  if (!password.value) return
  busy.value = true
  try {
    await cryptoStore.unlock(password.value, remember.value)
    password.value = ''
    // 解锁后重载: 锁定期加载的会话/凭据可能是密文或空值, 不重载会导致连接时密码为空。
    await Promise.allSettled([sessionStore.loadAll(), credentialStore.load()])
    message.success('已解锁')
  } catch (e) {
    message.error(String(e))
  } finally {
    busy.value = false
  }
}

function forgot() {
  dialog.warning({
    title: '忘记主密码？',
    content: '将删除主密码并解除锁定。注意：已用主密码加密的字段(会话密码等)将无法解密，需要重新填写或删除对应会话。确定继续？',
    positiveText: '重置并解除锁定',
    negativeText: '取消',
    onPositiveClick: async () => {
      try {
        await CryptoResetForget()
        await cryptoStore.refresh()
        blocked.value = false
        message.success('已重置主密码')
      } catch (e) {
        message.error(String(e))
      }
    }
  })
}
</script>

<template>
  <Teleport to="body">
    <div
      v-if="blocked"
      class="fixed inset-0 z-[2000] flex items-center justify-center bg-[#070A0E]/95"
    >
      <div class="w-[360px]">
        <div class="mb-6 flex flex-col items-center gap-3">
          <div class="flex h-14 w-14 items-center justify-center rounded-2xl bg-primary/15">
            <Terminal :size="28" class="text-primary"/>
          </div>
          <div class="text-center">
            <div class="text-lg font-bold text-text-main">TermLink 已锁定</div>
            <div class="mt-1 flex items-center justify-center gap-1 text-[11px] text-text-dim">
              <Lock :size="11"/> 输入主密码以解密会话凭据
            </div>
          </div>
        </div>

        <div class="flex flex-col gap-2 rounded-xl border border-line bg-raised p-4">
          <NInput
            v-model:value="password"
            type="password"
            show-password-on="click"
            placeholder="主密码"
            autofocus
            @keydown.enter="doUnlock"
          />
          <label class="flex cursor-pointer items-center gap-1.5 text-[11px] text-text-sub">
            <input v-model="remember" type="checkbox" class="accent-[var(--tl-primary)]"/>
            记住密码(下次自动解锁)
          </label>
          <NButton type="primary" :loading="busy" @click="doUnlock">
            <template #icon><ShieldCheck :size="14"/></template>
            解锁
          </NButton>
          <button class="mt-1 text-center text-[11px] text-text-dim hover:text-text-sub" @click="forgot">
            忘记主密码？(重置并解除锁定)
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>
