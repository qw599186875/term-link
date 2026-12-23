<script lang="ts" setup>
/**
 * SSH 会话代理浏览器启动弹窗(可拖动)。
 * 首次点击「浏览器」按钮需二次确认; 后端探测到服务器禁止 TCP 转发时, 切换为
 * exec 兼容模式确认页(提示合规风险), 用户再次确认后才启用。
 */
import {computed, ref, watch} from 'vue'
import {NButton, NRadioButton, NRadioGroup, useMessage} from 'naive-ui'
import {Globe, Info, ShieldAlert} from 'lucide-vue-next'
import {BrowserOpen} from '@/bridge'
import ModalFrame from '@/components/common/ModalFrame.vue'
import {useUiStore} from '@/stores/ui'
import {showOpError} from '@/utils/opError'

const props = defineProps<{show: boolean; sessionId: string; targetLabel?: string}>()
const emit = defineEmits<{'update:show': [v: boolean]}>()

const message = useMessage()
const ui = useUiStore()
/** 弹窗阶段: confirm 普通确认 / exec 服务器禁止转发时的兼容模式确认 */
const stage = ref<'confirm' | 'exec'>('confirm')
const busy = ref(false)
/** 后端返回的服务器拒绝原因 */
const execReason = ref('')
/** 浏览器 profile 模式: session 会话独立 / global 系统日常浏览器 profile */
const profileMode = ref<'session' | 'global'>('session')

/** 全局设置中浏览器选择显示名(可在 全局设置 → 浏览器 中修改)。 */
const browserChoiceLabel = computed(() => {
  const agent = (ui.settings?.browserAgent || 'edge').toLowerCase()
  switch (agent) {
    case 'chrome':
      return 'Google Chrome'
    case '360':
      return '360 浏览器（极速/安全）'
    case 'custom':
      return ui.settings?.browserCustomPath
        ? `自定义（${ui.settings.browserCustomPath}）`
        : '自定义（未配置路径）'
    default:
      return 'Microsoft Edge'
  }
})

watch(
  () => props.show,
  (v) => {
    if (!v) return
    stage.value = 'confirm'
    busy.value = false
    execReason.value = ''
    // 默认 profile 模式取全局设置; 弹窗内可单次切换。
    profileMode.value = ui.settings?.browserProfileMode === 'global' ? 'global' : 'session'
  }
)

/** 启动/关闭中禁止通过关闭按钮/遮罩中断请求 */
function onUpdateShow(v: boolean) {
  if (!v && busy.value) return
  emit('update:show', v)
}

/** 兼容模式远端后端显示名 */
function backendLabel(b?: string): string {
  switch (b) {
    case 'python3':
      return '远端 Python 3'
    case 'python':
      return '远端 Python'
    case 'helper':
      return '内置小工具'
    default:
      return ''
  }
}

