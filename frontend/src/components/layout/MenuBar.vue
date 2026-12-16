<script lang="ts" setup>
import {computed, ref} from 'vue'
import {NButton, NColorPicker, NModal, NRadioButton, NRadioGroup, useMessage} from 'naive-ui'
import {
  Check, ChevronDown, ChevronRight, Globe, KeyRound, Layout, Monitor, Network, Palette,
  Server, Settings, Terminal
} from 'lucide-vue-next'
import {useUiStore} from '@/stores/ui'
import {shortcutHint} from '@/utils/shortcuts'
import {
  ALL_SKIN_PRESETS, buildCustomPalette, buildPalette, CUSTOM_SKIN_ID, namedSkinPalette,
  type SkinMode, type ToneId
} from '@/theme/skins'

const message = useMessage()
const emit = defineEmits<{action: [action: string]}>()
const ui = useUiStore()

/** 已接入功能的菜单项 label → action key。 */
const actionMap: Record<string, string> = {
  '新建 SSH 会话': 'terminal-new-ssh',
  '批量执行': 'terminal-batch',
  '多窗口批量执行…': 'terminal-multiexec',
  '关闭当前标签': 'terminal-close-tab',
  '新建会话…': 'session-new',
  '新建文件夹…': 'session-new-folder',
  '导入会话…': 'session-import',
  '导出全部…': 'session-export',
  '快速连接': 'session-quick',
  'SSH 隧道': 'tools-tunnel',
  '凭据管理…': 'tools-credential',
  '网络工具': 'tools-network',
  '远程监控': 'tools-monitor',
  '内置服务器': 'tools-server',
  '宏管理': 'tools-macro',
  '字体大小…': 'view-font',
  '显示/隐藏左侧面板': 'view-toggle-left',
  '全局设置…': 'settings-global',
  '主密码管理…': 'crypto-setup',
  '锁定数据': 'crypto-lock',
  '密钥管理…': 'settings-keys',
  '数据目录…': 'settings-datadir',
  '关于 TermLink…': 'help-about',
  '检查更新…': 'help-update',
  '退出': 'app-quit'
}

/** 本地终端的二级菜单项。 */
const localItems = [
  {label: 'cmd', action: 'local-cmd'},
  {label: 'PowerShell', action: 'local-powershell'},
  {label: 'WSL', action: 'local-wsl'},
  {label: 'Git Bash', action: 'local-gitbash'},
  {label: 'Cygwin', action: 'local-cygwin'}
]

interface MenuItem {
  label?: string
  hint?: string
  divider?: boolean
  icon?: typeof Terminal
  /** 该行挂皮肤二级菜单 */
  skinSub?: boolean
  /** 该行挂本地终端二级菜单 */
  localSub?: boolean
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
      {label: '新建 SSH 会话', hint: shortcutHint('terminal-new-ssh')},
      {label: '本地终端', localSub: true},
      {label: '批量执行'},
      {label: '多窗口批量执行…', hint: shortcutHint('terminal-multiexec')},
      {divider: true},
      {label: '关闭当前标签', hint: shortcutHint('terminal-close-tab')},
      {label: '退出', hint: shortcutHint('app-quit')}
    ]
  },
  {
    key: 'session',
    label: '会话夹',
    icon: Layout,
    items: [
      {label: '新建会话…', hint: shortcutHint('session-new')},
      {label: '新建文件夹…'},
      {label: '导入会话…'},
      {label: '导出全部…'},
      {divider: true},
      {label: '快速连接', hint: shortcutHint('session-quick')}
    ]
  },
  {
    key: 'tools',
    label: '工具',
    icon: Server,
    items: [
      {label: '内置服务器', icon: Server},
      {label: '网络工具', icon: Network},
      {label: '远程监控', icon: Monitor},
      {label: '宏管理', icon: Terminal},
      {label: '凭据管理…', icon: KeyRound},
      {label: 'SSH 隧道', icon: Globe}
    ]
  },
  {
    key: 'view',
    label: '查看',
    icon: Monitor,
    items: [
      {label: '字体大小…'},
      {divider: true},
      {label: '显示/隐藏左侧面板', hint: shortcutHint('view-toggle-left')}
    ]
  },
  {
    key: 'settings',
    label: '设置',
    icon: Settings,
    items: [
      {label: '全局设置…'},
      {label: '主密码管理…'},
      {label: '锁定数据'},
      {label: '密钥管理…'},
      {label: '数据目录…'}
    ]
  },
  {
    key: 'help',
    label: '帮助',
    icon: Globe,
    items: [
      {label: '皮肤', skinSub: true},
      {divider: true},
      {label: '关于 TermLink…'},
      {label: '检查更新…'}
    ]
  }
]

