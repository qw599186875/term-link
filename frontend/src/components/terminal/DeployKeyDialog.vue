<script lang="ts" setup>
/**
 * SSH 会话内一键部署托管公钥到服务器 ~/.ssh/authorized_keys。
 * 打开后自动检查公钥是否已存在：已存在时提示是否覆盖，不存在时提示是否继续部署。
 */
import {computed, ref, watch} from 'vue'
import {NButton, NSelect, useDialog, useMessage} from 'naive-ui'
import {CheckCircle2, ClipboardCopy, KeyRound, RefreshCw, ShieldAlert, ShieldCheck, UploadCloud} from 'lucide-vue-next'
import {ClipboardSetText, KeyList, SshDeployKey, SshDeployKeyCheck} from '@/bridge'
import {model} from '@/bridge/models'
import ModalFrame from '@/components/common/ModalFrame.vue'
import {buildDeployKeyCommand} from '@/utils/keyDeployCommand'

const props = defineProps<{show: boolean; connectionId: string; targetLabel?: string}>()
const emit = defineEmits<{'update:show': [v: boolean]}>()

const message = useMessage()
const dialog = useDialog()

const keys = ref<model.KeyMeta[]>([])
const selectedId = ref('')
const loading = ref(false)
const checking = ref(false)
const deploying = ref(false)
const check = ref<model.KeyDeployCheck | null>(null)

const keyOptions = computed(() => keys.value.map((k) => ({
  label: `${k.name || '(未命名)'} · ${k.keyType}${k.publicOnly ? ' · 仅公钥' : ''}`,
  value: k.id
})))
const selected = computed(() => keys.value.find((k) => k.id === selectedId.value) || null)
/** 复制命令用的部署脚本: 末尾会校验公钥是否部署成功, 无法解析公钥时为空。 */
const deployCommand = computed(() => {
  const k = selected.value
  return k ? buildDeployKeyCommand(k.publicKey || '', k.comment || '') : ''
})

/** 复制部署命令: 供用户直接粘贴到服务器终端执行(只读操作, 无需二次确认)。 */
async function copyCommand() {
  const cmd = deployCommand.value
  if (!cmd) {
    message.warning('当前公钥内容无法生成部署命令')
    return
  }
  try {
    const ok = await ClipboardSetText(cmd)
    if (ok) message.success('部署命令已复制, 可粘贴到服务器终端执行(末尾会提示是否部署成功)')
    else message.error('复制失败, 请检查系统剪贴板权限')
  } catch (e) {
    message.error(`复制失败：${String(e)}`)
  }
}

watch(
  () => props.show,
  async (v) => {
    if (!v) return
    check.value = null
    await loadKeys()
  }
)

watch(selectedId, (id) => {
  if (props.show && id) void runCheck()
})

async function loadKeys() {
  loading.value = true
  try {
    const prev = selectedId.value
    keys.value = (await KeyList()) ?? []
    if (!keys.value.some((k) => k.id === selectedId.value)) {
      selectedId.value = keys.value.length ? keys.value[0].id : ''
    }
    if (!selectedId.value) {
      check.value = null
    } else if (selectedId.value === prev) {
      // 选中项未变化时 watch 不触发, 手动检查一次
      await runCheck()
    }
  } catch (e) {
    message.error(String(e))
  } finally {
    loading.value = false
  }
}

async function runCheck() {
  if (!props.connectionId || !selectedId.value) return
  checking.value = true
  try {
    check.value = (await SshDeployKeyCheck(props.connectionId, selectedId.value)) ?? null
  } catch (e) {
    check.value = null
    message.error(`检查失败：${String(e)}`)
  } finally {
    checking.value = false
  }
}

function deploy() {
  const k = selected.value
  const c = check.value
  if (!k || !c) return
  const overwrite = c.exists
  dialog.warning({
    title: overwrite ? '覆盖部署公钥' : '部署公钥',
    content: overwrite
      ? `公钥「${k.name}」已存在于 ${c.username ? c.username + '@' : ''}${c.host || '服务器'} 的 ${c.path}（匹配 ${c.matches} 处）。\n是否覆盖部署？将移除相同公钥行后重新写入。`
      : `公钥「${k.name}」尚未部署到 ${c.username ? c.username + '@' : ''}${c.host || '服务器'} 的 ${c.path}。\n是否继续部署？`,
    positiveText: overwrite ? '覆盖部署' : '继续部署',
    negativeText: '取消',
    onPositiveClick: async () => {
      deploying.value = true
      try {
        await SshDeployKey(props.connectionId, k.id, overwrite)
        message.success(overwrite ? '公钥已覆盖部署' : '公钥部署成功')
        await runCheck()
      } catch (e) {
        message.error(`部署失败：${String(e)}`)
      } finally {
        deploying.value = false
      }
    }
  })
}
</script>

