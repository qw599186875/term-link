<script lang="ts" setup>
// Redis 工作台: 左侧逻辑库/SCAN 键列表, 右侧键详情(按类型编辑)+ 原始命令控制台。
// 删除/重命名/TTL 变更/非只读命令均需二次确认; 所有写操作使用当前后端连接。
import {computed, nextTick, onMounted, reactive, ref} from 'vue'
import {NButton, useMessage} from 'naive-ui'
import {Database, KeyRound, Plus, RefreshCw, Save, Search, Terminal, Trash2} from 'lucide-vue-next'
import ResizableSplit from '@/components/common/ResizableSplit.vue'
import ModalFrame from '@/components/common/ModalFrame.vue'
import ConfirmDialog from '@/components/data/common/ConfirmDialog.vue'
import {
  RedisDelKey, RedisDeleteKeys, RedisExpireKey, RedisGetKey, RedisHashDelete, RedisHashSet, RedisInfo,
  RedisListInsert, RedisListPush, RedisListRemove, RedisListSet, RedisPersistKey, RedisRawCommand, RedisRenameKey,
  RedisScan, RedisSelectDB, RedisSetAdd, RedisSetRemove, RedisSetString, RedisStreamAdd, RedisZSetRemove, RedisZSetSet
} from '@/bridge'
import {model} from '@/bridge/models'

const props = defineProps<{
  connectionId: string
  connected: boolean
  active?: boolean
}>()

const message = useMessage()

function errText(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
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
const selectedKeys = ref<string[]>([])

const typeOptions = ['string', 'hash', 'list', 'set', 'zset', 'stream']

async function scanFirst() {
  if (scanning.value) return
  scanning.value = true
  try {
    const res = await RedisScan(props.connectionId, new model.RedisScanRequest({
      pattern: pattern.value.trim() || '*',
      cursor: 0,
      type: typeFilter.value || ''
    }))
    keys.value = res?.keys || []
    cursor.value = res?.cursor || 0
    dbLoaded.value = true
    const keySet = new Set(keys.value.map((k) => k.key))
    selectedKeys.value = selectedKeys.value.filter((k) => keySet.has(k))
  } catch (e) {
    message.error('扫描键失败: ' + errText(e))
  } finally {
    scanning.value = false
  }
}

async function scanMore() {
  if (scanning.value || cursor.value === 0) return
  scanning.value = true
  try {
    const res = await RedisScan(props.connectionId, new model.RedisScanRequest({
      pattern: pattern.value.trim() || '*',
      cursor: cursor.value,
      type: typeFilter.value || ''
    }))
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
    message.error('加载更多键失败: ' + errText(e))
  } finally {
    scanning.value = false
  }
}

async function selectDB(db: number) {
  if (db === curDB.value && dbLoaded.value) return
  if (switchingDB.value) return
  switchingDB.value = true
  try {
    await RedisSelectDB(props.connectionId, db)
    curDB.value = db
    selectedKey.value = ''
    detail.value = null
    selectedKeys.value = []
    keys.value = []
    cursor.value = 0
    dbLoaded.value = false
    await loadInfo()
    await scanFirst()
  } catch (e) {
    message.error('切换逻辑库失败: ' + errText(e))
  } finally {
    switchingDB.value = false
  }
}

function toggleSelect(key: string) {
  const idx = selectedKeys.value.indexOf(key)
  if (idx >= 0) selectedKeys.value.splice(idx, 1)
  else selectedKeys.value.push(key)
}

/* ---------------- 键详情 ---------------- */

const selectedKey = ref('')
const detail = ref<model.RedisKeyValue | null>(null)
const detailLoading = ref(false)
const detailBusy = ref(false)
const detailError = ref('')

// 各类型编辑缓冲
const stringValue = ref('')
const stringTTL = ref(0)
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
      return 'bg-primary/15 text-primary'
    case 'stream':
      return 'bg-warn/15 text-warn'
    default:
      return 'bg-raised text-text-dim'
  }
}

