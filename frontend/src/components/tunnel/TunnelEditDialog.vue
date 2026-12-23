<script lang="ts" setup>
import {computed, reactive, ref, watch} from 'vue'
import {NButton, NForm, NFormItem, NInput, NInputNumber, NSelect, NSwitch, useDialog, useMessage} from 'naive-ui'
import {ChevronDown, ChevronUp, Plus, Trash2} from 'lucide-vue-next'
import {model} from '@/bridge/models'
import ModalFrame from '@/components/common/ModalFrame.vue'
import TreePickerDialog from '@/components/common/TreePickerDialog.vue'
import {useSessionStore} from '@/stores/session'
import {useTunnelStore} from '@/stores/tunnel'
import {sessionPickerData} from '@/utils/sessionPicker'
import {effectiveProxyChain} from '@/utils/proxyChain'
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
const dialog = useDialog()

const form = reactive({
  name: '',
  tunnelType: 'local' as string,
  sshSessionId: '' as string,
  localHost: '127.0.0.1',
  localPort: 1080 as number,
  remoteHost: '',
  remotePort: 22 as number,
  autoStart: false,
  autoReconnect: true,
  reconnectInterval: 5 as number,
  proxyRules: [] as RuleDraft[],
  proxyDefaultAction: 'proxy' as 'proxy' | 'direct',
  // 动态隧道转发模式: auto(优先直连, 禁止时降级 exec) | direct | exec。
  forwardMode: 'auto' as string
})
const saving = ref(false)

const isNew = computed(() => !props.item)
const isDynamic = computed(() => form.tunnelType === 'dynamic')
const isRemote = computed(() => form.tunnelType === 'remote')
/** 动态隧道监听 0.0.0.0 / :: 时提示无认证暴露风险并二次确认。 */
const isWildcardListen = computed(() => {
  if (!isDynamic.value) return false
  const host = (form.localHost || '').trim().toLowerCase()
  return host === '0.0.0.0' || host === '::' || host === '[::]'
})

const actionOptions = [
  {label: '经 SSH 代理', value: 'proxy'},
  {label: '本机直连', value: 'direct'}
]
const forwardModeOptions = [
  {label: '自动（优先直连转发，被禁止时降级 exec）', value: 'auto'},
  {label: '直连转发（direct-tcpip）', value: 'direct'},
  {label: 'exec 兼容模式（单通道多路复用）', value: 'exec'}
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
    form.autoReconnect = it ? Boolean(it.autoReconnect) : true
    form.reconnectInterval = Number(it?.reconnectInterval || 5)
    // 深拷贝成编辑草稿, 避免直接改动 store 中的配置对象。
    form.proxyRules = toDrafts(it?.proxyRules)
    form.proxyDefaultAction = it?.proxyDefaultAction === 'direct' ? 'direct' : 'proxy'
    // 新建动态隧道默认 auto; 旧配置缺失字段按 direct 兼容展示。
    form.forwardMode = it ? it.forwardMode || 'direct' : 'auto'
  }
)

const typeOptions = [
  {label: '本地转发 (Local)', value: 'local'},
  {label: '远程转发 (Remote)', value: 'remote'},
  {label: '动态 SOCKS5 (Dynamic)', value: 'dynamic'}
]

/** SSH 会话选择: 树形弹窗, 只列 SSH 协议会话。 */
const sshPicker = reactive({show: false})
const sshPickerData = computed(() => sessionPickerData({sshOnly: true}))
const selectedSession = computed(() => session.sessionById(form.sshSessionId))
const sshSessionName = computed(() => selectedSession.value?.name || '')
/** 承载会话的代理链展示(多级链按“A → B”, 旧单代理视为单元素链)。 */
const selectedSessionProxyLabel = computed(() => {
  const s = selectedSession.value
  if (!s) return ''
  return effectiveProxyChain(s)
    .map((id) => session.sessionById(id)?.name || id)
    .join(' → ')
})
const sshSessionAddr = computed(() => {
  const s = selectedSession.value
  if (!s) return ''
  const host = s.host || ''
  const port = Number(s.port) || 22
  return `${s.username || '-'}@${host}:${port}`
})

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

