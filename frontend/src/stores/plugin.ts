import {defineStore} from 'pinia'
import {computed, ref} from 'vue'
import {onPluginStatus, PluginList, PluginWindowOpen} from '@/bridge'
import {model} from '@/bridge/models'
import {useTabStore} from '@/stores/tab'

/**
 * 插件状态仓库: 缓存已安装插件列表, 订阅 plugin-status 事件刷新,
 * 并提供「在标签页/独立窗口打开插件面板」的统一入口。
 */
export const usePluginStore = defineStore('plugin', () => {
  const plugins = ref<model.PluginInfo[]>([])
  const loading = ref(false)
  const loaded = ref(false)
  const lastError = ref('')
  /** 插件管理弹窗开关(侧栏/菜单/欢迎页共用入口)。 */
  const managerOpen = ref(false)
  /** 管理弹窗当前选中的插件 id。 */
  const selectedID = ref('')
  let offStatus: (() => void) | null = null

  /** 从后端刷新插件列表(保留上次数据, 失败记录 lastError)。 */
  async function refresh(): Promise<void> {
    loading.value = true
    try {
      plugins.value = (await PluginList()) || []
      loaded.value = true
      lastError.value = ''
    } catch (e) {
      lastError.value = String(e)
    } finally {
      loading.value = false
    }
  }

  /** 首次调用时订阅插件状态事件(全局仅注册一次)。 */
  function ensureSubscribed() {
    if (offStatus) return
    try {
      offStatus = onPluginStatus(() => {
        // 状态事件只带 id/status/error, 这里重新拉取完整列表(含 pid/启用状态)。
        void refresh()
      })
    } catch {
      // 非 Wails 环境(静态预览)无事件系统, 忽略
    }
  }

  async function init(): Promise<void> {
    ensureSubscribed()
    if (!loaded.value) await refresh()
  }

  function byId(id: string): model.PluginInfo | undefined {
    return plugins.value.find((p) => p.id === id)
  }

  /** 已可用的插件面板(已授权且启用), 供侧栏/欢迎页/管理界面直接打开。 */
  const availablePanels = computed(() => {
    const out: {plugin: model.PluginInfo; panel: model.PluginPanel}[] = []
    for (const p of plugins.value) {
      if (!p.approved || !p.enabled) continue
      for (const panel of p.panels || []) out.push({plugin: p, panel})
    }
    return out
  })

  /** 计算面板最终生效的打开位置: 用户覆盖 > 清单声明 > tab。 */
  function openLocationOf(pluginID: string, panelID: string): 'tab' | 'window' {
    const panel = byId(pluginID)?.panels?.find((x) => x.id === panelID)
    if (!panel) return 'tab'
    const override = panel.openLocationOverride
    if (override === 'tab' || override === 'window') return override
    return panel.openLocation === 'window' ? 'window' : 'tab'
  }

  /**
   * 打开插件面板: 按「用户覆盖 > 清单声明 > tab」决定打开位置。
   * 标签页打开返回标签 id; 独立窗口打开返回窗口名(已打开时聚焦已有窗口)。
   */
  async function openPanel(pluginID: string, panelID: string): Promise<string> {
    if (openLocationOf(pluginID, panelID) === 'window') {
      return PluginWindowOpen(pluginID, panelID)
    }
    const p = byId(pluginID)
    const panel = p?.panels?.find((x) => x.id === panelID)
    const title = panel?.title || p?.name || '插件面板'
    const tabStore = useTabStore()
    return tabStore.openTab({kind: 'plugin', title, pluginId: pluginID, panelId: panelID})
  }

  /** 以独立原生窗口打开插件面板(手动提升), 返回窗口名(已打开时聚焦已有窗口)。 */
  async function openWindow(pluginID: string, panelID: string): Promise<string> {
    return PluginWindowOpen(pluginID, panelID)
  }

  /** 打开插件管理弹窗(可指定初始选中的插件)。 */
  function openManager(pluginID = '') {
    managerOpen.value = true
    selectedID.value = pluginID || selectedID.value || plugins.value[0]?.id || ''
  }

  return {
    plugins, loading, loaded, lastError, managerOpen, selectedID, availablePanels,
    init, refresh, byId, openPanel, openWindow, openManager
  }
})
