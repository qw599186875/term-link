<script lang="ts" setup>
import {computed, reactive, ref} from 'vue'
import {NButton, useDialog, useMessage} from 'naive-ui'
import {HardDrive} from 'lucide-vue-next'
import {model} from '@/bridge/models'
import {MonitorDiskAction} from '@/bridge'
import {fmtBytes, pct} from '@/utils/monfmt'
import ModalFrame from '@/components/common/ModalFrame.vue'
import MonitorDataTable, {type MonitorColumn} from './MonitorDataTable.vue'

const props = defineProps<{
  connId: string
  disks: model.DiskInfo[]
  pins: string[]
  loading?: boolean
  unavailable?: boolean
}>()
const emit = defineEmits<{'toggle-pin': [key: string]; changed: []}>()
const message = useMessage()
const dialog = useDialog()

const fsOptions = ['ext4', 'xfs', 'btrfs', 'vfat', 'exfat', 'ntfs', 'iso9660']
const columns: MonitorColumn[] = [
  {key: 'name', label: '名称/设备', width: 170, text: (r: model.DiskInfo) => `${r.name || '-'} (${r.device || '-'})`},
  {key: 'status', label: '状态', width: 82, align: 'center', text: (r: model.DiskInfo) => r.mounted ? '已挂载' : (r.status || '未挂载')},
  {key: 'type', label: '类型', width: 74, align: 'center', text: (r: model.DiskInfo) => r.type || '-'},
  {key: 'fsType', label: '文件系统', width: 86, text: (r: model.DiskInfo) => r.fsType || '-'},
  {key: 'mount', label: '挂载点', width: 130, text: (r: model.DiskInfo) => r.mount || '-'},
  {key: 'totalGb', label: '大小', width: 92, align: 'right', sortVal: (r: model.DiskInfo) => Number(r.totalGb || 0), text: (r: model.DiskInfo) => fmtBytes(Number(r.totalGb || 0) * 1024 ** 3)},
  {key: 'usedGb', label: '已用', width: 92, align: 'right', sortVal: (r: model.DiskInfo) => Number(r.usedGb || 0), text: (r: model.DiskInfo) => fmtBytes(Number(r.usedGb || 0) * 1024 ** 3)},
  {key: 'availGb', label: '剩余', width: 92, align: 'right', sortVal: (r: model.DiskInfo) => Number(r.availGb || 0), text: (r: model.DiskInfo) => fmtBytes(Number(r.availGb || 0) * 1024 ** 3)},
  {key: 'percent', label: '使用率', width: 86, align: 'right', sortVal: (r: model.DiskInfo) => Number(r.percent || 0), text: (r: model.DiskInfo) => r.mounted ? pct(r.percent, 1) : '-'},
  {key: 'uuid', label: 'UUID', width: 150, text: (r: model.DiskInfo) => r.uuid || '-'},
  {key: 'actions', label: '操作', width: 220, sortable: false}
]

const totalGB = computed(() => props.disks.reduce((a, d) => a + Number(d.totalGb || 0), 0))
const usedGB = computed(() => props.disks.reduce((a, d) => a + Number(d.usedGb || 0), 0))
const usedPct = computed(() => totalGB.value > 0 ? (usedGB.value / totalGB.value) * 100 : 0)
const keyOf = (r: model.DiskInfo) => r.device || r.mount || r.name

const mgmtOpen = ref(false)
const busy = ref(false)
const form = reactive({action: 'mount', device: '', mountPoint: '', fsType: 'ext4', confirm: false})
const actionLabels: Record<string, string> = {
  mount: '挂载磁盘', unmount: '卸载磁盘', format: '格式化', add: '添加磁盘/挂载', remove: '删除挂载', expand: '扩容'
}

function openAction(action: string, row?: model.DiskInfo) {
  form.action = action
  form.device = row?.device || ''
  form.mountPoint = row?.mount || ''
  form.fsType = row?.fsType && fsOptions.includes(row.fsType) ? row.fsType : 'ext4'
  form.confirm = false
  if (action === 'unmount' || action === 'expand') form.mountPoint = row?.mount || ''
  mgmtOpen.value = true
}

