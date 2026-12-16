<script lang="ts" setup>
// 数据库(SQL)协议专属连接字段: 按协议渲染库名/模式/TLS 等常用参数。
// 字段直接绑定父表单的 SqlFormFields, 由父组件在 buildSession 写入 Extra 受管键。
import {computed} from 'vue'
import {NInput, NSelect, NSwitch} from 'naive-ui'
import type {SqlFormFields} from '@/utils/dataProtocols'

const props = defineProps<{form: SqlFormFields}>()

const tlsModes = [
  {label: '禁用 (disable)', value: 'disable'},
  {label: '优先 (prefer)', value: 'prefer'},
  {label: '强制 (require)', value: 'require'},
  {label: '跳过校验 (skip-verify)', value: 'skip-verify'}
]
const sslModes = [
  {label: '禁用 (disable)', value: 'disable'},
  {label: '优先 (prefer)', value: 'prefer'},
  {label: '强制 (require)', value: 'require'},
  {label: '校验 CA (verify-ca)', value: 'verify-ca'},
  {label: '完整校验 (verify-full)', value: 'verify-full'}
]
const encryptModes = [
  {label: '禁用 (disable)', value: 'disable'},
  {label: '启用 (true)', value: 'true'},
  {label: '严格 (strict)', value: 'strict'}
]
const connectTypes = [
  {label: '服务名 (Service)', value: 'service'},
  {label: 'SID', value: 'sid'}
]

const protocol = computed(() => props.form.protocol)
</script>

<template>
  <div class="space-y-1.5">
    <!-- MySQL -->
    <div v-if="protocol === 'mysql'" class="grid grid-cols-3 gap-2.5">
      <label>
        <span class="text-text-dim">数据库</span>
        <n-input v-model:value="props.form.sqlDatabase" size="small" placeholder="可留空, 连接后选择"/>
      </label>
      <label>
        <span class="text-text-dim">字符集</span>
        <n-input v-model:value="props.form.sqlCharset" size="small" placeholder="utf8mb4"/>
      </label>
      <label>
        <span class="text-text-dim">TLS 模式</span>
        <n-select v-model:value="props.form.sqlTlsMode" :options="tlsModes" size="small"/>
      </label>
    </div>

    <!-- PostgreSQL -->
    <div v-else-if="protocol === 'postgresql'" class="grid grid-cols-4 gap-2.5">
      <label>
        <span class="text-text-dim">数据库</span>
        <n-input v-model:value="props.form.sqlDatabase" size="small" placeholder="postgres"/>
      </label>
      <label>
        <span class="text-text-dim">默认模式(Schema)</span>
        <n-input v-model:value="props.form.sqlSchema" size="small" placeholder="public"/>
      </label>
      <label>
        <span class="text-text-dim">SSL 模式</span>
        <n-select v-model:value="props.form.sqlSslMode" :options="sslModes" size="small"/>
      </label>
      <label>
        <span class="text-text-dim">应用名</span>
        <n-input v-model:value="props.form.sqlAppName" size="small" placeholder="TermLink"/>
      </label>
    </div>

    <!-- SQL Server -->
    <template v-else-if="protocol === 'sqlserver'">
      <div class="grid grid-cols-4 gap-2.5">
        <label>
          <span class="text-text-dim">数据库</span>
          <n-input v-model:value="props.form.sqlDatabase" size="small" placeholder="master"/>
        </label>
        <label>
          <span class="text-text-dim">默认模式(Schema)</span>
          <n-input v-model:value="props.form.sqlSchema" size="small" placeholder="dbo"/>
        </label>
        <label>
          <span class="text-text-dim">实例名(可选)</span>
          <n-input v-model:value="props.form.sqlInstance" size="small" placeholder="如 SQLEXPRESS"/>
        </label>
        <label>
          <span class="text-text-dim">加密</span>
          <n-select v-model:value="props.form.sqlEncrypt" :options="encryptModes" size="small"/>
        </label>
      </div>
      <label class="flex items-center justify-between rounded border border-line/60 bg-canvas/30 px-2 py-1 text-[11px] text-text-sub">
        <span>信任服务器证书(自签名证书环境建议开启)</span>
        <n-switch v-model:value="props.form.sqlTrustCert" size="small"/>
      </label>
    </template>

    <!-- Oracle -->
    <template v-else-if="protocol === 'oracle'">
      <div class="grid grid-cols-4 gap-2.5">
        <label>
          <span class="text-text-dim">连接类型</span>
          <n-select v-model:value="props.form.sqlConnectType" :options="connectTypes" size="small"/>
        </label>
        <label v-if="props.form.sqlConnectType === 'sid'">
          <span class="text-text-dim">SID</span>
          <n-input v-model:value="props.form.sqlSid" size="small" placeholder="如 ORCL / XE"/>
        </label>
        <label v-else>
          <span class="text-text-dim">服务名(Service Name)</span>
          <n-input v-model:value="props.form.sqlServiceName" size="small" placeholder="如 ORCLPDB1"/>
        </label>
        <label>
          <span class="text-text-dim">默认模式(用户/Owner)</span>
          <n-input v-model:value="props.form.sqlSchema" size="small" placeholder="默认当前用户"/>
        </label>
        <label class="flex items-end pb-1">
          <span class="flex items-center gap-2 text-[11px] text-text-dim">
            <n-switch v-model:value="props.form.sqlSsl" size="small"/>
            SSL
          </span>
        </label>
      </div>
      <div class="text-[10px] text-text-dim">
        使用纯 Go 驱动 go-ora 直连 Oracle(服务名/SID), 不依赖 Oracle Client; OS 认证/Wallet/Kerberos 不在基础支持范围。
      </div>
    </template>
  </div>
</template>
