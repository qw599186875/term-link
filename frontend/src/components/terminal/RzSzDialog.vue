<script lang="ts" setup>
/**
 * SSH rz/sz 文件传输弹窗。
 * 优先使用远端 lrzsz 原生 ZMODEM；远端未安装或传输失败时后端自动回退 SFTP 通道并返回实际方式。
 */
import {reactive, ref, watch} from 'vue'
import {NButton, NInput, useMessage} from 'naive-ui'
import {ArrowDownToLine, ArrowUpFromLine, CheckCircle2, Info, LoaderCircle, RefreshCw} from 'lucide-vue-next'
import {SshRzUpload, SshSzDownload, SshZmodemCheck} from '@/bridge'
import {model} from '@/bridge/models'
import ModalFrame from '@/components/common/ModalFrame.vue'

const props = defineProps<{show: boolean; connectionId: string; targetLabel?: string}>()
const emit = defineEmits<{'update:show': [v: boolean]}>()

const message = useMessage()
const checking = ref(false)
const check = ref<model.ZmodemCheck | null>(null)
const upBusy = ref(false)
const downBusy = ref(false)
const result = ref<model.ZmodemTransferResult | null>(null)
const form = reactive({remoteDir: '~', remoteFile: ''})

watch(
  () => props.show,
  async (v) => {
    if (!v) return
    result.value = null
    await runCheck()
  }
)

async function runCheck() {
  if (!props.connectionId) return
  checking.value = true
  try {
    check.value = (await SshZmodemCheck(props.connectionId)) ?? null
  } catch (e) {
    check.value = null
    message.error(`检测失败：${String(e)}`)
  } finally {
    checking.value = false
  }
}

