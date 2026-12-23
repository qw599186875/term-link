import {defineStore} from 'pinia'
import {computed, reactive, ref} from 'vue'
import {
  TunnelAdd, TunnelDelete, TunnelDuplicate, TunnelList, TunnelReorder, TunnelStart, TunnelStartAll,
  TunnelStates, TunnelStop, TunnelStopAll, TunnelUpdate
} from '@/bridge'
import {model} from '@/bridge/models'

type TunnelConfig = model.TunnelConfig
type TunnelRunState = model.TunnelRunState

/** 隧道配置与运行状态(运行状态由 TunnelStates 轮询)。 */
export const useTunnelStore = defineStore('tunnel', () => {
  const list = ref<TunnelConfig[]>([])
  const states = reactive<Record<string, TunnelRunState>>({})
  const ready = ref(false)

  const runningCount = computed(() => Object.values(states).filter((s) => s.running).length)

  async function loadConfig() {
    list.value = (await TunnelList()) ?? []
    ready.value = true
  }

  async function save(item: TunnelConfig, isNew: boolean) {
    if (isNew) await TunnelAdd(item)
    else await TunnelUpdate(item)
    await loadConfig()
  }

  /** 仅更新隧道的自动启动/自动重连开关, 其余配置保持不变。 */
  async function updateFlags(item: TunnelConfig, patch: Partial<Pick<TunnelConfig, 'autoStart' | 'autoReconnect'>>) {
    const payload = new model.TunnelConfig({
      id: item.id,
      name: item.name,
      tunnelType: item.tunnelType,
      sshSessionId: item.sshSessionId,
      localHost: item.localHost,
      localPort: item.localPort,
      remoteHost: item.remoteHost,
      remotePort: item.remotePort,
      autoStart: item.autoStart,
      autoReconnect: item.autoReconnect,
      reconnectInterval: item.reconnectInterval,
      active: item.active,
      proxyRules: item.proxyRules,
      proxyDefaultAction: item.proxyDefaultAction,
      // 保留动态隧道转发模式, 避免快捷开关覆盖后丢失。
      forwardMode: item.forwardMode,
      sortOrder: item.sortOrder,
      createdAt: item.createdAt,
      updatedAt: new Date().toISOString(),
      ...patch
    })
    await save(payload, false)
  }

  async function remove(id: string) {
    await TunnelDelete(id)
    await loadConfig()
  }

  /** 复制隧道, 返回新建的配置。 */
  async function duplicate(id: string) {
    const created = await TunnelDuplicate(id)
    await loadConfig()
    return created
  }

  /** 按给定 id 顺序重排隧道; 先本地更新再落盘, 失败时重新加载。 */
  async function reorder(ids: string[]) {
    const byId = new Map(list.value.map((t) => [t.id, t]))
    const idSet = new Set(ids)
    const ordered = ids.map((id) => byId.get(id)).filter((t): t is TunnelConfig => Boolean(t))
    const rest = list.value.filter((t) => !idSet.has(t.id))
    list.value = [...ordered, ...rest]
    try {
      await TunnelReorder(ids)
    } catch (e) {
      await loadConfig().catch(() => undefined)
      throw e
    }
  }

  async function refreshStates() {
    const arr = (await TunnelStates()) ?? []
    const keys = new Set(arr.map((s) => s.id))
    for (const k of Object.keys(states)) if (!keys.has(k)) delete states[k]
    for (const s of arr) states[s.id] = s
  }

  async function toggle(id: string) {
    if (states[id]?.running) {
      await TunnelStop(id)
    } else {
      await TunnelStart(id)
    }
    await refreshStates()
  }

  async function startAll() {
    await TunnelStartAll()
    await refreshStates()
  }

  async function stopAll() {
    await TunnelStopAll()
    await refreshStates()
  }

  return {
    list, states, ready, runningCount,
    loadConfig, save, updateFlags, remove, duplicate, reorder, refreshStates, toggle, startAll, stopAll
  }
})