function submit() {
  if (form.action !== 'unmount' && form.action !== 'expand' && !form.device.trim()) {
    message.warning('请输入设备路径(如 /dev/sdb1)')
    return
  }
  if (['mount', 'unmount', 'add', 'remove'].includes(form.action) && !form.mountPoint.trim()) {
    message.warning('请输入挂载点路径(如 /mnt/data)')
    return
  }
  if (form.action === 'format' && !form.confirm) {
    message.warning('格式化会清空设备数据, 请勾选确认项')
    return
  }
  const action = form.action
  dialog.warning({
    title: `确认${actionLabels[action] || action}`,
    content: action === 'format'
      ? `将格式化设备 ${form.device} 为 ${form.fsType}, 设备上的数据会被清空且不可恢复, 确定继续?`
      : `确认对 ${form.device || form.mountPoint} 执行「${actionLabels[action] || action}」? (需要当前登录账号具备 root 权限)`,
    positiveText: '执行',
    negativeText: '取消',
    onPositiveClick: async () => {
      busy.value = true
      try {
        const out = await MonitorDiskAction(props.connId, action, form.device.trim(), form.mountPoint.trim(), form.fsType, action === 'format' || action === 'remove' ? 'CONFIRM' : '')
        if (out) message.success(out.slice(0, 300))
        else message.success('操作已完成')
        mgmtOpen.value = false
        emit('changed')
      } catch (e) {
        message.error(String(e))
      } finally {
        busy.value = false
      }
    }
  })
}
</script>