function fmtBytes(n: number): string {
  if (!n || n < 1024) return `${n || 0} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  if (n < 1024 * 1024 * 1024) return `${(n / 1024 / 1024).toFixed(2)} MB`
  return `${(n / 1024 / 1024 / 1024).toFixed(2)} GB`
}

async function upload() {
  if (upBusy.value || downBusy.value) return
  upBusy.value = true
  try {
    const res = await SshRzUpload(props.connectionId, form.remoteDir.trim())
    if (!res) return
    result.value = res
    message.success(res.message || '上传完成')
  } catch (e) {
    message.error(`上传失败：${String(e)}`)
  } finally {
    upBusy.value = false
  }
}

async function download() {
  if (upBusy.value || downBusy.value) return
  if (!form.remoteFile.trim()) return message.warning('请输入要下载的远端文件路径')
  downBusy.value = true
  try {
    const res = await SshSzDownload(props.connectionId, form.remoteFile.trim())
    if (!res) return
    result.value = res
    message.success(res.message || '下载完成')
  } catch (e) {
    message.error(`下载失败：${String(e)}`)
  } finally {
    downBusy.value = false
  }
}
</script>

<template>
  <ModalFrame
    :show="props.show"
    title="rz / sz 文件传输"
    :width="540"
    max-height="76vh"
    @update:show="emit('update:show', $event)"
  >
    <div class="space-y-3 text-xs">
      <div class="flex items-center gap-2">
        <span class="text-text-dim">目标会话：</span>
        <span class="min-w-0 flex-1 truncate font-semibold text-text-main">{{ props.targetLabel || props.connectionId }}</span>
        <NButton size="tiny" secondary :loading="checking" @click="runCheck">
          <template #icon><RefreshCw :size="11"/></template>
          重新检测
        </NButton>
      </div>

      <!-- 远端 lrzsz 检测 -->
      <div class="flex items-center gap-2 rounded border border-line/60 bg-raised/30 px-2 py-1.5 text-[11px]">
        <LoaderCircle v-if="checking" :size="12" class="animate-spin text-text-dim"/>
        <Info v-else :size="12" class="text-primary"/>
        <template v-if="check">
          <span class="text-text-sub">远端 lrzsz：</span>
          <span :class="check.hasRz ? 'text-primary' : 'text-text-dim'">rz {{ check.hasRz ? '可用' : '未安装' }}</span>
          <span class="text-text-dim">·</span>
          <span :class="check.hasSz ? 'text-primary' : 'text-text-dim'">sz {{ check.hasSz ? '可用' : '未安装' }}</span>
          <span class="ml-auto text-text-dim">
            {{ check.hasRz || check.hasSz ? '优先使用原生 ZMODEM，失败自动回退 SFTP' : '将自动使用 SFTP 通道传输' }}
          </span>
        </template>
        <span v-else class="text-text-dim">正在检测远端 lrzsz 可用性…</span>
      </div>

      <!-- 上传 (rz) -->
      <div class="rounded border border-line/60 p-2.5">
        <div class="mb-1.5 flex items-center gap-1.5 font-semibold text-text-main">
          <ArrowUpFromLine :size="13" class="text-primary"/>
          上传文件到服务器（rz）
        </div>
        <div class="flex items-center gap-1.5">
          <label class="flex min-w-0 flex-1 items-center gap-1 text-[11px] text-text-dim">
            远端目录
            <NInput
              v-model:value="form.remoteDir"
              size="small"
              placeholder="默认 ~ (家目录)"
              :disabled="upBusy || downBusy"
            />
          </label>
          <NButton size="small" type="primary" :loading="upBusy" :disabled="downBusy" @click="upload">
            选择本地文件并上传
          </NButton>
        </div>
        <div class="mt-1 text-[10px] text-text-dim">
          ZMODEM 使用远端 {{ check?.hasRz ? 'rz' : 'rz(未安装→SFTP)' }}；回退 SFTP 时同名文件将被覆盖。
        </div>
      </div>

      <!-- 下载 (sz) -->
      <div class="rounded border border-line/60 p-2.5">
        <div class="mb-1.5 flex items-center gap-1.5 font-semibold text-text-main">
          <ArrowDownToLine :size="13" class="text-primary"/>
          从服务器下载文件（sz）
        </div>
        <div class="flex items-center gap-1.5">
          <label class="flex min-w-0 flex-1 items-center gap-1 text-[11px] text-text-dim">
            远端文件
            <NInput
              v-model:value="form.remoteFile"
              size="small"
              placeholder="如 /var/log/syslog 或 ~/data.tar.gz"
              :disabled="upBusy || downBusy"
              @keydown.enter="download"
            />
          </label>
          <NButton size="small" type="primary" :loading="downBusy" :disabled="upBusy" @click="download">
            选择保存位置并下载
          </NButton>
        </div>
        <div class="mt-1 text-[10px] text-text-dim">
          ZMODEM 使用远端 {{ check?.hasSz ? 'sz' : 'sz(未安装→SFTP)' }}；支持 ~/ 路径。
        </div>
      </div>

      <!-- 传输结果 -->
      <div v-if="result" class="rounded border border-primary/40 bg-primary/10 p-2.5">
        <div class="flex items-center gap-1.5 font-semibold text-primary">
          <CheckCircle2 :size="13"/>
          传输完成
          <span
            class="rounded border px-1 text-[10px]"
            :class="result.mode === 'zmodem' ? 'border-primary/50 text-primary' : 'border-amber-400/50 text-amber-400'"
          >
            {{ result.mode === 'zmodem' ? '原生 ZMODEM' : 'SFTP 回退' }}
          </span>
          <span class="ml-auto text-[11px] text-text-sub">{{ fmtBytes(result.bytes) }}</span>
        </div>
        <div v-if="result.message" class="mt-1 text-[11px] text-text-sub">{{ result.message }}</div>
        <div class="mt-1 break-all font-mono text-[10px] leading-4 text-text-dim">
          <div>本地：{{ result.localPath }}</div>
          <div>远端：{{ result.remotePath }}</div>
        </div>
      </div>
    </div>
  </ModalFrame>
</template>
