<script lang="ts" setup>
import {computed, ref} from 'vue'
import {
  Activity, ArrowRight, BookOpen, Folder, Globe, Keyboard, Rocket, Server,
  Shield, Star, Terminal
} from 'lucide-vue-next'
import {useMessage} from 'naive-ui'
import {useSessionStore} from '@/stores/session'
import {useTabStore} from '@/stores/tab'
import {uid} from '@/utils/uid'

const session = useSessionStore()
const tabStore = useTabStore()
const message = useMessage()

function startLocal(shell: string) {
  tabStore.openTab({
    kind: 'local',
    title: shell === 'powershell' ? 'PowerShell' : '本地终端 · cmd',
    sessionId: uid(),
    shell
  })
}

const protoColor: Record<string, string> = {
  ssh: '#2DD4BF',
  telnet: '#60A5FA',
  rdp: '#F87171',
  vnc: '#FBBF24',
  serial: '#7C5CFF',
  ftp: '#34D399'
}

const recent = computed(() =>
  [...session.sessions]
    .sort((a, b) => (a.createdAt < b.createdAt ? 1 : -1))
    .slice(0, 6)
)

const stats = computed(() => [
  {label: '会话', value: session.sessions.length},
  {label: '命令', value: session.commands.length},
  {label: '宏', value: session.macros.length},
  {label: '笔记', value: session.notes.length},
  {label: '收藏', value: session.starred.length}
])

const features = [
  {icon: Terminal, name: '本地终端', desc: 'cmd / PowerShell / WSL / Cygwin'},
  {icon: Folder, name: 'SFTP 面板', desc: '双栏文件浏览与传输队列'},
  {icon: Activity, name: '远程监控', desc: 'CPU / 内存 / 进程实时采集'},
  {icon: Globe, name: '隧道', desc: 'Local / Remote / Dynamic(SOCKS)'},
  {icon: Keyboard, name: '宏录制', desc: 'SSH 键盘输入录制回放'},
  {icon: BookOpen, name: '笔记', desc: 'Markdown / 富文本 / 预览'},
  {icon: Shield, name: '密钥管理', desc: '生成 / 导入 / 一键部署'},
  {icon: Server, name: '内置服务器', desc: 'HTTP / FTP / TFTP / Cron 等 9 类'}
]

const comingTip = '后续里程碑开放, 敬请期待'
const showTip = ref('')
function tip(name: string) {
  showTip.value = name
  message.info(`${name} — ${comingTip}`)
}
</script>

<template>
  <div class="h-full w-full overflow-y-auto bg-canvas">
    <div class="mx-auto max-w-[880px] px-8 py-10">
      <!-- Hero -->
      <div class="relative overflow-hidden rounded-2xl border border-line bg-gradient-to-br from-panel via-raised to-panel p-7">
        <div class="pointer-events-none absolute -right-20 -top-24 h-64 w-64 rounded-full bg-primary/10 blur-3xl"/>
        <div class="pointer-events-none absolute -bottom-24 -left-16 h-56 w-56 rounded-full bg-accent/10 blur-3xl"/>
        <div class="relative">
          <div class="flex items-center gap-2 text-[13px] font-semibold tracking-widest text-primary">
            <Rocket :size="15"/> TERMLINK
          </div>
          <h1 class="mt-3 text-2xl font-semibold leading-tight">
            连接从这里开始
          </h1>
          <p class="mt-2 max-w-[560px] leading-6 text-text-sub">
            面向运维的专业终端 —— 支持 SSH / Telnet / 串口 / RDP / VNC / FTP,
            内置 SFTP 文件管理、宏、笔记、隧道与服务器监控。
          </p>
          <div class="mt-5 flex items-center gap-3">
            <button
              class="flex items-center gap-2 rounded-md bg-primary px-4 py-1.5 text-[13px] font-medium text-white shadow-lg shadow-primary/20 transition hover:bg-primary/85"
              @click="tip('会话管理')"
            >
              新建会话 <ArrowRight :size="14"/>
            </button>
            <button
              class="flex items-center gap-2 rounded-md border border-line bg-white/5 px-4 py-1.5 text-[13px] text-text-sub transition hover:border-primary/40 hover:text-text-main"
              @click="startLocal('cmd')"
            >
              <Terminal :size="14"/> 本地终端
            </button>
          </div>
        </div>
      </div>

      <!-- 统计 -->
      <div class="mt-5 grid grid-cols-5 gap-3">
        <div
          v-for="s in stats"
          :key="s.label"
          class="rounded-lg border border-line bg-panel px-4 py-3 text-center"
        >
          <div class="text-lg font-semibold">{{ s.value }}</div>
          <div class="mt-0.5 text-[11px] text-text-dim">{{ s.label }}</div>
        </div>
      </div>

      <!-- 最近会话 -->
      <div class="mt-6 flex items-center gap-2 text-[13px] font-semibold">
        <Star :size="14" class="text-warn"/> 最近会话
      </div>
      <div
        v-if="recent.length"
        class="mt-3 grid grid-cols-3 gap-3"
      >
        <button
          v-for="r in recent"
          :key="r.id"
          class="group flex items-center gap-3 rounded-lg border border-line bg-panel p-3 text-left transition hover:border-primary/40"
          @click="tip(r.name)"
        >
          <span
            class="flex h-8 w-8 shrink-0 items-center justify-center rounded-md"
            :style="{background: (protoColor[r.protocol] || '#3D8BFF') + '22', color: protoColor[r.protocol] || '#3D8BFF'}"
          >
            <Terminal :size="15"/>
          </span>
          <span class="min-w-0">
            <span class="tl-ellipsis block text-[13px] font-medium">{{ r.name }}</span>
            <span class="tl-ellipsis block text-[11px] text-text-dim">
              {{ r.protocol.toUpperCase() }} · {{ r.username }}@{{ r.host }}:{{ r.port }}
            </span>
          </span>
        </button>
      </div>
      <div v-else class="mt-3 rounded-lg border border-dashed border-line p-5 text-center text-xs text-text-dim">
        暂无会话 — 从左侧新建或使用顶部快速连接发起 SSH
      </div>

      <!-- 功能矩阵 -->
      <div class="mt-7 flex items-center gap-2 text-[13px] font-semibold">
        <Globe :size="14" class="text-accent"/> 功能预览
      </div>
      <div class="mt-3 grid grid-cols-4 gap-3">
        <div
          v-for="f in features"
          :key="f.name"
          class="cursor-default rounded-lg border border-line bg-panel/60 p-3 transition hover:border-line hover:bg-panel"
        >
          <f.icon :size="16" class="text-primary"/>
          <div class="mt-2 text-[13px] font-medium">{{ f.name }}</div>
          <div class="mt-0.5 text-[11px] leading-4 text-text-dim">{{ f.desc }}</div>
        </div>
      </div>
    </div>
  </div>
</template>
