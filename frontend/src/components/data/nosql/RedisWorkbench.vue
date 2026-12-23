<script lang="ts" setup>
// Redis 工作台(参照 RedisDesktopManager): 左侧逻辑库树 + 键前缀目录树(分隔符可配置),
// 右侧键详情(按类型编辑, String 支持字符串/Hex/Base64) + 原始命令控制台。
// 键列表只加载键名与类型, 点击键后才读取值; 删除/清空/按模式批量操作/TTL 变更/非只读命令均需二次确认。
import {computed, nextTick, onMounted, reactive, ref, watch} from 'vue'
import {NButton, useMessage} from 'naive-ui'
import {
  Braces, ChevronRight, Clock, Database, Eraser, Folder, FolderOpen, Hash, KeyRound, Layers, List, Network, Plus,
  RefreshCw, Save, Search, Terminal, Trash2, Type, X, Zap
} from 'lucide-vue-next'
import ResizableSplit from '@/components/common/ResizableSplit.vue'
import ModalFrame from '@/components/common/ModalFrame.vue'
import ConfirmDialog from '@/components/data/common/ConfirmDialog.vue'
import {
  RedisDelKey, RedisDeleteByPattern, RedisExpireByPattern, RedisExpireKey, RedisFlushDB, RedisGetKey,
  RedisHashDelete, RedisHashSet, RedisInfo, RedisListInsert, RedisListPush, RedisListRemove, RedisListSet,
  RedisPersistKey, RedisRawCommand, RedisRenameKey, RedisScan, RedisSelectDB, RedisSetAdd, RedisSetRemove,
  RedisSetStringRaw, RedisStreamAdd, RedisZSetRemove, RedisZSetSet
} from '@/bridge'
import {model} from '@/bridge/models'

const props = defineProps<{
  connectionId: string
  connected: boolean
  active?: boolean
  /** 连接主机名(仅用于左侧树根节点展示)。 */
  host?: string
}>()

const message = useMessage()

function errText(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
}

/* ---------------- 值编码(字符串 / Hex / Base64) ---------------- */

type StringFormat = 'string' | 'hex' | 'base64'

const stringFormatOptions: {label: string; value: StringFormat}[] = [
  {label: '字符串', value: 'string'},
  {label: 'Hex', value: 'hex'},
  {label: 'Base64', value: 'base64'}
]

const utf8Decoder = new TextDecoder('utf-8')
const utf8Encoder = new TextEncoder()

/** Base64 文本解码为原始字节。 */
function base64ToBytes(b64: string): Uint8Array {
  const bin = atob(b64.replace(/\s+/g, ''))
  const out = new Uint8Array(bin.length)
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i)
  return out
}

/** 原始字节编码为 Base64 文本(分块避免参数栈溢出)。 */
function bytesToBase64(bytes: Uint8Array): string {
  let bin = ''
  const chunk = 0x8000
  for (let i = 0; i < bytes.length; i += chunk) {
    bin += String.fromCharCode(...bytes.subarray(i, i + chunk))
  }
  return btoa(bin)
}

/** 原始字节编码为小写十六进制文本。 */
function bytesToHex(bytes: Uint8Array): string {
  let out = ''
  for (const b of bytes) out += b.toString(16).padStart(2, '0')
  return out
}

/** 十六进制文本解析为原始字节(忽略空白, 校验字符与偶数长度)。 */
function hexToBytes(text: string): Uint8Array {
  const clean = text.replace(/\s+/g, '')
  if (!/^[0-9a-fA-F]*$/.test(clean)) throw new Error('Hex 只能包含 0-9 a-f 字符')
  if (clean.length % 2 !== 0) throw new Error('Hex 字符长度必须为偶数')
  const out = new Uint8Array(clean.length / 2)
  for (let i = 0; i < out.length; i++) out[i] = parseInt(clean.slice(i * 2, i * 2 + 2), 16)
  return out
}

/** 原始字节按指定格式输出文本。 */
function bytesToFormatText(bytes: Uint8Array, fmt: StringFormat): string {
  if (fmt === 'hex') return bytesToHex(bytes)
  if (fmt === 'base64') return bytesToBase64(bytes)
  return utf8Decoder.decode(bytes)
}

/** 指定格式文本解析为原始字节; 格式不合法时抛出错误。 */
function textToBytes(text: string, fmt: StringFormat): Uint8Array {
  if (fmt === 'hex') return hexToBytes(text)
  if (fmt === 'base64') {
    let clean = text.replace(/\s+/g, '')
    if (!/^[A-Za-z0-9+/]*={0,2}$/.test(clean)) throw new Error('Base64 格式不合法')
    while (clean.length % 4 !== 0) clean += '='
    return base64ToBytes(clean)
  }
  return utf8Encoder.encode(text)
}

function formatLabel(fmt: StringFormat): string {
  return stringFormatOptions.find((x) => x.value === fmt)?.label || fmt
}

/* ---------------- 二次确认通用 ---------------- */

const confirmState = reactive({show: false, title: '', message: '', confirmText: '确认', danger: false})
let confirmAction: (() => void | Promise<void>) | null = null

function askConfirm(
  opts: {title: string; message?: string; confirmText?: string; danger?: boolean},
  action: () => void | Promise<void>
) {
  confirmState.title = opts.title
  confirmState.message = opts.message || ''
  confirmState.confirmText = opts.confirmText || '确认'
  confirmState.danger = Boolean(opts.danger)
  confirmAction = action
  confirmState.show = true
}

async function runConfirm() {
  confirmState.show = false
  const fn = confirmAction
  confirmAction = null
  if (fn) await fn()
}

function cancelConfirm() {
  confirmAction = null
}

/* ---------------- 服务信息 / 逻辑库 ---------------- */

const info = ref<model.RedisInfoResult | null>(null)
const infoLoading = ref(false)
const curDB = ref(0)
const dbLoaded = ref(false)
const switchingDB = ref(false)

const dbList = computed(() => {
  const inf = info.value
  const total = Math.max(1, inf?.databases || 16)
  const ksMap = new Map<number, model.RedisDBStat>()
  for (const k of inf?.keyspace || []) ksMap.set(k.db, k)
  let maxDb = total - 1
  for (const k of ksMap.keys()) if (k > maxDb) maxDb = k
  if (maxDb > 255) maxDb = 255
  const out: {db: number; keys: number; expires: number}[] = []
  for (let i = 0; i <= maxDb; i++) {
    const s = ksMap.get(i)
    out.push({db: i, keys: s?.keys || 0, expires: s?.expires || 0})
  }
  return out
})

async function loadInfo() {
  if (infoLoading.value) return
  infoLoading.value = true
  try {
    const res = await RedisInfo(props.connectionId)
    info.value = res
    if (res && !dbLoaded.value) {
      curDB.value = res.db || 0
    }
  } catch (e) {
    message.error('读取 Redis 信息失败: ' + errText(e))
  } finally {
    infoLoading.value = false
  }
}

/* ---------------- 键扫描 ---------------- */

const pattern = ref('*')
const typeFilter = ref('')
const keys = ref<model.RedisKeyInfo[]>([])
const cursor = ref(0)
const scanning = ref(false)
const expandedDB = ref(-1)

const typeOptions = ['string', 'hash', 'list', 'set', 'zset', 'stream']

/* ---------------- 键分层配置 ---------------- */

// 键前缀分层分隔符, 默认按 ":" 分层; 留空表示不分组平铺展示; 记忆到 localStorage。
const keySep = ref(localStorage.getItem('tl.redis.keySep') ?? ':')
watch(keySep, (v) => {
  try {
    localStorage.setItem('tl.redis.keySep', v)
  } catch { /* 本地存储不可用时忽略 */ }
})

interface KeyTreeNode {
  /** 节点路径(由分隔符拼接的完整前缀), 用于展开状态定位。 */
  path: string
  /** 节点展示名称(最后一段)。 */
  label: string
  /** 子节点(子前缀或更深层键)。 */
  children: KeyTreeNode[]
  /** 当前节点本身对应的 Redis 键(允许某前缀本身也是键)。 */
  keyInfo?: model.RedisKeyInfo
  /** 节点下包含的键总数(含自身)。 */
  count: number
}

const sortedKeyTree = computed<KeyTreeNode[]>(() => {
  const sep = keySep.value
  const root: KeyTreeNode = {path: '', label: '', children: [], count: 0}
  const nodeByPath = new Map<string, KeyTreeNode>([['', root]])
  for (const k of keys.value) {
    if (!sep) {
      // 不分组: 全部作为根级叶子键。
      root.children.push({path: k.key, label: k.key, children: [], keyInfo: k, count: 1})
      continue
    }
    const parts = k.key.split(sep)
    if (parts.length <= 1) {
      root.children.push({path: k.key, label: k.key, children: [], keyInfo: k, count: 1})
      continue
    }
    let cur = root
    const prefixParts: string[] = []
    for (let i = 0; i < parts.length; i++) {
      prefixParts.push(parts[i])
      // 保留空段(如 a::b 或 :lead), 保证不同键的前缀路径唯一且与真实键结构一致。
      const path = prefixParts.join(sep)
      let node = nodeByPath.get(path)
      if (!node) {
        node = {path, label: parts[i] === '' ? '(空)' : parts[i], children: [], count: 0}
        nodeByPath.set(path, node)
        cur.children.push(node)
      }
      if (i === parts.length - 1) node.keyInfo = k
      cur = node
    }
  }
  const finalize = (node: KeyTreeNode): number => {
    let n = node.keyInfo ? 1 : 0
    for (const child of node.children) n += finalize(child)
    node.count = n
    return n
  }
  for (const child of root.children) finalize(child)
  const sortNodes = (nodes: KeyTreeNode[]) => {
    nodes.sort((a, b) => {
      const af = a.children.length > 0 ? 0 : 1
      const bf = b.children.length > 0 ? 0 : 1
      if (af !== bf) return af - bf
      return a.label.localeCompare(b.label)
    })
    for (const n of nodes) if (n.children.length) sortNodes(n.children)
  }
  sortNodes(root.children)
  return root.children
})

const expandedFolders = reactive(new Set<string>())

interface VisibleKeyRow {
  type: 'folder' | 'key'
  path: string
  label: string
  depth: number
  count: number
  hasChildren: boolean
  keyInfo?: model.RedisKeyInfo
}