function onPick(m: Menu, item: MenuItem) {
  if (item.divider || item.skinSub || item.localSub) return
  if (item.label && actionMap[item.label]) {
    emit('action', actionMap[item.label])
    return
  }
  message.info(`${m.label} → ${item.label}（暂未实现）`)
}

/* ---- 皮肤二级菜单 ---- */
const customDialog = ref(false)
const draftColor = ref('#3D8BFF')
const draftMode = ref<SkinMode>('dark')
let snap: {id: string; color: string; mode: SkinMode} = {id: 'blue-dark', color: '#3D8BFF', mode: 'dark'}

/** 皮肤主色圆点: 命名皮肤取整包主色, 预设取 tone 主色, custom 取自定义主色 */
function toneColor(id: string): string {
  if (id === CUSTOM_SKIN_ID) return ui.customColor
  const named = namedSkinPalette(id)
  if (named) return named.primary
  const m = ALL_SKIN_PRESETS.find((s) => s.id === id)
  if (!m || m.tone === 'custom' || m.tone === 'named') return '#3D8BFF'
  return buildPalette(m.tone as ToneId, m.mode).primary
}

/** 按色系分组: [{toneName, presets:[{id,name,mode}]}]; 命名皮肤单列“经典主题” */
const skinGroups = computed(() => {
  const groups: {toneName: string; items: {id: string; name: string; mode: SkinMode}[]}[] = []
  for (const s of ALL_SKIN_PRESETS) {
    const g = groups.find((x) => x.toneName === s.toneName)
    const it = {
      id: s.id,
      // 命名皮肤本身就是完整主题名(如 One Dark), 不再显示“深色/浅色”
      name: s.tone === 'named' ? s.name : (s.mode === 'dark' ? '深色' : '浅色'),
      mode: s.mode
    }
    if (g) g.items.push(it)
    else groups.push({toneName: s.toneName, items: [it]})
  }
  return groups
})

function isActiveSkin(id: string): boolean {
  return ui.skinId === id
}

function chooseSkin(id: string) {
  ui.selectSkin(id)
}

function openCustomDialog() {
  const cur = ui.skinId === CUSTOM_SKIN_ID
    ? {color: ui.customColor, mode: ui.customMode}
    : {color: ui.activePalette.primary, mode: ui.activeMode}
  snap = {id: ui.skinId, color: cur.color, mode: cur.mode}
  draftColor.value = cur.color
  draftMode.value = cur.mode
  customDialog.value = true
}

function applyCustomPreview() {
  // 即时预览(每次都持久化, 取消时回滚到快照)
  ui.applyCustom(draftColor.value, draftMode.value)
}

function confirmCustom() {
  ui.applyCustom(draftColor.value, draftMode.value)
  customDialog.value = false
}

function cancelCustom() {
  customDialog.value = false
  // 回滚到打开前快照
  if (snap.id === CUSTOM_SKIN_ID) ui.applyCustom(snap.color, snap.mode)
  else ui.selectSkin(snap.id)
}

/** 调色条(用于 NColorPicker 预览小样) */
function customSwatch(): string {
  const p = buildCustomPalette(draftColor.value, draftMode.value)
  return `linear-gradient(90deg, ${p.primary}, ${p.violet})`
}

// 供模板渲染色块
function chipStyle(color: string) {
  return {background: color}
}
</script>