/** 调用后端打开浏览器; allowExec=false 先探测, 需要兼容模式时切到 exec 确认页。 */
async function start(allowExec: boolean) {
  if (!props.sessionId || busy.value) return
  busy.value = true
  try {
    const res = await BrowserOpen(props.sessionId, allowExec, profileMode.value)
    if (res?.needExecConfirm && !allowExec) {
      execReason.value = res.message || '服务器拒绝 direct-tcpip 转发'
      stage.value = 'exec'
      return
    }
    const st = res?.status
    emit('update:show', false)
    if (st?.running) {
      const mode = st.mode === 'exec'
        ? `exec 兼容模式${st.backend ? '（' + backendLabel(st.backend) + '）' : ''}`
        : '直连转发'
      const profile = st.profileMode === 'global' ? '日常 profile' : '会话独立 profile'
      const browser = st.browser ? `${st.browser} · ` : ''
      message.success(`浏览器已打开：${browser}${mode}，${profile}`)
    } else {
      message.success('浏览器已打开')
    }
  } catch (e) {
    emit('update:show', false)
    showOpError('打开代理浏览器失败', e, {target: props.targetLabel || props.sessionId})
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <ModalFrame
    :show="props.show"
    :title="stage === 'exec' ? '启用 exec 兼容模式' : 'SSH 代理浏览器'"
    :width="520"
    @update:show="onUpdateShow"
  >
    <div class="space-y-2.5 text-xs leading-5">
      <div class="flex items-center gap-1.5 text-text-sub">
        <Globe :size="14" class="text-primary"/>
        <span class="font-semibold">目标会话</span>
        <span class="min-w-0 flex-1 truncate text-text-dim">{{ props.targetLabel || props.sessionId }}</span>
      </div>

      <template v-if="stage === 'confirm'">
        <div class="space-y-1 rounded border border-line/60 bg-raised/30 p-2.5">
          <div class="text-text-main">
            将打开系统浏览器（当前选择：{{ browserChoiceLabel }}，可在 全局设置 → 浏览器 中修改），浏览器窗口的所有网页流量都经当前 SSH 会话代理，由服务器出站访问目标地址。
          </div>
          <div class="text-[11px] text-text-dim">
            关闭浏览器窗口后本地代理自动停止。SSH 经代理/跳板建立时同样适用。
          </div>
        </div>

        <div class="space-y-1.5 rounded border border-line/60 bg-raised/30 p-2.5">
          <div class="text-[11px] font-semibold text-text-sub">浏览器配置（profile）</div>
          <NRadioGroup v-model:value="profileMode" size="small" :disabled="busy">
            <NRadioButton value="session">会话独立 profile（推荐）</NRadioButton>
            <NRadioButton value="global">全局（日常浏览器 profile）</NRadioButton>
          </NRadioGroup>
          <div v-if="profileMode === 'session'" class="text-[11px] leading-4 text-text-dim">
            每个 SSH 会话使用数据目录下独立配置目录（保留内网系统登录态），不影响日常浏览器。
          </div>
          <div v-else class="space-y-1 rounded border border-warn/40 bg-warn/10 px-2 py-1.5 text-[11px] leading-4 text-warn">
            <div>
              将直接使用所选浏览器的日常 profile（不传 --user-data-dir）。该浏览器的所有流量（包括书签同步、扩展、后台标签）都会经当前 SSH 会话出口；关闭浏览器窗口后本地代理自动回收。
            </div>
            <div>
              请先完全退出目标浏览器再打开，否则新窗口会复用现有实例导致代理参数不生效（运行中会被拦截并提示先完全退出）。
            </div>
            <div>
              360 浏览器对 --proxy-server 的支持需在本机实测，若不生效请改用会话独立 profile 或自定义浏览器路径。
            </div>
          </div>
        </div>
        <div class="flex items-start gap-1.5 text-[11px] text-text-dim">
          <Info :size="12" class="mt-0.5 shrink-0 text-primary"/>
          <span>浏览器以空白页启动，直接在地址栏输入要访问的地址即可。</span>
        </div>
      </template>

      <template v-else>
        <div class="space-y-1 rounded border border-warn/40 bg-warn/10 p-2.5">
          <div class="flex items-center gap-1.5 font-semibold text-warn">
            <ShieldAlert :size="14"/> 当前服务器禁止 TCP 转发
          </div>
          <div class="break-all text-[11px] text-text-sub">{{ execReason }}</div>
        </div>
        <div class="space-y-1 rounded border border-line/60 bg-raised/30 p-2.5">
          <div class="text-text-main">
            启用 exec 兼容模式后，将在当前 SSH 会话上新增一条 exec 通道并启动远端临时代理：优先使用远端 Python 3（不落地文件），没有 Python 3 时上传内置小工具到 ~/.cache/termlink 运行。
          </div>
          <div class="text-[11px] text-warn">
            注意：此方式经 exec 通道实现代理，绕过了 sshd 的 TCP 转发限制，请确认已获得服务器管理方授权。
          </div>
        </div>
      </template>
    </div>

    <template #footer>
      <NButton size="small" :disabled="busy" @click="onUpdateShow(false)">取消</NButton>
      <NButton v-if="stage === 'confirm'" size="small" type="primary" :loading="busy" @click="start(false)">
        <template #icon><Globe :size="12"/></template>
        打开浏览器
      </NButton>
      <NButton v-else size="small" type="warning" :loading="busy" @click="start(true)">
        <template #icon><ShieldAlert :size="12"/></template>
        启用 exec 兼容模式
      </NButton>
    </template>
  </ModalFrame>
</template>
