<script lang="ts" setup>
import {computed, reactive, ref} from 'vue'
import {NButton, useDialog, useMessage} from 'naive-ui'
import {Plus, RefreshCw, Shield, ShieldCheck, ShieldOff} from 'lucide-vue-next'
import {model} from '@/bridge/models'
import {MonitorFirewallAction} from '@/bridge'
import ModalFrame from '@/components/common/ModalFrame.vue'
import MonitorDataTable, {type MonitorColumn} from './MonitorDataTable.vue'

const props = defineProps<{
  connId: string
  firewall: model.FirewallInfo
  pins: string[]
  loading?: boolean
  unavailable?: boolean
}>()
const emit = defineEmits<{'toggle-pin': [key: string]; changed: []}>()
const message = useMessage()
const dialog = useDialog()
const busy = ref(false)

const typeLabel = computed(() => {
  const t = (props.firewall?.type || '').toLowerCase()
  return ({firewalld: 'firewalld', ufw: 'UFW', iptables: 'iptables', nftables: 'nftables'} as Record<string, string>)[t] || t || '未知'
})
const editable = computed(() => ['firewalld', 'ufw', 'iptables', 'nftables'].includes((props.firewall?.type || '').toLowerCase()))

const columns: MonitorColumn[] = [
  {key: 'name', label: '名称/规则', width: 150, text: (r: model.FirewallRule) => r.name || r.id || '-'},
  {key: 'enabled', label: '状态', width: 66, align: 'center', text: (r: model.FirewallRule) => r.enabled ? '启用' : '停用'},
  {key: 'port', label: '端口', width: 110, text: (r: model.FirewallRule) => r.port || '-'},
  {key: 'protocol', label: '协议', width: 80, align: 'center', text: (r: model.FirewallRule) => (r.protocol || 'any').toUpperCase()},
  {key: 'direction', label: '方向', width: 80, align: 'center', text: (r: model.FirewallRule) => r.direction === 'outbound' ? '出站' : '入站'},
  {key: 'action', label: '动作', width: 80, align: 'center', text: (r: model.FirewallRule) => r.action || '-'},
  {key: 'source', label: '来源', width: 130, text: (r: model.FirewallRule) => r.source || 'any'},
  {key: 'raw', label: '原始规则', width: 220, text: (r: model.FirewallRule) => r.raw || '-'},
  {key: 'ops', label: '操作', width: 110, sortable: false}
]
const keyOf = (r: model.FirewallRule) => r.id || r.raw || `${r.name}:${r.port}`

const editOpen = ref(false)
const editMode = ref<'add' | 'edit'>('add')
const form = reactive({name: '', port: '', protocol: 'tcp', direction: 'inbound', action: 'allow', source: ''})
const rawRule = ref('')

function openAdd() {
  editMode.value = 'add'
  form.name = ''
  form.port = ''
  form.protocol = 'tcp'
  form.direction = 'inbound'
  form.action = 'allow'
  form.source = ''
  rawRule.value = ''
  editOpen.value = true
}
function openEdit(row: model.FirewallRule) {
  editMode.value = 'edit'
  form.name = row.name || ''
  form.port = row.port || ''
  form.protocol = row.protocol || 'tcp'
  form.direction = row.direction || 'inbound'
  form.action = row.action || 'allow'
  form.source = row.source || ''
  rawRule.value = row.raw || ''
  editOpen.value = true
}

function buildRule(): model.FirewallRule {
  return new model.FirewallRule({
    id: editMode.value === 'edit' ? rawRule.value : '',
    name: form.name.trim(),
    port: form.port.trim(),
    protocol: form.protocol,
    direction: form.direction,
    action: form.action,
    source: form.source.trim(),
    enabled: true,
    raw: rawRule.value
  })
}

function submitRule() {
  const rule = buildRule()
  if (rule.protocol !== 'service' && !rule.port && !form.name) {
    message.warning('请填写端口或服务名')
    return
  }
  if (form.protocol === 'service' && !form.name) {
    message.warning('请填写服务名称')
    return
  }
  dialog.warning({
    title: editMode.value === 'add' ? '添加防火墙规则' : '修改防火墙规则',
    content: `将在 ${typeLabel.value} 中${editMode.value === 'add' ? '添加' : '修改'}规则: ${rule.name || rule.port}/${rule.protocol} ${rule.action}, 确定继续?`,
    positiveText: '确认',
    negativeText: '取消',
    onPositiveClick: () => runAction(editMode.value === 'add' ? 'add' : 'update', rule, true).then((ok) => {
      if (ok !== false) editOpen.value = false
    })
  })
}

