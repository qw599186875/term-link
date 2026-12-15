<script lang="ts" setup>
/**
 * SFTP 权限/归属对话框(MobaXterm 风格, 标题栏可拖动)。
 * 权限页: 用户/组/其他 的 rwx 勾选、特殊位(setuid/setgid/sticky)、八进制输入双向同步;
 * 归属页: 用户/组(可只填一个)、递归、目录组继承(setgid)。
 * 递归与继承均由后端转成远端 chmod/chown 命令执行, 不做逐项协议操作。
 */
import {computed, reactive, ref, watch} from 'vue'
import {NButton, NInput, NModal, useMessage} from 'naive-ui'
import {Folder, Shield, ShieldCheck, UserCog} from 'lucide-vue-next'
import {model} from '../../../wailsjs/go/models'
import {ClipboardSetText, SftpChmodEx, SftpChownEx} from '@/bridge'
import {useTabStore} from '@/stores/tab'
import type {TabPane} from '@/stores/tab'
import {execRawOnPane, paneEngine} from '@/utils/exec'
import {showOpError} from '@/utils/opError'

type FileEntry = model.FileEntry
type AttrTab = 'perm' | 'special' | 'owner'

const props = defineProps<{
  show: boolean
  connId: string
  /** 所属会话 id: 找不到同 connId 的终端时, 用它在同会话里定位可发送的终端窗格。 */
  sessionId?: string
  entry: FileEntry | null
  /** 打开时默认停留的页签。 */
  initialTab?: AttrTab
}>()

const emit = defineEmits<{
  'update:show': [v: boolean]
  applied: []
}>()

const message = useMessage()
const tab = ref<AttrTab>('perm')
const applying = ref(false)

/* ---- 标题栏拖动 ---- */
const drag = reactive({active: false, x: 0, y: 0, sx: 0, sy: 0})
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

/* ---- 权限模型: special(4 位八进制首位) + u/g/o 各 3 位 ---- */
const perm = reactive({special: 0, u: 7, g: 5, o: 5})
/** 打开时的特殊位原始值: 用于生成「+s / -s」形式的预设命令。 */
const baseSpecial = ref(0)
const octalText = ref('755')

function fmtOctal(): string {
  const base = `${perm.u}${perm.g}${perm.o}`
  return perm.special ? `${perm.special}${base}` : base
}

/** 八进制解析: 3 位为 rwx, 4 位首位含 setuid/setgid/sticky。 */
function parseOctal(v: string): boolean {
  const t = v.trim()
  if (!/^[0-7]{3,4}$/.test(t)) return false
  if (t.length === 4) {
    perm.special = Number(t[0])
    perm.u = Number(t[1])
    perm.g = Number(t[2])
    perm.o = Number(t[3])
  } else {
    perm.special = 0
    perm.u = Number(t[0])
    perm.g = Number(t[1])
    perm.o = Number(t[2])
  }
  return true
}

watch(
  perm,
  () => {
    const v = fmtOctal()
    if (octalText.value !== v) octalText.value = v
  },
  {deep: true}
)

function onOctalInput(v: string) {
  octalText.value = v
  parseOctal(v)
}

/** rwx 位: who=0/1/2 分别对应 u/g/o, bit=4/2/1 对应 r/w/x。 */
function hasBit(who: number, bit: number): boolean {
  const d = who === 0 ? perm.u : who === 1 ? perm.g : perm.o
  return (d & bit) !== 0
}
function toggleBit(who: number, bit: number) {
  const key = who === 0 ? 'u' : who === 1 ? 'g' : 'o'
  perm[key] = perm[key] ^ bit
}
function hasSpecial(bit: number): boolean {
  return (perm.special & bit) !== 0
}
function toggleSpecial(bit: number) {
  perm.special = perm.special ^ bit
}

