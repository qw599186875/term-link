import {defineStore} from 'pinia'
import {ref} from 'vue'
import {GetSettings, SaveSettings} from '@/bridge'
import {model} from '../../wailsjs/go/models'
import {palette} from '@/theme'

type AppSettings = model.AppSettings

export type LeftTab = 'session' | 'command' | 'macro' | 'note'

export const useUiStore = defineStore('ui', () => {
  const theme = ref<'dark' | 'light'>('dark')
  const settings = ref<AppSettings | null>(null)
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

  async function init() {
    try {
      settings.value = await GetSettings()
      if (settings.value?.theme === 'light') {
        theme.value = 'light'
      }
      fontSize.value = settings.value?.fontSize || 14
      document.documentElement.style.fontSize = fontSize.value + 'px'
    } catch {
      settings.value = null
    }
  }

  async function toggleTheme() {
    const next = theme.value === 'dark' ? 'light' : 'dark'
    theme.value = next
    if (settings.value) {
      settings.value.theme = next
      try {
        await SaveSettings(settings.value)
      } catch {
        /* 静默失败, 界面已切换 */
      }
    }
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
    theme,
    settings,
    leftTab,
    leftCollapsed,
    fontSize,
    palette,
    sftpPanelVisible,
    sftpPanelWidth,
    transferHeight,
    transferCollapsed,
    init,
    toggleTheme,
    applyFontSize,
    setLeftTab,
    toggleLeft,
    toggleSftpPanel,
    setSftpPanelWidth,
    setTransferHeight,
    toggleTransfer
  }
})
