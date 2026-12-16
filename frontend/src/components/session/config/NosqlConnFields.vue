<script lang="ts" setup>
// NoSQL(Redis / MongoDB / Elasticsearch)协议专属连接字段。
// 字段绑定父表单 NosqlFormFields, 由父组件写入 Extra 受管键; 敏感 API Key 走高级属性 extraSecrets。
import {computed} from 'vue'
import {NInput, NSelect, NSwitch} from 'naive-ui'
import type {NosqlFormFields} from '@/utils/dataProtocols'

const props = defineProps<{form: NosqlFormFields}>()
const protocol = computed(() => props.form.protocol)

const readPreferences = [
  {label: 'primary', value: 'primary'},
  {label: 'primaryPreferred', value: 'primaryPreferred'},
  {label: 'secondary', value: 'secondary'},
  {label: 'secondaryPreferred', value: 'secondaryPreferred'},
  {label: 'nearest', value: 'nearest'}
]
const authMechanisms = [
  {label: '默认(自动)', value: ''},
  {label: 'SCRAM-SHA-1', value: 'SCRAM-SHA-1'},
  {label: 'SCRAM-SHA-256', value: 'SCRAM-SHA-256'},
  {label: 'PLAIN', value: 'PLAIN'},
  {label: 'MONGODB-X509', value: 'MONGODB-X509'}
]
const esSchemes = [
  {label: 'HTTP', value: 'http'},
  {label: 'HTTPS', value: 'https'}
]

const numInputClass = 'h-7 w-full rounded border border-line bg-canvas px-2 text-[12px] text-text-main outline-none placeholder:text-text-dim focus:border-primary/50'
</script>

<template>
  <div class="space-y-1.5">
    <!-- Redis -->
    <template v-if="protocol === 'redis'">
      <div class="grid grid-cols-4 gap-2.5">
        <label>
          <span class="text-text-dim">逻辑库 DB</span>
          <input v-model.number="props.form.redisDB" type="number" min="0" step="1" :class="numInputClass" placeholder="0"/>
        </label>
        <label>
          <span class="text-text-dim">连接超时(秒)</span>
          <input v-model.number="props.form.nosqlTimeout" type="number" min="1" max="300" step="1" :class="numInputClass" placeholder="10"/>
        </label>
        <label>
          <span class="text-text-dim">SCAN 数量</span>
          <input v-model.number="props.form.redisScanCount" type="number" min="10" max="5000" step="10" :class="numInputClass" placeholder="200"/>
        </label>
        <label>
          <span class="text-text-dim">ClientName(可选)</span>
          <n-input v-model:value="props.form.redisClientName" size="small" placeholder="如 TermLink"/>
        </label>
      </div>
      <div class="grid grid-cols-2 gap-2.5">
        <label class="flex items-center justify-between rounded border border-line/60 bg-canvas/30 px-2 py-1 text-[11px] text-text-sub">
          <span>TLS 加密连接</span>
          <n-switch v-model:value="props.form.redisTLS" size="small"/>
        </label>
        <label class="flex items-center justify-between rounded border border-line/60 bg-canvas/30 px-2 py-1 text-[11px] text-text-sub">
          <span>跳过 TLS 证书校验(自签名证书)</span>
          <n-switch v-model:value="props.form.redisInsecureTLS" size="small" :disabled="!props.form.redisTLS"/>
        </label>
      </div>
      <div class="text-[10px] text-text-dim">
        使用 go-redis 直连; 用户名/密码在下方填写(ACL 用户可填用户名, 单密码认证可留空用户名)。
      </div>
    </template>

    <!-- MongoDB -->
    <template v-else-if="protocol === 'mongodb'">
      <div class="grid grid-cols-4 gap-2.5">
        <label>
          <span class="text-text-dim">认证库(authSource)</span>
          <n-input v-model:value="props.form.mongoAuthSource" size="small" placeholder="如 admin"/>
        </label>
        <label>
          <span class="text-text-dim">副本集(replicaSet)</span>
          <n-input v-model:value="props.form.mongoReplicaSet" size="small" placeholder="可选"/>
        </label>
        <label>
          <span class="text-text-dim">读偏好</span>
          <n-select v-model:value="props.form.mongoReadPreference" :options="readPreferences" size="small"/>
        </label>
        <label>
          <span class="text-text-dim">认证机制</span>
          <n-select v-model:value="props.form.mongoAuthMechanism" :options="authMechanisms" size="small"/>
        </label>
      </div>
      <div class="grid grid-cols-4 gap-2.5">
        <label>
          <span class="text-text-dim">连接超时(秒)</span>
          <input v-model.number="props.form.nosqlTimeout" type="number" min="1" max="300" step="1" :class="numInputClass" placeholder="10"/>
        </label>
        <label class="flex items-end pb-1">
          <span class="flex items-center gap-2 text-[11px] text-text-dim">
            <n-switch v-model:value="props.form.mongoDirectConnection" size="small"/>
            直连(directConnection)
          </span>
        </label>
        <label class="flex items-end pb-1">
          <span class="flex items-center gap-2 text-[11px] text-text-dim">
            <n-switch v-model:value="props.form.mongoTLS" size="small"/>
            TLS
          </span>
        </label>
        <label class="flex items-end pb-1">
          <span class="flex items-center gap-2 text-[11px] text-text-dim">
            <n-switch v-model:value="props.form.mongoSrv" size="small"/>
            SRV(mongodb+srv)
          </span>
        </label>
      </div>
      <div class="text-[10px] text-text-dim">
        使用官方 mongo-driver v2; 更多驱动选项(如 appName/retryWrites)可在下方高级属性中以键值对配置。
      </div>
    </template>

    <!-- Elasticsearch -->
    <template v-else-if="protocol === 'elasticsearch'">
      <div class="grid grid-cols-4 gap-2.5">
        <label>
          <span class="text-text-dim">协议</span>
          <n-select v-model:value="props.form.esScheme" :options="esSchemes" size="small"/>
        </label>
        <label>
          <span class="text-text-dim">路径前缀(pathPrefix)</span>
          <n-input v-model:value="props.form.esPathPrefix" size="small" placeholder="如 /es 或留空"/>
        </label>
        <label>
          <span class="text-text-dim">连接超时(秒)</span>
          <input v-model.number="props.form.nosqlTimeout" type="number" min="1" max="300" step="1" :class="numInputClass" placeholder="10"/>
        </label>
        <label class="flex items-end pb-1">
          <span class="flex items-center gap-2 text-[11px] text-text-dim">
            <n-switch v-model:value="props.form.esInsecureTLS" size="small" :disabled="props.form.esScheme !== 'https'"/>
            跳过 TLS 证书校验
          </span>
        </label>
      </div>
      <div class="text-[10px] text-text-dim">
        使用标准库 REST 客户端兼容 7.x/8.x。用户名/密码使用 Basic 认证; 如需 API Key, 请在下方高级属性中新增敏感键
        <span class="font-mono text-text-sub">apiKey</span>(优先于用户名密码)。
      </div>
    </template>
  </div>
</template>
