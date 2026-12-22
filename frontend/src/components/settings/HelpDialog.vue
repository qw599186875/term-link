<script lang="ts" setup>
/**
 * 使用说明弹窗(可拖动)。
 * 左侧目录 + 搜索过滤, 右侧展示各功能模块说明; 快捷键直接复用 utils/shortcuts 注册表。
 */
import {computed, ref, watch} from 'vue'
import {BookOpen, Search} from 'lucide-vue-next'
import {NInput} from 'naive-ui'
import ModalFrame from '@/components/common/ModalFrame.vue'
import {APP_SHORTCUTS} from '@/utils/shortcuts'

const props = defineProps<{show: boolean}>()
const emit = defineEmits<{'update:show': [v: boolean]}>()

interface HelpSection {
  id: string
  title: string
  keywords: string
  paragraphs: string[]
  bullets?: string[]
}

const shortcutDesc: Record<string, string> = {
  'terminal-new-ssh': '新建 SSH 会话',
  'terminal-close-tab': '关闭当前标签(活动连接需确认)',
  'terminal-multiexec': '批量执行模式',
  'terminal-multi-paste': '多窗口模式下同步粘贴到同组窗口',
  'session-new': '新建会话',
  'session-quick': '快速连接(不保存会话)',
  'view-toggle-left': '显示/隐藏左侧面板',
  'app-quit': '退出应用(有活动会话时确认)'
}

