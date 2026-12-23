<script lang="ts" setup>
import {computed, reactive, ref} from 'vue'
import {NButton, NInput, NInputNumber, NModal, NSelect, NSwitch} from 'naive-ui'
import {ArrowDown, ArrowUp, Code2, FileCode2, Pencil, Play, Plus, Trash2} from 'lucide-vue-next'
import {useSessionStore} from '@/stores/session'
import TreePickerDialog from '@/components/common/TreePickerDialog.vue'
import type {PickerItem} from '@/components/common/picker'
import {model} from '@/bridge/models'
import {uid} from '@/utils/uid'
import PropSwitchRow from './PropSwitchRow.vue'

/** 由父表单传入并直接修改字段(对象引用不变), 统一管理保活/登录脚本。 */
const props = defineProps<{
  form: {
    /** 当前会话协议: SFTP 不展示登录脚本(无 shell)。 */
    protocol?: string
    keepAliveMode: string
    keepAliveMethod: string
    keepAliveInterval: number
    /** 空闲连接保活开关: 空闲时每 5 分钟执行一次 cat 命令。 */
    keepAliveIdle: boolean
    loginScripts: model.LoginScriptRef[]
    /** 未启用的属性 key 列表(与 extra._disabled 对应, 缺省=全启用)。 */
    propDisabled: string[]
  }
}>()

/** 属性是否启用: 不在 _disabled 列表中即启用。 */
function enabled(key: string): boolean {
  return !props.form.propDisabled.includes(key)
}

/** 切换属性启用状态(仅改本列表, 原值保留不清空)。 */
function toggle(key: string, on: boolean) {
  const i = props.form.propDisabled.indexOf(key)
  if (on && i >= 0) props.form.propDisabled.splice(i, 1)
  if (!on && i < 0) props.form.propDisabled.push(key)
}

const sessionStore = useSessionStore()

const keepAliveModeOptions = [
  {label: '跟随全局', value: ''},
  {label: '自定义间隔', value: 'custom'},
  {label: '关闭保活', value: 'off'}
]
const keepAliveMethodOptions = [
  {label: '跟随全局', value: ''},
  {label: 'SSH 协议层 KeepAlive', value: 'transport'},
  {label: '发送空字符 + 协议探测', value: 'nullByte'}
]
/** 保活间隔预置常用值(秒), 选中后自动切到自定义间隔并填入。 */
const keepAlivePresets = [
  {label: '15 秒', value: 15},
  {label: '30 秒', value: 30},
  {label: '60 秒', value: 60},
  {label: '120 秒', value: 120}
]

function onKeepAlivePick(v: string | number) {
  props.form.keepAliveInterval = Number(v) || 30
  props.form.keepAliveMode = 'custom'
}

/** 选择命令/宏: 树形弹窗(按文件夹分组), 选中后直接追加到登录脚本列表。 */
const scriptPicker = reactive<{show: boolean; type: 'command' | 'macro'}>({show: false, type: 'command'})
const scriptPickerItems = computed<PickerItem[]>(() => {
  if (scriptPicker.type === 'command') {
    return sessionStore.commands.map((c) => ({
      id: c.id, name: c.name, folderPath: c.folderPath || '', sortOrder: c.sortOrder ?? 0, icon: Code2
    }))
  }
  return sessionStore.macros.map((m) => ({
    id: m.id, name: m.name, folderPath: m.folderPath || '', sortOrder: m.sortOrder ?? 0, icon: Play
  }))
})
const scriptPickerFolders = computed(() =>
  scriptPicker.type === 'command' ? sessionStore.commandFolders : sessionStore.macroFolders
)
function openScriptPicker(type: 'command' | 'macro') {
  if (!enabled('loginScripts')) return
  scriptPicker.type = type
  scriptPicker.show = true
}
function onScriptPicked(ids: string[]) {
  const id = ids[0]
  if (id) addScript(scriptPicker.type, id)
}

/** 内联脚本编辑: 同一弹窗用于新增与修改。 */
const inlineDialog = ref<{show: boolean; id: string; content: string}>({show: false, id: '', content: ''})

/** 列表项显示名: 内联脚本取首行, 引用项取命令/宏名称。 */
function scriptName(s: model.LoginScriptRef): string {
  if (s.type === 'inline') {
    const first = (s.content || '').split(/\r?\n/).find((l) => l.trim()) || ''
    return first.trim() || '(空脚本)'
  }
  const list = s.type === 'command' ? sessionStore.commands : sessionStore.macros
  return list.find((x) => x.id === s.refId)?.name || '(已删除)'
}

