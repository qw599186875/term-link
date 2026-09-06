<script lang="ts" setup>
import {computed} from 'vue'
import {Construction, TerminalSquare, Wrench} from 'lucide-vue-next'
import type {TabPane} from '@/stores/tab'

const props = defineProps<{pane: TabPane}>()

const PROTOCOL_INFO: Record<string, {name: string; desc: string}> = {
  rdp: {name: '远程桌面 RDP', desc: 'Windows 远程桌面(mstsc + cmdkey) — 引擎接入中'},
  vnc: {name: '远程桌面 VNC', desc: 'VNC(RFB) 客户端 — 引擎接入中'},
  ftp: {name: '文件传输 FTP', desc: 'FTP 文件管理面板 — 引擎接入中'},
  sftp: {name: '文件传输 SFTP', desc: '独立 SFTP 会话(不附带终端) — 引擎接入中'},
  mosh: {name: '移动终端 Mosh', desc: 'Mosh 会话 — 引擎接入中'},
  http: {name: 'HTTP', desc: 'HTTP 服务 — 内置服务器接入中'},
  tftp: {name: 'TFTP', desc: 'TFTP 服务 — 内置服务器接入中'},
  iperf: {name: '网络性能 iperf', desc: 'iperf 服务 — 内置服务器接入中'},
  cron: {name: '计划任务 Cron', desc: '定时任务服务 — 内置服务器接入中'},
  external: {name: '外部服务', desc: '外部程序 — 内置服务器接入中'}
}

const info = computed(() => {
  const pr = props.pane.protocol || ''
  const m = PROTOCOL_INFO[pr]
  if (m) return m
  return {name: pr.toUpperCase() || '未知名协议', desc: '该协议的独立视图尚未接入'}
})

const root = computed(() => {
  if (props.pane.kind === 'local') return '本地终端'
  if (props.pane.kind === 'session') return '会话'
  return props.pane.kind
})
</script>

<template>
  <div class="flex h-full w-full flex-col items-center justify-center gap-3 bg-[#0A0E13] p-6 text-center">
    <Construction :size="40" class="text-text-dim"/>
    <div class="text-sm font-semibold text-text-main">{{ info.name }}</div>
    <div class="flex items-center gap-1.5 rounded bg-raised px-2.5 py-1 text-[11px] text-text-sub">
      <TerminalSquare :size="12"/>
      {{ root }} · {{ pane.title }}
    </div>
    <div class="max-w-[420px] text-xs leading-6 text-text-dim">{{ info.desc }}</div>
    <div class="flex items-center gap-1 text-[11px] text-text-dim">
      <Wrench :size="11"/>
      已按协议分发(不再误发 SSH), 视图实现将随后续里程碑补充
    </div>
  </div>
</template>
