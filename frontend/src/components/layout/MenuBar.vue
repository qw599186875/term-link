<script lang="ts" setup>
import {useMessage} from 'naive-ui'
import {ChevronDown, Globe, Keyboard, Layout, Monitor, Network, Server, Settings, Terminal} from 'lucide-vue-next'

const message = useMessage()
const emit = defineEmits<{action: [action: string]}>()

/** 已接入功能的菜单项 label → action key。 */
const actionMap: Record<string, string> = {
  'SSH 隧道': 'tools-tunnel',
  '网络工具': 'tools-network',
  '远程监控': 'tools-monitor',
  '内置服务器': 'tools-server',
  '锁定数据': 'crypto-lock',
  '主密码管理…': 'crypto-setup',
  '退出': 'app-quit'
}

interface MenuItem {
  label?: string
  hint?: string
  divider?: boolean
  icon?: typeof Terminal
}

interface Menu {
  key: string
  label: string
  icon?: typeof Terminal
  items: MenuItem[]
}

const menus: Menu[] = [
  {
    key: 'terminal',
    label: '终端',
    icon: Terminal,
    items: [
      {label: '新建 SSH 会话', hint: 'Ctrl+T'},
      {label: '本地终端', hint: 'Cmd/PowerShell/WSL'},
      {label: '批量执行', hint: '向多 SSH 会话发送'},
      {divider: true},
      {label: '关闭当前标签', hint: 'Ctrl+W'},
      {label: '退出', hint: 'Alt+F4'}
    ]
  },
  {
    key: 'session',
    label: '会话夹',
    icon: Layout,
    items: [
      {label: '新建会话…', hint: 'Ctrl+N'},
      {label: '新建文件夹…'},
      {label: '导入/导出…'},
      {divider: true},
      {label: '快速连接', hint: 'Ctrl+K'}
    ]
  },
  {
    key: 'tools',
    label: '工具',
    icon: Server,
    items: [
      {label: '内置服务器', icon: Server, hint: 'HTTP/FTP/SSH/Cron…'},
      {label: '网络工具', icon: Network, hint: 'Ping/Traceroute/Nslookup'},
      {label: '远程监控', icon: Monitor, hint: 'CPU/内存/进程'},
      {label: '宏管理', icon: Keyboard, hint: '录制与回放'},
      {label: 'SSH 隧道', icon: Globe, hint: 'Local/Remote/Dynamic'}
    ]
  },
  {
    key: 'view',
    label: '查看',
    icon: Monitor,
    items: [
      {label: '切换暗色/亮色', hint: '主题'},
      {label: '字体大小…'},
      {divider: true},
      {label: '显示/隐藏左侧面板', hint: 'Ctrl+B'}
    ]
  },
  {
    key: 'settings',
    label: '设置',
    icon: Settings,
    items: [
      {label: '全局设置…', hint: '主题/语言/加密/X11/监控'},
      {label: '主密码管理…', hint: '启用/修改/移除'},
      {label: '锁定数据', hint: '主密码上锁'},
      {label: '密钥管理…'},
      {label: '数据目录…'}
    ]
  },
  {
    key: 'help',
    label: '帮助',
    icon: Globe,
    items: [
      {label: '关于 TermLink…'},
      {label: '检查更新…'}
    ]
  }
]

function onPick(m: Menu, item: MenuItem) {
  if (item.divider) return
  if (item.label && actionMap[item.label]) {
    emit('action', actionMap[item.label])
    return
  }
  message.info(`${m.label} → ${item.label}（待后续里程碑接入）`)
}
</script>

<template>
  <div class="flex h-[30px] shrink-0 items-center border-b border-line bg-raised px-2 text-xs">
    <div v-for="m in menus" :key="m.key" class="group relative">
      <button
        class="flex h-full items-center gap-1 px-2 text-text-sub transition-colors hover:bg-white/10 hover:text-text-main"
      >
        <component v-if="m.icon" :is="m.icon" :size="13" class="opacity-70"/>
        {{ m.label }}
        <ChevronDown :size="11" class="opacity-50"/>
      </button>
      <div
        class="invisible absolute left-0 top-[30px] z-[900] min-w-[200px] rounded-lg border border-line bg-raised p-1 opacity-0 shadow-2xl shadow-black/50 transition-all group-hover:visible group-hover:opacity-100"
      >
        <template v-for="(it, i) in m.items" :key="i">
          <div v-if="it.divider" class="my-1 border-t border-line"/>
          <button
            v-else
            class="flex w-full items-center justify-between rounded-md px-2 py-1.5 text-left text-text-main transition-colors hover:bg-primary/10 hover:text-primary"
            @click="onPick(m, it)"
          >
            <span>{{ it.label }}</span>
            <span class="ml-3 text-[11px] text-text-dim">{{ it.hint || '' }}</span>
          </button>
        </template>
      </div>
    </div>
    <div class="ml-auto flex items-center gap-2 text-text-dim">
      <span>运维终端 · Windows 优先</span>
    </div>
  </div>
</template>