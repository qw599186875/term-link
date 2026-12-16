<script lang="ts" setup>
import {computed, reactive, ref, type Component} from 'vue'
import {NButton, NInput, NInputNumber, NSelect, useMessage} from 'naive-ui'
import {
  Activity, Copy, Eraser, FileSearch, Globe, Link, LoaderCircle, Play, PlugZap, Route, Search
} from 'lucide-vue-next'
import {ClipboardSetText, NetDNS, NetHttpProbe, NetNslookup, NetPing, NetPortCheck, NetTraceroute, NetWhois} from '@/bridge'
import ModalFrame from '@/components/common/ModalFrame.vue'

const props = defineProps<{show: boolean}>()
const emit = defineEmits<{'update:show': [v: boolean]}>()
const message = useMessage()

type ToolKey = 'ping' | 'trace' | 'nslookup' | 'dns' | 'whois' | 'port' | 'http'

interface ToolDef {
  key: ToolKey
  label: string
  icon: Component
  placeholder: string
  desc: string
}

const tools: ToolDef[] = [
  {key: 'ping', label: 'Ping', icon: Activity, placeholder: '目标主机 / IP，如 8.8.8.8', desc: '发送 4 个回显请求，检测主机连通性与延迟'},
  {key: 'trace', label: 'Traceroute', icon: Route, placeholder: '目标主机 / IP，如 8.8.8.8', desc: '逐跳追踪到目标主机的路由（Windows: tracert -d）'},
  {key: 'nslookup', label: 'Nslookup', icon: Search, placeholder: '域名 / IP，如 example.com', desc: '调用系统 nslookup 查询域名解析结果'},
  {key: 'dns', label: 'DNS 查询', icon: Globe, placeholder: '域名（PTR 填 IP），如 example.com', desc: '通过系统 DNS 解析 A/AAAA/CNAME/MX/NS/TXT/SRV/PTR 记录'},
  {key: 'whois', label: 'WHOIS', icon: FileSearch, placeholder: '域名 / IP / URL，如 example.com', desc: '查询域名或 IP 的注册信息（TCP 43，自动跟随推荐服务器）'},
  {key: 'port', label: '端口检测', icon: PlugZap, placeholder: '目标主机 / IP，如 10.0.0.1', desc: 'TCP 连接探测目标端口是否开放'},
  {key: 'http', label: 'HTTP 探测', icon: Link, placeholder: 'URL，如 https://example.com', desc: 'GET 请求并显示状态码、响应头、TLS 与耗时'}
]

const activeTool = ref<ToolKey>('ping')
const target = ref('')
const dnsType = ref('A')
const port = ref(443)
const busyKey = ref<ToolKey | ''>('')
const results = reactive<Record<ToolKey, string>>({
  ping: '', trace: '', nslookup: '', dns: '', whois: '', port: '', http: ''
})
const elapsed = reactive<Partial<Record<ToolKey, number>>>({})

const dnsOptions = [
  {label: 'A (IPv4)', value: 'A'},
  {label: 'AAAA (IPv6)', value: 'AAAA'},
  {label: 'CNAME', value: 'CNAME'},
  {label: 'MX', value: 'MX'},
  {label: 'NS', value: 'NS'},
  {label: 'TXT', value: 'TXT'},
  {label: 'SRV', value: 'SRV'},
  {label: 'PTR (反向解析)', value: 'PTR'},
  {label: 'ALL (常用记录)', value: 'ALL'}
]

const activeDef = computed(() => tools.find((t) => t.key === activeTool.value) || tools[0])
const output = computed(() => results[activeTool.value] || '')
const busy = computed(() => busyKey.value !== '')
const isCurrentBusy = computed(() => busyKey.value === activeTool.value)

function selectTool(key: ToolKey) {
  activeTool.value = key
}

async function run() {
  if (busy.value) return
  const key = activeTool.value
  const host = target.value.trim()
  if (!host) {
    message.warning(key === 'http' ? '请输入 URL' : '请输入目标主机 / IP / 域名')
    return
  }
  if (key === 'port') {
    const p = Number(port.value)
    if (!Number.isInteger(p) || p < 1 || p > 65535) {
      message.warning('端口需在 1-65535 之间')
      return
    }
  }
  busyKey.value = key
  const start = performance.now()
  try {
    let out = ''
    if (key === 'ping') out = await NetPing(host)
    else if (key === 'trace') out = await NetTraceroute(host)
    else if (key === 'nslookup') out = await NetNslookup(host)
    else if (key === 'dns') out = await NetDNS(host, dnsType.value)
    else if (key === 'whois') out = await NetWhois(host)
    else if (key === 'port') out = await NetPortCheck(host, Number(port.value))
    else out = await NetHttpProbe(host)
    results[key] = out ?? ''
  } catch (e) {
    results[key] = `执行失败：${String(e)}`
  } finally {
    elapsed[key] = Math.round(performance.now() - start)
    if (busyKey.value === key) busyKey.value = ''
  }
}

async function copyOutput() {
  if (!output.value) return
  try {
    await ClipboardSetText(output.value)
    message.success('已复制输出')
  } catch (e) {
    message.error(String(e))
  }
}

function clearOutput() {
  results[activeTool.value] = ''
  delete elapsed[activeTool.value]
}
</script>