<template>
  <ModalFrame
    :show="props.show"
    title="部署公钥到服务器"
    :width="500"
    max-height="72vh"
    @update:show="emit('update:show', $event)"
  >
    <div class="space-y-3 text-xs">
      <div class="flex items-center gap-1.5 text-text-sub">
        <KeyRound :size="14" class="text-primary"/>
        <span class="font-semibold">目标会话</span>
        <span class="min-w-0 flex-1 truncate text-text-dim">{{ props.targetLabel || props.connectionId }}</span>
      </div>

      <label class="block">
        <span class="text-[11px] text-text-dim">选择托管密钥</span>
        <NSelect
          v-model:value="selectedId"
          :options="keyOptions"
          size="small"
          :loading="loading"
          :disabled="checking || deploying"
          placeholder="请选择密钥"
        />
      </label>

      <div v-if="!keys.length && !loading" class="rounded border border-line/60 bg-raised/30 px-2 py-2 text-[11px] text-text-dim">
        暂无托管密钥，请先在「设置 → 密钥管理」中生成或导入。
      </div>

      <div v-if="selected" class="rounded border border-line/60 bg-canvas/30 p-2">
        <div class="flex items-center gap-2">
          <span class="font-semibold text-text-main">{{ selected.name }}</span>
          <span class="rounded border border-line px-1 text-[10px] text-text-dim">{{ selected.keyType }}</span>
          <span v-if="selected.publicOnly" class="rounded border border-line px-1 text-[10px] text-text-dim">仅公钥</span>
          <span class="ml-auto text-[10px] text-text-dim">{{ selected.fingerprint }}</span>
        </div>
        <pre class="mt-1 max-h-16 overflow-auto whitespace-pre-wrap break-all font-mono text-[10px] leading-4 text-text-dim">{{ selected.publicKey }}</pre>
      </div>

      <!-- 手动部署命令: 复制后粘贴到服务器终端执行, 末尾自动校验公钥是否部署成功 -->
      <div v-if="selected" class="rounded border border-line/60 bg-canvas/30 p-2">
        <div class="flex items-center gap-2">
          <span class="text-[11px] font-semibold text-text-sub">手动部署命令</span>
          <span class="text-[10px] text-text-dim">粘贴到服务器终端执行, 末尾输出「公钥部署成功」</span>
          <NButton size="tiny" secondary class="ml-auto" :disabled="!deployCommand" @click="copyCommand">
            <template #icon><ClipboardCopy :size="11"/></template>
            复制命令
          </NButton>
        </div>
        <pre v-if="deployCommand" class="mt-1 max-h-24 overflow-auto whitespace-pre-wrap break-all font-mono text-[10px] leading-4 text-text-dim">{{ deployCommand }}</pre>
        <div v-else class="mt-1 text-[10px] text-warn">公钥内容无法解析, 不能生成部署命令</div>
      </div>

      <!-- 检查结果 -->
      <div v-if="checking" class="flex items-center gap-1.5 text-[11px] text-text-dim">
        <RefreshCw :size="12" class="animate-spin"/>正在检查服务器 authorized_keys…
      </div>
      <div
        v-else-if="check"
        class="rounded border p-2.5"
        :class="check.exists
          ? 'border-amber-400/40 bg-amber-400/10'
          : 'border-primary/40 bg-primary/10'"
      >
        <div class="flex items-center gap-1.5 font-semibold" :class="check.exists ? 'text-amber-400' : 'text-primary'">
          <ShieldAlert v-if="check.exists" :size="14"/>
          <ShieldCheck v-else :size="14"/>
          {{ check.exists ? '公钥已存在于服务器' : '公钥尚未部署到服务器' }}
        </div>
        <div class="mt-1 grid grid-cols-2 gap-x-3 gap-y-0.5 text-[11px] text-text-sub">
          <span>主机：{{ check.host || '—' }}</span>
          <span>用户：{{ check.username || '—' }}</span>
          <span class="col-span-2">文件：{{ check.path }}</span>
          <span v-if="check.exists">匹配数量：{{ check.matches }} 处</span>
        </div>
        <div class="mt-1.5 text-[11px] text-text-dim">
          {{ check.exists
            ? '如需重新写入，可点击「覆盖部署」，将先移除相同公钥行再追加（仅使用当前登录账号权限）。'
            : '点击「继续部署」将把公钥追加到服务器 authorized_keys（仅使用当前登录账号权限）。' }}
        </div>
      </div>
      <div v-else-if="selected && !loading" class="text-[11px] text-text-dim">
        点击「重新检查」检测服务器上是否已存在该公钥。
      </div>
    </div>

    <template #footer>
      <NButton size="small" secondary :loading="checking" :disabled="!selectedId || deploying" @click="runCheck">
        <template #icon><RefreshCw :size="12"/></template>
        重新检查
      </NButton>
      <NButton size="small" @click="emit('update:show', false)">关闭</NButton>
      <NButton
        v-if="check"
        size="small"
        type="primary"
        :loading="deploying"
        :disabled="!selectedId || checking"
        @click="deploy"
      >
        <template #icon>
          <CheckCircle2 v-if="check.exists" :size="12"/>
          <UploadCloud v-else :size="12"/>
        </template>
        {{ check.exists ? '覆盖部署' : '继续部署' }}
      </NButton>
    </template>
  </ModalFrame>
</template>
