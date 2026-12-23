<script lang="ts" setup>
/**
 * 全局设置弹窗(可拖动)。
 * 覆盖 SSH 默认认证方式/默认凭据/全局保活、终端字体、监控阈值。
 * 保存后写回 settings.json 并同步 ui store, 新建会话会继承 SSH 默认项。
 */
import {computed, reactive, ref, watch} from 'vue'
import {NButton, NCheckbox, NInput, NInputNumber, NModal, NSelect, NSwitch, useMessage} from 'naive-ui'
import {Activity, Globe, KeyRound, Puzzle, Settings, Sparkles, Terminal} from 'lucide-vue-next'
import {AIProviderList, BrowserDetect, GetSettings, PickLocalFile, SaveSettings} from '@/bridge'
import AIProviderDialog from '@/components/settings/AIProviderDialog.vue'
import {useCredentialStore} from '@/stores/credential'
import {useUiStore} from '@/stores/ui'
import {TERMINAL_THEMES, resolveTerminalTheme} from '@/theme/terminalThemes'
import {HIGHLIGHT_COLORS, cloneDefaultRules, syncDefaultRules, validateRegexRule} from '@/utils/terminalHighlight'
import {model} from '@/bridge/models'

const props = defineProps<{
  show: boolean
  /** 打开时定位到的分页(菜单「字体大小」直接进终端页)。 */
  initialTab?: TabKey
}>()
const emit = defineEmits<{'update:show': [v: boolean]}>()

const message = useMessage()
const ui = useUiStore()
const credentialStore = useCredentialStore()

type TabKey = 'ssh' | 'terminal' | 'browser' | 'monitor' | 'ai' | 'plugin'
const tabs: {key: TabKey; label: string; icon: typeof Terminal}[] = [
  {key: 'ssh', label: 'SSH 默认', icon: KeyRound},
  {key: 'terminal', label: '终端', icon: Terminal},
  {key: 'browser', label: '浏览器', icon: Globe},
  {key: 'monitor', label: '监控', icon: Activity},
  {key: 'ai', label: 'AI 助手', icon: Sparkles},
  {key: 'plugin', label: '插件', icon: Puzzle}
]
const tab = ref<TabKey>('ssh')

/** AI Provider 摘要(设置页展示用, 不展示明文 Key)与 Provider 管理弹窗开关。 */
const aiProviders = ref<model.AIProvider[]>([])
const aiDialogOpen = ref(false)
async function reloadAIProviders() {
  try {
    aiProviders.value = await AIProviderList()
  } catch {
    aiProviders.value = []
  }
}

const draft = ref<model.AppSettings | null>(null)
const loading = ref(false)
const drag = reactive({x: 0, y: 0, active: false, sx: 0, sy: 0})

const authOptions = [
  {label: '密码认证', value: 'password'},
  {label: '公钥认证', value: 'publickey'},
  {label: '键盘交互', value: 'keyboard-interactive'},
  {label: '证书认证(预留, 暂未支持)', value: 'certificate', disabled: true}
]
const keepAliveMethodOptions = [
  {label: 'SSH 协议层 KeepAlive', value: 'transport'},
  {label: '发送空字符 + 协议探测', value: 'nullByte'}
]
const passwordOptions = computed(() => credentialStore.options('password'))
const privateKeyOptions = computed(() => credentialStore.options('privateKey'))
/** 终端配色方案下拉与色板预览(独立于应用皮肤)。 */
const themeOptions = TERMINAL_THEMES.map((t) => ({label: t.name, value: t.id}))
const themePreview = computed(() => resolveTerminalTheme(draft.value?.terminalTheme))
/** 远程编辑上限(字节 ↔ MB 转换), 避免设置页出现八位数字。 */
const editorMaxMB = computed({
  get: () => Math.round(Number(draft.value?.sftpEditorMaxBytes || (5 << 20)) / (1 << 20)),
  set: (v: number) => {
    if (!draft.value) return
    draft.value.sftpEditorMaxBytes = Math.max(1, Math.min(20, Math.round(Number(v) || 5))) << 20
  }
})

/** 选择本机编辑器可执行文件(留空使用系统默认打开方式)。 */
async function pickEditor() {
  const p = await PickLocalFile('选择编辑器程序')
  if (p && draft.value) draft.value.editorPath = p
}

/** 选择插件 Python 运行时可执行文件(留空自动探测 python / python3)。 */
async function pickPluginPython() {
  const p = await PickLocalFile('选择 Python 可执行文件（python.exe）')
  if (p && draft.value) draft.value.pluginPythonPath = p
}

