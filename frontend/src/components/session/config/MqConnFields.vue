<script lang="ts" setup>
// 消息队列(EMQX / RabbitMQ / Kafka / RocketMQ / ActiveMQ / ZeroMQ)协议专属连接字段。
// 字段绑定父表单 MqFormFields, 由父组件写入 Extra 受管键; 敏感键(apiKey/apiSecret/mgmtPassword)走下方高级属性 extraSecrets。
import {computed} from 'vue'
import {NInput, NSelect, NSwitch} from 'naive-ui'
import type {MqFormFields} from '@/utils/dataProtocols'

const props = defineProps<{form: MqFormFields}>()
const protocol = computed(() => props.form.protocol)

const qosOptions = [
  {label: 'QoS 0 至多一次', value: 0},
  {label: 'QoS 1 至少一次', value: 1},
  {label: 'QoS 2 恰好一次', value: 2}
]
const mqttVersions = [
  {label: 'MQTT 3.1.1', value: '3.1.1'},
  {label: 'MQTT 3.1', value: '3.1'}
]
const saslMechanisms = [
  {label: '无认证(none)', value: 'none'},
  {label: 'PLAIN', value: 'plain'},
  {label: 'SCRAM-SHA-256', value: 'scram-sha-256'},
  {label: 'SCRAM-SHA-512', value: 'scram-sha-512'}
]
const mgmtSchemes = [
  {label: 'HTTP', value: 'http'},
  {label: 'HTTPS', value: 'https'}
]
const zmqModes = [
  {label: 'PUB 发布', value: 'pub'},
  {label: 'SUB 订阅', value: 'sub'},
  {label: 'PUSH 推送', value: 'push'},
  {label: 'PULL 拉取', value: 'pull'},
  {label: 'REQ 请求', value: 'req'},
  {label: 'REP 应答', value: 'rep'},
  {label: 'DEALER 异步请求', value: 'dealer'},
  {label: 'ROUTER 路由', value: 'router'},
  {label: 'PAIR 点对点', value: 'pair'}
]

const numInputClass = 'h-7 w-full rounded border border-line bg-canvas px-2 text-[12px] text-text-main outline-none placeholder:text-text-dim focus:border-primary/50'
</script>