/** 类型徽标文字: 让用户一眼区分命令/宏/自定义脚本。 */
function scriptBadge(s: model.LoginScriptRef): string {
  if (s.type === 'macro') return '宏'
  if (s.type === 'inline') return '自定义'
  if (s.type === 'command') return '命令'
  return '未知'
}

function scriptBadgeClass(s: model.LoginScriptRef): string {
  if (s.type === 'macro') return 'text-warn border-warn/40 bg-warn/10'
  if (s.type === 'inline') return 'text-accent border-accent/40 bg-accent/10'
  return 'text-primary border-primary/40 bg-primary/10'
}

function addScript(type: 'command' | 'macro', refId: string) {
  if (!refId) return
  props.form.loginScripts.push(new model.LoginScriptRef({id: uid(), type, refId}))
}

/** 新增内联自定义脚本(先编辑内容, 保存后加入列表)。 */
function addInlineScript() {
  if (!enabled('loginScripts')) return
  inlineDialog.value = {show: true, id: '', content: ''}
}

function editInlineScript(s: model.LoginScriptRef) {
  inlineDialog.value = {show: true, id: s.id, content: s.content || ''}
}

function saveInlineScript() {
  // 只做换行符归一; 行首缩进与中间空行对 heredoc / 缩进敏感的片段有意义, 不能 trim 掉
  const raw = inlineDialog.value.content.replace(/\r\n/g, '\n')
  if (!raw.trim()) return
  const content = raw
  if (inlineDialog.value.id) {
    const item = props.form.loginScripts.find((s) => s.id === inlineDialog.value.id)
    if (item) item.content = content
  } else {
    props.form.loginScripts.push(new model.LoginScriptRef({
      id: uid(), type: 'inline', refId: '', content
    }))
  }
  inlineDialog.value.show = false
}

function removeScript(id: string) {
  const i = props.form.loginScripts.findIndex((s) => s.id === id)
  if (i >= 0) props.form.loginScripts.splice(i, 1)
}

function moveScript(id: string, delta: number) {
  const list = props.form.loginScripts
  const i = list.findIndex((s) => s.id === id)
  const j = i + delta
  if (i < 0 || j < 0 || j >= list.length) return
  const tmp = list[i]
  list[i] = list[j]
  list[j] = tmp
}
</script>