/** 浏览器选择选项(全局设置「浏览器」页签)。 */
const browserAgentOptions = [
  {label: 'Microsoft Edge', value: 'edge'},
  {label: 'Google Chrome', value: 'chrome'},
  {label: '360 浏览器（极速 / 安全）', value: '360'},
  {label: '自定义可执行文件', value: 'custom'}
]
const browserProfileModeOptions = [
  {label: '会话独立 profile（推荐）', value: 'session'},
  {label: '全局（日常浏览器 profile）', value: 'global'}
]
/** 浏览器探测结果与请求序号(避免快速切换时旧结果覆盖新结果)。 */
const browserProbe = ref<{found: boolean; browser?: string; path?: string; message?: string} | null>(null)
const browserProbing = ref(false)
let browserProbeSeq = 0

/** 按当前草稿的浏览器选择探测可执行文件路径(供「探测结果」与「重新探测」使用)。 */
async function probeBrowser() {
  const d = draft.value
  if (!d) return
  const seq = ++browserProbeSeq
  browserProbing.value = true
  try {
    const res = await BrowserDetect(d.browserAgent || 'edge', d.browserCustomPath || '')
    if (seq === browserProbeSeq) {
      browserProbe.value = {
        found: Boolean(res?.found),
        browser: res?.browser,
        path: res?.path,
        message: res?.message
      }
    }
  } catch (e) {
    if (seq === browserProbeSeq) browserProbe.value = {found: false, message: String(e)}
  } finally {
    if (seq === browserProbeSeq) browserProbing.value = false
  }
}

/** 选择自定义浏览器可执行文件并立即重新探测。 */
async function pickBrowser() {
  const p = await PickLocalFile('选择浏览器可执行文件')
  if (p && draft.value) {
    draft.value.browserCustomPath = p
    await probeBrowser()
  }
}

// 切换到「浏览器」页签或修改浏览器选择/自定义路径时自动重新探测当前草稿。
watch(
  () => [tab.value, draft.value?.browserAgent, draft.value?.browserCustomPath],
  () => {
    if (tab.value === 'browser' && draft.value) void probeBrowser()
  }
)

watch(
  () => props.show,
  async (v) => {
    if (!v) return
    drag.x = 0
    drag.y = 0
    tab.value = props.initialTab || 'ssh'
    void reloadAIProviders()
    loading.value = true
    try {
      await credentialStore.load().catch(() => undefined)
      const s = await GetSettings()
      draft.value = new model.AppSettings({...s})
      // 旧版 settings.json 没有该字段时按密码认证展示。
      if (!draft.value.sshDefaultAuthMethod) draft.value.sshDefaultAuthMethod = 'password'
      // 旧配置缺少主机密钥校验开关: 按默认关闭(不校验)处理。
      if (typeof draft.value.verifySshHostKey !== 'boolean') draft.value.verifySshHostKey = false
      // 终端增强字段旧配置缺失时补默认, 避免下拉/开关显示为空。
      if (!draft.value.terminalTheme) draft.value.terminalTheme = 'termlink'
      if (typeof draft.value.terminalHighlightEnabled !== 'boolean') draft.value.terminalHighlightEnabled = true
      if (!draft.value.terminalHighlights) draft.value.terminalHighlights = cloneDefaultRules()
      if (typeof draft.value.terminalCompletionEnabled !== 'boolean') draft.value.terminalCompletionEnabled = true
      if (typeof draft.value.terminalInlineSuggestion !== 'boolean') draft.value.terminalInlineSuggestion = true
      if (!draft.value.terminalCustomCommands) draft.value.terminalCustomCommands = []
      // 远程编辑设置: 旧配置缺失时补默认(自动保存开启、1.2s、5MB)。
      if (typeof draft.value.sftpEditorAutoSave !== 'boolean') draft.value.sftpEditorAutoSave = true
      if (!draft.value.sftpEditorAutoSaveMs) draft.value.sftpEditorAutoSaveMs = 1200
      if (!draft.value.sftpEditorMaxBytes) draft.value.sftpEditorMaxBytes = 5 << 20
      // AI 助手: 旧配置缺少 SSH 助手最大轮次时补默认 30 轮。
      if (!draft.value.aiSshMaxSteps) draft.value.aiSshMaxSteps = 30
      // 浏览器代理: 旧配置缺少字段时补默认(Edge / 会话独立 profile)。
      if (!draft.value.browserAgent) draft.value.browserAgent = 'edge'
      if (!draft.value.browserProfileMode) draft.value.browserProfileMode = 'session'
    } catch (e) {
      message.error(String(e))
    } finally {
      loading.value = false
    }
  }
)

