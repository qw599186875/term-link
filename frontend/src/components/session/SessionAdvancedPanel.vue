<script lang="ts" setup>
import {computed, ref} from 'vue'
import {NButton, NInputNumber, NSelect} from 'naive-ui'
import {ArrowDown, ArrowUp, Code2, Play, Trash2} from 'lucide-vue-next'
import {useSessionStore} from '@/stores/session'
import {useCredentialStore} from '@/stores/credential'
import {model} from '../../../wailsjs/go/models'
import {uid} from '@/utils/uid'

/** 由父表单传入并直接修改字段(对象引用不变), 统一管理保活/凭据/登录脚本。 */
const props = defineProps<{
  form: {
    keepAliveMode: string
    keepAliveMethod: string
    keepAliveInterval: number
    passwordCredentialId: string
    privateKeyCredentialId: string
    loginScripts: model.LoginScriptRef[]
  }
}>()

const sessionStore = useSessionStore()
const credentialStore = useCredentialStore()

const keepAliveModeOptions = [
  {label: '跟随全局', value: ''},
  {label: '自定义间隔', value: 'custom'},
  {label: '关闭保活', value: 'off'}
]
const keepAliveMethodOptions = [
  {label: '跟随全局', value: ''},
  {label: 'SSH 协议层 KeepAlive', value: 'transport'},
  {label: '发送空字符(不回显)', value: 'nullByte'}
]
const passwordOptions = computed(() => credentialStore.options('password'))
const privateKeyOptions = computed(() => credentialStore.options('privateKey'))
const commandOptions = computed(() => sessionStore.commands.map((c) => ({label: c.name, value: c.id})))
const macroOptions = computed(() => sessionStore.macros.map((m) => ({label: m.name, value: m.id})))
const pendingCommand = ref('')
const pendingMacro = ref('')

function scriptName(s: model.LoginScriptRef): string {
  const list = s.type === 'command' ? sessionStore.commands : sessionStore.macros
  return list.find((x) => x.id === s.refId)?.name || '(已删除)'
}

function addScript(type: 'command' | 'macro', refId: string) {
  if (!refId) return
  props.form.loginScripts.push(new model.LoginScriptRef({id: uid(), type, refId}))
  if (type === 'command') pendingCommand.value = ''
  else pendingMacro.value = ''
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
  <div class="mt-1 space-y-2 border-t border-line pt-2">
    <div class="text-[11px] font-semibold text-text-sub">连接保活</div>
    <div class="flex items-center gap-2">
      <n-select v-model:value="form.keepAliveMode" :options="keepAliveModeOptions" size="small" style="width: 116px"/>
      <n-input-number
        v-if="form.keepAliveMode === 'custom'"
        v-model:value="form.keepAliveInterval"
        size="small"
        :min="1"
        :max="3600"
        style="width: 100px"
      />
      <span v-if="form.keepAliveMode === 'custom'" class="text-[11px] text-text-dim">秒</span>
      <n-select v-model:value="form.keepAliveMethod" :options="keepAliveMethodOptions" size="small" style="width: 176px"/>
    </div>
    <div class="text-[10px] text-text-dim">空字符方式向 SSH 输入流写 NUL 字节, 不回显、不影响终端输入。</div>

    <div class="text-[11px] font-semibold text-text-sub">全局凭据</div>
    <div class="flex items-center gap-2">
      <n-select v-model:value="form.passwordCredentialId" :options="passwordOptions" size="small" clearable placeholder="不使用全局密码" style="width: 176px"/>
      <n-select v-model:value="form.privateKeyCredentialId" :options="privateKeyOptions" size="small" clearable placeholder="不使用全局私钥" style="width: 176px"/>
    </div>
    <div class="text-[10px] text-text-dim">会话自身填写的凭据优先, 未填写时才使用全局凭据。</div>

    <div class="text-[11px] font-semibold text-text-sub">登录脚本(连接后按顺序执行)</div>
    <div class="max-h-[112px] min-h-[34px] overflow-y-auto rounded border border-line bg-canvas/40 p-1">
      <div v-for="(s, i) in form.loginScripts" :key="s.id" class="flex items-center gap-1.5 rounded px-1 py-0.5 text-[11px]">
        <component :is="s.type === 'command' ? Code2 : Play" :size="11" class="shrink-0 text-text-dim"/>
        <span class="min-w-0 flex-1 truncate text-text-main">{{ scriptName(s) }}</span>
        <button class="text-text-dim hover:text-primary disabled:opacity-30" :disabled="i === 0" title="上移" @click="moveScript(s.id, -1)"><ArrowUp :size="11"/></button>
        <button class="text-text-dim hover:text-primary disabled:opacity-30" :disabled="i === form.loginScripts.length - 1" title="下移" @click="moveScript(s.id, 1)"><ArrowDown :size="11"/></button>
        <button class="text-text-dim hover:text-danger" title="移除" @click="removeScript(s.id)"><Trash2 :size="11"/></button>
      </div>
      <div v-if="!form.loginScripts.length" class="px-1 py-1.5 text-center text-[10px] text-text-dim">暂未配置登录脚本</div>
    </div>
    <div class="flex items-center gap-2">
      <n-select v-model:value="pendingCommand" :options="commandOptions" size="small" clearable placeholder="选择命令库命令" style="width: 184px"/>
      <n-button size="small" secondary :disabled="!pendingCommand" @click="addScript('command', pendingCommand)">添加命令</n-button>
      <n-select v-model:value="pendingMacro" :options="macroOptions" size="small" clearable placeholder="选择宏" style="width: 160px"/>
      <n-button size="small" secondary :disabled="!pendingMacro" @click="addScript('macro', pendingMacro)">添加宏</n-button>
    </div>
  </div>
</template>