/** 从符号权限串(如 -rwxr-xr-x)推导初始勾选状态。 */
function fromSymbolic(sym: string) {
  const s = (sym || '').trim()
  // 服务端返回的 mode 字符串固定 10 位: 首位为类型字符
  if (s.length < 10) return false
  const body = s.slice(1, 10)
  if (!/^[rwxsStT-]{9}$/.test(body)) return false
  const bits = (i: number) => (body[i] !== '-' && body[i] !== 'S' && body[i] !== 'T' ? 1 : 0)
  perm.u = bits(0) * 4 + bits(1) * 2 + bits(2)
  perm.g = bits(3) * 4 + bits(4) * 2 + bits(5)
  perm.o = bits(6) * 4 + bits(7) * 2 + bits(8)
  perm.special = (body[2] === 's' || body[2] === 'S' ? 4 : 0)
    + (body[5] === 's' || body[5] === 'S' ? 2 : 0)
    + (body[8] === 't' || body[8] === 'T' ? 1 : 0)
  return true
}

/* ---- 归属 / 公共选项 ---- */
const owner = reactive({user: '', group: ''})
const recursive = ref(false)
const inherit = ref(false)

const isDir = computed(() => {
  const e = props.entry
  if (!e) return false
  return e.isDir || Boolean(e.isSymlink && e.linkIsDir && !e.linkBroken)
})

/** 目录显示组继承, 文件不适用(setgid 只对目录有意义)。 */
const showInherit = computed(() => isDir.value)

/* ---- 特殊位: 预设命令(只改特殊位, rwx 原样保留) ---- */
/** 单引号包裹远端路径, 避免空格/特殊字符被 shell 拆开。 */
function shellQuote(s: string): string {
  return `'${(s || '').replace(/'/g, "'\\''")}'`
}

/** 只描述本次特殊位变化(+s/-s); 无变化返回空串。 */
function specialSymbolic(): string {
  const parts: string[] = []
  const bit = (mask: number, who: string, ch: string) => {
    const on = hasSpecial(mask)
    const was = (baseSpecial.value & mask) !== 0
    if (on && !was) parts.push(`${who}+${ch}`)
    else if (!on && was) parts.push(`${who}-${ch}`)
  }
  bit(4, 'u', 's')
  bit(2, 'g', 's')
  bit(1, 'o', 't')
  return parts.join(',')
}

const presetCommands = computed(() => {
  const p = shellQuote(props.entry?.path || '')
  const list: {label: string; text: string}[] = []
  const sym = specialSymbolic()
  // 只改特殊位: 符号模式不触碰 rwx, 最贴合“SFTP 没权限时手动执行”
  if (sym) {
    list.push({
      label: recursive.value ? '递归 chmod(只改特殊位)' : 'chmod(只改特殊位)',
      text: `chmod ${recursive.value ? '-R ' : ''}${sym} ${p}`
    })
  }
  // 数值模式: 含当前 rwx, 便于直接复制到 root 终端执行
  list.push({
    label: recursive.value ? '递归 chmod(含当前 rwx)' : 'chmod(含当前 rwx)',
    text: `chmod ${recursive.value ? '-R ' : ''}${fmtOctal()} ${p}`
  })
  // 目录 setgid 继承: 只作用于目录, 避免文件被误加 setgid
  if (isDir.value && hasSpecial(2)) {
    list.push({label: '仅目录 setgid 继承', text: `find ${p} -type d -exec chmod g+s {} +`})
  }
  return list
})

/** 发送目标: 优先当前连接对应终端, 其次同会话已连接的 SSH 终端(独立 SFTP 标签没有终端)。 */
const targetPane = computed<TabPane | null>(() => {
  const panes = useTabStore().tabs.flatMap((t) => t.panes)
  return panes.find((p) => p.id === props.connId && paneEngine(p) === 'ssh')
    || panes.find((p) => props.sessionId && p.sessionId === props.sessionId
      && paneEngine(p) === 'ssh' && p.status === 'connected')
    || null
})

async function copyCommand(text: string) {
  try {
    await ClipboardSetText(text)
    message.success('命令已复制')
  } catch (e) {
    showOpError('复制命令失败', e)
  }
}