const visibleKeyRows = computed<VisibleKeyRow[]>(() => {
  const rows: VisibleKeyRow[] = []
  const walk = (nodes: KeyTreeNode[], depth: number) => {
    for (const n of nodes) {
      const hasChildren = n.children.length > 0
      rows.push({
        type: n.keyInfo ? 'key' : 'folder',
        path: n.path,
        label: n.label,
        depth,
        count: n.count,
        hasChildren,
        keyInfo: n.keyInfo
      })
      if (hasChildren && expandedFolders.has(n.path)) walk(n.children, depth + 1)
    }
  }
  walk(sortedKeyTree.value, 0)
  return rows
})

function toggleFolder(path: string) {
  if (expandedFolders.has(path)) expandedFolders.delete(path)
  else expandedFolders.add(path)
}

function onKeyRowClick(row: VisibleKeyRow) {
  if (row.keyInfo) void selectKey(row.keyInfo.key)
  else if (row.hasChildren) toggleFolder(row.path)
}

function isDbExpanded(db: number): boolean {
  return curDB.value === db && expandedDB.value === db
}

function toggleDbExpand(db: number) {
  if (switchingDB.value) return
  if (curDB.value !== db) {
    void selectDB(db)
    return
  }
  expandedDB.value = expandedDB.value === db ? -1 : db
}

function onDbClick(db: number) {
  if (switchingDB.value) return
  if (curDB.value !== db) {
    void selectDB(db)
    return
  }
  expandedDB.value = db
}

function keyTypeIcon(type?: string) {
  switch (type) {
    case 'string':
      return Type
    case 'hash':
      return Hash
    case 'list':
      return List
    case 'set':
      return Layers
    case 'zset':
      return Braces
    case 'stream':
      return Zap
    default:
      return KeyRound
  }
}

function keyTypeColor(type?: string): string {
  switch (type) {
    case 'string':
      return 'text-success'
    case 'hash':
      return 'text-primary'
    case 'list':
      return 'text-warn'
    case 'set':
      return 'text-danger'
    case 'zset':
      return 'text-violet'
    case 'stream':
      return 'text-info'
    default:
      return 'text-text-dim'
  }
}

const SCAN_AUTO_LIMIT = 2000
// 当前扫描序号: 切换库/重新扫描时递增, 旧请求返回后发现序号不一致则丢弃结果, 避免串库。
let scanSeq = 0

async function scanFirst() {
  if (scanning.value) return
  const seq = ++scanSeq
  scanning.value = true
  const reqPattern = pattern.value.trim() || '*'
  const reqType = typeFilter.value || ''
  try {
    const res = await RedisScan(props.connectionId, new model.RedisScanRequest({
      pattern: reqPattern,
      cursor: 0,
      count: 1000,
      type: reqType
    }))
    if (seq !== scanSeq) return
    const merged: model.RedisKeyInfo[] = []
    const seen = new Set<string>()
    const append = (list?: model.RedisKeyInfo[]) => {
      for (const k of list || []) {
        if (!seen.has(k.key)) {
          seen.add(k.key)
          merged.push(k)
        }
      }
    }
    append(res?.keys)
    let next = res?.cursor || 0
    // 小/中库自动续扫, 避免一次只加载默认 page 导致树不完整; 超过上限后由「加载更多」按钮手动继续。
    let pages = 0
    while (next !== 0 && merged.length < SCAN_AUTO_LIMIT && pages < 20) {
      const more = await RedisScan(props.connectionId, new model.RedisScanRequest({
        pattern: reqPattern,
        cursor: next,
        count: 1000,
        type: reqType
      }))
      if (seq !== scanSeq) return
      append(more?.keys)
      next = more?.cursor || 0
      pages++
    }
    keys.value = merged
    cursor.value = next
    dbLoaded.value = true
  } catch (e) {
    if (seq === scanSeq) message.error('扫描键失败: ' + errText(e))
  } finally {
    if (seq === scanSeq) scanning.value = false
  }
}

/** 终止可能仍在进行的旧扫描并重新开始(过滤条件变更/手动刷新场景)。 */
function restartScan() {
  scanSeq++
  scanning.value = false
  return scanFirst()
}

/** 修改过滤条件后重新扫描, 并重置目录展开状态。 */
function applyFilter() {
  expandedFolders.clear()
  void restartScan()
}

async function scanMore() {
  if (scanning.value || cursor.value === 0) return
  const seq = scanSeq
  scanning.value = true
  try {
    const res = await RedisScan(props.connectionId, new model.RedisScanRequest({
      pattern: pattern.value.trim() || '*',
      cursor: cursor.value,
      count: 1000,
      type: typeFilter.value || ''
    }))
    if (seq !== scanSeq) return
    const merged = keys.value.slice()
    const seen = new Set(merged.map((k) => k.key))
    for (const k of res?.keys || []) {
      if (!seen.has(k.key)) {
        merged.push(k)
        seen.add(k.key)
      }
    }
    keys.value = merged
    cursor.value = res?.cursor || 0
  } catch (e) {
    if (seq === scanSeq) message.error('加载更多键失败: ' + errText(e))
  } finally {
    if (seq === scanSeq) scanning.value = false
  }
}

async function selectDB(db: number) {
  if (db === curDB.value && dbLoaded.value) {
    expandedDB.value = db
    return
  }
  if (switchingDB.value) return
  switchingDB.value = true
  try {
    await RedisSelectDB(props.connectionId, db)
    // 取消可能仍在进行的旧库扫描, 防止旧结果回写到新库。
    scanSeq++
    scanning.value = false
    curDB.value = db
    expandedDB.value = db
    selectedKey.value = ''
    detail.value = null
    keys.value = []
    cursor.value = 0
    dbLoaded.value = false
    expandedFolders.clear()
    await loadInfo()
    await scanFirst()
  } catch (e) {
    message.error('切换逻辑库失败: ' + errText(e))
  } finally {
    switchingDB.value = false
  }
}

/* ---------------- 数据库批量操作(清空/按模式删除/TTL) ---------------- */

function askFlushDB() {
  if (switchingDB.value) return
  const db = curDB.value
  askConfirm({
    title: '清空逻辑库',
    message: `确认清空当前逻辑库 db${db} 的全部键(FLUSHDB)？该操作不可恢复。`,
    confirmText: '清空当前库',
    danger: true
  }, async () => {
    try {
      await RedisFlushDB(props.connectionId)
      selectedKey.value = ''
      detail.value = null
      detailError.value = ''
      expandedFolders.clear()
      message.success(`已清空逻辑库 db${db}`)
      await refreshAll()
    } catch (e) {
      message.error(errText(e))
    }
  })
}

const bulkOpen = ref(false)
const bulkBusy = ref(false)
const bulkMode = ref<'delete' | 'expire'>('delete')
const bulkForm = reactive({pattern: '*', ttl: 0})

function openBulk(mode: 'delete' | 'expire') {
  bulkMode.value = mode
  bulkForm.pattern = pattern.value.trim() || '*'
  bulkForm.ttl = ttlInput.value > 0 ? ttlInput.value : 0
  bulkOpen.value = true
}

async function runBulk(mode: 'delete' | 'expire', pat: string, ttl: number) {
  bulkBusy.value = true
  try {
    const res = mode === 'delete'
      ? await RedisDeleteByPattern(props.connectionId, pat)
      : await RedisExpireByPattern(props.connectionId, pat, ttl)
    const matched = res?.matched ?? 0
    const affected = res?.affected ?? 0
    message.success(mode === 'delete'
      ? `模式「${res?.pattern || pat}」匹配 ${matched} 个键, 实际删除 ${affected} 个`
      : `模式「${res?.pattern || pat}」匹配 ${matched} 个键, 实际设置 TTL ${affected} 个`)
    if (mode === 'delete') {
      selectedKey.value = ''
      detail.value = null
      detailError.value = ''
    }
    await refreshAll()
  } catch (e) {
    message.error(errText(e))
  } finally {
    bulkBusy.value = false
  }
}

function submitBulk() {
  const pat = bulkForm.pattern.trim() || '*'
  if (bulkMode.value === 'expire') {
    const ttl = Math.trunc(Number(bulkForm.ttl))
    if (!Number.isFinite(ttl) || ttl <= 0) return message.warning('过期时间必须为大于 0 的整数秒')
    askConfirm({
      title: '按过滤模式设置 TTL',
      message: `确认对当前库 db${curDB.value} 中匹配「${pat}」的键设置 TTL = ${ttl} 秒？已存在过期时间的键会被覆盖。`,
      confirmText: '设置 TTL'
    }, async () => {
      bulkOpen.value = false
      await runBulk('expire', pat, ttl)
    })
  } else {
    askConfirm({
      title: '按过滤模式删除键',
      message: `确认删除当前库 db${curDB.value} 中匹配「${pat}」的全部键？该操作不可恢复。`,
      confirmText: '删除匹配键',
      danger: true
    }, async () => {
      bulkOpen.value = false
      await runBulk('delete', pat, 0)
    })
  }
}

/* ---------------- 键详情 ---------------- */

const selectedKey = ref('')
const detail = ref<model.RedisKeyValue | null>(null)
const detailLoading = ref(false)
const detailBusy = ref(false)
const detailError = ref('')

// 各类型编辑缓冲
const stringTTL = ref(0)
// 字符串值: 以原始字节为基准, 支持 字符串 / Hex / Base64 三种查看与写入格式。
const persistedStringBytes = ref<Uint8Array | null>(null)
const stringFormat = ref<StringFormat>('string')
const stringInput = ref('')
const stringDirty = ref(false)
let lastStringKey = ''
const stringByteSize = computed(() => {
  try {
    return textToBytes(stringInput.value, stringFormat.value).length
  } catch {
    return null
  }
})
const hashRows = ref<{field: string; value: string}[]>([])
const listRows = ref<string[]>([])
const setItems = ref<string[]>([])
const zsetRows = ref<{member: string; score: string}[]>([])

// 新增输入
const hashNewField = ref('')
const hashNewValue = ref('')
const listNewValue = ref('')
const listNewIndex = ref('')
const setNewMember = ref('')
const zsetNewMember = ref('')
const zsetNewScore = ref('0')
const streamNewFields = ref('')
const ttlInput = ref(0)

const streamEntries = computed(() => detail.value?.stream || [])

function ttlText(ttl: number): string {
  if (ttl === -2) return '键不存在'
  if (ttl < 0) return '永久'
  return ttl + 's'
}

function typeClass(type?: string): string {
  switch (type) {
    case 'string':
      return 'bg-success/10 text-success'
    case 'hash':
      return 'bg-primary/10 text-primary'
    case 'list':
      return 'bg-warn/10 text-warn'
    case 'set':
      return 'bg-danger/10 text-danger'
    case 'zset':
      return 'bg-violet/15 text-violet'
    case 'stream':
      return 'bg-info/15 text-info'
    default:
      return 'bg-raised text-text-dim'
  }
}

