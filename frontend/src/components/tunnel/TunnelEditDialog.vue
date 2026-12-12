<script lang="ts" setup>
import {computed, reactive, ref, watch} from 'vue'
import {NButton, NForm, NFormItem, NInput, NInputNumber, NSelect, NSwitch, useMessage} from 'naive-ui'
import {ChevronDown, ChevronUp, Plus, Trash2} from 'lucide-vue-next'
import {model} from '../../../wailsjs/go/models'
import ModalFrame from '@/components/common/ModalFrame.vue'
import TreePickerDialog from '@/components/common/TreePickerDialog.vue'
import {useSessionStore} from '@/stores/session'
import {useTunnelStore} from '@/stores/tunnel'
import {sessionPickerData} from '@/utils/sessionPicker'
import {uid} from '@/utils/uid'
import {
  type RuleDraft,
  findDuplicateScope,
  normalizeRules,
  toDrafts,
  validateScope
} from '@/utils/proxyRule'

type TunnelConfig = model.TunnelConfig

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
  reconnectInterval: 5 as number,
  proxyRules: [] as RuleDraft[],
  proxyDefaultAction: 'proxy' as 'proxy' | 'direct'
})
const saving = ref(false)

const isNew = computed(() => !props.item)
const isDynamic = computed(() => form.tunnelType === 'dynamic')

const actionOptions = [
  {label: '经 SSH 代理', value: 'proxy'},
  {label: '本机直连', value: 'direct'}
]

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
    // 深拷贝成编辑草稿, 避免直接改动 store 中的配置对象。
    form.proxyRules = toDrafts(it?.proxyRules)
    form.proxyDefaultAction = it?.proxyDefaultAction === 'direct' ? 'direct' : 'proxy'
  }
)

const typeOptions = [
  {label: '本地转发 (Local)', value: 'local'},
  {label: '远程转发 (Remote，暂未实现)', value: 'remote', disabled: true},
  {label: '动态 SOCKS5 (Dynamic)', value: 'dynamic'}
]

/** SSH 会话选择: 树形弹窗, 只列 SSH 协议会话。 */
const sshPicker = reactive({show: false})
const sshPickerData = computed(() => sessionPickerData({sshOnly: true}))
const sshSessionName = computed(() => session.sessionById(form.sshSessionId)?.name || '')

function addRule() {
  form.proxyRules.push({id: uid(), name: '', scope: '', action: 'proxy', application: ''})
}
function removeRule(index: number) {
  form.proxyRules.splice(index, 1)
}
function moveRule(index: number, delta: number) {
  const target = index + delta
  if (target < 0 || target >= form.proxyRules.length) return
  const [rule] = form.proxyRules.splice(index, 1)
  form.proxyRules.splice(target, 0, rule)
}