<template>
  <div class="mt-1 border-t border-line pt-2">
    <div class="mb-1 flex items-center gap-2">
      <span class="text-[11px] font-semibold text-text-sub">高级属性</span>
      <span class="text-[10px] text-text-dim">勾选 = 保存并生效 · 取消勾选 = 不生效(按默认处理)</span>
    </div>

    <!-- 属性区: 统一最大高度内部滚动, 每行结构 [复选框][属性名][预置/范围][控件] -->
    <div class="max-h-[240px] space-y-1 overflow-y-auto pr-1">
      <!-- 连接保活 -->
      <PropSwitchRow
        :enabled="enabled('keepAlive')"
        label="连接保活"
        :presets="keepAlivePresets"
        :current="form.keepAliveInterval"
        :min="1"
        :max="3600"
        unit=" 秒"
        @update:enabled="(v) => toggle('keepAlive', v)"
        @pick="onKeepAlivePick"
      >
        <div class="flex flex-wrap items-center gap-2">
          <n-select v-model:value="form.keepAliveMode" :options="keepAliveModeOptions" size="small" style="width: 112px"/>
          <n-input-number
            v-if="form.keepAliveMode === 'custom'"
            v-model:value="form.keepAliveInterval"
            size="small"
            style="width: 96px"
          />
          <span v-if="form.keepAliveMode === 'custom'" class="text-[11px] text-text-dim">秒</span>
          <n-select v-model:value="form.keepAliveMethod" :options="keepAliveMethodOptions" size="small" style="width: 170px"/>
        </div>
        <div
          class="mt-1 truncate text-[10px] text-text-dim"
          title="空字符方式会向 shell 输入写 NUL 模拟按键, 并同时发送 keepalive@openssh.com 探测; 探测失败(或无 shell 的连接)也会判定断线, 不会静默空转。"
        >
          空字符方式会向 shell 输入写 NUL 模拟按键, 并同时发送 keepalive@openssh.com 探测。
        </div>
        <!-- 空闲连接保活: 空闲时每 5 分钟执行一次 cat 命令, 防止服务器空闲超时断线 -->
        <div class="mt-1 flex flex-wrap items-center gap-2">
          <span class="text-[11px] text-text-sub">空闲连接保活</span>
          <n-switch v-model:value="form.keepAliveIdle" size="small"/>
          <span class="text-[10px] text-text-dim" title="空闲时每 5 分钟在独立会话执行一次 cat 命令, 不写入当前终端输入">空闲时每 5 分钟执行一次 cat 命令, 避免被服务器空闲断开</span>
        </div>
      </PropSwitchRow>

      <!-- 登录脚本(整组一个开关): 仅 SSH 会话支持, 独立 SFTP 无 shell 不展示 -->
      <PropSwitchRow
        v-if="props.form.protocol !== 'sftp'"
        :enabled="enabled('loginScripts')"
        label="登录脚本"
        hint="连接后按顺序执行; 取消勾选后不执行任何登录脚本(列表内容保留)。"
        @update:enabled="(v) => toggle('loginScripts', v)"
      >
        <div class="max-h-[84px] min-h-[30px] overflow-y-auto rounded border border-line bg-canvas/40 p-1">
          <div
            v-for="(s, i) in form.loginScripts"
            :key="s.id"
            class="flex items-center gap-1.5 rounded px-1 py-0.5 text-[11px]"
          >
            <span
              class="shrink-0 rounded border px-1 py-px text-[9px] leading-none"
              :class="scriptBadgeClass(s)"
            >{{ scriptBadge(s) }}</span>
            <component :is="s.type === 'macro' ? Play : (s.type === 'inline' ? FileCode2 : Code2)" :size="11" class="shrink-0 text-text-dim"/>
            <span
              class="min-w-0 flex-1 truncate text-text-main"
              :title="s.type === 'inline' ? s.content || '' : scriptName(s)"
            >{{ scriptName(s) }}</span>
            <span class="flex shrink-0 items-center gap-1">
              <button
                v-if="s.type === 'inline'"
                class="text-text-dim hover:text-primary"
                title="编辑脚本内容"
                @click="editInlineScript(s)"
              ><Pencil :size="11"/></button>
              <button class="text-text-dim hover:text-primary disabled:opacity-30" :disabled="i === 0" title="上移" @click="moveScript(s.id, -1)"><ArrowUp :size="11"/></button>
              <button class="text-text-dim hover:text-primary disabled:opacity-30" :disabled="i === form.loginScripts.length - 1" title="下移" @click="moveScript(s.id, 1)"><ArrowDown :size="11"/></button>
              <button class="text-text-dim hover:text-danger" title="移除" @click="removeScript(s.id)"><Trash2 :size="11"/></button>
            </span>
          </div>
          <div v-if="!form.loginScripts.length" class="px-1 py-1 text-center text-[10px] text-text-dim">暂未配置登录脚本</div>
        </div>
        <div class="mt-1 flex flex-wrap items-center gap-2">
          <n-button size="tiny" secondary :disabled="!enabled('loginScripts')" @click="openScriptPicker('command')">
            <template #icon><Code2 :size="12"/></template>
            选择命令
          </n-button>
          <n-button size="tiny" secondary :disabled="!enabled('loginScripts')" @click="openScriptPicker('macro')">
            <template #icon><Play :size="12"/></template>
            选择宏
          </n-button>
          <n-button size="tiny" secondary :disabled="!enabled('loginScripts')" @click="addInlineScript">
            <template #icon><Plus :size="12"/></template>
            自定义脚本
          </n-button>
          <span v-if="!enabled('loginScripts')" class="text-[10px] text-warn">登录脚本已禁用, 需先勾选属性开关</span>
        </div>
      </PropSwitchRow>
    </div>

    <!-- 命令/宏树形选择 -->
    <TreePickerDialog
      v-model:show="scriptPicker.show"
      :title="scriptPicker.type === 'command' ? '选择命令库命令' : '选择宏'"
      :items="scriptPickerItems"
      :folders="scriptPickerFolders"
      empty-text="命令库/宏列表为空"
      @confirm="onScriptPicked"
    />

    <!-- 内联脚本编辑 -->
    <n-modal
      v-model:show="inlineDialog.show"
      preset="card"
      :title="inlineDialog.id ? '编辑自定义脚本' : '新增自定义脚本'"
      style="width: 520px"
      :bordered="false"
      :mask-closable="false"
    >
      <n-input
        v-model:value="inlineDialog.content"
        type="textarea"
        :rows="8"
        size="small"
        placeholder="每行一条命令, 连接后按顺序逐行执行; 以 # 开头的行会原样发送"
      />
      <div class="mt-1 text-[10px] text-text-dim">多行脚本按行依次写入终端, 每行间隔 150ms; 行首缩进与中间空行会原样保留, 末尾空行自动忽略; 任一行发送失败会停止后续项。</div>
      <template #footer>
        <div class="flex justify-end gap-2">
          <n-button size="small" @click="inlineDialog.show = false">取消</n-button>
          <n-button size="small" type="primary" :disabled="!inlineDialog.content.trim()" @click="saveInlineScript">保存</n-button>
        </div>
      </template>
    </n-modal>
  </div>
</template>