/** 监听地址/端口/目标/会话/类型/重连等运行参数变更后需要重启隧道才生效。 */
function needRestart(it: TunnelConfig | null): boolean {
  if (!it) return false
  return (
    form.localHost !== it.localHost ||
    Number(form.localPort) !== Number(it.localPort) ||
    form.remoteHost !== it.remoteHost ||
    Number(form.remotePort) !== Number(it.remotePort) ||
    form.sshSessionId !== it.sshSessionId ||
    form.tunnelType !== it.tunnelType ||
    form.autoReconnect !== Boolean(it.autoReconnect) ||
    Number(form.reconnectInterval) !== Number(it.reconnectInterval) ||
    // 动态隧道转发模式变更需重启才切换到新的承载方式(空值与 direct 等价)。
    (form.tunnelType === 'dynamic' && form.forwardMode !== (it.forwardMode || 'direct'))
  )
}

function validPort(n: number) {
  return Number.isInteger(n) && n >= 1 && n <= 65535
}

/** 监听 0.0.0.0/:: 的二次确认: SOCKS5 无认证暴露到局域网存在被滥用风险。 */
function confirmWildcardListen(): Promise<boolean> {
  return new Promise((resolve) => {
    let settled = false
    const done = (v: boolean) => {
      if (settled) return
      settled = true
      resolve(v)
    }
    dialog.warning({
      title: 'SOCKS5 监听地址暴露风险',
      content: `监听地址为 ${form.localHost.trim()}，所有可达此主机的设备都能连接该 SOCKS5 代理（无认证，仅支持 TCP CONNECT），存在被他人滥用来访问内网的风险。确定仍然保存吗？`,
      positiveText: '仍要保存',
      negativeText: '取消',
      onPositiveClick: () => done(true),
      onNegativeClick: () => done(false),
      onClose: () => done(false),
      onMaskClick: () => done(false)
    })
  })
}