/** 只发送到终端命令行, 不回车执行(用户在终端确认后自行回车)。 */
async function sendCommand(text: string) {
  const p = targetPane.value
  if (!p) {
    message.warning('当前没有可写入的 SSH 终端窗口')
    return
  }
  try {
    await execRawOnPane(p, text)
    message.success('命令已发送到终端(未执行)')
  } catch (e) {
    showOpError('发送命令失败', e)
  }
}

/** 重置状态: 打开时按条目权限与所属初始化。 */
watch(
  () => props.show,
  (v) => {
    if (!v) return
    const e = props.entry
    tab.value = props.initialTab || 'perm'
    recursive.value = false
    inherit.value = false
    owner.user = e?.owner || ''
    owner.group = e?.group || ''
    const sym = e?.permissions || ''
    if (!fromSymbolic(sym)) {
      perm.special = 0
      perm.u = 7
      perm.g = 5
      perm.o = 5
    }
    baseSpecial.value = perm.special
    octalText.value = fmtOctal()
  }
)

function close() {
  emit('update:show', false)
}

async function apply() {
  const e = props.entry
  if (!e || !props.connId) return
  if (applying.value) return
  applying.value = true
  try {
    if (tab.value === 'perm' || tab.value === 'special') {
      const mode = fmtOctal()
      if (!/^[0-7]{3,4}$/.test(mode)) {
        message.warning('权限必须是 3-4 位八进制数字')
        return
      }
      await SftpChmodEx(props.connId, e.path, mode, recursive.value, inherit.value && showInherit.value)
      if (tab.value === 'special') {
        message.success(`特殊位已更新(${mode}), rwx 保持不变`)
      } else {
        message.success(inherit.value && showInherit.value ? `权限已更新为 ${mode}, 目录组继承已设置` : `权限已更新为 ${mode}`)
      }
    } else {
      const user = owner.user.trim()
      const group = owner.group.trim()
      if (!user && !group) {
        message.warning('请填写用户或组')
        return
      }
      await SftpChownEx(props.connId, e.path, user, group, recursive.value, inherit.value && showInherit.value)
      message.success(inherit.value && showInherit.value ? '归属已更新, 目录组继承已设置' : '归属已更新')
    }
    emit('applied')
    emit('update:show', false)
  } catch (err) {
    const failTitle = tab.value === 'perm' ? '修改权限失败' : tab.value === 'special' ? '设置特殊位失败' : '修改归属失败'
    showOpError(failTitle, err, {target: e.path})
  } finally {
    applying.value = false
  }
}

const whoRows = [
  {key: 0, label: '用户'},
  {key: 1, label: '组'},
  {key: 2, label: '其他'}
]
</script>