/** 监听地址/端口/会话/类型变更后需要重启隧道才生效。 */
function needRestart(it: TunnelConfig | null): boolean {
  if (!it) return false
  return (
    form.localHost !== it.localHost ||
    Number(form.localPort) !== Number(it.localPort) ||
    form.sshSessionId !== it.sshSessionId ||
    form.tunnelType !== it.tunnelType
  )
}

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
  if (isDynamic.value) {
    for (let i = 0; i < form.proxyRules.length; i++) {
      const err = validateScope(form.proxyRules[i].scope)
      if (err) return message.warning(`第 ${i + 1} 条规则：${err}`)
    }
    const dup = findDuplicateScope(form.proxyRules)
    if (dup != null) {
      return message.warning(`第 ${dup + 1} 条规则的范围与前序规则重复, 按顺序命中后不会生效`)
    }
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
    // 非 dynamic 也保留已配置规则, 避免切换类型时丢数据。
    proxyRules: normalizeRules(form.proxyRules),
    proxyDefaultAction: form.proxyDefaultAction,
    sortOrder: it?.sortOrder || 0,
    createdAt: it?.createdAt || new Date().toISOString(),
    updatedAt: new Date().toISOString()
  })
  const restartNeeded = !!it && !!tunnel.states[it.id]?.running && needRestart(it)
  saving.value = true
  try {
    await tunnel.save(payload, isNew.value)
    if (restartNeeded) message.info('已保存；监听参数变更需重启隧道生效')
    else message.success('已保存')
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
  <ModalFrame
    :show="show"
    :title="isNew ? '新建 SSH 隧道' : '编辑 SSH 隧道'"
    :width="720"
    max-height="72vh"
    @update:show="emit('update:show', $event)"
  >
    <NForm label-placement="left" label-width="96" size="small">
      <NFormItem label="名称">
        <NInput v-model:value="form.name" placeholder="如: 内网数据库隧道"/>
      </NFormItem>
      <NFormItem label="类型">
        <NSelect v-model:value="form.tunnelType" :options="typeOptions"/>
      </NFormItem>
      <NFormItem label="SSH 会话">
        <NButton size="small" class="w-full justify-start" @click="sshPicker.show = true">
          <span class="tl-ellipsis">{{ sshSessionName || '选择已保存的 SSH 会话' }}</span>
        </NButton>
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

      <!-- 动态 SOCKS 专属: 分流规则 -->
      <div v-if="isDynamic" class="mt-1 rounded border border-line/60 bg-raised/30 p-2">
        <div class="mb-1 flex items-center gap-2">
          <span class="text-[12px] font-semibold text-text-main">分流规则</span>
          <span class="text-[11px] text-text-dim">{{ form.proxyRules.length }} 条 · 按顺序先命中先用</span>
          <NButton size="tiny" class="ml-auto" @click="addRule">
            <template #icon><Plus :size="12"/></template>
            添加规则
          </NButton>
        </div>
        <div class="mb-1 flex items-center gap-1 px-1 text-[10px] text-text-dim">
          <span class="min-w-0 flex-1">代理范围（host[:端口]，分号分隔多段）</span>
          <span class="w-[92px] shrink-0 text-center">动作</span>
          <span class="w-[140px] shrink-0 text-center">备注</span>
          <span class="w-[66px] shrink-0 text-center">操作</span>
        </div>
        <div
          v-if="!form.proxyRules.length"
          class="rounded border border-dashed border-line/60 px-2 py-3 text-center text-[11px] text-text-dim"
        >
          未配置规则，全部按默认动作
        </div>
        <div v-for="(rule, index) in form.proxyRules" :key="rule.id" class="mb-1 flex items-center gap-1">
          <NInput
            v-model:value="rule.scope"
            size="small"
            class="min-w-0 flex-1"
            placeholder="10.0.2.1:10022;192.168.5.0/24;*.corp"
          />
          <NSelect v-model:value="rule.action" size="small" style="width: 92px" :options="actionOptions"/>
          <NInput v-model:value="rule.application" size="small" style="width: 140px" placeholder="备注"/>
          <div class="flex w-[66px] shrink-0 items-center justify-center gap-0.5">
            <button class="rule-btn" title="上移" :disabled="index === 0" @click="moveRule(index, -1)">
              <ChevronUp :size="12"/>
            </button>
            <button
              class="rule-btn"
              title="下移"
              :disabled="index === form.proxyRules.length - 1"
              @click="moveRule(index, 1)"
            >
              <ChevronDown :size="12"/>
            </button>
            <button class="rule-btn" title="删除" @click="removeRule(index)">
              <Trash2 :size="12"/>
            </button>
          </div>
        </div>
        <div class="mt-1 flex flex-wrap items-center gap-2 text-[11px] text-text-dim">
          <span>未命中时</span>
          <NSelect v-model:value="form.proxyDefaultAction" size="tiny" style="width: 118px" :options="actionOptions"/>
          <span>不写端口=所有端口；端口可写 {1-56,18080}；CIDR 仅对 IP 请求生效</span>
        </div>
      </div>

      <NFormItem label="自动启动" class="mt-1">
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
      <NButton size="small" @click="emit('update:show', false)">取消</NButton>
      <NButton size="small" type="primary" :loading="saving" @click="submit">保存</NButton>
    </template>
  </ModalFrame>

  <TreePickerDialog
    v-model:show="sshPicker.show"
    title="选择承载隧道的 SSH 会话"
    :items="sshPickerData.items"
    :folders="sshPickerData.folders"
    :initial-selected="form.sshSessionId ? [form.sshSessionId] : []"
    empty-text="暂无 SSH 会话, 请先在会话管理中创建"
    @confirm="(ids: string[]) => (form.sshSessionId = ids[0] || '')"
  />
</template>

<style scoped>
.rule-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 20px;
  height: 20px;
  border-radius: 3px;
  border: 0;
  background: transparent;
  color: var(--tl-text-sub);
}
.rule-btn:hover:not(:disabled) {
  background: rgb(var(--tl-primary-rgb) / 0.15);
  color: var(--tl-primary);
}
.rule-btn:disabled {
  opacity: 0.35;
  cursor: default;
}
</style>
