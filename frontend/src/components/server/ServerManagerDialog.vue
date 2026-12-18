<script lang="ts" setup>
import {computed, onBeforeUnmount, reactive, ref, watch} from 'vue'
import {NButton, NModal, useDialog, useMessage} from 'naive-ui'
import {Folder, Globe, LayoutGrid, LoaderCircle, Power, Save, Server, Settings, TerminalSquare, Wifi} from 'lucide-vue-next'
import type {Component} from 'vue'
import {ServerList, ServerLogs, ServerRunning, ServerSave, ServerStart, ServerStop, ServerStopAll} from '@/bridge'
import {model} from '@/bridge/models'

type ServerConfig = model.ServerConfig

const props = defineProps<{show: boolean}>()
const emit = defineEmits<{'update:show': [v: boolean]}>()

const message = useMessage()
const dialog = useDialog()

const list = ref<ServerConfig[]>([])
const runningIds = ref<Set<string>>(new Set())
const logMap = ref<Record<string, string[]>>({})
const selectedLog = ref('')
const selectedId = ref<string>('')
let timer: number | undefined

const TYPE_ICON: Record<string, Component> = {
  http: Globe, ftp: Folder, tftp: Folder, ssh: TerminalSquare,
  telnet: TerminalSquare, nfs: Folder, vnc: LayoutGrid, cron: Power, iperf: Wifi
}
// 已接入运行时的类型(SSH 本轮新增; NFS/VNC 暂不接入)
const SUPPORTED = new Set(['http', 'iperf', 'telnet', 'tftp', 'ftp', 'cron', 'ssh'])

const runningCount = computed(() => runningIds.value.size)
const selected = computed<ServerConfig | undefined>(() =>
  list.value.find((s) => s.id === selectedId.value)
)

/** 编辑用副本(避免直接改 list 项导致脏显示, 保存时落盘)。 */
const editing = reactive<Partial<ServerConfig>>({})

watch(selected, (s) => {
  if (s) Object.assign(editing, s)
})

async function refresh() {
  try {
    list.value = (await ServerList()) ?? []
    const ids = (await ServerRunning()) ?? []
    runningIds.value = new Set(ids)
    for (const id of ids) logMap.value[id] = (await ServerLogs(id)) ?? []
    if (!selectedId.value && list.value.length) selectedId.value = list.value[0].id
    if (selectedId.value) {
      const cur = list.value.find((s) => s.id === selectedId.value)
      if (cur) Object.assign(editing, cur)
    }
  } catch (e) {
    /* ignore transient */
  }
}

async function toggle(s: ServerConfig) {
  try {
    if (runningIds.value.has(s.id)) {
      await ServerStop(s.id)
      message.success(`${s.name} 已停止`)
    } else {
      await ServerStart(s.id)
      message.success(`${s.name} 已启动`)
    }
    await refresh()
  } catch (e) {
    message.error(String(e))
  }
}

async function stopAll() {
  try {
    await ServerStopAll()
    message.success('已全部停止')
    await refresh()
  } catch (e) {
    message.error(String(e))
  }
}

/** 保存当前编辑的服务器配置(仅持久化字段, 不影响运行状态)。 */
async function save() {
  if (!editing.id) return
  try {
    await ServerSave({...editing} as ServerConfig)
    message.success(`${editing.name || editing.id} 配置已保存`)
    await refresh()
  } catch (e) {
    message.error(String(e))
  }
}

async function applyAndStart() {
  await save()
  if (!editing.id) return
  if (runningIds.value.has(editing.id)) {
    dialog.warning({
      title: '请先停止',
      content: `${editing.name} 正在运行, 修改后需要先停止再启动才能生效`,
      positiveText: '知道了',
      negativeText: '取消'
    })
    return
  }
  await toggle({...editing} as ServerConfig)
}

function pickDir() {
  // 简化: 不引入额外桥接, 让用户直接粘贴路径; 留扩展位
  message.info('请手动输入目录路径')
}