<template>
  <n-modal
    :show="props.show"
    :mask-closable="false"
    :auto-focus="false"
    @update:show="(v: boolean) => emit('update:show', v)"
  >
    <div
      class="flex w-[420px] flex-col overflow-hidden rounded-lg border border-line bg-panel shadow-2xl shadow-black/50"
      :style="{transform: `translate(${drag.x}px, ${drag.y}px)`}"
    >
      <!-- 标题栏(可拖动) -->
      <div
        class="flex h-9 shrink-0 cursor-move items-center gap-2 border-b border-line bg-raised px-3 select-none"
        @mousedown="startDrag"
      >
        <Shield :size="14" class="text-primary"/>
        <span class="text-[13px] font-semibold text-text-main">
          {{ tab === 'perm' ? '修改权限' : tab === 'special' ? '修改特殊位' : '修改归属' }}
        </span>
        <span class="min-w-0 truncate text-[11px] text-text-dim" :title="props.entry?.path">
          {{ props.entry?.name || '' }}
        </span>
        <span v-if="isDir" class="flex shrink-0 items-center gap-0.5 text-[10px] text-warn">
          <Folder :size="10"/>目录
        </span>
        <button class="ml-auto shrink-0 text-text-dim hover:text-text-main" @click="close">✕</button>
      </div>

      <!-- 页签 -->
      <div class="flex shrink-0 items-center gap-1 border-b border-line px-2 py-1">
        <button
          v-for="t in ([
            {key: 'perm', label: '权限', icon: Shield},
            {key: 'special', label: '特殊位', icon: ShieldCheck},
            {key: 'owner', label: '归属', icon: UserCog}
          ] as const)"
          :key="t.key"
          class="flex items-center gap-1 rounded px-2 py-1 text-[11px] transition-colors"
          :class="tab === t.key ? 'bg-primary/15 text-primary' : 'text-text-sub hover:bg-white/5 hover:text-text-main'"
          @click="tab = t.key"
        >
          <component :is="t.icon" :size="11"/>
          {{ t.label }}
        </button>
      </div>

      <div class="space-y-2 p-3">
        <!-- 权限 -->
        <template v-if="tab === 'perm'">
          <table class="w-full border-collapse text-[11px]">
            <thead>
              <tr class="text-[10px] text-text-dim">
                <th class="w-[64px] py-0.5 text-left font-normal">对象</th>
                <th class="font-normal">读 (r)</th>
                <th class="font-normal">写 (w)</th>
                <th class="font-normal">执行 (x)</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="row in whoRows" :key="row.key" class="border-t border-line/40">
                <td class="py-1 text-text-sub">{{ row.label }}</td>
                <td v-for="bit in [4, 2, 1]" :key="bit" class="py-1 text-center">
                  <input
                    type="checkbox"
                    class="accent-primary"
                    :checked="hasBit(row.key, bit)"
                    @change="toggleBit(row.key, bit)"
                  >
                </td>
              </tr>
            </tbody>
          </table>

          <div class="flex items-center gap-3 border-t border-line/40 pt-1.5 text-[11px] text-text-dim">
            <span class="w-[64px] shrink-0">特殊位</span>
            <label class="flex cursor-pointer items-center gap-1" title="setuid: 以文件所有者身份执行">
              <input type="checkbox" class="accent-primary" :checked="hasSpecial(4)" @change="toggleSpecial(4)"/>
              setuid
            </label>
            <label class="flex cursor-pointer items-center gap-1" title="setgid: 目录中新建内容继承该组">
              <input type="checkbox" class="accent-primary" :checked="hasSpecial(2)" @change="toggleSpecial(2)"/>
              setgid
            </label>
            <label class="flex cursor-pointer items-center gap-1" title="sticky: 仅允许删除自己的文件">
              <input type="checkbox" class="accent-primary" :checked="hasSpecial(1)" @change="toggleSpecial(1)"/>
              sticky
            </label>
          </div>

          <div class="flex items-center gap-2">
            <span class="w-[64px] shrink-0 text-[11px] text-text-dim">八进制</span>
            <n-input
              :value="octalText"
              size="small"
              placeholder="如 755 / 0644 / 2755"
              style="width: 130px"
              @update:value="onOctalInput"
            />
            <span class="text-[10px] text-text-dim">{{ octalText.length === 4 ? '含特殊位' : 'rwx 权限' }}</span>
          </div>
        </template>

        <!-- 特殊位: 只改 setuid/setgid/sticky, rwx 保持原样; 附预设命令便于手动执行 -->
        <template v-else-if="tab === 'special'">
          <div class="text-[11px] leading-5 text-text-dim">
            只修改特殊位, 当前 rwx
            <span class="font-mono text-text-main">{{ perm.u }}{{ perm.g }}{{ perm.o }}</span>
            保持不变。
          </div>
          <div class="flex flex-col gap-1.5 rounded border border-line/60 bg-canvas/40 px-2 py-1.5">
            <label class="flex cursor-pointer items-center gap-2 text-[11px] text-text-main">
              <input type="checkbox" class="accent-primary" :checked="hasSpecial(4)" @change="toggleSpecial(4)"/>
              <span class="w-[52px] shrink-0">setuid</span>
              <span class="text-[10px] text-text-dim">执行时以文件所有者身份运行(4xxx)</span>
            </label>
            <label class="flex cursor-pointer items-center gap-2 text-[11px] text-text-main">
              <input type="checkbox" class="accent-primary" :checked="hasSpecial(2)" @change="toggleSpecial(2)"/>
              <span class="w-[52px] shrink-0">setgid</span>
              <span class="text-[10px] text-text-dim">目录内新建内容继承该组(2xxx), 常用于共享目录</span>
            </label>
            <label class="flex cursor-pointer items-center gap-2 text-[11px] text-text-main">
              <input type="checkbox" class="accent-primary" :checked="hasSpecial(1)" @change="toggleSpecial(1)"/>
              <span class="w-[52px] shrink-0">sticky</span>
              <span class="text-[10px] text-text-dim">仅允许删除自己的文件(1xxx), 如 /tmp</span>
            </label>
          </div>

          <div class="space-y-1 border-t border-line/40 pt-1.5">
            <div class="flex items-center gap-2 text-[11px] text-text-sub">
              <span>预设命令</span>
              <span class="text-[10px] text-text-dim">SFTP 无权限时可在终端手动执行</span>
            </div>
            <div
              v-for="c in presetCommands"
              :key="c.text"
              class="rounded border border-line/50 bg-raised/30 px-2 py-1"
            >
              <div class="flex items-center gap-1 text-[10px] text-text-dim">
                <span class="min-w-0 flex-1 truncate">{{ c.label }}</span>
                <button
                  type="button"
                  class="shrink-0 rounded px-1 text-primary hover:bg-primary/10"
                  @click="copyCommand(c.text)"
                >复制</button>
                <button
                  type="button"
                  class="shrink-0 rounded px-1 text-primary hover:bg-primary/10 disabled:cursor-not-allowed disabled:opacity-40"
                  :disabled="!targetPane"
                  :title="targetPane ? '发送到 SSH 终端(只发送, 不回车)' : '当前没有可写入的 SSH 终端窗口'"
                  @click="sendCommand(c.text)"
                >发送终端</button>
              </div>
              <div class="mt-0.5 select-text break-all font-mono text-[11px] leading-4 text-text-main">{{ c.text }}</div>
            </div>
          </div>
        </template>

        <!-- 归属 -->
        <template v-else>
          <div class="flex gap-2">
            <label class="flex-1">
              <span class="text-[11px] text-text-dim">用户</span>
              <n-input v-model:value="owner.user" size="small" placeholder="用户名或 UID, 可留空"/>
            </label>
            <label class="flex-1">
              <span class="text-[11px] text-text-dim">组</span>
              <n-input v-model:value="owner.group" size="small" placeholder="组名或 GID, 可留空"/>
            </label>
          </div>
          <div class="text-[10px] leading-relaxed text-text-dim">
            用户与组至少填写一个; 只填组时写作 <code>:组名</code> 执行。
          </div>
        </template>

        <!-- 公共选项 -->
        <div class="space-y-1 border-t border-line/40 pt-1.5">
          <label class="flex cursor-pointer items-center gap-1.5 text-[11px] text-text-sub">
            <input v-model="recursive" type="checkbox" class="accent-primary"/>
            递归应用到所有子目录与文件
            <span v-if="isDir" class="text-[10px] text-text-dim">(目录可能耗时较久)</span>
          </label>
          <label
            v-if="showInherit"
            class="flex items-start gap-1.5 text-[11px] text-text-sub"
            :class="isDir ? 'cursor-pointer' : ''"
          >
            <input v-model="inherit" type="checkbox" class="mt-0.5 accent-primary"/>
            <span>
              目录组继承(设置 setgid)
              <span class="block text-[10px] text-text-dim">
                新建文件仅能继承<strong>组</strong>, 属主仍为创建者; 新建文件权限受远端 umask 影响(通常 022)。
              </span>
            </span>
          </label>
        </div>
      </div>

      <div class="flex justify-end gap-2 border-t border-line px-3 py-2">
        <n-button size="small" :disabled="applying" @click="close">取消</n-button>
        <n-button size="small" type="primary" :loading="applying" @click="apply">
          {{ tab === 'perm' ? '应用权限' : tab === 'special' ? '应用特殊位' : '应用归属' }}
        </n-button>
      </div>
    </div>
  </n-modal>
</template>
