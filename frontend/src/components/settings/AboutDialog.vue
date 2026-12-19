<script lang="ts" setup>
/** 关于 TermLink 弹窗(可拖动): 版本与功能概览。 */
import {reactive} from 'vue'
import {NButton, NModal} from 'naive-ui'
import {OpenExternalURL} from '@/bridge'

const props = defineProps<{show: boolean}>()
const emit = defineEmits<{'update:show': [v: boolean]}>()

const drag = reactive({x: 0, y: 0, active: false, sx: 0, sy: 0})
const version = '0.1.0-dev'

const protocols = ['SSH', 'SFTP', 'Telnet', '串口', '本地终端', 'RDP', 'FTP', 'SFTP 独立会话']
// 作者与对外入口: 仓库地址与公众号名称统一在此维护, 避免多处硬编码。
const repositories = [
  {label: 'Gitee', url: 'https://gitee.com/juede/term-link'},
  {label: 'GitHub', url: 'https://github.com/qw599186875/term-link'},
]
const officialAccount = '觉得烦死'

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
      class="flex w-[420px] flex-col overflow-hidden rounded-lg border border-line bg-panel shadow-2xl shadow-black/50"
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
          <div class="text-[18px] font-semibold tracking-wide text-primary">TermLink</div>
          <div class="text-[11px] text-text-dim">运维终端 · Windows 优先 · 版本 {{ version }}</div>
        </div>
        <div class="text-[11px] text-text-sub leading-5">
          集会话管理、多协议终端、文件传输、隧道、监控与内置服务器于一体的桌面运维工具。
        </div>
        <div class="flex flex-wrap gap-1">
          <span v-for="p in protocols" :key="p" class="rounded border border-line px-1.5 py-0.5 text-[10px] text-text-dim">{{ p }}</span>
        </div>
        <div class="space-y-1 border-t border-line pt-2 text-[10px] text-text-dim">
          <div class="flex flex-wrap items-center gap-x-2 gap-y-1">
            <span>Wails + Go + Vue 3 + xterm.js · 作者 觉得烦死</span>
            <button
              v-for="repo in repositories"
              :key="repo.label"
              class="text-primary hover:underline"
              @click="openRepository(repo.url)"
            >{{ repo.label }}</button>
          </div>
          <div>微信公众号：{{ officialAccount }}</div>
        </div>
      </div>
      <div class="flex h-11 shrink-0 items-center justify-end border-t border-line px-3">
        <n-button size="small" type="primary" @click="emit('update:show', false)">关闭</n-button>
      </div>
    </div>
  </n-modal>
</template>