<template>
  <div class="flex h-[30px] shrink-0 items-center border-b border-line bg-raised px-2 text-xs">
    <div v-for="m in menus" :key="m.key" class="group relative">
      <button
        class="flex h-full items-center gap-1 whitespace-nowrap px-2 text-text-sub transition-colors hover:bg-white/10 hover:text-text-main"
      >
        <component v-if="m.icon" :is="m.icon" :size="13" class="opacity-70"/>
        {{ m.label }}
        <ChevronDown :size="11" class="opacity-50"/>
      </button>
      <div
        class="invisible absolute left-0 top-[30px] z-[900] min-w-[190px] rounded-lg border border-line bg-panel p-1 opacity-0 shadow-2xl shadow-black/50 transition-all group-hover:visible group-hover:opacity-100"
      >
        <template v-for="(it, i) in m.items" :key="i">
          <div v-if="it.divider" class="my-1 border-t border-line"/>
          <div v-else :class="[
            it.skinSub ? 'group/skin relative rounded-md' : '',
            it.localSub ? 'group/local relative rounded-md' : ''
          ]">
            <button
              class="flex w-full items-center justify-between whitespace-nowrap rounded-md px-2 py-1.5 text-left text-text-main transition-colors hover:bg-primary/10 hover:text-primary"
              @click="onPick(m, it)"
            >
              <span class="flex items-center gap-1.5">
                <component v-if="it.icon" :is="it.icon" :size="12" class="shrink-0 opacity-70"/>
                {{ it.label }}
              </span>
              <span v-if="it.skinSub" class="ml-3 flex shrink-0 items-center text-text-dim">
                <span class="mr-1 text-[11px]">{{ ui.isDark ? '深' : '浅' }} · {{ ui.activeToneName }}</span>
                <ChevronRight :size="11"/>
              </span>
              <span v-else-if="it.localSub" class="ml-3 flex shrink-0 items-center gap-1 text-text-dim">
                <span class="text-[11px]">cmd / PS / WSL / Bash</span>
                <ChevronRight :size="11"/>
              </span>
              <span v-else-if="it.hint" class="ml-3 shrink-0 text-[11px] text-text-dim">{{ it.hint }}</span>
            </button>

            <!-- 本地终端二级子菜单 -->
            <div
              v-if="it.localSub"
              class="invisible absolute left-full top-0 z-[901] ml-1 w-[150px] rounded-lg border border-line bg-panel p-1 opacity-0 shadow-2xl shadow-black/50 transition-all group-hover/local:visible group-hover/local:opacity-100"
            >
              <button
                v-for="l in localItems"
                :key="l.action"
                class="flex w-full items-center whitespace-nowrap rounded px-2 py-1 text-left text-xs text-text-main transition-colors hover:bg-primary/10 hover:text-primary"
                @click="emit('action', l.action)"
              >{{ l.label }}</button>
            </div>

            <!-- 皮肤二级子菜单(向右展开, 避免遮住右侧内容) -->
            <div
              v-if="it.skinSub"
              class="invisible absolute left-full top-0 z-[901] ml-1 max-h-[min(560px,80vh)] w-[168px] overflow-y-auto rounded-lg border border-line bg-panel p-1 opacity-0 shadow-2xl shadow-black/50 transition-all group-hover/skin:visible group-hover/skin:opacity-100"
            >
              <div v-for="g in skinGroups" :key="g.toneName">
                <div class="px-2 py-1 text-[10px] font-semibold tracking-wide text-text-dim">{{ g.toneName }}</div>
                <button
                  v-for="s in g.items"
                  :key="s.id"
                  class="flex w-full items-center gap-2 whitespace-nowrap rounded px-2 py-1 text-left text-xs text-text-main transition-colors hover:bg-primary/10 hover:text-primary"
                  @click="chooseSkin(s.id)"
                >
                  <span class="h-2.5 w-2.5 shrink-0 rounded-full" :style="chipStyle(toneColor(s.id))"/>
                  <span class="flex-1">{{ s.name }}</span>
                  <Check
                    v-if="isActiveSkin(s.id)"
                    :size="11"
                    class="shrink-0 text-primary"
                  />
                </button>
              </div>
              <div class="my-1 border-t border-line"/>
              <button
                class="flex w-full items-center gap-2 whitespace-nowrap rounded px-2 py-1 text-left text-xs text-text-sub transition-colors hover:bg-primary/10 hover:text-primary"
                @click="openCustomDialog"
              >
                <Palette :size="12" class="shrink-0"/>
                <span class="flex-1">自定义主色…</span>
                <span v-if="ui.skinId === CUSTOM_SKIN_ID" class="text-[10px] text-primary">使用中</span>
              </button>
            </div>
          </div>
        </template>
      </div>
    </div>
    <div class="ml-auto flex items-center gap-2 text-text-dim">
      <span class="whitespace-nowrap">运维终端 · Windows 优先</span>
    </div>
  </div>

  <!-- 自定义主色弹窗 -->
  <n-modal
    v-model:show="customDialog"
    preset="card"
    :title="'自定义主色'"
    style="width: 380px"
    :bordered="false"
    :mask-closable="false"
    @update:show="(v: boolean) => !v && cancelCustom()"
  >
    <div class="flex items-center gap-3">
      <n-color-picker v-model:value="draftColor" :show-alpha="false" @update:value="applyCustomPreview"/>
      <div
        class="h-8 flex-1 rounded-md border border-line"
        :style="{background: customSwatch()}"
      />
    </div>
    <div class="mt-3 flex items-center gap-2 text-xs text-text-sub">
      <span class="shrink-0">基底</span>
      <n-radio-group v-model:value="draftMode" size="small" @update:value="applyCustomPreview">
        <n-radio-button value="dark">深色</n-radio-button>
        <n-radio-button value="light">浅色</n-radio-button>
      </n-radio-group>
    </div>
    <template #footer>
      <div class="flex justify-end gap-2">
        <n-button size="small" @click="cancelCustom">取消</n-button>
        <n-button size="small" type="primary" @click="confirmCustom">应用</n-button>
      </div>
    </template>
  </n-modal>
</template>