function syncBuffers(v: model.RedisKeyValue) {
  stringTTL.value = v.ttl > 0 ? v.ttl : 0
  // 同一键刷新时保留当前查看格式, 切换键时回到默认字符串格式。
  const fmt: StringFormat = v.key === lastStringKey ? stringFormat.value : 'string'
  lastStringKey = v.key
  let bytes: Uint8Array
  if (v.stringBase64) {
    try {
      bytes = base64ToBytes(v.stringBase64)
    } catch {
      bytes = new Uint8Array(0)
    }
  } else {
    bytes = utf8Encoder.encode(v.stringValue || '')
  }
  persistedStringBytes.value = bytes
  stringFormat.value = fmt
  stringInput.value = bytesToFormatText(bytes, fmt)
  stringDirty.value = false
  hashRows.value = (v.hash || []).map((x) => ({field: x.field, value: x.value}))
  listRows.value = (v.list || []).slice()
  setItems.value = (v.set || []).slice()
  zsetRows.value = (v.zset || []).map((x) => ({member: x.member, score: String(x.score)}))
  ttlInput.value = v.ttl > 0 ? v.ttl : 0
}

async function loadDetail(key: string) {
  if (!key) return
  detailLoading.value = true
  detailError.value = ''
  try {
    const res = await RedisGetKey(props.connectionId, key)
    detail.value = res
    if (res) syncBuffers(res)
    else detailError.value = '键不存在或已过期'
  } catch (e) {
    detail.value = null
    detailError.value = errText(e)
    message.error('读取键详情失败: ' + detailError.value)
  } finally {
    detailLoading.value = false
  }
}

async function selectKey(key: string) {
  selectedKey.value = key
  tab.value = 'detail'
  await loadDetail(key)
}

async function refreshAll() {
  await loadInfo()
  await restartScan()
}

async function refreshAfterWrite(reloadDetail = true) {
  if (reloadDetail && selectedKey.value) await loadDetail(selectedKey.value)
  await refreshAll()
}

/* ---------------- 键操作(删除/重命名/TTL) ---------------- */

function askDeleteKey(key: string) {
  askConfirm({
    title: '删除键',
    message: `确认删除键「${key}」？该操作不可恢复。`,
    confirmText: '删除',
    danger: true
  }, async () => {
    try {
      await RedisDelKey(props.connectionId, key)
      message.success('已删除键: ' + key)
      if (selectedKey.value === key) {
        selectedKey.value = ''
        detail.value = null
        detailError.value = ''
      }
      await refreshAll()
    } catch (e) {
      message.error(errText(e))
    }
  })
}

const renameOpen = ref(false)
const renameOld = ref('')
const renameNew = ref('')

function openRename() {
  if (!detail.value) return
  renameOld.value = detail.value.key
  renameNew.value = detail.value.key
  renameOpen.value = true
}

async function doRename() {
  const target = renameNew.value.trim()
  if (!target) return message.warning('请输入新键名')
  if (target === renameOld.value) return message.warning('新键名与原键名相同')
  detailBusy.value = true
  try {
    await RedisRenameKey(props.connectionId, renameOld.value, target)
    const old = renameOld.value
    renameOpen.value = false
    message.success('键已重命名')
    if (selectedKey.value === old) selectedKey.value = target
    await loadDetail(target)
    await refreshAll()
  } catch (e) {
    message.error(errText(e))
  } finally {
    detailBusy.value = false
  }
}

function askSetTTL() {
  const key = detail.value?.key
  if (!key) return
  const ttl = Math.trunc(Number(ttlInput.value))
  if (!Number.isFinite(ttl) || ttl <= 0) return message.warning('过期时间必须为大于 0 的整数秒')
  askConfirm({
    title: '设置过期时间',
    message: `确认将键「${key}」的过期时间设置为 ${ttl} 秒？`,
    confirmText: '设置'
  }, async () => {
    try {
      await RedisExpireKey(props.connectionId, key, ttl)
      message.success('过期时间已设置')
      await refreshAfterWrite()
    } catch (e) {
      message.error(errText(e))
    }
  })
}

function askPersistTTL() {
  const key = detail.value?.key
  if (!key) return
  askConfirm({
    title: '移除过期时间',
    message: `确认移除键「${key}」的过期时间(变为永久保存)？`,
    confirmText: '移除过期时间'
  }, async () => {
    try {
      await RedisPersistKey(props.connectionId, key)
      message.success('已移除过期时间')
      await refreshAfterWrite()
    } catch (e) {
      message.error(errText(e))
    }
  })
}

/* ---------------- String ---------------- */

function formatStringJSON() {
  if (stringFormat.value !== 'string') return
  try {
    const parsed = JSON.parse(stringInput.value)
    stringInput.value = JSON.stringify(parsed, null, 2)
    stringDirty.value = true
  } catch (e) {
    message.warning('不是合法 JSON: ' + errText(e))
  }
}

/** 切换字符串值的查看/编辑格式; 未保存编辑会按当前格式转码后继续编辑, 格式不合法则拒绝切换。 */
function switchStringFormat(fmt: StringFormat) {
  if (fmt === stringFormat.value) return
  let bytes: Uint8Array
  if (!stringDirty.value && persistedStringBytes.value) {
    bytes = persistedStringBytes.value
  } else {
    try {
      bytes = textToBytes(stringInput.value, stringFormat.value)
    } catch (e) {
      message.warning('当前内容无法转换为其他格式: ' + errText(e))
      return
    }
  }
  stringFormat.value = fmt
  stringInput.value = bytesToFormatText(bytes, fmt)
}

async function saveString() {
  const key = detail.value?.key
  if (!key) return
  const ttl = Math.trunc(Number(stringTTL.value) || 0)
  if (ttl < 0) return message.warning('TTL 不能为负数')
  let bytes: Uint8Array
  try {
    bytes = textToBytes(stringInput.value, stringFormat.value)
  } catch (e) {
    return message.warning(`${formatLabel(stringFormat.value)} 值不合法: ` + errText(e))
  }
  detailBusy.value = true
  try {
    await RedisSetStringRaw(props.connectionId, key, bytesToBase64(bytes), ttl)
    persistedStringBytes.value = bytes
    stringDirty.value = false
    message.success(`字符串值已按${formatLabel(stringFormat.value)}格式保存`)
    await refreshAfterWrite()
  } catch (e) {
    message.error(errText(e))
  } finally {
    detailBusy.value = false
  }
}

/* ---------------- Hash ---------------- */

async function addHashField() {
  const key = detail.value?.key
  if (!key) return
  const field = hashNewField.value.trim()
  if (!field) return message.warning('请输入 Hash 字段名')
  detailBusy.value = true
  try {
    await RedisHashSet(props.connectionId, key, field, hashNewValue.value)
    hashNewField.value = ''
    hashNewValue.value = ''
    message.success('字段已写入')
    await refreshAfterWrite()
  } catch (e) {
    message.error(errText(e))
  } finally {
    detailBusy.value = false
  }
}

async function saveHashField(r: {field: string; value: string}) {
  const key = detail.value?.key
  if (!key) return
  detailBusy.value = true
  try {
    await RedisHashSet(props.connectionId, key, r.field, r.value)
    message.success('字段值已保存')
    await refreshAfterWrite()
  } catch (e) {
    message.error(errText(e))
  } finally {
    detailBusy.value = false
  }
}

function askDeleteHashField(field: string) {
  const key = detail.value?.key
  if (!key) return
  askConfirm({
    title: '删除 Hash 字段',
    message: `确认删除键「${key}」的字段「${field}」？`,
    confirmText: '删除',
    danger: true
  }, async () => {
    try {
      await RedisHashDelete(props.connectionId, key, field)
      message.success('字段已删除')
      await refreshAfterWrite()
    } catch (e) {
      message.error(errText(e))
    }
  })
}

/* ---------------- List ---------------- */

async function listPush(left: boolean) {
  const key = detail.value?.key
  if (!key) return
  const val = listNewValue.value
  if (val === '') return message.warning('请输入要插入的值(可为空字符串前请确认)')
  detailBusy.value = true
  try {
    await RedisListPush(props.connectionId, key, val, left)
    listNewValue.value = ''
    message.success(left ? '已头插元素' : '已尾插元素')
    await refreshAfterWrite()
  } catch (e) {
    message.error(errText(e))
  } finally {
    detailBusy.value = false
  }
}

async function listInsertAt() {
  const key = detail.value?.key
  if (!key) return
  if (listNewIndex.value.trim() === '') return message.warning('请输入插入下标(支持负数)')
  const idx = Number(listNewIndex.value)
  if (!Number.isInteger(idx)) return message.warning('下标必须为整数')
  detailBusy.value = true
  try {
    await RedisListInsert(props.connectionId, key, idx, listNewValue.value)
    listNewValue.value = ''
    listNewIndex.value = ''
    message.success('已按下标插入元素')
    await refreshAfterWrite()
  } catch (e) {
    message.error(errText(e))
  } finally {
    detailBusy.value = false
  }
}

async function saveListAt(index: number) {
  const key = detail.value?.key
  if (!key) return
  detailBusy.value = true
  try {
    await RedisListSet(props.connectionId, key, index, listRows.value[index])
    message.success(`已保存下标 ${index}`)
    await refreshAfterWrite()
  } catch (e) {
    message.error(errText(e))
  } finally {
    detailBusy.value = false
  }
}

function askRemoveListAt(index: number) {
  const key = detail.value?.key
  if (!key) return
  askConfirm({
    title: '删除 List 元素',
    message: `确认删除键「${key}」下标 ${index} 的元素「${listRows.value[index] ?? ''}」？`,
    confirmText: '删除',
    danger: true
  }, async () => {
    try {
      await RedisListRemove(props.connectionId, key, index)
      message.success('元素已删除')
      await refreshAfterWrite()
    } catch (e) {
      message.error(errText(e))
    }
  })
}

/* ---------------- Set ---------------- */

async function addSetMember() {
  const key = detail.value?.key
  if (!key) return
  const member = setNewMember.value
  if (member === '') return message.warning('请输入成员值')
  detailBusy.value = true
  try {
    await RedisSetAdd(props.connectionId, key, member)
    setNewMember.value = ''
    message.success('成员已添加')
    await refreshAfterWrite()
  } catch (e) {
    message.error(errText(e))
  } finally {
    detailBusy.value = false
  }
}