<template>
  <ModalFrame
    :show="props.show"
    title="网络工具"
    :width="900"
    max-height="82vh"
    @update:show="emit('update:show', $event)"
  >
    <div class="flex gap-2">
      <!-- 左侧工具列表 -->
      <div class="flex w-[124px] shrink-0 flex-col gap-0.5 rounded border border-line/60 bg-raised/30 p-1">
        <button
          v-for="t in tools"
          :key="t.key"
          class="net-nav-btn"
          :class="activeTool === t.key ? 'net-nav-active' : ''"
          :title="t.desc"
          @click="selectTool(t.key)"
        >
          <component :is="t.icon" :size="13" class="shrink-0"/>
          <span class="min-w-0 flex-1 truncate text-left">{{ t.label }}</span>
          <LoaderCircle v-if="busyKey === t.key" :size="11" class="shrink-0 animate-spin"/>
        </button>
        <div class="mt-1 border-t border-line/50 px-1.5 pb-1 pt-1.5 text-[10px] leading-4 text-text-dim">
          选择工具后输入目标，回车或点击执行
        </div>
      </div>

      <!-- 右侧工具面板 -->
      <div class="flex min-w-0 flex-1 flex-col">
        <div class="mb-1.5 flex items-center gap-2">
          <div class="flex min-w-0 flex-1 items-center gap-1.5">
            <NInput
              v-model:value="target"
              size="small"
              :placeholder="activeDef.placeholder"
              :disabled="isCurrentBusy"
              @keydown.enter="run"
            />
            <NSelect
              v-if="activeTool === 'dns'"
              v-model:value="dnsType"
              size="small"
              :options="dnsOptions"
              style="width: 132px; flex-shrink: 0"
            />
            <NInputNumber
              v-if="activeTool === 'port'"
              v-model:value="port"
              size="small"
              :min="1"
              :max="65535"
              :show-button="false"
              placeholder="端口"
              style="width: 96px; flex-shrink: 0"
              @keydown.enter="run"
            />
          </div>
          <NButton size="small" type="primary" :loading="isCurrentBusy" :disabled="busy && !isCurrentBusy" @click="run">
            <template #icon><Play :size="12"/></template>
            执行
          </NButton>
        </div>
        <div class="mb-1.5 truncate text-[11px] text-text-dim" :title="activeDef.desc">
          {{ activeDef.label }}：{{ activeDef.desc }}
        </div>

        <!-- 输出区域 -->
        <div class="flex min-h-0 flex-1 flex-col rounded border border-line bg-overlay/20">
          <div class="flex h-7 shrink-0 items-center gap-2 border-b border-line/50 bg-raised/30 px-2 text-[11px] text-text-dim">
            <span class="font-semibold text-text-sub">{{ activeDef.label }} 输出</span>
            <span v-if="elapsed[activeTool] != null">耗时 {{ elapsed[activeTool] }} ms</span>
            <span v-if="isCurrentBusy" class="flex items-center gap-1 text-primary">
              <LoaderCircle :size="11" class="animate-spin"/>执行中…
            </span>
            <div class="ml-auto flex items-center gap-1">
              <button class="out-btn" title="复制输出" :disabled="!output" @click="copyOutput">
                <Copy :size="12"/>复制
              </button>
              <button class="out-btn" title="清空当前输出" :disabled="!output || isCurrentBusy" @click="clearOutput">
                <Eraser :size="12"/>清空
              </button>
            </div>
          </div>
          <div class="min-h-0 flex-1 overflow-auto p-2" style="height: 430px">
            <pre
              v-if="output"
              class="net-output whitespace-pre-wrap break-words text-[12px] leading-5 text-text-main"
            >{{ output }}</pre>
            <div v-else class="flex h-full items-center justify-center text-xs text-text-dim">
              <span class="flex items-center gap-1.5">
                <LoaderCircle v-if="isCurrentBusy" :size="14" class="animate-spin"/>
                {{ isCurrentBusy ? '正在执行，请稍候…' : '输入目标后点击「执行」查看结果' }}
              </span>
            </div>
          </div>
        </div>
      </div>
    </div>
  </ModalFrame>
</template>

<style scoped>
.net-nav-btn {
  display: flex;
  align-items: center;
  gap: 6px;
  width: 100%;
  padding: 5px 6px;
  border: 0;
  border-radius: 4px;
  background: transparent;
  color: var(--tl-text-sub);
  font-size: 12px;
  cursor: pointer;
  transition: background-color 0.12s, color 0.12s;
}
.net-nav-btn:hover {
  background: rgb(var(--tl-primary-rgb) / 0.1);
  color: var(--tl-text-main);
}
.net-nav-active,
.net-nav-active:hover {
  background: rgb(var(--tl-primary-rgb) / 0.16);
  color: var(--tl-primary);
  font-weight: 600;
}
.out-btn {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  height: 20px;
  padding: 0 5px;
  border: 0;
  border-radius: 3px;
  background: transparent;
  color: var(--tl-text-sub);
  font-size: 11px;
  cursor: pointer;
}
.out-btn:hover:not(:disabled) {
  background: rgb(var(--tl-primary-rgb) / 0.15);
  color: var(--tl-primary);
}
.out-btn:disabled {
  opacity: 0.4;
  cursor: default;
}
.net-output {
  margin: 0;
  font-family: Consolas, 'Cascadia Mono', 'Microsoft YaHei UI', 'Microsoft YaHei', monospace;
  user-select: text;
}
</style>