const sectionDefs: HelpSection[] = [
  {
    id: 'session',
    title: '会话管理',
    keywords: '会话 树 文件夹 导入 导出 快速连接 悬停 标签 分屏',
    paragraphs: [
      '左侧会话树按文件夹组织 SSH / Telnet / RDP / VNC / 串口 / FTP 会话, 支持拖拽排序、搜索、收藏与标签色。',
      '鼠标悬停在会话上会显示简要信息卡片(名称、类型、地址/端口、用户名、分组等)。',
      '会话配置支持认证方式(密码/公钥/键盘交互)、全局凭据引用、登录脚本、代理跳板、自动提权(sudo/su)、串口参数与 SFTP 起始目录。'
    ],
    bullets: [
      '新建/编辑会话: 左侧选择会话大类(终端/文件传输/远程桌面), 右侧顶部选择具体会话类型, 下方填写配置。',
      '右键会话可复制、编辑、删除(需二次确认)、发起连接等。',
      '支持会话导入/导出(JSON), 数据目录可在「设置 → 数据目录」查看或迁移。'
    ]
  },
  {
    id: 'terminal',
    title: '终端与快捷键',
    keywords: '终端 快捷键 复制 粘贴 查找 分屏 高亮 本地 cmd powershell wsl git bash cygwin',
    paragraphs: [
      '终端基于 xterm.js, 支持分屏、多标签、查找(Ctrl+Shift+F)、复制全部输出、保存输出到文件、关键字高亮与命令补全建议。',
      '终端右键菜单提供复制/粘贴/全选/查找/清屏/滚动到底部/保存输出, SSH 已连接时还提供部署公钥入口。',
      'SSH 已连接时右上角提供「部署公钥」与「监控」快捷按钮; 右键菜单还可触发重新连接。',
      '本地终端支持 cmd、PowerShell、WSL、Git Bash、Cygwin(取决于本机安装情况)。'
    ]
  },
  {
    id: 'batch',
    title: '批量执行与多窗口',
    keywords: '批量 多窗口 同步输入 多重粘贴',
    paragraphs: [
      '「终端 → 批量执行」可向多台会话下发同一批命令并汇总结果。',
      '「批量执行模式」可将多个已打开终端编组, 在一个窗口输入时同步发送到同组窗口; 支持多重粘贴到同组窗口, 退出前请确认。'
    ]
  },
  {
    id: 'sftp',
    title: 'SFTP 与文件传输',
    keywords: 'sftp 文件 上传 下载 编辑 权限 rz sz zmodem 拖拽 传输',
    paragraphs: [
      'SSH 会话右侧默认打开 SFTP 面板, 支持目录浏览、上传/下载、拖拽传输、新建文件夹、重命名、删除、修改权限(含递归)与内置编辑器。',
      '鼠标悬停在文件行会显示名称、类型、大小、修改时间、权限、所属用户:组与完整路径。',
      '传输任务显示在传输抽屉中, 可查看进度/速度/错误并重试或取消。',
      'SSH 终端支持 rz/sz 文件传输入口: 优先使用远端 lrzsz(ZMODEM), 远端未安装时自动回退到 SFTP 通道, 界面会提示实际传输方式。'
    ]
  },
  {
    id: 'editor',
    title: '内置编辑器',
    keywords: '编辑器 高亮 格式化 换行 行号 跳转 字号 codemirror 保存 冲突',
    paragraphs: [
      'SFTP 双击文本文件在内置编辑器中打开, 支持语法高亮、语言切换、自动换行(逻辑折行且行号不变)、格式化、字号调整与跳转行号。',
      '编辑内容支持自动保存与手动保存; 若文件在远端被其他程序修改, 会提示冲突处理策略, 避免静默覆盖。',
      '独立编辑子窗口同样提供完整的工具栏与保存/冲突处理能力。'
    ]
  },
  {
    id: 'tools',
    title: '隧道与网络工具',
    keywords: '隧道 端口转发 网络工具 ping traceroute nslookup dns whois 端口检测 端口扫描 IP 扫描 HTTP',
    paragraphs: [
      '「工具 → SSH 隧道」管理本地/远程/动态端口转发, 基于 SSH 连接建立加密通道。',
      '「工具 → 网络工具」集成 Ping、Traceroute、Nslookup、DNS 查询、WHOIS、端口检测、HTTP 探测。',
      '新增端口扫描(并发探测指定端口范围, 最多 4096 个端口)与 IP 扫描(支持单 IP、CIDR 与起止范围, 最多 4096 个地址)。',
      '新增本机端口转发: 监听本地地址并转发至目标 TCP 地址, 可查看运行状态与连接数, 停止前会二次确认。'
    ]
  },
  {
    id: 'monitor',
    title: '远程监控',
    keywords: '监控 性能 CPU 内存 磁盘 网卡 端口 防火墙 进程 服务 docker 系统 IPMI 硬件 置顶 列宽 排序',
    paragraphs: [
      'SSH 连接后可在右上角开启监控并打开独立监控窗口, 主窗口底部保留简版监控条; 也可从「工具 → 远程监控」选择会话打开独立监控窗口。监控详情采集在独立窗口中进行, 关闭窗口即停止该窗口采样。',
      '监控中心按标签页拆分: 性能(左侧指标切换 + 自绘面积折线图)、进程、端口、磁盘、网卡、防火墙、服务、Docker、系统信息(含硬件设备与 IPMI)。',
      '进程页过滤在远端执行(先过滤后截断, 覆盖全部进程); 支持复制命令行、发送到当前 SSH 终端、结束进程(SIGTERM)与强制结束(SIGKILL), 危险操作需二次确认; 系统关键进程与关键系统服务(sshd/systemd-journald/NetworkManager 等)由后端强制保护, 禁止结束或停止/重启/改配置。',
      '网卡/磁盘/端口/防火墙列表统一支持搜索、排序、列宽拖拽、列顺序调整与多行置顶, 布局偏好本地持久化, 置顶项随会话保存。',
      '磁盘管理支持挂载/卸载/格式化/添加/删除/扩容; 防火墙支持添加/修改/删除规则、保存、重载与启停。所有破坏性操作需二次确认, 仅使用当前登录账号权限, 非 root 时会返回明确权限提示。'
    ]
  },
  {
    id: 'keys',
    title: '密钥与凭据管理',
    keywords: '密钥 公钥 私钥 凭据 导入 导出 部署 authorized_keys 口令 注释 指纹',
    paragraphs: [
      '「设置 → 密钥管理」支持生成 ed25519/RSA 密钥(可设置私钥口令与注释), 私钥使用 OpenSSH 格式加密保存。',
      '导入支持文本粘贴与本地文件两种来源, 自动识别私钥(PEM/OpenSSH, 可带口令)与公钥(仅公钥条目), 并可设置/沿用注释。',
      '详情页支持编辑名称与注释、查看/复制/导出公钥与私钥、删除(二次确认)以及通过密码登录部署公钥。',
      'SSH 终端右上角「部署公钥」会先检查当前会话服务器 ~/.ssh/authorized_keys 中公钥是否存在: 已存在时询问是否覆盖部署, 不存在时询问是否继续部署, 仅使用当前登录账号权限。'
    ]
  },
  {
    id: 'settings',
    title: '设置与皮肤',
    keywords: '设置 皮肤 主题 颜色 字体 数据目录 主密码 锁定 更新 关于',
    paragraphs: [
      '「设置 → 全局设置」包含 SSH 默认参数、终端字体与高亮规则、监控间隔、主机密钥校验开关等。',
      '皮肤支持色系深/浅预设与自定义主色; 界面颜色统一使用全局变量, 切换皮肤后保持一致。终端区域使用独立终端配色, 不随皮肤变化。',
      '主密码可加密保存敏感数据, 支持锁定与解锁; 数据目录可查看并迁移。'
    ]
  }
]

