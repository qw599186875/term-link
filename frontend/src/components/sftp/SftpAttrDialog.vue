<script lang="ts" setup>
/**
 * SFTP 权限/归属对话框(MobaXterm 风格, 标题栏可拖动)。
 * 权限页: 用户/组/其他 的 rwx 勾选、特殊位(setuid/setgid/sticky)、八进制输入双向同步;
 * 归属页: 用户/组(可只填一个)、递归、目录组继承(setgid)。
 * 递归与继承均由后端转成远端 chmod/chown 命令执行, 不做逐项协议操作。
 */
import {computed, reactive, ref, watch} from 'vue'
import {NButton, NInput, NModal, useMessage} from 'naive-ui'
import {Folder, Shield, UserCog} from 'lucide-vue-next'
import {model} from '../../../wailsjs/go/models'
import {SftpChmodEx, SftpChownEx} from '@/bridge'

type FileEntry = model.FileEntry
type AttrTab = 'perm' | 'owner'

const props = defineProps<{
  show: boolean
  connId: string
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
    if (tab.value === 'perm') {
      const mode = fmtOctal()
      if (!/^[0-7]{3,4}$/.test(mode)) {
        message.warning('权限必须是 3-4 位八进制数字')
        return
      }
      await SftpChmodEx(props.connId, e.path, mode, recursive.value, inherit.value && showInherit.value)
      message.success(inherit.value && showInherit.value ? `权限已更新为 ${mode}, 目录组继承已设置` : `权限已更新为 ${mode}`)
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
    message.error(String(err))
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
          {{ tab === 'perm' ? '修改权限' : '修改归属' }}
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
          v-for="t in ([{key: 'perm', label: '权限', icon: Shield}, {key: 'owner', label: '归属', icon: UserCog}] as const)"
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
          {{ tab === 'perm' ? '应用权限' : '应用归属' }}
        </n-button>
      </div>
    </div>
  </n-modal>
</template>