async function save() {
  if (!draft.value) return
  const s = new model.AppSettings({...draft.value})
  s.keepAliveSecs = Math.max(5, Math.min(3600, Number(s.keepAliveSecs || 30)))
  s.fontSize = Math.max(10, Math.min(24, Number(s.fontSize || 14)))
  s.monitorInterval = Math.max(1, Math.min(60, Number(s.monitorInterval || 10)))
  s.cpuAlertThreshold = Math.max(1, Math.min(100, Number(s.cpuAlertThreshold || 80)))
  s.memoryAlertThreshold = Math.max(1, Math.min(100, Number(s.memoryAlertThreshold || 85)))
  // 远程编辑: 自动保存延迟 500-5000ms, 编辑上限按 MB 取整后转回字节(1-20MB)。
  s.sftpEditorAutoSaveMs = Math.max(500, Math.min(5000, Math.round(Number(s.sftpEditorAutoSaveMs || 1200))))
  s.sftpEditorMaxBytes = Math.max(1, Math.min(20, Math.round(Number(s.sftpEditorMaxBytes || (5 << 20)) / (1 << 20)))) << 20
  // AI 助手: SSH 助手单次对话最大执行轮次, 默认 30, 范围 1-200。
  s.aiSshMaxSteps = Math.max(1, Math.min(200, Math.round(Number(s.aiSshMaxSteps || 30))))
  // 插件: Python 路径去首尾空白(留空自动探测)。
  s.pluginPythonPath = (s.pluginPythonPath || '').trim()
  // 浏览器代理: 浏览器选择与自定义路径去空白; profile 模式仅允许 session/global。
  s.browserAgent = (s.browserAgent || 'edge').trim()
  s.browserCustomPath = (s.browserCustomPath || '').trim()
  s.browserProfileMode = s.browserProfileMode === 'global' ? 'global' : 'session'
  // 主题 id 非法时回落默认, 避免保存出无法解析的配色。
  if (!TERMINAL_THEMES.some((t) => t.id === s.terminalTheme)) s.terminalTheme = 'termlink'
  // 高亮规则: 去掉空模式; 正则规则先试编译, 非法时阻断保存(避免运行时静默失效)。
  const rules = (s.terminalHighlights || [])
    .map((r) => new model.TerminalHighlightRule({...r, pattern: (r.pattern || '').trim()}))
    .filter((r) => r.pattern)
  for (const r of rules) {
    if (!r.regex) continue
    const err = validateRegexRule(r.pattern)
    if (err) {
      message.error(`高亮规则「${r.pattern}」不是合法正则: ${err}`)
      return
    }
  }
  s.terminalHighlights = rules
  // 自定义命令: 去掉空命令名, 语法/说明去空白。
  s.terminalCustomCommands = (s.terminalCustomCommands || [])
    .map((c) => new model.TerminalCommandTip({
      name: (c.name || '').trim(),
      usage: (c.usage || '').trim(),
      desc: (c.desc || '').trim()
    }))
    .filter((c) => c.name)
  try {
    await SaveSettings(s)
    ui.settings = s
    await ui.applyFontSize(s.fontSize)
    message.success('全局设置已保存')
    emit('update:show', false)
  } catch (e) {
    message.error(String(e))
  }
}

/** 新增高亮规则的临时序号, 保证 id 在同一进程内唯一。 */
let ruleSeq = 0
function addHighlightRule() {
  if (!draft.value) return
  if (!draft.value.terminalHighlights) draft.value.terminalHighlights = []
  ruleSeq += 1
  draft.value.terminalHighlights.push(new model.TerminalHighlightRule({
    id: `custom-${Date.now().toString(36)}-${ruleSeq}`,
    pattern: '',
    regex: true,
    color: HIGHLIGHT_COLORS[0],
    enabled: true
  }))
}
function removeHighlightRule(index: number) {
  draft.value?.terminalHighlights?.splice(index, 1)
}
/** 一键还原内置规则(仅改草稿, 点保存才落盘)。 */
function restoreHighlightDefaults() {
  if (!draft.value) return
  draft.value.terminalHighlights = cloneDefaultRules()
}

/** 同步内置规则: 补齐新增类别并刷新内置关键字, 保留自定义规则与启用状态。 */
function syncHighlightDefaults() {
  if (!draft.value) return
  draft.value.terminalHighlights = syncDefaultRules(draft.value.terminalHighlights || [])
}