const query = ref('')
const activeId = ref(sectionDefs[0].id)
const shortcuts = APP_SHORTCUTS.map((s) => ({label: s.label, desc: shortcutDesc[s.action] || s.action}))

const filtered = computed(() => {
  const q = query.value.trim().toLowerCase()
  if (!q) return sectionDefs
  return sectionDefs.filter((s) => {
    const text = [s.title, s.keywords, ...s.paragraphs, ...(s.bullets || [])].join(' ').toLowerCase()
    return text.includes(q)
  })
})

const active = computed(() => filtered.value.find((s) => s.id === activeId.value) || filtered.value[0] || null)

watch(filtered, (list) => {
  if (list.length && !list.some((s) => s.id === activeId.value)) activeId.value = list[0].id
})
watch(() => props.show, (v) => {
  if (v) query.value = ''
})
</script>

<template>
  <ModalFrame
    :show="props.show"
    title="使用说明"
    :width="780"
    max-height="78vh"
    @update:show="emit('update:show', $event)"
  >
    <div class="flex h-[480px] gap-2">
      <!-- 左侧目录 -->
      <div class="flex w-[176px] shrink-0 flex-col gap-1.5">
        <NInput v-model:value="query" size="small" placeholder="搜索功能/快捷键…" clearable>
          <template #prefix><Search :size="12" class="text-text-dim"/></template>
        </NInput>
        <div class="min-h-0 flex-1 overflow-y-auto rounded border border-line/60 bg-raised/30 p-1">
          <button
            v-for="s in filtered"
            :key="s.id"
            class="mb-0.5 flex w-full items-center gap-1.5 rounded px-2 py-1.5 text-left text-xs transition-colors"
            :class="active?.id === s.id ? 'bg-primary/15 font-semibold text-primary' : 'text-text-sub hover:bg-white/5 hover:text-text-main'"
            @click="activeId = s.id"
          >
            <BookOpen :size="12" class="shrink-0 opacity-70"/>
            <span class="min-w-0 flex-1 truncate">{{ s.title }}</span>
          </button>
          <div v-if="!filtered.length" class="px-2 py-6 text-center text-[11px] text-text-dim">没有匹配的章节</div>
        </div>
      </div>

      <!-- 右侧内容 -->
      <div class="min-w-0 flex-1 overflow-y-auto rounded border border-line/60 bg-canvas/30 p-3">
        <template v-if="active">
          <div class="mb-2 flex items-center gap-2 border-b border-line/50 pb-2">
            <BookOpen :size="15" class="text-primary"/>
            <span class="text-sm font-semibold text-text-main">{{ active.title }}</span>
          </div>
          <div class="space-y-2 text-xs leading-5 text-text-sub">
            <p v-for="(p, i) in active.paragraphs" :key="i">{{ p }}</p>
            <ul v-if="active.bullets?.length" class="ml-4 list-disc space-y-1">
              <li v-for="(b, i) in active.bullets" :key="i">{{ b }}</li>
            </ul>
          </div>
          <!-- 快捷键表 -->
          <template v-if="active.id === 'terminal'">
            <div class="mt-3 mb-1 text-[11px] font-semibold text-text-sub">应用快捷键</div>
            <table class="w-full text-left text-[11px]">
              <tbody>
                <tr v-for="s in shortcuts" :key="s.label + s.desc" class="border-b border-line/30">
                  <td class="w-[140px] py-1 pr-2 font-mono text-text-main">{{ s.label }}</td>
                  <td class="py-1 text-text-sub">{{ s.desc }}</td>
                </tr>
                <tr class="border-b border-line/30">
                  <td class="py-1 pr-2 font-mono text-text-main">Ctrl+Shift+C / V</td>
                  <td class="py-1 text-text-sub">终端内复制选区 / 粘贴</td>
                </tr>
                <tr class="border-b border-line/30">
                  <td class="py-1 pr-2 font-mono text-text-main">Ctrl+Shift+F</td>
                  <td class="py-1 text-text-sub">终端内查找</td>
                </tr>
                <tr class="border-b border-line/30">
                  <td class="py-1 pr-2 font-mono text-text-main">Ctrl+Space</td>
                  <td class="py-1 text-text-sub">手动触发命令/路径候选补全</td>
                </tr>
                <tr>
                  <td class="py-1 pr-2 font-mono text-text-main">Enter / R / S</td>
                  <td class="py-1 text-text-sub">会话停止遮罩下: 关闭标签 / 重新连接 / 保存输出</td>
                </tr>
              </tbody>
            </table>
          </template>
        </template>
        <div v-else class="flex h-full items-center justify-center text-xs text-text-dim">
          输入关键词搜索使用说明
        </div>
      </div>
    </div>
  </ModalFrame>
</template>