function askRemoveSetMember(member: string) {
  const key = detail.value?.key
  if (!key) return
  askConfirm({
    title: '删除 Set 成员',
    message: `确认从键「${key}」移除成员「${member}」？`,
    confirmText: '移除',
    danger: true
  }, async () => {
    try {
      await RedisSetRemove(props.connectionId, key, member)
      message.success('成员已移除')
      await refreshAfterWrite()
    } catch (e) {
      message.error(errText(e))
    }
  })
}

/* ---------------- ZSet ---------------- */

async function saveZSetMember(member: string, scoreText: string) {
  const key = detail.value?.key
  if (!key) return
  const score = Number(scoreText)
  if (!Number.isFinite(score)) return message.warning('分数必须为数字')
  detailBusy.value = true
  try {
    await RedisZSetSet(props.connectionId, key, member, score)
    message.success('成员分数已保存')
    await refreshAfterWrite()
  } catch (e) {
    message.error(errText(e))
  } finally {
    detailBusy.value = false
  }
}

async function addZSetMember() {
  const key = detail.value?.key
  if (!key) return
  const member = zsetNewMember.value
  if (!member) return message.warning('请输入 ZSet 成员')
  const score = Number(zsetNewScore.value)
  if (!Number.isFinite(score)) return message.warning('分数必须为数字')
  detailBusy.value = true
  try {
    await RedisZSetSet(props.connectionId, key, member, score)
    zsetNewMember.value = ''
    message.success('成员已写入')
    await refreshAfterWrite()
  } catch (e) {
    message.error(errText(e))
  } finally {
    detailBusy.value = false
  }
}

function askRemoveZSetMember(member: string) {
  const key = detail.value?.key
  if (!key) return
  askConfirm({
    title: '删除 ZSet 成员',
    message: `确认从键「${key}」移除成员「${member}」？`,
    confirmText: '移除',
    danger: true
  }, async () => {
    try {
      await RedisZSetRemove(props.connectionId, key, member)
      message.success('成员已移除')
      await refreshAfterWrite()
    } catch (e) {
      message.error(errText(e))
    }
  })
}

/* ---------------- Stream ---------------- */

async function addStreamEntry() {
  const key = detail.value?.key
  if (!key) return
  let fields: Record<string, string>
  try {
    const obj = JSON.parse(streamNewFields.value || '{}')
    if (!obj || typeof obj !== 'object' || Array.isArray(obj)) throw new Error('需要 JSON 对象')
    fields = {}
    for (const [k, v] of Object.entries(obj)) {
      fields[k] = v === null || v === undefined ? '' : typeof v === 'string' ? v : JSON.stringify(v)
    }
    if (!Object.keys(fields).length) throw new Error('至少需要一个字段')
  } catch (e) {
    return message.warning('Stream 字段需为 JSON 对象: ' + errText(e))
  }
  detailBusy.value = true
  try {
    const id = await RedisStreamAdd(props.connectionId, key, fields)
    streamNewFields.value = ''
    message.success('已追加条目: ' + id)
    await refreshAfterWrite()
  } catch (e) {
    message.error(errText(e))
  } finally {
    detailBusy.value = false
  }
}

/* ---------------- 新建键 ---------------- */

const createOpen = ref(false)
const createBusy = ref(false)
const createForm = reactive({
  key: '',
  type: 'string',
  value: '',
  format: 'string' as StringFormat,
  ttl: 0,
  field: '',
  member: '',
  score: '0',
  fieldsText: ''
})

function openCreate() {
  createForm.key = ''
  createForm.type = 'string'
  createForm.value = ''
  createForm.format = 'string'
  createForm.ttl = 0
  createForm.field = ''
  createForm.member = ''
  createForm.score = '0'
  createForm.fieldsText = '{"field":"value"}'
  createOpen.value = true
}

async function doCreate() {
  const key = createForm.key.trim()
  if (!key) return message.warning('请输入键名')
  const ttl = Math.trunc(Number(createForm.ttl) || 0)
  if (ttl < 0) return message.warning('TTL 不能为负数')
  if (createForm.type === 'string') {
    // 仅按所选格式解析校验, 避免写入后才发现格式错误。
    try {
      textToBytes(createForm.value, createForm.format)
    } catch (e) {
      return message.warning(`${formatLabel(createForm.format)} 值不合法: ` + errText(e))
    }
  }
  createBusy.value = true
  try {
    switch (createForm.type) {
      case 'string': {
        const bytes = textToBytes(createForm.value, createForm.format)
        await RedisSetStringRaw(props.connectionId, key, bytesToBase64(bytes), ttl)
        break
      }
      case 'hash':
        if (!createForm.field.trim()) return message.warning('请输入 Hash 字段名')
        await RedisHashSet(props.connectionId, key, createForm.field.trim(), createForm.value)
        break
      case 'list':
        await RedisListPush(props.connectionId, key, createForm.value, false)
        break
      case 'set':
        if (createForm.member === '') return message.warning('请输入 Set 成员')
        await RedisSetAdd(props.connectionId, key, createForm.member)
        break
      case 'zset': {
        if (!createForm.member) return message.warning('请输入 ZSet 成员')
        const score = Number(createForm.score)
        if (!Number.isFinite(score)) return message.warning('分数必须为数字')
        await RedisZSetSet(props.connectionId, key, createForm.member, score)
        break
      }
      case 'stream': {
        let fields: Record<string, string>
        try {
          const obj = JSON.parse(createForm.fieldsText || '{}')
          if (!obj || typeof obj !== 'object' || Array.isArray(obj)) throw new Error('需要 JSON 对象')
          fields = {}
          for (const [k, v] of Object.entries(obj)) {
            fields[k] = v === null || v === undefined ? '' : typeof v === 'string' ? v : JSON.stringify(v)
          }
          if (!Object.keys(fields).length) throw new Error('至少需要一个字段')
        } catch (e) {
          return message.warning('Stream 字段需为 JSON 对象: ' + errText(e))
        }
        await RedisStreamAdd(props.connectionId, key, fields)
        break
      }
    }
    if (createForm.type !== 'string' && ttl > 0) {
      await RedisExpireKey(props.connectionId, key, ttl)
    }
    createOpen.value = false
    message.success('已创建键: ' + key)
    await refreshAll()
    await selectKey(key)
  } catch (e) {
    message.error(errText(e))
  } finally {
    createBusy.value = false
  }
}

/* ---------------- 命令控制台 ---------------- */

const tab = ref<'detail' | 'console'>('detail')
const cmdInput = ref('')
const consoleBusy = ref(false)
interface ConsoleEntry {
  cmd: string
  output: string
  ok: boolean
  at: string
}
const consoleItems = ref<ConsoleEntry[]>([])
const consoleBox = ref<HTMLDivElement | null>(null)

const READONLY_COMMANDS = new Set([
  'GET', 'MGET', 'STRLEN', 'EXISTS', 'TYPE', 'TTL', 'PTTL', 'HGET', 'HGETALL', 'HLEN', 'HMGET', 'HKEYS', 'HVALS',
  'HEXISTS', 'LRANGE', 'LLEN', 'LINDEX', 'SMEMBERS', 'SCARD', 'SISMEMBER', 'ZRANGE', 'ZREVRANGE', 'ZCARD',
  'ZSCORE', 'XRANGE', 'XLEN', 'DBSIZE', 'INFO', 'PING', 'ECHO', 'TIME', 'SCAN', 'HSCAN', 'SSCAN', 'ZSCAN', 'SELECT'
])
const DANGER_COMMANDS = new Set([
  'FLUSHALL', 'FLUSHDB', 'KEYS', 'CONFIG', 'DEBUG', 'SHUTDOWN', 'SLAVEOF', 'REPLICAOF', 'MIGRATE', 'SAVE',
  'BGSAVE', 'BGREWRITEAOF', 'MONITOR', 'SYNC', 'PSYNC', 'ACL', 'CLIENT', 'CLUSTER', 'SCRIPT', 'EVAL', 'EVALSHA',
  'MULTI', 'EXEC', 'DISCARD', 'SWAPDB', 'MOVE', 'RESTORE', 'SORT', 'MODULE', 'SUBSCRIBE', 'PSUBSCRIBE'
])

/** 拆分命令行为参数数组(支持单/双引号与双引号内反斜杠转义)。 */
function splitArgs(line: string): string[] {
  const out: string[] = []
  let cur = ''
  let quote = ''
  let has = false
  for (let i = 0; i < line.length; i++) {
    const ch = line[i]
    if (quote) {
      if (ch === '\\' && quote === '"' && i + 1 < line.length) {
        cur += line[++i]
        has = true
      } else if (ch === quote) {
        quote = ''
      } else {
        cur += ch
        has = true
      }
    } else if (ch === '"' || ch === "'") {
      quote = ch
      has = true
    } else if (/\s/.test(ch)) {
      if (has) {
        out.push(cur)
        cur = ''
        has = false
      }
    } else {
      cur += ch
      has = true
    }
  }
  if (has) out.push(cur)
  return out
}

async function pushConsole(cmd: string, output: string, ok: boolean) {
  const entry: ConsoleEntry = {cmd, output, ok, at: new Date().toLocaleTimeString()}
  consoleItems.value = [entry, ...consoleItems.value].slice(0, 50)
  await nextTick()
  if (consoleBox.value) consoleBox.value.scrollTop = 0
}

async function doCommand(args: string[]) {
  consoleBusy.value = true
  try {
    const res = await RedisRawCommand(props.connectionId, args)
    await pushConsole(args.join(' '), res?.output || '(nil)', true)
  } catch (e) {
    await pushConsole(args.join(' '), errText(e), false)
  } finally {
    consoleBusy.value = false
  }
}

function runCommand() {
  const line = cmdInput.value.trim()
  if (!line) return message.warning('请输入 Redis 命令')
  const args = splitArgs(line)
  if (!args.length) return
  const name = args[0].toUpperCase()
  if (READONLY_COMMANDS.has(name) && !DANGER_COMMANDS.has(name)) {
    void doCommand(args)
    return
  }
  const danger = DANGER_COMMANDS.has(name)
  askConfirm({
    title: danger ? '执行高风险 Redis 命令' : '执行写命令',
    message: danger
      ? `命令「${name}」可能影响服务数据或配置(如清库/批量读取/阻塞), 确认在当前库 db${curDB.value} 执行: ${line}`
      : `确认在当前库 db${curDB.value} 执行写命令: ${line}`,
    confirmText: '执行',
    danger
  }, () => doCommand(args))
}