function deleteRule(row: model.FirewallRule) {
  dialog.warning({
    title: '删除防火墙规则',
    content: `确定删除规则「${row.name || row.port || row.id}」?`,
    positiveText: '删除',
    negativeText: '取消',
    onPositiveClick: () => runAction('delete', row, true)
  })
}

async function runAction(action: string, rule: model.FirewallRule, confirmed = false): Promise<boolean | void> {
  busy.value = true
  try {
    const out = await MonitorFirewallAction(props.connId, props.firewall.type, action, rule, confirmed)
    if (out) message.success(out.slice(0, 300))
    else message.success('操作已完成')
    emit('changed')
    return true
  } catch (e) {
    message.error(String(e))
    return false
  } finally {
    busy.value = false
  }
}

function confirmAction(action: string, title: string, text: string) {
  dialog.warning({
    title,
    content: text,
    positiveText: '确认',
    negativeText: '取消',
    onPositiveClick: () => runAction(action, buildRule(), true)
  })
}
</script>

<template>
  <div class="flex h-[470px] flex-col">
    <!-- 类型/状态与操作 -->
    <div class="mb-2 flex flex-wrap items-center gap-2 rounded-md border border-line bg-raised/50 px-2.5 py-2">
      <Shield :size="16" :class="firewall?.running ? 'text-success' : 'text-text-dim'"/>
      <div>
        <div class="text-[12px] font-semibold text-text-main">{{ typeLabel }} 防火墙</div>
        <div class="text-[10px]" :class="firewall?.running ? 'text-success' : 'text-warn'">
          状态: {{ firewall?.status || '未知' }}
        </div>
      </div>
      <span class="ml-2 text-[10px] text-text-dim">{{ firewall?.message || `共 ${firewall?.rules?.length || 0} 条规则` }}</span>
      <div class="ml-auto flex items-center gap-1">
        <button class="flex items-center gap-1 rounded px-1.5 py-0.5 text-[10px] text-text-sub hover:bg-white/10" :disabled="busy" @click="emit('changed')">
          <RefreshCw :size="11"/>刷新
        </button>
        <button v-if="editable" class="flex items-center gap-1 rounded px-1.5 py-0.5 text-[10px] text-primary hover:bg-primary/10" :disabled="busy" @click="openAdd">
          <Plus :size="11"/>添加规则
        </button>
        <button v-if="editable" class="rounded px-1.5 py-0.5 text-[10px] text-text-sub hover:bg-white/10" :disabled="busy" @click="confirmAction('reload', '重载防火墙', '确认重载防火墙规则?')">重载</button>
        <button v-if="editable" class="rounded px-1.5 py-0.5 text-[10px] text-text-sub hover:bg-white/10" :disabled="busy" @click="confirmAction('save', '保存防火墙规则', '确认保存当前防火墙规则到持久化配置?')">保存</button>
        <button v-if="editable && firewall?.type !== 'iptables' && firewall?.type !== 'nftables'" class="flex items-center gap-1 rounded px-1.5 py-0.5 text-[10px]" :class="firewall?.running ? 'text-warn hover:bg-warn/10' : 'text-success hover:bg-success/10'" :disabled="busy" @click="confirmAction(firewall?.running ? 'disable' : 'enable', firewall?.running ? '停用防火墙' : '启用防火墙', firewall?.running ? '停用防火墙可能暴露服务端口, 确认继续?' : '确认启用防火墙?')">
          <component :is="firewall?.running ? ShieldOff : ShieldCheck" :size="11"/>{{ firewall?.running ? '停用' : '启用' }}
        </button>
      </div>
    </div>

    <div v-if="unavailable || firewall?.type === 'unknown'" class="py-10 text-center text-xs text-text-dim">
      {{ firewall?.message || '该主机未检测到可用防火墙或当前账号无权限' }}
    </div>
    <MonitorDataTable
      v-else
      table-id="firewall"
      :columns="columns"
      :rows="firewall?.rules || []"
      :row-key="keyOf"
      :pins="pins"
      :loading="loading"
      search-placeholder="搜索规则/端口/协议/来源…"
      pin-title="置顶该规则"
      empty-text="暂无防火墙规则"
      max-height="320px"
      @toggle-pin="(k: string) => emit('toggle-pin', k)"
    >
      <template #cell-enabled="{row}">
        <span class="rounded px-1 text-[10px]" :class="row.enabled ? 'bg-success/15 text-success' : 'bg-line/50 text-text-dim'">{{ row.enabled ? '启用' : '停用' }}</span>
      </template>
      <template #cell-action="{row}">
        <span class="rounded px-1 text-[10px]" :class="['allow', 'accept'].includes((row.action || '').toLowerCase()) ? 'bg-success/15 text-success' : 'bg-danger/15 text-danger'">{{ row.action }}</span>
      </template>
      <template #cell-ops="{row}">
        <span class="flex items-center gap-0.5" @click.stop>
          <button class="rounded px-1 py-0.5 text-[10px] text-text-sub hover:bg-white/10" :disabled="busy" @click="openEdit(row)">编辑</button>
          <button class="rounded px-1 py-0.5 text-[10px] text-danger hover:bg-danger/10" :disabled="busy" @click="deleteRule(row)">删除</button>
        </span>
      </template>
    </MonitorDataTable>

    <!-- 规则编辑弹窗 -->
    <ModalFrame v-model:show="editOpen" :title="editMode === 'add' ? '添加防火墙规则' : '修改防火墙规则'" :width="440">
      <div class="space-y-2 text-[11px]">
        <div class="text-[10px] text-text-dim">防火墙类型: {{ typeLabel }} (当前账号权限, 不做 sudo 提权)</div>
        <div class="flex gap-2">
          <label class="flex-1">
            <span class="text-text-dim">规则/服务名称</span>
            <input v-model="form.name" class="h-7 w-full rounded border border-line bg-canvas px-2 text-[12px] text-text-main outline-none" placeholder="可选, 如 ssh / web"/>
          </label>
          <label class="w-[120px]">
            <span class="text-text-dim">协议</span>
            <select v-model="form.protocol" class="h-7 w-full rounded border border-line bg-canvas px-2 text-[12px] text-text-main outline-none">
              <option value="tcp">TCP</option>
              <option value="udp">UDP</option>
              <option value="icmp">ICMP</option>
              <option value="all">全部</option>
              <option value="service">服务名</option>
            </select>
          </label>
        </div>
        <div class="flex gap-2">
          <label class="flex-1">
            <span class="text-text-dim">端口(单个或范围, 如 8080 / 8000:8010)</span>
            <input v-model="form.port" class="h-7 w-full rounded border border-line bg-canvas px-2 text-[12px] text-text-main outline-none" placeholder="如 8080 或 8000:8010"/>
          </label>
          <label class="w-[110px]">
            <span class="text-text-dim">方向</span>
            <select v-model="form.direction" class="h-7 w-full rounded border border-line bg-canvas px-2 text-[12px] text-text-main outline-none">
              <option value="inbound">入站</option>
              <option value="outbound">出站</option>
            </select>
          </label>
          <label class="w-[110px]">
            <span class="text-text-dim">动作</span>
            <select v-model="form.action" class="h-7 w-full rounded border border-line bg-canvas px-2 text-[12px] text-text-main outline-none">
              <option value="allow">允许</option>
              <option value="deny">拒绝</option>
              <option value="reject">拒绝(回包)</option>
              <option value="drop">丢弃</option>
              <option value="limit">限速</option>
            </select>
          </label>
        </div>
        <label class="block">
          <span class="text-text-dim">来源地址(可选, 如 192.168.1.0/24)</span>
          <input v-model="form.source" class="h-7 w-full rounded border border-line bg-canvas px-2 text-[12px] text-text-main outline-none" placeholder="留空表示任意来源"/>
        </label>
        <div v-if="editMode === 'edit'" class="rounded border border-line/60 bg-canvas/40 px-2 py-1 text-[10px] text-text-dim">
          修改/删除将基于原规则: {{ rawRule || '(无原始规则)' }}
        </div>
      </div>
      <template #footer>
        <NButton size="small" @click="editOpen = false">取消</NButton>
        <NButton size="small" type="primary" :loading="busy" @click="submitRule">保存规则</NButton>
      </template>
    </ModalFrame>
  </div>
</template>