void pickDir

watch(
  () => props.show,
  (open) => {
    if (open) {
      void refresh()
      timer = window.setInterval(() => void refresh(), 1500)
    } else if (timer) {
      clearInterval(timer)
      timer = undefined
    }
  },
  {immediate: true}
)
onBeforeUnmount(() => {
  if (timer) clearInterval(timer)
})

const TYPE_LABEL: Record<string, string> = {
  tftp: 'TFTP',
  ftp: 'FTP',
  http: 'HTTP',
  ssh: 'SSH/SFTP',
  telnet: 'Telnet',
  nfs: 'NFS',
  vnc: 'VNC',
  cron: 'Cron',
  iperf: 'Iperf'
}
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    style="width: 980px"
    title="内置服务器"
    @update:show="emit('update:show', $event)"
  >
    <!-- 顶部工具栏 -->
    <div class="mb-2 flex items-center gap-2">
      <NButton size="small" :disabled="runningCount === 0" @click="stopAll">
        <LoaderCircle :class="runningCount ? 'mr-1' : 'mr-1'" :size="12"/> 全部停止
      </NButton>
      <NButton size="small" @click="refresh">刷新</NButton>
      <span class="ml-auto text-[11px] text-text-dim">{{ runningCount }}/{{ list.length }} 运行</span>
    </div>

    <!-- 两列布局: 左侧服务器列表 / 右侧配置 -->
    <div class="flex min-h-[400px] gap-3">
      <!-- 左: 服务器列表 -->
      <div class="flex w-[300px] shrink-0 flex-col rounded border border-line/60 bg-raised/40">
        <div class="flex-1 space-y-1 overflow-y-auto p-1">
          <button
            v-for="s in list"
            :key="s.id"
            class="group flex w-full items-center gap-2 rounded px-2 py-1.5 text-left text-xs transition"
            :class="[
              selectedId === s.id
                ? 'bg-primary/15 ring-1 ring-primary/40'
                : 'hover:bg-white/5',
              SUPPORTED.has(s.serverType) || runningIds.has(s.id) ? '' : 'opacity-70'
            ]"
            @click="selectedId = s.id"
            @dblclick="toggle(s)"
          >
            <span
              class="h-2 w-2 shrink-0 rounded-full"
              :class="runningIds.has(s.id) ? 'bg-success shadow-[0_0_6px_var(--tl-success)]' : 'bg-text-dim/40'"
            />
            <component :is="TYPE_ICON[s.serverType] || Server" :size="13" class="shrink-0 text-primary"/>
            <span class="min-w-0 flex-1 truncate text-text-main">{{ s.name }}</span>
            <span class="shrink-0 text-[10px] uppercase text-text-dim">{{ TYPE_LABEL[s.serverType] }}</span>
          </button>
          <div v-if="!list.length" class="py-8 text-center text-xs text-text-dim">未找到内置服务器配置</div>
        </div>
      </div>

      <!-- 右: 配置面板 -->
      <div class="flex min-h-0 min-w-0 flex-1 flex-col rounded border border-line/60">
        <template v-if="selected">
          <div class="flex items-center gap-2 border-b border-line/60 px-3 py-1.5 text-xs">
            <Settings :size="13" class="text-primary"/>
            <span class="font-semibold text-text-main">{{ selected.name }}</span>
            <span class="rounded bg-primary/10 px-1.5 py-0.5 text-[10px] uppercase text-primary">{{ TYPE_LABEL[selected.serverType] }}</span>
            <span class="ml-auto flex items-center gap-1.5">
              <button
                class="rounded px-2 py-0.5 transition"
                :class="runningIds.has(selected.id)
                  ? 'text-warn hover:bg-warn/10'
                  : SUPPORTED.has(selected.serverType) ? 'text-success hover:bg-success/10' : 'cursor-not-allowed text-text-dim'"
                :disabled="!SUPPORTED.has(selected.serverType) && !runningIds.has(selected.id)"
                :title="!SUPPORTED.has(selected.serverType) ? '该类型运行时尚未接入' : runningIds.has(selected.id) ? '停止' : '启动'"
                @click="toggle(selected)"
              >{{ runningIds.has(selected.id) ? '停止' : '启动' }}</button>
              <NButton size="tiny" type="primary" @click="applyAndStart">
                <template #icon><Save :size="12"/></template>保存并启动
              </NButton>
            </span>
          </div>

          <div class="min-h-0 flex-1 space-y-2 overflow-y-auto p-3 text-xs">
            <!-- 通用 -->
            <div class="grid grid-cols-2 gap-2">
              <label class="block">
                <span class="mb-0.5 block text-text-dim">名称</span>
                <input
                  v-model="editing.name"
                  class="w-full rounded border border-line bg-canvas px-2 py-1 text-text-main outline-none focus:border-primary/50"
                />
              </label>
              <label class="block">
                <span class="mb-0.5 block text-text-dim">监听端口</span>
                <input
                  type="number" min="0" max="65535" step="1"
                  :value="editing.port" @input="(e) => (editing.port = Number((e.target as HTMLInputElement).value))"
                  class="w-full rounded border border-line bg-canvas px-2 py-1 text-text-main outline-none focus:border-primary/50"
                />
              </label>
            </div>
            <label class="block">
              <span class="mb-0.5 block text-text-dim">说明</span>
              <input
                v-model="editing.description"
                class="w-full rounded border border-line bg-canvas px-2 py-1 text-text-main outline-none focus:border-primary/50"
                placeholder="可选"
              />
            </label>

            <!-- TFTP -->
            <template v-if="selected.serverType === 'tftp'">
              <div class="mt-2 border-t border-line/60 pt-2">
                <div class="mb-1 text-[10px] font-semibold uppercase tracking-wide text-text-dim">TFTP 设置</div>
                <label class="mb-2 block">
                  <span class="mb-0.5 block text-text-dim">Root 目录</span>
                  <input
                    v-model="editing.tftpRoot"
                    class="w-full rounded border border-line bg-canvas px-2 py-1 text-text-main outline-none focus:border-primary/50"
                  />
                </label>
                <label class="mb-2 block">
                  <span class="mb-0.5 block text-text-dim">监听地址</span>
                  <input
                    v-model="editing.tftpBind"
                    class="w-full rounded border border-line bg-canvas px-2 py-1 text-text-main outline-none focus:border-primary/50"
                    placeholder="0.0.0.0"
                  />
                </label>
                <label class="mb-2 flex items-center gap-2">
                  <input type="checkbox" v-model="editing.tftpShowDownloadOk" class="accent-primary"/>
                  <span>下载成功显示信息</span>
                </label>
                <label class="mb-2 flex items-center gap-2">
                  <input type="checkbox" v-model="editing.tftpShowUploadOk" class="accent-primary"/>
                  <span>上传成功显示信息</span>
                </label>
                <label class="block">
                  <span class="mb-0.5 block text-text-dim">TFTP 缓冲区大小 (字节, 默认 8192)</span>
                  <input
                    type="number" min="512" max="65535" step="512"
                    :value="editing.tftpBufSize" @input="(e) => (editing.tftpBufSize = Number((e.target as HTMLInputElement).value))"
                    class="w-full rounded border border-line bg-canvas px-2 py-1 text-text-main outline-none focus:border-primary/50"
                  />
                </label>
              </div>
            </template>

            <!-- FTP -->
            <template v-if="selected.serverType === 'ftp'">
              <div class="mt-2 border-t border-line/60 pt-2">
                <div class="mb-1 text-[10px] font-semibold uppercase tracking-wide text-text-dim">FTP 设置</div>
                <label class="mb-2 block">
                  <span class="mb-0.5 block text-text-dim">Root 目录</span>
                  <input v-model="editing.ftpRoot" class="w-full rounded border border-line bg-canvas px-2 py-1 text-text-main outline-none focus:border-primary/50"/>
                </label>
                <div class="grid grid-cols-2 gap-2">
                  <label class="block">
                    <span class="mb-0.5 block text-text-dim">用户名</span>
                    <input v-model="editing.ftpUsername" class="w-full rounded border border-line bg-canvas px-2 py-1 text-text-main outline-none focus:border-primary/50"/>
                  </label>
                  <label class="block">
                    <span class="mb-0.5 block text-text-dim">密码</span>
                    <input v-model="editing.ftpPassword" type="password" class="w-full rounded border border-line bg-canvas px-2 py-1 text-text-main outline-none focus:border-primary/50"/>
                  </label>
                </div>
                <div class="mt-2 flex flex-wrap gap-3">
                  <label class="flex items-center gap-1"><input type="checkbox" v-model="editing.ftpAllowAnonymous" class="accent-primary"/> 允许匿名</label>
                  <label class="flex items-center gap-1"><input type="checkbox" v-model="editing.ftpUtf8" class="accent-primary"/> UTF-8</label>
                  <label class="flex items-center gap-1"><input type="checkbox" v-model="editing.ftpPromptBeforeConnect" class="accent-primary"/> 连接前提示</label>
                </div>
              </div>
            </template>

            <!-- HTTP -->
            <template v-if="selected.serverType === 'http'">
              <div class="mt-2 border-t border-line/60 pt-2">
                <div class="mb-1 text-[10px] font-semibold uppercase tracking-wide text-text-dim">HTTP 设置</div>
                <label class="mb-2 block">
                  <span class="mb-0.5 block text-text-dim">Root 目录</span>
                  <input v-model="editing.httpRoot" class="w-full rounded border border-line bg-canvas px-2 py-1 text-text-main outline-none focus:border-primary/50"/>
                </label>
                <label class="mb-2 block">
                  <span class="mb-0.5 block text-text-dim">监听地址</span>
                  <input v-model="editing.httpBind" class="w-full rounded border border-line bg-canvas px-2 py-1 text-text-main outline-none focus:border-primary/50"/>
                </label>
                <div class="flex flex-wrap gap-3">
                  <label class="flex items-center gap-1"><input type="checkbox" v-model="editing.httpDirectoryListing" class="accent-primary"/> 启用目录列表</label>
                  <label class="flex items-center gap-1"><input type="checkbox" v-model="editing.httpEnableTls" class="accent-primary"/> 启用 TLS</label>
                </div>
                <div class="mt-2 flex flex-wrap gap-3">
                  <label class="flex items-center gap-1"><input type="checkbox" v-model="editing.httpBasicAuthEnabled" class="accent-primary"/> Basic Auth</label>
                </div>
                <div v-if="editing.httpBasicAuthEnabled" class="mt-2 grid grid-cols-2 gap-2">
                  <label class="block">
                    <span class="mb-0.5 block text-text-dim">用户名</span>
                    <input v-model="editing.httpBasicAuthUsername" class="w-full rounded border border-line bg-canvas px-2 py-1 text-text-main outline-none focus:border-primary/50"/>
                  </label>
                  <label class="block">
                    <span class="mb-0.5 block text-text-dim">密码</span>
                    <input v-model="editing.httpBasicAuthPassword" type="password" class="w-full rounded border border-line bg-canvas px-2 py-1 text-text-main outline-none focus:border-primary/50"/>
                  </label>
                </div>
              </div>
            </template>

            <!-- SSH/SFTP -->
            <template v-if="selected.serverType === 'ssh'">
              <div class="mt-2 border-t border-line/60 pt-2">
                <div class="mb-1 text-[10px] font-semibold uppercase tracking-wide text-text-dim">SSH/SFTP 设置</div>
                <div class="mb-2 grid grid-cols-2 gap-2">
                  <label class="block">
                    <span class="mb-0.5 block text-text-dim">监听地址</span>
                    <input v-model="editing.sshBind" placeholder="127.0.0.1" class="w-full rounded border border-line bg-canvas px-2 py-1 text-text-main outline-none focus:border-primary/50"/>
                  </label>
                  <label class="block">
                    <span class="mb-0.5 block text-text-dim">用户名</span>
                    <input v-model="editing.sshUsername" placeholder="admin" class="w-full rounded border border-line bg-canvas px-2 py-1 text-text-main outline-none focus:border-primary/50"/>
                  </label>
                  <label class="block">
                    <span class="mb-0.5 block text-text-dim">密码</span>
                    <input v-model="editing.sshPassword" type="password" placeholder="启用密码认证时必填" class="w-full rounded border border-line bg-canvas px-2 py-1 text-text-main outline-none focus:border-primary/50"/>
                  </label>
                  <label class="block">
                    <span class="mb-0.5 block text-text-dim">根目录（SFTP / 命令起始目录）</span>
                    <input v-model="editing.sshRoot" placeholder="留空使用系统临时目录" class="w-full rounded border border-line bg-canvas px-2 py-1 text-text-main outline-none focus:border-primary/50"/>
                  </label>
                </div>
                <div class="flex flex-wrap gap-3">
                  <label class="flex items-center gap-1"><input type="checkbox" v-model="editing.sshAllowPassword" class="accent-primary"/> 允许密码认证</label>
                  <label class="flex items-center gap-1"><input type="checkbox" v-model="editing.sshAllowPubkey" class="accent-primary"/> 允许公钥认证</label>
                </div>
                <div class="mt-2 text-[11px] leading-relaxed text-text-dim">
                  exec 与交互 shell 直连本机 cmd / sh（行模式、无 PTY，仅适合简单命令；不支持 vim/top 等全屏程序）；
                  SFTP 子系统以根目录为界；公钥认证读取 <span class="font-mono">根目录/.ssh/authorized_keys</span>（修改后需重启服务器）。
                  仅用于本机联调，请勿暴露到公网或长期使用默认密码。
                </div>
              </div>
            </template>

            <!-- Telnet -->
            <template v-if="selected.serverType === 'telnet'">
              <div class="mt-2 border-t border-line/60 pt-2">
                <div class="mb-1 text-[10px] font-semibold uppercase tracking-wide text-text-dim">Telnet 设置</div>
                <label class="block">
                  <span class="mb-0.5 block text-text-dim">最大并发连接数</span>
                  <input
                    type="number" min="1" step="1"
                    :value="editing.telnetMaxConn" @input="(e) => (editing.telnetMaxConn = Number((e.target as HTMLInputElement).value))"
                    class="w-full rounded border border-line bg-canvas px-2 py-1 text-text-main outline-none focus:border-primary/50"
                  />
                </label>
              </div>
            </template>

            <!-- NFS -->
            <template v-if="selected.serverType === 'nfs'">
              <div class="mt-2 border-t border-line/60 pt-2">
                <div class="mb-1 text-[10px] font-semibold uppercase tracking-wide text-text-dim">NFS 设置</div>
                <label class="mb-2 block">
                  <span class="mb-0.5 block text-text-dim">共享目录</span>
                  <input v-model="editing.nfsSharedDir" class="w-full rounded border border-line bg-canvas px-2 py-1 text-text-main outline-none focus:border-primary/50"/>
                </label>
                <label class="flex items-center gap-1"><input type="checkbox" v-model="editing.nfsReadOnly" class="accent-primary"/> 只读</label>
              </div>
            </template>

            <!-- VNC -->
            <template v-if="selected.serverType === 'vnc'">
              <div class="mt-2 border-t border-line/60 pt-2">
                <div class="mb-1 text-[10px] font-semibold uppercase tracking-wide text-text-dim">VNC 设置</div>
                <label class="mb-2 block">
                  <span class="mb-0.5 block text-text-dim">密码</span>
                  <input v-model="editing.vncPassword" type="password" class="w-full rounded border border-line bg-canvas px-2 py-1 text-text-main outline-none focus:border-primary/50"/>
                </label>
                <label class="flex items-center gap-1"><input type="checkbox" v-model="editing.vncReadOnly" class="accent-primary"/> 只读</label>
              </div>
            </template>

            <!-- Cron -->
            <template v-if="selected.serverType === 'cron'">
              <div class="mt-2 border-t border-line/60 pt-2">
                <div class="mb-1 text-[10px] font-semibold uppercase tracking-wide text-text-dim">Cron 任务 (JSON 数组)</div>
                <textarea
                  v-model="editing.cronTasks"
                  rows="6"
                  class="w-full rounded border border-line bg-canvas px-2 py-1 font-mono text-[11px] text-text-main outline-none focus:border-primary/50"
                  placeholder='[{"name":"heartbeat","schedule":"@every 30s","command":"echo ok"}]'
                />
                <div class="mt-1 text-[10px] text-text-dim">每条任务含 name / schedule / command 三字段, schedule 支持 @every/标准 cron 表达式</div>
              </div>
            </template>

            <!-- Iperf -->
            <template v-if="selected.serverType === 'iperf'">
              <div class="mt-2 border-t border-line/60 pt-2">
                <div class="mb-1 text-[10px] font-semibold uppercase tracking-wide text-text-dim">Iperf 设置</div>
                <div class="text-text-dim text-[10px]">端口已在上方, 协议 TCP, 默认 1s 间隔发送测速包。</div>
              </div>
            </template>

            <!-- 自动停止 -->
            <div class="mt-3 border-t border-line/60 pt-2">
              <div class="mb-1 text-[10px] font-semibold uppercase tracking-wide text-text-dim">自动停止</div>
              <label class="flex items-center gap-1">
                <input type="checkbox" v-model="editing.autoStopEnabled" class="accent-primary"/>
                <span>启动 N 秒后自动停止服务器</span>
              </label>
              <div v-if="editing.autoStopEnabled" class="mt-1">
                <input
                  type="number" min="60" step="60"
                  :value="editing.autoStopSeconds" @input="(e) => (editing.autoStopSeconds = Number((e.target as HTMLInputElement).value))"
                  class="w-full rounded border border-line bg-canvas px-2 py-1 text-text-main outline-none focus:border-primary/50"
                />
                <div class="mt-0.5 text-[10px] text-text-dim">单位: 秒 (默认 3600 = 1 小时)</div>
              </div>
            </div>
          </div>
          <div class="flex items-center justify-end border-t border-line/60 bg-raised/40 px-3 py-2">
            <NButton size="small" @click="refresh">放弃修改</NButton>
            <NButton size="small" type="primary" class="ml-2" @click="save">
              <template #icon><Save :size="12"/></template>保存
            </NButton>
          </div>
        </template>
        <div v-else class="flex flex-1 items-center justify-center text-xs text-text-dim">请在左侧选择一台服务器</div>
      </div>
    </div>

    <!-- 日志区 -->
    <div v-if="runningIds.size" class="mt-3 border-t border-line pt-2">
      <div class="mb-1 flex flex-wrap items-center gap-1 text-[11px]">
        <span class="mr-1 text-text-sub">日志:</span>
        <button
          v-for="id in runningIds"
          :key="id"
          class="rounded px-1.5 py-0.5"
          :class="selectedLog === id ? 'bg-primary/15 text-primary' : 'text-text-sub hover:bg-white/5'"
          @click="selectedLog = id"
        >{{ list.find((x) => x.id === id)?.name }}</button>
      </div>
      <div class="max-h-[140px] overflow-y-auto rounded border border-line bg-overlay/20 p-2 text-[10px] text-text-sub">
        <div v-for="(l, i) in (selectedLog ? logMap[selectedLog] || [] : [])" :key="i" style="font-family: Consolas, monospace">{{ l }}</div>
        <div v-if="!selectedLog" class="py-4 text-center text-text-dim">选择左侧运行中的服务器查看日志</div>
      </div>
    </div>
  </NModal>
</template>