/* ---------------- 布局 / 生命周期 ---------------- */

const leftWidth = ref(290)

onMounted(() => {
  void (async () => {
    await loadInfo()
    expandedDB.value = curDB.value
    await scanFirst()
  })()
})

function refresh() {
  void loadInfo()
  void restartScan()
}

defineExpose({refresh})
</script>

<template>
  <div class="flex h-full min-h-0 flex-col overflow-hidden">
    <div class="flex min-h-0 flex-1 overflow-hidden">
      <!-- 左侧: 逻辑库树 + 键前缀目录树 -->
      <div class="flex min-h-0 shrink-0 flex-col overflow-hidden border-r border-line bg-panel" :style="{width: leftWidth + 'px'}">
        <!-- 顶部: 标题 + 分层分隔符配置 + 刷新 -->
        <div class="flex shrink-0 items-center gap-1 border-b border-line/60 px-2 py-1 text-[10px] text-text-dim">
          <Database :size="11" class="shrink-0"/>
          <span class="shrink-0 text-[11px] text-text-sub">逻辑库</span>
          <span v-if="info?.version" class="truncate font-mono text-[10px]" :title="'Redis ' + info.version">v{{ info.version }}</span>
          <label class="ml-auto flex shrink-0 items-center gap-1" title="键分层分隔符(默认 :)，留空则平铺展示">
            <span>分层</span>
            <input
              v-model="keySep"
              class="h-5 w-[26px] rounded border border-line bg-canvas text-center font-mono text-[10px] text-text-main outline-none focus:border-primary/50"
              maxlength="4"
              placeholder=":"
            />
          </label>
          <button
            type="button"
            class="flex h-5 w-5 shrink-0 items-center justify-center rounded text-text-dim hover:bg-white/10 hover:text-primary"
            title="刷新服务信息与键数"
            @click="refresh"
          >
            <RefreshCw :size="11" :class="infoLoading ? 'animate-spin' : ''"/>
          </button>
        </div>

        <!-- 树主体: 连接根节点 → 逻辑库 → 键前缀目录/键 -->
        <div class="min-h-0 flex-1 overflow-auto py-0.5 text-[11px]">
          <!-- 连接根节点(参照 RedisDesktopManager 树形展示) -->
          <div class="flex h-6 items-center gap-1 px-1.5 text-text-sub">
            <ChevronRight :size="11" class="shrink-0 rotate-90 text-text-dim"/>
            <Network :size="12" class="shrink-0 text-primary"/>
            <span class="min-w-0 flex-1 truncate">{{ props.host || 'Redis 服务' }}</span>
            <span v-if="info?.version" class="shrink-0 font-mono text-[10px] text-text-dim">v{{ info.version }}</span>
          </div>

          <template v-for="d in dbList" :key="d.db">
            <!-- 逻辑库行: 选中库行内展示工具条 -->
            <div
              class="group flex h-6 cursor-pointer items-center gap-1 pl-3 pr-1 transition-colors"
              :class="curDB === d.db ? 'bg-primary/15 text-primary' : 'text-text-sub hover:bg-white/5'"
              :title="`DB ${d.db}: ${d.keys} 个键, ${d.expires} 个带过期`"
              @click="onDbClick(d.db)"
            >
              <button
                type="button"
                class="flex h-4 w-4 shrink-0 items-center justify-center rounded text-text-dim hover:bg-white/10 hover:text-text-main"
                :title="isDbExpanded(d.db) ? '折叠数据库' : '展开并加载键'"
                @click.stop="toggleDbExpand(d.db)"
              >
                <ChevronRight :size="11" class="transition-transform" :class="isDbExpanded(d.db) ? 'rotate-90' : ''"/>
              </button>
              <FolderOpen v-if="isDbExpanded(d.db)" :size="12" class="shrink-0 text-primary"/>
              <Database v-else :size="12" class="shrink-0 text-text-dim"/>
              <span class="min-w-0 shrink-0 font-mono text-[11px]" :class="curDB === d.db ? 'font-semibold' : ''">db{{ d.db }}</span>
              <span class="shrink-0 text-[10px] text-text-dim">({{ d.keys }})</span>
              <!-- 当前库行内工具条 -->
              <div v-if="curDB === d.db" class="ml-auto flex shrink-0 items-center gap-0.5">
                <button
                  type="button"
                  class="flex h-4 w-4 shrink-0 items-center justify-center rounded text-text-dim transition hover:bg-white/10 hover:text-primary"
                  title="新建键"
                  @click.stop="openCreate"
                >
                  <Plus :size="11"/>
                </button>
                <button
                  type="button"
                  class="flex h-4 w-4 shrink-0 items-center justify-center rounded text-text-dim transition hover:bg-white/10 hover:text-primary"
                  title="刷新键列表与库统计"
                  @click.stop="refreshAll"
                >
                  <RefreshCw :size="11" :class="scanning || infoLoading ? 'animate-spin' : ''"/>
                </button>
                <button
                  type="button"
                  class="flex h-4 w-4 shrink-0 items-center justify-center rounded text-text-dim transition hover:bg-white/10 hover:text-danger"
                  title="按过滤模式删除键"
                  @click.stop="openBulk('delete')"
                >
                  <Trash2 :size="11"/>
                </button>
                <button
                  type="button"
                  class="flex h-4 w-4 shrink-0 items-center justify-center rounded text-text-dim transition hover:bg-white/10 hover:text-primary"
                  title="按过滤模式设置 TTL"
                  @click.stop="openBulk('expire')"
                >
                  <Clock :size="11"/>
                </button>
                <button
                  type="button"
                  class="flex h-4 w-4 shrink-0 items-center justify-center rounded text-text-dim transition hover:bg-white/10 hover:text-danger"
                  title="清空当前库(FLUSHDB)"
                  @click.stop="askFlushDB"
                >
                  <Eraser :size="11"/>
                </button>
                <button
                  type="button"
                  class="flex h-4 w-4 shrink-0 items-center justify-center rounded text-text-dim transition hover:bg-white/10 hover:text-primary"
                  title="打开命令控制台"
                  @click.stop="tab = 'console'"
                >
                  <Terminal :size="11"/>
                </button>
              </div>
            </div>

            <!-- 展开的库: 过滤条 + 键目录树 -->
            <template v-if="isDbExpanded(d.db)">
              <div class="mx-1 mb-1 ml-4 flex flex-col gap-1 rounded border border-line/60 bg-raised/20 p-1">
                <div class="flex h-6 items-center gap-1 rounded border border-line bg-canvas px-1.5 focus-within:border-primary/50">
                  <Search :size="11" class="shrink-0 text-text-dim"/>
                  <input
                    v-model="pattern"
                    class="h-full min-w-0 flex-1 bg-transparent font-mono text-[11px] text-text-main outline-none placeholder:text-text-dim"
                    placeholder="过滤键, 如 user:*"
                    @keydown.enter="applyFilter"
                  />
                  <button
                    v-if="pattern && pattern !== '*'"
                    type="button"
                    class="shrink-0 text-text-dim hover:text-text-main"
                    title="重置过滤器为 *"
                    @click="pattern = '*'; applyFilter()"
                  >
                    <X :size="11"/>
                  </button>
                </div>
                <div class="flex items-center gap-1">
                  <select
                    v-model="typeFilter"
                    class="h-6 min-w-0 flex-1 rounded border border-line bg-canvas px-1 text-[11px] text-text-main outline-none"
                    title="按类型过滤"
                    @change="applyFilter"
                  >
                    <option value="">全部类型</option>
                    <option v-for="t in typeOptions" :key="t" :value="t">{{ t }}</option>
                  </select>
                  <button
                    type="button"
                    class="flex h-6 w-6 shrink-0 items-center justify-center rounded border border-line text-text-dim transition hover:border-primary/50 hover:text-primary"
                    title="按当前条件重新扫描"
                    @click="applyFilter"
                  >
                    <RefreshCw :size="11" :class="scanning ? 'animate-spin' : ''"/>
                  </button>
                  <span class="shrink-0 px-1 text-[10px] text-text-dim tabular-nums" title="已加载键数量">已加载 {{ keys.length }}</span>
                </div>
              </div>

              <div v-if="scanning && !keys.length" class="px-2 py-2 text-center text-[11px] text-text-dim">扫描中…</div>
              <div v-else-if="!keys.length" class="px-2 py-2 text-center text-[11px] text-text-dim">无匹配键</div>

              <!-- 键前缀目录树 -->
              <div
                v-for="row in visibleKeyRows"
                :key="row.type + ':' + row.path"
                class="flex h-6 cursor-pointer items-center gap-1 pr-1.5 text-[11px] transition-colors"
                :class="row.type === 'key' && selectedKey === row.keyInfo?.key ? 'bg-primary/15 text-primary' : 'text-text-sub hover:bg-white/5'"
                :style="{paddingLeft: 14 + (row.depth + 1) * 12 + 'px'}"
                :title="row.type === 'key' ? `${row.keyInfo?.key} (${row.keyInfo?.type || '?'})` : `${row.path}${keySep} (${row.count} 个键)`"
                @click="onKeyRowClick(row)"
                @dblclick="row.type === 'folder' && toggleFolder(row.path)"
              >
                <button
                  v-if="row.hasChildren"
                  type="button"
                  class="flex h-4 w-4 shrink-0 items-center justify-center rounded text-text-dim hover:bg-white/10 hover:text-text-main"
                  :title="expandedFolders.has(row.path) ? '折叠目录' : '展开目录'"
                  @click.stop="toggleFolder(row.path)"
                >
                  <ChevronRight :size="11" class="transition-transform" :class="expandedFolders.has(row.path) ? 'rotate-90' : ''"/>
                </button>
                <span v-else class="w-4 shrink-0"/>
                <template v-if="row.type === 'folder'">
                  <component :is="expandedFolders.has(row.path) ? FolderOpen : Folder" :size="12" class="shrink-0 text-text-dim"/>
                  <span class="min-w-0 truncate font-mono">{{ row.label }}</span>
                  <span class="shrink-0 text-[10px] text-text-dim">({{ row.count }})</span>
                </template>
                <template v-else>
                  <component :is="keyTypeIcon(row.keyInfo?.type)" :size="12" class="shrink-0" :class="keyTypeColor(row.keyInfo?.type)"/>
                  <span class="min-w-0 flex-1 truncate font-mono">{{ row.label }}</span>
                  <span v-if="row.hasChildren" class="shrink-0 text-[10px] text-text-dim">({{ row.count }})</span>
                </template>
              </div>

              <div v-if="cursor !== 0" class="px-2 py-1.5">
                <NButton block size="tiny" :loading="scanning" @click="scanMore">
                  加载更多 (游标 {{ cursor }})
                </NButton>
              </div>
            </template>
          </template>
        </div>
      </div>

      <ResizableSplit
        orientation="h"
        :model-value="leftWidth"
        storage-key="nosql-redis-tree"
        :min="220"
        :max="520"
        @update:model-value="(v: number) => (leftWidth = v)"
      />

      <!-- 右侧: 键详情 / 控制台 -->
      <div class="flex min-w-0 flex-1 flex-col overflow-hidden">
        <div class="flex h-8 shrink-0 items-center gap-1 overflow-x-auto border-b border-line/60 bg-raised/40 px-1.5">
          <button
            type="button"
            class="flex h-6 shrink-0 items-center gap-1 rounded px-2 text-[11px] transition"
            :class="tab === 'detail' ? 'bg-primary/15 text-primary' : 'text-text-sub hover:bg-white/5'"
            @click="tab = 'detail'"
          >
            <KeyRound :size="11"/>
            键详情
          </button>
          <button
            type="button"
            class="flex h-6 shrink-0 items-center gap-1 rounded px-2 text-[11px] transition"
            :class="tab === 'console' ? 'bg-primary/15 text-primary' : 'text-text-sub hover:bg-white/5'"
            @click="tab = 'console'"
          >
            <Terminal :size="11"/>
            命令控制台
          </button>
          <span class="ml-auto shrink-0 font-mono text-[10px] text-text-dim">db{{ curDB }}</span>
        </div>

        <!-- 键详情 -->
        <div v-if="tab === 'detail'" class="flex min-h-0 flex-1 flex-col overflow-hidden">
          <div v-if="!selectedKey" class="flex min-h-0 flex-1 flex-col items-center justify-center gap-1.5 text-center">
            <KeyRound :size="22" class="text-text-dim"/>
            <span class="text-[12px] text-text-sub">从左侧选择一个键查看/编辑内容</span>
            <span class="text-[10px] text-text-dim">支持 String / Hash / List / Set / ZSet / Stream</span>
          </div>
          <template v-else>
            <!-- 键头 -->
            <div class="flex shrink-0 flex-wrap items-center gap-1.5 border-b border-line/60 bg-raised/20 px-2 py-1.5">
              <span class="min-w-0 max-w-[320px] truncate font-mono text-[12px] font-semibold text-text-main" :title="selectedKey">{{ selectedKey }}</span>
              <span v-if="detail" class="shrink-0 rounded px-1 text-[10px]" :class="typeClass(detail.type)">{{ detail.type }}</span>
              <span v-if="detail" class="shrink-0 text-[10px] text-text-dim">TTL {{ ttlText(detail.ttl) }}</span>
              <div class="ml-auto flex shrink-0 items-center gap-1">
                <button
                  type="button"
                  class="flex h-6 items-center gap-1 rounded border border-line px-1.5 text-[10px] text-text-sub hover:border-primary/50 hover:text-primary"
                  title="刷新键内容"
                  @click="loadDetail(selectedKey)"
                >
                  <RefreshCw :size="10" :class="detailLoading ? 'animate-spin' : ''"/>
                  刷新
                </button>
                <button
                  v-if="detail"
                  type="button"
                  class="flex h-6 items-center gap-1 rounded border border-line px-1.5 text-[10px] text-text-sub hover:border-primary/50 hover:text-primary"
                  title="重命名键"
                  @click="openRename"
                >
                  重命名
                </button>
                <button
                  v-if="detail"
                  type="button"
                  class="flex h-6 items-center gap-1 rounded border border-danger/50 px-1.5 text-[10px] text-danger hover:bg-danger/10"
                  title="删除键"
                  @click="askDeleteKey(selectedKey)"
                >
                  <Trash2 :size="10"/>
                  删除键
                </button>
              </div>
            </div>

            <!-- TTL 编辑条 -->
            <div v-if="detail" class="flex shrink-0 flex-wrap items-center gap-1.5 border-b border-line/60 px-2 py-1 text-[10px] text-text-dim">
              <span>过期时间(秒)</span>
              <input
                v-model.number="ttlInput"
                type="number"
                min="1"
                step="1"
                class="h-6 w-[92px] rounded border border-line bg-canvas px-1.5 text-[11px] text-text-main outline-none focus:border-primary/50"
                placeholder="秒"
              />
              <button
                type="button"
                class="h-6 rounded border border-line px-2 text-[10px] text-text-sub hover:border-primary/50 hover:text-primary"
                @click="askSetTTL"
              >设置 TTL</button>
              <button
                type="button"
                class="h-6 rounded border border-line px-2 text-[10px] text-text-sub hover:border-primary/50 hover:text-primary"
                :disabled="detail.ttl < 0"
                :class="detail.ttl < 0 ? 'cursor-not-allowed opacity-40' : ''"
                @click="askPersistTTL"
              >移除 TTL</button>
              <span class="ml-auto font-mono">db{{ curDB }}</span>
            </div>

            <!-- 加载/错误 -->
            <div v-if="detailLoading && !detail" class="flex min-h-0 flex-1 items-center justify-center text-[11px] text-text-dim">加载中…</div>
            <div v-else-if="detailError && !detail" class="flex min-h-0 flex-1 flex-col items-center justify-center gap-2 px-4 text-center">
              <span class="text-[12px] text-danger break-all">{{ detailError }}</span>
              <NButton size="small" @click="loadDetail(selectedKey)">重试</NButton>
            </div>

            <!-- string -->
            <div v-else-if="detail && detail.type === 'string'" class="flex min-h-0 flex-1 flex-col gap-1.5 p-2">
              <div class="flex shrink-0 flex-wrap items-center gap-1.5">
                <span class="text-[11px] text-text-dim">字符串值</span>
                <!-- 查看/编辑格式切换: 默认字符串, 支持 Hex / Base64 -->
                <div class="flex h-6 items-center overflow-hidden rounded border border-line">
                  <button
                    v-for="opt in stringFormatOptions"
                    :key="opt.value"
                    type="button"
                    class="h-full px-2 text-[10px] transition"
                    :class="stringFormat === opt.value ? 'bg-primary/15 font-semibold text-primary' : 'text-text-sub hover:bg-white/5 hover:text-text-main'"
                    :title="`以${opt.label}格式查看与写入`"
                    @click="switchStringFormat(opt.value)"
                  >{{ opt.label }}</button>
                </div>
                <span class="text-[10px] text-text-dim" title="按当前格式解析后的字节数">
                  {{ stringByteSize === null ? '格式待修正' : stringByteSize + ' 字节' }}
                  <span v-if="stringDirty" class="ml-1 text-warn">未保存</span>
                </span>
                <button
                  v-if="stringFormat === 'string'"
                  type="button"
                  class="ml-auto h-6 rounded border border-line px-2 text-[10px] text-text-sub hover:border-primary/50 hover:text-primary"
                  @click="formatStringJSON"
                >格式化 JSON</button>
              </div>
              <textarea
                v-model="stringInput"
                spellcheck="false"
                class="min-h-0 flex-1 resize-none rounded border border-line bg-canvas p-2 font-mono text-[12px] leading-4 text-text-main outline-none focus:border-primary/50"
                :placeholder="stringFormat === 'hex' ? '十六进制内容, 如 68656c6c6f (忽略空白)' : stringFormat === 'base64' ? 'Base64 编码内容' : '字符串内容'"
                @input="stringDirty = true"
              />
              <div class="flex shrink-0 flex-wrap items-center gap-2">
                <span class="text-[11px] text-text-dim">写入后 TTL(秒, 0=不过期)</span>
                <input
                  v-model.number="stringTTL"
                  type="number"
                  min="0"
                  step="1"
                  class="h-7 w-[90px] rounded border border-line bg-canvas px-1.5 text-[12px] text-text-main outline-none focus:border-primary/50"
                />
                <NButton size="small" type="primary" :loading="detailBusy" @click="saveString">
                  <template #icon><Save :size="11"/></template>
                  以{{ formatLabel(stringFormat) }}写入
                </NButton>
              </div>
            </div>

            <!-- hash -->
            <div v-else-if="detail && detail.type === 'hash'" class="flex min-h-0 flex-1 flex-col gap-1.5 p-2">
              <div class="text-[11px] text-text-dim">Hash 字段 ({{ hashRows.length }})</div>
              <div class="flex shrink-0 items-center gap-1.5 rounded border border-line/60 bg-raised/30 p-1.5">
                <input
                  v-model="hashNewField"
                  class="h-6 min-w-0 flex-1 rounded border border-line bg-canvas px-1.5 font-mono text-[11px] text-text-main outline-none focus:border-primary/50"
                  placeholder="字段名"
                />
                <input
                  v-model="hashNewValue"
                  class="h-6 min-w-0 flex-[2] rounded border border-line bg-canvas px-1.5 font-mono text-[11px] text-text-main outline-none focus:border-primary/50"
                  placeholder="值"
                />
                <NButton size="tiny" type="primary" :loading="detailBusy" @click="addHashField">新增/覆盖</NButton>
              </div>
              <div class="min-h-0 flex-1 overflow-auto rounded border border-line/50">
                <table class="w-full border-collapse text-[11px]">
                  <thead>
                    <tr class="bg-raised/60 text-left text-[10px] text-text-dim">
                      <th class="border-b border-line px-1.5 py-1 font-semibold">字段</th>
                      <th class="border-b border-line px-1.5 py-1 font-semibold">值</th>
                      <th class="w-[86px] border-b border-line px-1.5 py-1 font-semibold">操作</th>
                    </tr>
                  </thead>
                  <tbody>
                    <tr v-if="!hashRows.length">
                      <td colspan="3" class="py-6 text-center text-[11px] text-text-dim">(空)</td>
                    </tr>
                    <tr v-for="r in hashRows" :key="r.field" class="border-b border-line/40 align-middle">
                      <td class="max-w-[200px] px-1.5 py-0.5 font-mono break-all text-text-main">{{ r.field }}</td>
                      <td class="px-1.5 py-0.5">
                        <input
                          v-model="r.value"
                          class="h-6 w-full rounded border border-line bg-canvas px-1 font-mono text-[11px] text-text-main outline-none focus:border-primary/50"
                        />
                      </td>
                      <td class="px-1.5 py-0.5">
                        <div class="flex gap-1">
                          <button
                            type="button"
                            class="h-5 rounded border border-line px-1.5 text-[10px] text-text-sub hover:border-primary/50 hover:text-primary"
                            :disabled="detailBusy"
                            @click="saveHashField(r)"
                          >保存</button>
                          <button
                            type="button"
                            class="h-5 rounded border border-danger/40 px-1.5 text-[10px] text-danger hover:bg-danger/10"
                            @click="askDeleteHashField(r.field)"
                          >删除</button>
                        </div>
                      </td>
                    </tr>
                  </tbody>
                </table>
              </div>
            </div>

            <!-- list -->
            <div v-else-if="detail && detail.type === 'list'" class="flex min-h-0 flex-1 flex-col gap-1.5 p-2">
              <div class="text-[11px] text-text-dim">List 元素 ({{ listRows.length }})</div>
              <div class="flex shrink-0 flex-col gap-1.5 rounded border border-line/60 bg-raised/30 p-1.5">
                <div class="flex items-center gap-1.5">
                  <input
                    v-model="listNewValue"
                    class="h-6 min-w-0 flex-1 rounded border border-line bg-canvas px-1.5 font-mono text-[11px] text-text-main outline-none focus:border-primary/50"
                    placeholder="新元素值"
                  />
                  <NButton size="tiny" :loading="detailBusy" @click="listPush(true)">头插</NButton>
                  <NButton size="tiny" :loading="detailBusy" @click="listPush(false)">尾插</NButton>
                </div>
                <div class="flex items-center gap-1.5">
                  <input
                    v-model="listNewIndex"
                    class="h-6 w-[110px] shrink-0 rounded border border-line bg-canvas px-1.5 text-[11px] text-text-main outline-none focus:border-primary/50"
                    placeholder="下标(可负)"
                  />
                  <span class="text-[10px] text-text-dim">在指定下标处插入新元素</span>
                  <NButton size="tiny" :loading="detailBusy" class="ml-auto" @click="listInsertAt">下标插入</NButton>
                </div>
              </div>
              <div class="min-h-0 flex-1 overflow-auto rounded border border-line/50">
                <table class="w-full border-collapse text-[11px]">
                  <thead>
                    <tr class="bg-raised/60 text-left text-[10px] text-text-dim">
                      <th class="w-[52px] border-b border-line px-1.5 py-1 font-semibold">下标</th>
                      <th class="border-b border-line px-1.5 py-1 font-semibold">值</th>
                      <th class="w-[86px] border-b border-line px-1.5 py-1 font-semibold">操作</th>
                    </tr>
                  </thead>
                  <tbody>
                    <tr v-if="!listRows.length">
                      <td colspan="3" class="py-6 text-center text-[11px] text-text-dim">(空)</td>
                    </tr>
                    <tr v-for="(item, idx) in listRows" :key="idx" class="border-b border-line/40 align-middle">
                      <td class="px-1.5 py-0.5 text-right text-text-dim tabular-nums">{{ idx }}</td>
                      <td class="px-1.5 py-0.5">
                        <input
                          v-model="listRows[idx]"
                          class="h-6 w-full rounded border border-line bg-canvas px-1 font-mono text-[11px] text-text-main outline-none focus:border-primary/50"
                        />
                      </td>
                      <td class="px-1.5 py-0.5">
                        <div class="flex gap-1">
                          <button
                            type="button"
                            class="h-5 rounded border border-line px-1.5 text-[10px] text-text-sub hover:border-primary/50 hover:text-primary"
                            :disabled="detailBusy"
                            @click="saveListAt(idx)"
                          >保存</button>
                          <button
                            type="button"
                            class="h-5 rounded border border-danger/40 px-1.5 text-[10px] text-danger hover:bg-danger/10"
                            @click="askRemoveListAt(idx)"
                          >删除</button>
                        </div>
                      </td>
                    </tr>
                  </tbody>
                </table>
              </div>
            </div>

            <!-- set -->
            <div v-else-if="detail && detail.type === 'set'" class="flex min-h-0 flex-1 flex-col gap-1.5 p-2">
              <div class="text-[11px] text-text-dim">Set 成员 ({{ setItems.length }})</div>
              <div class="flex shrink-0 items-center gap-1.5 rounded border border-line/60 bg-raised/30 p-1.5">
                <input
                  v-model="setNewMember"
                  class="h-6 min-w-0 flex-1 rounded border border-line bg-canvas px-1.5 font-mono text-[11px] text-text-main outline-none focus:border-primary/50"
                  placeholder="新成员值"
                  @keydown.enter="addSetMember"
                />
                <NButton size="tiny" type="primary" :loading="detailBusy" @click="addSetMember">添加成员</NButton>
              </div>
              <div class="min-h-0 flex-1 overflow-auto rounded border border-line/50">
                <div v-if="!setItems.length" class="py-6 text-center text-[11px] text-text-dim">(空)</div>
                <div
                  v-for="m in setItems"
                  :key="m"
                  class="flex items-center gap-2 border-b border-line/40 px-2 py-1 text-[11px]"
                >
                  <span class="min-w-0 flex-1 font-mono break-all text-text-main">{{ m }}</span>
                  <button
                    type="button"
                    class="h-5 shrink-0 rounded border border-danger/40 px-1.5 text-[10px] text-danger hover:bg-danger/10"
                    @click="askRemoveSetMember(m)"
                  >移除</button>
                </div>
              </div>
            </div>

            <!-- zset -->
            <div v-else-if="detail && detail.type === 'zset'" class="flex min-h-0 flex-1 flex-col gap-1.5 p-2">
              <div class="text-[11px] text-text-dim">ZSet 成员 ({{ zsetRows.length }})</div>
              <div class="flex shrink-0 items-center gap-1.5 rounded border border-line/60 bg-raised/30 p-1.5">
                <input
                  v-model="zsetNewMember"
                  class="h-6 min-w-0 flex-1 rounded border border-line bg-canvas px-1.5 font-mono text-[11px] text-text-main outline-none focus:border-primary/50"
                  placeholder="成员"
                />
                <input
                  v-model="zsetNewScore"
                  class="h-6 w-[90px] shrink-0 rounded border border-line bg-canvas px-1.5 text-[11px] text-text-main outline-none focus:border-primary/50"
                  placeholder="分数"
                />
                <NButton size="tiny" type="primary" :loading="detailBusy" @click="addZSetMember">新增/更新</NButton>
              </div>
              <div class="min-h-0 flex-1 overflow-auto rounded border border-line/50">
                <table class="w-full border-collapse text-[11px]">
                  <thead>
                    <tr class="bg-raised/60 text-left text-[10px] text-text-dim">
                      <th class="border-b border-line px-1.5 py-1 font-semibold">成员</th>
                      <th class="w-[110px] border-b border-line px-1.5 py-1 font-semibold">分数</th>
                      <th class="w-[86px] border-b border-line px-1.5 py-1 font-semibold">操作</th>
                    </tr>
                  </thead>
                  <tbody>
                    <tr v-if="!zsetRows.length">
                      <td colspan="3" class="py-6 text-center text-[11px] text-text-dim">(空)</td>
                    </tr>
                    <tr v-for="r in zsetRows" :key="r.member" class="border-b border-line/40 align-middle">
                      <td class="max-w-[220px] px-1.5 py-0.5 font-mono break-all text-text-main">{{ r.member }}</td>
                      <td class="px-1.5 py-0.5">
                        <input
                          v-model="r.score"
                          class="h-6 w-full rounded border border-line bg-canvas px-1 text-[11px] text-text-main outline-none focus:border-primary/50"
                        />
                      </td>
                      <td class="px-1.5 py-0.5">
                        <div class="flex gap-1">
                          <button
                            type="button"
                            class="h-5 rounded border border-line px-1.5 text-[10px] text-text-sub hover:border-primary/50 hover:text-primary"
                            :disabled="detailBusy"
                            @click="saveZSetMember(r.member, r.score)"
                          >保存</button>
                          <button
                            type="button"
                            class="h-5 rounded border border-danger/40 px-1.5 text-[10px] text-danger hover:bg-danger/10"
                            @click="askRemoveZSetMember(r.member)"
                          >删除</button>
                        </div>
                      </td>
                    </tr>
                  </tbody>
                </table>
              </div>
            </div>

            <!-- stream -->
            <div v-else-if="detail && detail.type === 'stream'" class="flex min-h-0 flex-1 flex-col gap-1.5 p-2">
              <div class="text-[11px] text-text-dim">Stream 条目 (显示最近 {{ streamEntries.length }} 条)</div>
              <div class="flex shrink-0 items-center gap-1.5 rounded border border-line/60 bg-raised/30 p-1.5">
                <input
                  v-model="streamNewFields"
                  class="h-6 min-w-0 flex-1 rounded border border-line bg-canvas px-1.5 font-mono text-[11px] text-text-main outline-none focus:border-primary/50"
                  placeholder='新条目字段 JSON, 如 {"event":"login","uid":"1"}'
                  @keydown.enter="addStreamEntry"
                />
                <NButton size="tiny" type="primary" :loading="detailBusy" @click="addStreamEntry">追加条目</NButton>
              </div>
              <div class="min-h-0 flex-1 overflow-auto rounded border border-line/50">
                <div v-if="!streamEntries.length" class="py-6 text-center text-[11px] text-text-dim">(空)</div>
                <div v-for="e in streamEntries" :key="e.id" class="border-b border-line/40 px-2 py-1 text-[11px]">
                  <div class="font-mono text-[10px] text-primary">{{ e.id }}</div>
                  <div class="mt-0.5 flex flex-wrap gap-x-3 gap-y-0.5">
                    <span v-for="f in e.fields || []" :key="f.field" class="min-w-0 font-mono break-all">
                      <span class="text-text-dim">{{ f.field }}=</span><span class="text-text-main">{{ f.value }}</span>
                    </span>
                  </div>
                </div>
              </div>
            </div>

            <!-- 其他类型 -->
            <div v-else-if="detail" class="flex min-h-0 flex-1 items-center justify-center px-4 text-center text-[11px] text-text-dim">
              暂不支持可视化展示该类型({{ detail.type }}), 可使用命令控制台操作。
            </div>
          </template>
        </div>

        <!-- 命令控制台 -->
        <div v-else class="flex min-h-0 flex-1 flex-col overflow-hidden">
          <div class="flex shrink-0 flex-col gap-1 border-b border-line/60 p-2">
            <div class="flex items-center gap-1.5">
              <input
                v-model="cmdInput"
                class="h-7 min-w-0 flex-1 rounded border border-line bg-canvas px-2 font-mono text-[12px] text-text-main outline-none placeholder:text-text-dim focus:border-primary/50"
                placeholder='输入 Redis 命令, 如 GET mykey 或 SET k "hello world"'
                @keydown.enter="runCommand"
              />
              <NButton size="small" type="primary" :loading="consoleBusy" @click="runCommand">执行</NButton>
            </div>
            <div class="text-[10px] leading-4 text-text-dim">
              当前库 db{{ curDB }}; 只读命令直接执行, 写命令与高风险命令(FLUSHALL/KEYS/CONFIG 等)将弹出二次确认; 支持单/双引号参数。
            </div>
          </div>
          <div ref="consoleBox" class="min-h-0 flex-1 overflow-auto p-2">
            <div v-if="!consoleItems.length" class="py-8 text-center text-[11px] text-text-dim">
              暂无命令记录, 上方输入命令后回车或点击执行
            </div>
            <div v-for="(c, i) in consoleItems" :key="i" class="mb-2 rounded border border-line/50 bg-raised/20">
              <div class="flex items-center gap-2 border-b border-line/40 px-2 py-1">
                <span class="min-w-0 flex-1 truncate font-mono text-[11px] text-primary" :title="c.cmd">> {{ c.cmd }}</span>
                <span class="shrink-0 text-[10px]" :class="c.ok ? 'text-success' : 'text-danger'">{{ c.ok ? 'OK' : 'ERR' }}</span>
                <span class="shrink-0 font-mono text-[10px] text-text-dim">{{ c.at }}</span>
              </div>
              <pre class="max-h-[220px] overflow-auto whitespace-pre-wrap break-all px-2 py-1.5 font-mono text-[11px] leading-4 select-text" :class="c.ok ? 'text-text-main' : 'text-danger'">{{ c.output }}</pre>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- 新建键弹窗 -->
    <ModalFrame v-model:show="createOpen" title="新建 Redis 键" :width="520" max-height="76vh">
      <div class="flex flex-col gap-2 text-[12px]">
        <div class="flex gap-2">
          <label class="flex-1">
            <span class="text-text-dim">键名</span>
            <n-input v-model:value="createForm.key" size="small" placeholder="如 user:1001"/>
          </label>
          <label class="w-[130px]">
            <span class="text-text-dim">类型</span>
            <n-select
              v-model:value="createForm.type"
              size="small"
              :options="typeOptions.map((t) => ({label: t, value: t}))"
            />
          </label>
        </div>

        <template v-if="createForm.type === 'string'">
          <div>
            <div class="mb-1 flex items-center gap-1.5">
              <span class="text-text-dim">字符串值</span>
              <div class="flex h-6 items-center overflow-hidden rounded border border-line">
                <button
                  v-for="opt in stringFormatOptions"
                  :key="opt.value"
                  type="button"
                  class="h-full px-2 text-[10px] transition"
                  :class="createForm.format === opt.value ? 'bg-primary/15 font-semibold text-primary' : 'text-text-sub hover:bg-white/5 hover:text-text-main'"
                  @click="createForm.format = opt.value"
                >{{ opt.label }}</button>
              </div>
            </div>
            <textarea
              v-model="createForm.value"
              rows="6"
              spellcheck="false"
              class="w-full resize-y rounded border border-line bg-canvas p-2 font-mono text-[12px] leading-4 text-text-main outline-none focus:border-primary/50"
              :placeholder="createForm.format === 'hex' ? '十六进制内容, 如 68656c6c6f (忽略空白)' : createForm.format === 'base64' ? 'Base64 编码内容' : '字符串内容'"
            ></textarea>
          </div>
        </template>
        <template v-else-if="createForm.type === 'hash'">
          <div class="flex gap-2">
            <label class="flex-1">
              <span class="text-text-dim">首个字段名</span>
              <n-input v-model:value="createForm.field" size="small" placeholder="field"/>
            </label>
            <label class="flex-[2]">
              <span class="text-text-dim">字段值</span>
              <n-input v-model:value="createForm.value" size="small" placeholder="value"/>
            </label>
          </div>
        </template>
        <template v-else-if="createForm.type === 'list'">
          <label>
            <span class="text-text-dim">首个元素(尾插)</span>
            <n-input v-model:value="createForm.value" size="small" placeholder="value"/>
          </label>
        </template>
        <template v-else-if="createForm.type === 'set'">
          <label>
            <span class="text-text-dim">首个成员</span>
            <n-input v-model:value="createForm.member" size="small" placeholder="member"/>
          </label>
        </template>
        <template v-else-if="createForm.type === 'zset'">
          <div class="flex gap-2">
            <label class="flex-1">
              <span class="text-text-dim">成员</span>
              <n-input v-model:value="createForm.member" size="small" placeholder="member"/>
            </label>
            <label class="w-[120px]">
              <span class="text-text-dim">分数</span>
              <n-input v-model:value="createForm.score" size="small" placeholder="0"/>
            </label>
          </div>
        </template>
        <template v-else-if="createForm.type === 'stream'">
          <label>
            <span class="text-text-dim">首条字段(JSON 对象)</span>
            <textarea
              v-model="createForm.fieldsText"
              rows="4"
              spellcheck="false"
              class="w-full resize-y rounded border border-line bg-canvas p-2 font-mono text-[12px] leading-4 text-text-main outline-none focus:border-primary/50"
            ></textarea>
          </label>
        </template>

        <label class="w-[180px]">
          <span class="text-text-dim">过期时间 TTL(秒, 0=永久)</span>
          <input
            v-model.number="createForm.ttl"
            type="number"
            min="0"
            step="1"
            class="h-7 w-full rounded border border-line bg-canvas px-2 text-[12px] text-text-main outline-none focus:border-primary/50"
          />
        </label>
        <div class="text-[10px] text-text-dim">
          将在当前逻辑库 db{{ curDB }} 中创建; 非 String 类型会先写入上述首条数据, 再设置过期时间。
        </div>
      </div>
      <template #footer>
        <NButton size="small" :disabled="createBusy" @click="createOpen = false">取消</NButton>
        <NButton size="small" type="primary" :loading="createBusy" @click="doCreate">创建</NButton>
      </template>
    </ModalFrame>

    <!-- 重命名弹窗 -->
    <ModalFrame v-model:show="renameOpen" title="重命名键" :width="460">
      <div class="flex flex-col gap-2 text-[12px]">
        <div class="break-all text-[11px] text-text-dim">原键名: <span class="font-mono text-text-main">{{ renameOld }}</span></div>
        <label>
          <span class="text-text-dim">新键名</span>
          <n-input v-model:value="renameNew" size="small" placeholder="新键名"/>
        </label>
        <div class="rounded border border-warn/40 bg-warn/10 px-2 py-1 text-[10px] leading-4 text-warn">
          注意: Redis RENAME 会覆盖已存在的同名目标键, 请确认新键名未被占用。
        </div>
      </div>
      <template #footer>
        <NButton size="small" :disabled="detailBusy" @click="renameOpen = false">取消</NButton>
        <NButton size="small" type="primary" :loading="detailBusy" @click="doRename">确认重命名</NButton>
      </template>
    </ModalFrame>

    <!-- 数据库批量操作: 按过滤模式删除键 / 设置 TTL -->
    <ModalFrame v-model:show="bulkOpen" title="数据库批量操作" :width="540">
      <div class="flex flex-col gap-2 text-[12px]">
        <div class="flex items-center gap-1">
          <button
            type="button"
            class="flex h-7 items-center gap-1 rounded border px-2 text-[11px] transition"
            :class="bulkMode === 'delete' ? 'border-danger/50 bg-danger/10 text-danger' : 'border-line text-text-sub hover:text-text-main'"
            @click="bulkMode = 'delete'"
          >
            <Trash2 :size="11"/>
            按模式删除键
          </button>
          <button
            type="button"
            class="flex h-7 items-center gap-1 rounded border px-2 text-[11px] transition"
            :class="bulkMode === 'expire' ? 'border-primary/50 bg-primary/10 text-primary' : 'border-line text-text-sub hover:text-text-main'"
            @click="bulkMode = 'expire'"
          >
            <Clock :size="11"/>
            按模式设置 TTL
          </button>
          <span class="ml-auto font-mono text-[10px] text-text-dim">当前库 db{{ curDB }}</span>
        </div>
        <label>
          <span class="text-text-dim">匹配模式 (Redis SCAN glob, 留空等同 *)</span>
          <n-input v-model:value="bulkForm.pattern" size="small" placeholder="如 user:* / session:? / cache:[ab]*"/>
        </label>
        <label v-if="bulkMode === 'expire'" class="w-[200px]">
          <span class="text-text-dim">过期时间 TTL(秒, 必须大于 0)</span>
          <input
            v-model.number="bulkForm.ttl"
            type="number"
            min="1"
            step="1"
            class="h-7 w-full rounded border border-line bg-canvas px-2 text-[12px] text-text-main outline-none focus:border-primary/50"
          />
        </label>
        <div
          class="rounded border px-2 py-1 text-[10px] leading-4"
          :class="bulkMode === 'delete' ? 'border-danger/40 bg-danger/10 text-danger' : 'border-warn/40 bg-warn/10 text-warn'"
        >
          <template v-if="bulkMode === 'delete'">将对 db{{ curDB }} 中所有匹配该模式的键执行删除, 操作不可恢复, 执行前还需二次确认。</template>
          <template v-else>将对 db{{ curDB }} 中所有匹配该模式的键设置过期时间(秒), 已有 TTL 的键会被覆盖, 执行前还需二次确认。</template>
        </div>
        <div class="text-[10px] leading-4 text-text-dim">
          模式使用 Redis glob 通配: * 匹配任意字符, ? 匹配单个字符, [abc] 匹配集合; 如 session:* 匹配 session: 开头的键。
        </div>
      </div>
      <template #footer>
        <NButton size="small" :disabled="bulkBusy" @click="bulkOpen = false">取消</NButton>
        <NButton
          size="small"
          :type="bulkMode === 'delete' ? 'error' : 'primary'"
          :loading="bulkBusy"
          @click="submitBulk"
        >{{ bulkMode === 'delete' ? '删除匹配键' : '设置 TTL' }}</NButton>
      </template>
    </ModalFrame>

    <!-- 通用二次确认 -->
    <ConfirmDialog
      v-model:show="confirmState.show"
      :title="confirmState.title"
      :message="confirmState.message"
      :confirm-text="confirmState.confirmText"
      :danger="confirmState.danger"
      @confirm="runConfirm"
      @cancel="cancelConfirm"
    />
  </div>
</template>