function syncBuffers(v: model.RedisKeyValue) {
  stringValue.value = v.stringValue || ''
  stringTTL.value = v.ttl > 0 ? v.ttl : 0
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
  await scanFirst()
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
      selectedKeys.value = selectedKeys.value.filter((k) => k !== key)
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

function askBatchDelete() {
  const list = selectedKeys.value.slice()
  if (!list.length) return
  const preview = list.slice(0, 5).join(', ') + (list.length > 5 ? ' …' : '')
  askConfirm({
    title: '批量删除键',
    message: `确认删除选中的 ${list.length} 个键？该操作不可恢复。(${preview})`,
    confirmText: '删除选中',
    danger: true
  }, async () => {
    try {
      await RedisDeleteKeys(props.connectionId, list)
      message.success(`已删除 ${list.length} 个键`)
      if (list.includes(selectedKey.value)) {
        selectedKey.value = ''
        detail.value = null
      }
      selectedKeys.value = []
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
    selectedKeys.value = selectedKeys.value.map((k) => (k === old ? target : k))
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
  try {
    const parsed = JSON.parse(stringValue.value)
    stringValue.value = JSON.stringify(parsed, null, 2)
  } catch (e) {
    message.warning('不是合法 JSON: ' + errText(e))
  }
}

async function saveString() {
  const key = detail.value?.key
  if (!key) return
  const ttl = Math.trunc(Number(stringTTL.value) || 0)
  if (ttl < 0) return message.warning('TTL 不能为负数')
  detailBusy.value = true
  try {
    await RedisSetString(props.connectionId, key, stringValue.value, ttl)
    message.success('字符串值已保存')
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
  createBusy.value = true
  try {
    switch (createForm.type) {
      case 'string':
        await RedisSetString(props.connectionId, key, createForm.value, ttl)
        break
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
    await scanFirst()
  })()
})

function refresh() {
  void loadInfo()
  void scanFirst()
}

defineExpose({refresh})
</script>

<template>
  <div class="flex h-full min-h-0 flex-col overflow-hidden">
    <div class="flex min-h-0 flex-1 overflow-hidden">
      <!-- 左侧: 逻辑库 + SCAN 键列表 -->
      <div class="flex min-h-0 shrink-0 flex-col overflow-hidden border-r border-line bg-panel" :style="{width: leftWidth + 'px'}">
        <!-- 逻辑库 -->
        <div class="shrink-0 border-b border-line/60">
          <div class="flex items-center justify-between px-2 py-1 text-[10px] text-text-dim">
            <span class="flex min-w-0 items-center gap-1">
              <Database :size="11" class="shrink-0"/>
              <span class="shrink-0">逻辑库</span>
              <span v-if="info?.version" class="truncate font-mono text-[10px] text-text-dim">v{{ info.version }}</span>
            </span>
            <button
              type="button"
              class="flex h-5 w-5 shrink-0 items-center justify-center rounded text-text-dim hover:bg-white/10 hover:text-primary"
              title="刷新服务信息与键数"
              @click="refresh"
            >
              <RefreshCw :size="11" :class="infoLoading ? 'animate-spin' : ''"/>
            </button>
          </div>
          <div class="flex max-h-[124px] flex-wrap gap-1 overflow-auto px-1.5 pb-1.5">
            <button
              v-for="d in dbList"
              :key="d.db"
              type="button"
              class="flex h-5 shrink-0 items-center gap-1 rounded border px-1.5 text-[10px] transition"
              :class="curDB === d.db
                ? 'border-primary/50 bg-primary/15 font-semibold text-primary'
                : 'border-line/60 bg-raised/30 text-text-sub hover:border-primary/40 hover:text-text-main'"
              :title="`DB ${d.db}: ${d.keys} 个键, ${d.expires} 个带过期`"
              :disabled="switchingDB"
              @click="selectDB(d.db)"
            >
              <span>db{{ d.db }}</span>
              <span class="text-[9px] tabular-nums opacity-75">{{ d.keys }}</span>
            </button>
          </div>
        </div>

        <!-- SCAN 工具条 -->
        <div class="flex shrink-0 flex-col gap-1 border-b border-line/60 px-1.5 py-1">
          <div class="flex h-6 items-center gap-1 rounded border border-line bg-canvas px-1.5 focus-within:border-primary/50">
            <Search :size="11" class="shrink-0 text-text-dim"/>
            <input
              v-model="pattern"
              class="h-full min-w-0 flex-1 bg-transparent font-mono text-[11px] text-text-main outline-none placeholder:text-text-dim"
              placeholder="SCAN 模式, 如 user:*"
              @keydown.enter="scanFirst"
            />
          </div>
          <div class="flex items-center gap-1">
            <select
              v-model="typeFilter"
              class="h-6 min-w-0 flex-1 rounded border border-line bg-canvas px-1 text-[11px] text-text-main outline-none"
              title="按类型过滤"
              @change="scanFirst"
            >
              <option value="">全部类型</option>
              <option v-for="t in typeOptions" :key="t" :value="t">{{ t }}</option>
            </select>
            <button
              type="button"
              class="flex h-6 w-6 shrink-0 items-center justify-center rounded border border-line text-text-dim transition hover:border-primary/50 hover:text-primary"
              title="重新扫描"
              @click="scanFirst"
            >
              <RefreshCw :size="11" :class="scanning ? 'animate-spin' : ''"/>
            </button>
            <button
              type="button"
              class="flex h-6 w-6 shrink-0 items-center justify-center rounded border border-line text-text-dim transition hover:border-primary/50 hover:text-primary"
              title="新建键"
              @click="openCreate"
            >
              <Plus :size="12"/>
            </button>
            <button
              v-if="selectedKeys.length"
              type="button"
              class="flex h-6 shrink-0 items-center gap-1 rounded border border-danger/50 bg-danger/10 px-1.5 text-[10px] text-danger transition hover:bg-danger/20"
              title="批量删除选中的键"
              @click="askBatchDelete"
            >
              <Trash2 :size="11"/>
              {{ selectedKeys.length }}
            </button>
          </div>
        </div>

        <!-- 键列表 -->
        <div class="min-h-0 flex-1 overflow-auto py-0.5">
          <div v-if="scanning && !keys.length" class="p-3 text-center text-[11px] text-text-dim">扫描中…</div>
          <div v-else-if="!keys.length" class="p-3 text-center text-[11px] text-text-dim">无匹配键</div>
          <div
            v-for="k in keys"
            :key="k.key"
            class="flex h-7 cursor-pointer items-center gap-1 px-1.5 text-[11px] transition-colors"
            :class="selectedKey === k.key ? 'bg-primary/15 text-primary' : 'text-text-sub hover:bg-white/5'"
            :title="`${k.key} (${k.type || '?'}, TTL ${ttlText(k.ttl)})`"
            @click="selectKey(k.key)"
          >
            <input
              type="checkbox"
              class="h-3 w-3 shrink-0 accent-primary"
              :checked="selectedKeys.includes(k.key)"
              @click.stop="toggleSelect(k.key)"
            />
            <span class="min-w-0 flex-1 truncate font-mono">{{ k.key }}</span>
            <span class="shrink-0 rounded px-1 text-[9px]" :class="typeClass(k.type)">{{ k.type || '?' }}</span>
            <span class="w-8 shrink-0 text-right text-[9px] text-text-dim tabular-nums">
              {{ k.ttl > 0 ? k.ttl + 's' : (k.ttl < 0 && k.ttl !== -2 ? '∞' : '') }}
            </span>
          </div>
          <div v-if="cursor !== 0" class="p-1.5">
            <NButton block size="tiny" :loading="scanning" @click="scanMore">
              加载更多 (游标 {{ cursor }})
            </NButton>
          </div>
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
              <div class="flex shrink-0 items-center gap-1.5">
                <span class="text-[11px] text-text-dim">字符串值</span>
                <button
                  type="button"
                  class="h-6 rounded border border-line px-2 text-[10px] text-text-sub hover:border-primary/50 hover:text-primary"
                  @click="formatStringJSON"
                >格式化 JSON</button>
              </div>
              <textarea
                v-model="stringValue"
                spellcheck="false"
                class="min-h-0 flex-1 resize-none rounded border border-line bg-canvas p-2 font-mono text-[12px] leading-4 text-text-main outline-none focus:border-primary/50"
                placeholder="字符串内容"
              />
              <div class="flex shrink-0 items-center gap-2">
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
                  写入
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
          <label>
            <span class="text-text-dim">字符串值</span>
            <textarea
              v-model="createForm.value"
              rows="6"
              spellcheck="false"
              class="w-full resize-y rounded border border-line bg-canvas p-2 font-mono text-[12px] leading-4 text-text-main outline-none focus:border-primary/50"
            ></textarea>
          </label>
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
