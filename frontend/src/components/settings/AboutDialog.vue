<script lang="ts" setup>
/** 关于 TermLink 弹窗(可拖动): 版本、功能概览、作者与公众号二维码。 */
import {reactive, ref, watch} from 'vue'
import {NButton, NModal} from 'naive-ui'
import {AppVersion, OpenExternalURL} from '@/bridge'
import qrImage from '@/assets/official-account-qr.jpg'

const props = defineProps<{show: boolean}>()
const emit = defineEmits<{'update:show': [v: boolean]}>()

const drag = reactive({x: 0, y: 0, active: false, sx: 0, sy: 0})
// 版本号统一从后端读取(与在线更新检查同源), 读取失败时显示占位避免空白。
const version = ref('0.1.0')

const protocols = ['SSH', 'SFTP', 'Telnet', '串口', '本地终端', 'RDP', 'FTP', 'VNC']
// 作者与对外入口: 仓库地址与公众号名称统一在此维护, 避免多处硬编码。
const repositories = [
  {label: 'Gitee 仓库', url: 'https://gitee.com/juede/term-link'},
  {label: 'GitHub 仓库', url: 'https://github.com/qw599186875/term-link'},
]
const officialAccount = '觉得烦死'

watch(
  () => props.show,
  (v) => {
    if (!v) return
    drag.x = 0
    drag.y = 0
    void AppVersion()
      .then((ver) => {
        if (ver) version.value = ver
      })
      .catch(() => undefined)
  },
  {immediate: true}
)

/** 在系统默认浏览器打开仓库链接。 */
function openRepository(url: string) {
  void OpenExternalURL(url)
}

function startDrag(e: MouseEvent) {
  drag.active = true
  drag.sx = e.clientX - drag.x
  drag.sy = e.clientY - drag.y
  window.addEventListener('mousemove', onDrag)
  window.addEventListener('mouseup', endDrag)
}
function onDrag(e: MouseEvent) {
  if (!drag.active) return
  drag.x = e.clientX - drag.sx
  drag.y = e.clientY - drag.sy
}
function endDrag() {
  drag.active = false
  window.removeEventListener('mousemove', onDrag)
  window.removeEventListener('mouseup', endDrag)
}
</script>

<template>
  <n-modal
    :show="props.show"
    :mask-closable="false"
    :auto-focus="false"
    @update:show="(v: boolean) => emit('update:show', v)"
  >
    <div
      class="flex w-[450px] flex-col overflow-hidden rounded-lg border border-line bg-panel shadow-2xl shadow-black/50"
      :style="{transform: `translate(${drag.x}px, ${drag.y}px)`}"
    >
      <div
        class="flex h-9 shrink-0 cursor-move items-center gap-2 border-b border-line bg-raised px-3 select-none"
        @mousedown="startDrag"
      >
        <span class="text-[13px] font-semibold text-text-main">关于 TermLink</span>
        <button class="ml-auto text-text-dim hover:text-text-main" @click="emit('update:show', false)">✕</button>
      </div>

      <div class="space-y-3 p-4">
        <div>
          <div class="flex items-baseline gap-2">
            <span class="text-[20px] font-semibold tracking-wide text-primary">TermLink</span>
            <span class="text-[12px] text-text-dim">版本 {{ version }}</span>
          </div>
          <div class="mt-0.5 text-[12px] text-text-dim">运维终端 · Windows 优先 · 本地优先</div>
        </div>

        <div class="text-[12px] leading-5 text-text-sub">
          集会话管理、多协议终端、文件传输、隧道、监控、插件与内置服务器于一体的桌面运维工具。
        </div>

        <div class="flex flex-wrap gap-1">
          <span
            v-for="p in protocols"
            :key="p"
            class="rounded border border-line px-1.5 py-0.5 text-[11px] text-text-dim"
          >{{ p }}</span>
        </div>

        <!-- 作者、技术栈与仓库: 字号比旧版 10px 放大到 12-13px, 便于阅读 -->
        <div class="space-y-2 border-t border-line pt-3">
          <div class="flex flex-wrap items-center gap-x-2 gap-y-1 text-[12px] text-text-sub">
            <span>Wails + Go + Vue 3 + xterm.js</span>
            <span class="text-text-dim">·</span>
            <span>作者 <span class="font-medium text-text-main">觉得烦死</span></span>
          </div>
          <div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-[13px]">
            <button
              v-for="repo in repositories"
              :key="repo.label"
              class="font-medium text-primary hover:underline"
              @click="openRepository(repo.url)"
            >{{ repo.label }}</button>
          </div>
        </div>

        <!-- 微信公众号二维码 -->
        <div class="flex items-center gap-3 border-t border-line pt-3">
          <img
            :src="qrImage"
            alt="微信公众号「觉得烦死」二维码"
            class="h-[108px] w-[108px] shrink-0 rounded border border-line bg-white p-1"
          >
          <div class="min-w-0 space-y-1">
            <div class="text-[13px] font-medium text-text-main">微信公众号：{{ officialAccount }}</div>
            <div class="text-[12px] leading-5 text-text-dim">扫码关注，获取版本更新、使用说明与运维工具分享。</div>
          </div>
        </div>
      </div>

      <div class="flex h-11 shrink-0 items-center justify-end border-t border-line px-3">
        <n-button size="small" type="primary" @click="emit('update:show', false)">关闭</n-button>
      </div>
    </div>
  </n-modal>
</template>
