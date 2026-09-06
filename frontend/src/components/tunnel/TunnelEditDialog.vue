<script lang="ts" setup>
import {computed, reactive, ref, watch} from 'vue'
import {NButton, NForm, NFormItem, NInput, NInputNumber, NModal, NSelect, NSwitch} from 'naive-ui'
import {useMessage} from 'naive-ui'
import {model} from '../../../wailsjs/go/models'
import {useSessionStore} from '@/stores/session'
import {useTunnelStore} from '@/stores/tunnel'
import {uid} from '@/utils/uid'

type TunnelConfig = model.TunnelConfig
type SessionConfig = model.SessionConfig

const props = defineProps<{
  show: boolean
  item: TunnelConfig | null
}>()
const emit = defineEmits<{
  'update:show': [v: boolean]
  saved: []
}>()

const session = useSessionStore()
const tunnel = useTunnelStore()
const message = useMessage()

const form = reactive({
  name: '',
  tunnelType: 'local' as string,
  sshSessionId: '' as string,
  localHost: '127.0.0.1',
  localPort: 1080 as number,
  remoteHost: '',
  remotePort: 22 as number,
  autoStart: false,
  autoReconnect: false,
  reconnectInterval: 5 as number
})
const saving = ref(false)

const isNew = computed(() => !props.item)

watch(
  () => props.show,
  (open) => {
    if (!open) return
    const it = props.item
    form.name = it?.name || ''
    form.tunnelType = it?.tunnelType || 'local'
    form.sshSessionId = it?.sshSessionId || ''
    form.localHost = it?.localHost || '127.0.0.1'
    form.localPort = Number(it?.localPort || (it?.tunnelType === 'dynamic' ? 1080 : 22))
    form.remoteHost = it?.remoteHost || ''
    form.remotePort = Number(it?.remotePort || 22)
    form.autoStart = it?.autoStart || false
    form.autoReconnect = it?.autoReconnect || false
    form.reconnectInterval = Number(it?.reconnectInterval || 5)
  }
)

const typeOptions = [
  {label: '本地转发 (Local)', value: 'local'},
  {label: '远程转发 (Remote)', value: 'remote'},
  {label: '动态 SOCKS5 (Dynamic)', value: 'dynamic'}
]

const sshOptions = computed(() =>
  session.sessions.map((s: SessionConfig) => ({
    label: `${s.name}  (${s.host || ''}:${s.port || 22})`,
    value: s.id
  }))
)

async function submit() {
  if (!form.name.trim()) return message.warning('请填写隧道名称')
  if (!form.sshSessionId) return message.warning('请选择承载隧道的 SSH 会话')
  if (!Number(form.localPort) || form.localPort < 1 || form.localPort > 65535) {
    return message.warning('本地端口不合法')
  }
  if (form.tunnelType === 'local') {
    if (!form.remoteHost || !Number(form.remotePort)) return message.warning('请填写远程目标 host:port')
  }
  if (form.tunnelType === 'remote') {
    return message.warning('远程转发暂未实现, 请使用本地转发或动态 SOCKS')
  }
  const it = props.item
  const payload = new model.TunnelConfig({
    id: it?.id || uid(),
    name: form.name.trim(),
    tunnelType: form.tunnelType,
    sshSessionId: form.sshSessionId,
    localHost: form.localHost || '127.0.0.1',
    localPort: Number(form.localPort),
    remoteHost: form.remoteHost || '',
    remotePort: Number(form.remotePort),
    autoStart: form.autoStart,
    autoReconnect: form.autoReconnect,
    reconnectInterval: Number(form.reconnectInterval) || 5,
    active: it?.active || false,
    proxyRules: it?.proxyRules || [],
    proxyDefaultAction: it?.proxyDefaultAction || 'proxy',
    sortOrder: it?.sortOrder || 0,
    createdAt: it?.createdAt || new Date().toISOString(),
    updatedAt: new Date().toISOString()
  })
  saving.value = true
  try {
    await tunnel.save(payload, isNew.value)
    message.success('已保存')
    emit('saved')
    emit('update:show', false)
  } catch (e) {
    message.error(String(e))
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <NModal
    :show="show"
    :mask-closable="false"
    preset="card"
    style="width: 520px"
    :title="isNew ? '新建 SSH 隧道' : '编辑 SSH 隧道'"
    @update:show="emit('update:show', $event)"
  >
    <NForm label-placement="left" label-width="110" size="small">
      <NFormItem label="名称">
        <NInput v-model:value="form.name" placeholder="如: 内网数据库隧道"/>
      </NFormItem>
      <NFormItem label="类型">
        <NSelect v-model:value="form.tunnelType" :options="typeOptions"/>
      </NFormItem>
      <NFormItem label="SSH 会话">
        <NSelect
          v-model:value="form.sshSessionId"
          :options="sshOptions"
          filterable
          placeholder="选择已保存的 SSH 会话(先连接)"
        />
      </NFormItem>
      <template v-if="form.tunnelType === 'local'">
        <NFormItem label="本地监听">
          <div class="flex w-full items-center gap-2">
            <NInput v-model:value="form.localHost" style="flex: 1"/>
            <NInputNumber v-model:value="form.localPort" :min="1" :max="65535" style="width: 110px"/>
          </div>
        </NFormItem>
        <NFormItem label="远程目标">
          <div class="flex w-full items-center gap-2">
            <NInput v-model:value="form.remoteHost" placeholder="如 10.0.0.5" style="flex: 1"/>
            <NInputNumber v-model:value="form.remotePort" :min="1" :max="65535" style="width: 110px"/>
          </div>
        </NFormItem>
      </template>
      <template v-else>
        <NFormItem label="本地监听">
          <div class="flex w-full items-center gap-2">
            <NInput v-model:value="form.localHost" style="flex: 1"/>
            <NInputNumber v-model:value="form.localPort" :min="1" :max="65535" style="width: 110px"/>
          </div>
        </NFormItem>
      </template>
      <NFormItem label="自动启动">
        <NSwitch v-model:value="form.autoStart"/>
      </NFormItem>
      <NFormItem label="断线重连">
        <div class="flex items-center gap-3">
          <NSwitch v-model:value="form.autoReconnect"/>
          <template v-if="form.autoReconnect">
            <span class="text-[11px] text-text-dim">间隔(秒)</span>
            <NInputNumber v-model:value="form.reconnectInterval" :min="1" :max="600" style="width: 90px"/>
          </template>
        </div>
      </NFormItem>
    </NForm>
    <template #footer>
      <div class="flex justify-end gap-2">
        <NButton size="small" @click="emit('update:show', false)">取消</NButton>
        <NButton size="small" type="primary" :loading="saving" @click="submit">保存</NButton>
      </div>
    </template>
  </NModal>
</template>