/** 新增自定义命令提示(与内置命令库合并使用)。 */
function addCustomCommand() {
  if (!draft.value) return
  if (!draft.value.terminalCustomCommands) draft.value.terminalCustomCommands = []
  draft.value.terminalCustomCommands.push(new model.TerminalCommandTip({
    name: '',
    usage: '',
    desc: ''
  }))
}
function removeCustomCommand(index: number) {
  draft.value?.terminalCustomCommands?.splice(index, 1)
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
      class="flex h-[480px] w-[720px] flex-col overflow-hidden rounded-lg border border-line bg-panel shadow-2xl shadow-black/50"
      :style="{transform: `translate(${drag.x}px, ${drag.y}px)`}"
    >
      <div
        class="flex h-9 shrink-0 cursor-move items-center gap-2 border-b border-line bg-raised px-3 select-none"
        @mousedown="startDrag"
      >
        <Settings :size="14" class="text-primary"/>
        <span class="text-[13px] font-semibold text-text-main">全局设置</span>
        <span class="text-[11px] text-text-dim">新建会话与未指定凭据的连接会使用这里的默认值</span>
        <button class="ml-auto text-text-dim hover:text-text-main" @click="emit('update:show', false)">✕</button>
      </div>

      <div class="flex min-h-0 flex-1">
        <div class="w-[144px] shrink-0 border-r border-line bg-raised/40 p-1.5">
          <button
            v-for="t in tabs"
            :key="t.key"
            class="mb-1 flex w-full items-center gap-2 rounded px-2 py-1.5 text-left text-xs transition-colors"
            :class="tab === t.key ? 'bg-primary/15 text-primary' : 'text-text-sub hover:bg-white/5 hover:text-text-main'"
            @click="tab = t.key"
          >
            <component :is="t.icon" :size="13"/>
            {{ t.label }}
          </button>
        </div>

        <div v-if="loading || !draft" class="flex flex-1 items-center justify-center text-xs text-text-dim">正在读取设置…</div>

        <div v-else class="min-w-0 flex-1 space-y-3 overflow-y-auto p-3">
          <!-- SSH 默认 -->
          <template v-if="tab === 'ssh'">
            <div class="text-[11px] font-semibold text-text-sub">默认认证方式</div>
            <div class="flex items-center gap-2">
              <n-select v-model:value="draft.sshDefaultAuthMethod" :options="authOptions" size="small" style="width: 240px"/>
              <span class="text-[10px] text-text-dim">新建 SSH 会话时预选该方式</span>
            </div>

            <div class="text-[11px] font-semibold text-text-sub">默认凭据(按认证方式)</div>
            <div class="space-y-1.5">
              <div v-if="draft.sshDefaultAuthMethod === 'password'" class="flex items-center gap-2">
                <span class="w-[88px] shrink-0 text-[11px] text-text-dim">密码凭据</span>
                <n-select
                  v-model:value="draft.sshPasswordCredentialId"
                  :options="passwordOptions"
                  size="small"
                  clearable
                  placeholder="不使用默认密码凭据"
                  style="width: 260px"
                />
              </div>
              <div v-else-if="draft.sshDefaultAuthMethod === 'publickey'" class="flex items-center gap-2">
                <span class="w-[88px] shrink-0 text-[11px] text-text-dim">私钥凭据</span>
                <n-select
                  v-model:value="draft.sshPrivateKeyCredentialId"
                  :options="privateKeyOptions"
                  size="small"
                  clearable
                  placeholder="不使用默认私钥凭据"
                  style="width: 260px"
                />
              </div>
              <div v-else class="rounded border border-line/60 bg-canvas/40 px-2 py-1.5 text-[10px] text-text-dim">
                键盘交互在连接时由服务器逐项提问, 不使用默认凭据。
              </div>
              <div class="text-[10px] text-text-dim">
                凭据库由 工具 → 凭据管理 维护; 选择默认凭据后, 未填写凭据的会话连接时自动使用。
              </div>
            </div>

            <div class="text-[11px] font-semibold text-text-sub">主机密钥校验</div>
            <div class="flex items-center gap-2">
              <n-switch v-model:value="draft.verifySshHostKey" size="small"/>
              <span class="text-[11px] text-text-dim">核对服务器指纹(known_hosts / 首次信任)</span>
            </div>
            <div class="text-[10px] text-text-dim">
              默认关闭: 直接连接, 不核对服务器密钥(与旧版行为一致, 适合本机或受信内网)。
              开启后首次连接会弹窗展示 SHA256 指纹, 确认后写入数据目录 known_hosts;
              之后指纹不一致会拒绝连接, 需人工核实后清理 known_hosts。
            </div>

            <div class="text-[11px] font-semibold text-text-sub">全局保活</div>
            <div class="flex items-center gap-2">
              <n-switch v-model:value="draft.keepAliveEnabled" size="small"/>
              <n-input-number
                v-model:value="draft.keepAliveSecs"
                size="small"
                :min="5"
                :max="3600"
                :disabled="!draft.keepAliveEnabled"
                style="width: 110px"
              />
              <span class="text-[11px] text-text-dim">秒</span>
              <n-select v-model:value="draft.keepAliveMethod" :options="keepAliveMethodOptions" size="small" style="width: 190px"/>
            </div>
            <div class="text-[10px] text-text-dim">
              会话可单独覆盖: 跟随全局 / 自定义间隔 / 关闭。空字符方式会额外写 NUL 模拟按键,
              但每轮仍发送协议层探测来判定存活。
            </div>

            <div class="text-[11px] font-semibold text-text-sub">证书认证</div>
            <div class="rounded border border-line/60 bg-canvas/40 px-2 py-1.5 text-[10px] text-text-dim">
              证书认证暂未支持, 设置项已预留; 当前请使用密码或公钥认证。
            </div>
          </template>

          <!-- 终端 -->
          <template v-else-if="tab === 'terminal'">
            <div class="text-[11px] font-semibold text-text-sub">配色方案</div>
            <div class="flex items-center gap-2">
              <n-select v-model:value="draft.terminalTheme" :options="themeOptions" size="small" style="width: 220px"/>
              <span class="flex items-center gap-1">
                <span
                  v-for="(c, i) in [themePreview.ui.bg, themePreview.ui.panel, themePreview.ui.border, themePreview.ui.accent, themePreview.ui.text]"
                  :key="i"
                  class="h-3.5 w-3.5 rounded-sm border border-line/60"
                  :style="{backgroundColor: c}"
                  :title="c"
                />
              </span>
              <span class="text-[10px] text-text-dim">SSH 终端独立配色, 不跟随应用皮肤</span>
            </div>

            <div class="text-[11px] font-semibold text-text-sub">终端字体</div>
            <div class="flex items-center gap-2">
              <n-input-number v-model:value="draft.fontSize" size="small" :min="10" :max="24" style="width: 120px"/>
              <span class="text-[11px] text-text-dim">px(10 - 24), 保存后立即应用</span>
            </div>
            <div class="text-[10px] text-text-dim">当前界面字号 {{ ui.fontSize }}px; 修改后所有终端与界面按新字号渲染。</div>

            <div class="flex items-center gap-2">
              <div class="text-[11px] font-semibold text-text-sub">输出高亮</div>
              <n-switch v-model:value="draft.terminalHighlightEnabled" size="small"/>
              <span class="text-[10px] text-text-dim">关键字/正则着色, 仅作用于 SSH 终端最近输出</span>
              <n-button
                class="ml-auto"
                size="tiny"
                quaternary
                title="补齐/更新内置规则, 保留自定义规则与启用状态"
                @click="syncHighlightDefaults"
              >同步内置</n-button>
              <n-button
                size="tiny"
                quaternary
                title="把规则列表重置为内置默认(自定义规则会被移除)"
                @click="restoreHighlightDefaults"
              >恢复内置</n-button>
            </div>
            <div v-if="draft.terminalHighlightEnabled" class="space-y-1">
              <div
                v-for="(r, i) in draft.terminalHighlights"
                :key="r.id"
                class="flex items-center gap-1.5"
              >
                <n-switch v-model:value="r.enabled" size="small"/>
                <n-input v-model:value="r.pattern" size="small" placeholder="关键字或正则表达式" class="min-w-0 flex-1"/>
                <div class="flex w-[44px] shrink-0 items-center gap-1">
                  <n-checkbox v-model:checked="r.regex" size="small"/>
                  <span class="text-[10px] text-text-dim">正则</span>
                </div>
                <div class="flex shrink-0 items-center gap-0.5">
                  <button
                    v-for="c in HIGHLIGHT_COLORS"
                    :key="c"
                    type="button"
                    class="h-3.5 w-3.5 rounded-sm border"
                    :class="r.color === c ? 'border-text-main ring-1 ring-primary' : 'border-line/60'"
                    :style="{backgroundColor: c}"
                    :title="c"
                    @click="r.color = c"
                  />
                </div>
                <n-button size="tiny" quaternary type="error" @click="removeHighlightRule(i)">删除</n-button>
              </div>
              <div class="flex items-center gap-2">
                <n-button size="tiny" secondary @click="addHighlightRule">新增规则</n-button>
                <span class="text-[10px] text-text-dim">正则只填表达式本身(无需 /.../), 支持开头 (?i) 忽略大小写; 同位置以靠前规则为准; 非法正则保存时拦截。</span>
              </div>
            </div>

            <div class="flex items-center gap-2">
              <div class="text-[11px] font-semibold text-text-sub">输入提示</div>
              <n-switch v-model:value="draft.terminalCompletionEnabled" size="small"/>
              <span class="text-[10px] text-text-dim">命令名首词≥2字符提示语法; 输入 / 或 ~/ 提示远端目录</span>
              <n-button class="ml-auto" size="tiny" quaternary @click="addCustomCommand">新增命令</n-button>
            </div>
            <div class="flex items-center gap-2">
              <div class="text-[11px] font-semibold text-text-sub">内联建议</div>
              <n-switch v-model:value="draft.terminalInlineSuggestion" size="small"/>
              <span class="text-[10px] text-text-dim">行尾灰色显示命令补全, 按 → 接受; Ctrl+Space 手动弹出候选(含历史命令)</span>
            </div>
            <div v-if="draft.terminalCompletionEnabled" class="space-y-1">
              <div v-for="(c, i) in draft.terminalCustomCommands" :key="i" class="flex items-center gap-1.5">
                <n-input v-model:value="c.name" size="small" placeholder="命令名" style="width: 120px"/>
                <n-input v-model:value="c.usage" size="small" placeholder="语法, 如 mycmd -f [文件]" class="min-w-0 flex-1"/>
                <n-input v-model:value="c.desc" size="small" placeholder="说明" class="min-w-0 flex-1"/>
                <n-button size="tiny" quaternary type="error" @click="removeCustomCommand(i)">删除</n-button>
              </div>
              <div class="text-[10px] text-text-dim">
                自定义命令与内置常用命令合并提示(同名以内置为准); 命令名为空的行保存时忽略。
                仅对 SSH 会话生效, 全屏程序(vi/less)与提权输入期间不提示。
              </div>
            </div>

            <div class="text-[11px] font-semibold text-text-sub">远程编辑</div>
            <div class="flex flex-wrap items-center gap-2">
              <n-switch v-model:value="draft.sftpEditorAutoSave" size="small"/>
              <span class="text-[11px] text-text-sub">停止输入后自动保存</span>
              <n-input-number
                v-model:value="draft.sftpEditorAutoSaveMs"
                size="small"
                :min="500"
                :max="5000"
                :step="100"
                style="width: 120px"
              />
              <span class="text-[10px] text-text-dim">ms(500 - 5000), 内置编辑器右键/双击生效</span>
            </div>
            <div class="flex flex-wrap items-center gap-2">
              <span class="text-[11px] text-text-sub">可编辑上限</span>
              <n-input-number v-model:value="editorMaxMB" size="small" :min="1" :max="20" style="width: 120px"/>
              <span class="text-[10px] text-text-dim">MB(1 - 20), 超出提示下载后编辑; 仅支持 UTF-8 文本</span>
            </div>
            <div class="flex items-center gap-2">
              <span class="shrink-0 text-[11px] text-text-sub">本机编辑器</span>
              <n-input v-model:value="draft.editorPath" size="small" placeholder="留空使用系统默认打开方式" class="min-w-0 flex-1"/>
              <n-button size="tiny" secondary @click="pickEditor">选择…</n-button>
            </div>
            <div class="text-[10px] text-text-dim">远程编辑的自动保存/上限同时作用于「内置编辑器」与「用本机编辑器编辑」。</div>
          </template>

          <!-- 浏览器代理 -->
          <template v-else-if="tab === 'browser'">
            <div class="text-[11px] font-semibold text-text-sub">代理浏览器</div>
            <div class="flex flex-col gap-1">
              <div class="flex flex-wrap items-center gap-2">
                <span class="w-[88px] shrink-0 text-[11px] text-text-dim">浏览器选择</span>
                <NSelect v-model:value="draft.browserAgent" :options="browserAgentOptions" size="small" style="width: 240px"/>
                <n-button size="tiny" secondary :loading="browserProbing" @click="probeBrowser">重新探测</n-button>
              </div>
              <div v-if="draft.browserAgent === 'custom'" class="flex flex-wrap items-center gap-2">
                <span class="w-[88px] shrink-0 text-[11px] text-text-dim">可执行文件</span>
                <NInput
                  v-model:value="draft.browserCustomPath"
                  size="small"
                  placeholder="浏览器 exe 完整路径"
                  style="width: 300px"
                />
                <n-button size="tiny" secondary @click="pickBrowser">选择…</n-button>
                <n-button
                  v-if="draft.browserCustomPath"
                  size="tiny"
                  secondary
                  @click="draft.browserCustomPath = ''"
                >清除</n-button>
              </div>
              <div class="flex flex-wrap items-start gap-2">
                <span class="w-[88px] shrink-0 text-[11px] text-text-dim">探测结果</span>
                <div class="min-w-0 flex-1 text-[11px] leading-4">
                  <template v-if="browserProbe">
                    <template v-if="browserProbe.found">
                      <span class="text-success">{{ browserProbe.browser }}</span>
                      <span class="ml-1 break-all font-mono text-text-sub">{{ browserProbe.path }}</span>
                    </template>
                    <span v-else class="text-warn">{{ browserProbe.message || '未找到可执行文件' }}</span>
                  </template>
                  <span v-else class="text-text-dim">点击「重新探测」查看当前选择命中的浏览器路径</span>
                </div>
              </div>
            </div>

            <div class="text-[11px] font-semibold text-text-sub">默认 profile 模式</div>
            <div class="flex items-center gap-2">
              <NSelect v-model:value="draft.browserProfileMode" :options="browserProfileModeOptions" size="small" style="width: 240px"/>
              <span class="text-[10px] text-text-dim">打开代理浏览器弹窗时默认选中，可在弹窗中单次切换</span>
            </div>
            <div class="text-[10px] leading-4 text-text-dim">
              会话独立 profile：每个 SSH 会话使用数据目录下独立配置目录，保留内网系统登录态，不影响日常浏览器。<br/>
              全局（日常浏览器 profile）：直接使用系统日常浏览器配置，不传 --user-data-dir；启动前会检测目标浏览器进程，必须已完全退出（运行中会被拦截并提示），否则新窗口会复用现有实例导致代理参数不生效。<br/>
              风险提示：使用日常 profile 时，该浏览器的所有流量（含书签同步、扩展、后台标签）都会经当前 SSH 会话出口；关闭浏览器窗口后本地代理自动回收。
            </div>
            <div class="text-[11px] font-semibold text-text-sub">兼容性说明</div>
            <div class="space-y-0.5 rounded border border-line/60 bg-canvas/40 px-2 py-1.5 text-[10px] leading-4 text-text-dim">
              <div>· 浏览器通过 <span class="font-mono">--proxy-server=socks5://127.0.0.1:&lt;端口&gt;</span> 走本地代理；SOCKS5 代理不承载 UDP，启动时自动附加 --disable-quic 避免 QUIC 回退。</div>
              <div>· 360 浏览器（极速/安全）对 --proxy-server 参数的支持需在本机实测；若代理不生效，请改用 Edge/Chrome，或改用自定义浏览器路径。</div>
              <div>· 自定义路径仅在「浏览器选择」为自定义时生效；路径不存在时打开浏览器会直接提示。</div>
            </div>
          </template>

          <!-- 监控 -->
          <template v-else-if="tab === 'monitor'">
            <div class="text-[11px] font-semibold text-text-sub">采集间隔</div>
            <div class="flex items-center gap-2">
              <n-input-number v-model:value="draft.monitorInterval" size="small" :min="1" :max="60" style="width: 120px"/>
              <span class="text-[11px] text-text-dim">秒(1 - 60)</span>
            </div>
            <div class="text-[11px] font-semibold text-text-sub">告警阈值</div>
            <div class="flex items-center gap-2">
              <span class="text-[11px] text-text-dim">CPU</span>
              <n-input-number v-model:value="draft.cpuAlertThreshold" size="small" :min="1" :max="100" style="width: 110px"/>
              <span class="text-[11px] text-text-dim">%</span>
              <span class="ml-3 text-[11px] text-text-dim">内存</span>
              <n-input-number v-model:value="draft.memoryAlertThreshold" size="small" :min="1" :max="100" style="width: 110px"/>
              <span class="text-[11px] text-text-dim">%</span>
            </div>
            <div class="text-[10px] text-text-dim">超过阈值时远程监控面板以告警色标记。</div>
          </template>

          <!-- AI 助手 -->
          <template v-else-if="tab === 'ai'">
            <div class="text-[11px] font-semibold text-text-sub">AI Provider</div>
            <div class="space-y-1">
              <div
                v-if="!aiProviders.length"
                class="rounded border border-line/60 bg-canvas/40 px-2 py-1.5 text-[11px] text-text-dim"
              >
                尚未配置 AI Provider。配置后可在 SQL 查询面板使用「AI 助手」生成、优化或解释 SQL。
              </div>
              <div
                v-for="p in aiProviders"
                :key="p.id"
                class="flex items-center gap-2 rounded border border-line/60 bg-canvas/40 px-2 py-1 text-[11px]"
              >
                <span class="font-medium text-text-main">{{ p.name }}</span>
                <span v-if="p.isDefault" class="rounded bg-primary/15 px-1 text-[10px] text-primary">默认</span>
                <span class="min-w-0 truncate text-text-dim">{{ p.model || (p.kind === 'cli' ? 'CLI 默认模型' : '未设置模型') }}</span>
                <span v-if="p.hasKey" class="ml-auto shrink-0 text-[10px] text-text-dim">{{ p.keyMasked }}</span>
              </div>
            </div>
            <div class="flex flex-wrap items-center gap-2">
              <n-button size="small" type="primary" secondary @click="aiDialogOpen = true">管理 AI Provider…</n-button>
              <span class="text-[10px] text-text-dim">支持 OpenAI 兼容接口、国内厂商预设与本地 Ollama / LM Studio；也支持本地 Agent CLI（CodeBuddy / Qoder / dsh / 豆包等）</span>
            </div>
            <div class="text-[11px] font-semibold text-text-sub">SSH 助手</div>
            <div class="flex flex-wrap items-center gap-2">
              <span class="text-[11px] text-text-dim">单次对话最大执行轮次</span>
              <NInputNumber
                v-model:value="draft.aiSshMaxSteps"
                size="small"
                :min="1"
                :max="200"
                style="width: 130px"
              />
              <span class="text-[10px] text-text-dim">默认 30，范围 1 - 200；达到后自动停止，可继续追问</span>
            </div>
            <div class="text-[11px] font-semibold text-text-sub">使用说明与安全提示</div>
            <div class="space-y-0.5 rounded border border-line/60 bg-canvas/40 px-2 py-1.5 text-[10px] leading-4 text-text-dim">
              <div>· SQL 助手只给出建议与 SQL 代码块，需要手动点击插入/替换，不会自动执行任何语句。</div>
              <div>· SSH 建议模式（默认）：AI 自动执行只读查询命令；写操作只生成脚本，由你点击填入终端或确认执行。</div>
              <div>· SSH 标准模式：AI 可直接执行命令；危险命令需二次确认，强制拒绝类命令不可执行。</div>
              <div>· 切换模式或模型不会清空对话；每个 SSH 会话支持创建多个任务，各自保留多轮上下文。</div>
              <div>· API Key 加密保存在数据目录，界面与日志不展示明文。</div>
              <div>· 本地 Agent CLI（kind=cli）：以无头单次模式调用本机已登录的 Agent，不需要 API Key；禁用其自带工具，远程命令仍走 NextTerm 工具循环与安全策略。</div>
              <div>· 勾选「附带表结构」或附带终端输出时，相应内容会随请求发送给所选服务商，请评估数据敏感度。</div>
            </div>
          </template>

          <!-- 插件 -->
          <template v-else>
            <div class="text-[11px] font-semibold text-text-sub">插件运行环境</div>
            <div class="flex flex-col gap-1">
              <div class="flex flex-wrap items-center gap-2">
                <span class="w-[88px] shrink-0 text-[11px] text-text-dim">Python 路径</span>
                <NInput
                  v-model:value="draft.pluginPythonPath"
                  size="small"
                  placeholder="留空自动探测 python / python3"
                  style="width: 320px"
                />
                <n-button size="tiny" secondary @click="pickPluginPython">选择…</n-button>
                <n-button
                  v-if="draft.pluginPythonPath"
                  size="tiny"
                  secondary
                  @click="draft.pluginPythonPath = ''"
                >清除</n-button>
              </div>
              <div class="pl-[96px] text-[10px] leading-4 text-text-dim">
                仅用于 Python 脚本后端（runtime=python）的插件。留空时按 PATH 自动探测 python / python3；修改后需重启插件进程生效。JS 脚本后端（如内置 JS 脚本示例）使用宿主内嵌 goja 引擎直接运行，原生内置插件（如内置加解密工具）由主程序内 Go 处理器直接执行，均无需 Python。
              </div>
            </div>
            <div class="text-[11px] font-semibold text-text-sub">插件安全说明</div>
            <div class="space-y-0.5 rounded border border-line/60 bg-canvas/40 px-2 py-1.5 text-[10px] leading-4 text-text-dim">
              <div>· 可执行文件与 Python 脚本插件以当前用户权限在本机运行独立后台进程，通过标准输入输出与本软件通信。</div>
              <div>· JS 脚本插件（runtime=js）由宿主内嵌 goja 引擎在本进程内解释执行，不暴露文件系统、网络与 Go 运行时对象；每次调用受超时约束，超时会被中断并重置运行时（非内存级强沙箱，请仅运行可信脚本）。</div>
              <div>· 原生内置插件（backend.type=native）由编入主程序的 Go 处理器直接执行，不启动外部进程；异常会被捕获转为错误，不影响主程序运行。</div>
              <div>· 插件只能调用清单声明并经你授权的宿主能力（storage 私有存储 / clipboard 剪贴板 / sessions 只读会话摘要）。</div>
              <div>· 插件无法读取会话密码、私钥等凭据；sessions 能力仅返回脱敏后的会话名称与地址。</div>
              <div>· 导入 zip 插件包时先校验并展示申请权限，确认后才安装；卸载时可选是否删除插件私有数据。</div>
              <div>· 网页面板在受控 iframe 中加载（与主界面不同源），无法直接访问 Wails 接口，只能通过消息桥调用插件后端与已授权的宿主能力；主题皮肤由宿主注入。</div>
              <div>· 插件清单 contributes.agentTools 声明的工具在插件授权并启用后会提供给 SSH AI 助手调用：建议模式仅自动执行只读（read）工具，写操作/危险操作按模式规则不执行或需二次确认；禁用或卸载插件后工具立即不可见。</div>
              <div>· 插件清单 contributes.capabilities 声明的能力包同样随插件授权与启用提供：AI 先通过 capabilities_list / capabilities_describe 了解能力，对支持预览的能力先执行只读预览（preview=true），再按风险等级执行（建议模式仅自动执行 read 能力；标准模式直接执行 read/write 能力，destructive 能力需用户二次确认）；禁用或卸载插件后能力立即不可用。</div>
              <div>· 插件日志独立保存在数据目录 logs/plugins/&lt;插件id&gt;.log，可在插件管理中查看。</div>
            </div>
          </template>
        </div>
      </div>

      <div class="flex h-11 shrink-0 items-center gap-2 border-t border-line px-3">
        <span class="text-[11px] text-text-dim">设置保存在 settings.json</span>
        <div class="ml-auto flex gap-2">
          <n-button size="small" @click="emit('update:show', false)">取消</n-button>
          <n-button size="small" type="primary" :disabled="!draft" @click="save">保存</n-button>
        </div>
      </div>
    </div>
  </n-modal>

  <AIProviderDialog v-model:show="aiDialogOpen"/>
</template>
