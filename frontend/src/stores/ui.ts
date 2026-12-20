import {defineStore} from 'pinia'
import {computed, ref} from 'vue'
import {GetSettings, SaveSettings} from '@/bridge'
import {model} from '@/bridge/models'
import {
  ALL_SKIN_PRESETS, applySkinCssVars, buildCustomPalette, buildPalette, namedSkinPalette, CUSTOM_SKIN_ID,
  type SkinMode, type SkinPalette, type ToneId
} from '@/theme'

type AppSettings = model.AppSettings

export type LeftTab = 'session' | 'command' | 'macro' | 'note' | 'plugin' | 'trash'

const PRESET_BY_ID = new Map(ALL_SKIN_PRESETS.map((s) => [s.id, s]))

export const useUiStore = defineStore('ui', () => {
  const settings = ref<AppSettings | null>(null)

  /* ---- 皮肤状态: skinId(预设 id 或 'custom') + 自定义色/模式 ---- */
  // 默认皮肤 One Dark(2026-12-19 需求)
  const skinId = ref<string>('one-dark')
  const customColor = ref<string>('#3D8BFF')
  const customMode = ref<SkinMode>('dark')

  const leftTab = ref<LeftTab>('session')
  const leftCollapsed = ref(false)
  const fontSize = ref(14)

  const sftpPanelVisible = ref(true)
  const sftpPanelWidth = ref<number>(loadSize('sftpWidth', 400))
  const transferHeight = ref<number>(loadSize('transferHeight', 180))
  const transferCollapsed = ref(false)

  function loadSize(key: string, def: number): number {
    if (typeof localStorage === 'undefined') return def
    const v = Number(localStorage.getItem('tl.resize.' + key))
    return Number.isFinite(v) && v > 50 ? v : def
  }
  function saveSize(key: string, v: number) {
    if (typeof localStorage !== 'undefined') {
      localStorage.setItem('tl.resize.' + key, String(v))
    }
  }

  function toggleSftpPanel() { sftpPanelVisible.value = !sftpPanelVisible.value }
  function setSftpPanelWidth(v: number) {
    sftpPanelWidth.value = Math.max(240, Math.min(1200, v))
    saveSize('sftpWidth', sftpPanelWidth.value)
  }
  function setTransferHeight(v: number) {
    transferHeight.value = Math.max(60, Math.min(600, v))
    saveSize('transferHeight', transferHeight.value)
  }
  function toggleTransfer() { transferCollapsed.value = !transferCollapsed.value }

  /* ---- 皮肤派生 ---- */
  const activeMode = computed<SkinMode>(() => {
    if (skinId.value === CUSTOM_SKIN_ID) return customMode.value
    return PRESET_BY_ID.get(skinId.value)?.mode ?? 'dark'
  })

  const activeToneName = computed(() =>
    PRESET_BY_ID.get(skinId.value)?.toneName ?? '自定义'
  )

  const activePalette = computed<SkinPalette>(() => {
    if (skinId.value === CUSTOM_SKIN_ID) return buildCustomPalette(customColor.value, customMode.value)
    // 命名皮肤(如 One Dark)自带整包结构色, 不能再由 tone × mode 推导
    const named = namedSkinPalette(skinId.value)
    if (named) return named
    return buildPalette(
      (PRESET_BY_ID.get(skinId.value)?.tone ?? 'blue') as ToneId,
      activeMode.value
    )
  })

  const isDark = computed(() => activeMode.value === 'dark')

  function persistSettings() {
    if (!settings.value) return
    try {
      void SaveSettings(settings.value)
    } catch {
      /* 静默失败, 界面已切换 */
    }
  }

  /** 选择预设皮肤(含深/浅), 立即应用并持久化。 */
  function selectSkin(id: string) {
    const meta = PRESET_BY_ID.get(id)
    if (!meta) return
    skinId.value = id
    applyCSS()
    if (settings.value) {
      settings.value.skin = id
      settings.value.skinColor = ''
      settings.value.theme = meta.mode
      persistSettings()
    }
  }

  /** 应用自定义主色 + 深浅模式, 立即生效并持久化。 */
  function applyCustom(color: string, mode: SkinMode) {
    customColor.value = color || '#3D8BFF'
    customMode.value = mode
    skinId.value = CUSTOM_SKIN_ID
    applyCSS()
    if (settings.value) {
      settings.value.skin = CUSTOM_SKIN_ID
      settings.value.skinColor = customColor.value
      settings.value.theme = mode
      persistSettings()
    }
  }

  /** 快速切换深浅(状态栏/快捷入口): 保持当前色系翻转 mode。 */
  function toggleMode() {
    if (skinId.value === CUSTOM_SKIN_ID) {
      applyCustom(customColor.value, activeMode.value === 'dark' ? 'light' : 'dark')
      return
    }
    const meta = PRESET_BY_ID.get(skinId.value)
    if (!meta) return
    // 命名皮肤没有深浅变体(如 One Dark 只有一套), 保持原皮肤不做切换
    if (meta.tone === 'named') return
    selectSkin(`${meta.tone}-${meta.mode === 'dark' ? 'light' : 'dark'}`)
  }

  function applyCSS() {
    applySkinCssVars(activePalette.value)
  }

  /** 用设置快照应用皮肤与字号(主窗口 init 与独立编辑窗口共用)。 */
  function applySettingsSnapshot(s: AppSettings | null) {
    settings.value = s
    if (s) {
      const id = s.skin || ''
      if (id === CUSTOM_SKIN_ID) {
        skinId.value = id
        customColor.value = s.skinColor || '#3D8BFF'
        customMode.value = s.theme === 'light' ? 'light' : 'dark'
      } else if (PRESET_BY_ID.has(id)) {
        skinId.value = id
      } else {
        // 老配置 skin 为空时统一回退到 One Dark(2026-12-19 需求)
        skinId.value = s.theme === 'light' ? 'blue-light' : 'one-dark'
      }
      fontSize.value = s.fontSize || 14
      document.documentElement.style.fontSize = fontSize.value + 'px'
    }
    applyCSS()
  }

  async function init() {
    let s: AppSettings | null = null
    try {
      s = await GetSettings()
    } catch {
      s = null
    }
    applySettingsSnapshot(s)
  }

  async function applyFontSize(size: number) {
    fontSize.value = size
    document.documentElement.style.fontSize = size + 'px'
    if (settings.value) {
      settings.value.fontSize = size
      try {
        await SaveSettings(settings.value)
      } catch {
        /* ignore */
      }
    }
  }

  function setLeftTab(tab: LeftTab) {
    leftTab.value = tab
  }

  function toggleLeft() {
    leftCollapsed.value = !leftCollapsed.value
  }

  return {
    settings,
    skinId,
    customColor,
    customMode,
    activeMode,
    activeToneName,
    activePalette,
    isDark,
    leftTab,
    leftCollapsed,
    fontSize,
    sftpPanelVisible,
    sftpPanelWidth,
    transferHeight,
    transferCollapsed,
    init,
    applySettingsSnapshot,
    selectSkin,
    applyCustom,
    toggleMode,
    applyFontSize,
    setLeftTab,
    toggleLeft,
    toggleSftpPanel,
    setSftpPanelWidth,
    setTransferHeight,
    toggleTransfer
  }
})
