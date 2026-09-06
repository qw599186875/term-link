<script lang="ts" setup>
import {reactive, ref, watch} from 'vue'
import {NButton, NForm, NFormItem, NInput, NModal, NRadioButton, NRadioGroup} from 'naive-ui'
import {useMessage, useDialog} from 'naive-ui'
import {CryptoChangePassword, CryptoRemove, CryptoSetup} from '@/bridge'
import {useCryptoStore, type PasswordPolicy} from '@/stores/crypto'

const props = defineProps<{show: boolean}>()
const emit = defineEmits<{'update:show': [v: boolean]}>()
const cryptoStore = useCryptoStore()
const message = useMessage()
const dialog = useDialog()

const form = reactive({current: '', next: '', confirm: ''})
const policy = ref<PasswordPolicy>('every-launch')
const remember = ref(true)
const busy = ref(false)

watch(
  () => props.show,
  (open) => {
    if (open) {
      form.current = form.next = form.confirm = ''
      policy.value = cryptoStore.policy || 'every-launch'
      remember.value = true
      void cryptoStore.refresh()
    }
  }
)

async function run(op: 'setup' | 'change' | 'remove') {
  busy.value = true
  try {
    if (op === 'setup') {
      if (form.next.length < 4) return message.warning('密码至少 4 位')
      if (form.next !== form.confirm) return message.warning('两次输入不一致')
      await CryptoSetup(form.next)
      // 启用主密码后立即根据勾选与所选策略调用 remember
      if (remember.value) {
        await cryptoStore.unlock(form.next, true, policy.value)
      } else {
        await cryptoStore.setPolicy(policy.value)
      }
      await cryptoStore.refresh()
      message.success('主密码已启用')
      emit('update:show', false)
    } else if (op === 'change') {
      if (form.next.length < 4 || form.next !== form.confirm) return message.warning('请检查新密码输入')
      await CryptoChangePassword(form.current, form.next)
      // 重新启用时记住
      if (remember.value) {
        await cryptoStore.unlock(form.next, true, policy.value)
      } else {
        await cryptoStore.setPolicy(policy.value)
      }
      await cryptoStore.refresh()
      message.success('主密码已修改')
      emit('update:show', false)
    } else {
      dialog.warning({
        title: '移除主密码',
        content: '移除后会话密码将以明文保存在本地, 是否继续?',
        positiveText: '移除',
        negativeText: '取消',
        onPositiveClick: () =>
          CryptoRemove()
            .then(() => cryptoStore.refresh())
            .then(() => {
              message.success('已移除主密码')
              emit('update:show', false)
            })
            .catch((e) => message.error(String(e)))
      })
    }
  } catch (e) {
    message.error(String(e))
  } finally {
    busy.value = false
  }
}

/** 仅切换策略(不修改密码), 用于已启用状态下实时更新。 */
async function changePolicy(v: PasswordPolicy) {
  policy.value = v
  try {
    await cryptoStore.setPolicy(v)
    message.success('已更新提示策略')
  } catch (e) {
    message.error(String(e))
  }
}
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    style="width: 460px"
    :title="cryptoStore.status.hasMaster ? '主密码管理' : '设置主密码'"
    @update:show="emit('update:show', $event)"
  >
    <div v-if="cryptoStore.status.hasMaster" class="mb-3 rounded bg-primary/10 px-2 py-1 text-[11px] text-primary">
      当前状态: {{ cryptoStore.status.isUnlocked ? '已解锁' : '已锁定' }} · 策略: {{ policy === 'every-boot' ? '每次系统开机首次' : '每次打开软件' }}
    </div>

    <NForm v-if="!cryptoStore.status.hasMaster || cryptoStore.status.isUnlocked" label-placement="top" size="small">
      <template v-if="cryptoStore.status.hasMaster">
        <NFormItem label="当前主密码">
          <NInput v-model:value="form.current" type="password" show-password-on="click"/>
        </NFormItem>
      </template>
      <template v-else>
        <div class="mb-2 text-[11px] leading-5 text-text-dim">
          设置后, 会话/宏等敏感字段将以主密码派生密钥加密存储。
        </div>
      </template>
      <NFormItem :label="cryptoStore.status.hasMaster ? '新主密码' : '主密码'">
        <NInput v-model:value="form.next" type="password" show-password-on="click" placeholder="至少 4 位"/>
      </NFormItem>
      <NFormItem label="确认">
        <NInput v-model:value="form.confirm" type="password" show-password-on="click"/>
      </NFormItem>

      <NFormItem label="提示密码输入方式">
        <NRadioGroup v-model:value="policy" size="small" :disabled="busy">
          <NRadioButton value="every-launch">每次打开软件</NRadioButton>
          <NRadioButton value="every-boot">每次系统开机首次</NRadioButton>
        </NRadioGroup>
      </NFormItem>
      <NFormItem>
        <label class="flex cursor-pointer items-center gap-2 text-xs text-text-sub">
          <input v-model="remember" type="checkbox" class="accent-[var(--tl-primary)]"/>
          记住主密码(按所选策略自动解锁)
        </label>
      </NFormItem>

      <!-- 已启用主密码时允许单独修改策略) -->
      <div v-if="cryptoStore.status.hasMaster" class="-mt-1 mb-1 flex justify-end">
        <NButton size="tiny" ghost @click="changePolicy(policy)">仅保存策略</NButton>
      </div>
    </NForm>

    <template #footer>
      <div class="flex items-center justify-between">
        <NButton
          v-if="cryptoStore.status.hasMaster"
          size="small"
          type="error"
          ghost
          @click="run('remove')"
        >移除主密码</NButton>
        <span v-else/>
        <div class="flex gap-2">
          <NButton size="small" @click="emit('update:show', false)">取消</NButton>
          <NButton size="small" type="primary" :loading="busy" @click="run(cryptoStore.status.hasMaster ? 'change' : 'setup')">
            {{ cryptoStore.status.hasMaster ? '修改' : '启用' }}
          </NButton>
        </div>
      </div>
    </template>
  </NModal>
</template>