<template>
  <div class="space-y-1.5">
    <!-- EMQX / MQTT -->
    <template v-if="protocol === 'emqx'">
      <div class="grid grid-cols-4 gap-2.5">
        <label>
          <span class="text-text-dim">ClientID(留空自动生成)</span>
          <n-input v-model:value="props.form.mqClientId" size="small" placeholder="termlink-xxxx"/>
        </label>
        <label>
          <span class="text-text-dim">协议版本</span>
          <n-select v-model:value="props.form.emqxVersion" :options="mqttVersions" size="small"/>
        </label>
        <label>
          <span class="text-text-dim">KeepAlive(秒)</span>
          <input v-model.number="props.form.emqxKeepAlive" type="number" min="1" max="3600" step="1" :class="numInputClass" placeholder="60"/>
        </label>
        <label>
          <span class="text-text-dim">连接超时(秒)</span>
          <input v-model.number="props.form.mqTimeout" type="number" min="1" max="300" step="1" :class="numInputClass" placeholder="10"/>
        </label>
      </div>
      <div class="grid grid-cols-4 gap-2.5">
        <label class="flex items-end pb-1">
          <span class="flex items-center gap-2 text-[11px] text-text-dim">
            <n-switch v-model:value="props.form.emqxCleanStart" size="small"/>
            CleanSession
          </span>
        </label>
        <label class="flex items-end pb-1">
          <span class="flex items-center gap-2 text-[11px] text-text-dim">
            <n-switch v-model:value="props.form.mqTLS" size="small"/>
            TLS
          </span>
        </label>
        <label class="flex items-end pb-1">
          <span class="flex items-center gap-2 text-[11px] text-text-dim">
            <n-switch v-model:value="props.form.mqInsecureTLS" size="small" :disabled="!props.form.mqTLS"/>
            跳过 TLS 校验
          </span>
        </label>
        <label>
          <span class="text-text-dim">默认 QoS</span>
          <n-select v-model:value="props.form.emqxQoS" :options="qosOptions" size="small"/>
        </label>
      </div>
      <div class="grid grid-cols-4 gap-2.5">
        <label class="flex items-end pb-1">
          <span class="flex items-center gap-2 text-[11px] text-text-dim">
            <n-switch v-model:value="props.form.mqEnableMgmt" size="small"/>
            启用 Management API(可选)
          </span>
        </label>
        <label>
          <span class="text-text-dim">管理协议</span>
          <n-select v-model:value="props.form.mqMgmtScheme" :options="mgmtSchemes" size="small" :disabled="!props.form.mqEnableMgmt"/>
        </label>
        <label>
          <span class="text-text-dim">管理端口(默认 18083)</span>
          <input v-model.number="props.form.mqMgmtPort" type="number" min="0" max="65535" step="1" :class="numInputClass" placeholder="18083" :disabled="!props.form.mqEnableMgmt"/>
        </label>
      </div>
      <div class="text-[10px] text-text-dim">
        使用 paho.mqtt.golang(MQTT 3.1.1/3.1); 发布/订阅主题无需预先创建。集群概览与节点统计需在下方高级属性新增敏感键
        <span class="font-mono text-text-sub">apiKey</span>、<span class="font-mono text-text-sub">apiSecret</span>(EMQX 5 Management API)。
      </div>
    </template>

    <!-- RabbitMQ -->
    <template v-else-if="protocol === 'rabbitmq'">
      <div class="grid grid-cols-4 gap-2.5">
        <label>
          <span class="text-text-dim">Virtual Host</span>
          <n-input v-model:value="props.form.mqVhost" size="small" placeholder="/"/>
        </label>
        <label>
          <span class="text-text-dim">心跳(秒, 0=服务器协商)</span>
          <input v-model.number="props.form.mqHeartbeat" type="number" min="0" max="3600" step="1" :class="numInputClass" placeholder="0"/>
        </label>
        <label>
          <span class="text-text-dim">连接超时(秒)</span>
          <input v-model.number="props.form.mqTimeout" type="number" min="1" max="300" step="1" :class="numInputClass" placeholder="10"/>
        </label>
        <label class="flex items-end pb-1">
          <span class="flex items-center gap-2 text-[11px] text-text-dim">
            <n-switch v-model:value="props.form.mqTLS" size="small"/>
            TLS(amqps)
          </span>
        </label>
      </div>
      <div class="grid grid-cols-4 gap-2.5">
        <label class="flex items-end pb-1">
          <span class="flex items-center gap-2 text-[11px] text-text-dim">
            <n-switch v-model:value="props.form.mqInsecureTLS" size="small" :disabled="!props.form.mqTLS"/>
            跳过 TLS 校验
          </span>
        </label>
        <label class="flex items-end pb-1">
          <span class="flex items-center gap-2 text-[11px] text-text-dim">
            <n-switch v-model:value="props.form.mqEnableMgmt" size="small"/>
            启用 Management API(可选)
          </span>
        </label>
        <label>
          <span class="text-text-dim">管理协议</span>
          <n-select v-model:value="props.form.mqMgmtScheme" :options="mgmtSchemes" size="small" :disabled="!props.form.mqEnableMgmt"/>
        </label>
        <label>
          <span class="text-text-dim">管理端口(默认 15672)</span>
          <input v-model.number="props.form.mqMgmtPort" type="number" min="0" max="65535" step="1" :class="numInputClass" placeholder="15672" :disabled="!props.form.mqEnableMgmt"/>
        </label>
      </div>
      <div class="text-[10px] text-text-dim">
        使用 amqp091-go 直连; 发布/订阅队列可用(消费/发布默认目标)。队列与交换机列表、创建/删除/清空依赖 RabbitMQ Management HTTP API,
        可在高级属性新增 <span class="font-mono text-text-sub">mgmtUsername</span> 与敏感键 <span class="font-mono text-text-sub">mgmtPassword</span>(缺省沿用会话用户名/密码)。
      </div>
    </template>

    <!-- Kafka -->
    <template v-else-if="protocol === 'kafka'">
      <div class="grid grid-cols-4 gap-2.5">
        <label>
          <span class="text-text-dim">SASL 机制</span>
          <n-select v-model:value="props.form.mqSaslMechanism" :options="saslMechanisms" size="small"/>
        </label>
        <label>
          <span class="text-text-dim">ClientID(可选)</span>
          <n-input v-model:value="props.form.mqClientId" size="small" placeholder="留空自动生成"/>
        </label>
        <label>
          <span class="text-text-dim">连接超时(秒)</span>
          <input v-model.number="props.form.mqTimeout" type="number" min="1" max="300" step="1" :class="numInputClass" placeholder="10"/>
        </label>
        <span></span>
      </div>
      <div class="grid grid-cols-4 gap-2.5">
        <label class="flex items-end pb-1">
          <span class="flex items-center gap-2 text-[11px] text-text-dim">
            <n-switch v-model:value="props.form.mqTLS" size="small"/>
            TLS
          </span>
        </label>
        <label class="flex items-end pb-1">
          <span class="flex items-center gap-2 text-[11px] text-text-dim">
            <n-switch v-model:value="props.form.mqInsecureTLS" size="small" :disabled="!props.form.mqTLS"/>
            跳过 TLS 校验
          </span>
        </label>
      </div>
      <div class="text-[10px] text-text-dim">
        使用 franz-go; 用户名/密码用于 SASL 认证(机制为 none 时忽略)。多 Broker 可在高级属性新增
        <span class="font-mono text-text-sub">brokers</span>(逗号分隔, 如 host1:9092,host2:9092), 留空使用上方主机:端口。
      </div>
    </template>

    <!-- RocketMQ -->
    <template v-else-if="protocol === 'rocketmq'">
      <div class="grid grid-cols-4 gap-2.5">
        <label>
          <span class="text-text-dim">生产者组(producerGroup)</span>
          <n-input v-model:value="props.form.rmqProducerGroup" size="small" placeholder="termlink-producer"/>
        </label>
        <label>
          <span class="text-text-dim">连接超时(秒)</span>
          <input v-model.number="props.form.mqTimeout" type="number" min="1" max="300" step="1" :class="numInputClass" placeholder="10"/>
        </label>
      </div>
      <div class="text-[10px] text-text-dim">
        使用 apache/rocketmq-client-go v2; 上方主机/端口为 NameServer 地址(默认 9876)。用户名/密码作为 AccessKey/SecretKey 凭据(非 ACL 集群可留空);
        主题创建/删除需要 Broker 可达, 修改配置请使用 RocketMQ Dashboard。
      </div>
    </template>

    <!-- ActiveMQ (STOMP) -->
    <template v-else-if="protocol === 'activemq'">
      <div class="grid grid-cols-4 gap-2.5">
        <label>
          <span class="text-text-dim">虚拟主机(virtualHost)</span>
          <n-input v-model:value="props.form.activeMqVirtualHost" size="small" placeholder="默认使用主机名"/>
        </label>
        <label>
          <span class="text-text-dim">心跳(秒, 0=不指定)</span>
          <input v-model.number="props.form.mqHeartbeat" type="number" min="0" max="3600" step="1" :class="numInputClass" placeholder="0"/>
        </label>
        <label>
          <span class="text-text-dim">连接超时(秒)</span>
          <input v-model.number="props.form.mqTimeout" type="number" min="1" max="300" step="1" :class="numInputClass" placeholder="10"/>
        </label>
        <label class="flex items-end pb-1">
          <span class="flex items-center gap-2 text-[11px] text-text-dim">
            <n-switch v-model:value="props.form.mqTLS" size="small"/>
            TLS
          </span>
        </label>
      </div>
      <div class="grid grid-cols-4 gap-2.5">
        <label class="flex items-end pb-1">
          <span class="flex items-center gap-2 text-[11px] text-text-dim">
            <n-switch v-model:value="props.form.mqInsecureTLS" size="small" :disabled="!props.form.mqTLS"/>
            跳过 TLS 校验
          </span>
        </label>
      </div>
      <div class="text-[10px] text-text-dim">
        使用 go-stomp 直连 ActiveMQ STOMP 端口(默认 61613); 目标格式 <span class="font-mono text-text-sub">/queue/demo</span> 或
        <span class="font-mono text-text-sub">/topic/news</span>(未带前缀按队列处理)。队列/主题首次发送或订阅时自动创建,
        删除/清空需通过 ActiveMQ Web Console 或 Jolokia; 目标列表来自 Advisory Topic(取决于 Broker 配置)。
      </div>
    </template>

    <!-- ZeroMQ -->
    <template v-else-if="protocol === 'zeromq'">
      <div class="grid grid-cols-4 gap-2.5">
        <label>
          <span class="text-text-dim">默认端点模式</span>
          <n-select v-model:value="props.form.zmqMode" :options="zmqModes" size="small"/>
        </label>
        <label>
          <span class="text-text-dim">连接超时(秒)</span>
          <input v-model.number="props.form.mqTimeout" type="number" min="1" max="300" step="1" :class="numInputClass" placeholder="10"/>
        </label>
        <label class="flex items-end pb-1">
          <span class="flex items-center gap-2 text-[11px] text-text-dim">
            <n-switch v-model:value="props.form.zmqBind" size="small"/>
            Bind(监听) / 未开启为 Dial(连接)
          </span>
        </label>
      </div>
      <div class="text-[10px] text-text-dim">
        ZeroMQ 无集中 Broker; 连接为本地端点配置。默认端点由 <span class="font-mono text-text-sub">tcp://主机:端口</span> + 模式 + Bind 生成,
        进入工作台后可在「端点管理」中新增/修改/删除多个端点(随会话保存)。单次发送支持多帧与 REQ/REP 请求应答。
      </div>
    </template>
  </div>
</template>