async function submit() {
  if (!form.name.trim()) return message.warning('请填写隧道名称')
  if (!form.sshSessionId) return message.warning('请选择承载隧道的 SSH 会话')
  if (form.tunnelType === 'local') {
    if (!form.localHost.trim()) return message.warning('请填写本地监听地址')
    if (!validPort(Number(form.localPort))) return message.warning('本地监听端口不合法')
    if (!form.remoteHost.trim()) return message.warning('请填写远程目标主机')
    if (!validPort(Number(form.remotePort))) return message.warning('远程目标端口不合法')
  } else if (form.tunnelType === 'remote') {
    if (!validPort(Number(form.remotePort))) return message.warning('远程监听端口不合法')
    if (!form.localHost.trim()) return message.warning('请填写本地目标主机')
    if (!validPort(Number(form.localPort))) return message.warning('本地目标端口不合法')
  } else {
    if (!form.localHost.trim()) return message.warning('请填写本地监听地址')
    if (!validPort(Number(form.localPort))) return message.warning('本地监听端口不合法')
    for (let i = 0; i < form.proxyRules.length; i++) {
      const err = validateScope(form.proxyRules[i].scope)
      if (err) return message.warning(`第 ${i + 1} 条规则：${err}`)
    }
    const dup = findDuplicateScope(form.proxyRules)
    if (dup != null) {
      return message.warning(`第 ${dup + 1} 条规则的范围与前序规则重复, 按顺序命中后不会生效`)
    }
    if (isWildcardListen.value) {
      const ok = await confirmWildcardListen()
      if (!ok) return
    }
  }
  const it = props.item
  const payload = new model.TunnelConfig({
    id: it?.id || uid(),
    name: form.name.trim(),
    tunnelType: form.tunnelType,
    sshSessionId: form.sshSessionId,
    localHost: form.localHost.trim() || '127.0.0.1',
    localPort: Number(form.localPort),
    remoteHost: form.remoteHost.trim(),
    remotePort: Number(form.remotePort),
    autoStart: form.autoStart,
    autoReconnect: form.autoReconnect,
    reconnectInterval: Number(form.reconnectInterval) || 5,
    active: it?.active || false,
    // 非 dynamic 也保留已配置规则, 避免切换类型时丢数据。
    proxyRules: normalizeRules(form.proxyRules),
    proxyDefaultAction: form.proxyDefaultAction,
    // 仅动态隧道保存转发模式, 其它类型保持空串。
    forwardMode: form.tunnelType === 'dynamic' ? form.forwardMode : '',
    sortOrder: it?.sortOrder || 0,
    createdAt: it?.createdAt || new Date().toISOString(),
    updatedAt: new Date().toISOString()
  })
  const restartNeeded = !!it && !!tunnel.states[it.id]?.running && needRestart(it)
  saving.value = true
  try {
    await tunnel.save(payload, isNew.value)
    if (restartNeeded) message.info('已保存；运行参数变更需重启隧道生效')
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
    :width="740"
    max-height="76vh"
    @update:show="emit('update:show', $event)"
  >
    <NForm label-placement="left" label-width="100" size="small">
      <NFormItem label="名称">
        <NInput v-model:value="form.name" placeholder="如: 内网数据库隧道"/>
      </NFormItem>
      <NFormItem label="类型">
        <div class="flex w-full items-center gap-2">
          <NSelect v-model:value="form.tunnelType" :options="typeOptions" style="flex: 1"/>
          <span class="shrink-0 text-[11px] text-text-dim">
            {{ form.tunnelType === 'local' ? '本地监听 → 远程目标' : form.tunnelType === 'remote' ? '远程监听 → 本地目标' : '本地 SOCKS5 代理' }}
          </span>
        </div>
      </NFormItem>
      <NFormItem label="SSH 会话">
        <div class="flex w-full flex-col gap-1">
          <NButton size="small" class="w-full justify-start" @click="sshPicker.show = true">
            <span class="tl-ellipsis">{{ sshSessionName || '选择已保存的 SSH 会话' }}</span>
          </NButton>
          <div v-if="selectedSession" class="truncate text-[11px] text-text-dim" :title="`${sshSessionName} · ${sshSessionAddr}`">
            服务器：{{ sshSessionAddr }}
            <span v-if="selectedSessionProxyLabel" class="ml-1 text-warn">（经 {{ selectedSessionProxyLabel }}）</span>
          </div>
          <div v-else-if="form.sshSessionId" class="text-[11px] text-danger">所选会话已不存在，请重新选择</div>
        </div>
      </NFormItem>

      <!-- 本地转发: 本地监听 -> 远程目标 -->
      <template v-if="form.tunnelType === 'local'">
        <NFormItem label="转发端口">
          <div class="flex w-full items-center gap-2">
            <NInput v-model:value="form.localHost" placeholder="本地监听地址，如 127.0.0.1" style="flex: 1"/>
            <NInputNumber v-model:value="form.localPort" :min="1" :max="65535" style="width: 110px"/>
          </div>
        </NFormItem>
        <NFormItem label="目标服务器">
          <div class="flex w-full items-center gap-2">
            <NInput v-model:value="form.remoteHost" placeholder="远程目标主机，如 10.0.0.5" style="flex: 1"/>
            <NInputNumber v-model:value="form.remotePort" :min="1" :max="65535" style="width: 110px"/>
          </div>
        </NFormItem>
        <div class="-mt-2 mb-2 pl-[104px] text-[11px] text-text-dim">
          访问本机 {{ form.localHost || '127.0.0.1' }}:{{ form.localPort }} 时，经 SSH 服务器转发到 {{ form.remoteHost || '目标主机' }}:{{ form.remotePort }}
        </div>
      </template>

      <!-- 远程转发: 远程监听(SSH 服务器) -> 本地目标 -->
      <template v-else-if="form.tunnelType === 'remote'">
        <NFormItem label="转发端口">
          <div class="flex w-full items-center gap-2">
            <NInput v-model:value="form.remoteHost" placeholder="远程监听地址，留空默认 127.0.0.1，可填 0.0.0.0" style="flex: 1"/>
            <NInputNumber v-model:value="form.remotePort" :min="1" :max="65535" style="width: 110px"/>
          </div>
        </NFormItem>
        <NFormItem label="目标服务器">
          <div class="flex w-full items-center gap-2">
            <NInput v-model:value="form.localHost" placeholder="本地目标主机，如 127.0.0.1" style="flex: 1"/>
            <NInputNumber v-model:value="form.localPort" :min="1" :max="65535" style="width: 110px"/>
          </div>
        </NFormItem>
        <div class="-mt-2 mb-2 pl-[104px] text-[11px] text-text-dim">
          在 SSH 服务器 {{ form.remoteHost || '127.0.0.1' }}:{{ form.remotePort }} 监听，收到的连接转发到本机可达的 {{ form.localHost || '127.0.0.1' }}:{{ form.localPort }}
        </div>
      </template>

      <!-- 动态 SOCKS: 本地监听 + 分流规则 -->
      <template v-else>
        <NFormItem label="转发端口">
          <div class="flex w-full items-center gap-2">
            <NInput v-model:value="form.localHost" placeholder="本地监听地址，如 127.0.0.1" style="flex: 1"/>
            <NInputNumber v-model:value="form.localPort" :min="1" :max="65535" style="width: 110px"/>
          </div>
        </NFormItem>
        <NFormItem label="转发模式">
          <div class="flex w-full flex-col gap-1">
            <NSelect v-model:value="form.forwardMode" :options="forwardModeOptions" size="small"/>
            <div class="text-[11px] leading-4 text-text-dim">
              direct 走 SSH direct-tcpip 转发；exec 在单条 SSH exec 通道上多路复用多条连接（服务端禁止 TCP 转发时可用，请确认已获服务器管理方授权）；auto 优先直连，探测或连接发现被禁止时自动降级为 exec 并在运行状态/日志中标注。
            </div>
          </div>
        </NFormItem>
        <div v-if="isWildcardListen" class="-mt-2 mb-2 rounded border border-warn/40 bg-warn/10 px-2 py-1.5 text-[11px] leading-4 text-warn">
          警告：监听 {{ form.localHost.trim() }} 会暴露给所有可达此主机的设备；SOCKS5 无认证且仅支持 TCP CONNECT（不支持 UDP），保存前会再次确认。
        </div>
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
          <span>不写端口=所有端口；端口可写 {1-56,18080}；CIDR 仅对 IP 请求生效；SOCKS5 仅支持 TCP CONNECT（不支持 UDP）</span>
        </div>
      </div>

      <NFormItem label="自动启动" class="mt-1">
        <div class="flex items-center gap-2">
          <NSwitch v-model:value="form.autoStart"/>
          <span class="text-[11px] text-text-dim">启动软件时自动连接承载 SSH 会话并启动此隧道</span>
        </div>
      </NFormItem>
      <NFormItem label="断线重连">
        <div class="flex items-center gap-3">
          <NSwitch v-model:value="form.autoReconnect"/>
          <template v-if="form.autoReconnect">
            <span class="text-[11px] text-text-dim">重试间隔(秒)</span>
            <NInputNumber v-model:value="form.reconnectInterval" :min="1" :max="600" style="width: 90px"/>
          </template>
          <span class="text-[11px] text-text-dim">SSH 会话断开后自动重新连接并恢复转发</span>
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