<template>
  <div class="flex h-[470px] flex-col">
    <!-- 汇总条 -->
    <div class="mb-2 grid grid-cols-4 gap-2">
      <div class="rounded-md border border-line bg-raised/50 px-2.5 py-2">
        <div class="text-[10px] text-text-dim">总容量</div>
        <div class="text-lg font-semibold text-text-main">{{ fmtBytes(totalGB * 1024 ** 3) }}</div>
      </div>
      <div class="rounded-md border border-line bg-raised/50 px-2.5 py-2">
        <div class="text-[10px] text-text-dim">已用</div>
        <div class="text-lg font-semibold text-warn">{{ fmtBytes(usedGB * 1024 ** 3) }}</div>
      </div>
      <div class="rounded-md border border-line bg-raised/50 px-2.5 py-2">
        <div class="text-[10px] text-text-dim">剩余</div>
        <div class="text-lg font-semibold text-success">{{ fmtBytes((totalGB - usedGB) * 1024 ** 3) }}</div>
      </div>
      <div class="rounded-md border border-line bg-raised/50 px-2.5 py-2">
        <div class="text-[10px] text-text-dim">总使用率</div>
        <div class="text-lg font-semibold text-text-main">{{ pct(usedPct, 1) }}</div>
      </div>
    </div>

    <div class="mb-1.5 flex items-center gap-2">
      <span class="text-[11px] font-semibold text-text-sub">磁盘列表</span>
      <span class="text-[10px] text-text-dim">支持挂载/卸载/格式化/添加/删除/扩容(仅当前账号权限)</span>
      <NButton size="tiny" class="ml-auto" @click="openAction('add')">
        <template #icon><HardDrive :size="11"/></template>
        添加磁盘/挂载
      </NButton>
    </div>
    <div class="mb-2 h-1.5 w-full overflow-hidden rounded bg-overlay/40">
      <div class="h-full rounded bg-warn" :style="{width: Math.min(100, usedPct) + '%'}"/>
    </div>

    <div v-if="unavailable" class="py-8 text-center text-xs text-text-dim">该主机不提供磁盘信息</div>
    <MonitorDataTable
      v-else
      table-id="disks"
      :columns="columns"
      :rows="disks"
      :row-key="keyOf"
      :pins="pins"
      :loading="loading"
      search-placeholder="搜索设备/挂载点/文件系统/UUID…"
      pin-title="置顶该磁盘"
      empty-text="暂无磁盘数据"
      max-height="250px"
      @toggle-pin="(k: string) => emit('toggle-pin', k)"
    >
      <template #cell-status="{row}">
        <span class="rounded px-1 text-[10px]" :class="row.mounted ? 'bg-success/15 text-success' : 'bg-line/50 text-text-dim'">{{ row.mounted ? '已挂载' : (row.status || '未挂载') }}</span>
      </template>
      <template #cell-percent="{row}">
        <span :class="Number(row.percent || 0) > 85 ? 'text-danger' : ''">{{ row.mounted ? pct(row.percent, 1) : '-' }}</span>
      </template>
      <template #cell-actions="{row}">
        <span class="flex items-center gap-0.5" @click.stop>
          <button v-if="!row.mounted" class="rounded px-1 py-0.5 text-[10px] text-primary hover:bg-primary/10" @click="openAction('mount', row)">挂载</button>
          <button v-if="row.mounted" class="rounded px-1 py-0.5 text-[10px] text-warn hover:bg-warn/10" @click="openAction('unmount', row)">卸载</button>
          <button class="rounded px-1 py-0.5 text-[10px] text-text-sub hover:bg-white/10" @click="openAction('format', row)">格式化</button>
          <button v-if="row.mounted" class="rounded px-1 py-0.5 text-[10px] text-danger hover:bg-danger/10" @click="openAction('remove', row)">删除</button>
          <button v-if="row.mounted" class="rounded px-1 py-0.5 text-[10px] text-text-sub hover:bg-white/10" @click="openAction('expand', row)">扩容</button>
        </span>
      </template>
    </MonitorDataTable>

    <ModalFrame v-model:show="mgmtOpen" :title="actionLabels[form.action] || '磁盘管理'" :width="460">
      <div class="space-y-2 text-[11px]">
        <div class="flex gap-2">
          <label class="flex-1">
            <span class="text-text-dim">操作</span>
            <select v-model="form.action" class="h-7 w-full rounded border border-line bg-canvas px-2 text-[12px] text-text-main outline-none">
              <option v-for="(label, key) in actionLabels" :key="key" :value="key">{{ label }}</option>
            </select>
          </label>
          <label class="w-[130px]">
            <span class="text-text-dim">文件系统</span>
            <select v-model="form.fsType" class="h-7 w-full rounded border border-line bg-canvas px-2 text-[12px] text-text-main outline-none">
              <option v-for="f in fsOptions" :key="f" :value="f">{{ f }}</option>
            </select>
          </label>
        </div>
        <label class="block">
          <span class="text-text-dim">设备路径 / 镜像文件(挂载/格式化/扩容必填)</span>
          <input v-model="form.device" class="h-7 w-full rounded border border-line bg-canvas px-2 text-[12px] text-text-main outline-none" placeholder="如 /dev/sdb1 或 /data/disk.img"/>
        </label>
        <label class="block">
          <span class="text-text-dim">挂载点(挂载/卸载/添加/删除必填)</span>
          <input v-model="form.mountPoint" class="h-7 w-full rounded border border-line bg-canvas px-2 text-[12px] text-text-main outline-none" placeholder="如 /mnt/data"/>
        </label>
        <label v-if="form.action === 'format'" class="flex items-center gap-1.5 text-danger">
          <input v-model="form.confirm" type="checkbox" class="accent-danger"/>
          我确认格式化会清空该设备上的全部数据
        </label>
        <div class="rounded border border-line/60 bg-canvas/40 px-2 py-1.5 text-[10px] leading-4 text-text-dim">
          所有操作仅使用当前登录账号权限(不自动 sudo), 需要 root 权限时失败会明确提示; 删除/格式化等操作会再次确认。
        </div>
      </div>
      <template #footer>
        <NButton size="small" @click="mgmtOpen = false">取消</NButton>
        <NButton size="small" type="primary" :loading="busy" @click="submit">执行</NButton>
      </template>
    </ModalFrame>
  </div>
</template>
